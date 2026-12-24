package main

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func columnLimitStruct(fields int) string {
	var source strings.Builder
	source.WriteString("struct T0 {\n")
	for i := range fields {
		fmt.Fprintf(&source, "    f%d: u8\n", i)
	}
	source.WriteString("}\n\n")
	return source.String()
}

// 12.6, 12.7, 13.3 and 17.1. The fourth distinct column array of T0
// occurs inside a field type. An unused body first names the next type.
func TestColumnArrayLimit(t *testing.T) {
	// Four arrays of T0, one Vec3 array and one One array contribute
	// 4*65,535 + 3 + 1 columns. The equivalent length and slice add none.
	prefix := columnLimitStruct(65_535) + `let two = 2

fn unused(
    a: ref soa [two]T0,
    b: ref soa [1 + 1]T0,
    c: ref soa [1]T0,
    d: ref soa [0]T0,
    e: ref soa []T0,
    f: ref soa [2]Vec3,
) {}

struct Wrapped {
    cols: Option[soa [3]T0]
    last: soa [1]One
}

struct One {
    value: u8
}

`
	const body = "() {\n    let a: [1]u8 = zeroed()\n    let b = copy(a)\n"
	over := "fn over() {\n    let cols: soa [0]One = zeroed()\n"
	closeOver := "}\n\n"
	columnError := fmt.Sprintf("error[E9001] a.chi:%d:15: column array types exceed 262,144 columns\n",
		strings.Count(prefix, "\n")+2)
	for _, tc := range []struct {
		name, extra, body, wantError string
		missingMain                  bool
	}{
		{name: "exactly at limit"},
		{name: "one over", extra: over + closeOver, wantError: columnError},
		{name: "first excess type", extra: over + "    let more: soa [2]One = zeroed()\n" + closeOver, wantError: columnError},
		{name: "missing main takes priority", extra: over + closeOver, missingMain: true, wantError: "error[E3006] a.chi:1:1: "},
		{name: "field type error takes priority", extra: over + closeOver + "struct Broken {\n    field: Unknown\n}\n", wantError: "error[E3001]"},
		{name: "type error takes priority", extra: over + closeOver, body: "    print(unknown)\n", wantError: "error[E3001]"},
		{name: "frame cost error takes priority", extra: over + closeOver, body: "    let big: [4194304]i32 = zeroed()\n    let too_big: [4194304]i32 = zeroed()\n", wantError: "error[E4019]"},
		{name: "flow error takes priority", extra: over + closeOver, body: "    let x: i64\n    print(x)\n", wantError: "error[E5001]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := "main"
			if tc.missingMain {
				entry = "helper"
			}
			source := []byte(prefix + tc.extra + "fn " + entry + body + tc.body + "}\n")
			opts := options{source: "a.chi", checks: true, layout: tc.wantError != ""}
			var stdout, stderr bytes.Buffer
			code := checkSource(opts, source, &stdout, &stderr)
			if tc.wantError == "" {
				if code != 0 || stderr.Len() != 0 || !strings.HasSuffix(stdout.String(), ": copy of 1 bytes\n") {
					t.Fatalf("check at limit: exit %d, stdout %q, stderr %q", code, &stdout, &stderr)
				}
				return
			}
			if code != 1 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), tc.wantError) ||
				strings.Count(stderr.String(), "error[") != 1 {
				t.Fatalf("check: exit %d, stdout has %d bytes, stderr %q; want %q", code, stdout.Len(), &stderr, tc.wantError)
			}
			_, diagnostic, err := sourceToC(opts, source, func() (io.Writer, error) {
				t.Fatal("opened C output for a rejected program")
				return nil, nil
			})
			if err != nil || diagnostic == nil || diagnostic.Format(opts.source)+"\n" != stderr.String() {
				t.Fatalf("translation: diagnostic %v, error %v; check reported %q", diagnostic, err, &stderr)
			}
		})
	}
}

// 11.3, 14.7 and 21.8. Small field and index values count only a few
// bytes per assignment, even when the C compiler retries without optimization.
func TestColumnAccessStackFrame(t *testing.T) {
	t.Run("bytes", func(t *testing.T) {
		testColumnAccessStackFrame(t, []string{"u8"})
	})
	t.Run("mixed", func(t *testing.T) {
		testColumnAccessStackFrame(t, []string{"u8", "u16"})
	})
}

func testColumnAccessStackFrame(t *testing.T, types []string) {
	t.Helper()
	const fields = 320
	var source strings.Builder
	source.WriteString("struct Row {\n")
	for i := range fields {
		fmt.Fprintf(&source, "    f%d: %s\n", i, types[i%len(types)])
	}
	source.WriteString(`}

fn step(a: mut soa []Row, b: ref soa []Row, k: u8, n: i64) {
    for i in 0..n {
`)
	for i := range fields {
		fmt.Fprintf(&source, "        a[k].f%d = b[k].f%d\n", i, i)
	}
	fmt.Fprintf(&source, `    }
}

fn main() {
    arena work(4096) {
        var a: soa []Row = alloc_zeroed(mut work, 2)
        var b: soa []Row = alloc_zeroed(mut work, 3)
        b[1].f0 = 17
        b[1].f%d = 29
        let k: u8 = 1
        step(mut a, b, k, 2)
        print(a[1].f0)
        print(a[1].f%d)
        print(a[0].f%d)
    }
}
`, fields-1, fields-1, fields-1)
	const want = "17\n29\n0\n"
	t.Run("default", func(t *testing.T) {
		runProgram(t, source.String(), want, "", "--no-cache")
	})
	t.Run("unoptimized", func(t *testing.T) {
		t.Setenv("REAL_CC", compilerName())
		t.Setenv("CC", testFile(t, filepath.Join(t.TempDir(), "cc"), `#!/bin/sh
exec "$REAL_CC" "$@" -O0
`, 0700))
		runProgram(t, source.String(), want, "", "--no-cache")
	})
}

// 11.8 and 21.9. The two copies of a loop body each have their own temporary
// values without optimization, and the cost of the function counts one.
func TestColumnLoopStackFrame(t *testing.T) {
	var parameters strings.Builder
	for i := range 60 {
		fmt.Fprintf(&parameters, "    q%d: i8,\n    r%d: ref []Row,\n", i, i)
	}
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("CC", testFile(t, filepath.Join(t.TempDir(), "cc"), `#!/bin/sh
exec "$REAL_CC" "$@" -O0
`, 0700))
	for _, tc := range []struct {
		name, statement string
		times           int
	}{
		{"arguments", "g(" + strings.Repeat("1, s, ", 59) + "1, s)", 15},
		{"compound division", "x /= 3.0", 200},
		{"compound addition", "k += 1", 200},
		{"division", "x = x / 3.0", 200},
		{"shift", "k = k << 1", 200},
		{"swizzle", "w = v.xy", 200},
		{"vector of the body", "u *= 2.0", 200},
		{"16 divisions", "x /= 3.0", 16},
		{"16 swizzles", "w = v.xy", 16},
		{"wide index", "ps[i].x /= 3.0", 200},
		{"narrow index", "ps[b].x /= 3.0", 200},
		{"addition", "x = x + 3.0", 200},
		{"negation", "x = -x", 200},
		{"conversion", "x = f64(k)", 200},
		{"field", "w.x = v.y", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProgram(t, `struct Row {
    x: f64
}

fn g(
`+parameters.String()+`) {}

fn f(ps: mut soa []Row, s: ref []Row, n: i64) {
    var x: f64 = 1.0
    var k: i64 = 0
    var v = Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}
    var w = Vec2{x: 1.0, y: 2.0}
    let b: u8 = 0
    for i in 0..n {
        var u = Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}
        ps[i].x = 1.0
`+strings.Repeat("        "+tc.statement+"\n", tc.times)+`    }
    ps[0].x = x + f64(k) + f64(v.x) + f64(w.x)
}

fn main() {
    var ps: soa [1]Row = zeroed()
    let s: [1]Row = zeroed()
    f(mut ps, s, 0)
    print(ps[0].x)
}
`, "3\n", "", "--no-cache")
		})
	}
}

// 21.2, 21.6 and 21.8. Allocation fills the columns by walking the
// layout. Check direct reads against that layout at both ends, then
// check direct writes by reading back a whole element.
func TestColumnSliceMixedAlignmentOffsets(t *testing.T) {
	runProgram(t, `struct Row {
    a: u8
    b: u16
    c: u8
    d: u32
    e: u8
    f: u64
    g: u16
    h: u32
    i: u64
}

fn check_offsets(n: i64) {
    arena work(4194304) {
        let value = Row{a: 11, b: 513, c: 23, d: 65537, e: 37, f: 4294967297, g: 1027, h: 131075, i: 8589934595}
        var rows: soa []Row = alloc_filled(mut work, n, value)
        for j in 0..2 {
            let k = j * (n - 1)
            assert(rows[k].a == 11 and rows[k].b == 513 and rows[k].c == 23)
            assert(rows[k].d == 65537 and rows[k].e == 37 and rows[k].f == 4294967297)
            assert(rows[k].g == 1027 and rows[k].h == 131075 and rows[k].i == 8589934595)
        }
        rows[n - 1].g += 2
        rows[n - 1].i = 17179869185
        let last = rows[n - 1]
        assert(last.g == 1029 and last.i == 17179869185)
    }
}

fn main() {
    for n in 1..18 {
        check_offsets(n)
    }
    check_offsets(123459)
}
`, "", "", "--sanitize")
}

func TestColumnArenaRequestBeyondArrayTypeLimit(t *testing.T) {
	const source = `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(%d) {
        let prefix: []u8 = alloc_zeroed(mut a, 1)
        var tiles: soa []Tile = alloc_zeroed(mut a, %d)
        let last = tiles.len - 1
        tiles[0].kind = 3
        tiles[0].height = 2.5
        tiles[0].links[0] = 11
        tiles[0].links[1] = 13
        tiles[last].kind = 5
        tiles[last].height = 4.5
        tiles[last].links[0] = 17
        tiles[last].links[1] = 19
        let first_tile = copy(tiles[0])
        let last_tile = copy(tiles[last])
        print(first_tile.kind)
        print(first_tile.height)
        print(first_tile.links[0])
        print(first_tile.links[1])
        print(last_tile.kind)
        print(last_tile.height)
        print(last_tile.links[0])
        print(last_tile.links[1])
        let empty: soa []Tile = alloc_zeroed(mut a, 0)
        print(empty.len)
    }
}
`
	// 1 byte plus alignment to 4, then 1,864,136 elements in 16,777,224 bytes.
	runProgram(t, fmt.Sprintf(source, 16_777_228, 1_864_136), "3\n2.5\n11\n13\n5\n4.5\n17\n19\n0\n", "", "--sanitize")
	runProgram(t, fmt.Sprintf(source, 16_777_227, 1_864_136), "", "R0503", "--sanitize")
	runProgram(t, fmt.Sprintf(source, 64, int64(1<<63-1)), "", "R0503", "--sanitize")
}

func TestColumnBorrowAndValueCodegen(t *testing.T) {
	runProgram(t, `struct Tile {
    kind: u8
    links: [2]u16
}

fn pick(mark: i64) -> i64 {
    print(mark)
    return 0
}

fn set_link(link: mut u16, kind: ref u8) {
    link = u16(kind)
}

fn update(tiles: mut soa []Tile) {
    set_link(mut tiles[pick(1)].links[pick(2)], tiles[1].kind)
    tiles[pick(3)] = copy(tiles[pick(4)])
    print(tiles[0].links[0])
    tiles[pick(5)].links[pick(6)] += u16(pick(7)) + 1
    print(tiles[0].links[0])
}

fn make() -> soa [2]Vec3 {
    print(8)
    return filled(Vec3{x: 1.0, y: 2.0, z: 3.0})
}

fn swizzle(v: ref soa []Vec3) {
    print(v[pick(9)].zyz.x)
}

fn inspect(v: ref Vec3) {
    print(v.z)
}

fn main() {
    var tiles: soa [2]Tile = filled(Tile{kind: 9, links: [0, 0]})
    update(mut tiles)
    print(tiles[0].links[0])
    print(make()[0].x)
    print(make()[0].yx.x)
    inspect((make()[1]))
    let vectors = make()
    swizzle(vectors)
}
`, "1\n2\n3\n4\n9\n5\n6\n7\n10\n10\n8\n1\n8\n2\n8\n3\n8\n9\n3\n", "", "--sanitize")
}

func TestWideColumnHelpers(t *testing.T) {
	// 21.2, 21.3, 21.5, 21.6 and 21.8: the fill helper and the inline
	// transfers agree for a row with mixed field sizes and alignments.
	const source = `struct Row {
    kind: u8
    height: f64
    count: u16
    links: [3]u8
    extra: Option[u8]
    total: i64
}

fn inspect(rows: ref soa []Row) {
    for i in 0..rows.len {
        print(rows[i].kind)
        print(rows[i].height)
        print(rows[i].count)
        print(rows[i].links[0])
        print(rows[i].links[1])
        print(rows[i].links[2])
        match rows[i].extra {
            Some(value) {
                print(value)
            }
            None {
                print("none")
            }
        }
        print(rows[i].total)
    }
}

fn main() {
    let initial = Row{
        kind: 7,
        height: 2.5,
        count: 513,
        links: [11, 13, 17],
        extra: Some(19),
        total: -4294967297,
    }
    let updated = Row{
        kind: 23,
        height: -4.25,
        count: 1027,
        links: [29, 31, 37],
        extra: Some(41),
        total: 8589934595,
    }
    let zero: Row = zeroed()
    var fixed: soa [3]Row = filled(copy(initial))
    fixed[1] = copy(updated)
    fixed[2] = copy(fixed[1])
    fixed[1] = copy(zero)
    inspect(fixed)

    arena a(128) {
        let prefix: []u8 = alloc_zeroed(mut a, 1)
        var dynamic: soa []Row = alloc_filled(mut a, 3, copy(initial))
        dynamic[1] = copy(updated)
        dynamic[2] = copy(dynamic[1])
        dynamic[1] = copy(zero)
        inspect(dynamic)
    }
}
`
	const want = "7\n2.5\n513\n11\n13\n17\n19\n-4294967297\n" +
		"0\n0\n0\n0\n0\n0\nnone\n0\n" +
		"23\n-4.25\n1027\n29\n31\n37\n41\n8589934595\n"
	runProgram(t, source, want+want, "", "--sanitize")
}

func TestColumnTransfersAtLimits(t *testing.T) {
	// 14.16 and 21.8: check whole-element transfers against
	// direct field accesses on both sides of the two transfer limits.
	for _, fields := range []int{16, 17, 64, 65} {
		t.Run(fmt.Sprint(fields), func(t *testing.T) {
			var source strings.Builder
			source.WriteString("struct Row {\n    links: [3]u8\n")
			types := [...]struct {
				name  string
				scale int64
			}{{"u8", 1}, {"u16", 1 << 8}, {"u8", 1}, {"u32", 1 << 16}, {"u64", 1 << 32}}
			updatedValue := func(i int) int64 {
				return 2*types[i%len(types)].scale + int64(100+i)
			}
			for i := range fields - 1 {
				fmt.Fprintf(&source, "    f%d: %s\n", i, types[i%len(types)].name)
			}
			source.WriteString("}\n\nfn main() {\n    let initial = Row{\n        links: [1, 2, 3],\n")
			for i := range fields - 1 {
				fmt.Fprintf(&source, "        f%d: %d,\n", i, types[i%len(types)].scale+int64(i))
			}
			source.WriteString(`    }
    arena work(4096) {
        var fixed: soa [3]Row = filled(copy(initial))
        var dynamic: soa []Row = alloc_filled(mut work, 3, copy(initial))
`)
			for _, rows := range []string{"fixed", "dynamic"} {
				for i := range 3 {
					fmt.Fprintf(&source, "        %s[1].links[%d] = %d\n", rows, i, 240+i)
				}
				for i := range fields - 1 {
					fmt.Fprintf(&source, "        assert(%s[2].f%d == initial.f%d)\n", rows, i, i)
					fmt.Fprintf(&source, "        %s[1].f%d = %d\n", rows, i, updatedValue(i))
				}
				fmt.Fprintf(&source, "        %s[2] = copy(%s[1])\n", rows, rows)
				fmt.Fprintf(&source, "        let %s_row = copy(%s[2])\n", rows, rows)
				for i := range 3 {
					fmt.Fprintf(&source, "        assert(%s[2].links[%d] == %d)\n", rows, i, 240+i)
					fmt.Fprintf(&source, "        assert(%s_row.links[%d] == %d)\n", rows, i, 240+i)
				}
				for i := range fields - 1 {
					fmt.Fprintf(&source, "        assert(%s[0].f%d == initial.f%d)\n", rows, i, i)
					fmt.Fprintf(&source, "        assert(%s[2].f%d == %d)\n", rows, i, updatedValue(i))
					fmt.Fprintf(&source, "        assert(%s[2].f%d == %s[1].f%d)\n", rows, i, rows, i)
					fmt.Fprintf(&source, "        assert(%s_row.f%d == %s[2].f%d)\n", rows, i, rows, i)
				}
			}
			source.WriteString("    }\n}\n")
			runProgram(t, source.String(), "", "", "--sanitize")
		})
	}
}

func TestColumnCheckNotices(t *testing.T) {
	const source = `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    var tiles: soa [3]Tile = zeroed()
    let dup: soa [1 + 2]Tile = copy(tiles)
    let empty: soa [0]Tile = zeroed()
    let vectors: soa [2]Vec2 = zeroed()
    print(dup[clock_ns()].kind)
    print(dup[0].kind)
}
`
	const want = `a.chi:1:8: struct Tile: size 12, alignment 4, padding 3
a.chi:2:5:   field kind: offset 0, size 1
a.chi:3:5:   field height: offset 4, size 4
a.chi:4:5:   field links: offset 8, size 4
a.chi:8:16: soa [3]Tile: size 28, alignment 4, padding 1
a.chi:8:16:   column kind: offset 0, size 3
a.chi:8:16:   column height: offset 4, size 12
a.chi:8:16:   column links: offset 16, size 12
a.chi:9:32: copy of 28 bytes
a.chi:10:16: soa [0]Tile: size 3, alignment 1, padding 0
a.chi:10:16:   column kind: offset 0, size 1
a.chi:10:16:   column height: offset 1, size 1
a.chi:10:16:   column links: offset 2, size 1
a.chi:11:18: soa [2]Vec2: size 16, alignment 4, padding 0
a.chi:11:18:   column x: offset 0, size 8
a.chi:11:18:   column y: offset 8, size 8
a.chi:12:14: bounds check
`
	opts, err := parseOptions([]string{"check", "--layout", "--checks", "a.chi"})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := checkSource(opts, []byte(source), &stdout, &stderr); code != 0 || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, &stderr, &stdout, want)
	}
}

func TestColumnVectorUpdates(t *testing.T) {
	runProgram(t, `fn pick(mark: i64) -> i64 {
    print(mark)
    return 1
}

fn adjust(ps: mut soa []Vec3, v: Vec3) {
    ps[pick(3)] += v
    ps[pick(4)] *= 2.0
    let swizzle = ps[pick(5)].zxy
    print(swizzle.x)
    print(swizzle.y)
    print(swizzle.z)
}

fn main() {
    let v = Vec3{x: 1.0, y: 2.0, z: 3.0}
    var ps: soa [2]Vec3 = filled(v)
    ps[pick(1)] += v
    ps[pick(2)] *= 2.0
    print(ps[1].x)
    print(ps[1].y)
    print(ps[1].z)
    adjust(mut ps, v)
    print(ps[0].z)
}
`, "1\n2\n4\n8\n12\n3\n4\n5\n30\n10\n20\n3\n", "", "--sanitize")
}

func TestNestedColumnIndices(t *testing.T) {
	runProgram(t, `struct Row {
    cells: soa [2]Vec2
}

fn index(mark: i64, value: i64) -> i64 {
    print(mark)
    return value
}

fn main() {
    var rows: soa [2]Row = zeroed()
    rows[index(1, 1)].cells[index(2, 0)] = Vec2{x: 2.0, y: 7.0}
    rows[index(3, 0)].cells[index(4, 1)] = rows[index(5, 1)].cells[index(6, 0)]
    let v = rows[index(7, 0)].cells[index(8, 1)]
    print(v.x)
    print(v.y)
    print(rows[0].cells[0].x)
}
`, "1\n2\n3\n4\n5\n6\n7\n8\n2\n7\n0\n", "", "--sanitize")
}

func TestGlobalColumnConstants(t *testing.T) {
	runProgram(t, `struct Tile {
    kind: u8
    height: f32
}

struct Board {
    tiles: soa [3]Tile
    empty: soa [0]Tile
    zeros: soa [2]Tile
}

let tiles: soa [3]Tile = filled(Tile{kind: 7, height: 2.5})
let empty: soa [0]Tile = filled(Tile{kind: 9, height: 6.5})
let zeros: soa [2]Tile = zeroed()
let board = Board{tiles: copy(tiles), empty: copy(empty), zeros: copy(zeros)}

fn inspect(ps: ref soa []Tile) {
    print(ps.len)
    if ps.len > 0 {
        let i = ps.len - 1
        let tile = ps[i]
        print(tile.kind)
        print(tile.height)
    }
}

fn main() {
    inspect(tiles)
    inspect(empty)
    inspect(zeros)
    inspect(board.tiles)
    inspect(board.empty)
    inspect(board.zeros)
}
`, "3\n7\n2.5\n0\n2\n0\n0\n3\n7\n2.5\n0\n2\n0\n0\n", "", "--sanitize")
}

func TestColumnFieldBorrowInListAndPool(t *testing.T) {
	runProgram(t, `struct Row {
    cells: soa [2]Vec2
}

fn set_x(x: mut f32, y: ref f32) {
    x = y + 1.0
}

fn main() {
    arena a(4096) {
        let row = Row{cells: filled(Vec2{x: 1.0, y: 2.0})}
        var list: List[Row] = alloc_list(mut a, 2)
        var pool: Pool[Row] = alloc_pool(mut a, 2)
        append(mut list, copy(row))
        let h = insert(mut pool, copy(row))
        set_x(mut list[0].cells[1].x, list[0].cells[1].y)
        set_x(mut pool.rows[0].cells[0].x, pool.rows[0].cells[0].y)
        print(list[0].cells[0].x)
        print(list[0].cells[1].x)
        print(pool.rows[0].cells[0].x)
        print(pool.rows[0].cells[1].x)
    }
}
`, "1\n3\n3\n1\n", "", "--sanitize")
}
