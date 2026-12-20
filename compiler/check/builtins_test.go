package check

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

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
			value := spec.(*ast.ValueSpec)
			if value.Names[0].Name != "functions" {
				continue
			}
			for _, item := range value.Values[0].(*ast.CompositeLit).Elts {
				pair := item.(*ast.KeyValueExpr)
				e := entry{name: pair.Key.(*ast.BasicLit).Value}
				for _, field := range pair.Value.(*ast.CompositeLit).Elts {
					f := field.(*ast.KeyValueExpr)
					switch f.Key.(*ast.Ident).Name {
					case "Op":
						e.op = f.Value.(*ast.Ident).Name
					case "Constant":
						e.constant = f.Value.(*ast.Ident).Name == "true"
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
				for _, stmt := range fn.Body.List {
					sw, ok := stmt.(*ast.SwitchStmt)
					if !ok {
						continue
					}
					for _, stmt := range sw.Body.List {
						for _, label := range stmt.(*ast.CaseClause).List {
							op, ok := label.(*ast.SelectorExpr)
							if !ok || op.X.(*ast.Ident).Name != "builtin" {
								t.Fatalf("expected a builtin operation, got %T", label)
							}
							handled[op.Sel.Name] = true
						}
					}
				}
			}
			for _, e := range entries {
				if test.includes(e) && !handled[e.op] {
					t.Errorf("%s has no switch case for operation %q", e.name, e.op)
				}
			}
		})
	}
}
