package check

import (
	"math"
	"math/big"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Saved intervals have already been cut to their type. Signed endpoints use
// sign-extended two's complement. A nil type means no saved refinement.
type integerRange struct {
	low, high uint64
	typ       *checkedType
}

func typeRange(t *checkedType) integerRange {
	if !t.integer() {
		return integerRange{}
	}
	if t.unsigned {
		return integerRange{0, ^uint64(0) >> (64 - t.bits), t}
	}
	sign := uint64(1) << (t.bits - 1)
	return integerRange{-sign, sign - 1, t}
}

func negative(x uint64, t *checkedType) bool { return !t.unsigned && int64(x) < 0 }

func lessInteger(x uint64, xt *checkedType, y uint64, yt *checkedType) bool {
	if nx, ny := negative(x, xt), negative(y, yt); nx != ny {
		return nx
	}
	return x < y
}

func (r integerRange) within(target integerRange) bool {
	return r.typ != nil &&
		!lessInteger(r.low, r.typ, target.low, target.typ) &&
		!lessInteger(target.high, target.typ, r.high, r.typ)
}

func (r integerRange) nonnegative() bool { return r.typ != nil && !negative(r.low, r.typ) }

func (r integerRange) excludesZero() bool {
	return r.typ != nil && (r.nonnegative() && r.low != 0 || negative(r.high, r.typ))
}

func (r integerRange) containsMinusOne() bool {
	return r.typ == nil || negative(r.low, r.typ) && (!negative(r.high, r.typ) || r.high == ^uint64(0))
}

func (r integerRange) cut(target integerRange) integerRange {
	if r.typ == nil || lessInteger(r.high, r.typ, target.low, target.typ) ||
		lessInteger(target.high, target.typ, r.low, r.typ) {
		return target
	}
	if lessInteger(target.low, target.typ, r.low, r.typ) {
		target.low = r.low
	}
	if lessInteger(r.high, r.typ, target.high, target.typ) {
		target.high = r.high
	}
	return target
}

func (c *checker) expressionRange(e ast.Expr) integerRange {
	e = ungroup(e)
	r := c.ranges[e.ExprID()-c.body.fn.ExprStart]
	if r.typ == nil {
		r = typeRange(c.body.expression(e).typ.underlying())
	}
	return r
}

// Scratch storage is reused between operations and functions. No saved
// expression range retains pointers into it.
type rangeArithmetic struct {
	al, ah, bl, bh big.Int
	lo, hi, corner big.Int
	min, max       big.Int
}

func setEndpoint(z *big.Int, value uint64, t *checkedType) {
	if t.unsigned {
		z.SetUint64(value)
	} else {
		z.SetInt64(int64(value))
	}
}

func (w *rangeArithmetic) cut(t integerRange) (integerRange, bool) {
	setEndpoint(&w.min, t.low, t.typ)
	setEndpoint(&w.max, t.high, t.typ)
	if w.hi.Cmp(&w.min) < 0 || w.lo.Cmp(&w.max) > 0 {
		return t, false
	}
	fits := true
	if w.lo.Cmp(&w.min) >= 0 {
		t.low = endpointBits(&w.lo)
	} else {
		fits = false
	}
	if w.hi.Cmp(&w.max) <= 0 {
		t.high = endpointBits(&w.hi)
	} else {
		fits = false
	}
	return t, fits
}

func endpointBits(x *big.Int) uint64 {
	if x.Sign() < 0 {
		return uint64(x.Int64())
	}
	return x.Uint64()
}

func (w *rangeArithmetic) corners(op func(z, x, y *big.Int) *big.Int) {
	op(&w.lo, &w.al, &w.bl)
	w.hi.Set(&w.lo)
	for _, pair := range [3][2]*big.Int{{&w.al, &w.bh}, {&w.ah, &w.bl}, {&w.ah, &w.bh}} {
		op(&w.corner, pair[0], pair[1])
		if w.corner.Cmp(&w.lo) < 0 {
			w.lo.Set(&w.corner)
		}
		if w.corner.Cmp(&w.hi) > 0 {
			w.hi.Set(&w.corner)
		}
	}
}

func rangeRightShift(z, x, y *big.Int) *big.Int {
	// Each endpoint is already cut to at most 64 bits. Every larger
	// right shift has the same floor as a shift by 64.
	return z.Rsh(x, uint(min(y.Uint64(), 64)))
}

func rangeLeftShift(z, x, y *big.Int) *big.Int { return z.Lsh(x, uint(y.Uint64())) }

// signedEndpoint returns the exact sum or difference if it fits in int64,
// or the nearest int64 limit and the direction of the overflow.
func signedEndpoint(x, y int64, subtract bool) (int64, int) {
	if subtract {
		if y > 0 && x < math.MinInt64+y {
			return math.MinInt64, -1
		}
		if y < 0 && x > math.MaxInt64+y {
			return math.MaxInt64, 1
		}
		return x - y, 0
	}
	if y < 0 && x < math.MinInt64-y {
		return math.MinInt64, -1
	}
	if y > 0 && x > math.MaxInt64-y {
		return math.MaxInt64, 1
	}
	return x + y, 0
}

func signedLinearRange(op lexer.Kind, t, a, b integerRange) (integerRange, bool) {
	al, ah, bl, bh := int64(a.low), int64(a.high), int64(b.low), int64(b.high)
	switch op {
	case "-":
		bl, bh = bh, bl
	case "neg":
		al, ah, bl, bh = 0, 0, ah, al
	}
	low, lowOutside := signedEndpoint(al, bl, op != "+")
	high, highOutside := signedEndpoint(ah, bh, op != "+")
	if lowOutside > 0 || highOutside < 0 || low > int64(t.high) || high < int64(t.low) {
		return t, false
	}
	fits := lowOutside == 0 && highOutside == 0 && low >= int64(t.low) && high <= int64(t.high)
	t.low = uint64(max(low, int64(t.low)))
	t.high = uint64(min(high, int64(t.high)))
	return t, fits
}

// arithmeticRange implements the arithmetic rows of 30.1. The bool says
// whether the uncut endpoints fit, for the overflow proof in 30.2.
func (w *rangeArithmetic) arithmeticRange(op lexer.Kind, target, a, b integerRange) (integerRange, bool) {
	if a.typ == nil || b.typ == nil && op != "neg" {
		return target, false
	}
	switch op {
	case "&":
		switch {
		case a.nonnegative() && b.nonnegative():
			target.low, target.high = 0, min(a.high, b.high)
		case a.nonnegative():
			target.low, target.high = 0, a.high
		case b.nonnegative():
			target.low, target.high = 0, b.high
		}
		return target, false
	case "/", "%":
		if !b.excludesZero() {
			return target, false
		}
	case "+", "-", "neg":
		if !target.typ.unsigned {
			return signedLinearRange(op, target, a, b)
		}
	case "*":
		// The product of two signed 32-bit endpoints fits in int64.
		if !target.typ.unsigned && fitsInt32(a.low) && fitsInt32(a.high) && fitsInt32(b.low) && fitsInt32(b.high) {
			al, ah, bl, bh := int64(a.low), int64(a.high), int64(b.low), int64(b.high)
			ll, lh, hl, hh := al*bl, al*bh, ah*bl, ah*bh
			uncut := integerRange{uint64(min(ll, lh, hl, hh)), uint64(max(ll, lh, hl, hh)), target.typ}
			return uncut.cut(target), uncut.within(target)
		}
	case ">>", "<<":
	default:
		panic("unexpected range operator")
	}

	setEndpoint(&w.al, a.low, a.typ)
	setEndpoint(&w.ah, a.high, a.typ)
	if b.typ != nil {
		setEndpoint(&w.bl, b.low, b.typ)
		setEndpoint(&w.bh, b.high, b.typ)
	}
	switch op {
	case "+":
		w.lo.Add(&w.al, &w.bl)
		w.hi.Add(&w.ah, &w.bh)
	case "-":
		w.lo.Sub(&w.al, &w.bh)
		w.hi.Sub(&w.ah, &w.bl)
	case "*":
		w.corners((*big.Int).Mul)
	case "/":
		w.corners((*big.Int).Quo)
	case "%":
		w.lo.Abs(&w.bl)
		w.hi.Abs(&w.bh)
		if w.lo.Cmp(&w.hi) > 0 {
			w.hi.Set(&w.lo)
		}
		// m = max(abs(bl), abs(bh)) - 1.
		w.corner.SetInt64(1)
		w.hi.Sub(&w.hi, &w.corner)
		w.lo.Neg(&w.hi)
		if w.al.Sign() >= 0 {
			w.lo.SetInt64(0)
		} else if w.lo.Cmp(&w.al) < 0 {
			w.lo.Set(&w.al)
		}
		if w.ah.Sign() <= 0 {
			w.hi.SetInt64(0)
		} else if w.hi.Cmp(&w.ah) > 0 {
			w.hi.Set(&w.ah)
		}
	case ">>":
		w.corners(rangeRightShift)
	case "<<": // The caller has proved that the shift amount is in range.
		w.corners(rangeLeftShift)
	default:
		panic("unexpected range arithmetic")
	}
	return w.cut(target)
}

func fitsInt32(n uint64) bool { return int64(n) == int64(int32(n)) }

func (c *checker) nameRange(result expression, t integerRange) integerRange {
	if local := result.local; local != nil {
		if local.binding != nil && !local.mutable && local.binding.Value != nil {
			return c.expressionRange(local.binding.Value)
		}
		if local.rangeProof != nil {
			return local.rangeProof.counter
		}
	} else if result.global != nil {
		if v := c.globals[result.global].value; v != nil && v.integer != nil {
			n := endpointBits(v.integer)
			return integerRange{n, n, t.typ}
		}
	}
	return t
}

func (c *checker) beginRanges() {
	n := len(c.body.expressions)
	if n > cap(c.ranges) {
		c.ranges = make([]integerRange, n, max(n, 2*cap(c.ranges)))
	} else {
		c.ranges = c.ranges[:n]
		clear(c.ranges)
	}
}
