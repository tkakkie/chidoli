package tests

import (
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests of the first part of 15.5 under "C functions (27)": values that go to C
// and come back (rules 15.7, 15.8, 14.16, 5.5, 18.4, 27.1-27.6). Every expected
// stdout and record body is worked out from the specification alone.

type cvalueCall struct {
	line   string
	place  string // line:column in main.chi for R0601
	before string // stdout printed before this call
}

type cvalueMisfit struct {
	name   string
	body   string // full record body (without the first two header lines)
	stdout string
	stop   string // e.g. "R0601 7:5"
	usage  bool   // refused before the build (exit 2, empty stdout) per 18.4/27.4
}

type cvalueProgram struct {
	name    string
	rule    string
	modules []programModule // modules[0] is main (name "")
	calls   []cvalueCall
	stdout  string
	misfits []cvalueMisfit
}

func (p *cvalueProgram) whole() string {
	var b strings.Builder
	for _, c := range p.calls {
		b.WriteString(c.line + "\n")
	}
	return b.String()
}

func (p *cvalueProgram) bodyRange(first, last int) string {
	var b strings.Builder
	for _, c := range p.calls[first:last] {
		b.WriteString(c.line + "\n")
	}
	return b.String()
}

func singleCValue(name, rule, source, stdout string, calls []cvalueCall, misfits ...cvalueMisfit) cvalueProgram {
	return cvalueProgram{
		name:    name,
		rule:    rule,
		modules: []programModule{{name: "", src: []byte(source)}},
		calls:   calls,
		stdout:  stdout,
		misfits: misfits,
	}
}

// Helpers to encode the bytes of a value as specified in 27.4 (little-endian,
// no padding, bool as 00/01, f32 NaN as 0000c07f, f64 NaN as 000000000000f87f).
func cvHex(bs ...byte) string {
	return "x" + hex.EncodeToString(bs)
}

func cvU8(v uint8) []byte  { return []byte{v} }
func cvI8(v int8) []byte   { return []byte{byte(v)} }
func cvBool(v bool) []byte { return cvU8(map[bool]uint8{false: 0, true: 1}[v]) }

func cvU16(v uint16) []byte {
	var b [2]byte
	binary.LittleEndian.PutUint16(b[:], v)
	return b[:]
}

func cvI16(v int16) []byte { return cvU16(uint16(v)) }

func cvU32(v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return b[:]
}

func cvI32(v int32) []byte { return cvU32(uint32(v)) }

func cvU64(v uint64) []byte {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	return b[:]
}

func cvI64(v int64) []byte { return cvU64(uint64(v)) }

func cvF32Bits(bits uint32) []byte {
	if math.IsNaN(float64(math.Float32frombits(bits))) {
		bits = 0x7fc00000
	}
	return cvU32(bits)
}

func cvF64Bits(bits uint64) []byte {
	if math.IsNaN(math.Float64frombits(bits)) {
		bits = 0x7ff8000000000000
	}
	return cvU64(bits)
}

func cvCat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func cvReplaceCall(calls []cvalueCall, i int, line string) string {
	var b strings.Builder
	for j, c := range calls {
		if j == i {
			b.WriteString(line + "\n")
		} else {
			b.WriteString(c.line + "\n")
		}
	}
	return b.String()
}

func cvaluePrograms() []cvalueProgram {
	var progs []cvalueProgram

	// 1. ref T and mut T for every integer type at its limits.
	{
		const src = `extern "cv_ref_mut_i8" fn rm_i8(r: ref i8, m: mut i8)

extern "cv_ref_mut_i16" fn rm_i16(r: ref i16, m: mut i16)

extern "cv_ref_mut_i32" fn rm_i32(r: ref i32, m: mut i32)

extern "cv_ref_mut_i64" fn rm_i64(r: ref i64, m: mut i64)

extern "cv_ref_mut_u8" fn rm_u8(r: ref u8, m: mut u8)

extern "cv_ref_mut_u16" fn rm_u16(r: ref u16, m: mut u16)

extern "cv_ref_mut_u32" fn rm_u32(r: ref u32, m: mut u32)

extern "cv_ref_mut_u64" fn rm_u64(r: ref u64, m: mut u64)

fn main() {
    let ri8: i8 = -128
    var mi8: i8 = 127
    rm_i8(ri8, mut mi8)
    print(mi8)
    let ri16: i16 = -32768
    var mi16: i16 = 32767
    rm_i16(ri16, mut mi16)
    print(mi16)
    let ri32: i32 = -2147483648
    var mi32: i32 = 2147483647
    rm_i32(ri32, mut mi32)
    print(mi32)
    let ri64: i64 = -9223372036854775808
    var mi64: i64 = 9223372036854775807
    rm_i64(ri64, mut mi64)
    print(mi64)
    let ru8: u8 = 0
    var mu8: u8 = 255
    rm_u8(ru8, mut mu8)
    print(mu8)
    let ru16: u16 = 0
    var mu16: u16 = 65535
    rm_u16(ru16, mut mu16)
    print(mu16)
    let ru32: u32 = 0
    var mu32: u32 = 4294967295
    rm_u32(ru32, mut mu32)
    print(mu32)
    let ru64: u64 = 0
    var mu64: u64 = 18446744073709551615
    rm_u64(ru64, mut mu64)
    print(mu64)
}
`
		calls := []cvalueCall{
			{"call cv_ref_mut_i8 " + cvHex(cvI8(-128)...) + " " + cvHex(cvI8(127)...) + " = " + cvHex(cvI8(-128)...), "20:5", ""},
			{"call cv_ref_mut_i16 " + cvHex(cvI16(-32768)...) + " " + cvHex(cvI16(32767)...) + " = " + cvHex(cvI16(-32768)...), "24:5", "-128\n"},
			{"call cv_ref_mut_i32 " + cvHex(cvI32(-2147483648)...) + " " + cvHex(cvI32(2147483647)...) + " = " + cvHex(cvI32(-2147483648)...), "28:5", "-128\n-32768\n"},
			{"call cv_ref_mut_i64 " + cvHex(cvI64(-9223372036854775808)...) + " " + cvHex(cvI64(9223372036854775807)...) + " = " + cvHex(cvI64(-9223372036854775808)...), "32:5", "-128\n-32768\n-2147483648\n"},
			{"call cv_ref_mut_u8 " + cvHex(cvU8(0)...) + " " + cvHex(cvU8(255)...) + " = " + cvHex(cvU8(0)...), "36:5", "-128\n-32768\n-2147483648\n-9223372036854775808\n"},
			{"call cv_ref_mut_u16 " + cvHex(cvU16(0)...) + " " + cvHex(cvU16(65535)...) + " = " + cvHex(cvU16(0)...), "40:5", "-128\n-32768\n-2147483648\n-9223372036854775808\n0\n"},
			{"call cv_ref_mut_u32 " + cvHex(cvU32(0)...) + " " + cvHex(cvU32(4294967295)...) + " = " + cvHex(cvU32(0)...), "44:5", "-128\n-32768\n-2147483648\n-9223372036854775808\n0\n0\n"},
			{"call cv_ref_mut_u64 " + cvHex(cvU64(0)...) + " " + cvHex(cvU64(18446744073709551615)...) + " = " + cvHex(cvU64(0)...), "48:5", "-128\n-32768\n-2147483648\n-9223372036854775808\n0\n0\n0\n"},
		}
		progs = append(progs, singleCValue("ref_mut_ints", "27.1, 27.2, 27.4", src,
			"-128\n-32768\n-2147483648\n-9223372036854775808\n0\n0\n0\n0\n", calls,
			cvalueMisfit{
				name:   "arg_bytes_changed",
				body:   cvReplaceCall(calls, 1, "call cv_ref_mut_i16 x0180 xff7f = x0080"),
				stdout: "-128\n",
				stop:   "R0601 24:5",
			},
			cvalueMisfit{
				name:   "mut_one_byte_too_few",
				body:   cvReplaceCall(calls, 1, "call cv_ref_mut_i16 x0080 xff7f = x00"),
				stdout: "-128\n",
				stop:   "R0601 24:5",
			},
			cvalueMisfit{
				name:   "mut_one_byte_too_many",
				body:   cvReplaceCall(calls, 1, "call cv_ref_mut_i16 x0080 xff7f = x008000"),
				stdout: "-128\n",
				stop:   "R0601 24:5",
			},
			cvalueMisfit{
				name:   "mut_word_missing",
				body:   cvReplaceCall(calls, 1, "call cv_ref_mut_i16 x0080 xff7f ="),
				stdout: "-128\n",
				stop:   "R0601 24:5",
			},
			cvalueMisfit{
				name:   "mut_word_extra",
				body:   cvReplaceCall(calls, 1, "call cv_ref_mut_i16 x0080 xff7f = x0080 x0080"),
				stdout: "-128\n",
				stop:   "R0601 24:5",
			},
			cvalueMisfit{
				name:   "upper_case_hex_digit",
				body:   cvReplaceCall(calls, 1, "call cv_ref_mut_i16 x0080 xFF7F = x0080"),
				stdout: "",
				usage:  true,
			},
		))
	}

	// 2. ref T and mut T for f32 and f64 at limits (0, -0, max, min subnormal, inf, -inf).
	{
		const src = `extern "cv_ref_mut_f32" fn rm_f32(r: ref f32, want_r: u32, m: mut f32, want_m: u32, out_m: u32)

extern "cv_ref_mut_f64" fn rm_f64(r: ref f64, want_r: u64, m: mut f64, want_m: u64, out_m: u64)

fn main() {
    let z32: f32 = 0.0
    var m32: f32 = -0.0
    rm_f32(z32, 0x00000000, mut m32, 0x80000000, 0x7f7fffff)
    print(m32)
    let r1 = m32
    rm_f32(r1, 0x7f7fffff, mut m32, 0x7f7fffff, 0x00000001)
    print(m32)
    let r2 = m32
    rm_f32(r2, 0x00000001, mut m32, 0x00000001, 0x7f800000)
    print(m32)
    let r3 = m32
    rm_f32(r3, 0x7f800000, mut m32, 0x7f800000, 0xff800000)
    print(m32)
    let z64: f64 = 0.0
    var m64: f64 = -0.0
    rm_f64(z64, 0x0000000000000000, mut m64, 0x8000000000000000, 0x7fefffffffffffff)
    print(m64)
    let r4 = m64
    rm_f64(r4, 0x7fefffffffffffff, mut m64, 0x7fefffffffffffff, 0x0000000000000001)
    print(m64)
    let r5 = m64
    rm_f64(r5, 0x0000000000000001, mut m64, 0x0000000000000001, 0x7ff0000000000000)
    print(m64)
    let r6 = m64
    rm_f64(r6, 0x7ff0000000000000, mut m64, 0x7ff0000000000000, 0xfff0000000000000)
    print(m64)
}
`
		calls := []cvalueCall{
			{"call cv_ref_mut_f32 x00000000 0 x00000080 2147483648 2139095039 = xffff7f7f", "8:5", ""},
			{"call cv_ref_mut_f32 xffff7f7f 2139095039 xffff7f7f 2139095039 1 = x01000000", "11:5", "3.40282347e+38\n"},
			{"call cv_ref_mut_f32 x01000000 1 x01000000 1 2139095040 = x0000807f", "14:5", "3.40282347e+38\n1.40129846e-45\n"},
			{"call cv_ref_mut_f32 x0000807f 2139095040 x0000807f 2139095040 4286578688 = x000080ff", "17:5", "3.40282347e+38\n1.40129846e-45\ninf\n"},
			{"call cv_ref_mut_f64 x0000000000000000 0 x0000000000000080 9223372036854775808 9218868437227405311 = xffffffffffffef7f", "21:5", "3.40282347e+38\n1.40129846e-45\ninf\n-inf\n"},
			{"call cv_ref_mut_f64 xffffffffffffef7f 9218868437227405311 xffffffffffffef7f 9218868437227405311 1 = x0100000000000000", "24:5", "3.40282347e+38\n1.40129846e-45\ninf\n-inf\n1.7976931348623157e+308\n"},
			{"call cv_ref_mut_f64 x0100000000000000 1 x0100000000000000 1 9218868437227405312 = x000000000000f07f", "27:5", "3.40282347e+38\n1.40129846e-45\ninf\n-inf\n1.7976931348623157e+308\n4.9406564584124654e-324\n"},
			{"call cv_ref_mut_f64 x000000000000f07f 9218868437227405312 x000000000000f07f 9218868437227405312 18442240474082181120 = x000000000000f0ff", "30:5", "3.40282347e+38\n1.40129846e-45\ninf\n-inf\n1.7976931348623157e+308\n4.9406564584124654e-324\ninf\n"},
		}
		progs = append(progs, singleCValue("ref_mut_floats", "27.1, 27.2, 27.4", src,
			"3.40282347e+38\n1.40129846e-45\ninf\n-inf\n1.7976931348623157e+308\n4.9406564584124654e-324\ninf\n-inf\n", calls))
	}

	// 3. ref bool.
	{
		const src = `extern "cv_ref_bool" fn rbool(a: ref bool, b: ref bool) -> i32

fn main() {
    let t = true
    let f = false
    print(rbool(t, f))
}
`
		calls := []cvalueCall{
			{"call cv_ref_bool x01 x00 = 1", "6:11", ""},
		}
		progs = append(progs, singleCValue("ref_bool", "27.1, 27.2, 27.4", src, "1\n", calls))
	}

	// 4. Distinct types and temporaries for ref.
	{
		const src = `type Meters = distinct f32

type Count = distinct i32

type Flag = distinct bool

struct Pair {
    a: i32
    b: i32
}

extern "cv_distinct" fn call_distinct(m: ref Meters, c: mut Count, f: ref Flag)

extern "cv_ref_temp" fn call_temp(x: ref i32, p: ref Pair) -> i32

fn main() {
    let m = Meters(2.5)
    var c = Count(7)
    let f = Flag(true)
    call_distinct(m, mut c, f)
    print(i32(c))
    let a: i32 = 10
    let b: i32 = 20
    print(call_temp(a + b, Pair{a: 3, b: 4}))
}
`
		calls := []cvalueCall{
			{"call cv_distinct " + cvHex(cvF32Bits(0x40200000)...) + " " + cvHex(cvI32(7)...) + " x01 = " + cvHex(cvI32(42)...), "20:5", ""},
			{"call cv_ref_temp " + cvHex(cvI32(30)...) + " " + cvHex(cvCat(cvI32(3), cvI32(4))...) + " = 37", "24:11", "42\n"},
		}
		progs = append(progs, singleCValue("distinct_and_temp", "27.1, 27.2, 27.4", src, "42\n37\n", calls))
	}

	// 5. ref []T and mut []T of numbers.
	{
		const src = `extern "cv_slice_nums" fn slice_nums(
    ri: ref []i32,
    mi: mut []i32,
    rf: ref []f32,
    mf: mut []f32,
)

fn main() {
    let ri: [2]i32 = [10, -20]
    var mi: [2]i32 = [1, 2]
    let rf: [2]f32 = [1.0, -2.0]
    var mf: [2]f32 = [0.5, -0.0]
    slice_nums(ri, mut mi, rf, mut mf)
    print(mi[0])
    print(mi[1])
    print(mf[0])
    print(mf[1])
}
`
		ri := cvHex(cvCat(cvI32(10), cvI32(-20))...)
		miIn := cvHex(cvCat(cvI32(1), cvI32(2))...)
		miOut := cvHex(cvCat(cvI32(-100), cvI32(200))...)
		rf := cvHex(cvCat(cvF32Bits(0x3f800000), cvF32Bits(0xc0000000))...)
		mfIn := cvHex(cvCat(cvF32Bits(0x3f000000), cvF32Bits(0x80000000))...)
		mfOut := cvHex(cvCat(cvF32Bits(0xbfc00000), cvF32Bits(0x40400000))...)
		calls := []cvalueCall{
			{"call cv_slice_nums " + ri + " " + miIn + " " + rf + " " + mfIn + " = " + miOut + " " + mfOut, "13:5", ""},
		}
		progs = append(progs, singleCValue("slices_numbers", "27.1, 27.2, 27.4", src, "-100\n200\n-1.5\n3\n", calls))
	}

	// 6. ref []T and mut []T of structs and arrays.
	{
		const src = `struct Pair {
    a: i32
    b: i32
}

extern "cv_slice_structs_arrays" fn slice_sa(
    rp: ref []Pair,
    mp: mut []Pair,
    ra: ref [][2]i16,
    ma: mut [][2]i16,
)

fn main() {
    let rp: [2]Pair = [Pair{a: 1, b: 2}, Pair{a: 3, b: 4}]
    var mp: [2]Pair = [Pair{a: 5, b: 6}, Pair{a: 7, b: 8}]
    let ra: [2][2]i16 = [[-1, 2], [-3, 4]]
    var ma: [2][2]i16 = [[10, 20], [30, 40]]
    slice_sa(rp, mut mp, ra, mut ma)
    print(mp[0].a)
    print(mp[1].b)
    print(ma[0][0])
    print(ma[1][1])
}
`
		rp := cvHex(cvCat(cvI32(1), cvI32(2), cvI32(3), cvI32(4))...)
		mpIn := cvHex(cvCat(cvI32(5), cvI32(6), cvI32(7), cvI32(8))...)
		mpOut := cvHex(cvCat(cvI32(9), cvI32(10), cvI32(11), cvI32(12))...)
		ra := cvHex(cvCat(cvI16(-1), cvI16(2), cvI16(-3), cvI16(4))...)
		maIn := cvHex(cvCat(cvI16(10), cvI16(20), cvI16(30), cvI16(40))...)
		maOut := cvHex(cvCat(cvI16(-10), cvI16(-20), cvI16(-30), cvI16(-40))...)
		calls := []cvalueCall{
			{"call cv_slice_structs_arrays " + rp + " " + mpIn + " " + ra + " " + maIn + " = " + mpOut + " " + maOut, "18:5", ""},
		}
		progs = append(progs, singleCValue("slices_structs_arrays", "27.1, 27.2, 27.4, 14.16", src, "9\n12\n-10\n-40\n", calls))
	}

	// 7. ref str.
	{
		const src = `extern "cv_ref_str" fn ref_str(s: ref str) -> i64

fn main() {
    print(ref_str("hi ±"))
}
`
		calls := []cvalueCall{
			{"call cv_ref_str x686920c2b1 = 5", "4:11", ""},
		}
		progs = append(progs, singleCValue("ref_str", "27.1, 27.2, 27.4", src, "5\n", calls))
	}

	// 8. Slices and strings of length 0.
	{
		const src = `struct Pair {
    a: i32
    b: i32
}

extern "cv_empty" fn empty(
    ri: ref []i32,
    mi: mut []i32,
    rp: ref []Pair,
    ra: ref [][2]i16,
    s: ref str,
)

fn main() {
    let ri: [0]i32 = []
    var mi: [0]i32 = []
    let rp: [0]Pair = []
    let ra: [0][2]i16 = []
    empty(ri, mut mi, rp, ra, "")
    print("ok")
}
`
		calls := []cvalueCall{
			{"call cv_empty x x x x x = x", "19:5", ""},
		}
		progs = append(progs, singleCValue("empty_slices_str", "27.2, 27.4", src, "ok\n", calls))
	}

	// 9. Struct with padding (tag: u8, n: u32), whose record has 5 bytes (5.5, 27.4).
	{
		const src = `struct Padded {
    tag: u8
    n: u32
}

extern "cv_padding" fn padding(r: ref Padded, m: mut Padded)

fn main() {
    let r = Padded{tag: 0xab, n: 0x12345678}
    var m = Padded{tag: 0x01, n: 0x02030405}
    padding(r, mut m)
    print(m.tag)
    print(m.n)
}
`
		rBytes := cvHex(cvCat(cvU8(0xab), cvU32(0x12345678))...)
		mIn := cvHex(cvCat(cvU8(0x01), cvU32(0x02030405))...)
		mOut := cvHex(cvCat(cvU8(0xcd), cvU32(0x89abcdef))...)
		calls := []cvalueCall{
			{"call cv_padding " + rBytes + " " + mIn + " = " + mOut, "11:5", ""},
		}
		progs = append(progs, singleCValue("struct_padding", "5.5, 27.2, 27.4, 27.5", src, "205\n2309737967\n", calls))
	}

	// 10. Structs in structs, arrays in structs, structs in arrays.
	{
		const src = `struct Inner {
    lo: u8
    hi: i16
}

struct Outer {
    first: Inner
    arr: [2]u16
    items: [2]Inner
}

extern "cv_nested" fn nested(r: ref Outer, m: mut Outer)

fn main() {
    let r = Outer{
        first: Inner{lo: 1, hi: -2},
        arr: [3, 4],
        items: [Inner{lo: 5, hi: -6}, Inner{lo: 7, hi: -8}],
    }
    var m: Outer = zeroed()
    nested(r, mut m)
    print(m.first.lo)
    print(m.first.hi)
    print(m.arr[0])
    print(m.items[1].hi)
}
`
		rBytes := cvHex(cvCat(
			cvU8(1), cvI16(-2),
			cvU16(3), cvU16(4),
			cvU8(5), cvI16(-6),
			cvU8(7), cvI16(-8),
		)...)
		mIn := cvHex(make([]byte, 13)...)
		mOut := cvHex(cvCat(
			cvU8(9), cvI16(-10),
			cvU16(11), cvU16(12),
			cvU8(13), cvI16(-14),
			cvU8(15), cvI16(-16),
		)...)
		calls := []cvalueCall{
			{"call cv_nested " + rBytes + " " + mIn + " = " + mOut, "21:5", ""},
		}
		progs = append(progs, singleCValue("nested_structs_arrays", "5.5, 14.16, 27.2, 27.4", src, "9\n-10\n11\n-16\n", calls))
	}

	// 11. Vec2, Vec3, Vec4.
	{
		const src = `extern "cv_vectors" fn vectors(
    r2: ref Vec2,
    m2: mut Vec2,
    r3: ref Vec3,
    m3: mut Vec3,
    r4: ref Vec4,
    m4: mut Vec4,
)

fn main() {
    let r2 = Vec2{x: 1.0, y: 2.0}
    var m2: Vec2 = zeroed()
    let r3 = Vec3{x: 1.0, y: 2.0, z: 3.0}
    var m3: Vec3 = zeroed()
    let r4 = Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}
    var m4: Vec4 = zeroed()
    vectors(r2, mut m2, r3, mut m3, r4, mut m4)
    print(m2.y)
    print(m3.z)
    print(m4.w)
}
`
		f := func(v float32) []byte { return cvF32Bits(math.Float32bits(v)) }
		r2 := cvHex(cvCat(f(1), f(2))...)
		m2In := cvHex(cvCat(f(0), f(0))...)
		m2Out := cvHex(cvCat(f(5), f(6))...)
		r3 := cvHex(cvCat(f(1), f(2), f(3))...)
		m3In := cvHex(cvCat(f(0), f(0), f(0))...)
		m3Out := cvHex(cvCat(f(7), f(8), f(9))...)
		r4 := cvHex(cvCat(f(1), f(2), f(3), f(4))...)
		m4In := cvHex(cvCat(f(0), f(0), f(0), f(0))...)
		m4Out := cvHex(cvCat(f(10), f(11), f(12), f(13))...)
		calls := []cvalueCall{
			{"call cv_vectors " + r2 + " " + m2In + " " + r3 + " " + m3In + " " + r4 + " " + m4In + " = " + m2Out + " " + m3Out + " " + m4Out, "17:5", ""},
		}
		progs = append(progs, singleCValue("vectors", "22.2, 27.1, 27.2, 27.4", src, "6\n9\n13\n", calls))
	}

	// 12. All 256 bit patterns of u8.
	{
		const src = `extern "cv_all_u8" fn all_u8(out: mut []u8)

fn main() {
    var buf: [256]u8 = zeroed()
    all_u8(mut buf)
    var sum: i64 = 0
    for i in 0..buf.len {
        sum += i64(buf[i])
    }
    print(sum)
    print(buf[0])
    print(buf[127])
    print(buf[128])
    print(buf[255])
}
`
		inBytes := make([]byte, 256)
		outBytes := make([]byte, 256)
		for i := range 256 {
			outBytes[i] = byte(i)
		}
		calls := []cvalueCall{
			{"call cv_all_u8 " + cvHex(inBytes...) + " = " + cvHex(outBytes...), "5:5", ""},
		}
		progs = append(progs, singleCValue("all_u8_patterns", "27.2, 27.3, 27.4", src, "32640\n0\n127\n128\n255\n", calls))
	}

	// 13. All 256 bit patterns of i8.
	{
		const src = `extern "cv_all_i8" fn all_i8(out: mut []i8)

fn main() {
    var buf: [256]i8 = zeroed()
    all_i8(mut buf)
    var sum: i64 = 0
    for i in 0..buf.len {
        sum += i64(buf[i])
    }
    print(sum)
    print(buf[0])
    print(buf[127])
    print(buf[128])
    print(buf[255])
}
`
		inBytes := make([]byte, 256)
		outBytes := make([]byte, 256)
		for i := range 256 {
			outBytes[i] = byte(i)
		}
		calls := []cvalueCall{
			{"call cv_all_i8 " + cvHex(inBytes...) + " = " + cvHex(outBytes...), "5:5", ""},
		}
		progs = append(progs, singleCValue("all_i8_patterns", "27.2, 27.3, 27.4", src, "-128\n0\n127\n-128\n-1\n", calls))
	}

	// 14. NaN with another bit pattern, negative zero and infinities written by C to mut f32 and mut f64.
	{
		const src = `extern "cv_special_f32" fn special_f32(
    nan_out: mut f32,
    neg0_out: mut f32,
    pinf_out: mut f32,
    ninf_out: mut f32,
)

extern "cv_special_f64" fn special_f64(
    nan_out: mut f64,
    neg0_out: mut f64,
    pinf_out: mut f64,
    ninf_out: mut f64,
)

fn main() {
    var a32: f32 = 0.0
    var b32: f32 = 0.0
    var c32: f32 = 0.0
    var d32: f32 = 0.0
    special_f32(mut a32, mut b32, mut c32, mut d32)
    print(a32)
    print(b32)
    print(c32)
    print(d32)
    var a64: f64 = 0.0
    var b64: f64 = 0.0
    var c64: f64 = 0.0
    var d64: f64 = 0.0
    special_f64(mut a64, mut b64, mut c64, mut d64)
    print(a64)
    print(b64)
    print(c64)
    print(d64)
}
`
		calls := []cvalueCall{
			{"call cv_special_f32 x00000000 x00000000 x00000000 x00000000 = x0000c07f x00000080 x0000807f x000080ff", "20:5", ""},
			{"call cv_special_f64 x0000000000000000 x0000000000000000 x0000000000000000 x0000000000000000 = x000000000000f87f x0000000000000080 x000000000000f07f x000000000000f0ff", "29:5", "nan\n-0\ninf\n-inf\n"},
		}
		progs = append(progs, singleCValue("float_specials_mut", "27.4, 18.4", src, "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n", calls,
			cvalueMisfit{
				name:   "f32_nan_other_bits",
				body:   cvReplaceCall(calls, 0, "call cv_special_f32 x00000000 x00000000 x00000000 x00000000 = x0100c07f x00000080 x0000807f x000080ff"),
				stdout: "",
				stop:   "R0601 20:5",
			},
			cvalueMisfit{
				name:   "f64_nan_other_bits",
				body:   cvReplaceCall(calls, 1, "call cv_special_f64 x0000000000000000 x0000000000000000 x0000000000000000 x0000000000000000 = x010000000000f87f x0000000000000080 x000000000000f07f x000000000000f0ff"),
				stdout: "nan\n-0\ninf\n-inf\n",
				stop:   "R0601 29:5",
			},
		))
	}

	// 15. Arrays (14.16) passed as ref and mut from struct field, array element, arena slice, list, pool row, map value, and union payload, and copied afterwards.
	{
		const src = `struct Holder {
    arr: [2]i32
}

union Box {
    Arr([2]i32)
}

extern "cv_mut_arr2" fn mut_arr2(a: mut [2]i32)

extern "cv_ref_arr2" fn ref_arr2(a: ref [2]i32) -> i32

fn main() {
    var h = Holder{arr: [1, 2]}
    print(ref_arr2(h.arr))
    mut_arr2(mut h.arr)
    let hc = copy(h.arr)
    print(hc[1])
    var aa: [2][2]i32 = [[1, 2], [1, 2]]
    print(ref_arr2(aa[1]))
    mut_arr2(mut aa[1])
    let aac = copy(aa[1])
    print(aac[1])
    arena scratch(4096) {
        var sl: [][2]i32 = alloc_filled(mut scratch, 2, [1, 2])
        print(ref_arr2(sl[0]))
        mut_arr2(mut sl[0])
        let slc = copy(sl[0])
        print(slc[1])
        var ls: List[[2]i32] = alloc_list(mut scratch, 2)
        append(mut ls, [1, 2])
        print(ref_arr2(ls[0]))
        mut_arr2(mut ls[0])
        let lsc = copy(ls[0])
        print(lsc[1])
        var p: Pool[[2]i32] = alloc_pool(mut scratch, 2)
        let ph = insert(mut p, [1, 2])
        print(ref_arr2(p.rows[0]))
        mut_arr2(mut p.rows[0])
        let pc = copy(p.rows[0])
        print(pc[1])
        match get(p, ph) {
            Some(v) {
                print(v[1])
            }
            None {}
        }
        var m: Map[i32, [2]i32] = alloc_map(mut scratch, 2)
        let old = put(mut m, 7, [1, 2])
        print(ref_arr2(m.values[0]))
        mut_arr2(mut m.values[0])
        let mc = copy(m.values[0])
        print(mc[1])
    }
    let bx = Box.Arr([1, 2])
    match copy(bx) {
        Box.Arr(v) {
            print(ref_arr2(v))
            let vc = copy(v)
            print(vc[1])
        }
    }
}
`
		in2 := cvHex(cvCat(cvI32(1), cvI32(2))...)
		out2 := cvHex(cvCat(cvI32(10), cvI32(20))...)
		calls := []cvalueCall{
			{"call cv_ref_arr2 " + in2 + " = 3", "15:11", ""},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "16:5", "3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "20:11", "3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "21:5", "3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "26:15", "3\n20\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "27:9", "3\n20\n3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "32:15", "3\n20\n3\n20\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "33:9", "3\n20\n3\n20\n3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "38:15", "3\n20\n3\n20\n3\n20\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "39:9", "3\n20\n3\n20\n3\n20\n3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "50:15", "3\n20\n3\n20\n3\n20\n3\n20\n3\n20\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "51:9", "3\n20\n3\n20\n3\n20\n3\n20\n3\n20\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "58:19", "3\n20\n3\n20\n3\n20\n3\n20\n3\n20\n20\n3\n20\n"},
		}
		progs = append(progs, singleCValue("arrays_from_places", "14.16, 27.1, 27.2, 6.19-6.21", src,
			"3\n20\n3\n20\n3\n20\n3\n20\n3\n20\n20\n3\n20\n3\n2\n", calls))
	}

	// 15b. Arrays (14.16) copied onto themselves, copied between places, and passed from columns (array, slice, list of columns, pool struct field).
	{
		const src = `struct Holder {
    arr: [2]i32
}

struct ColRow {
    arr: [2]i32
    tag: i32
}

struct ColWorld {
    p: Pool[i32]
    cols: soa [2]ColRow
}

extern "cv_mut_arr2" fn mut_arr2(a: mut [2]i32)

extern "cv_ref_arr2" fn ref_arr2(a: ref [2]i32) -> i32

fn main() {
    var h = Holder{arr: [1, 2]}
    h.arr = copy(h.arr)
    print(h.arr[1])
    var aa: [2][2]i32 = [[3, 4], [5, 6]]
    aa[0] = copy(aa[0])
    print(aa[0][1])
    aa[0] = copy(h.arr)
    print(aa[0][1])
    arena scratch(4096) {
        var m: Map[i32, [2]i32] = alloc_map(mut scratch, 2)
        let old = put(mut m, 1, [7, 8])
        var ls: List[[2]i32] = alloc_list(mut scratch, 2)
        append(mut ls, [0, 0])
        ls[0] = copy(m.values[0])
        print(ls[0][1])
        var cols: soa [2]ColRow = filled(ColRow{arr: [1, 2], tag: 9})
        cols[0].arr = copy(cols[0].arr)
        print(ref_arr2(cols[0].arr))
        mut_arr2(mut cols[0].arr)
        print(cols[0].arr[1])
        var csl: soa []ColRow = alloc_filled(mut scratch, 2, ColRow{arr: [1, 2], tag: 9})
        print(ref_arr2(csl[0].arr))
        mut_arr2(mut csl[0].arr)
        print(csl[0].arr[1])
        var lc: List[soa [2]ColRow] = alloc_list(mut scratch, 2)
        append(mut lc, filled(ColRow{arr: [1, 2], tag: 9}))
        print(ref_arr2(lc[0][0].arr))
        mut_arr2(mut lc[0][0].arr)
        print(lc[0][0].arr[1])
        var wp = ColWorld{p: alloc_pool(mut scratch, 2), cols: filled(ColRow{arr: [1, 2], tag: 9})}
        print(ref_arr2(wp.cols[0].arr))
        mut_arr2(mut wp.cols[0].arr)
        print(wp.cols[0].arr[1])
    }
}
`
		in2 := cvHex(cvCat(cvI32(1), cvI32(2))...)
		out2 := cvHex(cvCat(cvI32(10), cvI32(20))...)
		calls := []cvalueCall{
			{"call cv_ref_arr2 " + in2 + " = 3", "37:15", "2\n4\n2\n8\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "38:9", "2\n4\n2\n8\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "41:15", "2\n4\n2\n8\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "42:9", "2\n4\n2\n8\n3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "46:15", "2\n4\n2\n8\n3\n20\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "47:9", "2\n4\n2\n8\n3\n20\n3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "50:15", "2\n4\n2\n8\n3\n20\n3\n20\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "51:9", "2\n4\n2\n8\n3\n20\n3\n20\n3\n20\n3\n"},
		}
		progs = append(progs, singleCValue("arrays_copy_and_columns", "14.16, 15.5, 21.4, 21.5, 27.1, 27.2", src,
			"2\n4\n2\n8\n3\n20\n3\n20\n3\n20\n3\n20\n", calls))
	}

	// 16. Fields, structs and a resource named like words of C/headers/system; atomic and atomic_len together.
	{
		const src = `struct NULL {
    errno: i32
    st_mtime: i32
    long: u16
    int8_t: i8
    atomic_x: u8
}

resource FILE

extern "cv_file_open" fn file_open() -> Option[FILE]

extern "cv_cwords" fn cwords(f: ref FILE, n: ref NULL, atomic: ref str, atomic_len: i64) -> i64

extern "cv_file_close" fn file_close(f: move FILE)

fn main() {
    match file_open() {
        Some(f) {
            var own = move f
            defer file_close(move own)
            let n = NULL{
                errno: 11,
                st_mtime: 22,
                long: 33,
                int8_t: -4,
                atomic_x: 55,
            }
            print(cwords(own, n, "ok", 99))
        }
        None {}
    }
}
`
		nBytes := cvHex(cvCat(cvI32(11), cvI32(22), cvU16(33), cvI8(-4), cvU8(55))...)
		calls := []cvalueCall{
			{"call cv_file_open = #1", "18:11", ""},
			{"call cv_cwords #1 " + nBytes + " x6f6b 99 = 218", "29:19", ""},
			{"call cv_file_close #1 =", "21:19", "218\n"},
		}
		progs = append(progs, singleCValue("c_words_names", "27.4, 27.5, 27.6", src, "218\n", calls,
			cvalueMisfit{
				name:   "resource_number_changed_result",
				body:   cvReplaceCall(calls, 0, "call cv_file_open = #2"),
				stdout: "",
				stop:   "R0601 18:11",
			},
			cvalueMisfit{
				name:   "resource_number_changed_arg",
				body:   cvReplaceCall(calls, 1, "call cv_cwords #2 "+nBytes+" x6f6b 99 = 218"),
				stdout: "",
				stop:   "R0601 29:19",
			},
			cvalueMisfit{
				name:   "none_for_resource_arg",
				body:   cvReplaceCall(calls, 1, "call cv_cwords none "+nBytes+" x6f6b 99 = 218"),
				stdout: "",
				stop:   "R0601 29:19",
			},
			cvalueMisfit{
				name:   "none_for_open_result",
				body:   cvReplaceCall(calls, 0, "call cv_file_open = none"),
				stdout: "",
				stop:   "R0602 17:4",
			},
			cvalueMisfit{
				name:   "other_function_name",
				body:   cvReplaceCall(calls, 1, "call cv_other #1 "+nBytes+" x6f6b 99 = 218"),
				stdout: "",
				stop:   "R0601 29:19",
			},
			cvalueMisfit{
				name:   "missing_argument",
				body:   cvReplaceCall(calls, 1, "call cv_cwords #1 "+nBytes+" x6f6b = 218"),
				stdout: "",
				stop:   "R0601 29:19",
			},
			cvalueMisfit{
				name:   "extra_argument",
				body:   cvReplaceCall(calls, 1, "call cv_cwords #1 "+nBytes+" x6f6b 99 0 = 218"),
				stdout: "",
				stop:   "R0601 29:19",
			},
			cvalueMisfit{
				name:   "wrong_scalar_argument",
				body:   cvReplaceCall(calls, 1, "call cv_cwords #1 "+nBytes+" x6f6b 98 = 218"),
				stdout: "",
				stop:   "R0601 29:19",
			},
			cvalueMisfit{
				name:   "wrong_scalar_result",
				body:   cvReplaceCall(calls, 1, "call cv_cwords #1 "+nBytes+" x6f6b 99 = true"),
				stdout: "",
				stop:   "R0601 29:19",
			},
			cvalueMisfit{
				name:   "last_call_missing",
				body:   calls[0].line + "\n" + calls[1].line + "\n",
				stdout: "218\n",
				stop:   "R0601 21:19",
			},
			cvalueMisfit{
				name:   "extra_call_at_end",
				body:   calls[0].line + "\n" + calls[1].line + "\n" + calls[2].line + "\ncall cv_file_close #1 =\n",
				stdout: "218\n",
				stop:   "R0602 17:4",
			},
		))
	}

	// 16b. Resource function returning None (27.4).
	{
		const src = `resource Item

extern "cv_open_none" fn open_none() -> Option[Item]

extern "cv_close_none" fn close_none(h: move Item)

fn main() {
    match open_none() {
        Some(h) {
            var own = move h
            defer close_none(move own)
            print("some")
        }
        None {
            print("none")
        }
    }
}
`
		calls := []cvalueCall{
			{"call cv_open_none = none", "8:11", ""},
		}
		progs = append(progs, singleCValue("resource_returns_none", "27.2, 27.4, 18.4", src, "none\n", calls,
			cvalueMisfit{
				name:   "some_where_none_expected",
				body:   "call cv_open_none = #1\n",
				stdout: "some\n",
				stop:   "R0601 11:19",
			},
		))
	}

	// 17. Struct S of module chdu next to struct S of the main module.
	{
		const chduSrc = `pub struct S {
    v: i32
}
`
		const mainSrc = `import chdu

struct S {
    a: u16
    b: u16
}

extern "cv_two_s" fn two_s(main_s: ref S, mod_s: ref chdu.S) -> i64

fn main() {
    let ms = S{a: 1, b: 2}
    let cs = chdu.S{v: 300}
    print(two_s(ms, cs))
}
`
		calls := []cvalueCall{
			{"call cv_two_s " + cvHex(cvCat(cvU16(1), cvU16(2))...) + " " + cvHex(cvI32(300)...) + " = 303", "13:11", ""},
		}
		progs = append(progs, cvalueProgram{
			name: "module_chdu_struct",
			rule: "27.4, 27.5, 27.6",
			modules: []programModule{
				{name: "", src: []byte(mainSrc)},
				{name: "chdu", src: []byte(chduSrc)},
			},
			calls:  calls,
			stdout: "303\n",
		})
	}

	return progs
}

func writeCValueModules(t *testing.T, dir string, mods []programModule) {
	t.Helper()
	for _, m := range mods {
		name := "main.chi"
		if m.name != "" {
			name = m.name + ".chi"
		}
		writeCLIFile(t, filepath.Join(dir, name), string(m.src))
	}
}

func TestCValues(t *testing.T) {
	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	if !anySectionTestListed(allTests, required, []string{"v0.0.6"}, "27") && os.Getenv("CHIDOLI_ALL") != "1" {
		t.Skipf("no test of v0.0.6/27/ listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}
	compBin := buildImpl(t, cmdDir, "chidoli")
	interpBin := buildInterp(t)
	cFile, err := filepath.Abs(filepath.Join("testdata", "cvalues.c"))
	if err != nil {
		t.Fatal(err)
	}

	rPlain := testRunner{kind: implCompiler, bin: compBin, interp: interpBin, timeout: processTimeout}
	rSan := testRunner{kind: implCompiler, bin: compBin, interp: interpBin, timeout: processTimeout, sanitize: sanitizeUBSan}

	for _, p := range cvaluePrograms() {
		p := p
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCValueModules(t, dir, p.modules)
			hdr := testHeader{kind: expectRun, stdout: p.stdout}
			wantRec := recordHeadForModules("v0.0.6", p.modules) + p.whole()

			// 1. fmt --check on every file (16.4, 15.7).
			for _, m := range p.modules {
				name := "main.chi"
				if m.name != "" {
					name = m.name + ".chi"
				}
				res := rPlain.execCmd(dir, compBin, "fmt", "--check", name)
				if res.exitCode != 0 || res.stderr != "" {
					t.Errorf("fmt --check %s failed (exit %d):\n%s", name, res.exitCode, res.stderr)
				}
			}

			// 2. check accepts it (15.7).
			resCheck := rPlain.execCmd(dir, compBin, "check", "main.chi")
			if resCheck.exitCode != 0 || resCheck.stderr != "" {
				t.Errorf("check failed (exit %d):\n%s", resCheck.exitCode, resCheck.stderr)
			}

			// 3. run --link without --sanitize.
			resRun := rPlain.execCmd(dir, compBin, "run", "main.chi", "--link", cFile)
			if err := rPlain.checkRuntime(resRun, "main.chi", hdr); err != nil {
				t.Errorf("run --link: %v", err)
			}

			// 4. run --link with --sanitize.
			resSan := rSan.execCmd(dir, compBin, "run", "main.chi", "--sanitize", "--link", cFile)
			if err := rSan.checkRuntime(resSan, "main.chi", hdr); err != nil {
				t.Errorf("run --link --sanitize: %v", err)
			}

			// 5. run --record writes exactly the expected lines (27.4).
			resRec := rPlain.recordRun(dir, "main.chi", "--link", cFile)
			if err := rPlain.checkRuntime(resRec, "main.chi", hdr); err != nil {
				t.Errorf("run --record: %v", err)
			}
			gotRec, err := os.ReadFile(filepath.Join(dir, recordName))
			if err != nil {
				t.Fatalf("reading record: %v", err)
			}
			if string(gotRec) != wantRec {
				t.Errorf("record mismatch (27.4):\n%s", diffOutput(wantRec, string(gotRec)))
			}

			// 6. Both compiler and interpreter replay the record with the same output (15.8).
			replayers := rPlain.replayersFor("v0.0.6")
			for _, rp := range replayers {
				resRep := rPlain.replay(rp, dir, "main.chi", recordName)
				if err := rPlain.checkRuntime(resRep, "main.chi", hdr); err != nil {
					t.Errorf("%s replay: %v", rp.name, err)
				}
			}

			// 7. Records that do not fit (18.4, 27.4).
			head := recordHeadForModules("v0.0.6", p.modules)
			for _, mf := range p.misfits {
				mf := mf
				t.Run("misfit/"+mf.name, func(t *testing.T) {
					t.Parallel()
					mDir := t.TempDir()
					writeCValueModules(t, mDir, p.modules)
					writeCLIFile(t, filepath.Join(mDir, "misfit.rec"), head+mf.body)
					for _, rp := range replayers {
						res := rPlain.replay(rp, mDir, "main.chi", "misfit.rec")
						if mf.usage {
							if res.exitCode != 2 || res.stdout != "" {
								t.Errorf("%s misfit %s: expected exit 2 and empty stdout (18.4, 27.4), got exit %d stdout %q stderr %q",
									rp.name, mf.name, res.exitCode, res.stdout, res.stderr)
							}
							continue
						}
						mHdr, err := replayHeader(mf.stdout, mf.stop)
						if err != nil {
							t.Fatal(err)
						}
						if err := rPlain.checkRuntime(res, "main.chi", mHdr); err != nil {
							t.Errorf("%s misfit %s: %v", rp.name, mf.name, err)
						}
					}
				})
			}
		})
	}
}
