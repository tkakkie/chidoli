package interp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

func assignToBinaryOp(op TokenKind) TokenKind {
	switch op {
	case TokPlusEq:
		return TokPlus
	case TokMinusEq:
		return TokMinus
	case TokStarEq:
		return TokStar
	case TokSlashEq:
		return TokSlash
	case TokPercentEq:
		return TokPercent
	case TokAmpEq:
		return TokAmp
	case TokPipeEq:
		return TokPipe
	case TokCaretEq:
		return TokCaret
	case TokShlEq:
		return TokShl
	case TokShrEq:
		return TokShr
	default:
		panic(fmt.Sprintf("unexpected assign op: %d", op))
	}
}

func evalIntLit(e *IntLitExpr) Value {
	clean := strings.ReplaceAll(e.Text, "_", "")
	base := 10
	if strings.HasPrefix(clean, "0x") {
		base, clean = 16, clean[2:]
	} else if strings.HasPrefix(clean, "0b") {
		base, clean = 2, clean[2:]
	}
	u, err := strconv.ParseUint(clean, base, 64)
	if err != nil {
		failf("bad int literal %q: %v", e.Text, err)
	}
	if e.Neg {
		if u == 1<<63 {
			return Value{u: 1 << 63}
		}
		return Value{u: uint64(-int64(u))}
	}
	return Value{u: u}
}

func evalFloatLit(e *FloatLitExpr) Value {
	switch e.Typ.Prim().Kind {
	case TyF32:
		f, ok := parseFloatLit(e.Text, e.Neg, 32)
		if !ok {
			failf("f32 literal %q is infinite", e.Text)
		}
		return Value{u: uint64(math.Float32bits(float32(f)))}
	case TyF64:
		f, ok := parseFloatLit(e.Text, e.Neg, 64)
		if !ok {
			failf("f64 literal %q is infinite", e.Text)
		}
		return Value{u: math.Float64bits(f)}
	default:
		failf("unexpected float literal type kind: %d", e.Typ.Kind)
		return Value{}
	}
}

// parseFloatLit rounds a float literal of 2.8 (with its folded sign) to the
// nearest value of a float of bitSize bits, ties to even (6.3). It returns
// false when the result is infinite. strconv.ParseFloat alone is not enough:
// it stops reading exponent digits past a few, so a long mantissa with a
// large exponent comes out wrong. The literal is first brought to the form
// 0.D * 10^E, with D starting with a nonzero digit, at most 801 digits of
// it (the 801st standing for all those cut off, so a tie is still seen as
// one, as ParseFloat keeps 800), and E clamped where the result is surely
// zero or infinite.
func parseFloatLit(text string, neg bool, bitSize int) (float64, bool) {
	clean := strings.ReplaceAll(text, "_", "")
	mant, expText := clean, ""
	if i := strings.IndexAny(clean, "eE"); i >= 0 {
		mant, expText = clean[:i], clean[i+1:]
	}
	intPart, fracPart, _ := strings.Cut(mant, ".")
	digits := intPart + fracPart
	first := strings.IndexFunc(digits, func(r rune) bool { return r != '0' })
	sign, zero := "", 0.0
	if neg {
		sign, zero = "-", math.Copysign(0, -1)
	}
	if first < 0 {
		return zero, true
	}
	sig := strings.TrimRight(digits[first:], "0")
	if len(sig) > 800 {
		sig = sig[:800] + "1"
	}
	// The value is 0.sig * 10^(len(intPart) - first + exp).
	const limit = 1 << 40 // far beyond any exponent that is not zero or infinite
	exp := int64(0)
	expNeg := strings.HasPrefix(expText, "-")
	for _, c := range strings.TrimLeft(expText, "+-") {
		if exp < limit {
			exp = exp*10 + int64(c-'0')
		}
	}
	if expNeg {
		exp = -exp
	}
	e10 := int64(len(intPart)-first) + exp
	switch {
	case e10 > 400: // at least 10^400
		return math.Inf(1), false
	case e10 < -400: // below 10^-401, under half the smallest subnormal
		return zero, true
	}
	f, err := strconv.ParseFloat(sign+"0."+sig+"e"+strconv.FormatInt(e10, 10), bitSize)
	if err != nil {
		return f, false
	}
	return f, true
}

func truncateInt(typ *Type, u uint64) Value {
	switch typ.Prim().Kind {
	case TyI8:
		return Value{u: uint64(int64(int8(u)))}
	case TyI16:
		return Value{u: uint64(int64(int16(u)))}
	case TyI32:
		return Value{u: uint64(int64(int32(u)))}
	case TyI64, TyU64:
		return Value{u: u}
	case TyU8:
		return Value{u: u & 0xFF}
	case TyU16:
		return Value{u: u & 0xFFFF}
	case TyU32:
		return Value{u: u & 0xFFFFFFFF}
	default:
		panic(fmt.Sprintf("unexpected integer type kind: %d", typ.Kind))
	}
}

func evalUnaryOp(op TokenKind, pos Pos, typ *Type, v Value) Value {
	typ = typ.Prim()
	switch op {
	case TokNot:
		return boolVal(v.u == 0)
	case TokTilde:
		if typ.IsMask() {
			src := v.bytes()
			dst := make([]byte, len(src))
			for off := 0; off < len(src); off += 4 {
				u := ^binary.LittleEndian.Uint32(src[off:])
				binary.LittleEndian.PutUint32(dst[off:], u)
			}
			return Value{ref: dst}
		}
		return truncateInt(typ, ^v.u)
	case TokMinus:
		if typ.IsVector() || typ.IsLanes() {
			src := v.bytes()
			dst := make([]byte, len(src))
			for off := 0; off < len(src); off += 4 {
				u := binary.LittleEndian.Uint32(src[off:]) ^ (1 << 31)
				binary.LittleEndian.PutUint32(dst[off:], u)
			}
			return Value{ref: dst}
		}
		switch typ.Kind {
		case TyF32:
			return Value{u: uint64(uint32(v.u) ^ (1 << 31))}
		case TyF64:
			return Value{u: v.u ^ (1 << 63)}
		case TyI8, TyI16, TyI32, TyI64:
			x := int64(v.u)
			if x == typ.MinSigned() {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(-x)}
		default:
			panic(fmt.Sprintf("unexpected unary minus type kind: %d", typ.Kind))
		}
	default:
		panic(fmt.Sprintf("unexpected unary op: %d", op))
	}
}

func evalFloatBin[T float32 | float64](op TokenKind, a, b T, toBits func(T) uint64) Value {
	switch op {
	case TokPlus:
		return Value{u: toBits(T(a + b))}
	case TokMinus:
		return Value{u: toBits(T(a - b))}
	case TokStar:
		return Value{u: toBits(T(a * b))}
	case TokSlash:
		return Value{u: toBits(T(a / b))}
	case TokEqEq:
		return boolVal(a == b)
	case TokNotEq:
		return boolVal(a != b)
	case TokLt:
		return boolVal(a < b)
	case TokLtEq:
		return boolVal(a <= b)
	case TokGt:
		return boolVal(a > b)
	case TokGtEq:
		return boolVal(a >= b)
	default:
		panic(fmt.Sprintf("unexpected float binary op: %d", op))
	}
}

// intArith computes a + b, a - b, a * b, a / b or a % b of an integer type
// (6.5). It gives the stop code instead of the value where the operator stops.
func intArith(op TokenKind, typ *Type, lv, rv Value) (Value, string) {
	if typ.IsSigned() {
		a, b := int64(lv.u), int64(rv.u)
		minV, maxV := typ.MinSigned(), typ.MaxSigned()
		switch op {
		case TokPlus:
			if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) || a+b < minV || a+b > maxV {
				return Value{}, "R0101"
			}
			return Value{u: uint64(a + b)}, ""
		case TokMinus:
			if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) || a-b < minV || a-b > maxV {
				return Value{}, "R0101"
			}
			return Value{u: uint64(a - b)}, ""
		case TokStar:
			if a == 0 || b == 0 {
				return Value{u: 0}, ""
			}
			if (a == math.MinInt64 && b == -1) || (b == math.MinInt64 && a == -1) {
				return Value{}, "R0101"
			}
			res := a * b
			if res/a != b || res < minV || res > maxV {
				return Value{}, "R0101"
			}
			return Value{u: uint64(res)}, ""
		case TokSlash, TokPercent:
			if b == 0 {
				return Value{}, "R0102"
			}
			if a == minV && b == -1 {
				return Value{}, "R0101"
			}
			if op == TokSlash {
				return Value{u: uint64(a / b)}, ""
			}
			return Value{u: uint64(a % b)}, ""
		default:
			panic(fmt.Sprintf("unexpected integer arithmetic op: %d", op))
		}
	}
	a, b, maxV := lv.u, rv.u, typ.MaxUnsigned()
	switch op {
	case TokPlus:
		res, carry := bits.Add64(a, b, 0)
		if carry != 0 || res > maxV {
			return Value{}, "R0101"
		}
		return Value{u: res}, ""
	case TokMinus:
		if a < b {
			return Value{}, "R0101"
		}
		return Value{u: a - b}, ""
	case TokStar:
		hi, lo := bits.Mul64(a, b)
		if hi != 0 || lo > maxV {
			return Value{}, "R0101"
		}
		return Value{u: lo}, ""
	case TokSlash, TokPercent:
		if b == 0 {
			return Value{}, "R0102"
		}
		if op == TokSlash {
			return Value{u: a / b}, ""
		}
		return Value{u: a % b}, ""
	default:
		panic(fmt.Sprintf("unexpected integer arithmetic op: %d", op))
	}
}

// checkedArith is a checked_ function (10.8): Some of the result, or None
// where the operator would stop.
func checkedArith(op TokenKind, optTyp *Type, lv, rv Value) Value {
	elem := optTyp.Cases[1].Payload
	res, stop := intArith(op, elem, lv, rv)
	if stop != "" {
		return makeCase(optTyp, 0, Value{})
	}
	return makeCase(optTyp, 1, res)
}

// saturatingArith is a saturating_ function (10.8): the result, or the limit
// of the type nearest to it.
func saturatingArith(op TokenKind, typ *Type, lv, rv Value) Value {
	res, stop := intArith(op, typ, lv, rv)
	if stop == "" {
		return res
	}
	if typ.IsUnsigned() {
		if op == TokMinus {
			return Value{u: 0}
		}
		return Value{u: typ.MaxUnsigned()}
	}
	a, b := int64(lv.u), int64(rv.u)
	var tooLarge bool
	switch op {
	case TokPlus:
		tooLarge = a > 0
	case TokMinus:
		tooLarge = b < 0
	case TokStar:
		tooLarge = (a < 0) == (b < 0)
	default:
		panic(fmt.Sprintf("unexpected saturating op: %d", op))
	}
	if tooLarge {
		return Value{u: uint64(typ.MaxSigned())}
	}
	return Value{u: uint64(typ.MinSigned())}
}

func readF32(b []byte, i int) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
}

func writeF32(b []byte, i int, f float32) {
	binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(f))
}

func evalVecBin(op TokenKind, lt, rt *Type, lv, rv Value) Value {
	switch {
	case lt.IsVector() && rt.IsVector():
		if lt != rt {
			panic(fmt.Sprintf("mismatched vector types in evalVecBin: %s, %s", lt.Name, rt.Name))
		}
		a, b := lv.bytes(), rv.bytes()
		n := len(lt.Fields)
		dst := make([]byte, n*4)
		switch op {
		case TokPlus:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)+readF32(b, i)))
			}
		case TokMinus:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)-readF32(b, i)))
			}
		default:
			panic(fmt.Sprintf("unexpected vector binary op: %d", op))
		}
		return Value{ref: dst}
	case lt.IsVector() && rt.Kind == TyF32:
		a := lv.bytes()
		s := math.Float32frombits(uint32(rv.u))
		n := len(lt.Fields)
		dst := make([]byte, n*4)
		switch op {
		case TokStar:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)*s))
			}
		case TokSlash:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)/s))
			}
		default:
			panic(fmt.Sprintf("unexpected vector-scalar binary op: %d", op))
		}
		return Value{ref: dst}
	case lt.Kind == TyF32 && rt.IsVector():
		s := math.Float32frombits(uint32(lv.u))
		a := rv.bytes()
		n := len(rt.Fields)
		dst := make([]byte, n*4)
		switch op {
		case TokStar:
			for i := range n {
				writeF32(dst, i, float32(s*readF32(a, i)))
			}
		default:
			panic(fmt.Sprintf("unexpected scalar-vector binary op: %d", op))
		}
		return Value{ref: dst}
	default:
		panic(fmt.Sprintf("unexpected vector operand kinds: %d, %d", lt.Kind, rt.Kind))
	}
}

func evalDot(vecTyp *Type, av, bv Value) Value {
	a, b := av.bytes(), bv.bytes()
	n := len(vecTyp.Fields)
	sum := float32(readF32(a, 0) * readF32(b, 0))
	for i := 1; i < n; i++ {
		prod := float32(readF32(a, i) * readF32(b, i))
		sum = float32(sum + prod)
	}
	return Value{u: uint64(math.Float32bits(sum))}
}

func evalCross(av, bv Value) Value {
	a, b := av.bytes(), bv.bytes()
	ax, ay, az := readF32(a, 0), readF32(a, 1), readF32(a, 2)
	bx, by, bz := readF32(b, 0), readF32(b, 1), readF32(b, 2)
	dst := make([]byte, 12)
	writeF32(dst, 0, float32(float32(ay*bz)-float32(az*by)))
	writeF32(dst, 1, float32(float32(az*bx)-float32(ax*bz)))
	writeF32(dst, 2, float32(float32(ax*by)-float32(ay*bx)))
	return Value{ref: dst}
}

func evalSqrt(typ *Type, v Value) Value {
	switch typ.Kind {
	case TyF32:
		x := math.Float32frombits(uint32(v.u))
		return Value{u: uint64(math.Float32bits(float32(math.Sqrt(float64(x)))))}
	case TyF64:
		x := math.Float64frombits(v.u)
		return Value{u: math.Float64bits(math.Sqrt(x))}
	case TyF32x4, TyF32x8:
		src := v.bytes()
		n := int(typ.Len)
		dst := make([]byte, n*4)
		for i := range n {
			x := readF32(src, i)
			writeF32(dst, i, float32(math.Sqrt(float64(x))))
		}
		return Value{ref: dst}
	default:
		panic(fmt.Sprintf("unexpected sqrt type kind: %d", typ.Kind))
	}
}

func writeMaskLane(b []byte, i int, v bool) {
	if v {
		binary.LittleEndian.PutUint32(b[i*4:], 0xffffffff)
	}
}

func evalLanesBin(op TokenKind, typ *Type, lv, rv Value) Value {
	a, b := lv.bytes(), rv.bytes()
	n := int(typ.Len)
	dst := make([]byte, n*4)
	switch op {
	case TokPlus:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)+readF32(b, i)))
		}
	case TokMinus:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)-readF32(b, i)))
		}
	case TokStar:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)*readF32(b, i)))
		}
	case TokSlash:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)/readF32(b, i)))
		}
	case TokEqEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) == readF32(b, i))
		}
	case TokNotEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) != readF32(b, i))
		}
	case TokLt:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) < readF32(b, i))
		}
	case TokLtEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) <= readF32(b, i))
		}
	case TokGt:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) > readF32(b, i))
		}
	case TokGtEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) >= readF32(b, i))
		}
	default:
		panic(fmt.Sprintf("unexpected lanes binary op: %d", op))
	}
	return Value{ref: dst}
}

func evalMaskBin(op TokenKind, lv, rv Value) Value {
	a, b := lv.bytes(), rv.bytes()
	dst := make([]byte, len(a))
	switch op {
	case TokAmp:
		for off := 0; off < len(a); off += 4 {
			u := binary.LittleEndian.Uint32(a[off:]) & binary.LittleEndian.Uint32(b[off:])
			binary.LittleEndian.PutUint32(dst[off:], u)
		}
	case TokPipe:
		for off := 0; off < len(a); off += 4 {
			u := binary.LittleEndian.Uint32(a[off:]) | binary.LittleEndian.Uint32(b[off:])
			binary.LittleEndian.PutUint32(dst[off:], u)
		}
	default:
		panic(fmt.Sprintf("unexpected mask binary op: %d", op))
	}
	return Value{ref: dst}
}

func evalBinaryOp(op TokenKind, pos Pos, lt, rt *Type, lv, rv Value) Value {
	if lt.IsVector() || rt.IsVector() {
		return evalVecBin(op, lt, rt, lv, rv)
	}
	typ := lt.Prim()
	switch {
	case typ.Kind == TyBool:
		switch op {
		case TokEqEq:
			return boolVal(lv.u == rv.u)
		case TokNotEq:
			return boolVal(lv.u != rv.u)
		default:
			panic(fmt.Sprintf("unexpected bool binary op: %d", op))
		}
	case typ.Kind == TyHandle:
		switch op {
		case TokEqEq:
			return boolVal(bytes.Equal(lv.bytes(), rv.bytes()))
		case TokNotEq:
			return boolVal(!bytes.Equal(lv.bytes(), rv.bytes()))
		default:
			panic(fmt.Sprintf("unexpected handle binary op: %d", op))
		}
	case typ.Kind == TyF32:
		return evalFloatBin(op, math.Float32frombits(uint32(lv.u)), math.Float32frombits(uint32(rv.u)),
			func(f float32) uint64 { return uint64(math.Float32bits(f)) })
	case typ.Kind == TyF64:
		return evalFloatBin(op, math.Float64frombits(lv.u), math.Float64frombits(rv.u), math.Float64bits)
	case typ.IsInt():
		switch op {
		case TokPlus, TokMinus, TokStar, TokSlash, TokPercent:
			res, stop := intArith(op, typ, lv, rv)
			if stop == "R0101" {
				stopf(stop, pos, "integer overflow")
			}
			if stop != "" {
				stopf(stop, pos, "division by zero")
			}
			return res
		}
		signed := typ.IsSigned()
		switch op {
		case TokAmp:
			return truncateInt(typ, lv.u&rv.u)
		case TokPipe:
			return truncateInt(typ, lv.u|rv.u)
		case TokCaret:
			return truncateInt(typ, lv.u^rv.u)
		case TokShl:
			if rv.u >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			if signed {
				res := int64(truncateInt(typ, lv.u<<rv.u).u)
				if res>>rv.u != int64(lv.u) {
					stopf("R0101", pos, "shift overflow")
				}
				return Value{u: uint64(res)}
			}
			res := (lv.u << rv.u) & typ.MaxUnsigned()
			if res>>rv.u != lv.u {
				stopf("R0101", pos, "shift overflow")
			}
			return Value{u: res}
		case TokShr:
			if rv.u >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			if signed {
				return Value{u: uint64(int64(lv.u) >> rv.u)}
			}
			return Value{u: lv.u >> rv.u}
		case TokEqEq:
			return boolVal(lv.u == rv.u)
		case TokNotEq:
			return boolVal(lv.u != rv.u)
		case TokLt, TokLtEq, TokGt, TokGtEq:
			var c int
			if signed {
				c = cmpOrdered(int64(lv.u), int64(rv.u))
			} else {
				c = cmpOrdered(lv.u, rv.u)
			}
			switch op {
			case TokLt:
				return boolVal(c < 0)
			case TokLtEq:
				return boolVal(c <= 0)
			case TokGt:
				return boolVal(c > 0)
			default:
				return boolVal(c >= 0)
			}
		default:
			panic(fmt.Sprintf("unexpected integer binary op: %d", op))
		}
	case typ.IsLanes():
		return evalLanesBin(op, typ, lv, rv)
	case typ.IsMask():
		return evalMaskBin(op, lv, rv)
	default:
		panic(fmt.Sprintf("unexpected binary op type kind: %d", typ.Kind))
	}
}

func cmpOrdered[T int64 | uint64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func boolVal(b bool) Value {
	if b {
		return Value{u: 1}
	}
	return Value{u: 0}
}

func evalConv(from, to *Type, v Value, pos Pos) Value {
	// A conversion between a distinct type and its base type keeps the value
	// and never stops (5.15).
	if from.Prim() == to.Prim() {
		return v
	}
	if from.IsInt() && to.IsInt() {
		if from.IsSigned() && to.IsSigned() {
			x := int64(v.u)
			if x < to.MinSigned() || x > to.MaxSigned() {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: uint64(x)}
		}
		if from.IsSigned() && to.IsUnsigned() {
			x := int64(v.u)
			if x < 0 || uint64(x) > to.MaxUnsigned() {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: uint64(x)}
		}
		if from.IsUnsigned() && to.IsSigned() {
			if v.u > uint64(to.MaxSigned()) {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: v.u}
		}
		if v.u > to.MaxUnsigned() {
			stopf("R0104", pos, "conversion out of range")
		}
		return Value{u: v.u}
	}
	if from.IsInt() && to.IsFloat() {
		if from.IsSigned() {
			if to.Kind == TyF32 {
				return Value{u: uint64(math.Float32bits(float32(int64(v.u))))}
			}
			return Value{u: math.Float64bits(float64(int64(v.u)))}
		}
		if to.Kind == TyF32 {
			return Value{u: uint64(math.Float32bits(float32(v.u)))}
		}
		return Value{u: math.Float64bits(float64(v.u))}
	}
	if from.IsFloat() && to.IsInt() {
		var f float64
		if from.Kind == TyF32 {
			f = float64(math.Float32frombits(uint32(v.u)))
		} else {
			f = math.Float64frombits(v.u)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			stopf("R0104", pos, "float conversion out of range")
		}
		t := math.Trunc(f)
		switch to.Kind {
		case TyI8, TyI16, TyI32:
			if t < float64(to.MinSigned()) || t > float64(to.MaxSigned()) {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(int64(t))}
		case TyI64:
			if t < -9223372036854775808.0 || t >= 9223372036854775808.0 {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(int64(t))}
		case TyU8, TyU16, TyU32:
			if t < 0 || t > float64(to.MaxUnsigned()) {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(t)}
		case TyU64:
			if t < 0 || t >= 18446744073709551616.0 {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(t)}
		default:
			panic(fmt.Sprintf("unexpected integer target kind: %d", to.Kind))
		}
	}
	if from.Kind == TyF64 && to.Kind == TyF32 {
		return Value{u: uint64(math.Float32bits(float32(math.Float64frombits(v.u))))}
	}
	if from.Kind == TyF32 && to.Kind == TyF64 {
		return Value{u: math.Float64bits(float64(math.Float32frombits(uint32(v.u))))}
	}
	panic(fmt.Sprintf("unexpected conversion %d -> %d", from.Kind, to.Kind))
}
