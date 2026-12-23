package interp

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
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

// TestReplayExternInvalidBoolByte checks 27.4: a bool byte other than 00 or 01
// in a written word stops with R0601 and writes nothing.
func TestReplayExternInvalidBoolByte(t *testing.T) {
	t.Parallel()
	ext := &ExternDecl{
		CName:      "bf",
		Name:       "bf",
		Params:     []Param{{Name: "b", Mode: ModeMut}},
		ParamTypes: []*Type{TypeBool},
	}
	buf := []byte{0x01}
	slots := []localSlot{{mem: &memObj{buf: buf}, off: 0}}
	rec, err := newRecord(strings.NewReader(testHead+"call bf x01 = x02\n"), testHash, nil, DefaultRecordVersion)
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
	if buf[0] != 0x01 {
		t.Fatalf("bool byte was modified to %02x on R0601", buf[0])
	}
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

// TestReplayExternWithoutReplayStops checks 12.5: without --replay, calling an
// external function with ref/mut parameters evaluates arguments first and stops
// with IsExtern.
func TestReplayExternWithoutReplayStops(t *testing.T) {
	t.Parallel()
	const src = `extern "touch" fn touch(x: mut i32, s: ref str)

fn side() -> i32 {
    print(1)
    return 0
}

fn main() {
    var a: [1]i32 = [5]
    touch(mut a[side()], "hi")
}
`
	var out strings.Builder
	stop := Run(compileSrc(t, src), RunOptions{WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})
	if out.String() != "1\n" {
		t.Fatalf("output %q, want \"1\\n\"", out.String())
	}
	if stop == nil || !stop.IsExtern || stop.Pos != (Pos{Line: 10, Col: 5}) {
		t.Fatalf("got stop %+v, want IsExtern at 10:5", stop)
	}
}
