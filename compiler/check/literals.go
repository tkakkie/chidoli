package check

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type literalClass uint8

const (
	unclassified literalClass = iota
	nonLiteral
	integerLiteral
	floatLiteral
)

// Rule 6.3 folds minus only when its operand is directly a numeric token.
func foldedLiteral(n *ast.Unary) *ast.Literal {
	if literal, ok := n.Value.(*ast.Literal); n.Op.Kind == "-" && ok &&
		(literal.Token.Kind == lexer.Integer || literal.Token.Kind == lexer.Float) {
		return literal
	}
	return nil
}

func (c *checker) literalKind(e ast.Expr) literalClass {
	switch n := e.(type) {
	case *ast.Literal:
		switch n.Token.Kind {
		case lexer.Float:
			return floatLiteral
		case lexer.Integer:
			return integerLiteral
		case "true", "false", lexer.String, lexer.Byte:
		default:
			panic("unexpected literal token")
		}
	case *ast.Group, *ast.Unary, *ast.Binary:
		if kind := c.literals[e.ExprID()]; kind != unclassified {
			return kind
		}
		return c.literalChainKind(e)
	case *ast.Name, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral, *ast.Field, *ast.Index, *ast.CaseValue, *ast.Propagate:
	default:
		panic("unexpected expression syntax")
	}
	return nonLiteral
}

func literalOperator(op lexer.Kind) bool {
	switch op {
	case "+", "-", "*", "/", "%", "&", "|", "^":
		return true
	case "==", "!=", "<", "<=", ">", ">=", "<<", ">>", "and", "or":
		return false
	default:
		panic("unexpected binary operator")
	}
}

// Walk the left spine and any group or unary wrappers without growing the Go stack.
// Cache the result while unwinding, including for expressions that are not literals.
func (c *checker) literalChainKind(e ast.Expr) literalClass {
	var inline [8]ast.Expr
	stack := inline[:0]
	kind := nonLiteral
walk:
	for {
		id := e.ExprID()
		if cached := c.literals[id]; cached != unclassified {
			kind = cached
			break
		}
		switch n := e.(type) {
		case *ast.Group:
			stack = append(stack, n)
			e = n.Value
		case *ast.Unary:
			switch n.Op.Kind {
			case "-", "~":
				stack = append(stack, n)
				e = n.Value
			case "not":
				c.literals[id] = nonLiteral
				break walk
			default:
				panic("unexpected unary operator")
			}
		case *ast.Binary:
			if !literalOperator(n.Op.Kind) {
				c.literals[id] = nonLiteral
				break walk
			}
			stack = append(stack, n)
			e = n.Left
		case *ast.Name, *ast.Literal, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral, *ast.Field, *ast.Index, *ast.CaseValue, *ast.Propagate:
			kind = c.literalKind(n)
			break walk
		default:
			panic("unexpected expression syntax")
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		e := stack[i]
		if n, ok := e.(*ast.Binary); ok && kind != nonLiteral {
			right := c.literalKind(n.Right)
			switch {
			case right == nonLiteral:
				kind = nonLiteral
			case right == floatLiteral:
				kind = floatLiteral
			}
		}
		c.literals[e.ExprID()] = kind
	}
	return kind
}

func (c *checker) literalExpr(e ast.Expr, t *checkedType) expression {
	// exhaustiveness: omit *ArrayLiteral *Call *Field *Index *Name *StructLiteral
	// exhaustiveness: omit *CaseValue *Propagate
	switch n := e.(type) {
	case *ast.Group:
		return c.literalExpr(n.Value, t)
	case *ast.Literal:
		return c.recordBodyExpr(n, c.number(n, n.Token, t, false))
	case *ast.Unary:
		if literal := foldedLiteral(n); literal != nil {
			return c.recordBodyExpr(n, c.number(n, literal.Token, t, true))
		}
		arg := c.literalExpr(n.Value, t)
		if arg.bad {
			return arg
		}
		return c.recordBodyExpr(n, c.numericOperator(n.Op, arg))
	case *ast.Binary:
		var inline [8]*ast.Binary
		stack := inline[:0]
		for {
			stack = append(stack, n)
			left, ok := n.Left.(*ast.Binary)
			if !ok {
				break
			}
			n = left
		}
		left := c.literalExpr(n.Left, t)
		for i := len(stack) - 1; i >= 0; i-- {
			n := stack[i]
			right := c.literalExpr(n.Right, t)
			switch {
			case !left.bad && !right.bad:
				left = c.recordBodyExpr(n, c.numericOperator(n.Op, left, right))
			case left.typ == unknown || right.typ == unknown:
				left = invalid()
			default:
				left = expression{typ: t, bad: true}
			}
		}
		return left
	default:
		panic("unexpected literal expression")
	}
}

func (c *checker) number(node ast.Expr, token lexer.Token, t *checkedType, negative bool) expression {
	at := node.Position()
	base := t.underlying()
	var bits uint64
	var fits bool
	switch token.Kind {
	case lexer.Integer:
		magnitude, err := strconv.ParseUint(token.Text, 0, 64)
		if err != nil {
			panic("invalid integer token")
		}
		if base.kind == floatKind {
			text := strconv.FormatUint(magnitude, 10)
			if negative && magnitude != 0 {
				text = "-" + text
			}
			help := "Write `" + text + ".0` for a float"
			if t.kind == distinctKind {
				help += " or a distinct type of one"
			}
			c.error(at, "E4001", "integer literal requires an integer type", help+".")
			return expression{typ: t, bad: true}
		}
		bits = magnitude
		if base.unsigned {
			fits = magnitude>>base.bits == 0
		} else {
			limit := uint64(1) << (base.bits - 1)
			fits = magnitude < limit || negative && magnitude == limit
		}
		if negative {
			bits = -bits
		}
	case lexer.Float:
		if base.kind != floatKind {
			c.error(at, "E4001", "float literal requires a float type", "")
			return expression{typ: t, bad: true}
		}
		f := floatLiteralValue(token.Text, base.bits)
		if negative {
			f = -f
		}
		bits = math.Float64bits(f)
		fits = !math.IsInf(f, 0)
	default:
		panic("unexpected numeric literal token")
	}
	if negative && base.unsigned {
		c.error(at, "E4002", "unary minus requires a signed type", "")
		return invalid()
	}
	if !fits {
		c.error(at, "E4004", "literal out of range", "")
		return invalid()
	}
	return c.scalarLiteral(node, t, bits)
}

// Retain scalar bits for lowering and the range pass in a function body.
func (c *checker) scalarLiteral(node ast.Expr, t *checkedType, bits uint64) expression {
	if !c.constantContext() {
		c.body.expression(node).number = bits
		return expression{typ: t}
	}
	base := t.underlying()
	if base.kind == floatKind {
		return immediate(t, &value{float: math.Float64frombits(bits)})
	}
	if base.unsigned {
		return immediate(t, &value{integer: new(big.Int).SetUint64(bits)})
	}
	return immediate(t, &value{integer: big.NewInt(int64(bits))})
}

// Normalize before ParseFloat limits the exponent. A long run of zeros can
// cancel a large exponent in either direction. Keep all significant digits
// so ParseFloat rounds just once, at the requested width (6.3).
func floatLiteralValue(text string, width int) float64 {
	s := strings.ReplaceAll(text, "_", "")
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		whole, fraction, _ := strings.Cut(s[:i], ".")
		digits := strings.TrimLeft(whole+fraction, "0")
		if digits == "" {
			return 0
		}
		// Atoi saturates on overflow. Beyond this bound even moving
		// the point across the entire token cannot bring the value
		// back into the f64 range.
		exp, _ := strconv.Atoi(s[i+1:])
		limit := len(s) + 400
		exp = max(-limit, min(limit, exp)) + len(digits) - len(fraction) - 1
		s = digits[:1] + "." + digits[1:] + "e" + strconv.Itoa(exp)
	}
	f, _ := strconv.ParseFloat(s, width)
	return f
}
