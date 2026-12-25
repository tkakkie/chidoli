package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
)

func loadProgram(path string, source []byte, info os.FileInfo) (programSource, *check.Diagnostics, error) {
	return new(programLoader).loadProgram(path, source, info)
}

func sourceToC(opts options, source []byte, openC func() (io.Writer, error)) (map[string]int64, *check.Diagnostics, error) {
	loader := programLoader{hashRecord: opts.record != "" || opts.replay != ""}
	program, diagnostic, err := loader.loadProgram(opts.source, source, nil)
	if diagnostic != nil || err != nil {
		return nil, diagnostic, err
	}
	frames, diagnostic, err := translateSource(opts, program, nil, openC)
	return frames.Costs, diagnostic, err
}

func compileSource(opts options, source []byte, outputs *buildOutputs, stderr io.Writer, signals interrupts) int {
	loader := programLoader{hashRecord: opts.record != "" || opts.replay != ""}
	program, diagnostic, err := loader.loadProgram(opts.source, source, nil)
	if err != nil {
		return usage(stderr, err)
	}
	if diagnostic != nil {
		fmt.Fprintln(stderr, diagnostic.Format(opts.source))
		return 1
	}
	return compileProgram(opts, program, nil, outputs, stderr, signals)
}

func TestPoolInsertCLI(t *testing.T) {
	bin := testCLI(t)
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "main.chi"), `fn main() {
    arena storage(1024) {
        var p: Pool[i32] = alloc_pool(mut storage, 4)
        let h = insert(mut p, 1)
        print(h == h)
    }
}
`, 0600)
	if out, err := testCommand(t, bin, "check", path).CombinedOutput(); err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	cPath, exe := filepath.Join(dir, "main.c"), filepath.Join(dir, "main")
	if out, err := testCommand(t, bin, "build", "--emit-c", cPath, "-o", exe, path).CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, output := range []string{cPath, exe} {
		info, err := os.Stat(output)
		if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			t.Fatalf("build output %s is not a nonempty regular file", output)
		}
		if output == exe && info.Mode().Perm()&0100 == 0 {
			t.Fatalf("build output %s is not executable", output)
		}
	}
	var stderr bytes.Buffer
	cmd := testCommand(t, bin, "run", path)
	cmd.Stderr = &stderr
	if out, err := cmd.Output(); err != nil || string(out) != "true\n" {
		t.Fatalf("run: got %v, stdout %q and stderr %q, want exit 0 and stdout %q", err, out, &stderr, "true\n")
	}
}

func TestDiagnosticsBeforeCodegen(t *testing.T) {
	for _, tc := range []struct{ source, code, at, diagnostic string }{
		{"fn main() {\n    clear(mut a)\n}", "E3001", "2:15", "undefined name a"},
		{"let x: [is_utf8(a)]i32\nfn main() {}", "E7002", "1:9", "not allowed in a constant expression"},
		{"fn f(x: ref []i32) {}\nlet b = +", "E2001", "2:9", "expected an expression"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "main.chi")
			want := fmt.Sprintf("error[%s] %s:%s: %s", tc.code, path, tc.at, tc.diagnostic)
			opts := options{command: "run", source: path}
			_, diagnostic, err := sourceToC(opts, []byte(tc.source), func() (io.Writer, error) {
				t.Fatal("opened C output for a rejected program")
				return nil, nil
			})
			if err != nil || diagnostic == nil || diagnostic.Format(path) != want {
				t.Fatalf("got diagnostic %+v and error %v, want %q", diagnostic, err, want)
			}
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			if code := recoverInternal(&stderr, func() int { return run([]string{"run", path}, &stderr) }); code != 1 || stderr.String() != want+"\n" {
				t.Fatalf("got exit %d and stderr %q, want exit 1 and %q", code, stderr.String(), want+"\n")
			}
		})
	}
}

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
			args := []string{command, path}
			success, stop := 101, "stop[R0102] "+path+":2:13:"
			if command == "build" {
				args = append(args, "-o", filepath.Join(t.TempDir(), "main"))
				success, stop = 0, ""
			}
			for _, test := range []struct {
				source string
				code   int
				stderr string
			}{
				{"fn main() {\n    print(1 / 0)\n}", success, stop},
				{"fn main() {\n    print(missing)\n}", 1, "error[E3001] " + path + ":2:11:"},
				{"let x: f32 = 1\nfn main() {}", 1, "error[E4001] " + path + ":1:14: integer literal requires an integer type\nhelp: Write `1.0` for a float.\n"},
				{"let x = ;\nfn main() {}", 1, "error[E1005] " + path + ":1:9:"},
				{"let x = \n", 1, "error[E2001] " + path + ":2:1:"},
			} {
				if err := os.WriteFile(path, []byte(test.source), 0600); err != nil {
					t.Fatal(err)
				}
				var stderr bytes.Buffer
				code := recoverInternal(&stderr, func() int { return run(args, &stderr) })
				if code != test.code || !strings.HasPrefix(stderr.String(), test.stderr) {
					t.Errorf("source %q: got exit %d and stderr %q, want exit %d and %q", test.source, code, stderr.String(), test.code, test.stderr)
				}
			}
		})
	}
}

// Section 13.5 specifies the meaning of each help line. Pin the compiler's
// wording as rendered on stderr.
func TestSettledDiagnosticHelp(t *testing.T) {
	const operatorHelp = "Break the line after the operator, not before it."
	const listHelp = "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."
	const ifHelp = "`if` is a statement. Use `select(c, a, b)`, or assign or return in both branches."
	for _, tc := range []struct{ name, source, code, help string }{
		{"leading operator", "let x = 1\n+ 2", "E2007", operatorHelp},
		{"leading dot", "fn main() {\n    let x = a\n    .len\n}", "E2007", operatorHelp},
		{"line break inside group", "let x = (1\n    + 2)", "E2007", listHelp},
		{"line break inside list", "let x = f(\n    1\n)", "E2007", listHelp},
		{"closing bracket after element", "let x = [\n    1,]", "E2007", listHelp},
		{"multiline empty list", "let x = f(\n)", "E2007", listHelp},
		{"if initializer", "let x = if c {\n}", "E2009", ifHelp},
		{"return if", "fn main() {\n    return if c {\n    }\n}", "E2009", ifHelp},
		{"if operand", "let x = (if c {\n})", "E2009", ifHelp},
		{"hexadecimal float suggestion", "let x: f32 = 0x10\nfn main() {}", "E4001", "Write `16.0` for a float."},
		{"signed binary float suggestion", "let x: f64 = -0b1_0000\nfn main() {}", "E4001", "Write `-16.0` for a float."},
		{"inferred float suggestion", "let x = 1 + 2.0\nfn main() {}", "E4001", "Write `1.0` for a float."},
		{"function name suggestion", "fn updateParticles() {}\nfn main() {}", "E3003", "Names other than those of types and cases are snake_case. Write `update_particles`."},
		{"type name suggestion", "struct particle_set {\n    size: i32\n}\nfn main() {}", "E3004", "Names of types and cases are PascalCase. Write `ParticleSet`."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "source.chi")
			if err := os.WriteFile(path, []byte(tc.source+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			code := run([]string{"run", path}, &stderr)
			first, rest, _ := strings.Cut(stderr.String(), "\n")
			if code != 1 || !strings.HasPrefix(first, "error["+tc.code+"] ") || rest != "help: "+tc.help+"\n" {
				t.Fatalf("exit %d and stderr %q, want exit 1, %s, and help %q", code, stderr.String(), tc.code, tc.help)
			}
		})
	}
}

// Rule 12.2 requires a nonempty stem and the .chi suffix. Rule 13.1
// excludes control bytes from the source path.
func TestSourceNameUsageError(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"source.txt", ".chi", "control\x1f.chi"} {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte("fn main() {}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, command := range []string{"build", "run", "check", "fmt"} {
			t.Run(command+"/"+name, func(t *testing.T) {
				var stderr bytes.Buffer
				if code := run([]string{command, path}, &stderr); code != 2 ||
					!strings.Contains(stderr.String(), "valid .chi source path") {
					t.Fatalf("exit %d and stderr %q, want source-name usage error", code, stderr.String())
				}
			})
		}
	}
}
