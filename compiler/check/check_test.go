package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

func Check(program *ast.Program) *lexer.Diagnostic {
	_, first := analyze(program)
	return first
}

func TestPoolNamesArePredeclared(t *testing.T) {
	for _, name := range []string{"Pool", "Handle", "alloc_pool", "insert", "get", "set", "remove", "handle_at"} {
		t.Run(name, func(t *testing.T) {
			for i, source := range []string{
				"let " + name + " = 0\nfn main() {}\n",
				"fn main() {\n    let " + name + " = 0\n}\n",
			} {
				if d := Check(parse(t, source)); d == nil || d.Code != "E3002" || int(d.Line) != i+1 || int(d.Column) != 5+4*i {
					t.Errorf("declaration of %s gave %+v, want E3002 at the name", name, d)
				}
			}
		})
	}
	source := "struct Body {\n    get: i64\n}\nunion Kind {\n    Pool\n    Handle\n}\nfn main() {}\n"
	if d := Check(parse(t, source)); d != nil {
		t.Fatal(d.Format("test.chi"))
	}
}

func analyze(program *ast.Program) (*checker, *lexer.Diagnostic) {
	return analyzeProgram(program, nil)
}

func analyzeProgram(program *ast.Program, copies map[lexer.Position]*checkedType) (*checker, *lexer.Diagnostic) {
	c, ds := analyzeAll(program, copies)
	if ds != nil {
		return c, &ds.Diagnostic
	}
	return c, nil
}

func parse(t *testing.T, source string) *ast.Program {
	t.Helper()
	tokens, diagnostic := lexer.Scan([]byte(source))
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	tree, diagnostic := parser.Parse(tokens)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	return tree
}

func TestRecordCopyInArrayLength(t *testing.T) {
	const source = `let base: [2]i32 = [1, 2]
struct Sized {
    data: [copy(base)]u8
}
fn main() {}
`
	at := lexer.Position{Line: 3, Column: 12}
	copies := make(map[lexer.Position]*checkedType)
	_, diagnostic := analyzeProgram(parse(t, source), copies)
	if diagnostic == nil || diagnostic.Code != "E4010" || diagnostic.Position != at {
		t.Fatalf("got diagnostic %+v, want E4010 at %+v", diagnostic, at)
	}
	if typ := copies[at]; len(copies) != 1 || typ == nil || typ.size != 8 {
		t.Fatalf("got copies %v, want one 8-byte copy at %+v", copies, at)
	}
}

func TestParameterWithUnknownTypeDoesNotCauseBodyError(t *testing.T) {
	const source = `fn read(value: Missing) {
    let number: i32 = value
}

fn main() {}
`
	tree := parse(t, source)
	var reported []lexer.Diagnostic
	c := newChecker(tree, func(d lexer.Diagnostic) { reported = append(reported, d) })
	c.declare(tree)
	c.sizeDeclarations(tree)
	c.bodyInfo = newBodyInfo(tree)
	c.checkBodies(tree)
	// Inspect every reported error before normal per-declaration filtering (13.3).
	at := lexer.Position{Line: 1, Column: 16}
	if len(reported) != 1 || reported[0].Code != "E3001" || reported[0].Position != at {
		t.Fatalf("got diagnostics %+v, want only E3001 at %+v", reported, at)
	}
}

// @ marks the expected diagnostic anchor.
func marked(t *testing.T, source string) (string, lexer.Position) {
	t.Helper()
	before, after, found := strings.Cut(source, "@")
	if !found || strings.Contains(after, "@") {
		t.Fatal("expected one anchor marker")
	}
	return before + after, lexer.Position{
		Line: int32(strings.Count(before, "\n") + 1), Column: int32(len(before) - strings.LastIndex(before, "\n")),
	}
}

func TestV003PredeclaredNames(t *testing.T) {
	for _, name := range []string{
		"Option", "Result", "Some", "None", "Ok", "Err", "ok_or",
		"checked_add", "checked_sub", "checked_mul", "checked_div", "checked_rem",
		"saturating_add", "saturating_sub", "saturating_mul",
	} {
		t.Run(name, func(t *testing.T) {
			for _, form := range []string{
				"fn @%s() {}\n\nfn main() {}",
				"struct @%s {\n    value: i32\n}\n\nfn main() {}",
				"let @%s = 0\n\nfn main() {}",
				"fn f(@%s: i32) {}\n\nfn main() {}",
				"fn main() {\n    let @%s = 0\n}",
				"fn main() {\n    var @%s = 0\n}",
				"fn main() {\n    for @%s in 0..1 {}\n}",
				"fn main() {\n    arena @%s(16) {}\n}",
			} {
				source, at := marked(t, fmt.Sprintf(form, name))
				_, d := analyze(parse(t, source))
				if d == nil || d.Code != "E3002" || d.Position != at {
					t.Errorf("checking %q gave %+v, want E3002 at %+v", source, d, at)
				}
			}
		})
	}

	_, d := analyze(parse(t, "struct Box {\n    checked_add: i32\n}\n\nfn main() {}"))
	if d != nil {
		t.Errorf("predeclared field name gave %+v", d)
	}
}

func TestWrongRoleV003PredeclaredUses(t *testing.T) {
	for _, expr := range []string{"Option", "Result", "Some", "None()", "Ok", "Err",
		"ok_or", "checked_add", "saturating_add"} {
		t.Run(expr, func(t *testing.T) {
			source, at := marked(t, "fn main() {\n    let x = @"+expr+"\n}")
			_, d := analyze(parse(t, source))
			if d == nil || d.Code != "E3005" || d.Position != at {
				t.Fatalf("got %+v, want E3005 at %+v", d, at)
			}
		})
	}
}

func TestDeclarationDiagnostics(t *testing.T) {
	tests := []struct {
		name, code, source, help string
	}{
		{"undefined type", "E3001", "fn f() -> @Missing {}\nfn main() {}", ""},
		{"parameter not in scope in signature", "E3001", "fn f(n: i32, x: [@n]i32) {}\nfn main() {}", ""},
		{"undefined constant", "E3001", "let x = @missing\nfn main() {}", ""},
		{"duplicate declaration", "E3002", "let x = 1\nfn @x() {}\nfn main() {}", ""},
		{"predeclared declaration", "E3002", "let @i32 = 1\nlet x: i32 = 2\nfn main() {}", ""},
		{"predeclared builtin declaration", "E3002", "let @print = 1\nfn main() {}", ""},
		{"duplicate parameter", "E3002", "fn f(a: i32, @a: i32) {}\nfn main() {}", ""},
		{"parameter shadows later declaration", "E3002", "fn f(a: i32, @b: i32) {}\nlet b = 0\nfn main() {}", ""},
		{"duplicate field", "E3002", "struct Box {\n    x: i32\n    @x: Box\n}\nfn main() {}", ""},
		{"function spelling", "E3003", "fn @updateParticles() {}\nfn main() {}", "Names other than those of types and cases are snake_case. Write `update_particles`."},
		{"constant spelling", "E3003", "let @MAX_SIZE = 0\nfn main() {}", "Names other than those of types and cases are snake_case. Write `max_size`."},
		{"parameter spelling", "E3003", "fn f(@maxSize: i32) {}\nfn main() {}", "Names other than those of types and cases are snake_case. Write `max_size`."},
		{"field spelling", "E3003", "struct Box {\n    @maxSize: i32\n}\nfn main() {}", "Names other than those of types and cases are snake_case. Write `max_size`."},
		{"struct spelling", "E3004", "struct @particle_set {\n    x: i32\n}\nfn main() {}", "Names of types and cases are PascalCase. Write `ParticleSet`."},
		{"primitive as value", "E3005", "let x = @i32\nfn main() {}", ""},
		{"function as type", "E3005", "fn f(x: @main) {}\nfn main() {}", ""},
		{"missing main", "E3006", "@// comment\nfn helper() {}", ""},
		{"wrong main signature", "E3006", "fn @main(x: i32) {}", ""},
		{"wrong main result", "E3006", "fn @main() -> i32 {}", ""},
		{"wrong main declaration", "E3006", "let @main = 1\nfn main() {}", ""},
		{"integer literal needs float", "E4001", "let x: f32 = (@-0x10)\nfn main() {}", "Write `-16.0` for a float."},
		{"integer negative zero needs float", "E4001", "let x: f32 = @-0\nfn main() {}", "Write `0.0` for a float."},
		{"mixed literal expression", "E4001", "let x = @1 + 2.0\nfn main() {}", "Write `1.0` for a float."},
		{"typed partner takes priority", "E4001", "let n: i64 = 0\nlet x: i32 = 1 + (@n)\nfn main() {}", ""},
		{"comparison types", "E4001", "let x = 1 == @2.0\nfn main() {}", ""},
		{"inferred array element type", "E4001", "let x = [1, @true]\nfn main() {}", ""},
		{"array expected primitive", "E4001", "let x: i32 = @[true]\nfn main() {}", ""},
		{"filled expected primitive", "E4001", "let x: i32 = @filled(0)\nfn main() {}", ""},
		{"struct field type", "E4001", "struct Box {\n    x: i32\n}\nlet x = Box{x: @true}\nfn main() {}", ""},
		{"float remainder", "E4002", "let x: bool = 5.0 @% 2.0\nfn main() {}", ""},
		{"folded unsigned minus", "E4002", "let x: u8 = @- 0\nfn main() {}", ""},
		{"boolean operand", "E4002", "let x = true @and 1\nfn main() {}", ""},
		{"integer literal overflow", "E4004", "let x: i8 = -(@128)\nfn main() {}", ""},
		{"float literal overflow", "E4004", "let x: f32 = @-1.0e39\nfn main() {}", ""},
		{"conversion arity", "E4007", "let x = @bool()\nfn main() {}", ""},
		{"builtin arity", "E4007", "let x = @zeroed(1)\nfn main() {}", ""},
		{"struct literal shape", "E4008", "struct Box {\n    x: i32\n    y: i32\n}\nlet x = @Box{y: 0, x: 1}\nfn main() {}", ""},
		{"untyped empty array", "E4009", "let x = (@[])\nfn main() {}", ""},
		{"untyped filled", "E4009", "let x = @filled(1)\nfn main() {}", ""},
		{"untyped zeroed", "E4009", "let x = @zeroed()\nfn main() {}", ""},
		{"noninteger length", "E4010", "fn f(x: [(@true)]i8) {}\nfn main() {}", ""},
		{"negative length", "E4010", "fn f(x: [@-1]i8) {}\nfn main() {}", ""},
		{"out of range length", "E4010", "fn f(x: [@2147483648]u8) {}\nfn main() {}", ""},
		{"struct containment", "E4011", "struct @Box {\n    x: [0]Other\n}\nstruct Other {\n    x: Box\n}\nfn main() {}", ""},
		{"array type size", "E4012", "fn f() -> @[2][8388609]u8 {}\nfn main() {}", ""},
		{"innermost type size", "E4012", "struct Box {\n    data: [2]@[16777217]u8\n}\nfn main() {}", ""},
		{"struct padding size", "E4012", "struct @Box {\n    data: [16777209]u8\n    aligned: i64\n}\nfn main() {}", ""},
		{"inferred array literal size", "E4012", "let a: [8388609]u8 = zeroed()\nlet b = @[copy(a), copy(a)]\nfn main() {}", ""},
		{"empty struct", "E4013", "struct @Empty {}\nfn main() {}", ""},
		{"bool conversion", "E4014", "let x = @bool(1)\nfn main() {}", ""},
		{"same type conversion", "E4014", "let x = @i64(1)\nfn main() {}", ""},
		{"bad shift amount", "E4015", "let n: i32 = 1\nlet x = 1 @<< n\nfn main() {}", ""},
		{"length mismatch", "E4018", "let a: [2]i32 = @[true]\nfn main() {}", ""},
		{"implicit copy", "E6001", "let a: [2]i32 = zeroed()\nlet b = (@a)\nfn main() {}", "Write `copy(x)` to copy it."},
		{"unnecessary copy", "E6002", "let a = 1\nlet b = @copy((a))\nfn main() {}", ""},
		{"left stop first", "E7001", "let x = (1 @/ 0) + (2 / 0)\nfn main() {}", ""},
		{"division stops", "E7001", "let x = 1 @/ 0\nfn main() {}", ""},
		{"conversion stops", "E7001", "let x = @u8(-1)\nfn main() {}", ""},
		{"shift stops", "E7001", "let x: u8 = 1 @<< 8\nfn main() {}", ""},
		{"array length stops", "E7001", "fn f(x: [1 @/ 0]i32) {}\nfn main() {}", ""},
		{"uninitialized global", "E7002", "let @x\nfn main() {}", ""},
		{"forbidden call", "E7002", "let x = @missing(unknown)\nfn main() {}", ""},
		{"field access", "E7002", "let x = (1)@.x\nfn main() {}", ""},
		{"indexing", "E7002", "let x = (1)@[false]\nfn main() {}", ""},
		{"copy non-name", "E7002", "let x = copy((@1 / 0))\nfn main() {}", ""},
		{"cycle", "E7003", "let @b: i32 = a\nlet a: i32 = b\nfn main() {}", ""},
		{"type and struct cycle", "E7003", "struct Box {\n    data: [n]u8\n}\nlet @n = i32(x)\nlet x: Box = zeroed()\nfn main() {}", ""},
		{"cycle in skipped arguments", "E7003", "let @a = clock_ns(b)\nlet b = a\nfn main() {}", ""},
		{"global size limit", "E9001", "let a: [16777216]u8 = zeroed()\nlet b = copy(a)\nlet c = copy(b)\nlet d = copy(c)\nlet @e = 0\nfn main() {}", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source, at := marked(t, test.source)
			got := Check(parse(t, source))
			if got == nil || got.Code != test.code || got.Position != at || got.Help != test.help {
				t.Errorf("got %#v, want %s at %v with help %q", got, test.code, at, test.help)
			}
		})
	}
}

func TestNamingSuggestions(t *testing.T) {
	// Section 13.5 requires the naming help even when the suggestion is omitted.
	tests := []struct {
		name, identifier, suggestion string
		structure                    bool
	}{
		{"acronym to snake case", "HTTPServer2", "http_server2", false},
		{"acronym to Pascal case", "HTTPServer2_", "HttpServer2", true},
		{"snake case to Pascal case", "http_server2", "HttpServer2", true},
		{"digit-led word to Pascal case", "particle_2d", "Particle2d", true},
		{"digits stay with the preceding word", "Particle2d", "particle2d", false},
		{"digit before uppercase to snake case", "render2D", "render2_d", false},
		{"digit before uppercase to Pascal case", "render2D", "Render2D", true},
		{"repeated underscores to snake case", "Kind_of__X", "kind_of_x", false},
		{"repeated underscores to Pascal case", "Kind_of__X", "KindOfX", true},
		{"trailing underscores to snake case", "max_speed__", "max_speed", false},
		{"trailing underscores to Pascal case", "max_speed__", "MaxSpeed", true},
		{"uppercase to snake case", "MAX", "max", false},
		{"uppercase to Pascal case", "MAX_SPEED", "MaxSpeed", true},
		{"keyword", "RETURN", "", false},
		{"reserved snake case", "WHILE", "", false},
		{"reserved Pascal case", "option", "", true},
		{"predeclared builtin", "PRINT", "", false},
		{"predeclared primitive", "I32", "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source := "fn @" + test.identifier + "() {}"
			code, help := "E3003", "Names other than those of types and cases are snake_case."
			if test.structure {
				source = "struct @" + test.identifier + " {\n    x: i32\n}"
				code, help = "E3004", "Names of types and cases are PascalCase."
			}
			if test.suggestion != "" {
				help += " Write `" + test.suggestion + "`."
			}
			source, at := marked(t, source+"\nfn main() {}")
			got := Check(parse(t, source))
			if got == nil || got.Code != code || got.Position != at || got.Help != help {
				t.Errorf("got %#v, want %s at %v with help %q", got, code, at, help)
			}
		})
	}
}

func TestNamingSuggestionsRejectInvalidResult(t *testing.T) {
	// The lexer rejects leading underscores before the naming check.
	// Supply a token directly to exercise the section 13.5 validity guard.
	name := lexer.Token{Kind: lexer.Identifier, Text: "_2d"}
	tests := []struct {
		code, help string
		structure  bool
	}{
		{"E3003", "Names other than those of types and cases are snake_case.", false},
		{"E3004", "Names of types and cases are PascalCase.", true},
	}
	for _, test := range tests {
		t.Run(test.code, func(t *testing.T) {
			var got lexer.Diagnostic
			c := checker{report: func(d lexer.Diagnostic) { got = d }}
			c.naming(name, test.structure)
			if got.Code != test.code || got.Help != test.help {
				t.Errorf("got %#v, want %s with help %q", got, test.code, test.help)
			}
		})
	}
}

func TestFirstDeclarationDiagnostic(t *testing.T) {
	tests := []struct{ source, code string }{
		{"let x: u8 = 300 + unknown", "E3001"},
		{"let x: i32 = missing + true", "E3001"},
		{"let x: u8 = -(1.0)", "E4001"},
		{"let x = 1 << 1.0", "E4001"},
		{"let a: i32 = 3\nlet b: i64 = 4\nlet x = a + b", "E4001"},
		{"let x: Missing = 300", "E3001"},
		{"let y: Missing = zeroed()", "E3001"},
		{"let x: i32 = [0, zeroed(), filled(0)]", "E4001"},
		{"let x: [1]i32 = [unknown]", "E3001"},
		{"let x: i32 = filled(zeroed())", "E4001"},
		{"let x = f32(1, 2)", "E4007"},
		{"let x = f32(missing)", "E3001"},
		{"let x = bool(1)", "E4014"},
		{"let x = clock_ns(missing)", "E7002"},
		{"let x = (1).len", "E7002"},
		{"let x = (1)[0]", "E7002"},
		{"fn f(a: [1 == 0]i32) {}", "E4010"},
		{"fn f(a: [1 / 0]i32) {}", "E7001"},
		{"fn f(a: [2147483648]u8) {}", "E4010"},
		{"let n = 1\nlet values: [n]i32 = [true]", "E4001"},
		{"let n = clock_ns()\nlet values: [n]i32 = [1]", "E7002"},
		{"let n = 1\nlet values: [n]i32 = filled(true)", "E4001"},
		{"let n = clock_ns()\nlet values: [n]i32 = filled(1)", "E7002"},
		{"let x: [16777217]u8 = [1, 2]", "E4012"},
		{"let a: [2]i32 = zeroed()\nlet x: [1]i32 = a", "E4001"},
		{"let a: [2]i32 = zeroed()\nlet x: i32 = [a]", "E4001"},
		{"let a = f32(1.0)\nlet x = copy(a)", "E6002"},
		{"let a = missing\nlet x = copy(a)", "E3001"},
		{"let a = i32(b)\nlet b = a\nlet c = a + true", "E7003"},
		{"let a: i64 = b / 0\nlet b = a", "E7003"},
		{"let a = 1\nlet c = missing + a", "E3001"},
		{"let a = missing\nlet b = (1 / 0) + a", "E3001"},
		{"let a: i64 = missing\nlet b = (1 / 0) + a", "E3001"},
		{"let a: i64 = 1 / 0\nlet b = a / 0", "E7001"},
		{"struct Box {\n    n: i64\n    n: Box\n}\nlet b = Box{n: 1}", "E3002"},
		{"struct Box {\n    n: Missing\n}\nlet b = Box{n: 1}", "E3001"},
		{"struct Box {\n    n: i64\n    n: [16777216]u8\n}\nlet b = Box{n: 1}\nlet alias = b", "E3002"},
		{"let a = 1\nlet a: i64 = 1\nlet b: [a]i32 = [1]", "E3002"},
		{"let a: i64 = 1 / 0\nlet b: [a]i32 = [1]", "E7001"},
		{"let a: [16777216]u8 = zeroed()\nlet b = copy(a)\nlet c = copy(b)\nlet d = copy(c)\nlet e = 1 / 0", "E9001"},
		{"let a: [16777216]u8 = zeroed()\nlet b = copy(a)\nlet c = copy(b)\nlet d = copy(c)\nlet e = 1 / 0\nfn f(x: [e]u8) {}", "E9001"},
		{"let e = 1 / 0\nfn f(x: [e]u8) {}", "E7001"},
	}
	for _, test := range tests {
		t.Run(test.source, func(t *testing.T) {
			if got := Check(parse(t, test.source+"\nfn main() {}")); got == nil || got.Code != test.code {
				t.Errorf("got %v, want %s", got, test.code)
			}
		})
	}
}

func TestBodyErrorsBeforeLaterDeclarations(t *testing.T) {
	const body = "fn main() {\n    print(missing)\n}\n"
	checkDiagnostics(t, body+"let x: i32 = true", "E3001@2:11 E4001@4:14")
	checkDiagnostics(t, body+"let a: [2]i32 = zeroed()\nlet b = a", "E3001@2:11 E6001@5:9")
	checkDiagnostics(t, body+"fn f(x: [1 / 0]i32) {}", "E3001@2:11 E7001@4:12")
}

func TestAcceptedDeclarations(t *testing.T) {
	const source = `let a: [n]u8 = [255, 0, 2]
let n = 1 + i32(2)
let b = copy((a))
let c: [0]Box = filled(Box{len: [], copy: false})
let edge: i8 = - 128
let signed: i8 = edge >> 7
let complement: u64 = ~0
let decimal: f32 = f32(complement)
let finite: u8 = u8(-0.5)
let ok = false and 1 / 0 == 0
let also_ok = true or 1 / 0 == 0
let rounded: f32 = 16777216.0 + 1.0
let same = rounded == 16777216.0
struct Box {
    len: [0]i64
    copy: bool
}
fn f(x: [n]i16) -> Box {
    return zeroed()
}
fn main() {}`
	if got := Check(parse(t, source)); got != nil {
		t.Fatal(got.Format("test.chi"))
	}
}

func TestComputedSignatureArrayLengths(t *testing.T) {
	// Rule 5.3 allows constant expressions for array lengths.
	const source = `fn duplicate(input: [(2 + 2) * 1]i64) -> [(2 + 2) * 1]i64 {
    return copy(input)
}

fn main() {}
`
	if got := Check(parse(t, source)); got != nil {
		t.Fatal(got.Format("test.chi"))
	}
}

func TestConstantValuesAndLayout(t *testing.T) {
	const source = `struct Layout {
    first: u8
    middle: [0]i64
    last: i64
}
let bytes: Layout = zeroed()
let count = -7 / 2
let rem = -7 % 2
let shift = -7 >> 1
let bits: u8 = ~0
let rounded: f32 = 16777216.0 + 1.0
let equal = rounded == 16777216.0
let nan = 0.0 / 0.0
let unordered = nan != nan
fn main() {}`
	c, diagnostic := analyze(parse(t, source))
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	ints := map[string]int64{"count": -3, "rem": -1, "shift": -4, "bits": 255}
	for name, want := range ints {
		if got := c.globalValue(c.names[name].(*ast.Binding)); got == nil || got.integer.Int64() != want {
			t.Errorf("%s: got %v, want %d", name, got, want)
		}
	}
	for _, name := range []string{"equal", "unordered"} {
		if got := c.globalValue(c.names[name].(*ast.Binding)); got == nil || !got.boolean {
			t.Errorf("%s: got %v, want true", name, got)
		}
	}
	layout := c.records[c.names["Layout"].(*ast.Struct)]
	if c.layout(layout) != 16 || layout.align != 8 {
		t.Errorf("layout is %d bytes, alignment %d", layout.size, layout.align)
	}
}
