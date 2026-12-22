package interp

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestVectorLayouts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		typ    *Type
		size   int64
		align  int64
		fields []string
	}{
		{TypeVec2, 8, 4, []string{"x", "y"}},
		{TypeVec3, 12, 4, []string{"x", "y", "z"}},
		{TypeVec4, 16, 4, []string{"x", "y", "z", "w"}},
	}
	for _, c := range cases {
		if c.typ.Size != c.size || c.typ.Align != c.align {
			t.Errorf("%s: size=%d align=%d, want %d/%d", c.typ.Name, c.typ.Size, c.typ.Align, c.size, c.align)
		}
		if len(c.typ.Fields) != len(c.fields) {
			t.Fatalf("%s: %d fields, want %d", c.typ.Name, len(c.typ.Fields), len(c.fields))
		}
		for i, name := range c.fields {
			f := c.typ.Fields[i]
			if f.Name != name || f.Type != TypeF32 || f.Offset != int64(i)*4 {
				t.Errorf("%s field %d: got {%s, %s, %d}, want {%s, f32, %d}",
					c.typ.Name, i, f.Name, f.Type.Name, f.Offset, name, i*4)
			}
		}
	}
}

func TestVectorAndSwizzleFrameCosts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		fn   string
		want int64
	}{
		{
			name: "swizzle_of_place",
			// 256 + param v(12) + ret(8) + expr v.yx(8) (v excluded as place receiver)
			src:  "fn f(v: Vec3) -> Vec2 {\n    return v.yx\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 12 + 8 + 8,
		},
		{
			name: "field_of_swizzle",
			// 256 + param v(12) + ret(4) + v.zzz(12) + v.zzz.y(4) (v excluded; v.zzz is not a place)
			src:  "fn f(v: Vec3) -> f32 {\n    return v.zzz.y\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 12 + 4 + 12 + 4,
		},
		{
			name: "swizzle_of_non_place",
			// 256 + ret(8) + make()(12) + make().yx(8)
			src:  "fn make() -> Vec3 {\n    return Vec3{x: 1.0, y: 2.0, z: 3.0}\n}\nfn f() -> Vec2 {\n    return make().yx\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 8 + 12 + 8,
		},
		{
			name: "swizzle_of_indexed_place",
			// 256 + param a(24) + param i(8) + ret(8) + i(8) + a[i].xy(8) (a[i] excluded)
			src:  "fn f(a: [2]Vec3, i: i64) -> Vec2 {\n    return a[i].xy\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 24 + 8 + 8 + 8 + 8,
		},
		{
			name: "swizzle_as_ref_arg",
			// 256 + param v(12) + ref arg overhead(16) + v.xy(8) (v excluded; v.xy is not a place)
			src:  "fn take(p: ref Vec2) {}\nfn f(v: Vec3) {\n    take(v.xy)\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 12 + 16 + 8,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cp := mustCheck(t, c.src)
			var found *FnDecl
			for _, fn := range cp.Program.Funcs {
				if fn.Name == c.fn {
					found = fn
					break
				}
			}
			if found == nil {
				t.Fatalf("function %q not found", c.fn)
			}
			if found.FrameCost != c.want {
				t.Errorf("FrameCost = %d, want %d", found.FrameCost, c.want)
			}
		})
	}
}

func TestInt64ToF32SingleRounding(t *testing.T) {
	t.Parallel()
	// Near 2^54, f32 ULP is 2^31 and half-ULP is 2^30.
	// low = 2^54 + 2^31 (odd LSB in f32), mid = low + 2^30.
	// mid - 1 would double-round via f64 (ULP 4) up to mid, then ties-to-even up to low + 2^31.
	// Single rounding must round mid - 1 down to low.
	const (
		iLow  int64 = (1 << 54) + (1 << 31)
		iMid  int64 = iLow + (1 << 30)
		iHigh int64 = iLow + (1 << 31)
	)
	for _, c := range []struct {
		name string
		in   int64
		want float32
	}{
		{"i64 just below tie", iMid - 1, float32(iLow)},
		{"i64 exact tie to even", iMid, float32(iHigh)},
		{"i64 just above tie", iMid + 1, float32(iHigh)},
		{"neg i64 just above -tie", -(iMid - 1), -float32(iLow)},
		{"neg i64 exact -tie to even", -iMid, -float32(iHigh)},
	} {
		got := evalConv(TypeI64, TypeF32, Value{u: uint64(c.in)}, Pos{})
		wantBits := uint64(math.Float32bits(c.want))
		if got.u != wantBits {
			t.Errorf("%s: got bits %#x, want %#x", c.name, got.u, wantBits)
		}
	}

	// Near 2^63, f32 ULP is 2^40 and half-ULP is 2^39.
	const (
		uLow  uint64 = (1 << 63) + (1 << 40)
		uMid  uint64 = uLow + (1 << 39)
		uHigh uint64 = uLow + (1 << 40)
	)
	for _, c := range []struct {
		name string
		in   uint64
		want float32
	}{
		{"u64 just below tie", uMid - 1, float32(uLow)},
		{"u64 exact tie to even", uMid, float32(uHigh)},
		{"u64 just above tie", uMid + 1, float32(uHigh)},
	} {
		got := evalConv(TypeU64, TypeF32, Value{u: c.in}, Pos{})
		wantBits := uint64(math.Float32bits(c.want))
		if got.u != wantBits {
			t.Errorf("%s: got bits %#x, want %#x", c.name, got.u, wantBits)
		}
	}
}

func TestSwizzleBorrowAndUninitWatch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "swizzle_conflicts_with_mut_field",
			src: `fn push(x: mut f32, by: Vec2) {
    x += by.x
}

fn main() {
    var v = Vec3{x: 1.0, y: 2.0, z: 3.0}
    push(mut v.x, v.yz)
}
`,
			wantMsg: "read of place with pending mut borrow",
		},
		{
			name: "swizzle_ref_conflicts_with_mut_field",
			src: `fn push(x: mut f32, by: ref Vec2) {
    x += by.x
}

fn main() {
    var v = Vec3{x: 1.0, y: 2.0, z: 3.0}
    push(mut v.x, v.yz)
}
`,
			wantMsg: "read of place with pending mut borrow",
		},
		{
			name: "swizzle_of_uninit_vec",
			src: `fn main() {
    var v: Vec3
    let w = v.xy
    print(w.x)
}
`,
			wantMsg: "read of uninitialized memory",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, stop, _ := runCollect(t, c.src)
			if stop == nil || !stop.IsInternal {
				t.Fatalf("got stop=%+v, want internal error %q", stop, c.wantMsg)
			}
			if !strings.Contains(stop.Msg, c.wantMsg) {
				t.Fatalf("got internal error %q, want substring %q", stop.Msg, c.wantMsg)
			}
		})
	}
}

func TestVectorUnexpectedKindPanics(t *testing.T) {
	t.Parallel()
	expectPanic := func(name, want string, fn func()) {
		t.Helper()
		defer func() {
			if got := fmt.Sprint(recover()); !strings.HasPrefix(got, want) {
				t.Errorf("%s: panic %q, want %q", name, got, want)
			}
		}()
		fn()
	}
	expectPanic("VectorTypeOfLen", "unexpected vector length: 5", func() { VectorTypeOfLen(5) })
	expectPanic("evalVecBin_vec_vec", "unexpected vector binary op", func() { evalVecBin(TokStar, TypeVec2, TypeVec2, zeroVal(TypeVec2), zeroVal(TypeVec2)) })
	expectPanic("evalVecBin_vec_mismatch", "mismatched vector types", func() { evalVecBin(TokPlus, TypeVec2, TypeVec3, zeroVal(TypeVec2), zeroVal(TypeVec3)) })
	expectPanic("evalVecBin_vec_scalar", "unexpected vector-scalar binary op", func() { evalVecBin(TokPlus, TypeVec2, TypeF32, zeroVal(TypeVec2), Value{}) })
	expectPanic("evalVecBin_scalar_vec", "unexpected scalar-vector binary op", func() { evalVecBin(TokSlash, TypeF32, TypeVec2, Value{}, zeroVal(TypeVec2)) })
	expectPanic("evalSqrt_int", "unexpected sqrt type kind", func() { evalSqrt(TypeI32, Value{}) })
	expectPanic("checkMulDiv_nonlit_left", "checkMulDiv requires", func() {
		c := &checker{}
		c.checkMulDiv(&BinaryExpr{
			Op:    TokStar,
			Left:  &IdentExpr{Name: "v"},
			Right: &FloatLitExpr{Text: "2.0"},
		}, nil)
	})
	expectPanic("checkMulDiv_lit_both", "checkMulDiv requires", func() {
		c := &checker{}
		c.checkMulDiv(&BinaryExpr{
			Op:    TokStar,
			Left:  &FloatLitExpr{Text: "2.0"},
			Right: &FloatLitExpr{Text: "3.0"},
		}, nil)
	})
}

func vecVal(fs ...float32) Value {
	b := make([]byte, len(fs)*4)
	for i, f := range fs {
		writeF32(b, i, f)
	}
	return Value{ref: b}
}

func TestEvalDotExact(t *testing.T) {
	t.Parallel()
	// Exact binary32 arithmetic (ties to even):
	// f32(0.2) = 13421773*2^-26, f32(0.3) = 20132660*2^-26,
	// f32(0.4) = 26843546*2^-26, f32(0.7) = 11744051*2^-24.
	// Left-to-right Vec3:
	//   f32(0.2) + f32(0.3) = 33554433*2^-26 -> 0.5 (33554432*2^-26)
	//   0.5 + f32(0.4) = 60397978*2^-26 = 15099494.5*2^-24 -> 15099494*2^-24 (0x3f666666).
	//   (Other addition orders give 0x3f666667.)
	// Left-to-right Vec4:
	//   15099494*2^-24 + 11744051*2^-24 = 26843545*2^-24 = 13421772.5*2^-23
	//   -> 13421772*2^-23 (0x3fcccccc).
	//   (Pairwise gives 0x3fcccccd; reverse gives 0x3fccccce.)
	// Unfused Vec2:
	//   f32(1.1*1.1) + f32(1.1*-1.1) = p + (-p) = +0.0 (0x00000000).
	//   (Fused multiply-add is nonzero because 1.1*1.1 is not exact in f32.)
	cases := []struct {
		name     string
		typ      *Type
		a, b     []float32
		wantBits uint32
	}{
		{
			name:     "vec3_left_to_right_order",
			typ:      TypeVec3,
			a:        []float32{0.2, 0.3, 0.4},
			b:        []float32{1.0, 1.0, 1.0},
			wantBits: 0x3f666666,
		},
		{
			name:     "vec4_left_to_right_order",
			typ:      TypeVec4,
			a:        []float32{0.2, 0.3, 0.4, 0.7},
			b:        []float32{1.0, 1.0, 1.0, 1.0},
			wantBits: 0x3fcccccc,
		},
		{
			name:     "vec2_unfused",
			typ:      TypeVec2,
			a:        []float32{1.1, 1.1},
			b:        []float32{1.1, -1.1},
			wantBits: 0x00000000,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := evalDot(c.typ, vecVal(c.a...), vecVal(c.b...))
			if uint32(got.u) != c.wantBits {
				t.Errorf("evalDot(%v, %v) bits = %#08x (%v), want %#08x (%v)",
					c.a, c.b, uint32(got.u), math.Float32frombits(uint32(got.u)),
					c.wantBits, math.Float32frombits(c.wantBits))
			}
		})
	}
}

func TestEvalCrossExact(t *testing.T) {
	t.Parallel()
	// (1, 2, 3) x (4, 5, 7) = (2*7 - 3*5, 3*4 - 1*7, 1*5 - 2*4) = (-1, 5, -3).
	cases := []struct {
		name     string
		a, b     [3]float32
		wantBits [3]uint32
	}{
		{
			name:     "123_cross_457",
			a:        [3]float32{1.0, 2.0, 3.0},
			b:        [3]float32{4.0, 5.0, 7.0},
			wantBits: [3]uint32{0xbf800000, 0x40a00000, 0xc0400000},
		},
		{
			name:     "457_cross_123",
			a:        [3]float32{4.0, 5.0, 7.0},
			b:        [3]float32{1.0, 2.0, 3.0},
			wantBits: [3]uint32{0x3f800000, 0xc0a00000, 0x40400000},
		},
		{
			// Unfused: f32(1.1*1.1) - f32(1.1*1.1) = +0.0 (fused multiply-add is nonzero).
			name:     "1.1_self_unfused",
			a:        [3]float32{1.1, 1.1, 0.0},
			b:        [3]float32{1.1, 1.1, 0.0},
			wantBits: [3]uint32{0x00000000, 0x00000000, 0x00000000},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := evalCross(vecVal(c.a[:]...), vecVal(c.b[:]...))
			for i := range 3 {
				gb := math.Float32bits(readF32(got.bytes(), i))
				if gb != c.wantBits[i] {
					t.Errorf("component %d: got %#08x (%v), want %#08x (%v)",
						i, gb, math.Float32frombits(gb),
						c.wantBits[i], math.Float32frombits(c.wantBits[i]))
				}
			}
		})
	}
}

func TestEvalVecDivExact(t *testing.T) {
	t.Parallel()
	// 41.0 / 41.0 is exactly 1.0 (0x3f800000); multiplying by f32(1.0 / 41.0)
	// gives 0x3f7fffff.
	cases := []struct {
		name     string
		typ      *Type
		v        []float32
		s        float32
		wantBits uint32
	}{
		{"vec2_41_div_41", TypeVec2, []float32{41.0, 41.0}, 41.0, 0x3f800000},
		{"vec3_41_div_41", TypeVec3, []float32{41.0, 41.0, 41.0}, 41.0, 0x3f800000},
		{"vec4_41_div_41", TypeVec4, []float32{41.0, 41.0, 41.0, 41.0}, 41.0, 0x3f800000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sVal := Value{u: uint64(math.Float32bits(c.s))}
			got := evalVecBin(TokSlash, c.typ, TypeF32, vecVal(c.v...), sVal)
			for i := range c.v {
				gb := math.Float32bits(readF32(got.bytes(), i))
				if gb != c.wantBits {
					t.Errorf("component %d: got %#08x (%v), want %#08x (%v)",
						i, gb, math.Float32frombits(gb),
						c.wantBits, math.Float32frombits(c.wantBits))
				}
			}
		})
	}
}

func TestVectorScalarLiteralTyping(t *testing.T) {
	t.Parallel()
	// Rule 22.4: the scalar literal operand of v * 2.0, v / 2.0, and 2.0 * v
	// is typed as f32, both without an expected type and with an expected
	// vector type on the whole expression.
	cases := []struct {
		name    string
		stmt    string
		litLeft bool
		wantOut string
	}{
		{
			name:    "v_mul_lit_untyped",
			stmt:    "let r = v * 2.0",
			litLeft: false,
			wantOut: "6\n8\n",
		},
		{
			name:    "v_div_lit_untyped",
			stmt:    "let r = v / 2.0",
			litLeft: false,
			wantOut: "1.5\n2\n",
		},
		{
			name:    "v_mul_lit_vec_expected",
			stmt:    "let r: Vec2 = v * 2.0",
			litLeft: false,
			wantOut: "6\n8\n",
		},
		{
			name:    "v_div_lit_vec_expected",
			stmt:    "let r: Vec2 = v / 2.0",
			litLeft: false,
			wantOut: "1.5\n2\n",
		},
		{
			name:    "lit_mul_v_untyped",
			stmt:    "let r = 2.0 * v",
			litLeft: true,
			wantOut: "6\n8\n",
		},
		{
			name:    "lit_mul_v_vec_expected",
			stmt:    "let r: Vec2 = 2.0 * v",
			litLeft: true,
			wantOut: "6\n8\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := "fn main() {\n    let v = Vec2{x: 3.0, y: 4.0}\n    " + c.stmt + "\n    print(r.x)\n    print(r.y)\n}\n"
			cp := mustCheck(t, src)
			mainFn := cp.Program.Funcs[0]
			ld, ok := mainFn.Body.Stmts[1].(*LetDecl)
			if !ok {
				t.Fatalf("stmt[1] = %T, want *LetDecl", mainFn.Body.Stmts[1])
			}
			bin, ok := ld.Init.(*BinaryExpr)
			if !ok {
				t.Fatalf("init = %T, want *BinaryExpr", ld.Init)
			}
			if bin.Typ != TypeVec2 {
				t.Errorf("binary expr type = %v, want Vec2", bin.Typ)
			}
			var litExpr Expr = bin.Right
			if c.litLeft {
				litExpr = bin.Left
			}
			fl, ok := litExpr.(*FloatLitExpr)
			if !ok {
				t.Fatalf("literal operand = %T, want *FloatLitExpr", litExpr)
			}
			if fl.Typ != TypeF32 {
				t.Errorf("literal %q type = %v, want f32", fl.Text, fl.Typ)
			}
			out, stop, _ := runCollect(t, src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != c.wantOut {
				t.Errorf("output = %q, want %q", out, c.wantOut)
			}
		})
	}
}

func TestUserStructShadowsPredeclaredVec(t *testing.T) {
	t.Parallel()
	// A v0.0.4 program may declare its own struct, union, or distinct type
	// named Vec2/Vec3/Vec4; resolveType must resolve every declaration of the
	// program before the predeclared vector types.
	cases := []struct {
		name string
	}{
		{"Vec2"},
		{"Vec3"},
		{"Vec4"},
	}
	for _, c := range cases {
		t.Run("struct_"+c.name, func(t *testing.T) {
			src := "struct " + c.name + " {\n    a: i64\n    b: i64\n}\n\n" +
				"fn sum(p: " + c.name + ") -> i64 {\n    return p.a + p.b\n}\n\n" +
				"fn main() {\n    let p = " + c.name + "{a: 3, b: 4}\n    print(sum(p))\n}\n"
			cp := mustCheckAllowShadow(t, src)
			var sumFn *FnDecl
			for _, fn := range cp.Program.Funcs {
				if fn.Name == "sum" {
					sumFn = fn
					break
				}
			}
			if sumFn == nil {
				t.Fatalf("function sum not found")
			}
			pt := sumFn.ParamTypes[0]
			if pt.IsVector() {
				t.Fatalf("param type resolved to predeclared vector %s instead of user struct", pt.Name)
			}
			if len(pt.Fields) != 2 || pt.Fields[0].Name != "a" || pt.Fields[0].Type != TypeI64 ||
				pt.Fields[1].Name != "b" || pt.Fields[1].Type != TypeI64 {
				t.Fatalf("unexpected resolved struct fields: %+v", pt.Fields)
			}
			out, stop, _ := runCheckedCollect(cp)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != "7\n" {
				t.Errorf("output = %q, want %q", out, "7\n")
			}
		})
		t.Run("union_"+c.name, func(t *testing.T) {
			src := "union " + c.name + " {\n    A(i64)\n    B\n}\n\n" +
				"fn ask(p: " + c.name + ") -> i64 {\n    match p {\n        " + c.name + ".A(n) {\n            return n\n        }\n        " + c.name + ".B {\n            return 0\n        }\n    }\n}\n\n" +
				"fn main() {\n    let p = " + c.name + ".A(9)\n    print(ask(p))\n}\n"
			cp := mustCheckAllowShadow(t, src)
			var askFn *FnDecl
			for _, fn := range cp.Program.Funcs {
				if fn.Name == "ask" {
					askFn = fn
					break
				}
			}
			if askFn == nil {
				t.Fatalf("function ask not found")
			}
			pt := askFn.ParamTypes[0]
			if pt.IsVector() || pt.Kind != TyUnion {
				t.Fatalf("param type resolved to %s (kind=%d), want user union", pt.Name, pt.Kind)
			}
			out, stop, _ := runCheckedCollect(cp)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != "9\n" {
				t.Errorf("output = %q, want %q", out, "9\n")
			}
		})
		t.Run("distinct_"+c.name, func(t *testing.T) {
			src := "type " + c.name + " = distinct f32\n\n" +
				"fn val(p: " + c.name + ") -> f32 {\n    return f32(p)\n}\n\n" +
				"fn main() {\n    let p = " + c.name + "(2.5)\n    print(val(p))\n}\n"
			cp := mustCheckAllowShadow(t, src)
			var valFn *FnDecl
			for _, fn := range cp.Program.Funcs {
				if fn.Name == "val" {
					valFn = fn
					break
				}
			}
			if valFn == nil {
				t.Fatalf("function val not found")
			}
			pt := valFn.ParamTypes[0]
			if pt.IsVector() || pt.Kind != TyDistinct || pt.Base != TypeF32 {
				t.Fatalf("param type resolved to %s (kind=%d, base=%v), want distinct f32", pt.Name, pt.Kind, pt.Base)
			}
			out, stop, _ := runCheckedCollect(cp)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != "2.5\n" {
				t.Errorf("output = %q, want %q", out, "2.5\n")
			}
		})
	}
}

func TestSwizzleChainEvalOnceAndOrder(t *testing.T) {
	t.Parallel()
	// Rule 22.6: make() is evaluated once, then .wzyx -> (4,3,2,1), then .ywwx -> (3,1,1,4);
	// the same chain from a variable produces the same components.
	src := `fn make() -> Vec4 {
    print(9)
    return Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}
}

fn main() {
    let a = make().wzyx.ywwx
    print(a.x)
    print(a.y)
    print(a.z)
    print(a.w)
    let v = Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}
    let b = v.wzyx.ywwx
    print(b.x)
    print(b.y)
    print(b.z)
    print(b.w)
}
`
	out, stop, _ := runCollect(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "9\n3\n1\n1\n4\n3\n1\n1\n4\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestMathBuiltinsFromProgram(t *testing.T) {
	t.Parallel()
	// Rule 22.1, 22.5: dot and cross argument order, sqrt(-0.0), and sqrt of subnormal f32 and f64.
	src := `fn first2() -> Vec2 {
    print(10)
    return Vec2{x: 1.0, y: 2.0}
}

fn second2() -> Vec2 {
    print(20)
    return Vec2{x: 3.0, y: 5.0}
}

fn first3() -> Vec3 {
    print(30)
    return Vec3{x: 1.0, y: 2.0, z: 3.0}
}

fn second3() -> Vec3 {
    print(40)
    return Vec3{x: 4.0, y: 5.0, z: 7.0}
}

fn main() {
    print(dot(first2(), second2()))
    let c = cross(first3(), second3())
    print(c.x)
    print(c.y)
    print(c.z)
    let nz32: f32 = -0.0
    print(sqrt(nz32))
    print(sqrt(-0.0))
    let sub32: f32 = 2.80259693e-45
    print(sqrt(sub32))
    let sub64: f64 = 1.9762625833649862e-323
    print(sqrt(sub64))
}
`
	out, stop, _ := runCollect(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	// dot((1,2),(3,5)) = 13; cross((1,2,3),(4,5,7)) = (-1, 5, -3) (swapped would be (1,-5,3));
	// sqrt(-0.0) = -0; sqrt(2^-148) = 2^-74 = 5.29395592e-23; sqrt(2^-1072) = 2^-536 = 4.445517498970155e-162.
	want := "10\n20\n13\n30\n40\n-1\n5\n-3\n-0\n-0\n5.29395592e-23\n4.445517498970155e-162\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
