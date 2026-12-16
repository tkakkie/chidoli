package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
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
