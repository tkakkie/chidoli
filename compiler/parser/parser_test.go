package parser_test

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

func parse(t *testing.T, source string) (*ast.Program, *lexer.Diagnostic) {
	t.Helper()
	tokens, lexErr := lexer.Scan([]byte(source))
	if lexErr != nil {
		t.Fatal(lexErr.Format("test.chi"))
	}
	return parser.Parse(tokens)
}

func accepted(t *testing.T, source string) *ast.Program {
	t.Helper()
	tree, err := parse(t, source)
	if err != nil || tree == nil {
		t.Fatalf("got tree %v, diagnostic %+v", tree, err)
	}
	return tree
}

// The @ marker identifies the expected anchor and is removed before lexing.
func rejected(t *testing.T, marked, code, help string) {
	t.Helper()
	before, after, found := strings.Cut(marked, "@")
	if !found {
		t.Fatal("missing anchor marker")
	}
	want := lexer.Position{
		Line:   strings.Count(before, "\n") + 1,
		Column: len(before) - strings.LastIndexByte(before, '\n'),
	}
	tree, err := parse(t, before+after)
	if tree != nil || err == nil || err.Code != code || err.Position != want {
		t.Fatalf("got tree %v, diagnostic %+v, want %s at %+v", tree, err, code, want)
	}
	if err.Help != help {
		t.Errorf("help = %q, want %q", err.Help, help)
	}
}

func TestUnsupportedV003Syntax(t *testing.T) {
	const ternary = "There is no ternary operator. Use `select(c, a, b)` or `if`."
	const typeHelp = "Write the types in square brackets: `Option[T]` or `Result[T, E]`."
	for _, tc := range []struct{ name, source, help string }{
		{"match", "fn main() {\n    @match x {}\n}", ""},
		{"match in expression", "let x = @match y {}", ""},
		{"type", "@type Meters = distinct f32", ""},
		{"distinct", "let x: @distinct f32 = 0.0", ""},
		{"defer", "fn main() {\n    @defer print(1)\n}", ""},
		{"union", "@union Fault {\n    Bad\n}", ""},
		{"extern", `@extern "f" fn f()`, ""},
		{"ternary", "let x = c ? @a : b", ternary},
		{"postfix before newline", "fn main() {\n    let x = a@?\n    print(x)\n}", ""},
		{"postfix before ampersand", "let x = a@? & b", ""},
		{"leading question", "let a = 1\n@? b", ""},
		{"question inside delimiters", "let a = (b\n    @?\n)", ""},
		{"question after body", "fn main() {}@?", ""},
		{"bare Option", "let x: Option @= 0", typeHelp},
		{"bare Result", "fn f(p: Result@) {}", typeHelp},
		{"option type", "fn f() -> Option@[i32] {}", ""},
		{"result type", "fn f(p: Result@[i32, bool]) {}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rejected(t, tc.source, "E2001", tc.help)
		})
	}
}

func TestSyntaxDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, source, code, help string }{
		{"return type colon", "fn add(a: i32)@: i32 {}", "E2001", "Write the result type after `->`: `fn f() -> T`."},
		{"missing name across newline", "fn f\n// comment\n@(x: i32) {}", "E2001", ""},
		{"dangling operator", "fn main() {\n    let x = 1 +\n@}", "E2001", ""},
		{"eof after newline", "let x = 1 +\n@", "E2001", ""},
		{"eof after inserted terminator", "fn f()   @", "E2001", ""},
		{"calling a call result", "fn main() {\n    f()@(1)\n}", "E2001", ""},
		{"calling an index result", "fn main() {\n    a[0]@(1)\n}", "E2001", ""},
		{"calling a group", "fn main() {\n    (f)@(1)\n}", "E2001", ""},
		{"missing range", "fn main() {\n    for i in a @{}\n}", "E2001", "Loop over indices: `for i in 0..a.len {`."},
		{"method", "fn main() {\n    p@.update()\n}", "E2002", "There is no method syntax. Write `f(x, ...)`."},
		{"len method", "let n = a@.len()", "E2002", "`len` is not a function. Write `a.len`."},
		{"method after index", "let n = a[0]@.f(+", "E2002", "There is no method syntax. Write `f(x, ...)`."},
		{"detached else", "fn main() {\n    if true {}\n    // comment\n    @else {}\n}", "E2003", "Write `} else {` or `} else if c {` on one line."},
		{"else after call", "fn main() {\n    if true {}\n    print(1)\n    @else {}\n}", "E2003", "Write `} else {` or `} else if c {` on one line."},
		{"else as first statement", "fn main() {\n    @else {}\n}", "E2003", "Write `} else {` or `} else if c {` on one line."},
		{"else on the opening line", "fn main() { @else {}\n}", "E2003", "Write `} else {` or `} else if c {` on one line."},
		{"else in struct", "struct P { @else {}\n}", "E2001", ""},
		{"detached else brace", "fn main() {\n    if true {} else\n    @{}\n}", "E2003", "Write `} else {` or `} else if c {` on one line."},
		{"detached else if", "fn main() {\n    if true {} else\n    @if false {}\n}", "E2003", "Write `} else {` or `} else if c {` on one line."},
		{"body replaced by return", "fn f() @return", "E2004", ""},
		{"body replaced by call across newline", "fn f()\n@print(1)", "E2004", ""},
		{"literal cannot replace body", "fn f()\n@0", "E2001", ""},
		{"index cannot replace body", "fn main() {\n    if done\n    @[0]\n}", "E2001", ""},
		{"newline before if header operator", "fn main() {\n    if done\n    @and ready {}\n}", "E2001", ""},
		{"newline before range separator", "fn main() {\n    for i in start\n    @..end {}\n}", "E2001", "Loop over indices: `for i in 0..a.len {`."},
		{"else missing body", "fn main() {\n    if true {} else @return\n}", "E2004", ""},
		{"for missing block", "fn main() {\n    for i in 0..n @print(i)\n}", "E2004", ""},
		{"for if", "fn main() {\n    for @if true {}\n}", "E2004", ""},
		{"chain comparisons", "let same = x == y @== z", "E2005", ""},
		{"comparison across levels", "let same = not a < b + 1 @<= c", "E2005", ""},
		{"function brace on later line", "fn main()\n// comment\n@{}", "E2006", "Put `{` at the end of the previous line."},
		{"struct brace on later line", "struct P\n@{}", "E2006", "Put `{` at the end of the previous line."},
		{"for brace on later line without NL token", "fn main() {\n    for\n    @{}\n}", "E2006", "Put `{` at the end of the previous line."},
		{"first statement inline", "fn main() { @print(1)\n}", "E2006", "Put each statement on its own line."},
		{"first field inline", "struct P { @x: i32\n}", "E2006", ""},
		{"comma immediately after struct brace", "struct P {@,\n}", "E2006", "Put each field on its own line, without `,`."},
		{"comma following struct field", "struct P {\n    x: i32@,\n}", "E2006", "Put each field on its own line, without `,`."},
		{"inline operator tie", "fn main() { @-1\n}", "E2001", ""},
		{"inline group", "fn main() { @(f())\n}", "E2001", ""},
		{"two statements on a line", "fn main() {\n    print(1) @print(2)\n}", "E2006", "Put each statement on its own line."},
		{"two fields on a line", "struct P {\n    x: i32 @y: i32\n}", "E2006", ""},
		{"invalid token after statement", "fn main() {\n    return 1@, 2\n}", "E2001", ""},
		{"call operator is continuation", "fn main() {\n    @f() + 1\n}", "E2008", "A value cannot stand alone. To return it, write `return x`."},
		{"method still checked in a statement", "fn main() {\n    f() + p@.f()\n}", "E2002", "There is no method syntax. Write `f(x, ...)`."},
		{"closing brace inline", "fn main() {\n    return @}", "E2006", ""},
		{"after closing brace", "fn main() {\n    if true {} @+ 1\n}", "E2006", ""},
		{"operator at top level", "let x = 1\n@+ 2", "E2007", "Break the line after the operator, not before it."},
		{"unary operator beats expression statement", "fn main() {\n    @-a\n}", "E2007", "Break the line after the operator, not before it."},
		{"operator at statement start", "fn main() {\n    let x = 1\n    @.field\n}", "E2007", "Break the line after the operator, not before it."},
		{"newline after parameter name", "fn f(a\n@: i32) {}", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"newline after nonfinal argument", "let x = sum(\n    a\n    @, b,\n)", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"newline after final argument", "let x = sum(\n    a,\n    b\n// comment\n@)", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"newline inside group", "let x = (1\n    @+ 2)", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"newline inside index", "let x = a[i\n@]", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"newline inside array type", "let x: [1\n@]i32", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"newline inside struct literal", "let x = P{x: 1\n@}", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"newline at EOF inside delimiters", "let x = f(1\n@", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"late closing bracket without trailing comma", "let x = [\n    1,\n    2@]", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"late closing bracket after trailing comma", "let x = [\n    1,@]", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"multiline empty list", "let x = f(\n@)", "E2007", "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."},
		{"parenthesized call statement", "fn main() {\n    @(f(x))\n}", "E2008", "A value cannot stand alone. To return it, write `return x`."},
		{"single value statement", "fn main() {\n    @x\n}", "E2008", "A value cannot stand alone. To return it, write `return x`."},
		{"single value at EOF", "fn main() {\n    @x", "E2008", "A value cannot stand alone. To return it, write `return x`."},
		{"value before a closing brace", "fn main() {\n    x @}", "E2006", ""},
		{"value before a bad token", "fn main() {\n    x @,\n}", "E2001", ""},
		{"if initializer", "let x = @if c {}", "E2009", "`if` is a statement. Use `select(c, a, b)`, or assign or return in both branches."},
		{"return if", "fn main() {\n    return @if c {}\n}", "E2009", "`if` is a statement. Use `select(c, a, b)`, or assign or return in both branches."},
		{"if in subexpression", "let x = a + (@if c {})", "E2009", "`if` is a statement. Use `select(c, a, b)`, or assign or return in both branches."},
		{"parenthesized target prefix", "fn main() {\n    @(a)[0] = v\n}", "E5008", ""},
		{"call target", "fn main() {\n    @f() = 1\n}", "E5008", ""},
		{"operator target", "fn main() {\n    @a + b *= 1\n}", "E5008", ""},
		{"earlier target before RHS error", "fn main() {\n    @1 = if c {}\n}", "E5008", ""},
		{"earlier value before next statement error", "fn main() {\n    @x\n    + 1\n}", "E2008", "A value cannot stand alone. To return it, write `return x`."},
	} {
		t.Run(tc.name, func(t *testing.T) { rejected(t, tc.source, tc.code, tc.help) })
	}
}

func TestParsingLimits(t *testing.T) {
	const count = 65_536
	for _, tc := range []struct{ name, prefix, item, extra, suffix string }{
		{"fields", "struct P {\n", "    x: i32\n", "    @x: i32\n", "}"},
		{"parameters", "fn f(", "x: i32,", "@x: i32,", ") {}"},
		{"array elements", "let x = [", "1,", "@1,", "]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			atLimit := tc.prefix + strings.Repeat(tc.item, count)
			accepted(t, atLimit+tc.suffix)
			rejected(t, atLimit+tc.extra+tc.suffix, "E9001", "")
		})
	}
	atLimit := strings.Repeat("not ", 128) + strings.Repeat("- ~", 64)
	accepted(t, "let x = "+atLimit+"1")
	overLimit := atLimit + "@- 1"
	rejected(t, "let x = "+overLimit, "E9001", "")
	arithmeticOverLimit := strings.Repeat("- ", 256) + "@- 1"
	rejected(t, "fn main() {\n    1 + "+arithmeticOverLimit+"\n}", "E9001", "")
	rejected(t, "fn main() {\n    a + "+arithmeticOverLimit+" = 1\n}", "E9001", "")
	rejected(t, "fn main() {\n    (a)["+overLimit+"] = 1\n}", "E9001", "")
	rejected(t, "fn main() {\n    @1 = "+atLimit+"- 1\n}", "E5008", "")
	rejected(t, "fn main() {\n    ["+strings.Repeat("0,", count)+"@0]\n}", "E9001", "")
	accepted(t, "let x = "+atLimit+"("+atLimit+"1)")
}

func TestAcceptedExamples(t *testing.T) {
	for _, source := range []string{
		"",
		"fn add(a: i32, b: i32) -> i32 {\n    return a + b\n}\n\nfn main() {}",
		"let n = a.len\nlet total = sum(\n    a,\n    b,\n)",
		"let ok = a > 0 and\n    b > 0\nlet d = a -\n    -b",
		"fn main() {\n    update(p)\n    print(a + b)\n    return x\n}",
		"fn main() {\n    if true {} else {}\n    if x > 0 {} else if x < 0 {}\n}",
		"fn main() {\n    if a < b and b < c {\n        print(1)\n    } else {}\n}",
		"fn main() {\n    for i in 0..n {\n        p.items[i].x = 0.0\n        a[(i + 1)] = v\n    }\n}",
		"fn main() {\n    for cond { }\n    for {\n        // Empty\n    }\n}",
		"let x = select(c, 1, 2)\nlet y = ((a))\nlet z = (a)[0]",
		"let x = [1, 2,]\nlet y = P{x: 1,}\nlet z = f(1,)",
		"struct P {\n    x: [1][2]i32\n}\nfn f(\n    a: P,\n) -> P {}",
		"fn main() {\n    if P {}\n    if (P{x: 1}).x == 1 {}\n    if f(P{x: 1}) {}\n    for i in 0..a[P{x: 1}.x] {}\n}",
		"fn main() {\n    a.len = 3\n    var y\n    return\n}",
	} {
		t.Run(source, func(t *testing.T) { accepted(t, source) })
	}
}

func TestTreePreservesPrecedenceAndPositions(t *testing.T) {
	tree := accepted(t, "let x = not a == b or c + d * e - f\nlet y = (a)[0].x")
	or := tree.Decls[0].(*ast.Binding).Value.(*ast.Binary)
	not := or.Left.(*ast.Unary)
	cmp := not.Value.(*ast.Binary)
	minus := or.Right.(*ast.Binary)
	plus := minus.Left.(*ast.Binary)
	times := plus.Right.(*ast.Binary)
	if or.Op.Kind != "or" || not.Op.Kind != "not" || cmp.Op.Kind != "==" ||
		minus.Op.Kind != "-" || plus.Op.Kind != "+" || times.Op.Kind != "*" {
		t.Fatalf("unexpected operators: %s %s %s %s %s %s",
			or.Op.Kind, not.Op.Kind, cmp.Op.Kind, minus.Op.Kind, plus.Op.Kind, times.Op.Kind)
	}
	field := tree.Decls[1].(*ast.Binding).Value.(*ast.Field)
	index := field.Base.(*ast.Index)
	group := index.Base.(*ast.Group)
	if field.Position() != (lexer.Position{Line: 2, Column: 9}) ||
		field.Dot != (lexer.Position{Line: 2, Column: 15}) ||
		index.Open != (lexer.Position{Line: 2, Column: 12}) ||
		group.Value.Position() != (lexer.Position{Line: 2, Column: 10}) {
		t.Fatalf("unexpected positions: field %+v, index %+v, group %+v", field, index, group)
	}
}
