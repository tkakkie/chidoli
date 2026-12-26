package interp

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestColumnArgDirectAliasingAndForwarding(t *testing.T) {
	t.Parallel()
	const src = `struct Dot {
    x: f32
    tag: u8
    vx: f32
}

fn bump_inner(xs: mut []f32, by: ref []f32) {
    for i in 0..xs.len {
        xs[i] += by[i]
    }
}

fn bump_outer(xs: mut []f32, by: ref []f32) {
    bump_inner(mut xs, by)
}

fn step_slice(ps: mut soa []Dot) {
    bump_outer(mut ps.x, ps.vx)
}

fn main() {
    var arr: soa [3]Dot = filled(Dot{x: 1.0, tag: 7, vx: 2.5})
    arr[1].x = 10.0
    arr[2].tag = 9
    bump_outer(mut arr.x, (arr.vx))
    print(arr[0].x)
    print(arr[1].x)
    print(arr[2].x)
    print(arr[0].tag)
    print(arr[2].tag)

    arena a(256) {
        var sl: soa []Dot = alloc_filled(mut a, 3, Dot{x: 2.0, tag: 4, vx: 0.5})
        sl[2].x = 20.0
        sl[1].tag = 8
        step_slice(mut sl)
        print(sl[0].x)
        print(sl[1].x)
        print(sl[2].x)
        print(sl[0].tag)
        print(sl[1].tag)
    }
}
`
	out, stop, _ := runCollect(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "3.5\n12.5\n3.5\n7\n9\n2.5\n2.5\n20.5\n4\n8\n"
	if out != want {
		t.Fatalf("output =\n%s\nwant:\n%s", out, want)
	}
}

func TestColumnArgNoCopy(t *testing.T) {
	const src = `struct Dot {
    x: f32
    vx: f32
}

fn touch(xs: mut []f32, by: ref []f32, i: i64) {
    xs[i] += by[i]
}

fn main() {
    var ps: soa [100000]Dot = zeroed()
    ps[0].vx = 1.0
    for k in 0..200 {
        touch(mut ps.x, ps.vx, 0)
    }
    assert(ps[0].x == 200.0)
}
`
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if stop := Run(cp, RunOptions{VirtualClock: true}); stop != nil {
		t.Fatalf("Run stopped: %+v", stop)
	}
	runtime.ReadMemStats(&after)

	// One 100,000-element column is 400 KiB; 200 calls copying both columns
	// would allocate ~160 MiB. Without copying, total allocation is only the
	// ~800 KiB array plus small Go slice headers.
	allocated := after.TotalAlloc - before.TotalAlloc
	const maxBytes = 8 * 1024 * 1024
	if allocated > maxBytes {
		t.Fatalf("column argument allocated %d bytes (limit %d); column may have been copied", allocated, maxBytes)
	}
}

func TestColumnArgBorrowExclusivity(t *testing.T) {
	t.Parallel()

	okCases := []struct {
		name string
		src  string
	}{
		{
			name: "disjoint_soa_array_cols",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref []f32) {
    a[0] += b[0]
}
fn main() {
    var ps: soa [2]Dot = filled(Dot{x: 1.0, vx: 2.0})
    f(mut ps.x, ps.vx)
    assert(ps[0].x == 3.0)
}`,
		},
		{
			name: "disjoint_soa_array_elem_other_field",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref f32) {
    a[0] += b
}
fn main() {
    var ps: soa [2]Dot = filled(Dot{x: 1.0, vx: 2.0})
    f(mut ps.x, ps[0].vx)
    assert(ps[0].x == 3.0)
}`,
		},
		{
			name: "disjoint_empty_soa_array_and_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref []f32) {
    assert(a.len == 0 and b.len == 0)
}
fn g(a: mut []f32, b: mut []f32) {
    assert(a.len == 0 and b.len == 0)
}
fn main() {
    var z: soa [0]Dot = zeroed()
    f(mut z.x, z.vx)
    g(mut z.x, mut z.vx)
    arena a(0) {
        var s: soa []Dot = alloc_zeroed(mut a, 0)
        var s2: soa []Dot = alloc_zeroed(mut a, 0)
        f(mut s.x, s.vx)
        g(mut s.x, mut s.vx)
        f(mut s.x, s2.x)
        g(mut s.x, mut s2.x)
    }
}`,
		},
		{
			name: "empty_soa_slice_borrow_release",
			src: `struct Dot {
    x: f32
    v: f32
}
fn look(ps: ref soa []Dot) {
    assert(ps.len == 0)
}
fn f(a: mut []f32, b: ref []f32) {
    assert(a.len == 0 and b.len == 0)
}
fn g(ps: mut soa []Dot) {
    assert(ps.len == 0)
}
fn main() {
    arena a(0) {
        var ps: soa []Dot = alloc_zeroed(mut a, 0)
        look(ps)
        f(mut ps.x, ps.v)
        g(mut ps)
        f(mut ps.x, ps.v)
    }
}`,
		},
		{
			// The borrow of qs.x is pending while that of ps.x ends, so what
			// the inner call leaves behind is looked at.
			name: "empty_soa_slice_inner_borrow_release",
			src: `struct Dot {
    x: f32
    v: f32
}
fn count(a: mut []f32) -> i64 {
    return a.len
}
fn outer(a: mut []f32, n: i64, ps: ref soa []Dot) {
    assert(a.len == 0 and n == 0 and ps.len == 0)
}
fn main() {
    arena a(0) {
        var ps: soa []Dot = alloc_zeroed(mut a, 0)
        var qs: soa []Dot = alloc_zeroed(mut a, 0)
        outer(mut qs.x, count(mut ps.x), ps)
    }
}`,
		},
	}
	for _, tc := range okCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, stop, _ := runCollect(t, tc.src); stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
		})
	}

	const conflictMsg = "conflicting borrows in call to f"
	const mutReadMsg = "read of place with pending mut borrow"
	conflictCases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "same_col_soa_array",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref []f32) {}
fn main() {
    var ps: soa [2]Dot = zeroed()
    f(mut ps.x, ps.x)
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "same_col_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref []f32) {}
fn main() {
    arena a(64) {
        var ps: soa []Dot = alloc_zeroed(mut a, 2)
        f(mut ps.x, ps.x)
    }
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "col_and_elem_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref f32) {}
fn main() {
    arena a(64) {
        var ps: soa []Dot = alloc_zeroed(mut a, 2)
        f(mut ps.x, ps[1].x)
    }
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "col_and_whole_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref soa []Dot) {}
fn main() {
    arena a(64) {
        var ps: soa []Dot = alloc_zeroed(mut a, 2)
        f(mut ps.x, ps)
    }
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "col_and_len_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: i64) {}
fn main() {
    arena a(64) {
        var ps: soa []Dot = alloc_zeroed(mut a, 2)
        f(mut ps.x, ps.len)
    }
}`,
			wantMsg: mutReadMsg,
		},
		{
			name: "same_col_empty_soa_array",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref []f32) {}
fn main() {
    var ps: soa [0]Dot = zeroed()
    f(mut ps.x, ps.x)
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "same_col_empty_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref []f32) {}
fn main() {
    arena a(0) {
        var ps: soa []Dot = alloc_zeroed(mut a, 0)
        f(mut ps.x, ps.x)
    }
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "col_and_whole_empty_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref soa []Dot) {}
fn main() {
    arena a(0) {
        var ps: soa []Dot = alloc_zeroed(mut a, 0)
        f(mut ps.vx, ps)
    }
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "whole_and_col_empty_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut soa []Dot, b: ref []f32) {}
fn main() {
    arena a(0) {
        var ps: soa []Dot = alloc_zeroed(mut a, 0)
        f(mut ps, ps.vx)
    }
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "col_and_len_empty_soa_slice",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: i64) {}
fn main() {
    arena a(0) {
        var ps: soa []Dot = alloc_zeroed(mut a, 0)
        f(mut ps.x, ps.len)
    }
}`,
			wantMsg: mutReadMsg,
		},
		{
			name: "col_and_same_field_elem",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref f32) {}
fn main() {
    var ps: soa [2]Dot = zeroed()
    f(mut ps.x, ps[1].x)
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "col_and_whole_soa_array",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, b: ref soa []Dot) {}
fn main() {
    var ps: soa [2]Dot = zeroed()
    f(mut ps.x, ps)
}`,
			wantMsg: conflictMsg,
		},
		{
			name: "col_and_soa_len",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, n: i64) {}
fn main() {
    var ps: soa [2]Dot = zeroed()
    f(mut ps.x, ps.len)
}`,
			wantMsg: mutReadMsg,
		},
		{
			name: "col_and_empty_soa_array_len",
			src: `struct Dot {
    x: f32
    vx: f32
}
fn f(a: mut []f32, n: i64) {}
fn main() {
    var ps: soa [0]Dot = zeroed()
    f(mut ps.x, ps.len)
}`,
			wantMsg: mutReadMsg,
		},
	}
	for _, tc := range conflictCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != tc.wantMsg {
				t.Fatalf("got stop = %+v, want internal stop %q", stop, tc.wantMsg)
			}
		})
	}
}

func TestColumnArgExternReplayAndStop(t *testing.T) {
	t.Parallel()
	const srcCode = `struct Dot {
    x: i32
    tag: u8
}

extern "c_scale" fn c_scale(xs: mut []i32, ref_tags: ref []u8) -> i64

fn main() {
    var arr: soa [2]Dot = filled(Dot{x: 3, tag: 9})
    arr[1].x = 4
    print(c_scale(mut arr.x, arr.tag))
    print(arr[0].x)
    print(arr[1].x)
    print(arr[0].tag)
    print(arr[1].tag)

    arena a(64) {
        var sl: soa []Dot = alloc_filled(mut a, 2, Dot{x: 5, tag: 2})
        print(c_scale(mut sl.x, sl.tag))
        print(sl[0].x)
        print(sl[1].x)
        print(sl[0].tag)
    }
}
`
	// Build a valid replay record for the two c_scale calls.
	var in1, mutated1, in2, mutated2 [8]byte
	binary.LittleEndian.PutUint32(in1[0:4], 3)
	binary.LittleEndian.PutUint32(in1[4:8], 4)
	binary.LittleEndian.PutUint32(mutated1[0:4], 30)
	binary.LittleEndian.PutUint32(mutated1[4:8], 40)
	binary.LittleEndian.PutUint32(in2[0:4], 5)
	binary.LittleEndian.PutUint32(in2[4:8], 5)
	binary.LittleEndian.PutUint32(mutated2[0:4], 50)
	binary.LittleEndian.PutUint32(mutated2[4:8], 60)

	body := strings.Join([]string{
		"call c_scale x" + hex.EncodeToString(in1[:]) + " x0909 = 70 x" + hex.EncodeToString(mutated1[:]),
		"call c_scale x" + hex.EncodeToString(in2[:]) + " x0202 = 110 x" + hex.EncodeToString(mutated2[:]),
		"",
	}, "\n")
	out, stop := replaySrc(t, srcCode, recordOf(srcCode, body))
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "70\n30\n40\n9\n9\n110\n50\n60\n2\n"
	if out != want {
		t.Fatalf("output =\n%s\nwant:\n%s", out, want)
	}

	// Without --replay, an out-of-bounds index in ps stops with R0201 before IsExtern.
	const oobSrc = `struct Dot {
    x: i32
}
extern "c_use" fn c_use(xs: ref []i32)
fn main() {
    var groups: [1]soa [0]Dot = zeroed()
    c_use(groups[2].x)
}
`
	_, oobStop, _ := runCollect(t, oobSrc)
	if oobStop == nil || oobStop.Code != "R0201" {
		t.Fatalf("got stop = %+v, want R0201", oobStop)
	}

	// Without --replay, a valid call stops with IsExtern after evaluating arguments.
	const extSrc = `struct Dot {
    x: i32
}
extern "c_use" fn c_use(xs: ref []i32)
fn pick() -> i64 {
    print(42)
    return 0
}
fn main() {
    var groups: [1]soa [2]Dot = zeroed()
    c_use(groups[pick()].x)
}
`
	extOut, extStop, _ := runCollect(t, extSrc)
	if extStop == nil || !extStop.IsExtern {
		t.Fatalf("got stop = %+v, want IsExtern", extStop)
	}
	if extOut != "42\n" {
		t.Fatalf("output = %q, want %q", extOut, "42\n")
	}
}

func TestColumnArgGenericsAndBuiltins(t *testing.T) {
	t.Parallel()
	const src = `struct Pair[A, B] {
    first: A
    second: B
}

struct Row {
    pair: [2]i32
    opt: Option[i32]
    ch: u8
}

fn set_pair[T](xs: mut [][2]T, v: T) {
    for i in 0..xs.len {
        xs[i][1] = copy(v)
    }
}

fn fill_opt[T](v: Option[T], xs: mut []Option[T]) {
    for i in 0..xs.len {
        xs[i] = copy(v)
    }
}

fn count_first[T](xs: ref []T) -> i64 {
    return xs.len
}

fn main() {
    var rows: soa [3]Row = filled(Row{pair: [1, 2], opt: None, ch: 65})
    rows[1].ch = 66
    rows[2].ch = 67
    set_pair(mut rows.pair, 9)
    print(rows[0].pair[1])
    print(rows[2].pair[1])

    fill_opt(Some(7), mut rows.opt)
    match rows[1].opt {
        Some(v) {
            print(v)
        }
        None {
            print(0)
        }
    }

    print(is_utf8(rows.ch))
    arena a(64) {
        let s: str = copy_string(mut a, rows.ch)
        print(s)
        var bad: soa []Row = alloc_filled(mut a, 1, Row{pair: [0, 0], opt: None, ch: 0xFF})
        print(is_utf8(bad.ch))
        var empty: soa []Row = alloc_zeroed(mut a, 0)
        print(is_utf8(empty.ch))
        let es: str = copy_string(mut a, empty.ch)
        print(es.len)
    }

    var pairs: soa [2]Pair[i32, [2]i16] = zeroed()
    print(count_first(pairs.first))
    set_pair(mut pairs.second, 5)
    print(pairs[1].second[1])
}
`
	out, stop, _ := runCollect(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "9\n9\n7\ntrue\nABC\nfalse\ntrue\n0\n2\n5\n"
	if out != want {
		t.Fatalf("output =\n%s\nwant:\n%s", out, want)
	}
}

func TestColumnArgInvalidUses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "as_value",
			src: `struct Dot {
    x: f32
}
fn main() {
    var ps: soa [2]Dot = zeroed()
    let v = ps.x
}`,
			wantErr: "E4005: column can only be passed as a slice argument at 6:13",
		},
		{
			name: "dot_len",
			src: `struct Dot {
    x: f32
}
fn main() {
    var ps: soa [2]Dot = zeroed()
    print(ps.x.len)
}`,
			wantErr: "E4005: column has no field \"len\" at 6:16",
		},
		{
			name: "index_column",
			src: `struct Dot {
    x: f32
}
fn main() {
    var ps: soa [2]Dot = zeroed()
    print(ps.x[0])
}`,
			wantErr: "E4005: cannot index column at 6:15",
		},
		{
			name: "nested_column",
			src: `struct Inner {
    x: f32
}
struct Outer {
    c: soa [2]Inner
}
fn f(xs: ref []f32) {}
fn main() {
    var ps: soa [2]Outer = zeroed()
    f(ps.c.x)
}`,
			wantErr: "E4005: column has no field \"x\" at 10:12",
		},
		{
			name: "non_place_base",
			src: `struct Dot {
    x: f32
}
fn make() -> soa [2]Dot { return zeroed() }
fn f(xs: ref []f32) {}
fn main() {
    f(make().x)
}`,
			wantErr: "E4005: column \"x\" requires a place at 7:14",
		},
		{
			name: "unknown_field",
			src: `struct Dot {
    x: f32
}
fn f(xs: ref []f32) {}
fn main() {
    var ps: soa [2]Dot = zeroed()
    f(ps.y)
}`,
			wantErr: "E4005: unknown field \"y\" at 7:10",
		},
		{
			name: "wrong_elem_type",
			src: `struct Dot {
    x: f32
}
fn f(xs: ref []i64) {}
fn main() {
    var ps: soa [2]Dot = zeroed()
    f(ps.x)
}`,
			wantErr: "E4001: column element type mismatch at 7:7",
		},
		{
			name: "for_soa_slice_param",
			src: `struct Dot {
    x: f32
}
fn f(xs: ref soa []Dot) {}
fn main() {
    var ps: soa [2]Dot = zeroed()
    f(ps.x)
}`,
			wantErr: "E4005: column can only be passed as a slice argument at 7:7",
		},
		{
			name: "assign_rhs",
			src: `struct Dot {
    x: f32
}
fn main() {
    var ps: soa [2]Dot = zeroed()
    var v: f32 = 0.0
    v = ps.x
}`,
			wantErr: "E4005: column can only be passed as a slice argument at 7:9",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			toks, err := Lex([]byte(tc.src))
			if err != nil {
				t.Fatalf("Lex: %v", err)
			}
			prog, err := Parse(toks)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = Check(prog)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("%s: Check error = %v, want substring %q", tc.name, err, tc.wantErr)
			}
		})
	}
}

func TestNoallocValid(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	libSrc := `// @noalloc before pub fn and pub extern with comments and blank lines
@noalloc // comment on same line

// comment line between mark and declaration
pub fn add_one(n: i64) -> i64 {
    let noalloc: i64 = 1
    return n + noalloc
}

@noalloc
// another comment

pub extern "c_touch" fn c_touch(xs: mut []f32)
`
	mainSrc := `import lib

@noalloc // comment after mark
fn half(n: i64) -> i64 {
    return n / 2
}

@noalloc

// blank and comment lines before extern
extern "c_noop" fn c_noop()

@noalloc
fn main() {
    print(half(8))
    print(lib.add_one(4))
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.chi"), []byte(libSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(dir, "main.chi")
	if err := os.WriteFile(mainPath, []byte(mainSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	prog, err := LoadProgram(mainPath)
	if err != nil {
		t.Fatalf("LoadProgram: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	var out bytes.Buffer
	stop := Run(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out.String() != "4\n5\n" {
		t.Fatalf("output = %q, want %q", out.String(), "4\n5\n")
	}
}

func TestNoallocInvalid(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
	}{
		{name: "same_line_fn", src: "@noalloc fn f() {}\nfn main() {}\n"},
		{name: "double_mark", src: "@noalloc\n@noalloc\nfn main() {}\n"},
		{name: "before_struct", src: "@noalloc\nstruct Dot {\n    x: f32\n}\nfn main() {}\n"},
		{name: "before_pub_struct", src: "@noalloc\npub struct Dot {\n    x: f32\n}\nfn main() {}\n"},
		{name: "at_eof", src: "fn main() {}\n@noalloc"},
		{name: "pub_before_mark", src: "pub @noalloc\nfn main() {}\n"},
		{name: "space_after_at", src: "@ noalloc\nfn main() {}\n"},
		{name: "extra_ident_char", src: "@noallocs\nfn main() {}\n"},
		{name: "extra_underscore", src: "@noalloc_x\nfn main() {}\n"},
		{name: "extra_digit", src: "@noalloc9\nfn main() {}\n"},
		{name: "extra_capital", src: "@noallocS\nfn main() {}\n"},
		{name: "unknown_at", src: "@other\nfn main() {}\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			toks, err := Lex([]byte(tc.src))
			// What only begins like the mark is no token (2.10).
			if strings.HasPrefix(tc.name, "extra_") && err == nil {
				t.Fatalf("expected a lex error for %q", tc.src)
			}
			if err != nil {
				return
			}
			if _, err := Parse(toks); err == nil {
				t.Fatalf("expected lex/parse error for %s, got nil", tc.name)
			}
		})
	}
}

func BenchmarkSliceLoop1M(b *testing.B) {
	const src = `fn sum(xs: ref []i64) -> i64 {
    var total: i64 = 0
    for i in 0..xs.len {
        total += xs[i]
    }
    return total
}

fn main() {
    var a: [1000000]i64 = zeroed()
    a[0] = 1
    a[999999] = 2
    assert(sum(a) == 3)
}
`
	toks, err := Lex([]byte(src))
	if err != nil {
		b.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		b.Fatalf("Check: %v", err)
	}
	b.ResetTimer()
	for range b.N {
		if stop := Run(cp, RunOptions{VirtualClock: true}); stop != nil {
			b.Fatalf("Run stopped: %+v", stop)
		}
	}
}
