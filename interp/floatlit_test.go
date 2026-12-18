package interp

import (
	"math"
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
