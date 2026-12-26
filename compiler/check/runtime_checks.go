package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type runtimeChecks uint8

const (
	overflowCheck runtimeChecks = 1 << iota
	zeroCheck
	shiftCheck
	conversionCheck
	boundsCheck
)

// Rule 12.10. Plan checks while typing function bodies. Consumers read the
// body's plan after all pending list proofs are resolved.

func (c *checker) runtimeType(e ast.Expr) *checkedType {
	return c.body.expression(ungroup(e)).typ
}

func (c *checker) planExpression(e ast.Expr, result *expression) {
	if !result.known() {
		return
	}
	t := typeRange(result.typ.underlying())
	if t.typ == nil {
		if n, ok := e.(*ast.Call); ok && c.body.Call(n).Builtin.Op == builtin.PoolIndex {
			c.body.checks[n.Callee.Position] = boundsCheck
		}
		return
	}
	var r integerRange
	switch n := e.(type) {
	case *ast.Literal:
		value := c.body.expression(n).number
		r = integerRange{value, value, t.typ}
	case *ast.Name:
		r = c.nameRange(*result, t)
	case *ast.Field:
		if base := c.runtimeType(n.Base); n.Name.Text == "len" && base != nil && base.indexable() {
			r = t
			r.low = 0
			if base.array() && base.length >= 0 {
				r.low, r.high = uint64(base.length), uint64(base.length)
			}
		}
	case *ast.Unary:
		if foldedLiteral(n) != nil {
			value := c.body.expression(n).number
			r = integerRange{value, value, t.typ}
		} else if n.Op.Kind == "-" {
			r = c.planArithmetic(n.Op.Position, "neg", t, c.expressionRange(n.Value), integerRange{})
		}
	case *ast.Binary:
		switch n.Op.Kind {
		case "+", "-", "*", "/", "%", "<<", ">>", "&":
			r = c.planArithmetic(n.Op.Position, n.Op.Kind, t, c.expressionRange(n.Left), c.expressionRange(n.Right))
		}
	case *ast.Call:
		target := c.body.Call(n)
		switch {
		case target.Builtin.Op == builtin.Shift:
			b := c.expressionRange(n.Args[1].Value)
			c.body.checks[n.Callee.Position] = shiftChecks(t, b)
		case target.Builtin.Op == builtin.Select:
			a, b := c.expressionRange(n.Args[1].Value), c.expressionRange(n.Args[2].Value)
			if a.typ != nil && b.typ != nil {
				a, b = a.cut(t), b.cut(t)
				r = a
				if lessInteger(b.low, t.typ, a.low, t.typ) {
					r.low = b.low
				}
				if lessInteger(a.high, t.typ, b.high, t.typ) {
					r.high = b.high
				}
			}
		case target.Conversion.t != nil:
			arg := n.Args[0].Value
			a := c.expressionRange(arg)
			r = a.cut(t)
			from := c.runtimeType(arg)
			var checks runtimeChecks
			if result.typ.integer() && from != nil &&
				(from.kind == floatKind || from.integer() && !a.within(t)) {
				checks = conversionCheck
			}
			c.body.checks[n.Callee.Position] = checks
		}
	case *ast.Group, *ast.Index, *ast.ArrayLiteral, *ast.StructLiteral, *ast.CaseValue, *ast.Propagate:
	default:
		panic("unexpected expression syntax")
	}
	c.ranges[e.ExprID()-c.body.fn.ExprStart] = r
}

// integerConversionLimits reports the guards needed when source and target
// types alone do not guarantee a conversion. Both guards share a stop code.
func integerConversionLimits(to, from *checkedType) (low, high bool) {
	if !to.integer() || !from.integer() {
		return false, false
	}
	target, source := typeRange(to), typeRange(from)
	low = lessInteger(source.low, from, target.low, to)
	high = lessInteger(target.high, to, source.high, from)
	return low, high
}

func (c *checker) planAssignment(n *ast.Assign, left expression) {
	if !left.known() || n.Op.Kind == "=" {
		return
	}
	if left.typ.lanes() {
		c.columnLoop.countValues(3)
	}
	if !c.wideIndex(n.Target) {
		c.columnLoop.countValues(1)
	}
	// The old value of an assignment target always has its type range.
	t := typeRange(left.typ.underlying())
	if t.typ != nil {
		switch op := n.BinaryOp().Kind; op {
		case "+", "-", "*", "/", "%", "<<", ">>":
			c.planArithmetic(n.Op.Position, op, t, t, c.expressionRange(n.Value))
		}
	}
}

func shiftChecks(t, b integerRange) runtimeChecks {
	if b.typ == nil || b.high >= uint64(t.typ.bits) {
		return shiftCheck
	}
	return 0
}

func (c *checker) planArithmetic(at lexer.Position, op lexer.Kind, t, a, b integerRange) integerRange {
	var checks runtimeChecks
	switch op {
	case "+", "-", "*", "neg":
		checks = overflowCheck
	case "/", "%":
		if !b.excludesZero() {
			checks |= zeroCheck
		}
		if !t.typ.unsigned && (a.typ == nil || a.low == t.low) && b.containsMinusOne() {
			checks |= overflowCheck
		}
	case "<<", ">>":
		checks = shiftChecks(t, b)
		if op == "<<" {
			if checks == 0 && b.nonnegative() {
				if _, fits := c.rangeMath.arithmeticRange(op, t, a, b); fits {
					c.body.checks[at] = 0
					return t
				}
			}
			c.body.checks[at] = checks | overflowCheck
			return t // 30.1 gives left shift the type range.
		}
	case "&":
	default:
		panic("unexpected checked operator")
	}
	r, fits := c.rangeMath.arithmeticRange(op, t, a, b)
	if fits && (op == "+" || op == "-" || op == "*" || op == "neg") {
		checks = 0
	}
	if op != "&" {
		c.body.checks[at] = checks
	}
	return r
}
