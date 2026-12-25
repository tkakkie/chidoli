package interp

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestReplayExternParamKinds checks 27.1, 27.2 and 27.4 for every parameter
// kind allowed without resources: primitive without mode, ref T, mut T,
// ref []T, mut []T and ref str, including distinct types, Vec2/Vec3/Vec4,
// structs, arrays, temporaries and array literals.
func TestReplayExternParamKinds(t *testing.T) {
	t.Parallel()
	const src = `type Meters = distinct i32
type Flag = distinct bool

struct Pair {
    a: Meters
    b: Vec2
}

extern "c_prim" fn c_prim(n: i32, f: bool) -> i64
extern "c_ref_t" fn c_ref_t(p: ref Pair, fl: ref Flag) -> i32
extern "c_mut_t" fn c_mut_t(x: mut Meters)
extern "c_ref_slice" fn c_ref_slice(xs: ref []u16) -> u16
extern "c_mut_slice" fn c_mut_slice(xs: mut []i16)
extern "c_ref_str" fn c_ref_str(s: ref str) -> i64

fn main() {
    print(c_prim(-7, true))
    let p = Pair{a: Meters(3), b: Vec2{x: 1.0, y: -2.0}}
    print(c_ref_t(p, Flag(true)))
    // Temporary value passed to ref T (27.2).
    print(c_ref_t(Pair{a: Meters(3), b: Vec2{x: 1.0, y: -2.0}}, Flag(false)))
    var m = Meters(10)
    c_mut_t(mut m)
    print(i32(m))
    // Array literal passed to ref []T (27.2).
    print(c_ref_slice([1, 258]))
    var arr: [2]i16 = [5, -1]
    c_mut_slice(mut arr)
    print(arr[0])
    print(arr[1])
    let s = "hi\n"
    print(c_ref_str(s))
    print(c_ref_str("a"))
}
`
	// Pair{3, Vec2{1.0, -2.0}}:
	//   3       = 03000000
	//   1.0f32  = 0000803f
	//   -2.0f32 = 000000c0
	const pairHex = "x030000000000803f000000c0"
	body := strings.Join([]string{
		"call c_prim -7 true = 99",
		"call c_ref_t " + pairHex + " x01 = 11",
		"call c_ref_t " + pairHex + " x00 = 12",
		"call c_mut_t x0a000000 = x2a000000",
		"call c_ref_slice x01000201 = 259",
		"call c_mut_slice x0500ffff = xfeff0700",
		"call c_ref_str x68690a = 3",
		"call c_ref_str x61 = 1",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "99\n11\n12\n42\n259\n-2\n7\n3\n1\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestReplayExternMutOrderAndResult checks 27.4: after `=`, the result comes
// first (if any), followed by one word for each mut T and mut []T in parameter
// order, with no word for ref or value parameters.
func TestReplayExternMutOrderAndResult(t *testing.T) {
	t.Parallel()
	const src = `extern "mix" fn mix(k: i32, a: mut u8, r: ref str, b: mut [2]u16, c: ref u8, d: mut []u8) -> i32
extern "void_mut" fn void_mut(a: mut u8, b: mut u8)

fn main() {
    var a: u8 = 1
    var b: [2]u16 = [2, 3]
    var d: [2]u8 = [4, 5]
    let res = mix(9, mut a, "ok", mut b, 6, mut d)
    print(res)
    print(a)
    print(b[0])
    print(b[1])
    print(d[0])
    print(d[1])
    void_mut(mut a, mut d[0])
    print(a)
    print(d[0])
}
`
	body := strings.Join([]string{
		"call mix 9 x01 x6f6b x02000300 x06 x0405 = -12 x0a x10002000 x0b0c",
		"call void_mut x0a x0b = x63 x64",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "-12\n10\n16\n32\n11\n12\n99\n100\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestReplayExternPaddedStruct checks 27.4: struct bytes have no internal or
// trailing padding, for both single values and slices of structs.
func TestReplayExternPaddedStruct(t *testing.T) {
	t.Parallel()
	const src = `struct InnerPad {
    tag: u8
    n: u32
}

struct TrailPad {
    n: u32
    tag: u8
}

extern "swap_inner" fn swap_inner(x: mut InnerPad)
extern "swap_trail" fn swap_trail(xs: mut []TrailPad)

fn main() {
    var p = InnerPad{tag: 1, n: 0x01020304}
    swap_inner(mut p)
    print(p.tag)
    print(p.n)
    var ts: [2]TrailPad = [TrailPad{n: 10, tag: 2}, TrailPad{n: 20, tag: 3}]
    swap_trail(mut ts)
    print(ts[0].n)
    print(ts[0].tag)
    print(ts[1].n)
    print(ts[1].tag)
}
`
	// InnerPad: 1 + 4 = 5 bytes (not 8).
	// TrailPad[2]: 2 * (4 + 1) = 10 bytes (not 16).
	body := strings.Join([]string{
		"call swap_inner x0104030201 = x0905000000",
		"call swap_trail x0a000000021400000003 = x1e000000042800000005",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "9\n5\n30\n4\n40\n5\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestReplayExternNestedArrays checks 27.1 and 27.4 for nested arrays and
// slices of arrays of structs.
func TestReplayExternNestedArrays(t *testing.T) {
	t.Parallel()
	const src = `struct Cell {
    k: u8
    v: i16
}

extern "mat" fn mat(m: mut [2][2]u16)
extern "grid" fn grid(g: mut [][2]Cell)

fn main() {
    var m: [2][2]u16 = [[1, 2], [3, 4]]
    mat(mut m)
    print(m[0][0])
    print(m[0][1])
    print(m[1][0])
    print(m[1][1])
    var g: [2][2]Cell = [
        [Cell{k: 1, v: 10}, Cell{k: 2, v: 20}],
        [Cell{k: 3, v: 30}, Cell{k: 4, v: 40}],
    ]
    grid(mut g)
    print(g[0][1].k)
    print(g[0][1].v)
    print(g[1][0].k)
    print(g[1][0].v)
}
`
	body := strings.Join([]string{
		"call mat x0100020003000400 = x0a0014001e002800",
		"call grid x010a00021400031e00042800 = x053200063c00074600085000",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "10\n20\n30\n40\n6\n60\n7\n70\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestReplayExternPlaces checks 27.2 and 27.4 for writing into every kind of
// mutable place: struct field, array element, arena slice, list, pool rows and
// map values.
func TestReplayExternPlaces(t *testing.T) {
	t.Parallel()
	const src = `struct Box {
    v: i32
}

extern "inc_one" fn inc_one(x: mut i32)
extern "fill_u8" fn fill_u8(s: mut []u8)
extern "fill_i32" fn fill_i32(s: mut []i32)

fn main() {
    var b = Box{v: 1}
    inc_one(mut b.v)
    print(b.v)

    var a: [2]i32 = [10, 20]
    inc_one(mut a[1])
    print(a[0])
    print(a[1])

    arena mem(4096) {
        var sl: []u8 = alloc_zeroed(mut mem, 2)
        fill_u8(mut sl)
        print(sl[0])
        print(sl[1])

        var ls: List[u8] = alloc_list(mut mem, 4)
        append(mut ls, 7)
        append(mut ls, 8)
        fill_u8(mut ls)
        print(ls[0])
        print(ls[1])

        var pl: Pool[i32] = alloc_pool(mut mem, 4)
        let h = insert(mut pl, 5)
        fill_i32(mut pl.rows)
        print(pl.rows[0])
        let got = get(pl, h)
        match got {
            Some(v) {
                print(v)
            }
            None {
                print(-1)
            }
        }

        var mp: Map[i32, i32] = alloc_map(mut mem, 4)
        put(mut mp, 1, 100)
        fill_i32(mut mp.values)
        print(mp.values[0])
    }
}
`
	body := strings.Join([]string{
		"call inc_one x01000000 = x02000000",
		"call inc_one x14000000 = x15000000",
		"call fill_u8 x0000 = x0a0b",
		"call fill_u8 x0708 = x0c0d",
		"call fill_i32 x05000000 = x06000000",
		"call fill_i32 x64000000 = xc8000000",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "2\n10\n21\n10\n11\n12\n13\n6\n6\n200\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestReplayExternEmptySlices checks 27.4: slices and strings of length 0 are
// recorded as `x` alone, both as arguments and as written mut values.
func TestReplayExternEmptySlices(t *testing.T) {
	t.Parallel()
	const src = `extern "empty_str" fn empty_str(s: ref str) -> i32
extern "empty_ref" fn empty_ref(s: ref []u8) -> i32
extern "empty_mut" fn empty_mut(s: mut []i32) -> i32

fn main() {
    print(empty_str(""))
    arena mem(1024) {
        var sl: []u8 = alloc_zeroed(mut mem, 0)
        print(empty_ref(sl))
        var ls: List[i32] = alloc_list(mut mem, 4)
        print(empty_mut(mut ls))
        var pl: Pool[i32] = alloc_pool(mut mem, 4)
        print(empty_mut(mut pl.rows))
    }
}
`
	body := strings.Join([]string{
		"call empty_str x = 1",
		"call empty_ref x = 2",
		"call empty_mut x = 3 x",
		"call empty_mut x = 4 x",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "1\n2\n3\n4\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestReplayExternNaN checks 27.4: every NaN in an f32 is `0000c07f` and in an
// f64 is `000000000000f87f`, in arguments and in written values; any other NaN
// bit pattern stops with R0601. Also checks -0.0 vs 0.0.
func TestReplayExternNaN(t *testing.T) {
	t.Parallel()
	const src = `extern "nan32" fn nan32(x: mut f32)
extern "nan64" fn nan64(x: mut f64)

fn main() {
    var a: f32 = -(0.0 / 0.0)
    nan32(mut a)
    print(a)
    var b: f64 = -(0.0 / 0.0)
    nan64(mut b)
    print(b)
    var z: f32 = -0.0
    nan32(mut z)
    print(z)
}
`
	// Canonical NaNs accepted in both argument (even though a, b are -NaN) and written value.
	okBody := strings.Join([]string{
		"call nan32 x0000c07f = x0000c07f",
		"call nan64 x000000000000f87f = x000000000000f87f",
		"call nan32 x00000080 = x00000000",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, okBody))
	if out != "nan\nnan\n0\n" || stop != nil {
		t.Fatalf("canonical NaN: output %q, stop %q, want \"nan\\nnan\\n0\\n\", nil", out, place(stop))
	}

	// Non-canonical NaN bit patterns and -0.0 vs +0.0 mismatch must stop with R0601.
	badCases := []replayCase{
		{
			name: "f32 arg non-canonical -NaN",
			src:  src,
			body: "call nan32 x0000c0ff = x0000c07f\n",
			stop: "R0601 6:5",
		},
		{
			name: "f32 written non-canonical -NaN",
			src:  src,
			body: "call nan32 x0000c07f = x0000c0ff\n",
			stop: "R0601 6:5",
		},
		{
			name: "f32 written payload NaN",
			src:  src,
			body: "call nan32 x0000c07f = x0100c07f\n",
			stop: "R0601 6:5",
		},
		{
			name: "f32 written signaling NaN",
			src:  src,
			body: "call nan32 x0000c07f = x0100807f\n",
			stop: "R0601 6:5",
		},
		{
			name: "f64 written non-canonical -NaN",
			src:  src,
			body: "call nan32 x0000c07f = x0000c07f\ncall nan64 x000000000000f87f = x000000000000f8ff\n",
			out:  "nan\n",
			stop: "R0601 9:5",
		},
		{
			name: "f64 written payload NaN",
			src:  src,
			body: "call nan32 x0000c07f = x0000c07f\ncall nan64 x000000000000f87f = x010000000000f87f\n",
			out:  "nan\n",
			stop: "R0601 9:5",
		},
		{
			name: "f32 -0.0 does not match +0.0",
			src:  src,
			body: "call nan32 x0000c07f = x0000c07f\ncall nan64 x000000000000f87f = x000000000000f87f\ncall nan32 x00000000 = x00000000\n",
			out:  "nan\nnan\n",
			stop: "R0601 12:5",
		},
	}
	runReplayCases(t, badCases)
}

// TestReplayExternMismatchWritesNothing checks 18.4 and 27.4: every way a line
// can fail to fit stops with R0601 and writes NOTHING to any mut argument
// (including an earlier mut argument whose own word was valid).
func TestReplayExternMismatchWritesNothing(t *testing.T) {
	t.Parallel()
	ext := &ExternDecl{
		CName: "f",
		Name:  "f",
		Params: []Param{
			{Name: "a", Mode: ModeMut},
			{Name: "b", Mode: ModeMut},
			{Name: "s", Mode: ModeMut},
		},
		ParamTypes: []*Type{TypeU8, TypeF32, NewSliceType(TypeU8)},
		ReturnType: TypeU8,
	}
	// Initial values: a=0x11, b=1.0f32 (0000803f), s=[0x22, 0x33].
	// Valid prefix: "call f x11 x0000803f x2233 ="
	const pfx = "call f x11 x0000803f x2233 ="
	cases := []struct {
		name string
		line string
	}{
		{"no line left", ""},
		{"wrong kind", "clock 1\n"},
		{"wrong name", "call g x11 x0000803f x2233 = 1 xaa x00000000 xbbcc\n"},
		{"wrong arg bytes", "call f x12 x0000803f x2233 = 1 xaa x00000000 xbbcc\n"},
		{"arg too short", "call f x x0000803f x2233 = 1 xaa x00000000 xbbcc\n"},
		{"arg too long", "call f x1100 x0000803f x2233 = 1 xaa x00000000 xbbcc\n"},
		{"missing result", pfx + "\n"},
		{"result out of range high", pfx + " 256 xaa x00000000 xbbcc\n"},
		{"result out of range neg", pfx + " -1 xaa x00000000 xbbcc\n"},
		{"result wrong form", pfx + " true xaa x00000000 xbbcc\n"},
		{"missing all mut words", pfx + " 1\n"},
		{"too few mut words", pfx + " 1 xaa x00000000\n"},
		{"too many mut words", pfx + " 1 xaa x00000000 xbbcc xdd\n"},
		{"mut word not x", pfx + " 1 170 x00000000 xbbcc\n"},
		{"first mut too short", pfx + " 1 x x00000000 xbbcc\n"},
		{"first mut too long", pfx + " 1 xaa00 x00000000 xbbcc\n"},
		{"second mut non-canonical NaN", pfx + " 1 xaa x0000c0ff xbbcc\n"},
		{"third mut too short", pfx + " 1 xaa x00000000 xbb\n"},
		{"third mut too long", pfx + " 1 xaa x00000000 xbbccdd\n"},
		{"incomplete line in last mut", pfx + " 1 xaa x00000000 xbb"},
		{"incomplete line missing LF", pfx + " 1 xaa x00000000 xbbcc"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aBuf := []byte{0x11}
			bBuf := make([]byte, 4)
			binary.LittleEndian.PutUint32(bBuf, math.Float32bits(1.0))
			sBuf := []byte{0x22, 0x33}
			aOrig := append([]byte(nil), aBuf...)
			bOrig := append([]byte(nil), bBuf...)
			sOrig := append([]byte(nil), sBuf...)

			slots := []localSlot{
				{mem: &memObj{buf: aBuf}, off: 0},
				{mem: &memObj{buf: bBuf}, off: 0},
				{ref: &sliceView{mem: &memObj{buf: sBuf}, off: 0, elemType: TypeU8, length: 2}},
			}
			rec, err := newRecord(strings.NewReader(testHead+tc.line), testHash, nil, DefaultRecordVersion)
			if err != nil {
				t.Fatal(err)
			}
			var gotStop *StopError
			func() {
				defer func() {
					if r := recover(); r != nil {
						if se, ok := r.(*StopError); ok {
							gotStop = se
							return
						}
						panic(r)
					}
				}()
				rec.call(Pos{Line: 1, Col: 1}, ext, nil, slots)
			}()
			if gotStop == nil || gotStop.Code != "R0601" {
				t.Fatalf("got stop %+v, want R0601", gotStop)
			}
			if !bytes.Equal(aBuf, aOrig) || !bytes.Equal(bBuf, bOrig) || !bytes.Equal(sBuf, sOrig) {
				t.Fatalf("mut argument was modified on R0601: a=%x b=%x s=%x", aBuf, bBuf, sBuf)
			}
		})
	}

	// 18.4, 27.4: an oversized mutable word (> recordBufSize, forcing the
	// unbuffered two-pass path) followed by a malformed, missing or extra word
	// or no LF, or malformed at its own end, must also write nothing. The first
	// line is right, and shows that the others fail only for what they change.
	// The check before the program starts (18.4) refuses a word with "zz"
	// earlier; here it tests the reader alone.
	const bigLen = recordBufSize // 16 KiB bytes -> 32 KiB hex > recordBufSize
	sSeed := make([]byte, bigLen)
	for i := range sSeed {
		sSeed[i] = byte(0x20 + (i % 200))
	}
	inHex := hex.EncodeToString(sSeed)
	outHex := strings.Repeat("cc", bigLen)
	extBig := &ExternDecl{
		CName: "f",
		Name:  "f",
		Params: []Param{
			{Name: "a", Mode: ModeMut},
			{Name: "b", Mode: ModeMut},
			{Name: "s", Mode: ModeMut},
			{Name: "tail", Mode: ModeMut},
		},
		ParamTypes: []*Type{TypeU8, TypeF32, NewSliceType(TypeU8), TypeU8},
		ReturnType: TypeU8,
	}
	bigPfx := "call f x11 x0000803f x" + inHex + " x44 = 1 xaa x00000000 "
	bigCases := []struct {
		name string
		line string
	}{
		{"oversized mut well formed", bigPfx + "x" + outHex + " xee\n"},
		{"oversized mut then final mut too short", bigPfx + "x" + outHex + " x\n"},
		{"oversized mut then final mut too long", bigPfx + "x" + outHex + " xeeff\n"},
		{"oversized mut then final mut wrong form", bigPfx + "x" + outHex + " 238\n"},
		{"oversized mut then missing final mut", bigPfx + "x" + outHex + "\n"},
		{"oversized mut then extra mut word", bigPfx + "x" + outHex + " xee xff\n"},
		{"oversized mut then missing LF", bigPfx + "x" + outHex + " xee"},
		{"oversized mut truncated at last byte", bigPfx + "x" + outHex[:len(outHex)-2] + " xee\n"},
		{"oversized mut invalid hex at last byte", bigPfx + "x" + outHex[:len(outHex)-2] + "zz xee\n"},
	}
	for _, tc := range bigCases {
		t.Run(tc.name, func(t *testing.T) {
			aBuf := []byte{0x11}
			bBuf := make([]byte, 4)
			binary.LittleEndian.PutUint32(bBuf, math.Float32bits(1.0))
			sBuf := append([]byte(nil), sSeed...)
			tailBuf := []byte{0x44}
			aOrig := append([]byte(nil), aBuf...)
			bOrig := append([]byte(nil), bBuf...)
			sOrig := append([]byte(nil), sBuf...)
			tailOrig := append([]byte(nil), tailBuf...)

			slots := []localSlot{
				{mem: &memObj{buf: aBuf}, off: 0},
				{mem: &memObj{buf: bBuf}, off: 0},
				{ref: &sliceView{mem: &memObj{buf: sBuf}, off: 0, elemType: TypeU8, length: bigLen}},
				{mem: &memObj{buf: tailBuf}, off: 0},
			}
			rec, err := newRecord(strings.NewReader(testHead+tc.line), testHash, nil, DefaultRecordVersion)
			if err != nil {
				t.Fatal(err)
			}
			gotStop := catchStop(func() {
				rec.call(Pos{Line: 1, Col: 1}, extBig, nil, slots)
			})
			if tc.name == "oversized mut well formed" {
				if gotStop != nil {
					t.Fatalf("got stop %+v, want none", gotStop)
				}
				if aBuf[0] != 0xaa || !bytes.Equal(bBuf, make([]byte, 4)) || !bytes.Equal(sBuf, bytes.Repeat([]byte{0xcc}, bigLen)) || tailBuf[0] != 0xee {
					t.Fatalf("mut arguments were not all written: a=%x b=%x tail=%x", aBuf, bBuf, tailBuf)
				}
				return
			}
			if gotStop == nil || gotStop.Code != "R0601" {
				t.Fatalf("got stop %+v, want R0601", gotStop)
			}
			if !bytes.Equal(aBuf, aOrig) || !bytes.Equal(bBuf, bOrig) || !bytes.Equal(sBuf, sOrig) || !bytes.Equal(tailBuf, tailOrig) {
				t.Fatalf("mut argument was modified on R0601: a=%x b=%x sSame=%v tail=%x",
					aBuf, bBuf, bytes.Equal(sBuf, sOrig), tailBuf)
			}
		})
	}
}

// TestReplayExternRefBoolInvalidByte checks 27.4: a ref bool argument only
// matches x00 or x01 in the record; x02 stops with R0601.
func TestReplayExternRefBoolInvalidByte(t *testing.T) {
	t.Parallel()
	const src = `extern "bf" fn bf(b: ref bool)

fn main() {
    bf(true)
}
`
	const srcFalse = `extern "bf" fn bf(b: ref bool)

fn main() {
    bf(false)
}
`
	runReplayCases(t, []replayCase{
		{
			name: "true with x02",
			src:  src,
			body: "call bf x02 =\n",
			stop: "R0601 4:5",
		},
		{
			name: "false with x02",
			src:  srcFalse,
			body: "call bf x02 =\n",
			stop: "R0601 4:5",
		},
	})
}

// TestReplayExternLongSliceMemory checks 27.4 and 12.6: replaying a call with
// a multi-megabyte mut slice does not hold the line or word in memory.
func TestReplayExternLongSliceMemory(t *testing.T) {
	const sliceBytes = 4 << 20 // 4 MiB slice -> 8 MiB per x-word, >16 MiB line
	const src = `extern "fill" fn fill(s: mut []u8) -> i64

fn main() {
    arena mem(8388608) {
        var s: []u8 = alloc_zeroed(mut mem, 4194304)
        let n = fill(mut s)
        print(n)
        print(s[0])
        print(s[4194303])
    }
}
`
	dir := t.TempDir()
	recPath := filepath.Join(dir, "big.rec")
	f, err := os.Create(recPath)
	if err != nil {
		t.Fatal(err)
	}
	head := fmt.Sprintf("chidoli-record v0.0.7\nprogram %x\ncall fill x", recordProgramHash([]byte(src)))
	if _, err := f.WriteString(head); err != nil {
		t.Fatal(err)
	}
	// Write 4 MiB of "00" (8 MiB of hex) in 64 KiB chunks.
	zeros := bytes.Repeat([]byte("00"), 32<<10)
	for written := 0; written < sliceBytes; written += 32 << 10 {
		if _, err := f.Write(zeros); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.WriteString(" = 4194304 x"); err != nil {
		t.Fatal(err)
	}
	// Write 4 MiB of "5a" except first byte "ab" and last byte "cd".
	chunk := bytes.Repeat([]byte("5a"), 32<<10)
	first := append([]byte(nil), chunk...)
	first[0], first[1] = 'a', 'b'
	last := append([]byte(nil), chunk...)
	last[len(last)-2], last[len(last)-1] = 'c', 'd'
	nChunks := sliceBytes / (32 << 10)
	for i := 0; i < nChunks; i++ {
		c := chunk
		if i == 0 {
			c = first
		} else if i == nChunks-1 {
			c = last
		}
		if _, err := f.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	cp := compileSrc(t, src)
	// Measure memory allocated by OpenRecord + replay Run.
	// The line is >16 MiB and each word is 8 MiB; streaming uses a fixed 16 KiB
	// buffer, so allocations during OpenRecord + Run (excluding the mmap'd
	// arena) must stay well below 2 MiB.
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	rec, err := OpenRecord(recPath, []byte(src))
	if err != nil {
		t.Fatalf("OpenRecord: %v", err)
	}
	defer rec.Close()
	var out strings.Builder
	stop := Run(cp, RunOptions{Replay: rec, WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})

	runtime.ReadMemStats(&after)
	if stop != nil || out.String() != "4194304\n171\n205\n" {
		t.Fatalf("output %q, stop %q, want \"4194304\\n171\\n205\\n\", nil", out.String(), place(stop))
	}
	allocDelta := after.TotalAlloc - before.TotalAlloc
	const maxAlloc = 2 << 20 // 2 MiB << 16 MiB line (and << 8 MiB word)
	if allocDelta > maxAlloc {
		t.Errorf("OpenRecord + replay allocated %d bytes for a 16 MiB line, want <= %d", allocDelta, maxAlloc)
	}
}

// TestReplayExternWithoutReplayStops checks 12.5 and 6.19: arguments of an
// external function are evaluated left to right before the call; without
// --replay it stops with IsExtern after evaluating them.
func TestReplayExternWithoutReplayStops(t *testing.T) {
	t.Parallel()
	const src = `extern "touch" fn touch(x: mut i32, y: ref i32)

fn pick() -> i32 {
    print(1)
    return 0
}

fn value() -> i32 {
    print(2)
    return 7
}

fn main() {
    var a: [1]i32 = [5]
    touch(mut a[pick()], value())
}
`
	var out strings.Builder
	stop := Run(compileSrc(t, src), RunOptions{WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})
	if out.String() != "1\n2\n" {
		t.Fatalf("output %q, want \"1\\n2\\n\"", out.String())
	}
	if stop == nil || !stop.IsExtern || stop.Pos != (Pos{Line: 15, Col: 5}) {
		t.Fatalf("got stop %+v, want IsExtern at 15:5", stop)
	}

	// With replay, arguments are also evaluated left to right before the call.
	outReplay, stopReplay := replaySrc(t, src, recordOf(src, "call touch x05000000 x07000000 = x09000000\n"))
	if outReplay != "1\n2\n" || stopReplay != nil {
		t.Fatalf("replay output %q, stop %q, want \"1\\n2\\n\", nil", outReplay, place(stopReplay))
	}
}

// TestReplayExternRuntimeBorrowConflict checks 8.7 and 27.2: overlapping mut+ref
// or mut+mut element borrows in an external call are caught before reading the
// record, while overlapping ref+ref borrows are allowed.
func TestReplayExternRuntimeBorrowConflict(t *testing.T) {
	t.Parallel()
	const srcMR = `extern "pair_mr" fn pair_mr(x: mut i32, y: ref i32)

fn main() {
    var a: [2]i32 = [10, 20]
    let i: i64 = 0
    let j: i64 = 0
    pair_mr(mut a[i], a[j])
}
`
	const srcMM = `extern "pair_mm" fn pair_mm(x: mut i32, y: mut i32)

fn main() {
    var a: [2]i32 = [10, 20]
    let i: i64 = 1
    let j: i64 = 1
    pair_mm(mut a[i], mut a[j])
}
`
	const srcRR = `extern "pair_rr" fn pair_rr(x: ref i32, y: ref i32) -> i32

fn main() {
    var a: [2]i32 = [10, 20]
    let i: i64 = 0
    let j: i64 = 0
    print(pair_rr(a[i], a[j]))
}
`
	// Empty record: conflict must be reported before the record is read (not R0601).
	for _, tc := range []struct {
		name    string
		src     string
		wantMsg string
	}{
		{"mut_and_ref", srcMR, "conflicting borrows in call to pair_mr"},
		{"two_mut", srcMM, "conflicting borrows in call to pair_mm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop := replaySrc(t, tc.src, recordOf(tc.src, ""))
			if stop == nil || !stop.IsInternal || stop.Msg != tc.wantMsg {
				t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, tc.wantMsg)
			}
		})
	}

	t.Run("two_ref_ok", func(t *testing.T) {
		t.Parallel()
		out, stop := replaySrc(t, srcRR, recordOf(srcRR, "call pair_rr x0a000000 x0a000000 = 20\n"))
		if out != "20\n" || stop != nil {
			t.Fatalf("output %q, stop %q, want \"20\\n\", nil", out, place(stop))
		}
	})
}

// TestReplayExternCheckArgMut checks 6.20 and 27.2: missing mut or unexpected
// mut on an external function argument is E4021.
func TestReplayExternCheckArgMut(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "missing_mut_on_mut_T",
			src: `extern "f" fn f(x: mut i32)

fn main() {
    var a: i32 = 1
    f(a)
}
`,
		},
		{
			name: "missing_mut_on_mut_slice",
			src: `extern "f" fn f(xs: mut []u8)

fn main() {
    var a: [2]u8 = [1, 2]
    f(a)
}
`,
		},
		{
			name: "unexpected_mut_on_ref_T",
			src: `extern "f" fn f(x: ref i32)

fn main() {
    var a: i32 = 1
    f(mut a)
}
`,
		},
		{
			name: "unexpected_mut_on_ref_slice",
			src: `extern "f" fn f(xs: ref []u8)

fn main() {
    var a: [2]u8 = [1, 2]
    f(mut a)
}
`,
		},
		{
			name: "unexpected_mut_on_value",
			src: `extern "f" fn f(x: i32)

fn main() {
    var a: i32 = 1
    f(mut a)
}
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			toks, err := Lex([]byte(tc.src))
			if err != nil {
				t.Fatalf("Lex failed: %v", err)
			}
			prog, err := Parse(toks)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			_, err = Check(prog)
			if err == nil || !strings.Contains(err.Error(), "E4021") {
				t.Fatalf("Check err = %v, want E4021", err)
			}
		})
	}
}

// TestReplayExternMutSliceArrayLitRejected checks 27.2: an array literal is
// allowed for ref []T alone, not for mut []T.
func TestReplayExternMutSliceArrayLitRejected(t *testing.T) {
	t.Parallel()
	const src = `extern "fill" fn fill(xs: mut []i32)

fn main() {
    fill(mut [1, 2])
}
`
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex failed: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	_, err = Check(prog)
	if err == nil || !strings.Contains(err.Error(), "E4001") {
		t.Fatalf("Check err = %v, want E4001", err)
	}
}

// TestReplayExternNestedCallArgs checks that an external call evaluated inside
// the arguments of an outer call (both user and external) after a mode argument
// leaves the outer call's arguments intact.
func TestReplayExternNestedCallArgs(t *testing.T) {
	t.Parallel()
	t.Run("user_outer", func(t *testing.T) {
		t.Parallel()
		const src = `extern "t" fn t(r: ref i32) -> i32

fn f(x: mut i32, y: i32) {
    x += y
}

fn main() {
    var a: i32 = 10
    let r: i32 = 99
    f(mut a, t(r))
    print(a)
    print(r)
}
`
		out, stop := replaySrc(t, src, recordOf(src, "call t x63000000 = 5\n"))
		if out != "15\n99\n" || stop != nil {
			t.Fatalf("output %q, stop %q, want \"15\\n99\\n\", nil", out, place(stop))
		}
	})
	t.Run("extern_outer", func(t *testing.T) {
		t.Parallel()
		const src = `extern "t" fn t(r: ref i32) -> i32
extern "g" fn g(x: mut i32, y: i32)

fn main() {
    var a: i32 = 10
    let r: i32 = 99
    g(mut a, t(r))
    print(a)
    print(r)
}
`
		body := "call t x63000000 = 7\ncall g x0a000000 7 = x2a000000\n"
		out, stop := replaySrc(t, src, recordOf(src, body))
		if out != "42\n99\n" || stop != nil {
			t.Fatalf("output %q, stop %q, want \"42\\n99\\n\", nil", out, place(stop))
		}
	})
}

// TestReplayExternFrameCost checks 11.3: an external function's ref and mut
// parameters each add 16 to the caller's static frame cost, and a place passed
// to one adds nothing else.
//
// Frame cost calculation by hand from 11.3 (budget = 67,108,864):
//
//	cost(main) = 256
//	           + 8 (literal argument to down)
//	           = 264.
//
//	cost(down) with N = 4,194,127:
//	  base:                     256
//	  param n: i64:               8
//	  local var a: [N]u8: 4,194,127
//	  expr zeroed():      4,194,127
//	  expr false (bool):          1
//	  call touch_*(a):           16  (mode arg = 16; place a adds 0)
//	  expr n > 0:                17  (n:8 + 0:8 + (>):1)
//	  call down(n - 1):          24  (n:8 + 1:8 + (-):8)
//	  total cost(down)  = 8,388,576.
//
//	7 calls (down(6)): 264 + 7 * 8,388,576 = 58,720,296 <= 67,108,864 (fits).
//	8 calls (down(7)): 264 + 8 * 8,388,576 = 67,108,872 >  67,108,864 (R0401).
//
// If callArgMode returned argValue for extern ref/mut, touch_*(a) would add
// sizeof(a) = 4,194,127 instead of 16, making cost(down) = 12,582,687 and
// causing down(6) (88,079,073 > 67,108,864) to stop with R0401.
// If the +16 were omitted, 8 calls would be 67,108,744 <= 67,108,864 and
// down(7) would not stop.
func TestReplayExternFrameCost(t *testing.T) {
	t.Parallel()
	const tmpl = `extern "touch" fn touch(x: %s [4194127]u8)

fn down(n: i64) {
    var a: [4194127]u8 = zeroed()
    if false {
        touch(%sa)
    }
    if n > 0 {
        down(n - 1)
    }
}

fn main() {
    down(%d)
}
`
	for _, mode := range []struct {
		name    string
		param   string
		argPref string
	}{
		{"ref", "ref", ""},
		{"mut", "mut", "mut "},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			srcOK := fmt.Sprintf(tmpl, mode.param, mode.argPref, 6)
			if stop := Run(compileSrc(t, srcOK), RunOptions{}); stop != nil {
				t.Fatalf("down(6) stopped with %s, want nil", place(stop))
			}
			srcStop := fmt.Sprintf(tmpl, mode.param, mode.argPref, 7)
			if stop := Run(compileSrc(t, srcStop), RunOptions{}); place(stop) != "R0401 9:9" {
				t.Fatalf("down(7) stopped with %s, want R0401 9:9", place(stop))
			}
		})
	}
}

// TestReplayExternUnwrapSingleWrappers checks 27.4 for nested single-field
// structs, distinct types and arrays of length 1 around a struct with internal
// and trailing padding, as single values, arrays and slices.
func TestReplayExternUnwrapSingleWrappers(t *testing.T) {
	t.Parallel()
	const src = `type Tag = distinct u8
type Count = distinct u32

struct Padded {
    tag: Tag
    n: Count
    tail: u8
}

struct Wrap1 {
    inner: [1]Padded
}

struct Wrap2 {
    only: Wrap1
}

extern "one" fn one(x: mut [1]Wrap2)
extern "many" fn many(xs: mut []Wrap2)
extern "see" fn see(xs: ref []Wrap2) -> i32
extern "pair" fn pair(xs: mut [2]Wrap2)

fn main() {
    var w: [1]Wrap2 = [Wrap2{only: Wrap1{inner: [Padded{tag: Tag(1), n: Count(0x01020304), tail: 2}]}}]
    one(mut w)
    print(u8(w[0].only.inner[0].tag))
    print(u32(w[0].only.inner[0].n))
    print(w[0].only.inner[0].tail)

    var s: [2]Wrap2 = [
        Wrap2{only: Wrap1{inner: [Padded{tag: Tag(3), n: Count(10), tail: 4}]}},
        Wrap2{only: Wrap1{inner: [Padded{tag: Tag(5), n: Count(20), tail: 6}]}},
    ]
    print(see(s))
    many(mut s)
    print(u8(s[0].only.inner[0].tag))
    print(u32(s[0].only.inner[0].n))
    print(s[0].only.inner[0].tail)
    print(u8(s[1].only.inner[0].tag))
    print(u32(s[1].only.inner[0].n))
    print(s[1].only.inner[0].tail)

    pair(mut s)
    print(u8(s[0].only.inner[0].tag))
    print(u32(s[1].only.inner[0].n))
}
`
	// Padded has 1 + 4 + 1 = 6 recorded bytes (no internal or trailing padding).
	body := strings.Join([]string{
		"call one x010403020102 = x09050000000a",
		"call see x030a00000004051400000006 = 77",
		"call many x030a00000004051400000006 = x0b1e0000000c0d280000000e",
		"call pair x0b1e0000000c0d280000000e = x153200000016173c00000018",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "9\n5\n10\n77\n11\n30\n12\n13\n40\n14\n21\n60\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

type countingReadSeeker struct {
	rs    io.ReadSeeker
	seeks int
}

func (c *countingReadSeeker) Read(p []byte) (int, error) {
	return c.rs.Read(p)
}

func (c *countingReadSeeker) Seek(offset int64, whence int) (int64, error) {
	c.seeks++
	return c.rs.Seek(offset, whence)
}

// TestReplayExternBufferedMutNoSeek checks that a call with mut words whose
// rest of line is already buffered does not seek, while a line longer than
// recordBufSize falls back to seeking.
func TestReplayExternBufferedMutNoSeek(t *testing.T) {
	t.Parallel()
	ext := &ExternDecl{
		CName:      "f",
		Name:       "f",
		Params:     []Param{{Name: "s", Mode: ModeMut}},
		ParamTypes: []*Type{NewSliceType(TypeU8)},
	}

	t.Run("buffered_no_seek", func(t *testing.T) {
		t.Parallel()
		crs := &countingReadSeeker{rs: strings.NewReader(testHead + "call f x0102 = x0a0b\n")}
		rec, err := newRecord(crs, testHash, nil, DefaultRecordVersion)
		if err != nil {
			t.Fatal(err)
		}
		buf := []byte{0x01, 0x02}
		slots := []localSlot{{ref: &sliceView{mem: &memObj{buf: buf}, off: 0, elemType: TypeU8, length: 2}}}
		rec.call(Pos{Line: 1, Col: 1}, ext, nil, slots)
		if crs.seeks != 0 {
			t.Fatalf("seeks = %d, want 0 for buffered line", crs.seeks)
		}
		if !bytes.Equal(buf, []byte{0x0a, 0x0b}) {
			t.Fatalf("buf = %x, want 0a0b", buf)
		}
	})

	t.Run("long_line_seeks", func(t *testing.T) {
		t.Parallel()
		const n = recordBufSize // 16 KiB bytes -> 32 KiB hex > recordBufSize
		inHex := strings.Repeat("01", n)
		outHex := strings.Repeat("02", n)
		crs := &countingReadSeeker{rs: strings.NewReader(testHead + "call f x" + inHex + " = x" + outHex + "\n")}
		rec, err := newRecord(crs, testHash, nil, DefaultRecordVersion)
		if err != nil {
			t.Fatal(err)
		}
		buf := bytes.Repeat([]byte{0x01}, n)
		slots := []localSlot{{ref: &sliceView{mem: &memObj{buf: buf}, off: 0, elemType: TypeU8, length: n}}}
		rec.call(Pos{Line: 1, Col: 1}, ext, nil, slots)
		if crs.seeks == 0 {
			t.Fatalf("seeks = 0, want > 0 for line longer than recordBufSize")
		}
		if buf[0] != 0x02 || buf[n-1] != 0x02 {
			t.Fatalf("buf endpoints = %02x..%02x, want 02..02", buf[0], buf[n-1])
		}
	})
}

// TestReplayExternNestedF32Array checks 27.4 for a nested [3][2]f32 array
// with distinct values in every element.
func TestReplayExternNestedF32Array(t *testing.T) {
	t.Parallel()
	const src = `extern "mat32" fn mat32(m: mut [3][2]f32)

fn main() {
    var m: [3][2]f32 = [[1.0, -2.0], [3.5, -4.25], [0.5, 6.0]]
    mat32(mut m)
    print(m[0][0])
    print(m[0][1])
    print(m[1][0])
    print(m[1][1])
    print(m[2][0])
    print(m[2][1])
}
`
	f32Hex := func(vals ...float32) string {
		var b strings.Builder
		var buf [4]byte
		for _, v := range vals {
			binary.LittleEndian.PutUint32(buf[:], math.Float32bits(v))
			b.WriteString(hex.EncodeToString(buf[:]))
		}
		return b.String()
	}
	inHex := f32Hex(1.0, -2.0, 3.5, -4.25, 0.5, 6.0)
	outHex := f32Hex(10.0, -20.0, 30.5, -40.25, 50.5, 60.0)
	out, stop := replaySrc(t, src, recordOf(src, "call mat32 x"+inHex+" = x"+outHex+"\n"))
	want := "10\n-20\n30.5\n-40.25\n50.5\n60\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestUnwrapSingleChainBuilt checks that a 1,000-level chain mixing one-field
// structs and length-1 arrays stores the leaf type in singleInner at every
// level, including the middle and outermost types.
func TestUnwrapSingleChainBuilt(t *testing.T) {
	t.Parallel()
	leaf := TypeF32
	cur := NewDistinctType("Leaf", leaf)
	var mid *Type
	for i := 0; i < 1000; i++ {
		if i%2 == 0 {
			cur = ComputeStructLayout(fmt.Sprintf("Wrap%d", i+1), []StructField{
				{Name: "v", Type: cur},
			})
		} else {
			cur = NewArrayType(cur, 1)
		}
		if i == 499 {
			mid = cur
		}
	}
	if mid.singleInner != leaf || unwrapSingle(mid) != leaf {
		t.Fatalf("mid singleInner=%v unwrapSingle=%v, want %v", mid.singleInner, unwrapSingle(mid), leaf)
	}
	if cur.singleInner != leaf || unwrapSingle(cur) != leaf {
		t.Fatalf("outer singleInner=%v unwrapSingle=%v, want %v", cur.singleInner, unwrapSingle(cur), leaf)
	}
}

// TestUnwrapSingleChainFromSource checks that a 1,000-level chain mixing
// one-field structs, length-1 arrays, a distinct type and a generic one-field
// struct stores the leaf type in singleInner after checking from source text.
func TestUnwrapSingleChainFromSource(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("type Leaf = distinct f32\n\n")
	b.WriteString("struct Box[T] {\n    v: T\n}\n\n")
	// 500 one-field structs each holding a [1]... array = 1,000 wrapper levels
	// around Box[Leaf].
	b.WriteString("struct W0 {\n    v: [1]Box[Leaf]\n}\n\n")
	const structs = 500
	for i := 1; i < structs; i++ {
		fmt.Fprintf(&b, "struct W%d {\n    v: [1]W%d\n}\n\n", i, i-1)
	}
	b.WriteString("extern \"touch\" fn touch(x: mut W499)\n\nfn main() {\n}\n")

	cp := compileSrc(t, b.String())
	var mid, outer *Type
	for _, sd := range cp.Program.Structs {
		switch sd.Name {
		case "W249":
			mid = sd.Resolved
		case "W499":
			outer = sd.Resolved
		}
	}
	if mid == nil || outer == nil {
		t.Fatalf("missing resolved structs: mid=%v outer=%v", mid, outer)
	}
	for _, tc := range []struct {
		name string
		typ  *Type
	}{
		{"mid_struct", mid},
		{"mid_array", mid.Fields[0].Type},
		{"outer_struct", outer},
		{"outer_array", outer.Fields[0].Type},
	} {
		if tc.typ.singleInner != TypeF32 || unwrapSingle(tc.typ) != TypeF32 {
			t.Errorf("%s: singleInner=%v unwrapSingle=%v, want f32", tc.name, tc.typ.singleInner, unwrapSingle(tc.typ))
		}
	}
}

// TestReplayExternSkipsSingleLevels checks that a replay never looks at the
// levels inside a chain of single parts: their kind is made invalid here.
func TestReplayExternSkipsSingleLevels(t *testing.T) {
	t.Parallel()
	chain := TypeU8
	for range 3 {
		chain = ComputeStructLayout("W", []StructField{{Name: "v", Type: chain}})
		chain.Kind = TypeKind(99)
	}
	pair := ComputeStructLayout("Pair", []StructField{{Name: "a", Type: TypeU8}, {Name: "b", Type: chain}})
	for _, elem := range []*Type{chain, NewArrayType(chain, 2), pair} {
		buf := make([]byte, 2*elem.Size)
		slot := localSlot{ref: &sliceView{mem: &memObj{buf: buf}, elemType: elem, length: 2}}
		typ := NewSliceType(elem)
		in := strings.Repeat("00", len(buf))
		out := "01020304"[:2*len(buf)]
		rec := &Record{lines: bufio.NewReader(strings.NewReader("x" + in + "x" + out))}
		if !rec.matchSlotHex(typ, slot) || !rec.readSlotHex(typ, slot, true) {
			t.Fatalf("element of size %d: the record does not match", elem.Size)
		}
		if got := hex.EncodeToString(buf); got != out {
			t.Errorf("element of size %d: read %s, want %s", elem.Size, got, out)
		}
	}
}

// TestReplayExternWrongDigits checks 18.4 and 27.4 on the reader alone: each
// byte of a mut []u8 word after `=` must be two lower-case hexadecimal digits.
// Changing one byte in any of four ways (first digit wrong, second digit wrong,
// one wrong character for both digits, or one right digit for both digits)
// must stop with R0601 and write nothing to the argument, both at every byte of
// a short buffered word and at three bytes of a word longer than recordBufSize.
// The check before the run, which refuses most of these lines, is not used here.
func TestReplayExternWrongDigits(t *testing.T) {
	t.Parallel()
	ext := &ExternDecl{
		CName:      "f",
		Name:       "f",
		Params:     []Param{{Name: "s", Mode: ModeMut}},
		ParamTypes: []*Type{NewSliceType(TypeU8)},
	}
	badChars := []byte{'/', ':', '`', 'g', 'A', 'F', 'x', ' '}

	for _, tc := range []struct {
		name string
		n    int
		pos  []int
	}{
		{"short", 4, []int{0, 1, 2, 3}},
		{"long", recordBufSize, []int{0, recordBufSize / 2, recordBufSize - 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := make([]byte, tc.n)
			want := make([]byte, tc.n)
			for i := range in {
				in[i] = byte((i*13 + 0x11) & 0xff)
				want[i] = byte((i*37 + 0x5a) & 0xff)
			}
			inHex := hex.EncodeToString(in)
			wantHex := hex.EncodeToString(want)
			pfx := testHead + "call f x" + inHex + " = x"

			buf := make([]byte, tc.n)
			run := func(line string) *StopError {
				copy(buf, in)
				slots := []localSlot{{ref: &sliceView{mem: &memObj{buf: buf}, off: 0, elemType: TypeU8, length: int64(tc.n)}}}
				rec, err := newRecord(strings.NewReader(line), testHash, nil, DefaultRecordVersion)
				if err != nil {
					t.Fatal(err)
				}
				return catchStop(func() {
					rec.call(Pos{Line: 1, Col: 1}, ext, nil, slots)
				})
			}

			if stop := run(pfx + wantHex + "\n"); stop != nil {
				t.Fatalf("valid line stopped with %+v, want nil", stop)
			}
			if !bytes.Equal(buf, want) {
				t.Fatalf("valid line did not write every byte")
			}

			checkBad := func(pos int, way string, mutatedHex string) {
				stop := run(pfx + mutatedHex + "\n")
				if stop == nil || stop.Code != "R0601" {
					t.Fatalf("byte %d (%s): got stop %+v, want R0601", pos, way, stop)
				}
				if !bytes.Equal(buf, in) {
					t.Fatalf("byte %d (%s): mut argument was modified on R0601", pos, way)
				}
			}

			for _, pos := range tc.pos {
				off := 2 * pos
				hi := wantHex[off]
				lo := wantHex[off+1]
				before := wantHex[:off]
				after := wantHex[off+2:]
				for _, bad := range badChars {
					checkBad(pos, fmt.Sprintf("first digit %q", bad), before+string([]byte{bad, lo})+after)
					checkBad(pos, fmt.Sprintf("second digit %q", bad), before+string([]byte{hi, bad})+after)
					checkBad(pos, fmt.Sprintf("single wrong %q", bad), before+string([]byte{bad})+after)
				}
				checkBad(pos, fmt.Sprintf("single right %q", hi), before+string([]byte{hi})+after)
			}
		})
	}
}

// TestReplayExternSplitWord checks 18.4 and 27.4: a line whose mut word is
// split by a space passes the check before the run, since both parts are
// values, but stops with R0601 at the call, which has one word there. A space
// stands in place of a whole byte or of its first digit; in place of a second
// digit it leaves an odd number of digits, which the check refuses.
func TestReplayExternSplitWord(t *testing.T) {
	t.Parallel()
	const src = `extern "f" fn f(a: mut [2]u8)

fn main() {
    var a: [2]u8 = [1, 2]
    f(mut a)
    print(a[0])
    print(a[1])
}
`
	out, stop := replaySrc(t, src, recordOf(src, "call f x0102 = x0304\n"))
	if out != "3\n4\n" || stop != nil {
		t.Fatalf("valid line: output %q, stop %q, want \"3\\n4\\n\", nil", out, place(stop))
	}

	for _, words := range []string{"x 10", "x 304", "x03 4"} {
		out, stop := replaySrc(t, src, recordOf(src, "call f x0102 = "+words+"\n"))
		if out != "" || place(stop) != "R0601 5:5" {
			t.Errorf("%q: output %q, stop %q, want \"\", \"R0601 5:5\"", words, out, place(stop))
		}
	}
}
