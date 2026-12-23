package parser_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestV003Grammar(t *testing.T) {
	for _, source := range []string{
		"fn total(scores: ref []i32) -> i32 {}",
		"fn find_near(near: mut List[i64]) {}",
		"fn f(x: [sizes[0]]i32, p: Option[i32]) -> Result[Option[i32], bool] {}",
		"union Shape {\n    Circle(f32)\n    Nothing\n}\ntype Meters = distinct f32\nfn main() {}",
		"extern \"InitWindow\" fn init_window(width: i32, height: i32)",
		"extern \"read\" fn read(\n    width: i32,\n) -> i64",
		body("match shape {\nShape.Circle(r) {\nprint(r)\n}\nShape.Nothing {}\n}"),
		body("match Shape.Nothing {}\nmatch find(Key{id: 1}) {}\nmatch (Key{id: 1}) {}"),
		body("if Shape.Circle(Key{id: 1})? {}\nfor Shape.Nothing {}\nfor i in Shape.Start..Shape.End {}"),
		body("defer print(\"done\")"),
		body("let tile = read_tile(text, at)?\nlet n = a + b?\nlet n = (find(a)?).count"),
		body("let x = a? & b\nlet y = a? - b\nprint(x)"),
		"let x = Shape.Case(1, 2)\nlet y = Shape.Empty()",
		"union U { // comment\n\n C( // payload\n     i32)\n}\nunion Empty {\n}",
		body("match x {\n    Some(\n        x) {}\n    None {\n    }\n}"),
		"let x = Shape.Case(1,\n2,\n// close\n)",
	} {
		t.Run(source, func(t *testing.T) { accepted(t, source) })
	}
}

func body(s string) string { return "fn main() {\n" + s + "\n}" }

func TestV003SyntaxDiagnostics(t *testing.T) {
	const (
		typeHelp     = "Write the types in square brackets, such as `List[T]` or `Result[T, E]`."
		externMode   = "A C function takes only values. Write the parameter without `ref` or `mut`."
		matchHelp    = "`match` is a statement. Declare `let x: T` and assign it in every arm, or return in every arm."
		armHelp      = "`match` has no arm for all other cases. Write an arm for each case."
		questionHelp = "Put `?` on the same line as the operand it belongs to."
		listHelp     = "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."
		stmtHelp     = "Put each statement on its own line."
		openHelp     = "Put `{` at the end of the previous line."
		ternaryHelp  = "There is no ternary operator. Use `select(c, a, b)` or `if`."
		distinctHelp = "Write `type Name = distinct T`. There are no second names for a type."
		methodHelp   = "There is no method syntax. Write `f(x, ...)`."
		lenHelp      = "`len` is not a function. Write `a.len`."
	)
	for _, tc := range []struct{ source, code, help string }{
		{"fn f(near: mut List@) {}", "E2001", typeHelp},
		{"fn f(near: mut List@<i64>) {}", "E2001", typeHelp},
		{"fn f(p: Player[i32,@]) {}", "E2001", ""},
		{"fn f() -> Result[i32@] {}", "E2001", ""},
		{"let x: Option @= 0", "E2001", typeHelp},
		{"fn f(p: Result@) {}", "E2001", typeHelp},
		{"fn f() -> Result[i32, bool@,] {}", "E2001", ""},
		{"fn f() -> Option[i32@,] {}", "E2001", ""},
		{"fn f() -> Result[i32,\nbool\n@] {}", "E2007", listHelp},
		{"let x: Option[i32\n// comment\n@]", "E2007", listHelp},
		{"union Shape {\n    Circle(f32)@,\n}", "E2006", ""},
		{"union Shape {\n    Box(f32@, f32)\n}", "E2001", ""},
		// 3.17 and 13.5: absent distinct and absent equals.
		{"type Meters = @f32", "E2001", distinctHelp},
		{"type Meters @f32", "E2001", distinctHelp},
		{"type Meters @distinct f32", "E2001", ""},
		{"let x: @distinct f32 = 0.0", "E2001", ""},
		{body("@type Meters = distinct f32"), "E2001", ""},
		{body("@union U {}"), "E2001", ""},
		{body("match x {\n    Some(Shape@.Circle(r)) {}\n}"), "E2001", ""},
		{body("match x {\n    @1 {}\n}"), "E2001", ""},
		{body("match x {\n    @else {}\n}"), "E2001", armHelp},
		{body("match x { @else {}\n}"), "E2001", armHelp},
		{body("match x {\n    Some(x) @if x > 0 {}\n}"), "E2004", ""},
		{body("match x {\n    Some(@) {}\n}"), "E2001", ""},
		{body("match x {\n    Some(x\n    @) {}\n}"), "E2007", listHelp},
		{body("match Key{@id: 1} {}"), "E2006", ""},
		{body("let x = @match s {}"), "E2009", matchHelp},
		{body("return @match s {}"), "E2009", matchHelp},
		{body("for @match x {}"), "E2004", ""},
		{body("defer @{\n}"), "E2001", ""},
		{body("defer x @= 1"), "E2001", ""},
		{body("defer ok_or(a, b)@?"), "E2001", ""},
		// 3.2 and 3.19: method syntax after defer.
		{body("defer file@.close()"), "E2002", methodHelp + " To call a function of the file `file.chi`, write `import file` at the top of this file."},
		{body("defer file@.len()"), "E2002", lenHelp},
		{body("defer f()@.close()"), "E2002", methodHelp},
		{body("defer f()@.len()"), "E2002", lenHelp},
		{body("defer a@.b.close()"), "E2001", ""},
		{body("defer a@[0].close()"), "E2001", ""},
		{body("defer Shape@.Circle(1)"), "E2001", ""},
		{body("let n = find(a)?@[0]"), "E2001", ""},
		{body("let n = find(a)? @.count"), "E2001", ""},
		{body("let n = find(a)? @?"), "E2001", ""},
		{body("f(mut a? @[0])"), "E2001", ""},
		{body("let n = c ? @1 : 2"), "E2001", ternaryHelp},
		{body("let n = c ? @a : b"), "E2001", ternaryHelp},
		{body("let n = c? @return"), "E2001", ""},
		{body("let n = read()\n// comment\n@?"), "E2007", questionHelp},
		{"let n = read()\n@?", "E2007", questionHelp},
		{"let n = (read()\n@?)", "E2007", questionHelp},
		{"let n = a[read()\n@?]", "E2007", questionHelp},
		{"fn main() {}@?", "E2006", ""},
		{"extern @fn init_window()", "E2001", "Write the name in C first: `extern \"InitWindow\" fn init_window()`."},
		{"extern \"InitWindow\" fn init_window() @{}", "E2001", ""},
		{"extern \"f\" fn f(x: @ref i32)", "E2010", externMode},
		{"extern \"f\" fn f(@mut x: i32)", "E2010", externMode},
		{"extern \"f\" fn f(\nx: i32\n@)", "E2007", listHelp},
		{"extern \"f\" fn f(\nx: i32,@)", "E2007", listHelp},
		{body("@extern \"f\" fn f()"), "E2001", ""},
		{"union U\n@{}", "E2006", openHelp},
		{"union U { @C\n}", "E2006", ""},
		{"union U { @,\n}", "E2006", ""},
		{"union U {\n    C @D\n}", "E2006", ""},
		{"union U {\n    C @}", "E2006", ""},
		{"union U {} @union V {}", "E2006", ""},
		{"union U {\n    C(i32\n    @)\n}", "E2007", listHelp},
		{body("match x\n@{}"), "E2006", openHelp},
		{body("match x { @Some(y) {}\n}"), "E2006", ""},
		{body("match x { @,\n}"), "E2006", ""},
		{body("match x {} @return"), "E2006", ""},
		{body("match x {\n    Some(y)\n    @{}\n}"), "E2006", openHelp},
		{body("match x {\n    Some(y) { @defer print(1)\n    }\n}"), "E2006", stmtHelp},
		{body("match x {\n    Some(y) {\n        return @}\n}"), "E2006", ""},
		{body("match x {\n    Some(y) {} @None {}\n}"), "E2006", ""},
		{body("match x {\n    Some(y) {} @,\n}"), "E2006", ""},
		{body("match x {\n    Some(y) {} @}"), "E2006", ""},
		{"let x = Shape.Circle(\n1\n// comment\n@)", "E2007", listHelp},
		{"let x = Shape.Circle(\n1,@)", "E2007", listHelp},
		{"let x = Shape.Circle(\n@)", "E2007", listHelp},
		{"let x = Shape.Circle(@mut x)", "E2010", "`ref` and `mut` stand before the type of a parameter, and `mut` before an argument."},
		{body("@Shape.Nothing = x"), "E5008", ""},
		{body("@a? = x"), "E5008", ""},
		{body("f(mut @Shape.Nothing)"), "E5008", ""},
		{body("@Shape.Circle(1)"), "E2008", "A value cannot stand alone. To return it, write `return x`."},
		{body("@f(x)?"), "E2008", "A value cannot stand alone. To return it, write `return x`."},
	} {
		t.Run(tc.source, func(t *testing.T) { rejected(t, tc.source, tc.code, tc.help) })
	}
}

func TestV003Tree(t *testing.T) {
	tree := accepted(t, `union Shape {
    Circle(Result[Option[i32], bool])
    Nothing
}
type Meters = distinct f32
extern "read_shape" fn read() -> Shape
fn f() {
    match Shape.Circle(1)? {
        Shape.Circle(r) {
            defer print(r)
        }
        Nothing {}
    }
}
`)
	u := tree.Decls[0].(*ast.Union)
	c := u.Cases[0]
	r := c.Payload.(*ast.AppliedType)
	if c.Name.Text != "Circle" || c.Position() != (lexer.Position{Line: 2, Column: 5}) ||
		r.Position() != (lexer.Position{Line: 2, Column: 12}) ||
		r.Args[0].(*ast.AppliedType).Args[0].(*ast.NamedType).Name.Text != "i32" ||
		r.Args[1].(*ast.NamedType).Name.Text != "bool" || u.Cases[1].Payload != nil {
		t.Fatalf("wrong union case or payload: %+v, %+v", c, r)
	}
	if d := tree.Decls[1].(*ast.Distinct); d.Name.Text != "Meters" || d.Base.(*ast.NamedType).Name.Text != "f32" {
		t.Fatalf("wrong distinct declaration: %+v", d)
	}
	if e := tree.Decls[2].(*ast.Extern); string(e.Symbol.Value) != "read_shape" || e.Name.Text != "read" || e.Result.(*ast.NamedType).Name.Text != "Shape" {
		t.Fatalf("wrong external declaration: %+v", e)
	}
	m := tree.Decls[3].(*ast.Function).Body.Stmts[0].(*ast.Match)
	q := m.Value.(*ast.Propagate)
	v := q.Value.(*ast.CaseValue)
	if m.Position() != (lexer.Position{Line: 8, Column: 5}) ||
		q.Question != (lexer.Position{Line: 8, Column: 26}) ||
		v.Union.Column != 11 || v.Case.Column != 17 || v.Open.Column != 23 ||
		len(v.Args) != 1 || v.Args[0].Position().Column != 24 {
		t.Fatalf("wrong match or case value: %+v, %+v, %+v", m, q, v)
	}
	a := m.Arms[0]
	if a.Position() != (lexer.Position{Line: 9, Column: 9}) ||
		a.Case.Column != 15 || a.Binding.Column != 22 ||
		m.Arms[1].Union.Line != 0 || m.Arms[1].Binding.Line != 0 ||
		a.Body.Stmts[0].(*ast.Defer).Call.Callee.Text != "print" {
		t.Fatalf("wrong match pattern or arm: %+v", a)
	}
	for _, tc := range []struct {
		source string
		want   reflect.Type
	}{
		{"a + b?", reflect.TypeFor[*ast.Binary]()},
		{"(find(a)?).count", reflect.TypeFor[*ast.Field]()},
	} {
		value := accepted(t, "let n = "+tc.source).Decls[0].(*ast.Binding).Value
		if reflect.TypeOf(value) != tc.want {
			t.Fatalf("%s parsed as %T", tc.source, value)
		}
	}
	bin := accepted(t, "let n = a + b?").Decls[0].(*ast.Binding).Value.(*ast.Binary)
	if _, ok := bin.Right.(*ast.Propagate); !ok {
		t.Fatalf("right operand is %T, want propagation", bin.Right)
	}
}

func TestStatementStartDispatch(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   reflect.Type
	}{
		{"let v = 1", reflect.TypeFor[*ast.Binding]()},
		{"var v = 1", reflect.TypeFor[*ast.Binding]()},
		{"if true {}", reflect.TypeFor[*ast.If]()},
		{"for {}", reflect.TypeFor[*ast.For]()},
		{"arena a(1) {}", reflect.TypeFor[*ast.Arena]()},
		{"match v {}", reflect.TypeFor[*ast.Match]()},
		{"defer f()", reflect.TypeFor[*ast.Defer]()},
		{"break", reflect.TypeFor[*ast.Jump]()},
		{"continue", reflect.TypeFor[*ast.Jump]()},
		{"return", reflect.TypeFor[*ast.Jump]()},
		{"f()", reflect.TypeFor[*ast.CallStmt]()},
	} {
		t.Run(tc.source, func(t *testing.T) {
			stmt := accepted(t, body(tc.source)).Decls[0].(*ast.Function).Body.Stmts[0]
			if reflect.TypeOf(stmt) != tc.want {
				t.Fatalf("statement parsed as %T, want %s", stmt, tc.want)
			}
			rejected(t, "fn main() @"+tc.source, "E2004", "")
			rejected(t, "fn main() { @"+tc.source+"\n}", "E2006", "Put each statement on its own line.")
		})
	}
	for _, source := range []string{"(f())", "[1]", "1", "true", "else {}", "type N = distinct i32"} {
		rejected(t, "fn main() @"+source, "E2001", "")
	}
}

func TestV003Limits(t *testing.T) {
	for _, tc := range []struct {
		name, prefix, item, over, suffix string
		limit                            int
	}{
		{"union cases", "union U {\n", "C\n", "@C\n", "}", 65_536},
		{"match arms", "fn main() {\nmatch x {\n", "C {}\n", "@C {}\n", "}\n}", 65_536},
		{"external parameters", "extern \"f\" fn f(\n", "x: i32,\n", "@x: i32,\n", ")", 127},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.prefix + strings.Repeat(tc.item, tc.limit)
			accepted(t, source+tc.suffix)
			rejected(t, source+tc.over+tc.suffix, "E9001", "")
		})
	}
	for _, tc := range []struct {
		name, prefix, open, center, close, suffix string
		limit                                     int
	}{
		{"types", "let x: ", "Option[", "i32", "]", "", 256},
		{"case values", "let x = ", "U.C(", "1", ")", "", 256},
		{"matches", "fn main() {\n", "match x {\nC {\n", "match x {}\n", "}\n}\n", "}", 127},
		{"patterns", "fn f() {\nmatch x {\nC(\nv) {\n", "if true {\n", "match x {\nC(v) {}\n}\n", "}\n", "}\n}\n}", 251},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.prefix + strings.Repeat(tc.open, tc.limit) + tc.center + strings.Repeat(tc.close, tc.limit) + tc.suffix
			accepted(t, source)
			over := tc.prefix + strings.Repeat(tc.open, tc.limit+1) + tc.center + strings.Repeat(tc.close, tc.limit+1) + tc.suffix
			_, d := lexer.Scan([]byte(over))
			if d == nil || d.Code != "E9001" || d.Message != "more than 256 open brackets" {
				t.Fatalf("wanted bracket limit, got %v", d)
			}
		})
	}
	// Completed dimensions cannot consume a bracket or a stack frame each.
	accepted(t, "let x: "+strings.Repeat("[]", 100_000)+"Result[i32, bool]")
}

func TestV003LexicalQuestion(t *testing.T) {
	_, d := lexer.Scan([]byte("let n = find(a)?.count"))
	if d == nil || d.Code != "E1003" || d.Position != (lexer.Position{Line: 1, Column: 16}) {
		t.Fatalf("wanted lexical error at ?., got %v", d)
	}
}
