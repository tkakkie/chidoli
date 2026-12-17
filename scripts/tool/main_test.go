package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary is the tool when this variable is set.
func TestMain(m *testing.M) {
	// supervise starts its own program again as the anchor.
	anchor := len(os.Args) == 3 && os.Args[1] == "anchor"
	if anchor && os.Getenv("CHIDOLI_TEST_NO_ANCHOR") != "" {
		os.Exit(1)
	}
	if path := os.Getenv("CHIDOLI_TEST_SLOW_ANCHOR"); anchor && path != "" {
		slowAnchor(path, os.Getenv("CHIDOLI_TEST_SLOW_ANCHOR_JOINS") != "")
	}
	if wait, err := time.ParseDuration(os.Getenv("CHIDOLI_TEST_ANCHOR_WAIT")); err == nil {
		anchorWait = wait
	}
	if anchor || os.Getenv("CHIDOLI_TOOL_TEST") != "" {
		os.Unsetenv("CHIDOLI_TOOL_TEST")
		main()
	}
	os.Exit(m.Run())
}

// slowAnchor is an anchor that never answers, in the command's process group
// or still outside it. It writes its PID to the file. After a minute it fails,
// and the supervisor with it (2), if nothing else has ended the wait.
func slowAnchor(path string, joins bool) {
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	if joins {
		group, err := strconv.Atoi(os.Args[2])
		if err != nil || syscall.Setpgid(0, group) != nil {
			os.Exit(1)
		}
	}
	if os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600) != nil {
		os.Exit(1)
	}
	time.Sleep(time.Minute)
	os.Exit(1)
}

func tool(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "CHIDOLI_TOOL_TEST=1")
	return cmd
}

// onFile runs the tool with the file as its descriptor 3.
func onFile(t *testing.T, f *os.File, args ...string) int {
	t.Helper()
	cmd := tool(args...)
	cmd.ExtraFiles = []*os.File{f}
	return status(t, cmd.Run())
}

func status(t *testing.T, err error) int {
	t.Helper()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0
}

func open(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestLockBelongsToTheOpenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard")
	a, b := open(t, path), open(t, path)
	want := func(f *os.File, code int, args ...string) {
		t.Helper()
		if got := onFile(t, f, args...); got != code {
			t.Fatalf("%v: exit %d, want %d", args, got, code)
		}
	}
	want(a, 0, "lock", "3", "0") // outlives the process that took it
	want(b, 122, "lock", "3", "0")
	want(a, 0, "unlock", "3")
	want(b, 0, "lock", "3", "0")
	want(a, 122, "lock", "3", "0")
	b.Close() // no process has it open: free without an unlock
	want(a, 0, "lock", "3", "0")
}

func TestLockWaits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard")
	a, b := open(t, path), open(t, path)
	if got := onFile(t, a, "lock", "3", "0"); got != 0 {
		t.Fatalf("exit %d", got)
	}
	start := time.Now()
	if got := onFile(t, b, "lock", "3", "1"); got != 122 {
		t.Fatalf("exit %d, want 122", got)
	}
	if d := time.Since(start); d < time.Second {
		t.Fatalf("gave up after %v", d)
	}
	time.AfterFunc(500*time.Millisecond, func() { a.Close() })
	if got := onFile(t, b, "lock", "3", "30"); got != 0 {
		t.Fatalf("exit %d, want the lock once it is free", got)
	}
}

func TestFailuresAreNotBusy(t *testing.T) {
	for _, args := range [][]string{
		{}, {"other"}, {"lock", "3"}, {"lock", "x", "0"}, {"lock", "-1", "0"}, {"lock", "99", "0"},
		{"unlock", "99"}, {"default-signals"}, {"default-signals", "no-such-command-here"},
		{"kill-after", "0", "0"}, {"kill-after", "0", "-1"},
	} {
		if got := status(t, tool(args...).Run()); got != 2 {
			t.Errorf("%v: exit %d, want 2", args, got)
		}
	}
}

// A shell that ignores the signals starts the tool, which starts a shell
// that sends itself each one.
func TestDefaultSignals(t *testing.T) {
	for name, sig := range map[string]syscall.Signal{
		"HUP": syscall.SIGHUP, "INT": syscall.SIGINT, "QUIT": syscall.SIGQUIT, "TERM": syscall.SIGTERM,
	} {
		for _, with := range []bool{false, true} {
			prefix := ""
			if with {
				prefix = `"$0" default-signals `
			}
			cmd := exec.Command("sh", "-c", `trap "" HUP INT QUIT TERM; exec `+prefix+`sh -c 'kill -`+name+` $$; echo alive'`, os.Args[0])
			cmd.Env = append(os.Environ(), "CHIDOLI_TOOL_TEST=1")
			out, err := cmd.Output()
			if !with {
				if strings.TrimSpace(string(out)) != "alive" {
					t.Errorf("%s: not ignored without the tool: %q, %v", name, out, err)
				}
				continue
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != sig {
				t.Errorf("%s: %q, %v; want the command ended by the signal", name, out, err)
			}
		}
	}
}

func TestDefaultSignalsPassesArguments(t *testing.T) {
	out, err := tool("default-signals", "printf", "<%s>", "a b", "", "*").Output()
	if err != nil || string(out) != "<a b><><*>" {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestKillAfter(t *testing.T) {
	victim := exec.Command("sleep", "60")
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	killer := tool("kill-after", "1", strconv.Itoa(victim.Process.Pid))
	if err := killer.Start(); err != nil {
		t.Fatal(err)
	}
	err := victim.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("%v; want a kill", err)
	}
	if d := time.Since(start); d < time.Second {
		t.Fatalf("killed after %v", d)
	}
	if err := killer.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestReady(t *testing.T) {
	out, err := tool("ready").Output()
	if err != nil || string(out) != "ready\n" {
		t.Fatalf("%q, %v", out, err)
	}
	null, err := os.Open(os.DevNull) // for reading, so nothing can be written
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	cmd := tool("ready")
	cmd.Stdout = null
	if got := status(t, cmd.Run()); got != 2 {
		t.Fatalf("exit %d without an output, want 2", got)
	}
}
