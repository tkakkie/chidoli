package check

import (
	"fmt"
	"testing"
)

// 8.7 and 21.10 use an index step followed by the field, at any depth.
func TestColumnArgumentBorrowPaths(t *testing.T) {
	const head = `struct Pair {
    x: i64
    y: i64
}

struct Grid {
    cells: soa [2]Pair
}

fn change(xs: mut []i64) -> i64 {
    return xs.len
}

fn size(xs: ref []i64) -> i64 {
    return xs.len
}

fn whole(xs: ref soa []Pair) -> i64 {
    return xs.len
}

fn weigh(g: ref Grid) -> i64 {
    return g.cells.len
}

fn swap(a: mut []i64, b: mut []i64) -> i64 {
    let tmp = a[0]
    a[0] = b[0]
    b[0] = tmp
    return tmp
}

fn value(p: Pair) -> i64 {
    return p.y
}

fn probe(rows: mut soa []Pair, g: mut Grid, grids: mut [2]Grid) {
`
	const help = "Nothing else in the statement may use what is passed as `mut`. Bind the value with `let` first, or pass the whole and the indices: `f(mut a, i, j)`."
	for _, tc := range []struct {
		name, expr string
		conflict   bool
	}{
		{"other column", "change(mut rows.x) + size((rows.y))", false},
		{"other element field", "change(mut rows.x) + rows[1].y", false},
		{"same column", "change(@mut rows.x) + size(rows.x)", true},
		{"swap distinct columns", "swap(mut rows.x, mut rows.y)", false},
		{"swap same column", "swap(@mut rows.x, mut rows.x)", true},
		{"same element field", "change(@mut rows.x) + rows[1].x", true},
		{"whole element", "change(@mut rows.x) + value(rows[1])", true},
		{"whole array", "change(@mut g.cells.x) + whole(g.cells)", true},
		{"containing struct", "change(@mut g.cells.x) + weigh(g)", true},
		{"length", "change(@mut rows.x) + rows.len", true},
		{"nested length", "change(@mut g.cells.x) + g.cells.len", true},
		{"nested other field", "change(mut grids[0].cells.x) + grids[1].cells[0].y", false},
		{"nested same field", "change(@mut grids[0].cells.x) + grids[1].cells[0].x", true},
		{"use in own index", "change(@mut grids[grids[0].cells[0].x].cells.x)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := head + "    let count = " + tc.expr + "\n}\n\nfn main() {}\n"
			if !tc.conflict {
				if d := Check(parse(t, source)); d != nil {
					t.Fatal(d)
				}
				return
			}
			source, at := marked(t, source)
			if d := Check(parse(t, source)); d == nil || d.Code != "E5009" || d.Position != at || d.Help != help {
				t.Fatalf("diagnostic = %+v, want E5009 at %+v with help %q", d, at, help)
			}
		})
	}
}

// 13.3, 13.5, 21.4, 21.7, 21.10 and 24.4.
func TestColumnArgumentDiagnostics(t *testing.T) {
	const head = `struct Item {
    len: i64
    data: u16
}

fn read(xs: ref []u16) {}

fn revise(xs: mut []u16) {}

fn wrong(xs: ref []u8) {}

fn same[T](xs: ref []T, sample: T) {}

fn values[T](xs: ref T) {}

fn options[T](xs: ref []Option[T]) {}

fn make() -> soa [2]Item {
    return zeroed()
}

fn probe(items: mut soa []Item, fixed: ref soa [3]Item) {
    var pending: soa [1]Item
`
	const wholeHelp = "A column can only be passed: `total(ps.f)`, or `fill(mut ps.f)`. Write `ps[i].f` for one element."
	const suffixHelp = "A column is only an argument for a slice. Write `ps.len` for the length and `ps[i].f` for an element."
	const lenHelp = "`ps.len` is the number of elements. Rename the field `len` to pass its column."
	const elementHelp = "An element of a column array or column slice is no single piece of memory. Pass the fields that are needed, `f(mut a[i].x)`, or read the element with `let` or `var`, with `copy` if its type needs it, pass that and write it back."
	for _, tc := range []struct {
		line, code, help string
	}{
		{"wrong((@items.data))", "E4001", ""},
		{"same(items.data, @u8(2))", "E4001", ""},
		{"same(@items.len, 2)", "E4001", lenHelp},
		{"read(@items.len)", "E4001", lenHelp},
		{"read(@make().len)", "E4001", lenHelp},
		{"values(items.@data)", "E4005", wholeHelp},
		{"let x = (fixed.@data)[0]", "E4005", suffixHelp},
		{"revise(mut fixed.@data.len)", "E4005", suffixHelp},
		{"revise(@items.data)", "E4021", "The function changes this argument. Write `mut x`."},
		{"read(@mut fixed.data)", "E4021", "The function does not change this argument. Write it without `mut`."},
		{"revise(mut @fixed.data)", "E5003", ""},
		{"revise(mut @pending.data)", "E5001", ""},
		{"wrong(@pending.data)", "E4001", ""},
		{"values((@items[0]))", "E5012", elementHelp},
		{"options(@items[0])", "E4001", ""},
		{"@missing(items.data)", "E3001", ""},
	} {
		t.Run(tc.line, func(t *testing.T) {
			source, at := marked(t, fmt.Sprintf("%s    %s\n}\n\nfn main() {}\n", head, tc.line))
			if _, d := analyzeAll(parse(t, source)); d == nil || d.Code != tc.code || d.Position != at ||
				d.Help != tc.help || len(d.Rest) != 0 {
				t.Fatalf("diagnostic = %+v, want only %s at %+v with help %q", d, tc.code, at, tc.help)
			}
		})
	}
}
