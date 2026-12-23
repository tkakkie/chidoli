package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestGenericFunctionErrors(t *testing.T) {
	for _, test := range []struct{ name, source, code string }{
		{"24.1 casing", "fn f[@bad](v: ref bad) {}\n", "E3004"},
		{"24.1 predeclared", "fn f[@i32](v: i32) {}\n", "E3002"},
		{"24.1 repeated", "fn f[T, @T](v: ref T) {}\n", "E3002"},
		{"24.1 top-level type", "type Other = distinct u8\n\nfn f[@Other](v: ref Other) {}\n", "E3002"},
		{"24.1 unused parameter", "fn f[@T](v: i64) -> Option[T] {\n    return None\n}\n", "E4031"},
		{"24.1 type in expression", "fn f[T](v: T) {\n    print(@T)\n}\n", "E3005"},
		{"24.2 column slice", "fn f[T](v: ref soa []@T) {}\n", "E4020"},
		{"24.3 unused body copy", "fn f[T](v: T) {\n    let x = @v\n}\n", "E6001"},
		{"24.3 unused body conversion", "fn f[T](v: T) {\n    print(@i64(v))\n}\n", "E4014"},
		{"24.3 uninitialized", "fn f[T](v: T) {\n    var x: T\n    let y = copy(@x)\n}\n", "E5001"},
		{"24.3 exclusive", "fn use[T](x: mut T, y: ref T) {}\n\nfn f[T](x: mut T) {\n    use(@mut x, x)\n}\n", "E5009"},
		{"24.3 view escape", "fn f[T](x: ref []T) -> @[]T {\n    return x\n}\n", "E4020"},
		{"24.4 self comparison", "fn f[T, U](x: ref T, y: ref U, z: ref T) {\n    f(y, x, @x)\n}\n", "E4001"},
		{"24.4 non-value", "fn f[T](x: ref T) {}\n\nfn use(x: ref []i64) {\n    f(@x)\n}\n", "E4020"},
		{"24.4 missing mut", "fn f[T](x: mut T) {}\n\nfn use() {\n    var x = 0\n    f(@x)\n}\n", "E4021"},
		{"24.4 missing anchor type", "fn f[T](v: ref []T) {}\n\nfn use() {\n    f(@[])\n}\n", "E4009"},
		{"24.6 no use, mixed Some", "struct Mixed[A, B] {\n    data: [2]A\n    other: B\n}\n\nfn f[T](v: ref Mixed[[9000000]u8, T]) {\n    let o = @Some(copy(v.data))\n}\n", "E4012"},
		{"24.6 unused oversized call", "fn pair[T](v: ref T) -> [2]T {\n    return [copy(v), copy(v)]\n}\n\nfn unused[T](v: ref T, big: ref [9000000]u8) {\n    let x = @pair(big)\n}\n", "E4012"},
		{"24.6 oversized slice parameter", "fn f[T](xs: ref [][2]T, v: ref T) {}\n\nfn use(v: ref [9000000]u8) {\n    @f([], v)\n}\n", "E4012"},
		{"24.6 dependent result", "fn pair[T](v: ref T) -> [2]T {\n    return [copy(v), copy(v)]\n}\n\nfn outer[T](v: ref T) {\n    let x = pair(v)\n}\n\nfn use(big: ref [9000000]u8) {\n    @outer(big)\n}\n", "E4012"},
		{"24.6 dependent frame", "fn f[T](x: ref T) {\n    let a = copy(x)\n    let b = copy(x)\n}\n\nfn use(x: ref [16777216]u8) {\n    @f(x)\n}\n", "E4019"},
		{"24.7 first unused cycle", "fn @first[T](x: ref T) {\n    next(Some(copy(x)))\n}\n\nfn next[T](x: ref T) {\n    first(x)\n}\n\nfn other[T](x: ref T) {\n    other(Some(copy(x)))\n}\n", "E4033"},
	} {
		t.Run(test.name, func(t *testing.T) {
			genericError(t, test.source+"\nfn main() {}\n", test.code)
		})
	}
	genericError(t, "fn @main[T]() {}\n", "E3006")
}

func TestGenericFunctionHelp(t *testing.T) {
	const parameter = "The function must hold for every `T`, so it can only store, pass, return and copy a `T`."
	const zero = "There is no zero of every `T`. Use a value that you have: `filled(copy(v))` for an array, `alloc_filled` for a slice; or `None` for an `Option`."
	for _, test := range []struct{ statement, code, help string }{
		{"let a = v == v", "E4002", parameter},
		{"let a = not v", "E4002", parameter},
		{"let a = v << 1", "E4002", parameter},
		{"let a = v / Vec2{x: 1.0, y: 1.0}", "E4002", parameter},
		{"print(v)", "E4001", parameter},
		{"let a = v.missing", "E4005", parameter},
		{"let a: Option[T] = zeroed()", "E4020", zero},
		{"arena a(64) {\n        var xs: []T = alloc_zeroed(mut a, 1)\n    }", "E4020", zero},
	} {
		t.Run(test.statement, func(t *testing.T) {
			d := Check(parse(t, "fn f[T](v: ref T) {\n    "+test.statement+"\n}\n\nfn main() {}\n"))
			if d == nil || d.Code != test.code || d.Help != test.help {
				t.Fatalf("want %s and help %q, got %+v", test.code, test.help, d)
			}
		})
	}
}

func TestGenericFunctionDoesNotSettleAfterAnError(t *testing.T) {
	const source = `fn f[T](a: Option[T], b: T, c: Option[T]) {}

fn use() {
    f(missing, 3, Some(false))
}

fn main() {}
`
	tree := parse(t, source)
	var codes []string
	c := newChecker(tree, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	c.sizeDeclarations(tree)
	c.checkBodies(tree)
	if !slices.Equal(codes, []string{"E3001"}) {
		t.Fatalf("diagnostics = %v, want only the undefined name", codes)
	}
}

func TestGenericFunctionLists(t *testing.T) {
	const source = `struct Row[T] {
    value: T
}

fn read[T](v: ref T, index: i64) -> T {
    var cols: soa [2]Row[T] = filled(Row{value: copy(v)})
    let other: soa [10]Row[T] = filled(Row{value: copy(v)})
    return copy(cols[index].value)
}

fn unused[T](v: ref T, divisor: i64) {
    let x = copy(v)
    let n = 1 / divisor
    let rows: soa [3]Row[u8] = zeroed()
}

fn main() {
    let small: u8 = 1
    let wide: u32 = 2
    print(read(small, 0))
    print(read(wide, 1))
}
`
	tree := parse(t, source)
	tokens, d := lexer.Scan([]byte(source))
	if d != nil {
		t.Fatal(d)
	}
	notices, diagnostic := Notices(tree, tokens, true, true)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("uses.chi"))
	}
	var got []string
	for _, n := range notices {
		if !strings.HasPrefix(n.Text, "  ") {
			got = append(got, fmt.Sprintf("%d:%d %s", n.Line, n.Column, n.Text))
		}
	}
	want := []string{
		"1:8 struct Row[u8]: size 1, alignment 1, padding 0",
		"1:8 struct Row[u32]: size 4, alignment 4, padding 0",
		"6:49 copy of 4 bytes",
		"7:51 copy of 4 bytes",
		"8:12 copy of 4 bytes",
		"8:21 bounds check",
		"13:15 overflow check",
		"13:15 zero check",
		"14:15 soa [3]Row[u8]: size 3, alignment 1, padding 0",
		"20:11 soa [10]Row[u8]: size 10, alignment 1, padding 0",
		"20:11 soa [2]Row[u8]: size 2, alignment 1, padding 0",
		"21:11 soa [10]Row[u32]: size 40, alignment 4, padding 0",
		"21:11 soa [2]Row[u32]: size 8, alignment 4, padding 0",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGenericFunctionTokenLimitAcrossOrigins(t *testing.T) {
	var source strings.Builder
	// Each specialization has 1,000 tokens. The declaration and a blank
	// line do not contribute a use.
	source.WriteString("fn pad[T](x: ref T) {\n")
	for i := range 245 {
		fmt.Fprintf(&source, "    let a%d = 0\n", i)
	}
	source.WriteString("    assert(not false and true)\n}\n\n")
	for i := range 1000 {
		fmt.Fprintf(&source, "fn call%d(x: ref [%d]u8) {\n    pad(x)\n}\n\n", i, i)
	}
	if ds := Check(parse(t, source.String()+"fn main() {}\n")); ds != nil {
		t.Fatalf("1,000,000 tokens: %+v", ds)
	}
	genericError(t, source.String()+"fn overflow(x: ref [1000]u8) {\n    @pad(x)\n}\n\nfn main() {}\n", "E9001")
}
