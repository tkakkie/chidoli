package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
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

// Under a terminal of its own (script), the command must not have it as its
// controlling terminal nor hold it as standard input or output; without
// new-session, the same command does (the control).
func TestNewSessionHasNoTerminal(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses the script command of macOS")
	}
	probe := ": </dev/tty || exit 1; test -t 0 && exit 2; test -t 1 && exit 3; test -t 2 && exit 4; exit 0"
	control := "exec 3</dev/tty && test -t 0 && test -t 1 && test -t 2"
	run := func(args ...string) int {
		cmd := exec.Command("/usr/bin/script", append([]string{"-q", "/dev/null"}, args...)...)
		cmd.Env = append(os.Environ(), "CHIDOLI_TOOL_TEST=1")
		cmd.Stdin, _ = os.Open(os.DevNull)
		cmd.Run()
		return cmd.ProcessState.ExitCode()
	}
	if got := run("/bin/sh", "-c", control); got != 0 {
		t.Fatalf("control: status %d; the terminal of script does not work here", got)
	}
	if got := run(os.Args[0], "new-session", "/bin/sh", "-c", probe); got != 1 {
		t.Errorf("status %d, want 1 (no controlling terminal)", got)
	}
	if got := run(os.Args[0], "new-session", "/bin/sh", "-c", "exec 3</dev/null; "+strings.Replace(probe, ": </dev/tty || exit 1; ", "", 1)); got != 0 {
		t.Errorf("status %d, want 0 (no terminal as standard input, output or error)", got)
	}
}

func TestControlFilter(t *testing.T) {
	var b strings.Builder
	f := &controlFilter{to: &b}
	parts := []string{"ok\tline\r\n\x1b]0;x\x07\x1b[31mred\x7f", "\xc2", "\x9b2J caf\xc3", "\xa9 raw\x9b\x9d end \xe2\x82", "\xac\x00 \xc2"}
	for _, part := range parts {
		if n, err := f.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatalf("Write: %d, %v", n, err)
		}
	}
	if err := f.Flush(); err != nil {
		t.Fatal(err)
	}
	if got, want := b.String(), "ok\tline\r\n]0;x[31mred2J caf\u00e9 raw\ufffd\ufffd end \u20ac \ufffd"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNewSessionPassesNoOtherDescriptor(t *testing.T) {
	extra, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	cmd := tool("new-session", "/bin/sh", "-c", "exec 2>/dev/null; (: <&3) && exit 1; exit 0")
	cmd.ExtraFiles = []*os.File{extra} // descriptor 3 of the tool
	if err := cmd.Run(); err != nil {
		t.Errorf("the command could use descriptor 3: %v", err)
	}
	control := exec.Command("/bin/sh", "-c", ": <&3")
	control.ExtraFiles = []*os.File{extra}
	if err := control.Run(); err != nil {
		t.Fatalf("control: %v", err)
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
