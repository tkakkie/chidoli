package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func checkedV003(t *testing.T, source string) *checker {
	t.Helper()
	tree := parse(t, source)
	c, d := analyze(tree)
	if d != nil {
		t.Fatalf("expected completed checks, got %+v", d)
	}
	return c
}

func TestTaggedIdentityAndConstants(t *testing.T) {
	c := checkedV003(t, `type Count = distinct i16
type Other = distinct i16
type Flag = distinct bool
type Distance = distinct f32
union A {
    Empty
    Value(Count)
}
union B {
    Empty
    Value(Count)
}
let a = A.Value(2)
let again: A = zeroed()
let b = B.Empty
let n: Count = 3
let m = Count(4)
let other = Other(3)
let total = i16(n * 2 + m)
let same = Flag(true) == Flag(true)
let rounded = f32(Distance(16777216.0) + 1.0)
let inferred = Some(n)
let written: Option[Count] = None
let different = Some(other)
let success: Result[Count, A] = Ok(1)
let failure: Result[Count, A] = Err(A.Empty)
let changed: Result[Count, B] = zeroed()
let reversed: Result[A, Count] = zeroed()
fn main() {
    let local = ok_or(inferred, a)
}
`)
	g := func(name string) *global { return c.globals[c.names[declarationKey{name: name}].(*ast.Binding)] }
	for _, pair := range []struct {
		a, b string
		same bool
	}{
		{"a", "again", true}, {"a", "b", false}, {"n", "m", true}, {"n", "other", false},
		{"inferred", "written", true}, {"inferred", "different", false},
		{"success", "failure", true}, {"success", "changed", false}, {"success", "reversed", false},
	} {
		if (g(pair.a).typ == g(pair.b).typ) != pair.same {
			t.Errorf("identity of %s and %s", pair.a, pair.b)
		}
	}
	local := c.names[declarationKey{name: "main"}].(*ast.Function).Body.Stmts[0].(*ast.Binding)
	if c.Body(c.names[declarationKey{name: "main"}].(*ast.Function)).bindings[local].typ != g("success").typ {
		t.Error("ok_or did not reuse the written Result type")
	}
	if g("total").value.integer.Int64() != 10 || !g("same").value.boolean || g("rounded").value.float != 16777216 {
		t.Error("distinct constant arithmetic")
	}
	for name, tag := range map[string]int{"a": 1, "again": 0, "b": 0, "inferred": 1, "written": 0, "success": 0, "failure": 1, "changed": 0} {
		if v := g(name).value; v == nil || v.tag != tag {
			t.Errorf("%s: got %+v, want tag %d", name, v, tag)
		}
	}
	if g("a").value.elements[0].integer.Int64() != 2 {
		t.Error("lost union payload")
	}
}

func TestTaggedDiagnostics(t *testing.T) {
	const external = "A C function takes and returns only numbers and `bool`."
	for _, tt := range []struct{ source, code, help string }{
		{"extern \"read\" fn read(x: @str)", "E4020", external},
		{"extern \"read\" fn read() -> @[]u8", "E4020", external},
		{"union Bad {\n    @bad_case\n}", "E3004", "Names of types and cases are PascalCase. Write `BadCase`."},
		{"type Distance = distinct f32\nlet d: Distance = @-0x10", "E4001", "Write `-16.0` for a float or a distinct type of one."},
		{"let o: Option[[1]i32] = None\nlet p = @o", "E6001", "Write `copy(x)` to copy it."},
		{"type N = distinct i8\nlet n: N = 127 @+ 1", "E7001", ""},
		{"union U {\n    V(i32)\n}\nlet v = U.V(1 @/ 0)", "E7001", ""},
		{"let v = @Missing.Circle(1.0)", "E3001", ""},
		{"let v = @Missing{}", "E3001", ""},
		{"let v: Result[i32, @Missing] = Err(None)", "E3001", ""},
		{"union @U {\n    Value(Result[i32, Option[S]])\n}\nstruct S {\n    u: [0]U\n}", "E4011", ""},
		{"let @v = U.Empty\nunion U {\n    Empty\n    Other([v]u8)\n}", "E7003", ""},
		{"union @U {}\nfn later() {\n    defer print(1)\n}", "E4013", ""},
		{"union U {\n    V(i32)\n}\nfn f() {\n    var x: i32\n    let v = U.V(@x)\n}", "E5001", ""},
		{"fn take(x: mut i64, y: Option[i64]) {}\nfn f() {\n    var n = 1\n    take(@mut n, Some(n))\n}", "E5009", "Nothing else in the statement may use what is passed as `mut`. Bind the value with `let` first, or pass the whole and the indices: `f(mut a, i, j)`."},
	} {
		source, at := marked(t, tt.source+"\nfn main() {}")
		if d := Check(parse(t, source)); d == nil || d.Code != tt.code || d.Position != at || d.Help != tt.help {
			t.Errorf("%s: got %+v, want %s at %v with help %q", source, d, tt.code, at, tt.help)
		}
	}
}

func TestCaseValueInArrayLength(t *testing.T) {
	// Rule 5.3 still checks the length when the case payload has no type context.
	for _, tt := range []struct{ length, code string }{
		{"@U.V(1)", "E4010"},
		{"@i64(U.V(1))", "E4014"},
		{"@1 + U.V(1)", "E4001"},
		{"copy(@U.V(1))", "E7002"},
		{"@U.V(None)", "E4010"},
	} {
		t.Run(tt.length, func(t *testing.T) {
			source, at := marked(t, "union U {\n    V(i32)\n}\nlet x: ["+tt.length+"]u8 = zeroed()\nfn main() {}")
			if d := Check(parse(t, source)); d == nil || d.Code != tt.code || d.Position != at {
				t.Errorf("got %+v, want %s at %v", d, tt.code, at)
			}
		})
	}
}

func TestDistinctZeroConstant(t *testing.T) {
	// Rules 5.3 and 5.15 allow the zero value to feed distinct arithmetic
	// and, after conversion to the base type, an array length.
	c := checkedV003(t, `type Count = distinct i16
let z: Count = zeroed()
let n = z + 1
let data: [i16(n)]u8 = zeroed()
fn main() {}
`)
	count := c.records[c.names[declarationKey{name: "Count"}]]
	for _, tt := range []struct {
		name string
		want int64
	}{{"z", 0}, {"n", 1}} {
		g := c.globals[c.names[declarationKey{name: tt.name}].(*ast.Binding)]
		if g.typ != count || g.value == nil || g.value.integer == nil || g.value.integer.Int64() != tt.want {
			t.Errorf("%s: want constant %d of type Count, got type %+v and value %+v", tt.name, tt.want, g.typ, g.value)
		}
	}
	data := c.globals[c.names[declarationKey{name: "data"}].(*ast.Binding)]
	if data.typ.length != 1 || data.value == nil {
		t.Errorf("data: want a constant array of length 1, got length %d and value %+v", data.typ.length, data.value)
	}
}

func TestRedeclaredCasePayload(t *testing.T) {
	// Rule 5.13 excludes redeclared cases while still checking their types.
	p := parse(t, `union D {
    A
    A(D)
}
union U {
    A
    A([1]i64)
    A(Missing)
}
fn main() {}
`)
	var codes []string
	c := newChecker(p, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
	c.declare(p)
	c.prepare(c.cycles(p.Decls))
	c.sizeDeclarations(p)
	if got := strings.Join(codes, ","); got != "E3002,E3002,E3002,E3001" {
		t.Errorf("got %s, want three redeclaration errors and one undefined payload type error", got)
	}
	for _, name := range []string{"D", "U"} {
		typ := c.records[c.names[declarationKey{name: name}]]
		if typ.size != 4 || typ.align != 4 || typ.copyKind != copyOrdinary {
			t.Errorf("%s: got size %d, alignment %d and copy class %v, want an ordinary 4-byte tag", name, typ.size, typ.align, typ.copyKind)
		}
	}
}

func TestTaggedLimits(t *testing.T) {
	const main = "\nfn main() {}"
	for _, tt := range []struct {
		format string
		limit  int
	}{
		{"union U {\n    Data([%d]u8)\n    Wide(i64)\n}", 16777208},
		{"fn f(x: ref Option[[%d]u8]) {}", 16777212},
		{"fn f(x: ref Result[i64, [%d]u8]) {}", 16777208},
		{"fn f(x: ref [%d]u8) {\n    let o = Some(copy(x))\n}", 16777212},
		{"fn f(x: ref Option[[%d]u8]) {\n    let r = ok_or(copy(x), 1)\n}", 16777208},
		{"fn take(x: ref []Option[[%d]u8]) {}\nfn f() {\n    take([None, None])\n}", 8388604},
	} {
		checkedV003(t, fmt.Sprintf(tt.format, tt.limit)+main)
		if d := Check(parse(t, fmt.Sprintf(tt.format, tt.limit+1)+main)); d == nil || d.Code != "E4012" {
			t.Errorf("%s: got %+v", tt.format, d)
		}
	}
	var chain strings.Builder
	chain.WriteString("union U1 {\n    Empty\n}\n")
	for i := 2; i <= 1000; i++ {
		fmt.Fprintf(&chain, "union U%d {\n    V(U%d)\n}\n", i, i-1)
	}
	checkedV003(t, chain.String()+"fn f(x: ref []U1000) {}"+main)
	for _, extra := range []string{"fn f(x: @Option[U1000]) {}", "fn f(x: @Result[u8, U1000]) {}", "fn f(x: U1000) {\n    let o = @Some(x)\n}", "fn f(o: Option[u8], x: U1000) {\n    let r = @ok_or(o, x)\n}", "union @U1001 {\n    V(U1000)\n}"} {
		s, at := marked(t, chain.String()+extra+main)
		if d := Check(parse(t, s)); d == nil || d.Code != "E4012" || d.Position != at {
			t.Errorf("%s: got %+v, want E4012 at %v", extra, d, at)
		}
	}
}

func TestPredeclaredOnlyRedeclaration(t *testing.T) {
	p := parse(t, "fn Option(Some: i32) {}\nunion i32 {\n    None\n}\nfn main() {}")
	var codes []string
	c := newChecker(p, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
	c.declare(p)
	if strings.Join(codes, ",") != "E3002,E3002,E3002" {
		t.Fatal(codes)
	}
}

func TestTaggedStorageLimits(t *testing.T) {
	const main = "fn main() {}"
	const global = "let %s: Option[[16777212]u8] = None\n"
	var globals strings.Builder
	for _, name := range []string{"a", "b", "c", "d"} {
		fmt.Fprintf(&globals, global, name)
	}
	checkedV003(t, globals.String()+main)
	const frame = "union Wide {\n    Data([16777148]u8)\n}\nfn f(a: Wide, b: Wide, c: Wide, d: Wide%s) {}\n"
	checkedV003(t, fmt.Sprintf(frame, "")+main)
	symbol := strings.Repeat("a", 255)
	checkedV003(t, "extern \""+symbol+"\" fn f()\n"+main)
	for _, tt := range []struct{ source, code string }{
		{globals.String() + "let @over = true\n", "E9001"},
		{strings.Replace(fmt.Sprintf(frame, ", e: bool"), "fn f", "fn @f", 1), "E4019"},
		{"extern @\"" + symbol + "a\" fn f()\n", "E3007"},
		{"extern \"foo\" fn f()\nextern @\"f\\u{6f}o\" fn g()\n", "E3007"},
	} {
		source, at := marked(t, tt.source+main)
		if d := Check(parse(t, source)); d == nil || d.Code != tt.code || d.Position != at {
			t.Errorf("got %+v, want %s at %v", d, tt.code, at)
		}
	}
}

func TestMutNone(t *testing.T) {
	for _, tt := range []struct{ name, head, statement, code string }{
		{"option", "fn f(o: mut Option[i64]) {}\n\n", "f(mut @None)", "E5003"},
		{"doubtful function", "fn f(o: mut Option[@Missing]) {}\n\n", "f(mut None)", "E3001"},
		{"doubtful parameter type", "struct S {\n    x: @Missing\n}\n\nfn f(o: mut Option[S]) {}\n\n", "f(mut None)", "E3001"},
		{"other type", "fn f(o: mut i64) {}\n\n", "f(mut @None)", "E4001"},
		{"assignment", "", "@None = Some(1)", "E4009"},
		{"append", "", "append(mut @None, 1)", "E4009"},
		{"allocation", "", "var items: List[i64] = alloc_list(mut @None, 1)", "E4009"},
		{"value parameter", "fn f(o: Option[i64]) {}\n\n", "f(@mut None)", "E4021"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source, at := marked(t, tt.head+"fn main() {\n    "+tt.statement+"\n}\n")
			_, d := analyzeAll(parse(t, source))
			if d == nil || d.Code != tt.code || d.Position != at || len(d.Rest) != 0 || d.More != 0 {
				t.Fatalf("got %+v, want only %s at %v", d, tt.code, at)
			}
		})
	}
}

func TestImmutabilityWithUnknownTypeOrLength(t *testing.T) {
	// Rules 3.7, 6.20, 7.3, 8.3, 13.3 and 17.2. Mark any independent E5003 in the body.
	const record = "struct S {\n    x: @Missing\n    y: i32\n}\n\n"
	const change = "fn f(x: mut i32) {}\n\n"
	const index = "let n = @missing\n\n" + change
	const globalArray = "let g: [2]i32 = [1, 2]\n" + index
	const globalStruct = record + "let gs: S = zeroed()\n\n" + change
	const strIndex = "let n = @missing\n\nfn f(x: mut u8) {}\n\n"
	const lenField = "struct S {\n    len: i32\n}\n\n" + index
	const main = "\n\nfn main() {}"
	const borrow = record + "fn g(a: ref S, b: mut S) {}\n\n"
	const option = record + "fn f(o: mut Option[S]) {}\n\n"
	const result = "fn h() -> @Missing {\n    return 1\n}\n\n"
	for _, tt := range []struct{ name, head, body string }{
		{"unknown length", "let n = @missing\n\nfn g(o: mut Option[[n]i64]) {}\n\n", "fn main() {\n    g(mut @None)\n}"},
		{"ref parameter", borrow, "fn use(o: ref S) {\n    g(o, mut @o)\n}\n\nfn main() {}"},
		{"value parameter", record, "fn use(o: S) {\n    @o = o\n}\n\nfn main() {}"},
		{"mut parameter", record, "fn use(o: mut S) {\n    o = o\n}\n\nfn main() {}"},
		{"let borrow", option, "fn main() {\n    let q: Option[S] = None\n    f(mut @q)\n}"},
		{"var borrow", option, "fn main() {\n    var q: Option[S] = None\n    f(mut q)\n}"},
		{"initialized let", result, "fn main() {\n    let c = h()\n    @c = 1\n}"},
		{"var assignment", result, "fn main() {\n    var c = h()\n    c = 1\n}"},
		{"uninitialized let", record, "fn main() {\n    let c: S\n    c = 1\n}"},
		{"loop variable", result, "fn main() {\n    for i in 0..h() {\n        @i = 1\n    }\n}"},
		{"unknown index", index, "fn g(a: [2]i32) {\n    @a[n] = 1\n}" + main},
		{"unknown index borrow", index, "fn k(a: ref [2]i32) {\n    f(mut @a[n])\n}" + main},
		{"nested index borrow", index, "fn k(a: ref [2][2]i32) {\n    f(mut @a[n][0])\n}" + main},
		{"unknown indexed length", index, "fn g(a: ref [2][2]i32) {\n    a[n].len = 1\n    f(mut a[n].len)\n}" + main},
		{"after unknown length", index, "fn g(a: ref [2][2]i32) {\n    a[n].len.x[0] = 1\n    f(mut a[n].len[0].x)\n}" + main},
		{"unknown slice length", record + change, "fn g(p: ref []S) {\n    p.len = 1\n    f(mut p.len)\n}" + main},
		{"unknown rows length", record + change, "fn g(p: ref Pool[S]) {\n    p.rows.len = 1\n    f(mut p.rows.len)\n}" + main},
		{"unknown result length", result + change, "fn main() {\n    let c = h()\n    c.len = 1\n    f(mut c.len)\n}"},
		{"len field", lenField, "fn g(s: ref S) {\n    @s.len = 1\n}" + main},
		{"len field borrow", lenField, "fn g(s: ref S) {\n    f(mut @s.len)\n}" + main},
		{"global element", globalArray, "fn main() {\n    @g[n] = 1\n}"},
		{"global element borrow", globalArray, "fn main() {\n    f(mut @g[n])\n}"},
		{"global field", globalStruct, "fn main() {\n    @gs.y = 1\n}"},
		{"global field borrow", globalStruct, "fn main() {\n    f(mut @gs.y)\n}"},
		{"string element", strIndex, "fn main() {\n    var s: str = \"abc\"\n    @s[n] = 65\n}"},
		{"string element borrow", strIndex, "fn main() {\n    var s: str = \"abc\"\n    f(mut @s[n])\n}"},
		{"nested string index", strIndex, "fn main() {\n    var s: str = \"abc\"\n    s[n][0] = 65\n}"},
		{"nested string index borrow", strIndex, "fn main() {\n    var s: str = \"abc\"\n    f(mut s[n][0])\n}"},
		{"mutable bytes", strIndex, "fn g(s: mut []u8) {\n    s[n] = 65\n    f(mut s[n])\n}" + main},
		{"mutable index", index, "fn g(a: mut [2]i32) {\n    a[n] = 1\n    f(mut a[n])\n}" + main},
		{"let index", index, "fn main() {\n    let a: [2]i32 = zeroed()\n    @a[n] = 1\n}"},
		{"var index", index, "fn main() {\n    var a: [2]i32 = zeroed()\n    a[n] = 1\n    f(mut a[n])\n}"},
		{"field", record, "fn g(s: S) {\n    @s.y = 1\n}" + main},
		{"field borrow", record + change, "fn k(s: ref S) {\n    f(mut @s.y)\n}" + main},
		{"mutable field", record + change, "fn g(s: mut S) {\n    s.y = 1\n    f(mut s.y)\n}" + main},
		{"nested field", record, "fn m(s: ref [2]S) {\n    @s[0].y = 1\n}" + main},
		{"mutable nested field", record, "fn m(s: mut [2]S) {\n    s[0].y = 1\n}" + main},
		{"uninitialized let field", record, "fn main() {\n    let s: S\n    @s.y = 1\n}"},
		{"var field", record + change, "fn main() {\n    var s: S\n    s.y = 1\n    f(mut s.y)\n}"},
		{"var nested field", record, "fn main() {\n    var s: [2]S\n    s[0].y = 1\n}"},
		{"loop element", result, "fn main() {\n    for i in 0..h() {\n        @i[0] = 1\n    }\n}"},
		{"doubtful root", index, "fn main() {\n    n[0] = 1\n    f(mut n[0])\n}"},
		{"doubtful field root", index, "fn main() {\n    n.y = 1\n    f(mut n.y)\n}"},
		{"unknown call result", index + "fn read(x: mut i32) -> i32 {\n    return x\n}\n\n",
			"fn g(a: mut [2]i32) {\n    let b: bool = read(mut a[n])\n}" + main},
	} {
		t.Run(tt.name, func(t *testing.T) {
			head, first := marked(t, tt.head)
			source := head + tt.body + "\n"
			var second lexer.Position
			if strings.Contains(source, "@") {
				source, second = marked(t, source)
			}
			_, d := analyzeAll(parse(t, source))
			if d == nil || d.Code != "E3001" || d.Position != first || d.More != 0 {
				t.Fatalf("got %+v, want E3001 at %v first", d, first)
			}
			if second.Line == 0 {
				if len(d.Rest) != 0 {
					t.Fatalf("unexpected diagnostics: %+v", d.Rest)
				}
			} else if len(d.Rest) != 1 || d.Rest[0].Code != "E5003" || d.Rest[0].Position != second {
				t.Fatalf("got %+v after E3001, want only E5003 at %v", d.Rest, second)
			}
		})
	}
	requireFlowError(t, "fn g(a: [2]i32) {\n    @a.len = 1\n}"+main+"\n", "E5008")
	requireFlowError(t, "fn main() {\n    @missing[0] = 1\n}\n", "E3001")
}

func TestConstructorUnknownContext(t *testing.T) {
	const source = `struct Bad {
    x: Missing
}

fn main() {
    let v: Result[u8, Bad] = Err(None)
}
`
	_, d := analyzeAll(parse(t, source))
	if d == nil || d.Code != "E3001" || len(d.Rest) != 0 || d.More != 0 {
		t.Errorf("got %+v, want only E3001 for the field type", d)
	}
	for _, tt := range []struct{ statement, code string }{
		{"let v: Option[Missing] = Some(Ok(1))", "E3001"},
		{"let v: Result[u8, Missing] = ok_or(None, Some(Ok(1)))", "E3001"},
		{"let v: u8 = Some(Ok(1))", "E4001"},
		{"let v = Some(None, Err(1))", "E4007"},
		{"let v = Missing.Circle(None)", "E3001"},
	} {
		_, codes := checkAllDeclarationErrors(t, "fn main() {\n    "+tt.statement+"\n}")
		if len(codes) != 1 || codes[0] != tt.code {
			t.Errorf("%s: got %v, want only %s", tt.statement, codes, tt.code)
		}
	}
}

func TestConversionUnknownBase(t *testing.T) {
	// Rule 13.3 gives the conversion and its operand unknown types.
	for _, arg := range []string{"1", "None", "true"} {
		t.Run(arg, func(t *testing.T) {
			c, codes := checkAllDeclarationErrors(t, "type A = distinct Missing\nlet x = A("+arg+")\nfn main() {}")
			g := c.globals[c.names[declarationKey{name: "x"}].(*ast.Binding)]
			if len(codes) != 1 || codes[0] != "E3001" || g.typ != unknown {
				t.Errorf("got diagnostics %v and type %+v, want only E3001 and an unknown type", codes, g.typ)
			}
		})
	}
}
