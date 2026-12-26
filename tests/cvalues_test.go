package tests

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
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
	name      string
	rule      string
	modules   []programModule // modules[0] is main (name "")
	calls     []cvalueCall
	stdout    string
	copySizes []int
	misfits   []cvalueMisfit
}

func (p *cvalueProgram) whole() string {
	var b strings.Builder
	for _, c := range p.calls {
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
		progs = append(progs, singleCValue("slices_numbers", "27.1, 27.2, 27.4", src, "-100\n200\n-1.5\n3\n", calls,
			cvalueMisfit{
				name:   "ref_slice_byte_changed",
				body:   "call cv_slice_nums " + cvHex(cvCat(cvI32(11), cvI32(-20))...) + " " + miIn + " " + rf + " " + mfIn + " = " + miOut + " " + mfOut + "\n",
				stdout: "",
				stop:   "R0601 13:5",
			},
			cvalueMisfit{
				name:   "ref_slice_len_changed",
				body:   "call cv_slice_nums " + cvHex(cvI32(10)...) + " " + miIn + " " + rf + " " + mfIn + " = " + miOut + " " + mfOut + "\n",
				stdout: "",
				stop:   "R0601 13:5",
			},
			cvalueMisfit{
				name:   "mut_slice_in_byte_changed",
				body:   "call cv_slice_nums " + ri + " " + cvHex(cvCat(cvI32(9), cvI32(2))...) + " " + rf + " " + mfIn + " = " + miOut + " " + mfOut + "\n",
				stdout: "",
				stop:   "R0601 13:5",
			},
			cvalueMisfit{
				name:   "mut_slice_in_len_changed",
				body:   "call cv_slice_nums " + ri + " " + cvHex(cvI32(1)...) + " " + rf + " " + mfIn + " = " + miOut + " " + mfOut + "\n",
				stdout: "",
				stop:   "R0601 13:5",
			},
			cvalueMisfit{
				name:   "second_mut_word_bad_len",
				body:   "call cv_slice_nums " + ri + " " + miIn + " " + rf + " " + mfIn + " = " + miOut + " " + cvHex(cvF32Bits(0xbfc00000)...) + "\n",
				stdout: "",
				stop:   "R0601 13:5",
			},
		))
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
		progs = append(progs, singleCValue("ref_str", "27.1, 27.2, 27.4", src, "5\n", calls,
			cvalueMisfit{
				name:   "ref_str_byte_changed",
				body:   "call cv_ref_str x696920c2b1 = 5\n",
				stdout: "",
				stop:   "R0601 4:11",
			},
			cvalueMisfit{
				name:   "ref_str_len_changed",
				body:   "call cv_ref_str x686920c2 = 5\n",
				stdout: "",
				stop:   "R0601 4:11",
			},
		))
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
		progs = append(progs, singleCValue("struct_padding", "5.5, 27.2, 27.4, 27.5", src, "205\n2309737967\n", calls,
			cvalueMisfit{
				name:   "ref_struct_byte_changed",
				body:   "call cv_padding " + cvHex(cvCat(cvU8(0xac), cvU32(0x12345678))...) + " " + mIn + " = " + mOut + "\n",
				stdout: "",
				stop:   "R0601 11:5",
			},
		))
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
    var m = Outer{
        first: Inner{lo: 21, hi: -22},
        arr: [23, 24],
        items: [Inner{lo: 25, hi: -26}, Inner{lo: 27, hi: -28}],
    }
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
		mIn := cvHex(cvCat(
			cvU8(21), cvI16(-22),
			cvU16(23), cvU16(24),
			cvU8(25), cvI16(-26),
			cvU8(27), cvI16(-28),
		)...)
		mOut := cvHex(cvCat(
			cvU8(9), cvI16(-10),
			cvU16(11), cvU16(12),
			cvU8(13), cvI16(-14),
			cvU8(15), cvI16(-16),
		)...)
		calls := []cvalueCall{
			{"call cv_nested " + rBytes + " " + mIn + " = " + mOut, "25:5", ""},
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
    var m2 = Vec2{x: 20.0, y: 21.0}
    let r3 = Vec3{x: 1.0, y: 2.0, z: 3.0}
    var m3 = Vec3{x: 22.0, y: 23.0, z: 24.0}
    let r4 = Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}
    var m4 = Vec4{x: 25.0, y: 26.0, z: 27.0, w: 28.0}
    vectors(r2, mut m2, r3, mut m3, r4, mut m4)
    print(m2.y)
    print(m3.z)
    print(m4.w)
}
`
		f := func(v float32) []byte { return cvF32Bits(math.Float32bits(v)) }
		r2 := cvHex(cvCat(f(1), f(2))...)
		m2In := cvHex(cvCat(f(20), f(21))...)
		m2Out := cvHex(cvCat(f(5), f(6))...)
		r3 := cvHex(cvCat(f(1), f(2), f(3))...)
		m3In := cvHex(cvCat(f(22), f(23), f(24))...)
		m3Out := cvHex(cvCat(f(7), f(8), f(9))...)
		r4 := cvHex(cvCat(f(1), f(2), f(3), f(4))...)
		m4In := cvHex(cvCat(f(25), f(26), f(27), f(28))...)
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
    for i in 0..buf.len {
        buf[i] = u8((i % 255) + 1)
    }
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
			inBytes[i] = byte((i % 255) + 1)
			outBytes[i] = byte(i)
		}
		calls := []cvalueCall{
			{"call cv_all_u8 " + cvHex(inBytes...) + " = " + cvHex(outBytes...), "8:5", ""},
		}
		progs = append(progs, singleCValue("all_u8_patterns", "27.2, 27.3, 27.4", src, "32640\n0\n127\n128\n255\n", calls))
	}

	// 13. All 256 bit patterns of i8.
	{
		const src = `extern "cv_all_i8" fn all_i8(out: mut []i8)

fn main() {
    var buf: [256]i8 = zeroed()
    for i in 0..buf.len {
        let raw = (i % 255) + 1
        buf[i] = i8(select(raw <= 127, raw, raw - 256))
    }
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
			raw := (i % 255) + 1
			if raw <= 127 {
				inBytes[i] = byte(int8(raw))
			} else {
				inBytes[i] = byte(int8(raw - 256))
			}
			outBytes[i] = byte(i)
		}
		calls := []cvalueCall{
			{"call cv_all_i8 " + cvHex(inBytes...) + " = " + cvHex(outBytes...), "9:5", ""},
		}
		progs = append(progs, singleCValue("all_i8_patterns", "27.2, 27.3, 27.4", src, "-128\n0\n127\n-128\n-1\n", calls))
	}

	// 14. NaN with another bit pattern, negative zero and infinities written by C to mut f32 and mut f64, passed on as ref, and written into later elements/fields.
	{
		const src = `struct NanHolder {
    tag: i32
    f: f32
    d: f64
}

extern "cv_special_f32" fn special_f32(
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

extern "cv_check_special_refs" fn check_refs(
    r32: ref f32,
    r64: ref f64,
    ninf32: ref f32,
    ninf64: ref f64,
)

extern "cv_special_nested" fn special_nested(
    sl: mut []f32,
    arr: mut [2]f64,
    h: mut NanHolder,
)

extern "cv_check_special_nested_refs" fn check_nested_refs(
    h: ref NanHolder,
    sl: ref []f32,
    arr: ref [2]f64,
)

fn main() {
    var a32: f32 = 1.25
    var b32: f32 = -2.5
    var c32: f32 = 3.75
    var d32: f32 = -4.5
    special_f32(mut a32, mut b32, mut c32, mut d32)
    print(a32)
    print(b32)
    print(c32)
    print(d32)
    var a64: f64 = 5.25
    var b64: f64 = -6.5
    var c64: f64 = 7.75
    var d64: f64 = -8.5
    special_f64(mut a64, mut b64, mut c64, mut d64)
    print(a64)
    print(b64)
    print(c64)
    print(d64)
    check_refs(a32, a64, d32, d64)
    var sl: [2]f32 = [1.0, 2.0]
    var arr: [2]f64 = [3.0, 4.0]
    var h = NanHolder{tag: 7, f: 5.0, d: 6.0}
    special_nested(mut sl, mut arr, mut h)
    check_nested_refs(h, sl, arr)
    print(sl[0])
    print(sl[1])
    print(arr[0])
    print(arr[1])
    print(h.tag)
    print(h.f)
    print(h.d)
}
`
		f32In := cvHex(cvF32Bits(0x3fa00000)...) + " " + cvHex(cvF32Bits(0xc0200000)...) + " " + cvHex(cvF32Bits(0x40700000)...) + " " + cvHex(cvF32Bits(0xc0900000)...)
		f64In := cvHex(cvF64Bits(0x4015000000000000)...) + " " + cvHex(cvF64Bits(0xc01a000000000000)...) + " " + cvHex(cvF64Bits(0x401f000000000000)...) + " " + cvHex(cvF64Bits(0xc021000000000000)...)
		slIn := cvHex(cvCat(cvF32Bits(0x3f800000), cvF32Bits(0x40000000))...)
		arrIn := cvHex(cvCat(cvF64Bits(0x4008000000000000), cvF64Bits(0x4010000000000000))...)
		hIn := cvHex(cvCat(cvI32(7), cvF32Bits(0x40a00000), cvF64Bits(0x4018000000000000))...)
		slOut := cvHex(cvCat(cvF32Bits(0x41100000), cvF32Bits(0x7fc00000))...)
		arrOut := cvHex(cvCat(cvF64Bits(0x4024000000000000), cvF64Bits(0x7ff8000000000000))...)
		hOut := cvHex(cvCat(cvI32(8), cvF32Bits(0x7fc00000), cvF64Bits(0x7ff8000000000000))...)
		hBadF := cvHex(cvCat(cvI32(8), cvU32(0x7fc00001), cvF64Bits(0x7ff8000000000000))...)
		hBadD := cvHex(cvCat(cvI32(8), cvF32Bits(0x7fc00000), cvU64(0x7ff8000000000001))...)
		slBad := cvHex(cvCat(cvF32Bits(0x41100000), cvU32(0x7fc00001))...)
		calls := []cvalueCall{
			{"call cv_special_f32 " + f32In + " = x0000c07f x00000080 x0000807f x000080ff", "45:5", ""},
			{"call cv_special_f64 " + f64In + " = x000000000000f87f x0000000000000080 x000000000000f07f x000000000000f0ff", "54:5", "nan\n-0\ninf\n-inf\n"},
			{"call cv_check_special_refs x0000c07f x000000000000f87f x000080ff x000000000000f0ff =", "59:5", "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n"},
			{"call cv_special_nested " + slIn + " " + arrIn + " " + hIn + " = " + slOut + " " + arrOut + " " + hOut, "63:5", "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n"},
			{"call cv_check_special_nested_refs " + hOut + " " + slOut + " " + arrOut + " =", "64:5", "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n"},
		}
		progs = append(progs, singleCValue("float_specials_mut", "27.4, 15.8, 18.4", src, "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n9\nnan\n10\nnan\n8\nnan\nnan\n", calls,
			cvalueMisfit{
				name:   "f32_nan_other_bits",
				body:   cvReplaceCall(calls, 0, "call cv_special_f32 "+f32In+" = x0100c07f x00000080 x0000807f x000080ff"),
				stdout: "",
				stop:   "R0601 45:5",
			},
			cvalueMisfit{
				name:   "f64_nan_other_bits",
				body:   cvReplaceCall(calls, 1, "call cv_special_f64 "+f64In+" = x010000000000f87f x0000000000000080 x000000000000f07f x000000000000f0ff"),
				stdout: "nan\n-0\ninf\n-inf\n",
				stop:   "R0601 54:5",
			},
			cvalueMisfit{
				name:   "slice_elem_nan_other_bits",
				body:   cvReplaceCall(calls, 3, "call cv_special_nested "+slIn+" "+arrIn+" "+hIn+" = "+slBad+" "+arrOut+" "+hOut),
				stdout: "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n",
				stop:   "R0601 63:5",
			},
			cvalueMisfit{
				name:   "struct_f32_nan_other_bits",
				body:   cvReplaceCall(calls, 3, "call cv_special_nested "+slIn+" "+arrIn+" "+hIn+" = "+slOut+" "+arrOut+" "+hBadF),
				stdout: "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n",
				stop:   "R0601 63:5",
			},
			cvalueMisfit{
				name:   "struct_f64_nan_other_bits",
				body:   cvReplaceCall(calls, 3, "call cv_special_nested "+slIn+" "+arrIn+" "+hIn+" = "+slOut+" "+arrOut+" "+hBadD),
				stdout: "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n",
				stop:   "R0601 63:5",
			},
			cvalueMisfit{
				name:   "ref_nested_f32_nan_other_bits",
				body:   cvReplaceCall(calls, 4, "call cv_check_special_nested_refs "+hBadF+" "+slOut+" "+arrOut+" ="),
				stdout: "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n",
				stop:   "R0601 64:5",
			},
		))
	}

	// 15. Arrays (14.16) passed as ref and mut (and as slices) from struct field, array element, arena slice, list, pool row, map value, and union payload, and copied afterwards.
	{
		const src = `struct Holder {
    arr: [2]i32
}

union Box {
    Arr([2]i32)
}

extern "cv_mut_arr2" fn mut_arr2(a: mut [2]i32)

extern "cv_ref_arr2" fn ref_arr2(a: ref [2]i32) -> i32

extern "cv_mut_slice_i32" fn mut_slice(a: mut []i32)

extern "cv_ref_slice_i32" fn ref_slice(a: ref []i32) -> i32

fn main() {
    var h = Holder{arr: [1, 2]}
    print(ref_arr2(h.arr))
    print(ref_slice(h.arr))
    mut_arr2(mut h.arr)
    mut_slice(mut h.arr)
    let hc = copy(h.arr)
    print(hc[1])
    var aa: [2][2]i32 = [[1, 2], [1, 2]]
    print(ref_arr2(aa[1]))
    print(ref_slice(aa[1]))
    mut_arr2(mut aa[1])
    mut_slice(mut aa[1])
    let aac = copy(aa[1])
    print(aac[1])
    arena scratch(4096) {
        var sl: [][2]i32 = alloc_filled(mut scratch, 2, [1, 2])
        print(ref_arr2(sl[0]))
        print(ref_slice(sl[0]))
        mut_arr2(mut sl[0])
        mut_slice(mut sl[0])
        let slc = copy(sl[0])
        print(slc[1])
        var ls: List[[2]i32] = alloc_list(mut scratch, 2)
        append(mut ls, [1, 2])
        print(ref_arr2(ls[0]))
        print(ref_slice(ls[0]))
        mut_arr2(mut ls[0])
        mut_slice(mut ls[0])
        let lsc = copy(ls[0])
        print(lsc[1])
        var p: Pool[[2]i32] = alloc_pool(mut scratch, 2)
        let ph = insert(mut p, [1, 2])
        print(ref_arr2(p.rows[0]))
        print(ref_slice(p.rows[0]))
        mut_arr2(mut p.rows[0])
        mut_slice(mut p.rows[0])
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
        print(ref_slice(m.values[0]))
        mut_arr2(mut m.values[0])
        mut_slice(mut m.values[0])
        let mc = copy(m.values[0])
        print(mc[1])
    }
    let bx = Box.Arr([1, 2])
    match copy(bx) {
        Box.Arr(v) {
            print(ref_arr2(v))
            print(ref_slice(v))
            let vc = copy(v)
            print(vc[1])
        }
    }
}
`
		in2 := cvHex(cvCat(cvI32(1), cvI32(2))...)
		out2 := cvHex(cvCat(cvI32(10), cvI32(20))...)
		out3 := cvHex(cvCat(cvI32(30), cvI32(40))...)
		calls := []cvalueCall{
			{"call cv_ref_arr2 " + in2 + " = 3", "19:11", ""},
			{"call cv_ref_slice_i32 " + in2 + " = 3", "20:11", "3\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "21:5", "3\n3\n"},
			{"call cv_mut_slice_i32 " + out2 + " = " + out3, "22:5", "3\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "26:11", "3\n3\n40\n"},
			{"call cv_ref_slice_i32 " + in2 + " = 3", "27:11", "3\n3\n40\n3\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "28:5", "3\n3\n40\n3\n3\n"},
			{"call cv_mut_slice_i32 " + out2 + " = " + out3, "29:5", "3\n3\n40\n3\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "34:15", "3\n3\n40\n3\n3\n40\n"},
			{"call cv_ref_slice_i32 " + in2 + " = 3", "35:15", "3\n3\n40\n3\n3\n40\n3\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "36:9", "3\n3\n40\n3\n3\n40\n3\n3\n"},
			{"call cv_mut_slice_i32 " + out2 + " = " + out3, "37:9", "3\n3\n40\n3\n3\n40\n3\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "42:15", "3\n3\n40\n3\n3\n40\n3\n3\n40\n"},
			{"call cv_ref_slice_i32 " + in2 + " = 3", "43:15", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "44:9", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n"},
			{"call cv_mut_slice_i32 " + out2 + " = " + out3, "45:9", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "50:15", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n"},
			{"call cv_ref_slice_i32 " + in2 + " = 3", "51:15", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "52:9", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n"},
			{"call cv_mut_slice_i32 " + out2 + " = " + out3, "53:9", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "64:15", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n40\n"},
			{"call cv_ref_slice_i32 " + in2 + " = 3", "65:15", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n40\n3\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "66:9", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n40\n3\n3\n"},
			{"call cv_mut_slice_i32 " + out2 + " = " + out3, "67:9", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n40\n3\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "74:19", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n40\n3\n3\n40\n"},
			{"call cv_ref_slice_i32 " + in2 + " = 3", "75:19", "3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n40\n3\n3\n40\n3\n"},
		}
		p := singleCValue("arrays_from_places", "14.16, 27.1, 27.2, 6.19-6.21", src,
			"3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n3\n3\n40\n40\n3\n3\n40\n3\n3\n2\n", calls)
		p.copySizes = []int{8, 8, 8, 8, 8, 8, 12, 8}
		progs = append(progs, p)
	}

	// 15b. Arrays (14.16) copied onto themselves, copied between places, zero-length arrays in structs, and passed from columns.
	{
		const src = `struct Holder {
    arr: [2]i32
}

struct EmptyArr {
    tag: i32
    empty: [0]i32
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

extern "cv_ref_empty_i32" fn ref_empty(a: ref []i32) -> i32

fn main() {
    var h = Holder{arr: [1, 2]}
    h.arr = copy(h.arr)
    print(h.arr[1])
    var aa: [2][2]i32 = [[3, 4], [5, 6]]
    aa[0] = copy(aa[0])
    print(aa[0][1])
    aa[0] = copy(h.arr)
    print(aa[0][1])
    var ea = EmptyArr{tag: 3, empty: []}
    ea.empty = copy(ea.empty)
    var ea2 = copy(ea)
    ea2 = copy(ea2)
    print(ref_empty(ea2.empty))
    arena scratch(4096) {
        var sl: [][2]i32 = alloc_filled(mut scratch, 2, [11, 12])
        sl[0] = copy(sl[0])
        print(sl[0][1])
        sl[0] = copy(h.arr)
        print(sl[0][1])
        var m: Map[i32, [2]i32] = alloc_map(mut scratch, 2)
        let old = put(mut m, 1, [7, 8])
        m.values[0] = copy(m.values[0])
        print(m.values[0][1])
        m.values[0] = copy(aa[1])
        print(m.values[0][1])
        var ls: List[[2]i32] = alloc_list(mut scratch, 2)
        append(mut ls, [9, 10])
        ls[0] = copy(ls[0])
        print(ls[0][1])
        ls[0] = copy(m.values[0])
        print(ls[0][1])
        var p: Pool[[2]i32] = alloc_pool(mut scratch, 2)
        let ph = insert(mut p, [13, 14])
        p.rows[0] = copy(p.rows[0])
        print(p.rows[0][1])
        p.rows[0] = copy(aa[1])
        print(p.rows[0][1])
        var cols: soa [2]ColRow = filled(ColRow{arr: [1, 2], tag: 9})
        cols[0].arr = copy(cols[0].arr)
        print(ref_arr2(cols[0].arr))
        mut_arr2(mut cols[0].arr)
        print(cols[0].arr[1])
        var csl: soa []ColRow = alloc_filled(mut scratch, 2, ColRow{arr: [1, 2], tag: 9})
        csl[0].arr = copy(cols[1].arr)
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
		before := "2\n4\n2\n7\n12\n2\n8\n6\n10\n6\n14\n6\n"
		calls := []cvalueCall{
			{"call cv_ref_empty_i32 x = 7", "39:11", "2\n4\n2\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "66:15", before},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "67:9", before + "3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "71:15", before + "3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "72:9", before + "3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "76:15", before + "3\n20\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "77:9", before + "3\n20\n3\n20\n3\n"},
			{"call cv_ref_arr2 " + in2 + " = 3", "80:15", before + "3\n20\n3\n20\n3\n20\n"},
			{"call cv_mut_arr2 " + in2 + " = " + out2, "81:9", before + "3\n20\n3\n20\n3\n20\n3\n"},
		}
		p := singleCValue("arrays_copy_and_columns", "14.16, 15.5, 21.4, 21.5, 27.1, 27.2", src,
			before+"3\n20\n3\n20\n3\n20\n3\n20\n", calls)
		p.copySizes = []int{8, 8, 8, 1, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8}
		progs = append(progs, p)
	}

	// 15c. Zero-length arrays (14.16, 15.5) copied in an array, slice, list, pool row, map value, column, and payload, and passed as ref []i32.
	{
		const src = `struct Row {
    e: [0]i32
    tag: i32
}

union Box {
    Arr([0]i32)
}

extern "cv_ref_empty_i32" fn ref_empty(xs: ref []i32) -> i32

fn main() {
    var aa: [2][0]i32 = [[], []]
    aa[0] = copy(aa[1])
    aa[1] = copy(aa[1])
    print(ref_empty(aa[1]))
    arena scratch(4096) {
        var sl: [][0]i32 = alloc_filled(mut scratch, 2, [])
        sl[0] = copy(sl[0])
        print(ref_empty(sl[0]))
        var ls: List[[0]i32] = alloc_list(mut scratch, 2)
        append(mut ls, [])
        ls[0] = copy(ls[0])
        print(ref_empty(ls[0]))
        var p: Pool[[0]i32] = alloc_pool(mut scratch, 2)
        let ph = insert(mut p, [])
        p.rows[0] = copy(p.rows[0])
        print(ref_empty(p.rows[0]))
        var m: Map[i32, [0]i32] = alloc_map(mut scratch, 2)
        let old = put(mut m, 1, [])
        m.values[0] = copy(m.values[0])
        print(ref_empty(m.values[0]))
    }
    var cols: soa [2]Row = filled(Row{e: [], tag: 3})
    cols[0].e = copy(cols[1].e)
    print(ref_empty(cols[0].e))
    let bx = Box.Arr([])
    match copy(bx) {
        Box.Arr(v) {
            print(ref_empty(v))
        }
    }
}
`
		calls := []cvalueCall{
			{"call cv_ref_empty_i32 x = 7", "16:11", ""},
			{"call cv_ref_empty_i32 x = 7", "20:15", "7\n"},
			{"call cv_ref_empty_i32 x = 7", "24:15", "7\n7\n"},
			{"call cv_ref_empty_i32 x = 7", "28:15", "7\n7\n7\n"},
			{"call cv_ref_empty_i32 x = 7", "32:15", "7\n7\n7\n7\n"},
			{"call cv_ref_empty_i32 x = 7", "36:11", "7\n7\n7\n7\n7\n"},
			{"call cv_ref_empty_i32 x = 7", "40:19", "7\n7\n7\n7\n7\n7\n"},
		}
		p := singleCValue("zero_length_arrays", "14.16, 15.5, 27.2, 27.4", src,
			"7\n7\n7\n7\n7\n7\n7\n", calls)
		p.copySizes = []int{1, 1, 1, 1, 1, 1, 1, 8}
		progs = append(progs, p)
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

	// 18. bool inside a struct, slices of bool and f32 with NaN and -0.0.
	{
		const src = `struct Mix {
    on: bool
    a: f32
    off: bool
    b: f64
    flags: [2]bool
}

extern "cv_bool_mix" fn bool_mix(m: ref Mix, bs: ref []bool, fs: ref []f32)

fn main() {
    let nan32: f32 = 0.0 / 0.0
    let nan64: f64 = 0.0 / 0.0
    let m = Mix{
        on: true,
        a: nan32,
        off: false,
        b: nan64,
        flags: [false, true],
    }
    let bs: [4]bool = [true, false, true, false]
    let fs: [2]f32 = [nan32, -0.0]
    bool_mix(m, bs, fs)
    print("ok")
}
`
		mBytes := cvHex(cvCat(
			cvBool(true),
			cvF32Bits(0x7fc00000),
			cvBool(false),
			cvF64Bits(0x7ff8000000000000),
			cvBool(false), cvBool(true),
		)...)
		bsBytes := cvHex(cvCat(cvBool(true), cvBool(false), cvBool(true), cvBool(false))...)
		fsBytes := cvHex(cvCat(cvF32Bits(0x7fc00000), cvF32Bits(0x80000000))...)
		calls := []cvalueCall{
			{"call cv_bool_mix " + mBytes + " " + bsBytes + " " + fsBytes + " =", "23:5", ""},
		}
		progs = append(progs, singleCValue("bool_inside_value", "27.1, 27.2, 27.4", src, "ok\n", calls))
	}

	// 19. Order of result and two mut outputs after '=' (27.4).
	{
		const src = `extern "cv_order_out" fn order_out(a: mut i32, b: mut i32) -> i32

fn main() {
    var a: i32 = 1
    var b: i32 = 2
    let r = order_out(mut a, mut b)
    print(r)
    print(a)
    print(b)
}
`
		calls := []cvalueCall{
			{"call cv_order_out " + cvHex(cvI32(1)...) + " " + cvHex(cvI32(2)...) + " = 33 " + cvHex(cvI32(11)...) + " " + cvHex(cvI32(22)...), "6:13", ""},
		}
		progs = append(progs, singleCValue("order_after_eq", "27.4, 18.4", src, "33\n11\n22\n", calls,
			cvalueMisfit{
				name:   "swap_result_first_out",
				body:   "call cv_order_out " + cvHex(cvI32(1)...) + " " + cvHex(cvI32(2)...) + " = 11 " + cvHex(cvI32(33)...) + " " + cvHex(cvI32(22)...) + "\n",
				stdout: "11\n33\n22\n",
				stop:   "",
			},
			cvalueMisfit{
				name:   "swap_result_second_out",
				body:   "call cv_order_out " + cvHex(cvI32(1)...) + " " + cvHex(cvI32(2)...) + " = 22 " + cvHex(cvI32(11)...) + " " + cvHex(cvI32(33)...) + "\n",
				stdout: "22\n11\n33\n",
				stop:   "",
			},
			cvalueMisfit{
				name:   "swap_two_outs",
				body:   "call cv_order_out " + cvHex(cvI32(1)...) + " " + cvHex(cvI32(2)...) + " = 33 " + cvHex(cvI32(22)...) + " " + cvHex(cvI32(11)...) + "\n",
				stdout: "33\n22\n11\n",
				stop:   "",
			},
		))
	}

	// 20. Resource numbers: two open together, none between them, close one and reopen same pointer (new number), mut R.
	{
		const src = `resource Slot

extern "cv_slot_open" fn slot_open() -> Option[Slot]

extern "cv_slot_touch" fn slot_touch(s: mut Slot, want_id: i32)

extern "cv_slot_close" fn slot_close(s: move Slot)

fn main() {
    match slot_open() {
        Some(a) {
            var s1 = move a
            match slot_open() {
                Some(x) {
                    slot_close(move x)
                }
                None {
                    print("none")
                }
            }
            match slot_open() {
                Some(b) {
                    var s2 = move b
                    defer slot_close(move s2)
                    slot_touch(mut s1, 1)
                    slot_close(move s1)
                    match slot_open() {
                        Some(c) {
                            var s3 = move c
                            defer slot_close(move s3)
                            slot_touch(mut s3, 11)
                            print("ok")
                        }
                        None {
                            print("bad")
                        }
                    }
                }
                None {
                    slot_close(move s1)
                }
            }
        }
        None {}
    }
}
`
		calls := []cvalueCall{
			{"call cv_slot_open = #1", "10:11", ""},
			{"call cv_slot_open = none", "13:19", ""},
			{"call cv_slot_open = #2", "21:19", "none\n"},
			{"call cv_slot_touch #1 1 =", "25:21", "none\n"},
			{"call cv_slot_close #1 =", "26:21", "none\n"},
			{"call cv_slot_open = #3", "27:27", "none\n"},
			{"call cv_slot_touch #3 11 =", "31:29", "none\n"},
			{"call cv_slot_close #3 =", "30:35", "none\nok\n"},
			{"call cv_slot_close #2 =", "24:27", "none\nok\n"},
		}
		progs = append(progs, singleCValue("resource_numbers", "27.4, 26", src, "none\nok\n", calls))
	}

	// 21. Extra types: array literal for ref []T, top-level const for ref, ref [2][3]i16, mut [2]Pair, slices of i16/u16/u32/i64/u64/f64, Wide, LibFields, EOF/SIGINT.
	{
		const src = `struct Pair {
    a: i32
    b: i32
}

struct Wide {
    a: i64
    b: u64
    c: f64
}

struct LibFields {
    printf: i32
    sqrt: f64
}

struct EOF {
    v: i32
}

struct SIGINT {
    v: i32
}

let cst_val: i32 = 77

extern "cv_more_types" fn more_types(
    lit: ref []i32,
    cst: ref i32,
    mat: ref [2][3]i16,
    mp: mut [2]Pair,
    s_i16: ref []i16,
    s_u16: ref []u16,
    s_u32: ref []u32,
    s_i64: ref []i64,
    s_u64: ref []u64,
    s_f64: ref []f64,
    w: ref Wide,
    lf: ref LibFields,
    eof_s: ref EOF,
    sig_s: ref SIGINT,
)

fn main() {
    let mat: [2][3]i16 = [[1, 2, 3], [-4, -5, -6]]
    var mp: [2]Pair = [Pair{a: 1, b: 2}, Pair{a: 3, b: 4}]
    let s_i16: [2]i16 = [-10, 20]
    let s_u16: [2]u16 = [100, 65535]
    let s_u32: [2]u32 = [1000, 4294967295]
    let s_i64: [2]i64 = [-10000, 20000]
    let s_u64: [2]u64 = [30000, 18446744073709551615]
    let s_f64: [2]f64 = [1.5, -2.5]
    let w = Wide{a: -99, b: 88, c: 3.5}
    let lf = LibFields{printf: 123, sqrt: 4.5}
    let eof_s = EOF{v: -1}
    let sig_s = SIGINT{v: 2}
    more_types([10, 20], cst_val, mat, mut mp, s_i16, s_u16, s_u32, s_i64, s_u64, s_f64, w, lf, eof_s, sig_s)
    print(mp[0].a)
    print(mp[1].b)
}
`
		args := strings.Join([]string{
			cvHex(cvCat(cvI32(10), cvI32(20))...),
			cvHex(cvI32(77)...),
			cvHex(cvCat(cvI16(1), cvI16(2), cvI16(3), cvI16(-4), cvI16(-5), cvI16(-6))...),
			cvHex(cvCat(cvI32(1), cvI32(2), cvI32(3), cvI32(4))...),
			cvHex(cvCat(cvI16(-10), cvI16(20))...),
			cvHex(cvCat(cvU16(100), cvU16(65535))...),
			cvHex(cvCat(cvU32(1000), cvU32(4294967295))...),
			cvHex(cvCat(cvI64(-10000), cvI64(20000))...),
			cvHex(cvCat(cvU64(30000), cvU64(18446744073709551615))...),
			cvHex(cvCat(cvF64Bits(0x3ff8000000000000), cvF64Bits(0xc004000000000000))...),
			cvHex(cvCat(cvI64(-99), cvU64(88), cvF64Bits(0x400c000000000000))...),
			cvHex(cvCat(cvI32(123), cvF64Bits(0x4012000000000000))...),
			cvHex(cvI32(-1)...),
			cvHex(cvI32(2)...),
		}, " ")
		mpOut := cvHex(cvCat(cvI32(5), cvI32(6), cvI32(7), cvI32(8))...)
		calls := []cvalueCall{
			{"call cv_more_types " + args + " = " + mpOut, "57:5", ""},
		}
		progs = append(progs, singleCValue("more_types", "27.1, 27.2, 27.4, 27.5, 27.6", src, "5\n8\n", calls))
	}

	// 22. Resource declared in a module and used from main.
	{
		const modSrc = `pub resource Res

pub extern "cv_modres_open" fn open_h() -> Option[Res]

pub extern "cv_modres_close" fn close_h(h: move Res)
`
		const mainSrc = `import modres

extern "cv_modres_read" fn read_h(h: ref modres.Res) -> i32

fn main() {
    match modres.open_h() {
        Some(h) {
            var own = move h
            defer modres.close_h(move own)
            print(read_h(own))
        }
        None {}
    }
}
`
		calls := []cvalueCall{
			{"call cv_modres_open = #1", "6:18", ""},
			{"call cv_modres_read #1 = 55", "10:19", ""},
			{"call cv_modres_close #1 =", "9:26", "55\n"},
		}
		progs = append(progs, cvalueProgram{
			name: "module_resource",
			rule: "27.1, 27.4, 27.5, 27.6, 26",
			modules: []programModule{
				{name: "", src: []byte(mainSrc)},
				{name: "modres", src: []byte(modSrc)},
			},
			calls:  calls,
			stdout: "55\n",
		})
	}

	// 23. Whole columns of column arrays and arena column slices (including length 0
	// and fields that are arrays) as ref and mut arguments of C functions (21.10, 27.2).
	{
		const src = `struct Pair {
    a: i32
    b: i32
}

struct Row {
    guard: u8
    ri: i32
    mi: i32
    rf: f32
    mf: f32
    rp: Pair
    mp: Pair
    ra: [2]i16
    ma: [2]i16
    tail: u8
}

extern "cv_slice_nums" fn slice_nums(
    ri: ref []i32,
    mi: mut []i32,
    rf: ref []f32,
    mf: mut []f32,
)

extern "cv_slice_structs_arrays" fn slice_sa(
    rp: ref []Pair,
    mp: mut []Pair,
    ra: ref [][2]i16,
    ma: mut [][2]i16,
)

extern "cv_empty" fn empty(
    ri: ref []i32,
    mi: mut []i32,
    rp: ref []Pair,
    ra: ref [][2]i16,
    s: ref str,
)

fn make_row0() -> Row {
    return Row{
        guard: 77,
        ri: 10,
        mi: 1,
        rf: 1.0,
        mf: 0.5,
        rp: Pair{a: 1, b: 2},
        mp: Pair{a: 5, b: 6},
        ra: [-1, 2],
        ma: [10, 20],
        tail: 88,
    }
}

fn make_row1() -> Row {
    return Row{
        guard: 99,
        ri: -20,
        mi: 2,
        rf: -2.0,
        mf: -0.0,
        rp: Pair{a: 3, b: 4},
        mp: Pair{a: 7, b: 8},
        ra: [-3, 4],
        ma: [30, 40],
        tail: 66,
    }
}

fn main() {
    var arr: soa [2]Row = zeroed()
    arr[0] = make_row0()
    arr[1] = make_row1()
    slice_nums(arr.ri, mut arr.mi, arr.rf, mut arr.mf)
    slice_sa(arr.rp, mut arr.mp, arr.ra, mut arr.ma)
    print(arr[0].guard)
    print(arr[1].guard)
    print(arr[0].ri)
    print(arr[0].mi)
    print(arr[1].mi)
    print(arr[0].mf)
    print(arr[1].mf)
    print(arr[0].mp.a)
    print(arr[1].mp.b)
    print(arr[0].ra[0])
    print(arr[0].ma[0])
    print(arr[1].ma[1])
    print(arr[0].tail)
    print(arr[1].tail)
    print(arr[1].ri)
    print(arr[0].rf)
    print(arr[1].rp.b)
    print(arr[1].ra[1])
    print(arr[0].mp.b)
    print(arr[1].mp.a)
    print(arr[0].ma[1])
    print(arr[1].ma[0])
    var empty_arr: soa [0]Row = zeroed()
    empty(empty_arr.ri, mut empty_arr.mi, empty_arr.rp, empty_arr.ra, "")
    arena mem(1024) {
        var sl: soa []Row = alloc_zeroed(mut mem, 2)
        sl[0] = make_row0()
        sl[1] = make_row1()
        slice_nums(sl.ri, mut sl.mi, sl.rf, mut sl.mf)
        slice_sa(sl.rp, mut sl.mp, sl.ra, mut sl.ma)
        print(sl[0].guard)
        print(sl[1].guard)
        print(sl[0].ri)
        print(sl[0].mi)
        print(sl[1].mi)
        print(sl[0].mf)
        print(sl[1].mf)
        print(sl[0].mp.a)
        print(sl[1].mp.b)
        print(sl[0].ra[0])
        print(sl[0].ma[0])
        print(sl[1].ma[1])
        print(sl[0].tail)
        print(sl[1].tail)
        print(sl[1].ri)
        print(sl[0].rf)
        print(sl[1].rp.b)
        print(sl[1].ra[1])
        print(sl[0].mp.b)
        print(sl[1].mp.a)
        print(sl[0].ma[1])
        print(sl[1].ma[0])
        var empty_sl: soa []Row = alloc_zeroed(mut mem, 0)
        empty(empty_sl.ri, mut empty_sl.mi, empty_sl.rp, empty_sl.ra, "")
    }
}
`
		ri := cvHex(cvCat(cvI32(10), cvI32(-20))...)
		miIn := cvHex(cvCat(cvI32(1), cvI32(2))...)
		miOut := cvHex(cvCat(cvI32(-100), cvI32(200))...)
		rf := cvHex(cvCat(cvF32Bits(0x3f800000), cvF32Bits(0xc0000000))...)
		mfIn := cvHex(cvCat(cvF32Bits(0x3f000000), cvF32Bits(0x80000000))...)
		mfOut := cvHex(cvCat(cvF32Bits(0xbfc00000), cvF32Bits(0x40400000))...)

		rp := cvHex(cvCat(cvI32(1), cvI32(2), cvI32(3), cvI32(4))...)
		mpIn := cvHex(cvCat(cvI32(5), cvI32(6), cvI32(7), cvI32(8))...)
		mpOut := cvHex(cvCat(cvI32(9), cvI32(10), cvI32(11), cvI32(12))...)
		ra := cvHex(cvCat(cvI16(-1), cvI16(2), cvI16(-3), cvI16(4))...)
		maIn := cvHex(cvCat(cvI16(10), cvI16(20), cvI16(30), cvI16(40))...)
		maOut := cvHex(cvCat(cvI16(-10), cvI16(-20), cvI16(-30), cvI16(-40))...)

		numsLine := fmt.Sprintf("call cv_slice_nums %s %s %s %s = %s %s", ri, miIn, rf, mfIn, miOut, mfOut)
		saLine := fmt.Sprintf("call cv_slice_structs_arrays %s %s %s %s = %s %s", rp, mpIn, ra, maIn, mpOut, maOut)
		emptyLine := "call cv_empty x x x x x = x"

		blockOut := "77\n99\n10\n-100\n200\n-1.5\n3\n9\n12\n-1\n-10\n-40\n88\n66\n-20\n1\n4\n4\n10\n11\n-20\n-30\n"
		calls := []cvalueCall{
			{numsLine, "75:5", ""},
			{saLine, "76:5", ""},
			{emptyLine, "100:5", blockOut},
			{numsLine, "105:9", blockOut},
			{saLine, "106:9", blockOut},
			{emptyLine, "130:9", blockOut + blockOut},
		}
		misfits := []cvalueMisfit{
			{
				name:   "wrong_mut_array_col_len",
				body:   cvReplaceCall(calls, 1, fmt.Sprintf("call cv_slice_structs_arrays %s %s %s %s = %s %s", rp, mpIn, ra, maIn, mpOut, cvHex(cvI16(-10)...))),
				stdout: "",
				stop:   "R0601 76:5",
			},
			{
				name:   "nonempty_empty_col",
				body:   cvReplaceCall(calls, 2, "call cv_empty x x x x x = x00"),
				stdout: blockOut,
				stop:   "R0601 100:5",
			},
		}
		progs = append(progs, singleCValue("soa_columns", "21.10, 27.2, 27.4, 27.5", src, blockOut+blockOut, calls, misfits...))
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
	if !anySectionTestListed(allTests, required, suiteVersions, "27") && os.Getenv("CHIDOLI_ALL") != "1" {
		t.Skipf("no test of a 27/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}
	recVer := compilerRecordVersion(allTests, required)
	compBin := buildImpl(t, cmdDir, "chidoli")
	interpBin := buildInterp(t)
	interpRecordsBin := buildInterpRecords(t)
	cFile := testdataLinkPath(t, "cvalues.c")

	rPlain := testRunner{kind: implCompiler, bin: compBin, interp: interpBin, interpRecords: interpRecordsBin, timeout: processTimeout}
	rSan := testRunner{kind: implCompiler, bin: compBin, interp: interpBin, interpRecords: interpRecordsBin, timeout: processTimeout, sanitize: sanitizeUBSan}

	for _, p := range cvaluePrograms() {
		p := p
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCValueModules(t, dir, p.modules)
			hdr := testHeader{kind: expectRun, stdout: p.stdout}
			wantRec := recordHeadForModules(recVer, p.modules) + p.whole()

			// 1. fmt --check on every file (16.4, 15.7).
			for _, m := range p.modules {
				name := "main.chi"
				if m.name != "" {
					name = m.name + ".chi"
				}
				res := rPlain.execCmd(dir, compBin, "fmt", "--check", name)
				if res.exitCode != 0 || res.stderr != "" {
					t.Errorf("rule %s: fmt --check %s failed (exit %d):\n%s", p.rule, name, res.exitCode, res.stderr)
				}
			}

			// 2. check accepts it and lists expected copies (12.7, 15.7).
			resCheck := rPlain.execCmd(dir, compBin, "check", "main.chi")
			if err := rPlain.checkExecOK(resCheck, 0, "check", nil); err != nil {
				t.Errorf("rule %s: check: %v", p.rule, err)
			} else {
				var mods []programModule
				for _, m := range p.modules {
					if m.file == "" {
						if m.name == "" {
							m.file = "main.chi"
						} else {
							m.file = m.name + ".chi"
						}
					}
					mods = append(mods, m)
				}
				if err := checkCopyOutput(resCheck, "main.chi", findProgramCopyCalls(mods), p.copySizes); err != nil {
					t.Errorf("rule %s: check copy list: %v", p.rule, err)
				}
			}

			// 3. run --link without --sanitize.
			resRun := rPlain.execCmd(dir, compBin, "run", "main.chi", "--link", cFile)
			if err := rPlain.checkRuntime(resRun, "main.chi", hdr); err != nil {
				t.Errorf("rule %s: run --link: %v", p.rule, err)
			}

			// 4. run --link with --sanitize.
			resSan := rSan.execCmd(dir, compBin, "run", "main.chi", "--sanitize", "--link", cFile)
			if err := rSan.checkRuntime(resSan, "main.chi", hdr); err != nil {
				t.Errorf("rule %s: run --link --sanitize: %v", p.rule, err)
			}

			// 5. run --record writes exactly the expected lines (27.4).
			resRec := rPlain.recordRun(dir, "main.chi", "--link", cFile)
			if err := rPlain.checkRuntime(resRec, "main.chi", hdr); err != nil {
				t.Errorf("rule %s: run --record: %v", p.rule, err)
			}
			gotRec, err := os.ReadFile(filepath.Join(dir, recordName))
			if err != nil {
				t.Fatalf("rule %s: reading record: %v", p.rule, err)
			}
			if string(gotRec) != wantRec {
				t.Errorf("rule %s: record mismatch (27.4):\n%s", p.rule, diffOutput(wantRec, string(gotRec)))
			}

			// 6. Both compiler and interpreter replay the record with the same output (15.8).
			replayers := rPlain.replayersFor(recVer)
			for _, rp := range replayers {
				resRep := rPlain.replay(rp, dir, "main.chi", recordName)
				if err := rPlain.checkRuntime(resRep, "main.chi", hdr); err != nil {
					t.Errorf("rule %s: %s replay: %v", p.rule, rp.name, err)
				}
			}

			// 7. Cut the record before each call: replay stops with R0601 at call.place after printing call.before (18.4, 27.4).
			head := recordHeadForModules(recVer, p.modules)
			for i, c := range p.calls {
				i, c := i, c
				var cut strings.Builder
				cut.WriteString(head)
				for _, prev := range p.calls[:i] {
					cut.WriteString(prev.line + "\n")
				}
				cutBody := cut.String()
				t.Run(fmt.Sprintf("cut/%d", i), func(t *testing.T) {
					t.Parallel()
					cDir := t.TempDir()
					writeCValueModules(t, cDir, p.modules)
					writeCLIFile(t, filepath.Join(cDir, cutRecordName), cutBody)
					cHdr, err := replayHeader(c.before, "R0601 "+c.place)
					if err != nil {
						t.Fatal(err)
					}
					for _, rp := range replayers {
						res := rPlain.replay(rp, cDir, "main.chi", cutRecordName)
						if err := rPlain.checkRuntime(res, "main.chi", cHdr); err != nil {
							t.Errorf("rule %s: %s cut/%d (%s): %v", p.rule, rp.name, i, c.place, err)
						}
					}
				})
			}

			// 8. Records that do not fit (18.4, 27.4).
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
							if err := checkRefusal(rPlain, res); err != nil {
								t.Errorf("rule %s: %s misfit %s: %v", p.rule, rp.name, mf.name, err)
							}
							continue
						}
						mHdr, err := replayHeader(mf.stdout, mf.stop)
						if err != nil {
							t.Fatal(err)
						}
						if err := rPlain.checkRuntime(res, "main.chi", mHdr); err != nil {
							t.Errorf("rule %s: %s misfit %s: %v", p.rule, rp.name, mf.name, err)
						}
					}
				})
			}
		})
	}
}
