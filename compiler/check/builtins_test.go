package check

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"testing"
)

func requireBuiltinNode[T ast.Node](t *testing.T, node ast.Node) T {
	t.Helper()
	value, ok := node.(T)
	if !ok {
		t.Fatalf("expected %T, got %T", value, node)
	}
	return value
}

func TestBuiltinDispatch(t *testing.T) {
	source, err := parser.ParseFile(token.NewFileSet(), "../internal/builtin/builtin.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		name, op string
		constant bool
	}
	var entries []entry
	for _, decl := range source.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.VAR {
			continue
		}
		for _, spec := range group.Specs {
			value := requireBuiltinNode[*ast.ValueSpec](t, spec)
			if len(value.Names) == 0 || value.Names[0].Name != "functions" {
				continue
			}
			if len(value.Names) != 1 || len(value.Values) != 1 {
				t.Fatal("expected a single declaration for the builtin table")
			}
			for _, item := range requireBuiltinNode[*ast.CompositeLit](t, value.Values[0]).Elts {
				pair := requireBuiltinNode[*ast.KeyValueExpr](t, item)
				name := requireBuiltinNode[*ast.BasicLit](t, pair.Key)
				if name.Kind != token.STRING {
					t.Fatalf("expected a builtin name, got %s", name.Kind)
				}
				e := entry{name: name.Value}
				for _, field := range requireBuiltinNode[*ast.CompositeLit](t, pair.Value).Elts {
					f := requireBuiltinNode[*ast.KeyValueExpr](t, field)
					switch requireBuiltinNode[*ast.Ident](t, f.Key).Name {
					case "Op":
						e.op = requireBuiltinNode[*ast.Ident](t, f.Value).Name
					case "Constant":
						flag := requireBuiltinNode[*ast.Ident](t, f.Value).Name
						if flag != "true" && flag != "false" {
							t.Fatalf("expected a boolean literal for %s.Constant, got %q", e.name, flag)
						}
						e.constant = flag == "true"
					}
				}
				entries = append(entries, e)
			}
		}
	}
	if len(entries) == 0 {
		t.Fatal("no builtins in table")
	}
	for _, test := range []struct {
		file, function string
		includes       func(entry) bool
	}{
		{"body_calls.go", "builtinCall", func(e entry) bool { return !e.constant }},
		{"composite.go", "constantBuiltinCall", func(e entry) bool { return e.constant }},
		{"../cgen/cops.go", "callCode", func(entry) bool { return true }},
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
				if fn.Body == nil {
					t.Fatalf("expected a body for %s", test.function)
				}
				for _, stmt := range fn.Body.List {
					sw, ok := stmt.(*ast.SwitchStmt)
					if !ok {
						continue
					}
					for _, stmt := range sw.Body.List {
						for _, label := range requireBuiltinNode[*ast.CaseClause](t, stmt).List {
							op := requireBuiltinNode[*ast.SelectorExpr](t, label)
							pkg := requireBuiltinNode[*ast.Ident](t, op.X)
							if pkg.Name != "builtin" {
								t.Fatalf("expected an operation from package builtin, got %s.%s", pkg.Name, op.Sel.Name)
							}
							handled[op.Sel.Name] = true
						}
					}
				}
			}
			expected := make(map[string]bool)
			for _, e := range entries {
				if !test.includes(e) {
					continue
				}
				expected[e.op] = true
				if !handled[e.op] {
					t.Errorf("%s has no switch case for operation %q", e.name, e.op)
				}
			}
			for _, op := range slices.Sorted(maps.Keys(handled)) {
				if !expected[op] {
					t.Errorf("operation %q has no matching table entry", op)
				}
			}
		})
	}
}
