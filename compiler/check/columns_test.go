package check

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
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
