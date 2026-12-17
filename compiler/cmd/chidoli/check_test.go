package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
