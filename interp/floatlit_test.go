package interp

import (
	"math"
	"math/big"
	"strings"
	"testing"
)

// TestFloatLitRounding checks rule 6.3: a float literal is rounded to the
// nearest value of its type (ties to even), for every literal the lexer
// accepts (2.8), however many digits its parts have.
func TestFloatLitRounding(t *testing.T) {
	zeros := func(n int) string { return strings.Repeat("0", n) }
	// 1 + 2^-24 is halfway between two f32 values; 2^-24 =
	// 0.000000059604644775390625.
	f32Half := "1.000000059604644775390625"
	// 1 + 2^-53 is halfway between two f64 values.
	f64Half := "1.00000000000000011102230246251565404236316680908203125"
	cases := []struct {
		name string
		text string
		neg  bool
		typ  *Type
		want uint64
	}{
		{"long mantissa, long exponent", "0." + zeros(99999) + "1e100000", false, TypeF64, math.Float64bits(1)},
		{"long mantissa, long exponent, f32", "0." + zeros(99999) + "1e100000", false, TypeF32, uint64(math.Float32bits(1))},
		{"long integer part, negative exponent", "1" + zeros(20000) + ".0e-20000", false, TypeF64, math.Float64bits(1)},
		{"many exponent digits", "2.5e" + zeros(30000) + "1", false, TypeF64, math.Float64bits(25)},
		{"many exponent digits, negative", "2_5.0e-" + zeros(30000) + "1", true, TypeF64, math.Float64bits(-2.5)},
		{"exponent beyond int64 underflows to zero", "1.0e-99999999999999999999999", false, TypeF64, 0},
		{"negative zero", "0.0e99999999999999999999", true, TypeF64, math.Float64bits(math.Copysign(0, -1))},
		{"f32 tie to even", f32Half, false, TypeF32, uint64(math.Float32bits(1))},
		{"f32 tie broken by far digit", f32Half + zeros(100000) + "1", false, TypeF32, uint64(math.Float32bits(1) + 1)},
		{"f64 tie to even", f64Half, false, TypeF64, math.Float64bits(1)},
		{"f64 tie broken by far digit", f64Half + zeros(100000) + "1e0", false, TypeF64, math.Float64bits(1) + 1},
		{"f64 tie broken by far digit, shifted", "0." + zeros(200000) + strings.Replace(f64Half, ".", "", 1) + zeros(100000) + "1e200001", false, TypeF64, math.Float64bits(1) + 1},
		{"smallest f64 subnormal", "4.9406564584124654e-324", false, TypeF64, 1},
		{"below half the smallest subnormal", "0." + zeros(400) + "1e77", false, TypeF64, 0},
		{"largest f32", "3.4028234663852886e38", false, TypeF32, uint64(math.Float32bits(math.MaxFloat32))},
	}
	for _, c := range cases {
		got := evalFloatLit(&FloatLitExpr{Text: c.text, Neg: c.neg, Typ: c.typ})
		if got.u != c.want {
			t.Errorf("%s: got bits %#x, want %#x", c.name, got.u, c.want)
		}
	}
}

// TestFloatLitOverflow checks that a literal whose rounded value is infinite
// is reported as such (the compiler rejects it with E4004, rule 6.3).
func TestFloatLitOverflow(t *testing.T) {
	for _, c := range []struct {
		text string
		bits int
	}{
		{"1.0e39", 32},
		{"1.8e308", 64},
		{"0." + strings.Repeat("0", 99999) + "1e100400", 64},
		{"1.0e99999999999999999999999", 64},
	} {
		if _, ok := parseFloatLit(c.text, false, c.bits); ok {
			t.Errorf("%.40s (f%d): not reported as overflowing", c.text, c.bits)
		}
	}
}

// pow2Minus returns the decimal text of 2^a - 2^b - d as a float literal.
func pow2Minus(a, b uint, d int64) string {
	v := new(big.Int).Lsh(big.NewInt(1), a)
	v.Sub(v, new(big.Int).Lsh(big.NewInt(1), b))
	v.Sub(v, big.NewInt(d))
	return v.String() + ".0"
}

// TestFloatLitOverflowCutoff checks the edge of the finite range (6.3): the
// largest finite value is kept, the exact halfway point above it overflows
// (ties to even), and a value just below that point does not.
func TestFloatLitOverflowCutoff(t *testing.T) {
	// The largest f64 is 2^1024 - 2^971, the largest f32 is 2^128 - 2^104;
	// the halfway points above them are 2^1024 - 2^970 and 2^128 - 2^103.
	for _, c := range []struct {
		name string
		text string
		bits int
		want uint64 // bits of the result when it is finite
		ok   bool
	}{
		{"largest f64", "1.7976931348623157e308", 64, 0x7fefffffffffffff, true},
		{"f64 halfway above the largest", pow2Minus(1024, 970, 0), 64, 0, false},
		{"f64 just below the halfway point", pow2Minus(1024, 970, 1), 64, 0x7fefffffffffffff, true},
		{"1.0e308 is finite", "1.0e308", 64, math.Float64bits(1e308), true},
		{"largest f32", "3.4028234663852886e38", 32, uint64(math.Float32bits(math.MaxFloat32)), true},
		{"f32 halfway above the largest", pow2Minus(128, 103, 0), 32, 0, false},
		{"f32 just below the halfway point", pow2Minus(128, 103, 1), 32, uint64(math.Float32bits(math.MaxFloat32)), true},
		{"1.0e38 is finite in f32", "1.0e38", 32, uint64(math.Float32bits(1e38)), true},
	} {
		f, ok := parseFloatLit(c.text, false, c.bits)
		if ok != c.ok {
			t.Errorf("%s: finite = %v, want %v", c.name, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		got := math.Float64bits(f)
		if c.bits == 32 {
			got = uint64(math.Float32bits(float32(f)))
		}
		if got != c.want {
			t.Errorf("%s: got bits %#x, want %#x", c.name, got, c.want)
		}
	}
}

// TestFloatLitExponentClamp checks that an exponent beyond the range of any
// integer type overflows or underflows instead of wrapping around (2.8, 6.3).
func TestFloatLitExponentClamp(t *testing.T) {
	// 2^64 + 1 wraps to 1 in 64 bits.
	const huge = "18446744073709551617"
	for _, bits := range []int{32, 64} {
		if _, ok := parseFloatLit("1.0e"+huge, false, bits); ok {
			t.Errorf("1.0e%s (f%d): not reported as overflowing", huge, bits)
		}
		for _, neg := range []bool{false, true} {
			f, ok := parseFloatLit("1.0e-"+huge, neg, bits)
			if !ok || f != 0 || math.Signbit(f) != neg {
				t.Errorf("1.0e-%s (f%d, neg %v): got %v (ok %v), want a zero with that sign", huge, bits, neg, f, ok)
			}
		}
	}
}

// TestFloatLitTrailingZeros checks that zeros after the last significant
// digit do not break an exact tie (6.3): the literal is rounded to even as
// the tie alone is, however many zeros follow.
func TestFloatLitTrailingZeros(t *testing.T) {
	zeros := strings.Repeat("0", 900)
	// 1 + 2^-53 and 1 + 2^-24, each exactly halfway between two values.
	f64Half := "1.00000000000000011102230246251565404236316680908203125"
	f32Half := "1.000000059604644775390625"
	for _, c := range []struct {
		name string
		text string
		typ  *Type
		want uint64
	}{
		{"f64 tie", f64Half + zeros, TypeF64, math.Float64bits(1)},
		{"f64 tie, exponent form", f64Half + zeros + "e0", TypeF64, math.Float64bits(1)},
		{"f32 tie", f32Half + zeros, TypeF32, uint64(math.Float32bits(1))},
		{"f32 tie, exponent form", f32Half + zeros + "e0", TypeF32, uint64(math.Float32bits(1))},
	} {
		got := evalFloatLit(&FloatLitExpr{Text: c.text, Typ: c.typ})
		if got.u != c.want {
			t.Errorf("%s: got bits %#x, want %#x", c.name, got.u, c.want)
		}
	}
}

// TestFloatLitUnderflow checks that literals smaller than half the smallest
// subnormal round to zero with the literal's sign, for both f32 and f64 (6.3, 22.1).
func TestFloatLitUnderflow(t *testing.T) {
	for _, c := range []struct {
		name string
		text string
		neg  bool
		typ  *Type
		want uint64
	}{
		{"f32 positive underflow", "1.0e-50", false, TypeF32, 0},
		{"f32 negative underflow", "1.0e-50", true, TypeF32, 1 << 31},
		{"f64 positive underflow", "1.0e-350", false, TypeF64, 0},
		{"f64 negative underflow", "1.0e-350", true, TypeF64, 1 << 63},
	} {
		got := evalFloatLit(&FloatLitExpr{Text: c.text, Neg: c.neg, Typ: c.typ})
		if got.u != c.want {
			t.Errorf("%s: got bits %#x, want %#x", c.name, got.u, c.want)
		}
	}
}
