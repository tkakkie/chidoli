package parser_test

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestV002SyntaxTree(t *testing.T) {
	tree := accepted(t, `fn work(a: ref []i32, b: mut List[[2][]u8], c: i64) -> []u8 {
    arena scratch(c * 2) {
        f(a, mut b[(c + 1)].x, "é\n\t\\\"\u{1F600}\u{0}")
    }
    return ""
}
`)
	fn := tree.Decls[0].(*ast.Function)
	if fn.Params[0].Mode.Kind != "ref" || fn.Params[1].Mode.Kind != "mut" ||
		fn.Params[1].Mode.Position != (lexer.Position{Line: 1, Column: 26}) || fn.Params[2].Mode.Kind != "" {
		t.Fatalf("unexpected parameter modes: %+v", fn.Params)
	}
	view := fn.Params[0].Type.(*ast.SliceType)
	if view.Elem.(*ast.NamedType).Name.Text != "i32" || fn.Result.(*ast.SliceType).Elem.(*ast.NamedType).Name.Text != "u8" {
		t.Fatal("unexpected slice element type")
	}
	list := fn.Params[1].Type.(*ast.AppliedType)
	array := list.Args[0].(*ast.ArrayType)
	if array.Length.(*ast.Literal).Token.Text != "2" || array.Elem.(*ast.SliceType).Elem.(*ast.NamedType).Name.Text != "u8" {
		t.Fatal("unexpected list element type")
	}
	arena := fn.Body.Stmts[0].(*ast.Arena)
	if arena.Name.Text != "scratch" || arena.Position() != (lexer.Position{Line: 2, Column: 5}) ||
		arena.Capacity.(*ast.Binary).Op.Kind != "*" {
		t.Fatalf("unexpected arena: %+v", arena)
	}
	args := arena.Body.Stmts[0].(*ast.CallStmt).Call.Args
	if args[0].Mut.Line != 0 || args[1].Mut != (lexer.Position{Line: 3, Column: 14}) || args[2].Mut.Line != 0 {
		t.Fatalf("unexpected argument modes: %+v", args)
	}
	if _, ok := args[1].Value.(*ast.Field).Base.(*ast.Index).Index.(*ast.Group); !ok {
		t.Fatal("index expression lost its parentheses")
	}
	token := args[2].Value.(*ast.Literal).Token
	if token.Kind != lexer.String || string(token.Value) != "é\n\t\\\"😀\x00" {
		t.Errorf("unexpected string bytes: %q", token.Value)
	}
	ret := fn.Body.Stmts[1].(*ast.Jump).Value.(*ast.Literal).Token
	if ret.Kind != lexer.String || len(ret.Value) != 0 {
		t.Errorf("unexpected empty string: %q", ret.Value)
	}
}

func TestV002SyntaxDiagnostics(t *testing.T) {
	const (
		modeHelp   = "`ref` and `mut` stand before the type of a parameter, and `mut` before an argument."
		typeHelp   = "Write the types in square brackets, such as `List[T]` or `Result[T, E]`."
		layoutHelp = "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."
	)
	for _, tc := range []struct{ marked, code, help string }{
		{"let @mut x = 0", "E2010", "Write `var x = ...` or `var x: T` for a variable that changes."},
		{"let x = f(@ref x)", "E2010", "An argument for a `ref` parameter has no mark. Write `f(x)`."},
		{"fn f(@mut p: T) {}", "E2010", "Write the mode before the type: `p: mut T`."},
		{"fn f(@ref p: T) {}", "E2010", "Write the mode before the type: `p: ref T`."},
		{"fn f(@ref: i32) {}", "E2010", modeHelp},
		{"fn f(a: T, @ref) {}", "E2010", modeHelp},
		{"fn f() -> @ref T {}", "E2010", modeHelp},
		{"fn f(p: ref @mut T) {}", "E2010", modeHelp},
		{"fn f()\n@mut", "E2010", modeHelp},
		{"fn main() {\n    f() @mut x\n}", "E2010", modeHelp},
		{"let x = f(mut @ref x)", "E2010", modeHelp},
		{"let x = f(a + @ref x)", "E2010", modeHelp},
		{"fn main() {\n    for i in a @mut\n}", "E2010", modeHelp},
		{"fn main() {\n    for i in a[0]@(1) {\n    }\n}", "E2001", "A call has no types in brackets; they follow from the arguments."},
		{"fn main() {\n    f(mut @a + b)\n    let mut x = 0\n}", "E5008", ""},
		{"let x = f(mut @g())", "E5008", ""},
		{"let x = f(mut @(a)[0])", "E5008", ""},
		{"let x = f(mut @1, ref y)", "E5008", ""},
		{"let x = f(mut a < b @< c)", "E2005", ""},
		{"let x = f(mut (1 + @))", "E2001", ""},
		{"let x = f(mut @(x)(1))", "E5008", ""},
		{"let x = f(mut @1 (2))", "E5008", ""},
		{"let x = f(mut @g()(1))", "E5008", ""},
		{"let x = f(mut a[0]@(1))", "E2001", "A call has no types in brackets; they follow from the arguments."},
		{"let x = f(mut p@.f())", "E2002", "There is no method syntax. Write `f(x, ...)`. To call a function of the file `p.chi`, write `import p` at the top of this file."},
		{"let x = f(mut @)", "E2001", ""},
		{"let x = f(mut 1 + " + strings.Repeat("- ", 256) + "@-1)", "E9001", ""},
		{"fn f(p: List@) {}", "E2001", typeHelp},
		{"fn f(p: mut List@<i32>) {}", "E2001", typeHelp},
		{"let x: List @mut", "E2010", modeHelp},
		{"fn f(p: List[@]) {}", "E2001", ""},
		{"fn f(p: List[i32@, u8]) {}", "E2001", ""},
		{"fn f(p: Thing[@]) {}", "E2001", ""},
		{"let x: List[i32[@1]] = 0", "E2001", ""},
		{"let x: List[i32\n@] = 0", "E2007", layoutHelp},
		{"@arena frame(64) {}", "E2001", ""},
		{"let a = @arena frame(64) {}", "E2001", ""},
		{"fn main() {\n    arena a @{\n    }\n}", "E2001", "Write the capacity in bytes: `arena name(65536) {`."},
		{"fn main() {\n    arena a(64) @print(1)\n}", "E2004", ""},
		{"fn main() {\n    for @arena a(64) {}\n}", "E2004", ""},
		{"fn main() {\n    arena a(64)\n    @{}\n}", "E2006", "Put `{` at the end of the previous line."},
		{"fn main() {\n    arena a(64) { @return\n    }\n}", "E2006", "Put each statement on its own line."},
		{"fn main() {\n    arena a(64) {\n        return @}\n}", "E2006", ""},
		{"fn main() {\n    arena a(64) {} @else {}\n}", "E2006", ""},
		{"let x = a[1@..3]", "E2001", "There are no parts of a slice. Pass the whole and two indices: `f(a, 1, 3)`."},
		{"let x = f(mut a[(1@..3)])", "E2001", "There are no parts of a slice. Pass the whole and two indices: `f(a, 1, 3)`."},
		{"let x = f(\n    \"str\"\n@)", "E2007", layoutHelp},
	} {
		t.Run(tc.marked, func(t *testing.T) { rejected(t, tc.marked, tc.code, tc.help) })
	}
}
