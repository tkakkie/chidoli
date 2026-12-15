package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoverInternal(t *testing.T) {
	var stderr bytes.Buffer
	code := recoverInternal(&stderr, func() int { panic("forced phase panic") })
	if code != 3 || stderr.String() != "internal error: forced phase panic\n" {
		t.Fatalf("got exit %d and stderr %q", code, stderr.String())
	}
}

func TestCheckerPhases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.chi")
	for _, command := range []string{"build", "run"} {
		t.Run(command, func(t *testing.T) {
			for _, test := range []struct {
				source string
				code   int
				stderr string
			}{
				{"fn main() {\n    print(1 / 0)\n}", 3, "internal error: not implemented yet: initialization and flow\n"},
				{"fn main() {\n    print(missing)\n}", 1, "error[E3001] " + path + ":2:11:"},
				{"let x: f32 = 1\nfn main() {}", 1, "error[E4001] " + path + ":1:14: integer literal requires an integer type\nhelp: Write `1.0` for a float.\n"},
				{"let x = ;\nfn main() {}", 1, "error[E1005] " + path + ":1:9:"},
				{"let x = \n", 1, "error[E2001] " + path + ":2:1:"},
			} {
				if err := os.WriteFile(path, []byte(test.source), 0600); err != nil {
					t.Fatal(err)
				}
				var stderr bytes.Buffer
				code := recoverInternal(&stderr, func() int { return run([]string{command, path}, &stderr) })
				if code != test.code || !strings.HasPrefix(stderr.String(), test.stderr) {
					t.Errorf("source %q: got exit %d and stderr %q, want exit %d and %q", test.source, code, stderr.String(), test.code, test.stderr)
				}
			}
		})
	}
}
