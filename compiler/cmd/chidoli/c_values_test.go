package main

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
)

func TestCValuesUnknownAcrossModules(t *testing.T) {
	const source = `import a

extern "read" fn read(x: ref a.S)

extern "write" fn write(x: mut []a.S)

extern "write_array" fn write_array(x: mut [2]a.S)

fn main() {}
`
	for _, tc := range []struct{ name, declarations, field, code string }{
		{"recursive", "pub struct T {\n    a: T\n}\n", "T", "E4011"},
		{"empty", "pub struct T {}\n", "T", "E4013"},
		{"oversized", "pub struct T {\n    a: [16777216]u8\n    b: u8\n}\n", "T", "E4012"},
		{"duplicate", "pub struct T {\n    a: f32\n}\npub struct T {\n    a: f32\n}\n", "T", "E3002"},
		{"generic", "pub struct P[T] {\n    a: Nope\n}\n", "P[f32]", "E3001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module := tc.declarations + "\npub struct S {\n    a: " + tc.field + "\n}\n"
			path := writeModules(t, map[string]string{"main": source, "a": module})
			p, d, err := loadProgram(path, []byte(source), nil)
			if err != nil || d != nil {
				t.Fatalf("load: %v, %v", d, err)
			}
			_, diagnostic := check.AnalyzeForTranslation(p.tree)
			if diagnostic == nil || diagnostic.Code != tc.code || len(diagnostic.Rest) != 0 ||
				!strings.Contains(diagnostic.Format(path), "/a.chi:") {
				t.Fatalf("want only %s from a.chi, got %+v", tc.code, diagnostic)
			}
		})
	}
}

func TestCValuesDoubtfulAppliedNameAcrossModules(t *testing.T) {
	const source = `import a

extern "send" fn send(x: a.P[i32])

extern "read" fn read() -> a.P[i32]

fn main() {}
`
	path := writeModules(t, map[string]string{
		"main": source,
		"a":    "pub struct P[T] {\n    a: Nope\n}\n",
	})
	p, d, err := loadProgram(path, []byte(source), nil)
	if err != nil || d != nil {
		t.Fatalf("load: %v, %v", d, err)
	}
	_, diagnostic := check.AnalyzeForTranslation(p.tree)
	if diagnostic == nil || diagnostic.Code != "E4020" || diagnostic.Line != 3 || len(diagnostic.Rest) != 2 ||
		diagnostic.Rest[0].Code != "E4020" || diagnostic.Rest[0].Line != 5 ||
		diagnostic.Rest[1].Code != "E3001" || diagnostic.Rest[1].File == diagnostic.File {
		t.Fatalf("want E4020 on both external types and E3001 in a.chi, got %+v", diagnostic)
	}
}

// 27.1–27.5. The C file uses the header types directly, including arrays
// under both pointers and fields. The record skips the padding after st_mtime.
func TestCValuesRecordAndReplay(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `type Meters = distinct u32

type Flag = distinct bool

struct EIO {
    st_mtime: u8
    long: u32
}

struct Sample {
    one: EIO
    at: Vec2
    grid: [2][2]f32
}

let saved: [2][2]f32 = [[0.0, 2.0], [3.0, 4.0]]

extern "update" fn update(s: mut Sample, rows: mut [][2]f32, distance: mut Meters, n: mut i16) -> u8

extern "peek_grid" fn peek_grid(grid: ref [2][2]f32) -> f32

extern "check_values" fn check_values(
    flag: ref Flag,
    flags: ref []Flag,
    v: ref Vec3,
    vs: ref []Vec4,
    samples: ref []Sample,
    empty: mut []Meters,
) -> bool

fn inspect(grid: ref [2][2]f32) {
    print(grid.len)
    print(peek_grid(grid))
}

fn main() {
    var s: Sample = zeroed()
    s.one.st_mtime = 7
    s.one.long = 0x11223344
    s.grid[1][0] = 5.0
    var rows: [2][2]f32 = [[1.0, 2.0], [3.0, 4.0]]
    var distance = Meters(9)
    var n: i16 = -2
    print(update(mut s, mut rows, mut distance, mut n))
    print(s.at.x)
    print(rows[0][0])
    print(rows[1][0])
    print(u32(distance))
    print(n)
    inspect(s.grid)
    inspect(saved)
    var empty: [0]Meters = []
    let ok = check_values(
        Flag(true),
        [Flag(false), Flag(true)],
        Vec3{x: 1.0, y: 2.0, z: 3.0},
        [Vec4{x: 0.0, y: 0.0, z: 0.0, w: 4.0}],
        [copy(s)],
        mut empty,
    )
    print(ok)
}
`
	testFile(t, "values.c", `#include <stdbool.h>
#include <stdint.h>
struct Vec2 { float x, y; };
struct Vec3 { float x, y, z; };
struct Vec4 { float x, y, z, w; };
struct struct_EIO { uint8_t st_mtime; uint32_t long_; };
struct Sample { struct struct_EIO one; struct Vec2 at; float grid[2][2]; };

#include <string.h>
uint8_t update(struct Sample *s, float (*rows)[2], int64_t len, uint32_t *distance, int16_t *n) {
    if (len != 2 || s->one.long_ != 0x11223344) return 0;
    uint8_t tag = s->one.st_mtime++;
    s->at.x = 1.5f;
    s->grid[0][1] = 6.0f;
    uint32_t bits = 0xffc00001;
    float qnan;
    memcpy(&qnan, &bits, sizeof qnan);
    rows[0][0] = qnan;
    rows[1][0] = 9.0f;
    *distance = 44;
    --*n;
    return tag;
}
float peek_grid(const float (*grid)[2][2]) { return (*grid)[0][1]; }
bool check_values(const bool *flag, const bool *flags, int64_t n,
        const struct Vec3 *v, const struct Vec4 *vs, int64_t m,
        const struct Sample *samples, int64_t ns, uint32_t *empty, int64_t k) {
    (void)empty;
    return *flag && n == 2 && !flags[0] && flags[1] && v->z == 3.0f &&
        m == 1 && vs[0].w == 4.0f && ns == 1 && samples[0].grid[0][1] == 6.0f && k == 0;
}
`, 0600)
	const want = "7\n1.5\nnan\n9\n44\n-3\n2\n6\n2\n2\ntrue\n"
	const grid = "000000000000c0400000a04000000000"
	const sample = "x08443322110000c03f00000000" + grid
	const lines = "call update x0744332211000000000000000000000000000000000000a04000000000" +
		" x0000803f000000400000404000008040 x09000000 xfeff = 7" +
		" " + sample +
		" x0000c07f000000400000104100008040 x2c000000 xfdff\n" +
		"call peek_grid x" + grid + " = 0x40c00000\n" +
		"call peek_grid x00000000000000400000404000008040 = 0x40000000\n" +
		"call check_values x01 x0001 x0000803f0000004000004040 x00000000000000000000000000008040 " + sample + " x = true x\n"
	recordRun(t, bin, src, 0, want, "", "--link", "values.c", "--sanitize", "--record", "r")
	requireFileContents(t, "r", header(src)+lines)
	recordRun(t, bin, src, 0, want, "", "--sanitize", "--replay", "r")

	// A well-formed word can still contain a noncanonical NaN or name
	// more bytes than the pointed-to value. Both fail at the external call.
	for _, changed := range []string{"0100c0ff", "0000c07f00"} {
		testFile(t, "bad", header(src)+strings.Replace(lines, "0000c07f", changed, 1), 0600)
		recordRun(t, bin, src, 101, "", "stop[R0601]", "--replay", "bad")
	}
}

// 10.10, 20.4. An external call selects the C array representation for the
// pool. Each operation exposes the corresponding array copy in the output.
func TestCValuesArrayPool(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `extern "first_element" fn first_element(row: ref [2]i32) -> i32

fn print_row(row: ref [2]i32) {
    print(first_element(row))
    print(row[1])
}

fn main() {
    arena a(256) {
        var pool: Pool[[2]i32] = alloc_pool(mut a, 3)
        let first = insert(mut pool, [11, 12])
        print_row(pool.rows[0])
        let middle = insert(mut pool, [21, 22])
        print_row(pool.rows[1])
        let last = insert(mut pool, [31, 32])
        print_row(pool.rows[2])

        match set(mut pool, middle, [41, 42]) {
            Some(old) {
                print_row(old)
            }
            None {
                print("set failed")
            }
        }
        print_row(pool.rows[1])

        match get(pool, last) {
            Some(row) {
                print_row(row)
            }
            None {
                print("get failed")
            }
        }

        match remove(mut pool, first) {
            Some(row) {
                print_row(row)
            }
            None {
                print("remove failed")
            }
        }
        print_row(pool.rows[0])
        print_row(pool.rows[1])
    }
}
`
	testFile(t, "first_element.c", `#include <stdint.h>

int32_t first_element(const int32_t (*row)[2]) { return (*row)[0]; }
`, 0600)
	const want = "11\n12\n21\n22\n31\n32\n" + // inserts
		"21\n22\n41\n42\n" + // set
		"31\n32\n" + // get
		"11\n12\n31\n32\n41\n42\n" // remove and compact
	recordRun(t, bin, src, 0, want, "", "--link", "first_element.c", "--sanitize")
}

// Slices of arrays share the same element type with arena allocations and
// managed rows. C writes through each view into the original storage.
func TestCArraySlices(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `extern "bump" fn bump(rows: mut [][2]i32)

fn main() {
    arena a(16384) {
        var xs: [][2]i32 = alloc_filled(mut a, 1025, [1, 2])
        bump(mut xs)
        print(xs[1024][1])

        var list: List[[2]i32] = alloc_list(mut a, 1)
        append(mut list, [3, 4])
        bump(mut list)
        print(list[0][1])

        var pool: Pool[[2]i32] = alloc_pool(mut a, 1)
        let h = insert(mut pool, [5, 6])
        bump(mut pool.rows)
        match remove(mut pool, h) {
            Some(row) {
                print(row[1])
            }
            None {}
        }

        var table: Map[u8, [2]i32] = alloc_map(mut a, 1)
        let old = put(mut table, 0, [7, 8])
        bump(mut table.values)
        print(table.values[0][1])
    }
}
`
	testFile(t, "rows.c", `#include <stdint.h>
void bump(int32_t (*rows)[2], int64_t len) {
    for (int64_t i = 0; i < len; ++i) ++rows[i][1];
}
`, 0600)
	const want = "3\n5\n7\n9\n"
	lines := "call bump x" + strings.Repeat("0100000002000000", 1025) +
		" = x" + strings.Repeat("0100000003000000", 1025) + "\n" +
		"call bump x0300000004000000 = x0300000005000000\n" +
		"call bump x0500000006000000 = x0500000007000000\n" +
		"call bump x0700000008000000 = x0700000009000000\n"
	recordRun(t, bin, src, 0, want, "", "--link", "rows.c", "--sanitize", "--record", "r")
	requireFileContents(t, "r", header(src)+lines)
	recordRun(t, bin, src, 0, want, "", "--sanitize", "--replay", "r")
}
