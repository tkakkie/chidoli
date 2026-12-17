package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
