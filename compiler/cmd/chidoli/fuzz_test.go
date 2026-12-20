package main

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// FuzzSourceToC checks the in-process part of build against rules 12.3 and 15.6.
func FuzzSourceToC(f *testing.F) {
	root := filepath.Join("..", "..", "..", "tests", "v0.0.4")
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || filepath.Ext(path) != ".chi" {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f.Add(source)
		return nil
	}); err != nil {
		f.Fatal(err)
	}
	for _, source := range []string{
		"",
		"\xff",
		"\x80",
		"fn main() {\n    print([1, 2\n",
		"fn main() {\n    let n =",
		`"// /* ; [] \n\t\\\"\u{1F600}"`,
		`"a\"`,
		`"a\\"`,
		`"\u{D800}"`,
		"\"é\xff\"",
		"fn main() {\n    print(\"é\")\n}\n",
		"fn f(xs: ref []i32, ys: mut List[i32]) {\n    g(mut ys[(1 + 2)], xs)\n}\n",
		"fn main() {\n    arena frame(64) {\n        print(\"hi\")\n    }\n}\n",
		"fn main() {\n    f(mut x + (1 + ))\n}\n",
		"union U {\n    C(i32)\n    D\n}\nfn main() {\n    match U.C(1)? {\n        U.C(x) {\n            defer print(x)\n        }\n    }\n}\n",
		"extern \"f\" fn f(x: Result[Option[i32], bool])\ntype T = distinct i32\nfn main() {}\n",
	} {
		f.Add([]byte(source))
	}
	// The function body and print argument contribute two open brackets.
	for _, depth := range []int{254, 255} {
		f.Add([]byte("fn main() {\n    print(" + strings.Repeat("(", depth) +
			"1" + strings.Repeat(")", depth) + ")\n}\n"))
	}

	f.Fuzz(func(t *testing.T, source []byte) {
		opts := options{command: "build", source: "a.chi"}
		var output [2]bytes.Buffer
		var diagnostics [2]string
		for i := range output {
			var internal bytes.Buffer
			var err error
			var diagnostic *check.Diagnostics
			code := recoverInternal(&internal, func() int {
				_, diagnostic, err = sourceToC(opts, source, func() (io.Writer, error) {
					return &output[i], nil
				})
				return 0
			})
			if code != 0 {
				if !strings.HasPrefix(internal.String(), "internal error: pools and handles are not implemented: ") || output[i].Len() != 0 {
					t.Fatalf("unexpected internal error: %s", &internal)
				}
				diagnostics[i] = internal.String()
				continue
			}
			if err != nil {
				t.Fatalf("in-memory translation failed: %v", err)
			}
			if diagnostic != nil {
				diagnostics[i] = diagnostic.Format(opts.source)
				if i == 0 && (len(diagnostic.Rest) != 0 || diagnostic.More != 0) {
					p, failure := parseSource(source)
					if failure != nil || len(diagnostic.Rest) >= 20 || diagnostic.More != 0 && len(diagnostic.Rest) != 19 {
						t.Fatalf("invalid report length: %s", diagnostics[i])
					}
					next, last := 0, -1
					for j, d := range append([]lexer.Diagnostic{diagnostic.Diagnostic}, diagnostic.Rest...) {
						if d.Code == "E3006" && d.Line == 1 && d.Column == 1 && j == 0 {
							continue // Missing main belongs to no declaration.
						}
						for next < len(p.Decls) && p.Decls[next].Position().Line <= d.Line {
							next++
						}
						if next-1 <= last || d.Code == "" || d.Column < 1 {
							t.Fatalf("invalid declaration order: %s", diagnostics[i])
						}
						last = next - 1
					}
				}
				if strings.TrimSpace(diagnostic.Code) == "" || diagnostic.Line < 1 || diagnostic.Column < 1 {
					t.Fatalf("diagnostic missing code or position: %s", diagnostics[i])
				}
			}
		}
		if diagnostics[0] != diagnostics[1] {
			t.Fatalf("nondeterministic diagnostics: %q and %q", diagnostics[0], diagnostics[1])
		}
		if diagnostics[0] == "" && !bytes.Equal(output[0].Bytes(), output[1].Bytes()) {
			t.Fatal("nondeterministic generated C")
		}
		if diagnostics[0] == "" {
			compareChecksWithC(t, listedChecks(t, string(source)), output[0].Bytes())
		}
	})
}
