package check

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	chidoliast "github.com/tkakkie/chidoli/compiler/ast"
)

func TestBuiltinSwitches(t *testing.T) {
	for _, test := range []struct {
		file, function string
		includes       func(string, builtin) bool
	}{
		{"body_calls.go", "builtinCall", func(name string, b builtin) bool { return !b.constant }},
		{"composite.go", "constantBuiltinCall", func(name string, b builtin) bool { return b.constant }},
		{"cops.go", "callCode", func(name string, b builtin) bool {
			return b.constructor == unknownKind && !strings.HasPrefix(name, "checked_") && !strings.HasPrefix(name, "saturating_")
		}},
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

func TestBuiltinCodeRejectsMissingBorrow(t *testing.T) {
	for _, name := range []string{"missing borrow", "missing mut marker"} {
		t.Run(name, func(t *testing.T) {
			program := parse(t, `fn clear_list(xs: mut List[i64]) {
    clear(mut xs)
}

fn main() {}
`)
			c, diagnostic := analyze(program)
			if diagnostic != nil {
				t.Fatal(diagnostic)
			}
			fn := program.Decls[0].(*chidoliast.Function)
			call := fn.Body.Stmts[0].(*chidoliast.CallStmt).Call
			info := &c.bodyInfo.expressions[call.Args[0].Value.ExprID()]
			if !info.borrowed {
				t.Fatal("checker did not record the borrow")
			}
			if name == "missing borrow" {
				info.borrowed = false
			} else {
				call.Args[0].Mut.Line = 0
			}
			g := cGenerator{
				checker:   c,
				typeNames: make(map[*checkedType]string),
			}
			g.cType(info.typ)
			g.code = bufio.NewWriter(io.Discard)
			defer func() {
				const want = "clear argument 1: borrow does not match builtin parameter mode"
				if got := recover(); got != want {
					t.Errorf("callCode panic = %v, want %q", got, want)
				}
			}()
			g.callCode(call, nil)
		})
	}
}
