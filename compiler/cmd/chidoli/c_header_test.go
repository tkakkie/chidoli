package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 12.2, 12.3 and 27.6, including the examples in 27.6 and Appendix F.
func TestCheckCHeader(t *testing.T) {
	bin := testCLI(t)
	t.Setenv("CC", filepath.Join(t.TempDir(), "unavailable"))
	for _, name := range []string{"font", "level"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", "c-header", name)
			want, err := os.ReadFile(filepath.Join(dir, "want.h"))
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd := testCommand(t, bin, "check", "--c-header", filepath.Join(dir, "main.chi"))
			cmd.Stderr = &stderr
			got, err := cmd.Output()
			if err != nil || stderr.Len() != 0 || !bytes.Equal(got, want) {
				t.Fatalf("check: %v, stderr %q\nheader:\n%s\nwant:\n%s", err, &stderr, got, want)
			}
		})
	}

	dir := t.TempDir()
	bad := testFile(t, filepath.Join(dir, "bad.chi"), "fn main() {\n    print(missing)\n}\n", 0600)
	cmd := testCommand(t, bin, "check", bad)
	want, err := cmd.CombinedOutput()
	checkExit(t, err, 1)
	var stderr bytes.Buffer
	cmd = testCommand(t, bin, "check", bad, "--c-header")
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	checkExit(t, err, 1)
	if len(got) != 0 || !bytes.Equal(stderr.Bytes(), want) {
		t.Fatalf("invalid source: stdout %q, stderr %q, want only %q on stderr", got, &stderr, want)
	}
	for _, flag := range []string{"--checks", "--layout"} {
		for _, args := range [][]string{
			{"--c-header", flag, bad}, {"--c-header", bad, flag}, {bad, "--c-header", flag},
			{flag, "--c-header", bad}, {flag, bad, "--c-header"}, {bad, flag, "--c-header"},
		} {
			requireHeaderUsageError(t, bin, append([]string{"check"}, args...))
		}
	}
	for _, command := range []string{"build", "run", "fmt"} {
		requireHeaderUsageError(t, bin, []string{command, bad, "--c-header"})
	}
	requireHeaderUsageError(t, bin, []string{"check", "--c-header", bad, "--c-header"})

	// A copy notice would otherwise be written by check.
	source := "fn main() {\n    let a: [1]i32 = [1]\n    let b = copy(a)\n    print(b[0])\n}\n"
	const empty = "#ifndef CHIDOLI_HEADER\n#define CHIDOLI_HEADER\n#include <stdbool.h>\n#include <stdint.h>\n#endif\n"
	if got := checkHeaderText(t, "a.chi", source); got != empty {
		t.Fatalf("header without externals = %q, want %q", got, empty)
	}
	stderr.Reset()
	if code := checkSource(options{source: "a.chi", cHeader: true}, []byte(source), closedHeaderOutput{}, &stderr); code != 2 ||
		!strings.HasPrefix(stderr.String(), "usage error: cannot write standard output: ") {
		t.Fatalf("unwritable stdout: exit %d, stderr %q", code, &stderr)
	}
}

func requireHeaderUsageError(t *testing.T, bin string, args []string) {
	t.Helper()
	var stderr bytes.Buffer
	cmd := testCommand(t, bin, args...)
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	checkExit(t, err, 2)
	if len(got) != 0 || !strings.HasPrefix(stderr.String(), "usage error: ") {
		t.Fatalf("%v: stdout %q, stderr %q", args, got, &stderr)
	}
}

type closedHeaderOutput struct{}

func (closedHeaderOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func checkHeaderText(t *testing.T, path, source string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := checkSource(options{source: path, cHeader: true}, []byte(source), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("check --c-header: exit %d, stderr %q", code, &stderr)
	}
	return stdout.String()
}

// 23.3, 27.6. Both modules use Data, but the duplicate declaration's
// parameter name comes from the first declaration.
// Results place File before Metadata and are the only reference to Ticket.
func TestCHeaderModuleOrder(t *testing.T) {
	linkDir(t)
	testFile(t, "shared.chi", `pub struct Data {
    cells: [2][3]NULL
    axis: Vec4
}

pub struct NULL {
    value: f64
}

struct Extra {
    point: Vec4
}

struct Metadata {
    size: i64
}

resource File

resource Ticket

extern "z_shared" fn again(other: ref Data)

extern "open_shared" fn open_file(extra: ref Extra) -> Option[File]

extern "open_ticket" fn open_ticket(metadata: ref Metadata) -> Option[Ticket]

extern "close_shared" fn close_file(file: move File)
`, 0600)
	const source = `import shared

struct NULL {
    vector: Vec3
}

struct Unused {
    value: f64
}

extern "z_shared" fn shared_data(first: ref shared.Data)

extern "a_main" fn main_data(data: ref NULL)

extern "switch" fn keyword()

fn main() {}
`
	const want = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct shared_NULL {
    double value;
};
struct Vec4 {
    float x;
    float y;
    float z;
    float w;
};
struct shared_Data {
    struct shared_NULL cells[2][3];
    struct Vec4 axis;
};
struct Vec3 {
    float x;
    float y;
    float z;
};
struct struct_NULL {
    struct Vec3 vector;
};
struct shared_Extra {
    struct Vec4 point;
};
struct shared_File;
struct shared_Metadata {
    int64_t size;
};
struct shared_Ticket;
void z_shared(const struct shared_Data *first);
void a_main(const struct struct_NULL *data);
void switch(void);
struct shared_File *open_shared(const struct shared_Extra *extra);
struct shared_Ticket *open_ticket(const struct shared_Metadata *metadata);
void close_shared(struct shared_File *file);
#endif
`
	if got := checkHeaderText(t, "main.chi", source); got != want {
		t.Fatalf("header:\n%s\nwant:\n%s", got, want)
	}
}

// 27.6. Array dimensions stay in source order for both pointer modes.
// A slice adds the length of the outer sequence and uses its original name.
func TestCHeaderNestedArrayModes(t *testing.T) {
	const source = `extern "send" fn send(long: ref [][3]f32, int: ref str)

extern "arrays" fn arrays(in_t: ref [2][3]u32, out: mut [4][5]f64, atomic_cell: ref [][6][7]i16, rows: mut [][8][9]u8, atomic: ref str, atomic_len: i64)

fn main() {}
`
	const want = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
void send(const float (*long_)[3], int64_t long_len_, const uint8_t *int_, int64_t int_len_);
void arrays(const uint32_t (*in_t_)[2][3], double (*out)[4][5], const int16_t (*atomic_cell__)[6][7], int64_t atomic_cell_len_, uint8_t (*rows)[8][9], int64_t rows_len_, const uint8_t *atomic, int64_t atomic_len_, int64_t atomic_len__);
#endif
`
	if got := checkHeaderText(t, "main.chi", source); got != want {
		t.Fatalf("header:\n%s\nwant:\n%s", got, want)
	}
}

// 27.1, 27.2, 27.5 and 27.6. Build both sides with the driver's regular C
// flags, then exercise all parameter modes and the resource result.
func TestCHeaderCInterop(t *testing.T) {
	linkDir(t)
	const source = `type Meters = distinct f32

type Flag = distinct bool

struct Cell {
    long: [2][3]Meters
    count_t: u64
}

struct Input {
    point: Vec2
    normal: Vec3
    tint: Vec4
    atomic_flag: Flag
    cell: Cell
}

resource NULL

extern "abi_values" fn values(a: i8, b: i16, c: i32, d: i64, e: u8, f: u16, g: u32, h: u64, i: f32, j: f64, k: bool) -> bool

extern "abi_mix" fn mix(input: ref Input, cell: mut Cell, count: ref i32, out: mut i32, tag: ref str, fixed: ref [2][3]f32, fixed_out: mut [2][3]f32, rows: ref [][2][3]f32, rows_out: mut [][2][3]f32)

extern "abi_open" fn open_file() -> Option[NULL]

extern "abi_get" fn get_file(file: ref NULL) -> i32

extern "abi_set" fn set_file(file: mut NULL, value: i32)

extern "abi_close" fn close_file(file: move NULL)

fn exercise() -> Option[i32] {
    var file = open_file()?
    defer close_file(move file)
    assert(get_file(file) == 12)
    set_file(mut file, 42)
    return Some(get_file(file))
}

fn main() {
    assert(values(-1, -2, -3, -4, 5, 6, 7, 8, 9.0, 10.0, true))
    var input: Input = zeroed()
    input.atomic_flag = Flag(true)
    input.cell.long[1][2] = Meters(3.0)
    var cell: Cell = zeroed()
    let count: i32 = 2
    var value: i32 = 0
    var fixed: [2][3]f32 = zeroed()
    fixed[1][2] = 4.0
    var fixed_out: [2][3]f32 = zeroed()
    var rows: [1][2][3]f32 = zeroed()
    rows[0][1][2] = 5.0
    var rows_out: [1][2][3]f32 = zeroed()
    mix(input, mut cell, count, mut value, "tag", fixed, mut fixed_out, rows, mut rows_out)
    assert(f32(cell.long[1][2]) == 6.0)
    assert(cell.count_t == 7)
    assert(value == 8)
    assert(fixed_out[1][2] == 9.0)
    assert(rows_out[0][1][2] == 10.0)
    match exercise() {
        Some(result) {
            print(result)
        }
        None {
            print("missing resource")
        }
    }
}
`
	const definitions = `#include "program.h"
#include <assert.h>

struct struct_NULL { int32_t value; };
static struct struct_NULL token = {12};

bool abi_values(int8_t a, int16_t b, int32_t c, int64_t d, uint8_t e,
                uint16_t f, uint32_t g, uint64_t h, float i, double j, bool k) {
    return a == -1 && b == -2 && c == -3 && d == -4 && e == 5 && f == 6 &&
           g == 7 && h == 8 && i == 9 && j == 10 && k;
}

void abi_mix(const struct Input *input, struct Cell *cell, const int32_t *count,
             int32_t *out, const uint8_t *tag, int64_t tag_len_,
             const float (*fixed)[2][3], float (*fixed_out)[2][3],
             const float (*rows)[2][3], int64_t rows_len_,
             float (*rows_out)[2][3], int64_t rows_out_len_) {
    assert(input->point.y == 0 && input->normal.z == 0 && input->tint.w == 0);
    assert(input->atomic_flag__ && input->cell.long_[1][2] == 3);
    assert(tag_len_ == 3 && tag[0] == 't' && tag[2] == 'g');
    assert(*count == 2 && (*fixed)[1][2] == 4);
    assert(rows_len_ == 1 && rows_out_len_ == 1 && rows[0][1][2] == 5);
    cell->long_[1][2] = 6;
    cell->count_t_ = 7;
    *out = 8;
    (*fixed_out)[1][2] = 9;
    rows_out[0][1][2] = 10;
}

struct struct_NULL *abi_open(void) { return &token; }
int32_t abi_get(const struct struct_NULL *file) { return file->value; }
void abi_set(struct struct_NULL *file, int32_t value) { file->value = value; }
void abi_close(struct struct_NULL *file) { assert(file == &token && file->value == 42); }
`
	testFile(t, "program.h", checkHeaderText(t, "program.chi", source), 0600)
	testFile(t, "externals.c", definitions, 0600)
	testFile(t, "program.chi", source, 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", "program.chi", "--link", "externals.c", "-o", "program"}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("build: exit %d, stderr %q", code, &stderr)
	}
	if got, err := testCommand(t, "./program").CombinedOutput(); err != nil || string(got) != "42\n" {
		t.Fatalf("run: %v, output %q", err, got)
	}
}
