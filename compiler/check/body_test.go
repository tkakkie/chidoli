package check

import (
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

const bodyDeclarations = `struct Point {
    x: i32
    len: i64
}
struct Bag {
    items: [1]i32
}
let length = 1
let global = 2
fn sink(input: i32) {}
fn scalar() -> i32 {
    return 0
}
fn make_bag() -> Bag {
    return zeroed()
}
`

func inMain(body string) string {
	return bodyDeclarations + "fn main() {\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n}"
}

func TestBodyDiagnosticAnchors(t *testing.T) {
	tests := []struct {
		name, code, body, help string
	}{
		{"self in initializer", "E3001", "let x = @x", ""},
		{"self in type", "E3001", "let x: [@x]i32", ""},
		{"unbound callee", "E3001", "@missing(zeroed())", ""},
		{"unbound struct", "E3001", "let x = @Missing{x: zeroed()}", ""},
		{"loop bounds exclude counter", "E3001", "for i in 0..@i {}", ""},
		{"loop counter leaves scope", "E3001", "for i in 0..1 {}\nprint(@i)", ""},
		{"local shadows predeclared", "E3002", "let @print = 1\nprint(2)", ""},
		{"local shadows global", "E3002", "let @global = 1", ""},
		{"nested local shadows outer", "E3002", "let x = 0\nif true {\n    let @x = 0\n}", ""},
		{"counter shadows local", "E3002", "let i = 0\nfor @i in 0..1 {}", ""},
		{"local spelling", "E3003", "let @badName = 1", "Names of functions, variables and fields are snake_case. Write `bad_name`."},
		{"counter spelling", "E3003", "for @badName in 0..1 {}", "Names of functions, variables and fields are snake_case. Write `bad_name`."},
		{"local called", "E3005", "let x = 0\n@x()", ""},
		{"local as type", "E3005", "let x = 0\nlet y: @x = zeroed()", ""},
		{"function as value", "E3005", "let x = @sink", ""},
		{"folded literal help", "E4001", "let x: f32 = (@-0x10)", "Write `-16.0` for a float."},
		{"group anchor", "E4001", "let x: i32 = (@true)", ""},
		{"typed left comparison", "E4001", "let x = 1 == @2.0", ""},
		{"literal on left typed second", "E4001", "let p: Point = zeroed()\nlet x = @1 + p", ""},
		{"expected type before literal partner", "E4001", "let n: i64 = 0\nlet x: i32 = 1 + (@n)", ""},
		{"expected type before unary operator", "E4001", "let n: i64 = 0\nlet x: i32 = -@n", ""},
		{"expected type at inner comparison", "E4001", "let a: i64 = 1\nlet b: i64 = 2\nlet y: i64 = (@a < b) + a", ""},
		{"expected type at deeper comparison", "E4001", "let a: i64 = 1\nlet b: i64 = 2\nlet y: i64 = ((@a < b) + a) * b - a", ""},
		{"required select arms", "E4001", "let x: bool = select(true, @1, 2)", ""},
		{"required wrapping operand", "E4001", "let n: i64 = 0\nlet x: i32 = wrapping_neg(@n)", ""},
		{"wrapping integer pair", "E4001", "let x = wrapping_add(@1.0, 2.0)", ""},
		{"wrapping shift left integer", "E4001", "let x = wrapping_shl(@1.0, 2)", ""},
		{"range mismatch uses second operand", "E4001", "for i in true..@1 {}", ""},
		{"range integer requirement", "E4001", "for i in @1.0..2.0 {}", ""},
		{"assert argument", "E4001", "assert(@1)", ""},
		{"print argument", "E4001", "print(@make_bag())", ""},
		{"parameter mismatch", "E4001", "sink(@true)", ""},
		{"assignment mismatch", "E4001", "var x: i32\nx = @true", ""},
		{"compound mismatch precedes operator", "E4001", "var x = false\nx += @1", ""},
		{"compound operator", "E4002", "var x = false\nx @+= true", ""},
		{"shift assignment left integer", "E4002", "var x = 0.5\nx @<<= 2", ""},
		{"literal operator before outer expected type", "E4002", "let x: bool = 5.0 @% 2.0", ""},
		{"if condition", "E4003", "if (@1 + 2) {}", ""},
		{"for condition", "E4003", "for @1 {}", ""},
		{"positive literal inside unary", "E4004", "let x: i8 = -(@128)", ""},
		{"field name", "E4005", "let p: Point = zeroed()\nprint(p.@missing)", ""},
		{"primitive field", "E4005", "print(global.@len)", ""},
		{"nonarray index", "E4006", "print(global@[0])", ""},
		{"noninteger index", "E4006", "print(make_bag().items@[true])", ""},
		{"function arity", "E4007", "@sink(0, 1)", ""},
		{"conversion arity before bool prohibition", "E4007", "let x = @bool()", ""},
		{"builtin arity", "E4007", "let x = @zeroed(2)", ""},
		{"struct field order", "E4008", "let x = @Point{len: 0, x: true}", ""},
		{"untyped local", "E4009", "let @x", ""},
		{"empty array", "E4009", "let x = (@[])", ""},
		{"no backward inference", "E4009", "let x = select(true, @zeroed(), 1)", ""},
		{"untyped filled", "E4009", "let x = @filled(zeroed())", ""},
		{"length anchor", "E4010", "var x: [(@true)]i32", ""},
		{"array type size", "E4012", "var x: @[16777217]u8", ""},
		{"array literal size", "E4012", "let a: [8388609]u8 = zeroed()\nlet x = @[copy(a), copy(a)]", ""},
		{"same-type conversion", "E4014", "let x = @i64(1)", ""},
		{"bool conversion", "E4014", "let x = @bool(1)", ""},
		{"compound shift amount", "E4015", "var x = 0\nx @<<= global", ""},
		{"wrapping shift amount", "E4015", "let x = @wrapping_shl(1, global)", ""},
		{"return in void function", "E4016", "@return zeroed()", ""},
		{"value discarded", "E4017", "@scalar(missing)", ""},
		{"conversion discarded", "E4017", "@bool(missing)", ""},
		{"builtin discarded", "E4017", "@zeroed(missing)", ""},
		{"void call as value", "E4017", "let x = @sink(1)", ""},
		{"array literal count", "E4018", "let x: [1]i32 = @[true, true]", ""},
		{"global assignment", "E5003", "@global = 0", ""},
		{"counter assignment", "E5003", "for i in 0..1 {\n    @i = 0\n}", ""},
		{"initialized let field assignment", "E5003", "let p: Point = zeroed()\n@p.x = 1", ""},
		{"uninitialized let compound assignment", "E5003", "let x: i32\n@x += 1", ""},
		{"array length assignment", "E5008", "var b: Bag\n@b.items.len = 1", ""},
		{"implicit copy through access", "E6001", "var b: Bag\nlet x = (@b).items", "Write `copy(x)` to copy it."},
		{"implicit copy through grouped index", "E6001", "var a: [1][1]i32\nlet x = (@a)[0]", "Write `copy(x)` to copy it."},
		{"copy temporary", "E6002", "let x = @copy(make_bag().items)", ""},
		{"copy primitive", "E6002", "let x = @copy(global)", ""},
		{"length evaluation stop", "E7001", "var x: [1 @/ 0]i32", ""},
		{"local used in constant context", "E7002", "let n = 1\nvar x: [@n]i32", ""},
		{"constant field access", "E7002", "var x: [global@.x]i32", ""},
		{"constant index", "E7002", "var x: [global@[0]]i32", ""},
		{"forbidden constant call skips arguments", "E7002", "var x: [@scalar(missing)]i32", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source, at := marked(t, inMain(test.body))
			got := Check(parse(t, source))
			if got == nil || got.Code != test.code || got.Position != at || got.Help != test.help {
				t.Errorf("got %#v, want %s at %v with help %q", got, test.code, at, test.help)
			}
		})
	}
}

func TestBodyDiagnosticDependencies(t *testing.T) {
	tests := []struct{ body, codes string }{
		{"let x: u8 = 300 + unknown", "E3001"},
		{"let x: i32 = true + false", "E4001"},
		{"let x: bool = 5.0 % 2.0", "E4002"},
		{"if 2.0 + 1 {}", "E4001"},
		{"let x: u8 = -(1.0)", "E4001"},
		{"let x = 1 << 1.0", "E4001"},
		{"var a: [1]i64\nprint(a[1.0])", "E4001"},
		{"let n = 1\nprint(n[unknown])", "E3001 E4006"},
		{"let x = print(unknown)", "E3001 E4017"},
		{"if sink(0) {}", "E4017"},
		{"sink(zeroed(), missing)", "E3001 E4007"},
		{"scalar(missing)", "E4017"},
		{"let x = missing(zeroed(), other)", "E3001 E3001"},
		{"let x = Point{len: true, x: zeroed()}", "E4008"},
		{"let x: [2]i32 = [true, zeroed(), missing]", "E3001 E4018"},
		{"let x: i32 = filled(zeroed())", "E4001"},
		{"if filled(zeroed()) {}", "E4001"},
		{"if [] {}", "E4001"},
		{"bool(1)", "E4017"},
		{"bool(missing, missing)", "E4017"},
		{"return zeroed()", "E4016"},
		{"let x = unknown\nlet y: i32 = x + 1", "E3001"},
		{"let x = 1 + 2.0\nlet y: i64 = x", "E4001 E4001"},
		{"let print = 1\nprint(2)", "E3002"},
		{"let x: [16777217]u8 = [1, 2]", "E4012"},
		{"var x: [1 / 0 == 0]i32", "E4010 E7001"},
		{"var x: [scalar(missing)]i32", "E7002"},
		{"let x = copy(zeroed())", "E4009"},
		{"let a: [1]i32\nlet x: i32 = [a]", "E4001"},
		{"let a: [1]i32\nsink(a, 0)", "E4007"},
		{"let a: [1]i32\nlet x = select(true, 1, a)", "E4001 E6001"},
		{"let a: [1]i32\nlet x: i32 = select(true, a, 1)", "E4001"},
		{"let a: [1]i32\nlet x = select(true, [1], a)", "E4001"},
		{"let a: [1]i32\nlet x = select(true, [i32(1)], a)", "E6001"},
		{"let a = 1\nvar x: [copy((a))]i32", "E7002"},
	}
	for _, test := range tests {
		t.Run(test.body, func(t *testing.T) {
			program := parse(t, inMain(test.body))
			var first *lexer.Diagnostic
			var codes []string
			c := checkProgram(program, func(d lexer.Diagnostic) {
				if first == nil {
					first = &d
				}
				codes = append(codes, d.Code)
			})
			if len(codes) > 0 {
				t.Fatalf("unexpected declaration diagnostics %v", codes)
			}
			c.checkBodies(program)
			assertFirstDiagnostic(t, program, first)
			slices.Sort(codes)
			if want := strings.Fields(test.codes); !slices.Equal(codes, want) {
				t.Errorf("got %v, want %v", codes, want)
			}
		})
	}
}

func TestBodyFunctionDiagnostics(t *testing.T) {
	for _, test := range []struct{ code, source string }{
		{"E4001", "fn f() -> i32 {\n    return @true\n}\nfn main() {}"},
		{"E4016", "fn f() -> i32 {\n    @return\n}\nfn main() {}"},
		{"E5003", "fn f(x: i32) {\n    @x = 1\n}\nfn main() {}"},
		{"E6001", "fn f(x: [1]i32) -> [1]i32 {\n    return @x\n}\nfn main() {}"},
		{"E7002", "fn f(n: i32) {\n    var a: [@n]i32\n}\nfn main() {}"},
		{"E3005", "let x: @scalar = 1\nfn scalar() {}\nfn main() {\n    print(missing)\n}"},
	} {
		source, at := marked(t, test.source)
		got := Check(parse(t, source))
		if got == nil || got.Code != test.code || got.Position != at {
			t.Errorf("%s: got %#v, want %s at %v", source, got, test.code, at)
		}
	}
}

func TestAcceptedBodies(t *testing.T) {
	source := inMain(`var b: Bag = Bag{items: [0]}
var a: [length]i32 = copy((b.items))
let c: [1]i32 = filled(a[0])
let d: [3][1]i32 = filled(copy(c))
let empty: [0]i32 = []
let p: Point
p = Point{x: 0, len: 7}
var q = p
q.len += 1
let n: u8 = 2
for i in 0..n {
    print(i)
}
for i in 0..a.len {
    a[i] <<= 1
    sink(a[i])
}
if zeroed() or not false {
    let x = wrapping_neg(n)
    print(wrapping_add(x, 1))
} else if false {
    let x = wrapping_mul(n, 2)
    print(wrapping_sub(x, 1))
} else {
    let x = wrapping_shl(n, 1)
    assert(x != 0)
}
for zeroed() {}
print(select(true, clock_ns(), 0))
print(select(true, copy(b), make_bag()).items[0])
let other = make_bag().items
print(d[0].len)
print(empty.len)
print(other[0])
print(u8(-1))
print(1 / 0)
print(a[99])
return`)
	if got := Check(parse(t, source)); got != nil {
		t.Fatal(got.Format("test.chi"))
	}
}

func TestTypedNestedAccess(t *testing.T) {
	source := inMain(`let b: Bag = Bag{items: [3]}
let v: i32 = b.items[0]
print(v)`)
	if got := Check(parse(t, source)); got != nil {
		t.Fatal(got.Format("test.chi"))
	}
}
