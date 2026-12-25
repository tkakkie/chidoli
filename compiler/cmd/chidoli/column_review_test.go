package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// 21.2, 21.8, 21.10 and 24. The offset of last depends on T.
func TestGenericLaterColumnBorrow(t *testing.T) {
	const source = `struct Mixed[T] {
    tag: u8
    value: T
    last: u16
}

fn write_last(xs: mut []u16) {
    for i in 0..xs.len {
        xs[i] = u16(40 + i)
    }
}

fn update[T](rows: mut soa []Mixed[T]) {
    write_last(mut rows.last)
}

fn main() {
    arena a(128) {
        var rows: soa []Mixed[%s] = alloc_filled(mut a, 3, Mixed{tag: 7, value: %s, last: 0})
        update(mut rows)
        for i in 0..rows.len {
            assert(rows[i].tag == 7)
            %s
            assert(rows[i].last == u16(40 + i))
        }
    }
}
`
	for _, tc := range []struct{ typ, value, assertion string }{
		{"u8", "123", "assert(rows[i].value == 123)"},
		{"u64", "123456789012345", "assert(rows[i].value == 123456789012345)"},
		{"[3]u16", "[11, 22, 33]", "assert(rows[i].value[0] == 11 and rows[i].value[1] == 22 and rows[i].value[2] == 33)"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			runProgram(t, fmt.Sprintf(source, tc.typ, tc.value, tc.assertion), "", "", "--sanitize")
		})
	}
}

// 21.2, 21.5, 21.8 and 21.10. Three byte tags require padding before values.
func TestPaddedColumnBorrowThroughSlice(t *testing.T) {
	runProgram(t, `struct Row {
    tag: u8
    value: u64
}

fn write_values(xs: mut []u64) {
    xs[0] = 101
    xs[2] = 303
}

fn update(ps: mut soa []Row) {
    write_values(mut ps.value)
    assert(ps[0].value == 101 and ps[1].value == 22 and ps[2].value == 303)
    assert(ps[0].tag == 9 and ps[1].tag == 9 and ps[2].tag == 9)
}

fn main() {
    var ps: soa [3]Row = filled(Row{tag: 9, value: 22})
    update(mut ps)
    assert(ps[2].value == 303)
    arena a(64) {
        var rows: soa []Row = alloc_filled(mut a, 3, Row{tag: 9, value: 22})
        update(mut rows)
    }
}
`, "", "", "--sanitize")
}

// 21.8 and 21.10. Both these empty column slices have null data pointers.
func TestEmptyLaterColumnBorrow(t *testing.T) {
	const source = `struct Row {
    tag: u8
    value: u64
}

fn read(xs: ref []u64) {
    assert(xs.len == 0)
}

fn forward(rows: ref soa []Row) {
    read(rows.value)
}

fn main() {
    let ps: soa [0]Row = zeroed()
    forward(ps)
    arena a(1) {
        let rows: soa []Row = alloc_zeroed(mut a, 0)
        forward(rows)
    }
}
`
	generated := filepath.Join(t.TempDir(), "empty.c")
	runProgram(t, source, "", "", "--sanitize", "--emit-c", generated)
	raw, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	// Some sanitizers permit null plus zero in C. Check that the C
	// actually bypasses both the offset and the pointer addition.
	guarded := regexp.MustCompile(`\.p = [^;\n]*\.len \? [^;\n]*\.p \+ [^;\n]* : 0;`)
	if !guarded.Match(raw) {
		t.Fatal("missing length guard on the later column's pointer")
	}
}

// 14.16 and 21.10. The pointer to an array field points to the whole array.
func TestArrayFieldColumnBorrowStrictC(t *testing.T) {
	const source = `struct Row {
    tag: u8
    values: [3]u16
}

fn read(xs: ref [][3]u16) {
    assert(xs[2][1] == 22)
}

fn forward(ps: ref soa []Row) {
    read(ps.values)
}

fn main() {
    let ps: soa [3]Row = filled(Row{tag: 4, values: [11, 22, 33]})
    read(ps.values)
    forward(ps)
}
`
	generated := filepath.Join(t.TempDir(), "array-field.c")
	runProgram(t, source, "", "", "--sanitize", "--emit-c", generated)
	// The shared runtime includes helpers for features this program never uses.
	cmd := exec.Command(compilerName(), "-std=c11", "-Wall", "-Wextra", "-Werror", "-Wno-unused-function", "-fsyntax-only", generated)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("strict C check: %v\n%s", err, out)
	}
}
