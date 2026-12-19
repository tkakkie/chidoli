package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

// With CHIDOLI_TEST_SESSION set, the test binary prints its PID and session.
func init() {
	if os.Getenv("CHIDOLI_TEST_SESSION") != "" {
		sid, err := getsid()
		if err != nil {
			os.Exit(3)
		}
		fmt.Println(os.Getpid(), sid)
		os.Exit(0)
	}
}

// getsid returns the session of this process (the syscall package has no
// Getsid on every system).
func getsid() (int, error) {
	sid, _, errno := syscall.RawSyscall(syscall.SYS_GETSID, 0, 0, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(sid), nil
}

func TestNewSessionLeadsItsOwnSession(t *testing.T) {
	// The variable reaches only the command, not the tool.
	cmd := tool("new-session", "/usr/bin/env", "CHIDOLI_TEST_SESSION=1", os.Args[0])
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("new-session: %v", err)
	}
	var pid, sid int
	if _, err := fmt.Sscan(string(out), &pid, &sid); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	own, err := getsid()
	if err != nil {
		t.Fatal(err)
	}
	if sid != pid || sid == own {
		t.Errorf("command %d in session %d, the test in %d; want a session of its own", pid, sid, own)
	}
}

func TestNewSessionHasNoTerminal(t *testing.T) {
	cmd := tool("new-session", "/bin/sh", "-c", ": </dev/tty")
	if err := cmd.Run(); err == nil {
		t.Error("the command opened /dev/tty")
	}
}

func TestNewSessionStatus(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"/bin/sh", "-c", "exit 7"}, 7},
		{[]string{"/bin/sh", "-c", "kill -KILL $$"}, 128 + 9},
		{[]string{"/nonexistent/program"}, 127},
	} {
		cmd := tool(append([]string{"new-session"}, tc.args...)...)
		cmd.Run()
		if got := cmd.ProcessState.ExitCode(); got != tc.want {
			t.Errorf("%v: status %d, want %d", tc.args, got, tc.want)
		}
	}
}

func TestNewSessionPassesSignals(t *testing.T) {
	// The shell sets its trap before it says it is ready, and exits 9 on
	// INT, which only a signal passed on can bring.
	cmd := tool("new-session", "/bin/sh", "-c", "trap 'exit 9' INT; echo ready; while :; do sleep 1; done")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("read %q: %v", line, err)
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	if got := cmd.ProcessState.ExitCode(); got != 9 {
		t.Errorf("status %d, want 9", got)
	}
}
