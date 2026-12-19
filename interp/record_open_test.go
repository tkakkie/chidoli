//go:build unix

package interp

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// openWithSwap writes a record at a path, and has the path changed by swap
// after the check of OpenRecord (18.1) and before the file is opened. It
// fails the test if OpenRecord does not return in good time.
func openWithSwap(t *testing.T, swap func(path string) error) (*Record, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.rec")
	if err := os.WriteFile(path, []byte(recordOf(exampleSrc, exampleBody)), 0o644); err != nil {
		t.Fatal(err)
	}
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
	type result struct {
		rec *Record
		err error
	}
	done := make(chan result, 1)
	go func() {
		rec, err := OpenRecord(path, []byte(exampleSrc))
		done <- result{rec, err}
	}()
	select {
	case r := <-done:
		if !called {
			t.Fatal("the hook was not called between the check and the opening")
		}
		return r.rec, r.err
	case <-time.After(10 * time.Second):
		t.Fatal("OpenRecord blocked")
		return nil, nil
	}
}

// TestOpenRecordHookUnset: the hook has no effect outside tests.
func TestOpenRecordHookUnset(t *testing.T) {
	if recordOpenHook != nil {
		t.Fatal("recordOpenHook is set outside tests")
	}
}

// TestOpenRecordBecomesFIFO: a path that names a FIFO after the check of
// 18.1 is an error at once, with no writer on the FIFO, not an endless open.
func TestOpenRecordBecomesFIFO(t *testing.T) {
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
	if got, want := err.Error(), "the path names another file than the one checked"; got != want {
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
