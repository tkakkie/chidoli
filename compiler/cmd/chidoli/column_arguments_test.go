package main

import (
	"fmt"
	"testing"
)

// 14.16, 21.8, 21.10, 24.4 and 27.2. Exercise the same column through
// ordinary and external calls, with a C array as the element of the slice.
func TestColumnArgumentStorage(t *testing.T) {
	linkDir(t)
	testFile(t, "update.c", `#include <stdint.h>
#include <stdlib.h>
void update(uint16_t (*data)[2], int64_t len) {
    if (len == 0) {
        if (data != 0) exit(42);
        return;
    }
    if (len != 3 || data[2][0] != 7) exit(43);
    data[2][1] = 513;
}
`, 0600)
	runProgram(t, `struct Row {
    tag: u8
    count: u64
    data: [2]u16
    alternate: [2]u16
}

extern "update" fn update(data: mut [][2]u16)

let constant: soa [3]Row = filled(Row{tag: 65, count: 19, data: [0, 0], alternate: [7, 11]})

fn transfer[T](dst: mut []T, src: ref []T) {
    dst[2] = copy(src[2])
}

fn show(data: ref [][2]u16) {
    print(data.len)
    if data.len != 0 {
        print(data[2][1])
    }
}

fn main() {
    let row = Row{tag: 65, count: 19, data: [0, 0], alternate: [7, 11]}
    show((constant.alternate))
    var fixed: soa [3]Row = filled(copy(row))
    transfer(mut fixed.data, fixed.alternate)
    update(mut fixed.data)
    print(fixed[2].data[1])
    var empty: soa [0]Row = zeroed()
    update(mut empty.data)
    show(empty.alternate)
    arena a(512) {
        let prefix: []u8 = alloc_zeroed(mut a, 1)
        var dynamic: soa []Row = alloc_filled(mut a, 3, copy(row))
        transfer(mut dynamic.data, dynamic.alternate)
        update(mut dynamic.data)
        print(dynamic[2].data[1])
        print(dynamic[2].count)
        print(is_utf8(dynamic.tag))
        dynamic[1].tag = 255
        print(is_utf8((dynamic.tag)))
        var none: soa []Row = alloc_zeroed(mut a, 0)
        update(mut none.data)
        show(none.alternate)
    }
}
`, "3\n11\n513\n0\n513\n19\ntrue\nfalse\n0\n", "", "--sanitize", "--link", "update.c")
}

// 21.10 and 24.4. Specialize a column's field type inside a generic body,
// including when the field is itself a column array.
func TestNestedGenericColumnArguments(t *testing.T) {
	runProgram(t, `struct Entry[T] {
    value: T
}

struct Grid {
    cells: soa [2]Vec2
}

fn set_first[T](xs: mut []T, value: T) {
    xs[0] = copy(value)
}

fn update[T](rows: mut soa []Entry[T], value: T) {
    set_first(mut rows.value, copy(value))
}

fn read(xs: ref []soa [2]Vec2) -> f32 {
    return xs[0][1].x
}

fn main() {
    arena a(128) {
        var rows: soa []Entry[u8] = alloc_zeroed(mut a, 1)
        update(mut rows, u8(29))
        print(rows[0].value)
        var grids: soa []Grid = alloc_zeroed(mut a, 1)
        set_first(mut grids[0].cells.x, f32(5.0))
        grids[0].cells[1].x = 9.0
        print(grids[0].cells[0].x)
        print(read(grids.cells))
    }
}
`, "29\n5\n9\n", "", "--sanitize")
}

// 6.17, 6.21 and 21.10. Indices are checked while fixing the borrowed
// place, including when the resulting column has no elements.
func TestColumnArgumentEvaluationOrder(t *testing.T) {
	const source = `fn pick(mark: i64, index: i64) -> i64 {
    print(mark)
    return index
}

fn visit(before: i64, xs: mut []f32, after: i64) {
    print(xs.len)
}

fn main() {
    var grid: [1][1]soa [%d]Vec2 = zeroed()
    visit(pick(1, 0), mut grid[pick(2, %d)][pick(3, %d)].y, pick(4, 0))
}
`
	for _, tc := range []struct {
		name                 string
		length, outer, inner int
		output, stop         string
	}{
		{"nonempty", 2, 0, 0, "1\n2\n3\n4\n2\n", ""},
		{"empty", 0, 0, 0, "1\n2\n3\n4\n0\n", ""},
		{"first check stops", 0, 1, 0, "1\n2\n", "R0201"},
		{"second check stops", 2, 0, 1, "1\n2\n3\n", "R0201"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProgram(t, fmt.Sprintf(source, tc.length, tc.outer, tc.inner), tc.output, tc.stop, "--sanitize")
		})
	}
}
