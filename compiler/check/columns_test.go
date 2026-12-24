package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestColumnLoopCannotAssignSlice(t *testing.T) {
	source, at := marked(t, `fn step(ps: mut soa []Vec2, other: ref soa []Vec2, n: i64) {
    for i in 0..n {
        ps[i].x = 1.0
        @ps = other
    }
}

fn main() {}
`)
	if d := Check(parse(t, source)); d == nil || d.Code != "E5003" || d.Position != at {
		t.Fatalf("diagnostic = %+v, want E5003 at %+v", d, at)
	}
}

func TestNestedColumnBorrowPaths(t *testing.T) {
	const head = `struct Pair {
    x: i64
    y: i64
}

struct Row {
    left: soa [2]Pair
    right: soa [2]Pair
}

fn use(a: mut i64, b: ref i64) {}

fn take(p: ref Pair) {}

fn f(rows: mut soa []Row) {
`
	for _, tc := range []struct{ call, code string }{
		{"use(mut rows[0].left[0].x, rows[1].right[1].x)", ""},
		{"use(mut rows[0].left[0].x, rows[1].left[1].y)", ""},
		{"use(mut rows[0].left[0].x, rows[1].left[1].x)", "E5009"},
		{"use(mut rows[0].left[0].x, rows[1].left.len)", "E5009"},
		{"use(mut rows[0].left[0].x, rows.len)", "E5009"},
		{"take(((rows)[0].left[1]))", "E5012"},
	} {
		t.Run(tc.call, func(t *testing.T) {
			tree := parse(t, head+"    "+tc.call+"\n}\n\nfn main() {}\n")
			c, d := analyze(tree)
			if tc.code == "" {
				if d != nil {
					t.Fatal(d)
				}
				f := c.names[declarationKey{name: "f"}].(*ast.Function)
				// One mode parameter, two mode arguments and four i64 indices.
				if got := c.Body(f).FrameCost(); got != 256+16+32+32 {
					t.Errorf("frame cost = %d, want 336", got)
				}
				return
			}
			if d == nil || d.Code != tc.code {
				t.Fatalf("diagnostic = %v, want %s", d, tc.code)
			}
			if tc.code == "E5012" && d.Column != 12 {
				t.Errorf("column = %d, want 12 at rows", d.Column)
			}
		})
	}
}

func TestColumnSliceRejectsPoolRows(t *testing.T) {
	for _, mode := range []string{"ref", "mut"} {
		t.Run(mode, func(t *testing.T) {
			arg := "b.@rows"
			if mode == "mut" {
				arg = "mut " + arg
			}
			source, at := marked(t, fmt.Sprintf(`fn use(rows: %s soa []Vec2) {}

fn main() {
    arena a(1024) {
        var b: Pool[Vec2] = alloc_pool(mut a, 1)
        use(%s)
    }
}
`, mode, arg))
			if d := Check(parse(t, source)); d == nil || d.Code != "E4029" || d.Position != at {
				t.Fatalf("diagnostic = %+v, want E4029 at %+v", d, at)
			}
		})
	}
}

// The layout help in 21.7 applies to typed sequences, including with inference.
func TestGenericColumnLayoutHelp(t *testing.T) {
	const help = "The two layouts are different types. Declare both with the same one, or copy the elements in a loop."
	const types = `struct Cell {
    x: f32
}

struct Pair[A, B] {
    first: A
    second: B
}

struct Holder[T] {
    xs: [2]T
}

`
	for _, tc := range []struct {
		name, params, call, help string
	}{
		{"slice", "[T](xs: ref []T)", "use(@cols)", help},
		{"array", "[T](xs: ref [2]T)", "use(@cols)", help},
		{"different length", "[T](xs: ref [2]T)", "use(@long_cols)", help},
		{"column slice", "[T](xs: ref []T)", "use(@col_slice)", help},
		{"row array", "[A, B](xs: ref soa []Pair[A, B])", "use(@rows)", help},
		{"row list", "[A, B](xs: ref soa []Pair[A, B])", "use(@row_list)", help},
		{"mut parameter", "[T](xs: mut [2]T)", "use(mut @mutable_cols)", help},
		{"value parameter", "[T](xs: [2]T)", "use(@cols)", help},
		{"struct field", "[T](xs: ref T)", "let holder = Holder{xs: @cols}", help},
		{"ref array literal", "[A, B](xs: ref soa [2]Pair[A, B])", "use((@[Pair{first: 1, second: 2}, Pair{first: 3, second: 4}]))", ""},
		{"value array literal", "[A, B](xs: soa [2]Pair[A, B])", "use(@[Pair{first: 1, second: 2}, Pair{first: 3, second: 4}])", ""},
		{"settled same", "[T](first: T, xs: ref []T)", "use(cell, @cols)", help},
		{"settled different", "[T](first: T, xs: ref []T)", "use(other, @cols)", ""},
		{"different shape", "[T](xs: ref []Option[T])", "use(@cols)", ""},
		{"partially settled", "[A, B](first: A, xs: ref []Pair[A, B])", "use(cell, @pairs)", help},
		{"partially settled different", "[A, B](first: A, xs: ref []Pair[A, B])", "use(other, @pairs)", ""},
		{"conflicting bindings", "[T](xs: ref []Pair[T, T])", "use(@pairs)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := marked(t, fmt.Sprintf(`%sfn use%s {}

fn probe(
    cols: ref soa [2]Cell,
    long_cols: ref soa [3]Cell,
    col_slice: ref soa []Cell,
    mutable_cols: mut soa [2]Cell,
    cell: Cell,
    other: i64,
    pairs: ref soa [2]Pair[Cell, i64],
    rows: ref [2]Pair[Cell, i64],
    row_list: ref List[Pair[Cell, i64]],
) {
    %s
}

fn main() {}
`, types, tc.params, tc.call))
			if _, d := analyzeAll(parse(t, source)); d == nil || d.Code != "E4001" ||
				d.Position != at || d.Message != "type mismatch" || d.Help != tc.help || len(d.Rest) != 0 {
				t.Fatalf("diagnostic = %+v, want only E4001 at %+v with help %q", d, at, tc.help)
			}
		})
	}
}

func TestColumnArrayDepthLimit(t *testing.T) {
	source, at := marked(t, fmt.Sprintf(`struct Row {
    field: %su8
}

fn use(rows: ref soa @[1]Row) {}

fn main() {}
`, strings.Repeat("[1]", 999)))
	if d := Check(parse(t, source)); d == nil || d.Code != "E4012" || d.Position != at {
		t.Fatalf("diagnostic = %+v, want E4012 at %+v", d, at)
	}
}

func TestIncompleteArrayLayoutMismatch(t *testing.T) {
	source, at := marked(t, `fn use(ps: ref soa [2]Vec2) {}

fn main() {
    var ps: [missing]Vec2 = zeroed()
    use(@ps)
}
`)
	tree := parse(t, source)
	var diagnostics []lexer.Diagnostic
	c := newChecker(tree, func(d lexer.Diagnostic) { diagnostics = append(diagnostics, d) })
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	c.sizeDeclarations(tree)
	c.checkBodies(tree)
	for _, d := range diagnostics {
		// The unknown length cannot hide a definite layout mismatch.
		if d.Code == "E4001" && d.Position == at {
			return
		}
	}
	t.Fatalf("diagnostics = %+v, want E4001 at %+v", diagnostics, at)
}
