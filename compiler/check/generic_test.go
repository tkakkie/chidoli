package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

func genericError(t *testing.T, source, code string) {
	t.Helper()
	before, after, ok := strings.Cut(source, "@")
	if !ok {
		t.Fatal("missing diagnostic anchor")
	}
	pos := lexer.Position{Line: int32(strings.Count(before, "\n") + 1), Column: int32(len(before) - strings.LastIndexByte(before, '\n'))}
	ds := Check(parse(t, before+after))
	if ds == nil || ds.Code != code || ds.Position != pos {
		t.Fatalf("expected %s at %+v, got %+v", code, pos, ds)
	}
}

func TestGenericTypeDiagnostics(t *testing.T) {
	record := "struct Box[T] {\n    value: T\n}\n\n"
	for _, tc := range []struct {
		name, source, code string
	}{
		{"24.1 casing", "struct Box[@item] {\n    value: u8\n}\n", "E3004"},
		{"24.1 predeclared", "union Box[@u8] {\n    Empty\n}\n", "E3002"},
		{"24.1 duplicate", "struct Box[T, @T] {\n    value: T\n}\n", "E3002"},
		{"24.1 forward conflict", record + "struct Other[@Later] {\n    value: u8\n}\n\nstruct Later {\n    value: u8\n}\n", "E3002"},
		{"24.1 expression", "struct Box[T] {\n    value: [@T]u8\n}\n", "E3005"},
		{"24.2 missing arguments", record + "fn use(a: @Box) {}\n", "E4032"},
		{"24.2 wrong arity", record + "fn use(a: @Box[u8, u8]) {}\n", "E4032"},
		{"24.2 argument role", record + "fn use(a: Box[@[]u8]) {}\n", "E4020"},
		{"24.2 unknown column element", "struct Rows[T] {\n    data: soa [2]@T\n}\n", "E4020"},
		{"24.2 substituted identity", record + "fn use(a: Box[u8], b: Box[i32]) {\n    let other: Box[i32] = @a\n}\n", "E4001"},
		{"24.2 substituted copy", record + "fn use(a: ref Box[[1]u8]) {\n    let other = @a\n}\n", "E6001"},
		{"24.5 expected shape", record + "fn use() {\n    let a: i32 = @Box{value: None}\n}\n", "E4001"},
		{"24.5 unmentioned parameter", "struct Tag[T] {\n    value: u8\n}\n\nfn use() {\n    let a = @Tag{value: true}\n}\n", "E4009"},
		{"24.5 non-value inference", record + "fn use() {\n    let a = Box{value: @\"x\"}\n}\n", "E4020"},
		{"24.5 repeated overlay", "struct Both[T] {\n    value: Result[T, T]\n}\n\nfn use(a: Result[i32, u8]) {\n    let b = Both{value: @a}\n}\n", "E4001"},
		{"24.6 concrete field without uses", "struct Box[T] {\n    value: @[16777217]u8\n}\n", "E4012"},
		{"24.6 phase 4", "union Cell[T] {\n    Value(T)\n}\n\nfn use(a: @Cell[[16777216]u8]) {}\n", "E4012"},
		{"24.6 phase 5", "union Cell[T] {\n    Value(T)\n}\n\nfn use(big: ref [16777216]u8) {\n    let a = @Cell.Value(copy(big))\n}\n", "E4012"},
		{"5.4 substituted containment", record + "struct @Loop {\n    next: Box[Loop]\n}\n", "E4011"},
		{"24.7 growth through phantom argument", "struct Phantom[T] {\n    n: u8\n}\n\nstruct @Loop[T] {\n    next: Handle[Loop[Phantom[T]]]\n}\n", "E4033"},
		{"4.8 reserved C prefix", "extern @\"chdg_1_chdu_Box\" fn other()\n", "E3007"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			genericError(t, tc.source+"\nfn main() {}\n", tc.code)
		})
	}
}

func TestGenericInferenceAfterError(t *testing.T) {
	const source = `struct Pair[A, B] {
    first: A
    second: B
}

struct Outer[A, B] {
    first: Pair[A, [2]B]
    second: Option[A]
    third: B
    fourth: A
}

fn use(pair: Pair[u8, bool], other: u8) {
    let value = Outer{first: pair, second: Some(true), third: true, fourth: other}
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
	if !slices.Equal(codes, []string{"E4001"}) {
		t.Fatalf("diagnostics = %v, want only the failed overlay", codes)
	}
}

func TestGenericLayoutLists(t *testing.T) {
	const source = `struct Row[T] {
    first: u8
    second: T
}

union Payload[T] {
    Absent
    Present(T)
}

struct Matrix[T] {
    later: soa [2]Row[T]
    earlier: soa [10]Row[T]
}

struct Unused[T] {
    item: T
}

fn first(arg: Handle[Payload[Row[u32]]]) {}

fn second(arg: Matrix[u16], again: Row[u32]) {}

fn main() {}
`
	tree := parse(t, source)
	tokens, d := lexer.Scan([]byte(source))
	if d != nil {
		t.Fatal(d)
	}
	notices, ds := Notices(tree, tokens, true, true)
	if ds != nil {
		t.Fatal(ds.Format("layout.chi"))
	}
	var heads []string
	for _, n := range notices {
		if !strings.HasPrefix(n.Text, "  ") {
			heads = append(heads, fmt.Sprintf("%d:%d %s", n.Line, n.Column, n.Text))
		}
	}
	want := []string{
		"1:8 struct Row[u32]: size 8, alignment 4, padding 3",
		"1:8 struct Row[u16]: size 4, alignment 2, padding 1",
		"6:7 union Payload[Row[u32]]: size 12, alignment 4, padding 0",
		"11:8 struct Matrix[u16]: size 36, alignment 2, padding 0",
		"22:16 soa [10]Row[u16]: size 30, alignment 2, padding 0",
		"22:16 soa [2]Row[u16]: size 6, alignment 2, padding 0",
	}
	if !slices.Equal(heads, want) {
		t.Fatalf("layout groups:\n%s\nwant:\n%s", strings.Join(heads, "\n"), strings.Join(want, "\n"))
	}
}

func TestGenericUseLimitsAndPriority(t *testing.T) {
	const size = `struct Size[T] {
    bytes: [2]T
}

struct Hidden[T] {
    handle: Handle[Size[[9000000]T]]
}

`
	var chain strings.Builder
	chain.WriteString("struct Pair[A, B] {\n    n: u8\n}\n\n")
	for i := range 10 {
		fmt.Fprintf(&chain, "struct Step%d[T] {\n    handle: Handle[Step%d[Pair[T, T]]]\n}\n\n", i, i+1)
	}
	chain.WriteString("struct Step10[T] {\n    n: u8\n}\n\n")
	t.Run("24.6 earlier origin before later limit", func(t *testing.T) {
		genericError(t, size+chain.String()+"fn earlier(arg: @Hidden[u8]) {}\n\nfn later(arg: Step0[u8]) {}\n\nfn main() {}\n", "E4012")
	})
	t.Run("24.6 bytes before size at one origin", func(t *testing.T) {
		const both = `struct Both[T] {
    a: Handle[Hidden[T]]
    b: Handle[Step0[T]]
}

fn use(arg: @Both[u8]) {}

fn main() {}
`
		genericError(t, size+chain.String()+both, "E9001")
	})
}

func TestGenericUseTokenLimit(t *testing.T) {
	const fields = 1000
	var source strings.Builder
	source.WriteString("struct Wide[T] {\n")
	for i := range fields {
		fmt.Fprintf(&source, "    f%d: u8\n", i)
	}
	source.WriteString("}\n\n")
	// Seven head and closing tokens, plus three per field, excluding NL.
	uses := 1_000_000 / (7 + 3*fields)
	for i := range uses {
		fmt.Fprintf(&source, "fn keep%d(arg: Handle[Wide[[%d]u8]]) {}\n", i, i)
	}
	fmt.Fprintf(&source, "\nfn last(arg: Handle[@Wide[[%d]u8]]) {}\n\nfn main() {}\n", uses)
	genericError(t, source.String(), "E9001")
}

func TestGenericDepthLimit(t *testing.T) {
	source := "struct Box[T] {\n    v: T\n}\n\nfn use(a: Handle[@Box[" +
		strings.Repeat("[1]", 1000) + "u8]]) {}\n\nfn main() {}\n"
	genericError(t, source, "E4012")
}

func TestGenericSymbolicCopyClass(t *testing.T) {
	const source = "struct Row[T] {\n    payload: T\n}\n\n" +
		"struct Box[T] {\n    value: Option[Row[T]]\n    handle: Handle[Row[T]]\n}\n\nfn main() {}\n"
	tree := parse(t, source)
	c, ds := analyzeAll(tree)
	if ds != nil {
		t.Fatal(ds.Format("symbolic.chi"))
	}
	fields := c.fields[c.records[tree.Decls[1]].record]
	if c.copyClass(c.types[fields[0].Type]) != copyExplicit ||
		c.copyClass(c.types[fields[1].Type]) != copyOrdinary {
		t.Fatal("copy kind must follow storage of the parameter")
	}
}

func TestGenericUseColumnLimit(t *testing.T) {
	const fields = 1024
	var source strings.Builder
	source.WriteString("struct Row[T] {\n")
	for i := range fields {
		fmt.Fprintf(&source, "    f%d: u8\n", i)
	}
	source.WriteString("}\n\nstruct Table[T] {\n    column: soa [0]Row[T]\n}\n\n")
	for i := range 262_144 / fields {
		fmt.Fprintf(&source, "fn keep%d(arg: Handle[Table[[%d]u8]]) {}\n", i, i)
	}
	source.WriteString("\nfn last(arg: Handle[@Table[[256]u8]]) {}\n\nfn main() {}\n")
	genericError(t, source.String(), "E9001")
}
