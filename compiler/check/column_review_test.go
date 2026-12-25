package check

import (
	"fmt"
	"testing"
)

// 13.3, 21.4, 21.7, 21.10 and 24.4.
func TestColumnArgumentReviewDiagnostics(t *testing.T) {
	const head = `struct Item {
    len: i64
    data: u16
}

fn read(xs: ref []u16) {}

fn columns(xs: ref soa []Item) {}

struct GenericRow[T] {
    value: T
}

fn generic_columns[T](xs: ref soa []GenericRow[T], sample: T) {}

fn change_columns[T](xs: mut soa []GenericRow[T], sample: T) {}

fn change_items(xs: mut soa []Item) {}

fn late[T](y: T, x: ref T) {}

fn first[T](x: ref T) -> T {
    return copy(x)
}

fn probe(items: ref soa []Item, writable: mut soa []Item) {
    var pending: soa [1]Item
`
	const wholeHelp = "A column can only be passed: `total(ps.f)`, or `fill(mut ps.f)`. Write `ps[i].f` for one element."
	const elementHelp = "An element of a column array or column slice is no single piece of memory. Pass the fields that are needed, `f(mut a[i].x)`, or read the element with `let` or `var`, with `copy` if its type needs it, pass that and write it back."
	for _, tc := range []struct {
		line, code, help string
	}{
		{"late(1, @items[0])", "E5012", elementHelp},
		{"let n: i32 = first(@items[0])", "E5012", elementHelp},
		{"columns(@items.len)", "E4001", ""},
		{"generic_columns(@items.len, 2)", "E4001", ""},
		{"change_columns(mut writable.@data, 2)", "E4005", wholeHelp},
		{"change_items(mut writable.@data)", "E4005", wholeHelp},
		{"read(@pending.data)", "E5001", ""},
	} {
		t.Run(tc.line, func(t *testing.T) {
			source, at := marked(t, fmt.Sprintf("%s    %s\n}\n\nfn main() {}\n", head, tc.line))
			c, d := analyzeAll(parse(t, source))
			if d == nil || d.Code != tc.code || d.Position != at || d.Help != tc.help || len(d.Rest) != 0 {
				t.Fatalf("diagnostic = %+v, want only %s at %+v with help %q", d, tc.code, at, tc.help)
			}
			if tc.code == "E5012" && c.errorCount != 1 {
				t.Fatalf("checker raised %d errors, want only the borrow error", c.errorCount)
			}
		})
	}
}

// 13.3 and 17.2. The unavailable field type cannot settle a type parameter.
func TestColumnArgumentUnknownFieldType(t *testing.T) {
	const source = `struct Inner {
    v: @Missing
}

struct Row {
    inner: Inner
    n: i32
}

fn read(xs: ref []i32) {}

fn same[T](xs: ref []T, v: T) {}

fn read_rows(rows: ref soa []Row) {
    read(rows.inner)
}

fn compare_rows(rows: ref soa []Row) {
    same(rows.inner, 1)
}

fn main() {}
`
	program, at := marked(t, source)
	if _, d := analyzeAll(parse(t, program)); d == nil || d.Code != "E3001" || d.Position != at || len(d.Rest) != 0 {
		t.Fatalf("diagnostic = %+v, want only E3001 at %+v", d, at)
	}
}

// 21.10. These names denote columns when the base has a column type.
func TestColumnArgumentRowsKeysValues(t *testing.T) {
	const source = `struct Row {
    rows: i32
    keys: i32
    values: i32
}

fn read(xs: ref []i32) {}

fn change(xs: mut []i32) {}

fn main() {
    var ps: soa [2]Row = zeroed()
    read(ps.rows)
    read(ps.keys)
    read(ps.values)
    change(mut ps.rows)
    change(mut ps.keys)
    change(mut ps.values)
%s}
`
	if d := Check(parse(t, fmt.Sprintf(source, ""))); d != nil {
		t.Fatal(d)
	}
	bad, at := marked(t, fmt.Sprintf(source, "    let k = ps.@keys\n"))
	if _, d := analyzeAll(parse(t, bad)); d == nil || d.Code != "E4005" || d.Position != at || len(d.Rest) != 0 {
		t.Fatalf("diagnostic = %+v, want only E4005 at %+v", d, at)
	}
}

// 24.6. A column borrow inspects the declaration of the generic row type.
func TestColumnArgumentBodyBudget(t *testing.T) {
	const source = `struct Row[T] {
    x: T
}

fn read(xs: ref []u8) {}

fn probe(rows: ref soa []Row[u8]) {
    read(rows.@x)
}

fn main() {}
`
	program, at := marked(t, source)
	if _, d := checkBodyBudget(t, program, 9); d == nil || d.Code != "E9001" ||
		d.Position != at || len(d.Rest) != 0 {
		t.Fatalf("diagnostic = %+v, want only E9001 at %+v", d, at)
	}
	if _, d := checkBodyBudget(t, program, 10); d != nil {
		t.Fatal(d)
	}
}
