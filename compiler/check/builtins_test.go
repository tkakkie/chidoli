package check

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"testing"
)

func TestBuiltinSwitches(t *testing.T) {
	for _, test := range []struct {
		file, function string
		includes       func(string, builtin) bool
	}{
		{"body_calls.go", "builtinCall", func(name string, b builtin) bool { return !b.constant }},
		{"composite.go", "constantBuiltinCall", func(name string, b builtin) bool { return b.constant }},
		// The built-in table is private, so this test stays in check and reads the generator's source as text.
		{"../cgen/cops.go", "callCode", func(string, builtin) bool { return true }},
	} {
		t.Run(test.function, func(t *testing.T) {
			source, err := parser.ParseFile(token.NewFileSet(), test.file, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			handled := make(map[string]bool)
			for _, decl := range source.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name.Name != test.function {
					continue
				}
				for _, stmt := range fn.Body.List {
					sw, ok := stmt.(*ast.SwitchStmt)
					if !ok {
						continue
					}
					for _, stmt := range sw.Body.List {
						for _, label := range stmt.(*ast.CaseClause).List {
							literal, ok := label.(*ast.BasicLit)
							if !ok || literal.Kind != token.STRING {
								t.Fatalf("expected a builtin name, got %T", label)
							}
							name, err := strconv.Unquote(literal.Value)
							if err != nil {
								t.Fatal(err)
							}
							handled[name] = true
						}
					}
				}
			}
			for _, name := range slices.Sorted(maps.Keys(builtins)) {
				if test.includes(name, builtins[name]) && !handled[name] {
					t.Errorf("%q has no switch case", name)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(handled)) {
				if b, ok := builtins[name]; !ok || !test.includes(name, b) {
					t.Errorf("%q has no matching table entry", name)
				}
			}
		})
	}
}
