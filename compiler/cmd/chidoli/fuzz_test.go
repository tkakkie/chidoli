package main

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/fuzzseed"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// FuzzSourceToC checks the in-process part of build against rules 12.3 and 15.6.
func FuzzSourceToC(f *testing.F) {
	fuzzseed.Add(f, "../../../tests", ".chi")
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
				t.Fatalf("unexpected internal error: %s", &internal)
			}
			if err != nil {
				t.Fatalf("in-memory translation failed: %v", err)
			}
			if diagnostic != nil {
				diagnostics[i] = diagnostic.Format(opts.source)
				if i == 0 && (len(diagnostic.Rest) != 0 || diagnostic.More != 0) {
					program, failure, err := loadProgram(opts.source, source, nil)
					if err != nil || failure != nil || len(diagnostic.Rest) >= 20 || diagnostic.More != 0 && len(diagnostic.Rest) != 19 {
						t.Fatalf("invalid report length: %s", diagnostics[i])
					}
					next, last := 0, -1
					p := program.tree
					for j, d := range append([]lexer.Diagnostic{diagnostic.Diagnostic}, diagnostic.Rest...) {
						if d.Code == "E3006" && d.Line == 1 && d.Column == 1 && j == 0 {
							continue // Missing main belongs to no declaration.
						}
						for next < len(p.Decls) && !d.Position.Before(p.Decls[next].Position()) {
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
			compareChecksWithC(t, emittedChecks(t, source), output[0].Bytes())
		}
	})
}

// --checks includes generic bodies even when no use emits them in C.
// Keep the comparison for every ordinary and instantiated function.
func emittedChecks(t *testing.T, source []byte) string {
	t.Helper()
	report := listedChecks(t, string(source))
	if report == "" {
		return report
	}
	program, d, err := loadProgram("a.chi", source, nil)
	if err != nil || d != nil {
		t.Fatalf("loading accepted source: %v, %v", err, d)
	}
	unused := make(map[*ast.Function]bool)
	for _, decl := range program.tree.Decls {
		if fn, ok := decl.(*ast.Function); ok && len(fn.TypeParams) != 0 {
			unused[fn] = true
		}
	}
	if len(unused) == 0 {
		return report
	}
	checked, d := check.AnalyzeForTranslation(program.tree)
	if d != nil {
		t.Fatal(d)
	}
	for fn := range checked.FunctionUses() {
		delete(unused, fn)
	}
	omit := make(map[int]bool)
	for fn := range unused {
		for line := fn.Body.Position().Line; line <= fn.Body.Close.Line; line++ {
			omit[int(line)] = true
		}
	}
	var out strings.Builder
	for row := range strings.Lines(report) {
		line, _, _ := strings.Cut(strings.TrimPrefix(row, "a.chi:"), ":")
		n, err := strconv.Atoi(line)
		if err != nil || !omit[n] {
			out.WriteString(row)
		}
	}
	return out.String()
}
