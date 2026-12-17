package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// supervised runs a shell text under the supervisor, with this test as its
// caller. In the text, $0 is a directory for its files.
func supervised(t *testing.T, limit, grace int, text string) (*exec.Cmd, string) {
	t.Helper()
	dir := t.TempDir()
	return tool("supervise", strconv.Itoa(os.Getpid()), strconv.Itoa(limit), strconv.Itoa(grace),
		"--", "sh", "-c", text, dir), dir
}

// pidIn waits until the file holds a whole line and returns its number.
func pidIn(t *testing.T, path string) int {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(path)
		if line, ok := strings.CutSuffix(string(b), "\n"); ok {
			pid, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	t.Fatalf("%s was not written", path)
	return 0
}

// alive returns the live processes, zombies left out, with that PID or, for
// a negative number, in that process group.
func alive(t *testing.T, pid int) []int {
	t.Helper()
	all, err := list()
	if err != nil {
		t.Fatal(err)
	}
	var found []int
	for _, p := range all {
		if p.pid == pid || p.group == -pid {
			found = append(found, p.pid)
		}
	}
	return found
}

// waitGone fails if any is still there after the time.
func waitGone(t *testing.T, pid int, within time.Duration) {
	t.Helper()
	for end := time.Now().Add(within); len(alive(t, pid)) > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d is still there", pid)
		}
	}
}

func TestSuperviseUsage(t *testing.T) {
	me := strconv.Itoa(os.Getpid())
	for _, args := range [][]string{
		{}, {me, "0", "1"}, {me, "0", "1", "--"}, {me, "0", "1", "true", "x"},
		{"x", "0", "1", "--", "true"}, {"0", "0", "1", "--", "true"}, {"0" + me, "0", "1", "--", "true"},
		{me, "-1", "1", "--", "true"}, {me, "0", "1.5", "--", "true"},
	} {
		if got := status(t, tool(append([]string{"supervise"}, args...)...).Run()); got != 2 {
			t.Errorf("%v: exit %d, want 2", args, got)
		}
	}
}

func TestSuperviseStatus(t *testing.T) {
	me := strconv.Itoa(os.Getpid())
	for _, c := range []struct {
		command []string
		want    int
	}{
		{[]string{"true"}, 0},
		{[]string{"sh", "-c", "exit 7"}, 7},
		{[]string{"sh", "-c", "kill -KILL $$"}, 128 + 9},
		{[]string{"no-such-command-here"}, 127},
		{[]string{"/dev/null"}, 127},
	} {
		if got := status(t, tool(append([]string{"supervise", me, "0", "1", "--"}, c.command...)...).Run()); got != c.want {
			t.Errorf("%v: exit %d, want %d", c.command, got, c.want)
		}
	}
}

// Standard input, the arguments and the environment reach the command.
func TestSupervisePassesThrough(t *testing.T) {
	cmd, _ := supervised(t, 0, 1, `cat; printf "<%s>" "$CHIDOLI_X"; env | grep -c "^CHIDOLI_SUPERVISED_.*=1$"`)
	cmd.Stdin = strings.NewReader("in")
	cmd.Env = append(cmd.Env, "CHIDOLI_X=a b")
	marks := 1 // and those of a supervisor that runs this test
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "CHIDOLI_SUPERVISED_") && strings.HasSuffix(v, "=1") {
			marks++
		}
	}
	out, err := cmd.Output()
	if want := "in<a b>" + strconv.Itoa(marks) + "\n"; err != nil || string(out) != want {
		t.Fatalf("%q, %v; want %q", out, err, want)
	}
}

func TestSuperviseTimeLimit(t *testing.T) {
	cmd, dir := supervised(t, 1, 1, `trap "" TERM; sleep 60 & echo $! > "$0/child"; wait; sleep 60`)
	var errs bytes.Buffer
	cmd.Stderr = &errs
	start := time.Now()
	if got := status(t, cmd.Run()); got != 124 {
		t.Errorf("exit %d, want 124", got)
	}
	if d := time.Since(start); d < time.Second || d > 30*time.Second { // the command would take 60
		t.Errorf("stopped after %v", d)
	}
	if !strings.Contains(errs.String(), "time limit of 1 seconds") {
		t.Errorf("message %q", errs.String())
	}
	waitGone(t, pidIn(t, filepath.Join(dir, "child")), 0)
}

// Each signal stops the command and what it started, and is reported.
func TestSuperviseSignals(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		cmd, dir := supervised(t, 0, 5, `sleep 60 & echo $! > "$0/child"; wait`)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		child := pidIn(t, filepath.Join(dir, "child"))
		if err := cmd.Process.Signal(sig); err != nil {
			t.Fatal(err)
		}
		if got := status(t, cmd.Wait()); got != 128+int(sig) {
			t.Errorf("%v: exit %d, want %d", sig, got, 128+int(sig))
		}
		waitGone(t, child, 0)
	}
}

// The command gets TERM and the time to act on it.
func TestSuperviseGrace(t *testing.T) {
	cmd, dir := supervised(t, 1, 20, `trap 'sleep 1; echo 1 > "$0/cleaned"; exit' TERM; while :; do sleep 0.1; done`)
	if got := status(t, cmd.Run()); got != 124 {
		t.Errorf("exit %d, want 124", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "cleaned")); err != nil {
		t.Error("the command could not clean up:", err)
	}
}

// Signals that the caller ignores work in the command.
func TestSuperviseDefaultSignals(t *testing.T) {
	for name, sig := range map[string]int{"HUP": 1, "INT": 2, "QUIT": 3, "PIPE": 13, "TERM": 15} {
		cmd := exec.Command("sh", "-c", `trap "" HUP INT QUIT PIPE TERM; "$0" supervise $$ 0 1 -- sh -c 'kill -`+name+` $$; exit 0'; exit $?`, os.Args[0])
		cmd.Env = append(os.Environ(), "CHIDOLI_TOOL_TEST=1")
		if got := status(t, cmd.Run()); got != 128+sig {
			t.Errorf("%s: exit %d, want %d", name, got, 128+sig)
		}
	}
}

// A child in a process group of its own, seen while its parent lived, is
// stopped although the command has ended. Until then the command's group
// exists, so nobody else can get its number.
func TestSuperviseKeepsTheGroup(t *testing.T) {
	cmd, dir := supervised(t, 0, 60, `echo $$ > "$0/group"
		bash -c 'set -m
			(trap "echo 1 > \"$0/term\"" TERM
				for i in $(seq 600); do [ -e "$0/end" ] && break; sleep 0.1; done) &
			echo $! > "$0/child"
			for i in $(seq 600); do [ -e "$0/seen" ] && break; sleep 0.1; done' "$0"`)
	// This ps tells when the supervisor has scanned.
	if err := os.WriteFile(filepath.Join(dir, "ps"), []byte("#!/bin/sh\n/bin/ps \"$@\" || exit\necho >> \"$0.log\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(cmd.Env, "PATH="+dir+":"+os.Getenv("PATH"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(filepath.Join(dir, "end"), nil, 0o600)
		_ = cmd.Process.Signal(syscall.SIGTERM)
	})
	group, child := pidIn(t, filepath.Join(dir, "group")), pidIn(t, filepath.Join(dir, "child"))
	scans := func() int {
		log, _ := os.ReadFile(filepath.Join(dir, "ps.log"))
		return len(log)
	}
	// The first scan may have begun before the child; the next one has seen
	// it, and has been read once another one follows.
	first := scans()
	for end := time.Now().Add(30 * time.Second); scans() < first+3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the supervisor does not scan")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "seen"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The child gets TERM only once the command has ended, and goes on.
	pidIn(t, filepath.Join(dir, "term"))
	if len(alive(t, child)) == 0 {
		t.Error("the child did not go on")
	}
	if len(alive(t, group)) > 0 || len(alive(t, -group)) != 1 {
		t.Errorf("group %d: %v, want the anchor only", group, alive(t, -group))
	}
	if err := os.WriteFile(filepath.Join(dir, "end"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := status(t, cmd.Wait()); got != 0 {
		t.Errorf("exit %d, want 0", got)
	}
	waitGone(t, child, 0)
	waitGone(t, -group, 0)
}

// The caller dies by SIGKILL and is not reaped: everything is stopped.
func TestSuperviseCallerDies(t *testing.T) {
	dir := t.TempDir()
	caller := exec.Command("sh", "-c", `"$0" supervise $$ 0 1 -- sh -c 'sleep 60 & echo $! > "$0/child"; wait' "$1"; :`, os.Args[0], dir)
	caller.Env = append(os.Environ(), "CHIDOLI_TOOL_TEST=1")
	if err := caller.Start(); err != nil {
		t.Fatal(err)
	}
	child := pidIn(t, filepath.Join(dir, "child"))
	if err := caller.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitGone(t, child, 10*time.Second)
	_ = caller.Wait()
}

// The anchor ignores the signals its group gets and leaves with the
// supervisor, even if that is killed.
func TestAnchorLeavesWithTheSupervisor(t *testing.T) {
	cmd, dir := supervised(t, 0, 1, `trap "" HUP INT TERM; echo $$ > "$0/group"; exec sleep 60`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	group := pidIn(t, filepath.Join(dir, "group"))
	for end := time.Now().Add(20 * time.Second); len(alive(t, -group)) != 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("group %d: %v, want the command and the anchor", group, alive(t, -group))
		}
	}
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		if err := syscall.Kill(-group, sig); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(300 * time.Millisecond)
	if got := alive(t, -group); len(got) != 2 {
		t.Fatalf("after the signals: %v, want the command and the anchor", got)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	for end := time.Now().Add(10 * time.Second); len(alive(t, -group)) != 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the anchor is still there")
		}
	}
	if err := syscall.Kill(group, syscall.SIGKILL); err != nil { // our own sleep, seen above
		t.Fatal(err)
	}
}

// Without an anchor, the command is stopped and the failure is reported.
func TestSuperviseWithoutAnchor(t *testing.T) {
	cmd, dir := supervised(t, 0, 1, `echo $$ > "$0/new"; mv "$0/new" "$0/group"; exec sleep 60`)
	cmd.Env = append(cmd.Env, "CHIDOLI_TEST_NO_ANCHOR=1")
	start := time.Now()
	if got := status(t, cmd.Run()); got != 2 {
		t.Errorf("exit %d, want 2", got)
	}
	if d := time.Since(start); d > 30*time.Second { // the command would take 60
		t.Errorf("stopped after %v", d)
	}
	if _, err := os.Stat(filepath.Join(dir, "group")); err == nil {
		waitGone(t, pidIn(t, filepath.Join(dir, "group")), 0)
	}
}

// A command found through a relative entry of PATH runs.
func TestSuperviseRelativePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "relative-command"), []byte("#!/bin/sh\nexit 6\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	cmd := tool("supervise", strconv.Itoa(os.Getpid()), "0", "1", "--", "relative-command")
	cmd.Path, cmd.Dir = self, dir
	cmd.Env = append(cmd.Env, "PATH=.:"+os.Getenv("PATH"))
	if got := status(t, cmd.Run()); got != 6 {
		t.Errorf("exit %d, want 6", got)
	}
}

// A ps that hangs delays neither the time limit nor a signal for long, and
// the command's process group is stopped without it.
func TestSuperviseHangingScan(t *testing.T) {
	for _, c := range []struct {
		name        string
		limit, want int
	}{{"limit", 1, 124}, {"signal", 0, 128 + 15}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd, dir := supervised(t, c.limit, 1, `trap "" TERM; echo $$ > "$0/group"; sleep 60 & wait; sleep 60`)
			if err := os.WriteFile(filepath.Join(dir, "ps"), []byte("#!/bin/sh\necho >> \"$0.log\"\nexec sleep 60\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd.Env = append(cmd.Env, "PATH="+dir+":"+os.Getenv("PATH"))
			start := time.Now()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			group := pidIn(t, filepath.Join(dir, "group"))
			scanned := filepath.Join(dir, "ps.log")
			for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(scanned); err == nil {
					break
				}
				if time.Now().After(end) {
					t.Fatal("the supervisor does not scan")
				}
			}
			if c.limit == 0 {
				if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
			}
			if got := status(t, cmd.Wait()); got != c.want {
				t.Errorf("exit %d, want %d", got, c.want)
			}
			if d := time.Since(start); d > 18*time.Second { // one ps would take 60
				t.Errorf("stopped after %v", d)
			}
			// One or two scans while the command runs, and one while it is
			// stopped, which is the second in a row to hang.
			if b, _ := os.ReadFile(scanned); len(b) > 3 {
				t.Errorf("%d scans were tried", len(b))
			}
			waitGone(t, -group, time.Second)
		})
	}
}
