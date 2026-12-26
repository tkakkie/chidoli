package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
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
	c.checkTypes(tree, nil)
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

func TestDeferredGenericLayouts(t *testing.T) {
	const box = "struct Box[T] {\n    v: T\n}\n\n"
	for _, tc := range []struct{ name, source, layout string }{
		{"array", "struct Q {\n    h: Handle[[2]Box[Q]]\n}\n", "struct Box[Q]: size 12"},
		{"option", "struct Q {\n    h: Handle[Option[Box[Q]]]\n}\n", "struct Box[Q]: size 12"},
		{"columns", "struct Q {\n    h: Handle[soa [2]Box[Q]]\n}\n", "soa [2]Box[Q]: size 24"},
		{"phantom", "struct Ph[T] {\n    n: u8\n}\n\nstruct Q {\n    h: Ph[[2]Box[Q]]\n}\n", "struct Box[Q]: size 1"},
		{"result", "struct Q {\n    h: Handle[Result[Box[Option[Q]], Q]]\n}\n", "struct Box[Option[Q]]: size 16"},
		{"later generic", "struct Q {\n    h: Handle[[2]Box[Later[u8]]]\n}\n\nstruct Later[T] {\n    v: T\n}\n", "struct Box[Later[u8]]: size 1"},
		{"later concrete", "struct Q {\n    h: Handle[[2]Box[Later]]\n}\n\nstruct Later {\n    v: u8\n}\n", "struct Box[Later]: size 1"},
		{"generic owner", "struct Q[T] {\n    h: Handle[[2]Box[Q[u8]]]\n    v: T\n}\n\nfn f(q: ref Q[u8]) {}\n", "struct Box[Q[u8]]: size 16"},
		{"union", "union Tree[T] {\n    Kids(Handle[[2]Tree[T]])\n    One(Handle[Box[Tree[T]]])\n}\n\nstruct N2 {\n    h: Handle[Option[Tree[N2]]]\n}\n", "struct Box[Tree[N2]]: size 16"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := box + tc.source + "\nfn main() {}\n"
			tree := parse(t, source)
			tokens, _ := lexer.Scan([]byte(source))
			notices, ds := Notices(tree, tokens, false, true)
			if ds != nil {
				t.Fatal(ds.Format("layout.chi"))
			}
			for _, notice := range notices {
				if strings.HasPrefix(notice.Text, tc.layout+",") {
					return
				}
			}
			t.Fatalf("missing %q in %v", tc.layout, notices)
		})
	}
}

func TestDeferredGenericLayoutErrors(t *testing.T) {
	const box = "struct Box[T] {\n    v: T\n}\n\n"
	t.Run("24.6 array size", func(t *testing.T) {
		genericError(t, box+"struct Big {\n    h: Handle[@[2]Box[Big]]\n    x: [9000000]u8\n}\n\nfn main() {}\n", "E4012")
	})
	t.Run("17.1 declaration ownership", func(t *testing.T) {
		source := box + "struct Q {\n    h: Handle[[2]Box[Later]]\n    x: Unknown1\n}\n\n" +
			"struct Later {\n    a: Unknown2\n}\n\nfn main() {}\n"
		_, ds := analyzeAll(parse(t, source))
		if ds == nil || ds.Code != "E3001" || ds.Line != 7 || len(ds.Rest) != 1 ||
			ds.Rest[0].Code != "E3001" || ds.Rest[0].Line != 11 {
			t.Fatalf("want errors on Unknown1 and Unknown2, got %+v", ds)
		}
	})
	t.Run("17.1 ownership with an incomplete argument", func(t *testing.T) {
		const source = `let n: i64 = true

struct Pair[A, B] {
    a: A
    b: B
}

struct Q {
    h: Handle[Option[Pair[[n]u8, Later]]]
    x: Unknown1
}

struct Later {
    a: Unknown2
}

fn main() {}
`
		_, ds := analyzeAll(parse(t, source))
		if ds == nil || ds.Code != "E4001" || ds.Line != 1 || len(ds.Rest) != 2 ||
			ds.Rest[0].Code != "E3001" || ds.Rest[0].Line != 10 ||
			ds.Rest[1].Code != "E3001" || ds.Rest[1].Line != 14 {
			t.Fatalf("want errors on true, Unknown1 and Unknown2, got %+v", ds)
		}
	})
}

func branchingTypes(depth int) string {
	var source strings.Builder
	for i := range depth {
		fmt.Fprintf(&source, "union S%d[T] {\n    A(S%d[[1]T])\n    B(S%d[[0]T])\n}\n\n", i, i+1, i+1)
	}
	fmt.Fprintf(&source, "struct S%d[T] {\n    n: u8\n}\n\n", depth)
	return source.String()
}

func instanceCount(c *checker) int {
	total := 0
	for _, decl := range c.generics {
		for _, prefix := range decl.instances {
			if prefix.instance != nil {
				total++
			}
		}
	}
	return total
}

func TestGenericLayoutBudget(t *testing.T) {
	const limit = 85_000
	for _, test := range []struct{ name, use string }{
		{"external origin", "fn f(x: ref @S0[u8]) {}\n"},
		{"unused declaration", "struct Un[T] {\n    h: Handle[@S0[u8]]\n}\n"},
		{"unused first", "struct Un[T] {\n    h: Handle[@S0[u8]]\n}\n\nfn f(x: ref S0[u16]) {}\n"},
		{"external first", "fn f(x: ref @S0[u16]) {}\n\nstruct Un[T] {\n    h: Handle[S0[u8]]\n}\n"},
		{"used declaration", "struct Un[T] {\n    h: Handle[S0[u8]]\n}\n\nfn f(x: ref @Un[u8]) {}\n"},
		{"origin through array", "struct Ph[T] {\n    n: u8\n}\n\nfn f(x: ref @Ph[[2]S0[u8]]) {}\n"},
		{"origin through tagged type", "struct Ph[T] {\n    n: u8\n}\n\nfn f(x: ref @Ph[Result[Option[S0[u8]], S0[u8]]]) {}\n"},
		{"inferred literal origin", "struct Box[T] {\n    v: T\n}\n\nfn f() {\n    let x = @Box{v: [supply()]}\n}\n\n" +
			"fn supply() -> S0[u8] {\n    return zeroed()\n}\n"},
		{"copied array preserves origin", "struct Box[T] {\n    v: T\n}\n\nfn f() {\n    let a = supply()\n    let x = @Box{v: copy(a)}\n}\n\n" +
			"fn supply() -> [1]S0[u8] {\n    return zeroed()\n}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			before, after, _ := strings.Cut(branchingTypes(16)+test.use+"\nfn main() {}\n", "@")
			tree := parse(t, before+after)
			c, ds := analyzeAll(tree)
			want := lexer.Position{Line: int32(strings.Count(before, "\n") + 1), Column: int32(len(before) - strings.LastIndexByte(before, '\n'))}
			if ds == nil || ds.Code != "E9001" || ds.Position != want || len(ds.Rest) != 0 {
				t.Fatalf("want only E9001 at %+v, got %+v", want, ds)
			}
			// Check one tree in isolation for allocation counts. The other
			// order cases can each have two distinct trees in early checking.
			if test.name == "external origin" || test.name == "unused declaration" {
				if count := instanceCount(c); count > limit {
					t.Fatalf("created %d instances, want at most %d", count, limit)
				}
			}
			if len(c.problems) != 0 {
				t.Fatalf("limit produced earlier-phase diagnostics: %v", c.problems)
			}
		})
	}
}

// 13.3. A field or payload of unknown size prevents a size diagnostic
// for the specialization, regardless of member order.
func TestGenericLayoutUnknownSize(t *testing.T) {
	for _, tc := range []struct{ kind, unknown, large string }{
		{"struct", "a: Bad", "b: [2]T"},
		{"union", "A(Bad)", "B([2]T)"},
	} {
		for i, members := range [][2]string{{tc.unknown, tc.large}, {tc.large, tc.unknown}} {
			t.Run(fmt.Sprintf("%s/%d", tc.kind, i), func(t *testing.T) {
				source := fmt.Sprintf("struct Bad {\n    x: Missing\n}\n\n%s G[T] {\n    %s\n    %s\n}\n\n"+
					"fn f(g: ref G[[16777215]u8]) {}\n\nfn main() {}\n", tc.kind, members[0], members[1])
				_, ds := analyzeAll(parse(t, source))
				if ds == nil || ds.Code != "E3001" || len(ds.Rest) != 0 {
					t.Fatalf("want only E3001, got %+v", ds)
				}
			})
		}
	}
}

// The error for Pair is reported only after the layout of G (13.3).
func TestGenericLayoutUnsizedDeclaration(t *testing.T) {
	for _, tc := range []struct{ kind, unknown, large string }{
		{"struct", "a: Holder", "b: [2]T"},
		{"struct", "a: Option[Holder]", "b: [2]T"},
		{"union", "A(Holder)", "B([2]T)"},
	} {
		for i, members := range [][2]string{{tc.unknown, tc.large}, {tc.large, tc.unknown}} {
			for _, holder := range []string{"struct Holder {\n    p: Pair[[9000000]u8]\n}\n\n", "union Holder {\n    P(Pair[[9000000]u8])\n}\n\n"} {
				t.Run(fmt.Sprintf("%s/%s/%d/%s", tc.kind, tc.unknown, i, holder[:5]), func(t *testing.T) {
					generic := fmt.Sprintf("%s G[T] {\n    %s\n    %s\n}\n\n", tc.kind, members[0], members[1])
					pair := "struct Pair[T] {\n    x: [2]T\n}\n\n"
					use := "fn f(g: ref G[[16777215]u8]) {}\n\nfn main() {}\n"
					for _, source := range []string{pair + holder + generic + use, generic + holder + pair + use} {
						_, ds := analyzeAll(parse(t, source))
						if ds == nil || ds.Code != "E4012" || len(ds.Rest) != 0 ||
							!strings.Contains(strings.Split(source, "\n")[ds.Line-1], "Pair[[") {
							t.Fatalf("want only E4012 at the use of Pair, got %+v\n%s", ds, source)
						}
					}
				})
			}
		}
	}
}

func TestGenericLayoutStopsOnStorageError(t *testing.T) {
	source := branchingTypes(16) + "struct Top[T] {\n    bad: [2]T\n    other: S0[T]\n}\n\n" +
		"fn f(x: ref Top[[9000000]u8]) {}\n\nfn main() {}\n"
	c, ds := analyzeAll(parse(t, source))
	if ds == nil || ds.Code != "E4012" || len(ds.Rest) != 0 {
		t.Fatalf("want one E4012, got %+v", ds)
	}
	if count := instanceCount(c); count > 100 {
		t.Fatalf("created %d instances after a storage error", count)
	}
}

func TestGenericSymbolicCopyDoesNotInstantiateStorage(t *testing.T) {
	source := branchingTypes(16) + "struct Wrap[T] {\n    v: Option[S0[T]]\n}\n\nfn main() {}\n"
	program := parse(t, source)
	c, ds := analyzeAll(program)
	if ds != nil {
		t.Fatal(ds)
	}
	wrap := c.records[c.names[declarationKey{name: "Wrap"}]]
	if class := c.copyClass(c.types[c.fields[wrap.record][0].Type]); class != copyOrdinary {
		t.Fatalf("want ordinary copy type, got %d", class)
	}
	if count := instanceCount(c); count > 100 {
		t.Fatalf("symbolic copy classification created %d instances", count)
	}
}

// 24.2 and 24.6. Both branches ask for the same declaration's copy shape.
func TestGenericUnknownCopyDuringPreparation(t *testing.T) {
	const depth = 12
	source := strings.Replace(branchingTypes(depth), "n: u8", "n: Undefined1", 1) +
		"struct Holder {\n    a: S0[u8]\n}\n\nfn main() {}\n"
	tree := parse(t, source)
	var diagnostics []lexer.Diagnostic
	c := newChecker(tree, func(d lexer.Diagnostic) { diagnostics = append(diagnostics, d) })
	var steps int
	c.copyShapeSteps = &steps
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	if len(diagnostics) != 1 || diagnostics[0].Code != "E3001" ||
		diagnostics[0].Line != 5*depth+2 || diagnostics[0].Column != 8 {
		t.Fatalf("want only E3001 at Undefined1, got %+v", diagnostics)
	}
	if steps > depth+1 {
		t.Fatalf("computed %d copy shapes, want at most %d in Holder's preparation step", steps, depth+1)
	}
	t.Logf("computed %d copy shapes", steps)
}

func TestGenericCopyRechecksProvisionalUnknown(t *testing.T) {
	for _, test := range []struct {
		name      string
		preparing bool
		step      int
	}{
		{"next preparation step", true, 2},
		{"preparation completed", false, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			tree := parse(t, "struct Box[T] {\n    n: Later\n}\n\nstruct Later {\n    n: u8\n}\n\nfn main() {}\n")
			c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
			c.declare(tree)
			box, later := tree.Decls[0], tree.Decls[1]
			g := c.generics[box]
			c.preparing, c.prepareStep, c.current = true, 1, box
			c.recordTypes(box, func(node ast.Type) { c.resolveField(node) })
			g.ready = true
			if got := c.genericCopy(g).class; got != copyUnknown {
				t.Fatalf("before Later's layout: copy kind = %d, want unknown", got)
			}
			c.preparing, c.prepareStep = test.preparing, test.step
			c.layoutRecord(c.records[later])
			if got := c.genericCopy(g).class; got != copyOrdinary {
				t.Fatalf("after Later's layout: copy kind = %d, want ordinary", got)
			}
		})
	}
}

// 24.6. Early storage layout shares one budget across all the function heads.
func TestGenericLayoutSharesProgramBudget(t *testing.T) {
	var source strings.Builder
	const depth, functions = 12, 12
	source.WriteString(branchingTypes(depth))
	for i := range functions {
		fmt.Fprintf(&source, "fn use%d(x: Handle[S0[[%d]u8]]) {}\n", i, i)
	}
	source.WriteString("\nfn main() {}\n")
	c, ds := analyzeAll(parse(t, source.String()))
	got := instanceCount(c)
	if got > 68_000 {
		t.Errorf("created %d instances, want at most 68,000", got)
	}
	t.Logf("created %d instances", got)
	// Each closure has 2^depth leaves at 10 tokens and one fewer
	// unions at 27 tokens. The seventh distinct closure exceeds the cap.
	if ds == nil || ds.Code != "E9001" || ds.Line != depth*5+4+6+1 || ds.Column != 19 || len(ds.Rest) != 0 {
		t.Fatalf("want only E9001 at the S0 named by use6, got %+v", ds)
	}
}

func TestGenericEarlierOriginCanFinishLayout(t *testing.T) {
	for _, arg := range []string{"Item[[9000000]u8]", "[1]Item[[9000000]u8]", "Option[Item[[9000000]u8]]"} {
		t.Run(arg, func(t *testing.T) {
			tree := parse(t, "struct Item[T] {\n    n: T\n}\n\nstruct Box[T] {\n    n: [2]T\n}\n\n"+
				"fn use(x: Box["+arg+"]) {}\n\nfn main() {}\n")
			c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
			c.declare(tree)
			c.prepare(c.cycles(tree.Decls))
			// Simulate later origins consuming the early layout budget, as function
			// heads can do before a name in an earlier function's body is reached.
			c.programLayoutBudget = maxUseTokens
			c.sizeDeclarations(tree)
			ds := c.collectUses()
			if ds == nil || ds.Code != "E4012" || ds.Line != 9 || ds.Column != 11 {
				t.Fatalf("want E4012 at the affordable earlier origin, got %+v", ds)
			}
		})
	}
}

func TestGenericLimitedLayoutChecksOnlyAccessedMember(t *testing.T) {
	const fields = 64
	var source strings.Builder
	source.WriteString("struct Small[T] {\n    n: u8\n}\n\nstruct Wide[T] {\n")
	for i := range fields {
		fmt.Fprintf(&source, "    a%d: Small[[%d]T]\n", i, i)
	}
	source.WriteString("}\n\nfn use(x: ref Wide[u8]) {\n    let a = x.a0\n}\n\nfn main() {}\n")
	tree := parse(t, source.String())
	c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	// The phases of checkTypes that this test needs, by hand: the budget is set between two of them.
	c.programLayoutBudget = maxUseTokens
	c.sizeDeclarations(tree)
	c.checkBodies(tree)
	if got := len(c.generics[c.names[declarationKey{name: "Small"}]].instances); got != fields+1 {
		t.Fatalf("created %d Small instances, want %d symbolic and one for the field access", got, fields)
	}
}

func handleChain(depth int) string {
	var source strings.Builder
	for i := range depth {
		fmt.Fprintf(&source, "struct S%d[T] {\n    a: Handle[S%d[T]]\n}\n\n", i, i+1)
	}
	fmt.Fprintf(&source, "struct S%d[T] {\n    n: u8\n}\n\n", depth)
	return source.String()
}

func TestGenericUnusedNamesShareBudget(t *testing.T) {
	const depth, roots = 300, 260
	var source strings.Builder
	source.WriteString(handleChain(depth))
	source.WriteString("struct Un[T] {\n")
	for i := range roots {
		fmt.Fprintf(&source, "    f%d: Handle[S0[[%d]u8]]\n", i, i)
	}
	source.WriteString("}\n\nfn main() {}\n")
	c, ds := analyzeAll(parse(t, source.String()))
	const tokensPerRoot = depth*16 + 10
	const firstOver = maxUseTokens / tokensPerRoot
	got := instanceCount(c)
	if limit := (firstOver+1)*(depth+1) + depth + roots; got > limit {
		t.Errorf("created %d instances, want at most %d", got, limit)
	}
	t.Logf("created %d instances", got)
	if ds == nil || ds.Code != "E9001" || ds.Line != 4*(depth+1)+2+firstOver || ds.Column != 18 || len(ds.Rest) != 0 {
		t.Fatalf("want only E9001 at unused field f%d's S0, got %+v", firstOver, ds)
	}
}

func TestGenericUnusedNamesShareVisitedTypes(t *testing.T) {
	const depth = 128
	var source strings.Builder
	source.WriteString(handleChain(depth))
	source.WriteString("struct Un[T] {\n")
	for i := range depth + 1 {
		fmt.Fprintf(&source, "    f%d: Handle[S%d[u8]]\n", i, i)
	}
	source.WriteString("}\n\nfn use(x: Handle[S0[u8]]) {}\n\nfn main() {}\n")
	tree := parse(t, source.String())
	c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
	var steps int
	c.useWalkSteps = &steps
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	c.sizeDeclarations(tree)
	if ds := c.collectUses(); ds != nil {
		t.Fatal(ds)
	}
	if steps != 2*(depth+1) || len(c.genericUses) != depth+1 {
		t.Fatalf("visited %d types and listed %d uses, want %d visits across the two walks and %d program uses",
			steps, len(c.genericUses), 2*(depth+1), depth+1)
	}
	t.Logf("visited %d types across the two walks", steps)
}

func TestGenericUseExactLimits(t *testing.T) {
	t.Run("tokens", func(t *testing.T) {
		makeRecord := func(name, params string, fields int) string {
			var source strings.Builder
			fmt.Fprintf(&source, "struct %s[%s] {\n", name, params)
			for i := range fields {
				fmt.Fprintf(&source, "    f%d: u8\n", i)
			}
			source.WriteString("}\n\n")
			return source.String()
		}
		var shared strings.Builder
		// Wide has 1,000 tokens. Distinct arguments make 999 uses of it.
		shared.WriteString(makeRecord("Wide", "T", 331))
		for i := range 999 {
			fmt.Fprintf(&shared, "fn use%d(x: Handle[Wide[[%d]u8]]) {}\n", i, i)
		}
		shared.WriteString("\n")
		exact := shared.String() + makeRecord("Last", "T", 331) +
			"fn last(x: Handle[Last[u8]]) {}\n\nfn main() {}\n"
		if ds := Check(parse(t, exact)); ds != nil {
			t.Fatalf("1,000,000 tokens: %v", ds)
		}
		// Two additional parameters add four tokens and one fewer field
		// subtracts three. Last now has 1,001 tokens.
		genericError(t, shared.String()+makeRecord("Last", "T, U, V", 330)+
			"fn last(x: Handle[@Last[u8, u8, u8]]) {}\n\nfn main() {}\n", "E9001")
	})
	t.Run("name bytes", func(t *testing.T) {
		const tag = "struct Tag[A, B, C, D, E, F, G, H, I, J, K, L, M, N, O, P] {\n    n: u8\n}\n\n"
		long := "Long" + strings.Repeat("x", 251)
		for _, size := range []int{4096, 4097} {
			tail := "Tail" + strings.Repeat("x", size-len("Tag[]")-15*(len(long)+2)-len("Tail"))
			prefix := tag + "type " + long + " = distinct u8\n" + "type " + tail + " = distinct u8\n\n" +
				"fn use(x: Handle["
			suffix := "Tag[" + strings.Repeat(long+", ", 15) + tail + "]]) {}\n\nfn main() {}\n"
			if size == 4097 {
				genericError(t, prefix+"@"+suffix, "E9001")
			} else if ds := Check(parse(t, prefix+suffix)); ds != nil {
				t.Fatalf("4,096 bytes: %v", ds)
			}
		}
	})
}

func TestGenericLayoutSpellingBudget(t *testing.T) {
	var source strings.Builder
	source.WriteString("struct Pair[A, B] {\n    n: u8\n}\n\n")
	for i := range 14 {
		fmt.Fprintf(&source, "struct Step%d[T] {\n    next: Step%d[Pair[T, T]]\n}\n\n", i, i+1)
	}
	source.WriteString("struct Step14[T] {\n    n: u8\n}\n\nfn f(a: ref Step0[u8]) {}\n\nfn main() {}\n")
	c, ds := analyzeAll(parse(t, source.String()))
	if ds == nil || ds.Code != "E9001" || ds.Column != 13 || len(c.problems) != 0 {
		t.Fatalf("want a phase 7 E9001 at Step0, got %+v", ds)
	}
	if count := len(c.generics[c.names[declarationKey{name: "Step14"}]].instances); count != 1 {
		t.Fatalf("created %d Step14 instances, want only the symbolic one", count)
	}
}

func TestGenericUnknownArrayLength(t *testing.T) {
	for _, test := range []struct{ name, source string }{
		{"ref call", "fn g(a: ref Box[[n]u8]) {}\n\nfn f(a: ref Box[[n]u8]) {\n    g(a)\n}\n"},
		{"assignment", "fn f(c: ref Box[[n]u8]) {\n    let d: Box[[n]u8] = c\n}\n"},
		{"handle equality", "fn f(a: Handle[Box[[n]u8]], b: Handle[Box[[n]u8]]) {\n    let eq = a == b\n}\n"},
		{"option control", "fn g(a: ref Option[[n]u8]) {}\n\nfn f(a: ref Option[[n]u8]) {\n    g(a)\n}\n"},
		{"substituted shape", "struct Tag[T] {\n    value: Handle[Box[T]]\n}\n\nfn f(a: ref Tag[[n]u8], b: ref Tag[[n]u8]) {\n    let eq = a.value == b.value\n}\n"},
		{"actual length", "struct Arr[T] {\n    value: [2]T\n}\n\nfn f(a: ref [n]u8) {\n    let b = Arr{value: copy(a)}\n}\n"},
		{"repeated parameter", "struct Both[T] {\n    value: Result[T, T]\n}\n\nfn f(a: ref Result[[n]u8, [2]u8]) {\n    let b = Both{value: copy(a)}\n}\n"},
		{"field length", "struct Arr[T] {\n    a: [n]T\n}\n\nfn f() {\n    let b = Arr{a: [1, 2]}\n}\n"},
		{"payload length", "union Un[T] {\n    A([n]T)\n}\n\nfn f() {\n    let b = Un.A([1, 2])\n}\n"},
		{"later field stays unknown", "struct Both[T] {\n    value: [2]T\n    other: Option[T]\n}\n\nfn f(a: ref [n]u8) {\n    let b = Both{value: copy(a), other: None}\n}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := "let n: i64 = true\n\nstruct Box[T] {\n    v: T\n}\n\n" + test.source + "\nfn main() {}\n"
			_, ds := analyzeAll(parse(t, source))
			if ds == nil || ds.Code != "E4001" || ds.Line != 1 || ds.Column != 14 || len(ds.Rest) != 0 {
				t.Fatalf("want only E4001 at true, got %+v", ds)
			}
		})
	}
}

func TestGenericOverlayKeepsKnownShapeMismatch(t *testing.T) {
	const source = `let n: i64 = true

struct Arr[T] {
    a: [n]T
}

fn f() {
    let b = Arr{a: true}
}

fn main() {}
`
	_, ds := analyzeAll(parse(t, source))
	if ds == nil || ds.Code != "E4001" || ds.Line != 1 ||
		len(ds.Rest) != 1 || ds.Rest[0].Code != "E4001" || ds.Rest[0].Line != 8 {
		t.Fatalf("want errors on the initializer and the wrong array shape, got %+v", ds)
	}
}

// 24.4. A shape mismatch in any comparison discards the argument's
// provisional bindings.
func TestGenericOverlayShapeComparisons(t *testing.T) {
	param := &checkedType{kind: parameterKind, open: true}
	value := primitives["u8"]
	for _, tc := range []struct {
		name           string
		formal, actual checkedType
	}{
		{"kind", checkedType{kind: arrayKind, elem: param}, checkedType{kind: optionKind, elem: value}},
		{"struct", checkedType{kind: structKind, record: new(ast.Struct), elem: param}, checkedType{kind: structKind, record: new(ast.Struct), elem: value}},
		{"union", checkedType{kind: unionKind, union: new(ast.Union), elem: param}, checkedType{kind: unionKind, union: new(ast.Union), elem: value}},
		{"array length", checkedType{kind: arrayKind, length: 1, elem: param}, checkedType{kind: arrayKind, length: 2, elem: value}},
		{"columns", checkedType{kind: arrayKind, length: 1, columns: true, elem: param}, checkedType{kind: arrayKind, length: 1, elem: value}},
		{"arity", checkedType{kind: resultKind, elem: param}, checkedType{kind: resultKind, elem: value, errType: value}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.formal.open = true
			var c checker
			got := c.overlay(&tc.formal, &tc.actual, []*checkedType{nil})
			if got.code != "E4001" || got.inferred != nil {
				t.Fatalf("overlay = %+v, want E4001 with no bindings", got)
			}
		})
	}
}
