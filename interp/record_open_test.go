//go:build unix

package interp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// subprocessEnv names the test whose case runs in this process, which
	// is then a subprocess of the test binary.
	subprocessEnv = "CHIDOLI_TEST_RECORD_SUBPROCESS"

	// subprocessMark begins the line on which the subprocess writes the error.
	subprocessMark = "OpenRecord error: "
)

// writeOpenTestRecord writes an accepted record of exampleSrc and gives its path.
func writeOpenTestRecord(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.rec")
	if err := os.WriteFile(path, []byte(recordOf(exampleSrc, exampleBody)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// openWithSwap writes a record at a path, and has the path changed by swap
// after the check of OpenRecord (18.1) and before the file is opened. It
// calls OpenRecord in the test goroutine, so nothing uses the hook after the
// test ends.
func openWithSwap(t *testing.T, swap func(path string) error) (*Record, error) {
	t.Helper()
	path := writeOpenTestRecord(t)
	called := false
	recordOpenHook = func(p string) {
		if p != path {
			return
		}
		called = true
		if err := swap(p); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { recordOpenHook = nil })
	rec, err := OpenRecord(path, []byte(exampleSrc))
	if !called {
		if err == nil {
			rec.Close()
		}
		t.Fatal("the hook was not called between the check and the opening")
	}
	return rec, err
}

// TestOpenRecordHookUnset: the hook has no effect outside tests.
func TestOpenRecordHookUnset(t *testing.T) {
	if recordOpenHook != nil {
		t.Fatal("recordOpenHook is set outside tests")
	}
}

// inSubprocess runs the case of the test name in a subprocess of the test
// binary, killed if it does not end within 10 seconds, so that an open that
// blocks does not stay behind in this process; the subprocess must write
// want. It reports whether this process is that subprocess.
func inSubprocess(t *testing.T, name, want string) bool {
	t.Helper()
	if os.Getenv(subprocessEnv) == name {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+name+"$")
	cmd.Env = append(os.Environ(), subprocessEnv+"="+name)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("OpenRecord blocked: the subprocess did not end within 10 seconds\n%s", out)
	}
	if err != nil {
		t.Fatalf("the subprocess failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), subprocessMark+want+"\n") {
		t.Errorf("the subprocess did not report %q\n%s", want, out)
	}
	return false
}

// TestOpenRecordStartsFIFO: a path that names a FIFO at the check of 18.1 is
// an error at once, found without opening the file: the hook between the
// check and the opening is never called. It runs in a subprocess.
func TestOpenRecordStartsFIFO(t *testing.T) {
	if !inSubprocess(t, "TestOpenRecordStartsFIFO", "not a regular file") {
		return
	}
	path := filepath.Join(t.TempDir(), "a.rec")
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Fatal(err)
	}
	called := false
	recordOpenHook = func(string) { called = true }
	t.Cleanup(func() { recordOpenHook = nil })
	rec, err := OpenRecord(path, []byte(exampleSrc))
	if called {
		t.Error("the path was opened after the check found a FIFO")
	}
	if err == nil {
		rec.Close()
		t.Fatal("a FIFO was accepted as the record")
	}
	if _, werr := os.Stdout.WriteString(subprocessMark + err.Error() + "\n"); werr != nil {
		t.Fatal(werr)
	}
	if got, want := err.Error(), "not a regular file"; got != want {
		t.Errorf("error %q, want %q", got, want)
	}
}

// TestOpenRecordBecomesFIFO: a path that names a FIFO after the check of
// 18.1 is an error at once, with no writer on the FIFO, not an endless open.
// It runs in a subprocess.
func TestOpenRecordBecomesFIFO(t *testing.T) {
	if inSubprocess(t, "TestOpenRecordBecomesFIFO", "not a regular file when it was opened") {
		becomesFIFOChild(t)
	}
}

// becomesFIFOChild is the case of TestOpenRecordBecomesFIFO, run in the
// subprocess. It writes the error of OpenRecord on a line of its own.
func becomesFIFOChild(t *testing.T) {
	rec, err := openWithSwap(t, func(path string) error {
		if err := os.Remove(path); err != nil {
			return err
		}
		return syscall.Mkfifo(path, 0o644)
	})
	if err == nil {
		rec.Close()
		t.Fatal("a FIFO was accepted as the record")
	}
	if _, werr := os.Stdout.WriteString(subprocessMark + err.Error() + "\n"); werr != nil {
		t.Fatal(werr)
	}
	if got, want := err.Error(), "not a regular file when it was opened"; got != want {
		t.Errorf("error %q, want %q", got, want)
	}
}

// TestOpenRecordBecomesOtherFile: a path that names another regular file after
// the check of 18.1 is an error, and that file, a record that would be
// accepted with output of its own, is not read as the record.
func TestOpenRecordBecomesOtherFile(t *testing.T) {
	rec, err := openWithSwap(t, func(path string) error {
		other := path + ".other"
		body := "call abs -3 = 7\ncall sqrt 0x4002000000000000 = 0x3ff8000000000000\n"
		if err := os.WriteFile(other, []byte(recordOf(exampleSrc, body)), 0o644); err != nil {
			return err
		}
		return os.Rename(other, path)
	})
	if err == nil {
		rec.Close()
		t.Fatal("a file that was not checked was read as the record")
	}
	if got, want := err.Error(), "the path names a different file from the one checked"; got != want {
		t.Errorf("error %q, want %q", got, want)
	}
}

// TestOpenRecordUnchanged: with the hook set but the path left as it is, the
// regular file opened with O_NONBLOCK is checked, copied and replayed whole.
func TestOpenRecordUnchanged(t *testing.T) {
	rec, err := openWithSwap(t, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	var out []byte
	stop := Run(compileSrc(t, exampleSrc), RunOptions{Replay: rec, WriteLine: func(b []byte) error {
		out = append(out, b...)
		return nil
	}})
	if string(out) != "3\n1.5\n" || stop != nil {
		t.Errorf("output %q, stop %q", out, place(stop))
	}
}
