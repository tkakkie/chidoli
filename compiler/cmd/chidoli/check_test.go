package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const nestedGlobalCopy = `let nested: [3][2]i32 = filled(copy(base))
let base: [2]i32 = [1, 2]
fn main() {}
`

func TestCheckNestedGlobalCopy(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := checkSource(options{source: "a.chi"}, []byte(nestedGlobalCopy), &stdout, &stderr)
	if want := "a.chi:1:32: copy of 8 bytes\n"; code != 0 || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q; want exit 0 and stdout %q", code, &stdout, &stderr, want)
	}
}

func TestCheckBrokenStdoutPipe(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "chidoli")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build chidoli: %v\n%s", err, out)
	}
	path := filepath.Join(dir, "a.chi")
	if err := os.WriteFile(path, []byte(nestedGlobalCopy), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(bin, "check", path)
	cmd.Stdout, cmd.Stderr = writer, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.HasPrefix(stderr.String(), "usage error: cannot write standard output:") {
		t.Fatalf("got %v and stderr %q, want exit 2 for unwritable stdout", err, &stderr)
	}
}

func TestCheckReport(t *testing.T) {
	opts := options{source: "a.chi", checks: true}
	t.Run("notices", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := checkSource(opts, []byte(checksExample), &stdout, &stderr)
		want := "a.chi:5:13: overflow check\na.chi:8:12: bounds check\n"
		if code != 0 || stdout.String() != want || stderr.Len() != 0 {
			t.Fatalf("exit %d, stdout %q, stderr %q; want exit 0 and stdout %q", code, &stdout, &stderr, want)
		}
	})
	t.Run("diagnostics", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		source := "fn main() {\n    print(missing)\n}\n\nlet x: f32 = 1\n"
		code := checkSource(opts, []byte(source), &stdout, &stderr)
		want := "error[E3001] a.chi:2:11: undefined name missing\n" +
			"error[E4001] a.chi:5:14: integer literal requires an integer type\n" +
			"help: Write `1.0` for a float.\n"
		if code != 1 || stdout.Len() != 0 || stderr.String() != want {
			t.Fatalf("exit %d, stdout %q, stderr %q; want exit 1 and stderr %q", code, &stdout, &stderr, want)
		}
	})
}

// Rule 12.11 includes only the gaps and trailing padding of each declared
// type, with the group ordered by its header among the other notices.
func TestCheckLayout(t *testing.T) {
	const source = `struct Datum {
    flag: u8
    value: f64
}

let base: [2]i32 = zeroed()
let dup: [2]i32 = copy(base)

struct Table {
    item: Datum
    rows: Pool[Datum]
}

union Value {
    Empty
    Small(u8)
    Large(Datum)
}

union State {
    Ready
}

struct Padded {
    value: f64
    flag: u8
}

union Payload {
    Float(f64)
    Bytes([9]u8)
}

fn main() {
    print(base[clock_ns()])
}
`
	const want = `a.chi:1:8: struct Datum: size 16, alignment 8, padding 7
a.chi:2:5:   field flag: offset 0, size 1
a.chi:3:5:   field value: offset 8, size 8
a.chi:7:19: copy of 8 bytes
a.chi:9:8: struct Table: size 56, alignment 8, padding 0
a.chi:10:5:   field item: offset 0, size 16
a.chi:11:5:   field rows: offset 16, size 40
a.chi:14:7: union Value: size 24, alignment 8, padding 4
a.chi:15:5:   case Empty: no payload
a.chi:16:5:   case Small: offset 8, size 1
a.chi:17:5:   case Large: offset 8, size 16
a.chi:20:7: union State: size 4, alignment 4, padding 0
a.chi:21:5:   case Ready: no payload
a.chi:24:8: struct Padded: size 16, alignment 8, padding 7
a.chi:25:5:   field value: offset 0, size 8
a.chi:26:5:   field flag: offset 8, size 1
a.chi:29:7: union Payload: size 24, alignment 8, padding 11
a.chi:30:5:   case Float: offset 8, size 8
a.chi:31:5:   case Bytes: offset 8, size 9
`
	for _, tc := range []struct {
		name, source, want string
		args               []string
	}{
		{"layout only", source, want, []string{"check", "--layout", "a.chi"}},
		{"layout and checks", source, want + "a.chi:35:15: bounds check\n", []string{"check", "--layout", "a.chi", "--checks"}},
		{"no notices", "fn main() {}\n", "", []string{"check", "--layout", "a.chi", "--checks"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := parseOptions(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := checkSource(opts, []byte(tc.source), &stdout, &stderr)
			if code != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, &stderr, &stdout, tc.want)
			}
		})
	}
}

func TestLayoutFlagUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"build", "--layout", "a.chi"}, `unknown option "--layout"`},
		{[]string{"run", "--layout", "a.chi"}, `unknown option "--layout"`},
		{[]string{"fmt", "--layout", "a.chi"}, `unknown option "--layout"`},
		{[]string{"check", "--layout", "--layout", "a.chi"}, "repeated option --layout"},
	} {
		if _, err := parseOptions(tc.args); err == nil || err.Error() != tc.want {
			t.Errorf("parseOptions(%q) error = %v, want %q", tc.args, err, tc.want)
		}
	}
}

type checkOutputFunc func([]byte) (int, error)

func (write checkOutputFunc) Write(p []byte) (int, error) {
	return write(p)
}

func TestCheckReportWriteError(t *testing.T) {
	notice := check.Notice{Position: lexer.Position{Line: 1, Column: 1}, Text: "copy of 8 bytes"}
	for _, tc := range []struct {
		name  string
		lines int
	}{
		{name: "final flush", lines: 1},
		{name: "buffer fills", lines: 4_096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const prefix = "a.chi:1"
			var written, stderr bytes.Buffer
			stdout := checkOutputFunc(func(p []byte) (int, error) {
				n, _ := written.Write(p[:min(len(p), len(prefix)-written.Len())])
				return n, errors.New("output failed")
			})
			code := writeCheckNotices("a.chi", nil, slices.Repeat([]check.Notice{notice}, tc.lines), stdout, &stderr)
			want := "usage error: cannot write standard output: output failed\n"
			if code != 2 || written.String() != prefix || stderr.String() != want {
				t.Fatalf("exit %d, stdout %q, stderr %q; want exit 2, stdout %q, stderr %q",
					code, &written, &stderr, prefix, want)
			}
		})
	}
}

func TestCheckReportFlushesOnPanic(t *testing.T) {
	notice := check.Notice{Position: lexer.Position{Line: 1, Column: 1}, Text: "copy of 8 bytes"}
	var written, stderr bytes.Buffer
	var pending string
	stdout := checkOutputFunc(func(p []byte) (int, error) {
		if pending == "" {
			pending = string(p)
			panic("forced output panic")
		}
		return written.Write(p)
	})
	code := recoverInternal(&stderr, func() int {
		return writeCheckNotices("a.chi", nil, slices.Repeat([]check.Notice{notice}, 4_096), stdout, &stderr)
	})
	if code != 3 || stderr.String() != "internal error: forced output panic\n" {
		t.Fatalf("exit %d, stderr %q; want exit 3 and the panic message", code, &stderr)
	}
	if pending == "" || written.String() != pending {
		t.Fatalf("flushed %d of %d pending bytes before recovery", written.Len(), len(pending))
	}
}

func BenchmarkCheckReport(b *testing.B) {
	notices := make([]check.Notice, 340_000)
	for i := range notices {
		notices[i] = check.Notice{
			Position: lexer.Position{Line: int32(i + 1), Column: 12},
			Text:     "bounds check",
		}
	}
	out, err := os.Create(filepath.Join(b.TempDir(), "report"))
	if err != nil {
		b.Fatal(err)
	}
	defer out.Close()
	for b.Loop() {
		if _, err := out.Seek(0, io.SeekStart); err != nil {
			b.Fatal(err)
		}
		if code := writeCheckNotices("a.chi", nil, notices, out, os.Stderr); code != 0 {
			b.Fatalf("writing report exited %d", code)
		}
	}
}
