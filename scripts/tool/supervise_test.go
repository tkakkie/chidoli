package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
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
	all, err := new(scanner).list(time.Now().Add(time.Minute))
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

// What ends the wait for the anchor, and when: a reason to stop first, looked
// for five times a second, then the answer, then ten seconds. The time here is
// that of the test alone.
func TestAwait(t *testing.T) {
	const never = time.Hour
	failed := errors.New("failed")
	for _, c := range []struct {
		name         string
		answer, told time.Duration // when they come
		err          error         // the answer
		ends         time.Duration
		why          int
		message      string
	}{
		{"answer", 50 * time.Millisecond, never, nil, 50 * time.Millisecond, 0, ""},
		{"failure", 3 * time.Second, never, failed, 3 * time.Second, 0, "failed"},
		{"answer at the end", 9990 * time.Millisecond, never, nil, 9990 * time.Millisecond, 0, ""},
		{"told", never, 10 * time.Millisecond, nil, 200 * time.Millisecond, 143, ""},
		{"told later", never, 5010 * time.Millisecond, nil, 5200 * time.Millisecond, 143, ""},
		{"told, then answer", 120 * time.Millisecond, 110 * time.Millisecond, nil, 120 * time.Millisecond, 143, ""},
		{"told, then failure", 120 * time.Millisecond, 110 * time.Millisecond, failed, 120 * time.Millisecond, 143, ""},
		{"told at the end", never, 9990 * time.Millisecond, nil, 10 * time.Second, 143, ""},
		{"nothing", never, never, nil, 10 * time.Second, 0, "no answer within 10s"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start, answer := time.Now(), make(chan error, 1)
				timer := time.AfterFunc(c.answer, func() { answer <- c.err })
				defer timer.Stop()
				why, err := await(answer, func() int {
					if time.Since(start) >= c.told {
						return 143
					}
					return 0
				}, anchorWait)
				message := ""
				if err != nil {
					message = err.Error()
				}
				if d := time.Since(start); d != c.ends || why != c.why || message != c.message {
					t.Errorf("after %v: %d, %q; want after %v: %d, %q", d, why, message, c.ends, c.why, c.message)
				}
			})
		})
	}
}

// An answer that comes in time, but just after the last look before the end,
// counts; the end is not a multiple of the time between two looks.
func TestAwaitLastMoment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, answer := time.Now(), make(chan error, 1)
		why, err := await(answer, func() int {
			if time.Since(start) == 500*time.Millisecond && len(answer) == 0 {
				answer <- nil
			}
			return 0
		}, 500*time.Millisecond)
		if d := time.Since(start); why != 0 || err != nil || d != 500*time.Millisecond {
			t.Errorf("%d, %v after %v; want the answer after 500ms", why, err, d)
		}
	})
}

// While the supervisor waits for an anchor that does not answer, a signal
// stops the command and what it started, and is reported. Were it not seen,
// the status would be 2, for the anchor. With the grace of
// orchestrate-lock.sh hold, the supervisor has ended before hold kills it
// after 20 seconds, even if the command ignores TERM.
func TestSuperviseSignalBeforeAnchor(t *testing.T) {
	const (
		cleans = `trap 'echo 1 > "$0/cleaned"; exit' TERM; sleep 60 & echo $! > "$0/child"; wait`
		deaf   = `trap "" TERM; sleep 60 & echo $! > "$0/child"; wait; sleep 60`
		ends   = `echo $$ > "$0/child"`
	)
	for _, c := range []struct {
		name, text string
		sig        syscall.Signal
		joins      bool
	}{
		{"HUP", cleans, syscall.SIGHUP, false},
		{"INT", cleans, syscall.SIGINT, false},
		{"TERM", cleans, syscall.SIGTERM, false},
		{"anchor in the group", cleans, syscall.SIGTERM, true},
		{"command ignores TERM", deaf, syscall.SIGTERM, true},
		{"command has ended", ends, syscall.SIGTERM, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd, dir := supervised(t, 0, 10, c.text)
			cmd.Env = append(cmd.Env, "CHIDOLI_TEST_ANCHOR_WAIT=10m", "CHIDOLI_TEST_SLOW_ANCHOR="+filepath.Join(dir, "anchor"))
			if c.joins {
				cmd.Env = append(cmd.Env, "CHIDOLI_TEST_SLOW_ANCHOR_JOINS=1")
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			child, anchor := pidIn(t, filepath.Join(dir, "child")), pidIn(t, filepath.Join(dir, "anchor"))
			if c.text == ends {
				waitGone(t, child, 20*time.Second)
			}
			start := time.Now()
			if err := cmd.Process.Signal(c.sig); err != nil {
				t.Fatal(err)
			}
			if got := status(t, cmd.Wait()); got != 128+int(c.sig) {
				t.Errorf("exit %d, want %d", got, 128+int(c.sig))
			}
			if d := time.Since(start); d >= 20*time.Second {
				t.Errorf("stopped after %v, want less than 20s", d)
			}
			waitGone(t, child, 0)
			waitGone(t, anchor, 0)
			if _, err := os.Stat(filepath.Join(dir, "cleaned")); c.text == cleans && err != nil {
				t.Error("the command could not clean up:", err)
			}
		})
	}
}

// The caller dies while the supervisor waits for its anchor: everything is
// stopped, and not for the anchor, which would give a message.
func TestSuperviseCallerDiesBeforeAnchor(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caller := exec.Command("sh", "-c", `"$0" supervise $$ 0 1 -- sh -c 'sleep 60 & echo $! > "$0/child"; wait' "$1" 2> "$1/errors" &
		echo $! > "$1/supervisor"; wait`, os.Args[0], dir)
	caller.Env = append(os.Environ(), "CHIDOLI_TOOL_TEST=1", "CHIDOLI_TEST_ANCHOR_WAIT=10m", "CHIDOLI_TEST_SLOW_ANCHOR="+filepath.Join(dir, "anchor"))
	if err := caller.Start(); err != nil {
		t.Fatal(err)
	}
	supervisor := pidIn(t, filepath.Join(dir, "supervisor"))
	child, anchor := pidIn(t, filepath.Join(dir, "child")), pidIn(t, filepath.Join(dir, "anchor"))
	if err := caller.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = caller.Wait()
	waitGone(t, supervisor, 2*time.Minute) // it would give up with the anchor after one
	waitGone(t, child, 0)
	waitGone(t, anchor, 0)
	if b, err := os.ReadFile(filepath.Join(dir, "errors")); err != nil || len(b) > 0 {
		t.Errorf("messages %q, %v", b, err)
	}
}

// An anchor that never answers ends the wait with 2, and the command.
func TestSuperviseAnchorTooLate(t *testing.T) {
	t.Parallel()
	cmd, dir := supervised(t, 0, 1, `sleep 60 & echo $! > "$0/child"; wait`)
	cmd.Env = append(cmd.Env, "CHIDOLI_TEST_ANCHOR_WAIT=2s", "CHIDOLI_TEST_SLOW_ANCHOR="+filepath.Join(dir, "anchor"))
	var errs bytes.Buffer
	cmd.Stderr = &errs
	if got := status(t, cmd.Run()); got != 2 || !strings.Contains(errs.String(), "anchor: no answer within 2s") {
		t.Errorf("exit %d and %q, want 2 for the late anchor", got, errs.String())
	}
	for _, name := range []string{"child", "anchor"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			waitGone(t, pidIn(t, filepath.Join(dir, name)), 0)
		}
	}
}

// A command found only through a relative entry of PATH does not run.
func TestSuperviseRelativePath(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	if err := os.WriteFile(filepath.Join(dir, "relative-command"), []byte("#!/bin/sh\n: > ran\nexit 6\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "relative-command"), []byte("#!/bin/sh\n: > ran\nexit 6\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{".", "", "bin"} {
		for _, debug := range []string{"", "execerrdot=0"} {
			cmd := tool("supervise", strconv.Itoa(os.Getpid()), "0", "1", "--", "relative-command")
			cmd.Path, cmd.Dir = self, dir
			cmd.Env = append(cmd.Env, "PATH="+entry+":"+os.Getenv("PATH"), "GODEBUG="+debug)
			if got := status(t, cmd.Run()); got != 127 {
				t.Errorf("PATH entry %q, GODEBUG %q: exit %d, want 127", entry, debug, got)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Fatalf("PATH entry %q, GODEBUG %q: the command ran", entry, debug)
			}
		}
	}
	// Named with a slash, the same file runs.
	cmd := tool("supervise", strconv.Itoa(os.Getpid()), "0", "1", "--", "./relative-command")
	cmd.Path, cmd.Dir = self, dir
	if got := status(t, cmd.Run()); got != 6 {
		t.Errorf("./relative-command: exit %d, want 6", got)
	}
}

// A result that is there when the time is up counts.
func TestWithin(t *testing.T) {
	ended := make(chan error, 1)
	for range 200 {
		ended <- nil
		if _, ok := within(ended, 0); !ok {
			t.Fatal("a result was not seen")
		}
	}
	if _, ok := within(ended, time.Millisecond); ok {
		t.Fatal("a result was seen, but there is none")
	}
}

// One ps at a time: while a killed one has not ended, no other one starts.
func TestScannerOneAtATime(t *testing.T) {
	soon := func() time.Time { return time.Now().Add(time.Minute) }
	var s scanner
	stuck := make(chan error, 1)
	s.hung = stuck
	never := exec.Command("true")
	if _, _, err := s.run(never, soon()); err != errHung || never.Process != nil {
		t.Fatalf("%v, want %v and nothing started", err, errHung)
	}
	stuck <- nil
	if out, pid, err := s.run(exec.Command("echo", "x"), soon()); err != nil || out != "x\n" || pid == 0 {
		t.Fatalf("%q, %d, %v after the old one has ended", out, pid, err)
	}
	if _, _, err := s.run(exec.Command("false"), soon()); err == nil || err == errHung {
		t.Fatalf("%v, want the failure of the command", err)
	}
	late := exec.Command("true")
	if _, _, err := s.run(late, time.Now()); err != errHung || late.Process != nil {
		t.Fatalf("%v, want %v and nothing started", err, errHung)
	}
}

// A scan that takes too long is killed, and its end is noticed.
func TestScannerKills(t *testing.T) {
	var s scanner
	slow := exec.Command("sleep", "60")
	start := time.Now()
	if _, _, err := s.run(slow, start.Add(time.Minute)); err != errHung || s.hung == nil {
		t.Fatalf("%v, want %v", err, errHung)
	}
	if d := time.Since(start); d < scanWait || d > 30*time.Second {
		t.Errorf("gave up after %v, want %v", d, scanWait)
	}
	select {
	case <-s.hung:
	case <-time.After(20 * time.Second):
		t.Error("the slow scan was not killed")
	}
}

// A child that inherits the standard output of ps and outlives it blocks
// neither this scan nor the next one, whether ps succeeds, fails or is killed.
// Its output may be cut off, so the scan counts as failed.
func TestScannerInheritedOutput(t *testing.T) {
	for _, c := range []struct {
		name, text, out string
		err             func(error) bool
	}{
		{"succeeds", `sleep 600 & echo x`, "", func(err error) bool { return errors.Is(err, exec.ErrWaitDelay) }},
		{"fails", `sleep 600 & exit 3`, "", func(err error) bool { return err != nil && err != errHung }},
		{"killed", `sleep 600 & wait`, "", func(err error) bool { return err == errHung }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var s scanner
			ps := exec.Command("sh", "-c", c.text)
			ps.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			start := time.Now()
			t.Cleanup(func() {
				if ps.Process != nil {
					_ = syscall.Kill(-ps.Process.Pid, syscall.SIGKILL) // the child
				}
			})
			out, _, err := s.run(ps, start.Add(time.Minute))
			if !c.err(err) || out != c.out {
				t.Fatalf("%q, %v", out, err)
			}
			if s.hung != nil {
				select {
				case err := <-s.hung:
					s.hung <- err // for the next scan
				case <-time.After(20 * time.Second):
					t.Fatal("the killed scan never ends")
				}
			}
			if len(alive(t, -ps.Process.Pid)) == 0 {
				t.Fatal("the child has ended, so this shows nothing")
			}
			if out, _, err := s.run(exec.Command("echo", "y"), time.Now().Add(time.Minute)); err != nil || out != "y\n" {
				t.Errorf("the next scan: %q, %v", out, err)
			}
			if d := time.Since(start); d > time.Minute { // the child takes 600
				t.Errorf("took %v", d)
			}
		})
	}
}

// With a ps that always or at times hangs, the time limit and a signal still
// stop the command, and no ps stays. Told to stop once it runs, with the ten
// seconds of grace of orchestrate-lock.sh hold, the supervisor has ended
// before hold kills it after 20 seconds.
func TestSuperviseHangingScan(t *testing.T) {
	const (
		hang      = `echo $$ >> "$0.pids"; exec sleep 600`
		holdGrace = 10
		holdKills = 20 * time.Second
	)
	for _, c := range []struct {
		name, ps    string
		limit, want int
	}{
		{"limit", hang, 1, 124},
		{"signal", hang, 0, 128 + 15},
		{"every other one", `echo >> "$0.n"; if [ $(($(wc -l < "$0.n") % 2)) = 0 ]; then exec /bin/ps "$@"; fi; ` + hang, 0, 128 + 15},
		{"child keeps the output", `sleep 600 & echo $! >> "$0.pids"; ` + hang, 0, 128 + 15},
		{"list with the output kept", `sleep 600 & echo $! >> "$0.pids"; /bin/ps "$@"`, 0, 128 + 15},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd, dir := supervised(t, c.limit, holdGrace, `trap "" TERM; echo $$ > "$0/group"; sleep 600 & while :; do wait; sleep 600; done`)
			if err := os.WriteFile(filepath.Join(dir, "ps"), []byte("#!/bin/sh\n"+c.ps+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd.Env = append(cmd.Env, "PATH="+dir+":"+os.Getenv("PATH"))
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			group := pidIn(t, filepath.Join(dir, "group"))
			list := filepath.Join(dir, "ps.pids")
			t.Cleanup(func() {
				_ = syscall.Kill(-group, syscall.SIGKILL)
				pids, _ := os.ReadFile(list)
				for _, f := range strings.Fields(string(pids)) {
					if pid, err := strconv.Atoi(f); err == nil {
						_ = syscall.Kill(pid, syscall.SIGKILL)
					}
				}
			})
			// The first scan comes after the anchor, so the start is over.
			for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if b, _ := os.ReadFile(list); len(b) > 0 {
					break
				}
				if time.Now().After(end) {
					t.Fatal("the supervisor does not scan")
				}
			}
			start := time.Now()
			most := holdKills
			if c.limit == 0 {
				if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
			} else {
				most += time.Duration(c.limit) * time.Second
			}
			if got := status(t, cmd.Wait()); got != c.want {
				t.Errorf("exit %d, want %d", got, c.want)
			}
			d := time.Since(start)
			t.Logf("stopped after %v", d)
			if d >= most {
				t.Errorf("stopped after %v, want less than %v", d, most)
			}
			waitGone(t, -group, 5*time.Second)
			if strings.HasPrefix(c.ps, "sleep") {
				return // the children of ps are not the supervisor's to stop
			}
			pids, err := os.ReadFile(list)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range strings.Fields(string(pids)) {
				pid, err := strconv.Atoi(f)
				if err != nil {
					t.Fatal(err)
				}
				waitGone(t, pid, 5*time.Second)
			}
		})
	}
}

// blockedReads gives reads of /proc that wait until release is called, and
// counts them.
func blockedReads(t *testing.T) (read func(string) ([]byte, error), calls *atomic.Int64, release func()) {
	t.Helper()
	gate := make(chan struct{})
	calls = new(atomic.Int64)
	read = func(name string) ([]byte, error) {
		calls.Add(1)
		<-gate
		return os.ReadFile(name)
	}
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return read, calls, release
}

// ended waits until the scan that took too long has given its result; a scan
// that gave up in time has nothing left.
func ended(t *testing.T, s *scanner, within time.Duration) {
	t.Helper()
	for end := time.Now().Add(within); s.busy != nil && len(s.busy) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the scan that took too long never ends")
		}
	}
}

// The deadline covers the reads in /proc, not only ps: a read that hangs
// fails the scan after scanWait, and no other scan starts until it ends.
func TestScanDeadlineCoversReads(t *testing.T) {
	read, calls, release := blockedReads(t)
	s := &scanner{read: read}
	start := time.Now()
	if r := s.scan("M", start.Add(time.Minute)); r.err != errHung || r.all != nil {
		t.Fatalf("%v, %d processes; want %v", r.err, len(r.all), errHung)
	}
	if d := time.Since(start); d < scanWait || d > scanWait+5*time.Second {
		t.Errorf("gave up after %v, want %v", d, scanWait)
	}
	if s.busy == nil || calls.Load() != 1 {
		t.Fatalf("busy %v, %d reads; want the scan kept and one read", s.busy != nil, calls.Load())
	}
	for range 3 { // they start nothing, so stuck scans do not pile up
		if r := s.scan("M", time.Now().Add(time.Minute)); r.err != errHung {
			t.Fatalf("%v while the old scan hangs, want %v", r.err, errHung)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("%d reads, want 1: a new scan started while the old one hung", calls.Load())
	}
	release()
	ended(t, s, 20*time.Second)
	if r := s.scan("M", time.Now().Add(time.Minute)); r.err != nil || len(r.all) == 0 {
		t.Fatalf("the next scan: %v, %d processes", r.err, len(r.all))
	}
	if s.busy != nil {
		t.Error("the late result was kept")
	}
}

// Reads that are each slow but end stop at the deadline: the scan fails in
// time, and its work ends soon after, not after all the reads. Each read
// takes a third of the time, so any list of two processes or more is too slow.
func TestScanSlowReadsStopAtDeadline(t *testing.T) {
	other := exec.Command("sleep", "60") // this test and it: two at least
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	const each = scanWait / 3
	var calls atomic.Int64
	s := &scanner{read: func(name string) ([]byte, error) {
		calls.Add(1)
		time.Sleep(each)
		return os.ReadFile(name)
	}}
	start := time.Now()
	if r := s.scan("M", start.Add(time.Minute)); r.err != errHung {
		t.Fatalf("%v, want %v", r.err, errHung)
	}
	if d := time.Since(start); d > scanWait+5*time.Second {
		t.Errorf("gave up after %v, want %v", d, scanWait)
	}
	ended(t, s, 3*time.Second)
	if n := calls.Load(); n > int64(scanWait/each)+2 {
		t.Errorf("%d reads, want the work to stop at the deadline", n)
	}
	// Work that ends after the deadline does not count, also the last read.
	var once sync.Once
	s1 := &scanner{}
	s1.read = func(name string) ([]byte, error) {
		once.Do(func() { time.Sleep(scanWait / 2) })
		return os.ReadFile(name)
	}
	one := []process{{pid: os.Getpid(), parent: os.Getppid(), group: syscall.Getpgrp(), start: "x"}}
	if r := s1.inspect(one, "M", time.Now().Add(scanWait/4)); r.err != errHung {
		t.Fatalf("a read that ends after the deadline: %v, %d processes; want %v", r.err, len(r.all), errHung)
	}
	// An earlier time of the caller counts too.
	read, _, _ := blockedReads(t)
	s2 := &scanner{read: read}
	start = time.Now()
	if r := s2.scan("M", start.Add(500*time.Millisecond)); r.err != errHung {
		t.Fatalf("%v, want %v", r.err, errHung)
	}
	if d := time.Since(start); d > scanWait*3/4 {
		t.Errorf("gave up after %v, want the caller's 500ms", d)
	}
}

// What a scan finds after its deadline changes nothing the supervisor knows.
func TestLateScanChangesNothing(t *testing.T) {
	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	read, _, release := blockedReads(t)
	s := &supervisor{pid: -1, known: map[int]string{}, mark: "M", scans: scanner{read: read}}
	if got := s.members(time.Now().Add(time.Minute)); got != nil || s.scanOK {
		t.Fatalf("%v, scanOK %v; want none and a failed scan", got, s.scanOK)
	}
	release()
	ended(t, &s.scans, 20*time.Second)
	if len(s.known) != 0 {
		t.Fatalf("the late scan noted %v", s.known)
	}
	// The late scan saw the child; the next one, after its end, must not.
	gone := child.Process.Pid
	_ = child.Process.Kill()
	_ = child.Wait()
	got := s.members(time.Now().Add(time.Minute))
	if !s.scanOK || slices.Contains(got, gone) || s.known[gone] != "" {
		t.Fatalf("the next scan: %v, scanOK %v, known %v; want nothing of the ended child %d", got, s.scanOK, s.known, gone)
	}
	other := exec.Command("sleep", "60")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	if got := s.members(time.Now().Add(time.Minute)); !s.scanOK || !slices.Contains(got, other.Process.Pid) || s.known[other.Process.Pid] == "" {
		t.Fatalf("a scan in time: %v, known %v; want the child %d noted", got, s.known, other.Process.Pid)
	}
}

// While every scan hangs, stopping still ends the command's process group,
// within the grace and the time of the scans that hang.
func TestStopAllWhileScansHang(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command("sh", "-c", `trap "" TERM; sleep 600 & echo $! > "$0"; wait; wait`, ready)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	group := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-group, syscall.SIGKILL) })
	sleeper := pidIn(t, ready) // TERM is ignored by now, so only KILL ends them
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	read, _, _ := blockedReads(t)
	s := &supervisor{pid: group, known: map[int]string{}, mark: "M", scans: scanner{read: read}}
	const grace = time.Second
	start := time.Now()
	s.stopAll(grace)
	if d := time.Since(start); d > grace+2*scanWait+5*time.Second {
		t.Errorf("stopping took %v", d)
	}
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("the command was not stopped")
	}
	waitGone(t, -group, 5*time.Second)
	waitGone(t, sleeper, 5*time.Second)
}
