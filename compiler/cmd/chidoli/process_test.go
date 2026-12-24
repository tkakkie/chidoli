package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func testCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "chidoli")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build chidoli: %v\n%s", err, out)
	}
	return bin
}

func testCommandContext(t *testing.T) context.Context {
	t.Helper()
	// Allow for slow CI machines and bound the wait for a stuck command.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func testCommand(t *testing.T, bin string, args ...string) *exec.Cmd {
	t.Helper()
	return exec.CommandContext(testCommandContext(t), bin, args...)
}

func testFile(t *testing.T, path, data string, mode os.FileMode) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkExit(t *testing.T, err error, want int) {
	t.Helper()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != want {
		t.Errorf("got %v, want exit %d", err, want)
	}
}

func checkAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s: expected no file, got %v", path, err)
	}
}

func TestSourceFIFOUsageError(t *testing.T) {
	bin := testCLI(t)
	fifo := filepath.Join(t.TempDir(), "f.chi")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	checkExit(t, testCommand(t, bin, "run", fifo).Run(), 2)
}

func TestClosedStderr(t *testing.T) {
	bin := testCLI(t)
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "bad.chi"), "let x = ;\n", 0600)
	output := filepath.Join(dir, "out")
	for _, command := range []string{"build", "run", "fmt"} {
		t.Run(command, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			args := []string{command, source}
			if command == "build" {
				args = append(args, "-o", output)
			}
			cmd := testCommand(t, bin, args...)
			cmd.Stderr = w
			checkExit(t, cmd.Run(), 1)
			checkAbsent(t, output)
		})
	}
}

// The compiler fixture either blocks as CC or writes an executable that
// blocks after launch. A minimal stack report lets the latter reach run.
func signalTestCompiler(t *testing.T) {
	t.Helper()
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHIDOLI_SIGNAL_HELPER", helper)
	cc := testFile(t, filepath.Join(t.TempDir(), "cc"), `#!/bin/sh
set -eu
if [ "$1" = --version ]; then echo "clang version fixture"; exit 0; fi
if [ "$CHIDOLI_SIGNAL_CASE" = compiler ]; then
    exec "$CHIDOLI_SIGNAL_HELPER" -test.run='^TestSignalChild$'
fi
while [ "$1" != -o ]; do shift; done
cat > "$2" <<'PROGRAM'
#!/bin/sh
if [ "$CHIDOLI_SIGNAL_CASE" = pipe ]; then
    kill -PIPE "$$"
    exit 47
fi
exec "$CHIDOLI_SIGNAL_HELPER" -test.run='^TestSignalChild$'
PROGRAM
chmod +x "$2"
printf 'main.chi:1:chdu_main\t0\tstatic\n' > "$2.su"
`, 0700)
	t.Setenv("CC", cc)
}

func TestSignalChild(t *testing.T) {
	if os.Getenv("CHIDOLI_SIGNAL_HELPER") == "" {
		return
	}
	var received chan os.Signal
	if os.Getenv("CHIDOLI_SIGNAL_CASE") == "handled" {
		received = make(chan os.Signal, 1)
		signal.Notify(received, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	}
	// Publish readiness after installing any signal handlers.
	if _, err := fmt.Println(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if received != nil {
		<-received
		os.Exit(47)
	}
	// A pending timer keeps the runtime from declaring a deadlock while
	// this process waits for the default signal action to terminate it.
	for {
		time.Sleep(time.Hour)
	}
}

func TestInterruptedCommand(t *testing.T) {
	bin := testCLI(t)
	signalTestCompiler(t)
	source := testFile(t, filepath.Join(t.TempDir(), "main.chi"), "fn main() {}\n", 0600)
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		for _, tc := range []struct{ command, child string }{
			{"build", "compiler"}, {"run", "compiler"}, {"run", "program"}, {"run", "handled"},
		} {
			t.Run(sig.String()+"/"+tc.command+"/"+tc.child, func(t *testing.T) {
				t.Setenv("CHIDOLI_SIGNAL_CASE", tc.child)
				tmp := t.TempDir()
				t.Setenv("TMPDIR", tmp)
				output := filepath.Join(t.TempDir(), "out")
				args := []string{tc.command, source}
				if tc.command == "build" {
					args = append(args, "-o", output)
				}
				ctx := testCommandContext(t)
				cmd := exec.CommandContext(ctx, bin, args...)
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				defer writer.Close()
				deadline, _ := ctx.Deadline()
				if err := reader.SetReadDeadline(deadline); err != nil {
					t.Fatal(err)
				}
				cmd.Stdout, cmd.Stderr = writer, writer
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if cmd.ProcessState == nil {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
					}
				}()
				writer.Close()
				var pid int
				if _, err := fmt.Fscanln(bufio.NewReader(reader), &pid); err != nil || pid <= 0 {
					t.Fatalf("waiting for child PID: %d, %v", pid, err)
				}
				defer func() {
					if err := syscall.Kill(pid, 0); err == nil {
						_ = syscall.Kill(pid, syscall.SIGKILL)
						t.Errorf("child %d still running after chidoli exited", pid)
					}
				}()
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
				want := 128 + int(sig)
				if tc.child == "handled" {
					want = 47
				}
				checkExit(t, cmd.Wait(), want)
				if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
					t.Errorf("temporary directory not cleared: %v, %v", entries, err)
				}
				checkAbsent(t, output)
			})
		}
	}
}

func TestBuildInheritsIgnoredSIGINT(t *testing.T) {
	bin := testCLI(t)
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
	output := filepath.Join(dir, "out")
	cc := testFile(t, filepath.Join(dir, "cc"), `#!/bin/sh
set -eu
if [ "$1" = --version ]; then echo "clang version fixture"; exit 0; fi
kill -INT "$$"
kill -INT "$PPID"
while [ "$1" != -o ]; do shift; done
printf 'compiled' > "$2"
printf 'main.chi:1:chdu_main\t0\tstatic\n' > "$2.su"
`, 0700)
	t.Setenv("CC", cc)
	cmd := testCommand(t, "/bin/sh", "-c", `trap '' INT; exec "$@"`, "sh", bin, "build", source, "-o", output)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build with ignored SIGINT: %v, %s", err, data)
	}
	requireFileContents(t, output, "compiled")
}

func TestBuildReportsSignalDuringOutputWrite(t *testing.T) {
	ch := make(chan os.Signal, 1)
	if code := interrupts(ch).finishBuild(os.Stderr, func() error {
		ch <- syscall.SIGTERM
		return nil
	}); code != 143 {
		t.Errorf("exit %d, want 143", code)
	}
}

func TestInterruptedBuildRetriesTemporaryDirectoryCleanup(t *testing.T) {
	calls := 0
	removeBuildDir(func() error {
		calls++
		if calls < 3 {
			return syscall.ENOTEMPTY
		}
		return nil
	}, true)
	if calls != 3 {
		t.Errorf("removal attempted %d times, want 3", calls)
	}
}

func TestRunChildStartsWithDefaultSIGPIPE(t *testing.T) {
	bin := testCLI(t)
	signalTestCompiler(t)
	t.Setenv("CHIDOLI_SIGNAL_CASE", "pipe")
	source := testFile(t, filepath.Join(t.TempDir(), "main.chi"), "fn main() {}\n", 0600)
	output, err := testCommand(t, bin, "run", source).CombinedOutput()
	if len(output) != 0 {
		t.Errorf("unexpected output: %s", output)
	}
	checkExit(t, err, 128+int(syscall.SIGPIPE))
}
