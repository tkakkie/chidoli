package check

import (
	"slices"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestCompositeTypeIdentity(t *testing.T) {
	program := parse(t, `struct First {
    x: i32
}

struct Second {
    x: i32
}

fn types(
    a: ref [2]i32,
    b: ref [1 + 1]i32,
    c: ref [3]i32,
    d: ref [2]u32,
    e: ref []i32,
    f: ref []i32,
    g: ref []u32,
    h: ref List[i32],
    i: ref List[i32],
    j: ref List[u32],
    k: ref [1][2]i32,
    l: ref [1][2]i32,
    m: ref [1][3]i32,
    n: ref [][2]i32,
    o: ref [][2]i32,
    p: ref [][3]i32,
    q: ref List[[2]i32],
    r: ref List[[2]i32],
    s: ref List[[3]i32],
    first: ref First,
    again: ref First,
    second: ref Second,
    of_first: ref [0]First,
    also_first: ref [0]First,
    of_second: ref [0]Second,
) {}

fn main() {
    let inferred = [i32(1), i32(2)]
}
`)
	c, diagnostic := analyze(program)
	if diagnostic != nil {
		t.Fatal(diagnostic)
	}
	types := make(map[string]*checkedType)
	fn := program.Decls[2].(*ast.Function)
	for _, p := range fn.Params {
		types[p.Name.Text] = c.Body(fn).types[p.Type]
	}
	inferred := program.Decls[3].(*ast.Function).Body.Stmts[0].(*ast.Binding)
	types["inferred"] = c.Body(program.Decls[3].(*ast.Function)).bindings[inferred].typ
	for _, test := range []struct {
		a, b string
		same bool
	}{
		{"a", "b", true}, {"a", "inferred", true}, {"a", "c", false}, {"a", "d", false},
		{"e", "f", true}, {"e", "g", false}, {"e", "h", false},
		{"h", "i", true}, {"h", "j", false},
		{"k", "l", true}, {"k", "m", false},
		{"n", "o", true}, {"n", "p", false},
		{"q", "r", true}, {"q", "s", false},
		{"first", "again", true}, {"first", "second", false},
		{"of_first", "also_first", true}, {"of_first", "of_second", false},
	} {
		a, b := types[test.a], types[test.b]
		if a == nil || b == nil || (a == b) != test.same {
			t.Errorf("%s and %s have identities %p and %p, want same = %t", test.a, test.b, a, b, test.same)
		}
	}
}

func TestIncompleteTypeIdentity(t *testing.T) {
	program := parse(t, `fn types(
    a: ref [missing]i32,
    b: ref [missing]i32,
    c: ref [missing]i64,
    d: ref [2]Missing,
    e: ref [2]Missing,
    f: ref [][missing]i32,
    g: ref [][missing]i32,
    h: ref [2]i32,
    i: ref [3]i32,
) {}

fn main() {}
`)
	var codes []string
	c := newChecker(program, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
	params := program.Decls[0].(*ast.Function).Params
	var types []*checkedType
	for _, p := range params {
		types = append(types, c.resolveParam(p))
	}
	if want := slices.Repeat([]string{"E3001"}, 7); !slices.Equal(codes, want) {
		t.Fatalf("diagnostics = %v, want %v", codes, want)
	}
	for _, pair := range [][2]int{{0, 1}, {3, 4}, {5, 6}} {
		a, b := types[pair[0]], types[pair[1]]
		if a == b || c.matchTypes(a, b) != undetermined || c.matchTypes(a, a) != undetermined {
			t.Errorf("incomplete types %s and %s acquired an identity", params[pair[0]].Name.Text, params[pair[1]].Name.Text)
		}
	}
	if len(c.composites) != 2 {
		t.Fatalf("interned %d types, want only the two complete arrays", len(c.composites))
	}
	node := params[0].Type.(*ast.ArrayType).Length
	codes = nil
	if got := c.require(node, expression{typ: types[0]}, types[7]); got.typ != unknown || got.bad {
		t.Errorf("unknown length against known length: got %+v, want an undetermined type", got)
	}
	if got := c.require(node, expression{typ: types[3]}, types[7]); got.typ != unknown || got.bad {
		t.Errorf("unknown element against known element: got %+v, want an undetermined type", got)
	}
	c.require(node, expression{typ: types[0]}, types[2]) // The element types differ.
	c.require(node, expression{typ: types[3]}, types[8]) // The lengths differ.
	if want := []string{"E4001", "E4001"}; !slices.Equal(codes, want) {
		t.Errorf("comparison diagnostics = %v, want %v", codes, want)
	}
}

func TestRepeatedIncompleteTypeComparisonSteps(t *testing.T) {
	const depth, comparisons = 512, 1024
	for _, separate := range []bool{false, true} {
		name := "same node"
		if separate {
			name = "separate nodes"
		}
		t.Run(name, func(t *testing.T) {
			var steps int
			c := checker{typeMatchSteps: &steps}
			deepType := func() *checkedType {
				typ := c.array(lexer.Position{}, -1, primitives["i32"])
				for range depth - 1 {
					typ = c.array(lexer.Position{}, 1, typ)
				}
				return typ
			}
			a := deepType()
			b := a
			if separate {
				b = deepType()
			}
			if got := c.matchTypes(a, b); got != undetermined {
				t.Fatalf("first comparison = %d, want undetermined", got)
			}
			if steps != depth+1 {
				t.Fatalf("first comparison took %d steps, want %d", steps, depth+1)
			}
			for range comparisons - 1 {
				a, b = b, a
				if got := c.matchTypes(a, b); got != undetermined {
					t.Fatalf("repeated comparison = %d, want undetermined", got)
				}
			}
			if steps != depth+1 {
				t.Errorf("%d comparisons took %d structural steps, want %d", comparisons, steps, depth+1)
			}
		})
	}
}

func TestIncompleteTypeComparisonResults(t *testing.T) {
	var c checker
	at := lexer.Position{}
	// A record can lack a layout and still have a definite named identity.
	record := &checkedType{kind: structKind, layoutStarted: true}
	a, b := c.array(at, 2, record), c.array(at, 2, record)
	unknownLength := c.array(at, -1, primitives["i32"])
	unknownElement := c.array(at, 2, unknown)
	for _, test := range []struct {
		name string
		a, b *checkedType
		want int
	}{
		{"matching without a layout", a, b, matching},
		{"same unknown length", unknownLength, unknownLength, undetermined},
		{"same unknown element", unknownElement, unknownElement, undetermined},
		{"unknown length and mismatched elements", unknownLength, c.array(at, -1, primitives["i64"]), mismatch},
		{"unknown element and mismatched lengths", unknownElement, c.array(at, 3, unknown), mismatch},
		{"unknown error type and mismatched success types",
			c.tagged(at, primitives["i32"], unknownLength), c.tagged(at, primitives["i64"], unknownLength), mismatch},
		{"unknown success type and mismatched error types",
			c.tagged(at, unknownLength, primitives["i32"]), c.tagged(at, unknownLength, primitives["i64"]), mismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.a.interned || test.b.interned {
				t.Fatal("expected incomplete types")
			}
			for range 2 {
				if got := c.matchTypes(test.a, test.b); got != test.want {
					t.Errorf("comparison = %d, want %d", got, test.want)
				}
			}
		})
	}
}
