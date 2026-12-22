package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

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
				f := c.names["f"].(*ast.Function)
				// One mode parameter, two mode arguments and four i64 indices.
				if got := c.bodyInfo.frameCosts[f]; got != 256+16+32+32 {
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
	c.bodyInfo = newBodyInfo(tree)
	c.checkBodies(tree)
	for _, d := range diagnostics {
		// The unknown length cannot hide a definite layout mismatch.
		if d.Code == "E4001" && d.Position == at {
			return
		}
	}
	t.Fatalf("diagnostics = %+v, want E4001 at %+v", diagnostics, at)
}
