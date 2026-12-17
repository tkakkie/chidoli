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

// waitGone fails if the process or, for a negative number, the process
// group is still there after the time.
func waitGone(t *testing.T, pid int, within time.Duration) {
	t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		if time.Now().After(end) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("%d is still there", pid)
		}
	}
}

func TestSuperviseUsage(t *testing.T) {
	me := strconv.Itoa(os.Getpid())
	for _, args := range [][]string{
		{}, {me, "0", "1"}, {me, "0", "1", "--"}, {me, "0", "1", "true", "x"},
		{"x", "0", "1", "--", "true"}, {me, "-1", "1", "--", "true"}, {me, "0", "1.5", "--", "true"},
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
	out, err := cmd.Output()
	if err != nil || string(out) != "in<a b>1\n" {
		t.Fatalf("%q, %v", out, err)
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
	if d := time.Since(start); d < time.Second {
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
	cmd, dir := supervised(t, 0, 3, `echo $$ > "$0/group"
		bash -c 'set -m; (trap "" TERM; while :; do sleep 0.1; done) & echo $! > "$0/child"; sleep 1' "$0"
		: > "$0/end"`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	group, child := pidIn(t, filepath.Join(dir, "group")), pidIn(t, filepath.Join(dir, "child"))
	for _, err := os.Stat(filepath.Join(dir, "end")); err != nil; _, err = os.Stat(filepath.Join(dir, "end")) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond) // the command has ended; the grace period runs
	if err := syscall.Kill(child, 0); err != nil {
		t.Fatal("the child ended too early for this test:", err)
	}
	if err := syscall.Kill(-group, 0); err != nil {
		t.Error("the process group is gone during the grace period:", err)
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
	cmd, dir := supervised(t, 0, 1, `echo $$ > "$0/group"; trap "" HUP INT TERM; sleep 1; kill -TERM 0; exec sleep 60`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	group := pidIn(t, filepath.Join(dir, "group"))
	time.Sleep(2 * time.Second)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := syscall.Kill(group, syscall.SIGKILL); err != nil { // only the anchor is left
		t.Fatal(err)
	}
	waitGone(t, -group, 10*time.Second)
}
