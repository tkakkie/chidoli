package interp

import (
	"bytes"
	"crypto/sha256"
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
	head := fmt.Sprintf("chidoli-record v0.0.6\nprogram %x\ncall fill x", recordProgramHash(DefaultRecordVersion, []byte(src)))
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

// TestReplayV005Unchanged checks point 6 (18.2, 18.4): v0.0.5 records replay
// primitive calls and clock_ns() as before, and refuse v0.0.6 x-words and
// multiple values after `=`.
func TestReplayV005Unchanged(t *testing.T) {
	t.Parallel()
	const src = `extern "abs" fn absolute(x: i32) -> i32

fn main() {
    print(clock_ns())
    print(absolute(-3))
}
`
	sum := sha256.Sum256([]byte(src))
	head := fmt.Sprintf("chidoli-record v0.0.5\nprogram %s\n", hex.EncodeToString(sum[:]))
	path := filepath.Join(t.TempDir(), "v5.rec")
	if err := os.WriteFile(path, []byte(head+"clock 7\ncall abs -3 = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, err := OpenRecordVersion(path, []byte(src), "v0.0.5")
	if err != nil {
		t.Fatalf("OpenRecordVersion v0.0.5: %v", err)
	}
	defer rec.Close()
	var out strings.Builder
	stop := Run(compileSrc(t, src), RunOptions{Replay: rec, WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})
	if stop != nil || out.String() != "7\n3\n" {
		t.Fatalf("v0.0.5 replay: output %q, stop %q, want \"7\\n3\\n\", nil", out.String(), place(stop))
	}

	// v0.0.5 rejects x-words and multiple values after `=`.
	for _, bad := range []string{
		head + "call f x00 =\n",
		head + "call f = 1 2\n",
	} {
		if _, err := checkRecordVersion(strings.NewReader(bad), "v0.0.5"); err == nil {
			t.Errorf("v0.0.5 accepted %q", bad)
		}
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

func makeSingleFieldChain(leaf *Type, depth int) *Type {
	t := leaf
	for i := 0; i < depth; i++ {
		t = ComputeStructLayout(fmt.Sprintf("Wrap%d", i+1), []StructField{
			{Name: "v", Type: t},
		})
	}
	return t
}

// TestReplayExternDepthSteps checks 27.4 and 5.6: replaying a mut slice whose
// element type contains a deep chain of single-field structs (inside an array
// `[2]W` or a multi-field struct `T { a: u8, b: W }`) must not walk the chain
// per element. It counts visited type/plan steps rather than measuring time.
func TestReplayExternDepthSteps(t *testing.T) {
	t.Parallel()

	const n = 200
	shapes := []struct {
		name     string
		makeElem func(depth int) *Type
		inHex    string
		outHex   string
		wantByte byte
	}{
		{
			name: "array2_u8",
			makeElem: func(depth int) *Type {
				return NewArrayType(makeSingleFieldChain(TypeU8, depth), 2)
			},
			inHex:    "0000",
			outHex:   "0102",
			wantByte: 0x01,
		},
		{
			name: "struct2_u8",
			makeElem: func(depth int) *Type {
				return ComputeStructLayout("T", []StructField{
					{Name: "a", Type: TypeU8},
					{Name: "b", Type: makeSingleFieldChain(TypeU8, depth)},
				})
			},
			inHex:    "0000",
			outHex:   "0304",
			wantByte: 0x03,
		},
		{
			name: "array2_f32",
			makeElem: func(depth int) *Type {
				return NewArrayType(makeSingleFieldChain(TypeF32, depth), 2)
			},
			inHex:    "0000000000000000",
			outHex:   "0000803f00000040",
			wantByte: 0x3f,
		},
		{
			name: "struct2_f32",
			makeElem: func(depth int) *Type {
				return ComputeStructLayout("T", []StructField{
					{Name: "a", Type: TypeU8},
					{Name: "b", Type: makeSingleFieldChain(TypeF32, depth)},
				})
			},
			inHex:    "0000000000",
			outHex:   "050000803f",
			wantByte: 0x05,
		},
	}

	for _, sh := range shapes {
		t.Run(sh.name, func(t *testing.T) {
			t.Parallel()
			runDepth := func(depth int) (firstSteps, secondSteps int64) {
				elem := sh.makeElem(depth)
				ext := &ExternDecl{
					CName:      "f",
					Name:       "f",
					Params:     []Param{{Name: "s", Mode: ModeMut}},
					ParamTypes: []*Type{NewSliceType(elem)},
				}
				inWord := strings.Repeat(sh.inHex, n)
				outWord := strings.Repeat(sh.outHex, n)
				line1 := "call f x" + inWord + " = x" + outWord + "\n"
				line2 := "call f x" + outWord + " = x" + inWord + "\n"
				buf := make([]byte, n*elem.Size)
				slots := []localSlot{{ref: &sliceView{
					mem:      &memObj{buf: buf},
					off:      0,
					elemType: elem,
					length:   n,
				}}}
				rec, err := newRecord(strings.NewReader(testHead+line1+line2), testHash, nil, DefaultRecordVersion)
				if err != nil {
					t.Fatal(err)
				}
				rec.call(Pos{Line: 1, Col: 1}, ext, nil, slots)
				firstSteps = rec.hexSteps
				if sh.name == "array2_f32" {
					if buf[3] != sh.wantByte {
						t.Fatalf("buf[3] = %02x, want %02x", buf[3], sh.wantByte)
					}
				} else if buf[0] != sh.wantByte {
					t.Fatalf("buf[0] = %02x, want %02x", buf[0], sh.wantByte)
				}
				rec.hexSteps = 0
				rec.call(Pos{Line: 2, Col: 1}, ext, nil, slots)
				secondSteps = rec.hexSteps
				return firstSteps, secondSteps
			}

			first1, second1 := runDepth(1)
			first1000, second1000 := runDepth(1000)

			// First call may visit the 1,000-level chain once while building a
			// plan, so total steps must stay O(depth + n), not O(depth * n).
			const maxFirst1000 = 1000 + 3*n*4 + 100
			if first1000 > maxFirst1000 {
				t.Errorf("first call at depth 1000 visited %d steps (depth 1: %d), want <= %d",
					first1000, first1, maxFirst1000)
			}
			// Once the plan is built, per-call steps must not grow with depth.
			if second1000 != second1 {
				t.Errorf("second call steps at depth 1000 = %d, at depth 1 = %d; want equal",
					second1000, second1)
			}
		})
	}
}

// TestReplayExternPlanDAGAndLargeArray checks that building a hex replay plan
// does not expand large arrays into per-element lists and does not become
// exponential on DAGs of structs that hold the same struct twice at each level
// (5.6, 27.4), and that plans crossing hexPlanInlineLimit replay accurately.
func TestReplayExternPlanDAGAndLargeArray(t *testing.T) {
	t.Parallel()

	t.Run("large_arrays", func(t *testing.T) {
		t.Parallel()
		rec := &Record{}
		u8Arr := NewArrayType(TypeU8, 16<<20) // 16 MiB
		pU8 := rec.hexPlan(u8Arr)
		if !pU8.isFullRaw(16 << 20) {
			t.Fatalf("[16MiB]u8 plan = %+v, want single full-raw op", pU8.ops)
		}
		if rec.hexSteps > 4 {
			t.Fatalf("[16MiB]u8 build steps = %d, want <= 4", rec.hexSteps)
		}

		rec.hexSteps = 0
		f32Arr := NewArrayType(TypeF32, 4<<20) // 16 MiB of f32
		pF32 := rec.hexPlan(f32Arr)
		if len(pF32.ops) != 1 || pF32.ops[0].kind != hexOpRepeat || pF32.ops[0].count != 4<<20 {
			t.Fatalf("[4M]f32 plan = %+v, want single repeat op", pF32.ops)
		}
		if rec.hexSteps > 4 {
			t.Fatalf("[4M]f32 build steps = %d, want <= 4", rec.hexSteps)
		}
	})

	t.Run("dag_no_exponential_blowup", func(t *testing.T) {
		t.Parallel()
		// Binary DAG of f32: S22 has 2^22 = 4,194,304 f32s (16 MiB).
		s := ComputeStructLayout("S0", []StructField{{Name: "x", Type: TypeF32}})
		for i := 1; i <= 22; i++ {
			s = ComputeStructLayout(fmt.Sprintf("S%d", i), []StructField{
				{Name: "a", Type: s},
				{Name: "b", Type: s},
			})
		}
		rec := &Record{}
		p := rec.hexPlan(s)
		if rec.hexSteps > 50 {
			t.Fatalf("S22 build steps = %d, want <= 50 (O(depth))", rec.hexSteps)
		}
		if len(p.ops) > 4 {
			t.Fatalf("S22 plan len = %d, want <= 4", len(p.ops))
		}

		// Binary DAG of u8: P24 has 2^24 = 16,777,216 u8s (16 MiB), coalesces to 1 raw op.
		u := ComputeStructLayout("P0", []StructField{{Name: "x", Type: TypeU8}})
		for i := 1; i <= 24; i++ {
			u = ComputeStructLayout(fmt.Sprintf("P%d", i), []StructField{
				{Name: "a", Type: u},
				{Name: "b", Type: u},
			})
		}
		rec.hexSteps = 0
		pu := rec.hexPlan(u)
		if rec.hexSteps > 50 {
			t.Fatalf("P24 build steps = %d, want <= 50 (O(depth))", rec.hexSteps)
		}
		if !pu.isFullRaw(16 << 20) {
			t.Fatalf("P24 plan = %+v, want single full-raw op", pu.ops)
		}
	})

	t.Run("dag_subplan_replay_and_padding", func(t *testing.T) {
		t.Parallel()
		// Q0 has internal padding (u8 at 0, f32 at 4, size 8, 5 recorded bytes).
		// Q5 has 32 Q0s (64 ops > hexPlanInlineLimit), exercising hexOpSub.
		q := ComputeStructLayout("Q0", []StructField{
			{Name: "tag", Type: TypeU8},
			{Name: "val", Type: TypeF32},
		})
		for i := 1; i <= 5; i++ {
			q = ComputeStructLayout(fmt.Sprintf("Q%d", i), []StructField{
				{Name: "a", Type: q},
				{Name: "b", Type: q},
			})
		}
		const count = 32
		inWord := strings.Repeat("010000803f", count)  // tag=1, val=1.0f32
		outWord := strings.Repeat("0200000040", count) // tag=2, val=2.0f32
		buf := make([]byte, q.Size)
		for i := 0; i < count; i++ {
			base := i * 8
			buf[base] = 1
			buf[base+1], buf[base+2], buf[base+3] = 0xee, 0xee, 0xee // padding must be ignored
			binary.LittleEndian.PutUint32(buf[base+4:base+8], math.Float32bits(1.0))
		}
		ext := &ExternDecl{
			CName:      "dag",
			Name:       "dag",
			Params:     []Param{{Name: "q", Mode: ModeMut}},
			ParamTypes: []*Type{q},
		}
		rec, err := newRecord(strings.NewReader(testHead+"call dag x"+inWord+" = x"+outWord+"\n"), testHash, nil, DefaultRecordVersion)
		if err != nil {
			t.Fatal(err)
		}
		rec.call(Pos{Line: 1, Col: 1}, ext, nil, []localSlot{{mem: &memObj{buf: buf}, off: 0}})
		for i := 0; i < count; i++ {
			base := i * 8
			if buf[base] != 2 {
				t.Fatalf("item %d tag = %d, want 2", i, buf[base])
			}
			if buf[base+1] != 0xee || buf[base+2] != 0xee || buf[base+3] != 0xee {
				t.Fatalf("item %d padding overwritten: %x", i, buf[base+1:base+4])
			}
			if got := binary.LittleEndian.Uint32(buf[base+4 : base+8]); got != math.Float32bits(2.0) {
				t.Fatalf("item %d val bits = %#x, want %#x", i, got, math.Float32bits(2.0))
			}
		}
	})
}
