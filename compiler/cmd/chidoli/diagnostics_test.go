package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSeveralErrorsCommands(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.chi")
	const source = "fn main() {\n    print(missing)\n}\n\nlet x: f32 = 1\n"
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("error[E3001] %s:2:11: undefined name missing\nerror[E4001] %s:5:14: integer literal requires an integer type\nhelp: Write `1.0` for a float.\n", path, path)
	for _, args := range [][]string{{"check", path}, {"build", path, "-o", filepath.Join(dir, "out")}, {"run", path}, {"fmt", "--check", path}} {
		var stderr bytes.Buffer
		code := run(args, &stderr)
		if args[0] == "fmt" {
			if code != 0 || stderr.Len() != 0 {
				t.Errorf("fmt: %d %s", code, &stderr)
			}
		} else if code != 1 || stderr.String() != want {
			t.Errorf("%v: %d %q, want 1 %q", args, code, &stderr, want)
		}
	}
}
