package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

func TestCLIExits104OnArenaRefusal(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "oom.chi")
	src := `fn main() {
    print(42)
    arena a(64) {
        print(99)
    }
}
`
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := runCLIWithOpts([]string{file}, interp.RunOptions{
		WriteLine: func(b []byte) error {
			_, err := stdout.Write(b)
			return err
		},
		AllocArena: func(int64) ([]byte, error) {
			return nil, errors.New("refused")
		},
		FreeArena: func([]byte) {},
	}, &stderr)
	if code != 104 {
		t.Fatalf("exit code = %d, want 104", code)
	}
	if stdout.String() != "42\n" {
		t.Fatalf("stdout = %q, want %q", stdout.String(), "42\n")
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

// TestCLIExternal checks a run without --replay (12.5): it ends with exit code 2
// and a message instead of the first call of an external function, after the
// arguments of that call are evaluated and with the output written before it.
func TestCLIExternal(t *testing.T) {
	const decls = `extern "abs" fn absolute(x: i32) -> i32

extern "srand" fn seed(x: u32)

extern "ldexp" fn scale(x: f64, by: i32) -> f64

fn show(n: i32) -> i32 {
    print(n)
    return n
}

`
	cases := []struct {
		name, body, stdout, stderr string
		code                       int
	}{
		{"value", "    print(1)\n    print(show(2) + absolute(show(3)))\n    print(4)\n", "1\n2\n3\n", "absolute", 2},
		{"statement", "    defer print(1)\n    seed(5)\n", "", "seed", 2},
		{"registered", "    defer print(1)\n    defer seed(5)\n    defer print(2)\n    print(3)\n", "3\n2\n", "seed", 2},
		{"argument_order", "    print(scale(f64(show(1)), show(2)))\n", "1\n2\n", "scale", 2},
		{"stop_in_second_argument", "    print(scale(f64(show(1)), show(2) / 0))\n", "1\n2\n", "stop[R0102]", 101},
		{"not_called", "    if show(1) == 2 {\n        seed(5)\n    }\n    defer print(2)\n", "1\n2\n", "", 0},
		{"stop_in_argument", "    print(absolute(show(1) / 0))\n", "1\n", "stop[R0102]", 101},
	}
	for _, tc := range cases {
		file := filepath.Join(t.TempDir(), tc.name+".chi")
		if err := os.WriteFile(file, []byte(decls+"fn main() {\n"+tc.body+"}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := runCLIWithOpts([]string{"--virtual-clock", file}, interp.RunOptions{
			WriteLine: func(b []byte) error {
				_, err := stdout.Write(b)
				return err
			},
		}, &stderr)
		if code != tc.code || stdout.String() != tc.stdout {
			t.Errorf("%s: exit code %d, stdout %q, want %d, %q", tc.name, code, stdout.String(), tc.code, tc.stdout)
		}
		if !strings.Contains(stderr.String(), tc.stderr) || (tc.stderr == "") != (stderr.Len() == 0) {
			t.Errorf("%s: stderr %q, want %q in it", tc.name, stderr.String(), tc.stderr)
		}
	}
}

// TestCLIReplay checks --replay on the command line (12.2, 12.5, 18.1, 18.4):
// the options, the path, and the exit codes.
func TestCLIReplay(t *testing.T) {
	const src = `extern "abs" fn absolute(x: i32) -> i32

fn main() {
    print(1)
    print(absolute(-3))
}
`
	rawHash := fmt.Sprintf("%x", sha256.Sum256([]byte(src)))
	progHash := fmt.Sprintf("%x", sha256.Sum256([]byte(rawHash+"\n")))
	head := fmt.Sprintf("chidoli-record v0.1.0\nprogram %s\n", progHash)
	oldHead := fmt.Sprintf("chidoli-record v0.0.7\nprogram %s\n", progHash)
	v6Head := fmt.Sprintf("chidoli-record v0.0.6\nprogram %s\n", progHash)
	nextHead := fmt.Sprintf("chidoli-record v0.1.1\nprogram %s\n", progHash)
	t.Chdir(t.TempDir())
	for name, data := range map[string]string{
		"a.chi":           src,
		"a.rec":           head + "call abs -3 = 3\n",
		"--virtual-clock": head + "call abs -3 = 4\n",
		"b.chi":           head + "call abs -3 = 5\n",
		"misfit.rec":      head + "call abs -4 = 3\n",
		"cut.rec":         head + "call abs -3 = 3",
		"short.rec":       head,
		"left.rec":        head + "call abs -3 = 3\nclock 1\n",
		"bad.rec":         head + "call abs -03 = 3\n",
		"bad_later.rec":   head + "call abs -3 = 3\nclock\n",
		"old.rec":         oldHead + "call abs -3 = 3\n",
		"v6.rec":          v6Head + "call abs -3 = 3\n",
		"next.rec":        nextHead + "call abs -3 = 3\n",
		"empty.rec":       "",
		"secret.rec":      head + "call abs -3 = 3\n",
	} {
		if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(
		os.Mkdir("dir.rec", 0o755),
		os.Symlink("a.rec", "link.rec"),
		os.Symlink("dir.rec", "dirlink.rec"),
		os.Symlink("loop.rec", "loop.rec"),
		syscall.Mkfifo("fifo.rec", 0o644),
		os.Chmod("secret.rec", 0),
	); err != nil {
		t.Fatal(err)
	}
	// Opening the FIFO must not happen (18.1). This writer waits until someone
	// does, so a run that opens it does not hang.
	fifo, err := filepath.Abs("fifo.rec")
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	go func() {
		defer close(opened)
		if f, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
			f.WriteString(head + "call abs -3 = 3\n")
			f.Close()
		}
	}()
	defer func() {
		select {
		case <-opened:
			t.Error("the interpreter opened the FIFO")
		default:
			// Let the writer end.
			if f, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
				<-opened
				f.Close()
			}
		}
	}()
	const usage = "usage error"
	cases := []struct {
		args           string
		code           int
		stdout, stderr string
	}{
		{"a.chi --replay a.rec", 0, "1\n3\n", ""},
		{"--replay a.rec a.chi", 0, "1\n3\n", ""},
		{"--replay link.rec a.chi", 0, "1\n3\n", ""},
		// The next argument is the value, whatever it is.
		{"a.chi --replay --virtual-clock", 0, "1\n4\n", ""},
		{"--replay b.chi a.chi", 0, "1\n5\n", ""},

		{"a.chi --replay misfit.rec", 101, "1\n", "stop[R0601] a.chi:5:11: "},
		{"a.chi --replay cut.rec", 101, "1\n", "stop[R0601] a.chi:5:11: "},
		{"a.chi --replay short.rec", 101, "1\n", "stop[R0601] a.chi:5:11: "},
		{"a.chi --replay left.rec", 101, "1\n3\n", "stop[R0602] a.chi:3:4: "},

		{"a.chi --replay", 2, "", usage},
		{"--replay a.chi", 2, "", usage},
		{"--replay a.rec", 2, "", usage},
		{"a.chi --replay a.rec --replay a.rec", 2, "", usage},
		{"a.chi --replay a.rec --virtual-clock", 2, "", usage},
		{"--virtual-clock --replay a.rec a.chi", 2, "", usage},
		{"a.chi --replay=a.rec", 2, "", usage},
		{"a.chi --record a.rec", 2, "", usage},
		{"a.chi a.rec", 2, "", usage},
		{"a.chi --replay missing.rec", 2, "", usage},
		{"a.chi --replay ", 2, "", usage},
		{"a.chi --replay dir.rec", 2, "", usage},
		{"a.chi --replay dirlink.rec", 2, "", usage},
		{"a.chi --replay loop.rec", 2, "", usage},
		{"a.chi --replay fifo.rec", 2, "", usage},
		{"a.chi --replay /dev/null", 2, "", usage},
		{"a.chi --replay a.chi", 2, "", usage},

		{"a.chi --replay bad.rec", 2, "", usage},
		{"a.chi --replay bad_later.rec", 2, "", usage},
		{"a.chi --replay old.rec", 2, "", usage},
		{"a.chi --replay v6.rec", 2, "", usage},
		{"a.chi --replay next.rec", 2, "", usage},
		{"a.chi --replay empty.rec", 2, "", usage},

		{"a.chi --replay old.rec --record-version v0.0.7", 0, "1\n3\n", ""},
		{"--record-version v0.0.7 a.chi --replay old.rec", 0, "1\n3\n", ""},
		{"a.chi --replay a.rec --record-version v0.1.0", 0, "1\n3\n", ""},
		{"a.chi --replay a.rec --record-version v0.0.7", 2, "", usage},
		{"a.chi --replay old.rec --record-version v0.1.0", 2, "", usage},
		{"a.chi --replay v6.rec --record-version v0.0.6", 2, "", usage},
		{"a.chi --replay next.rec --record-version v0.1.1", 2, "", usage},
		{"a.chi --replay a.rec --record-version", 2, "", usage},
		{"a.chi --replay a.rec --record-version ", 2, "", usage},
		{"a.chi --replay a.rec --record-version v0.1.0 --record-version v0.1.0", 2, "", usage},
		{"a.chi --record-version v0.0.7", 2, "", usage},
	}
	if os.Getuid() != 0 {
		cases = append(cases, struct {
			args           string
			code           int
			stdout, stderr string
		}{"a.chi --replay secret.rec", 2, "", usage})
	}
	run := func(args string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := runCLIWithOpts(strings.Split(args, " "), interp.RunOptions{
			WriteLine: func(b []byte) error {
				_, err := stdout.Write(b)
				return err
			},
		}, &stderr)
		return code, stdout.String(), stderr.String()
	}
	for _, tc := range cases {
		code, stdout, stderr := run(tc.args)
		if code != tc.code || stdout != tc.stdout || !strings.HasPrefix(stderr, tc.stderr) || (tc.stderr == "") != (stderr == "") {
			t.Errorf("%s: exit code %d, stdout %q, stderr %q, want %d, %q, %q", tc.args, code, stdout, stderr, tc.code, tc.stdout, tc.stderr)
		}
	}
	// A record that cannot be copied (18.1).
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	if code, stdout, stderr := run("a.chi --replay a.rec"); code != 2 || stdout != "" || !strings.HasPrefix(stderr, usage) {
		t.Errorf("no temporary directory: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// TestCLIExits103OnUnreadableCopy checks 19.5: it ends as if standard output
// could not be written (12.4), with no message.
func TestCLIExits103OnUnreadableCopy(t *testing.T) {
	var stderr bytes.Buffer
	if code := exitCode(&interp.StopError{IsReadErr: true}, "a.chi", &stderr); code != 103 || stderr.Len() != 0 {
		t.Errorf("exit code %d, stderr %q, want 103 and none", code, stderr.String())
	}
}

// TestCLIPathControlBytes checks 12.5: both the source path and the --replay
// path reject any byte below 0x20 as a usage error, even when the file exists
// and is valid; 0x20 (space) is allowed.
func TestCLIPathControlBytes(t *testing.T) {
	const src = `extern "abs" fn absolute(x: i32) -> i32

fn main() {
    print(absolute(-3))
}
`
	rawHash := fmt.Sprintf("%x", sha256.Sum256([]byte(src)))
	rec := fmt.Sprintf("chidoli-record v0.1.0\nprogram %x\ncall abs -3 = 3\n", sha256.Sum256([]byte(rawHash+"\n")))
	t.Chdir(t.TempDir())
	if err := os.WriteFile("a.chi", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("ok .rec", []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := runCLIWithOpts(args, interp.RunOptions{
			WriteLine: func(b []byte) error {
				_, err := stdout.Write(b)
				return err
			},
		}, &stderr)
		return code, stdout.String(), stderr.String()
	}

	// Space (0x20) is allowed in a replay path.
	if code, stdout, stderr := run("a.chi", "--replay", "ok .rec"); code != 0 || stdout != "3\n" || stderr != "" {
		t.Errorf("replay with space: code=%d stdout=%q stderr=%q, want 0, %q, empty", code, stdout, stderr, "3\n")
	}

	for _, name := range []string{"ctrl\x01.rec", "ctrl\x1f.rec", "ctrl\t.rec", "ctrl\n.rec"} {
		if err := os.WriteFile(name, []byte(rec), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, stdout, stderr := run("a.chi", "--replay", name); code != 2 || stdout != "" || !strings.HasPrefix(stderr, "usage error") || !strings.Contains(stderr, "invalid replay path") {
			t.Errorf("replay %q: code=%d stdout=%q stderr=%q, want 2, empty, usage error / invalid replay path", name, code, stdout, stderr)
		}
	}

	if err := os.Mkdir("dir", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "/", "dir/", "ok .rec/"} {
		if code, stdout, stderr := run("a.chi", "--replay", bad); code != 2 || stdout != "" || !strings.HasPrefix(stderr, "usage error") || !strings.Contains(stderr, "invalid replay path") {
			t.Errorf("replay %q: code=%d stdout=%q stderr=%q, want 2, empty, usage error / invalid replay path", bad, code, stdout, stderr)
		}
	}
	if code, stdout, stderr := run("a.chi", "--replay", "dir"); code != 2 || stdout != "" || !strings.HasPrefix(stderr, "usage error") || !strings.Contains(stderr, "not a regular file") {
		t.Errorf("replay %q: code=%d stdout=%q stderr=%q, want 2, empty, usage error / not a regular file", "dir", code, stdout, stderr)
	}

	badSrc := "bad\x01.chi"
	if err := os.WriteFile(badSrc, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := run(badSrc, "--replay", "ok .rec"); code != 2 || stdout != "" || !strings.HasPrefix(stderr, "usage error") || !strings.Contains(stderr, "invalid source path") {
		t.Errorf("source %q: code=%d stdout=%q stderr=%q, want 2, empty, usage error / invalid source path", badSrc, code, stdout, stderr)
	}
}

// TestCLIUnexpectedPanicExits3 checks that an unexpected panic ends with exit
// code 3 and one internal error line, keeping output printed before the panic.
func TestCLIUnexpectedPanicExits3(t *testing.T) {
	file := filepath.Join(t.TempDir(), "p.chi")
	if err := os.WriteFile(file, []byte("fn main() {\n    print(1)\n    print(2)\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	writes := 0
	code := runCLIWithOpts([]string{file}, interp.RunOptions{
		WriteLine: func(b []byte) error {
			writes++
			if writes == 2 {
				panic("unexpected\nboom")
			}
			_, err := stdout.Write(b)
			return err
		},
	}, &stderr)
	if code != 3 {
		t.Fatalf("exit code = %d, want 3 (stderr=%q)", code, stderr.String())
	}
	if stdout.String() != "1\n" {
		t.Fatalf("stdout = %q, want %q", stdout.String(), "1\n")
	}
	gotErr := stderr.String()
	first, rest, hasNL := strings.Cut(gotErr, "\n")
	if !hasNL || first != "internal: unexpected boom" {
		t.Fatalf("stderr first line = %q, want %q (full=%q)", first, "internal: unexpected boom", gotErr)
	}
	if !strings.Contains(rest, "goroutine ") || !strings.Contains(rest, "main_test.go") {
		t.Fatalf("stderr missing panic stack trace: %q", gotErr)
	}
}

func TestCLINonRegularModuleExits2(t *testing.T) {
	dir := t.TempDir()
	devMain := filepath.Join(dir, "dev.chi")
	if err := os.Symlink("/dev/null", devMain); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := runCLIWithOpts([]string{devMain}, interp.RunOptions{}, &stderr); code != 2 {
		t.Fatalf("main device link: exit code = %d, want 2 (stderr=%q)", code, stderr.String())
	}

	impDir := t.TempDir()
	impMain := filepath.Join(impDir, "main.chi")
	if err := os.WriteFile(impMain, []byte("import helper\n\nfn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(impDir, "helper.chi"), 0o600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := runCLIWithOpts([]string{impMain}, interp.RunOptions{}, &stderr); code != 2 {
		t.Fatalf("imported fifo: exit code = %d, want 2 (stderr=%q)", code, stderr.String())
	}
}

func TestCLIPrintStringWriteErrorExits103(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.chi")
	src := "fn main() {\n    print(\"first\")\n    print(\"second\")\n}\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []string
	var stderr bytes.Buffer
	code := runCLIWithOpts([]string{file}, interp.RunOptions{
		WriteLine: func(b []byte) error {
			got = append(got, string(b))
			return errors.New("write failed")
		},
	}, &stderr)
	if code != 103 {
		t.Fatalf("exit code = %d, want 103 (stderr=%q)", code, stderr.String())
	}
	if len(got) != 1 || got[0] != "first\n" {
		t.Fatalf("writes = %q, want [\"first\\n\"]", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}
