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

// TestCLINotImplemented checks that a program with `?`, `defer` or `extern`
// runs nothing and ends with one message and an exit code of its own.
func TestCLINotImplemented(t *testing.T) {
	dir := t.TempDir()
	srcs := map[string]string{
		"question.chi": "fn f() -> Option[i64] {\n    let x = Some(1)?\n    return Some(x)\n}\n\nfn main() {\n    print(1)\n}\n",
		"defer.chi":    "fn main() {\n    print(1)\n    defer print(2)\n}\n",
		"extern.chi":   "extern \"abs\" fn absolute(x: i32) -> i32\n\nfn main() {\n    print(1)\n}\n",
	}
	for name, src := range srcs {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := runCLIWithOpts([]string{file}, interp.RunOptions{
			WriteLine: func(b []byte) error {
				_, err := stdout.Write(b)
				return err
			},
		}, &stderr)
		// 0 to 3 and 101 to 104 have other meanings (12.3, 12.5, 11).
		if code != 4 {
			t.Errorf("%s: exit code = %d, want 4", name, code)
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: stdout = %q, want empty", name, stdout.String())
		}
		if lines := strings.Count(stderr.String(), "\n"); lines != 1 || !strings.Contains(stderr.String(), "not implemented yet") {
			t.Errorf("%s: stderr = %q, want one line saying not implemented yet", name, stderr.String())
		}
	}
}
