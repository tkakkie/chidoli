package main

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzSourceToC checks the in-process part of build against rules 12.3 and 15.6.
func FuzzSourceToC(f *testing.F) {
	root := filepath.Join("..", "..", "..", "tests", "v0.0.3")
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
		opts := options{command: "build", source: "fuzz.chi"}
		var output [2]bytes.Buffer
		var diagnostics [2]string
		for i := range output {
			_, diagnostic, err := sourceToC(opts, source, func() (io.Writer, error) {
				return &output[i], nil
			})
			if err != nil {
				t.Fatalf("in-memory translation failed: %v", err)
			}
			if diagnostic != nil {
				diagnostics[i] = diagnostic.Format(opts.source)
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
	})
}
