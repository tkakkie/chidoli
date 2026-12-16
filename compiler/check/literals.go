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

func (c *checker) literalKind(e ast.Expr) literalClass {
	switch n := e.(type) {
	case *ast.Literal:
		switch n.Token.Kind {
		case lexer.Float:
			return floatLiteral
		case lexer.Integer:
			return integerLiteral
		case "true", "false", lexer.String:
		default:
			panic("unexpected literal token")
		}
	case *ast.Group, *ast.Unary, *ast.Binary:
		if kind := c.literals[e.ExprID()]; kind != unclassified {
			return kind
		}
		return c.literalChainKind(e)
	case *ast.Name, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral, *ast.Field, *ast.Index:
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
		case *ast.Name, *ast.Literal, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral, *ast.Field, *ast.Index:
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
	switch n := e.(type) {
	case *ast.Group:
		return c.literalExpr(n.Value, t)
	case *ast.Literal:
		return c.recordBodyExpr(n, c.number(n.Token, n.Token.Position, t, false))
	case *ast.Unary:
		if literal, ok := n.Value.(*ast.Literal); n.Op.Kind == "-" && ok {
			return c.recordBodyExpr(n, c.number(literal.Token, n.Op.Position, t, true))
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
			case left.typ == t && left.bad || right.typ == t && right.bad:
				left = expression{typ: t, bad: true}
			default:
				left = invalid()
			}
		}
		return left
	default:
		panic("unexpected literal expression")
	}
}

func (c *checker) number(token lexer.Token, at lexer.Position, t *checkedType, negative bool) expression {
	text := strings.ReplaceAll(token.Text, "_", "")
	if negative {
		text = "-" + text
	}
	v := &value{}
	var fits bool
	switch token.Kind {
	case lexer.Integer:
		var ok bool
		v.integer, ok = new(big.Int).SetString(text, 0)
		if !ok {
			panic("invalid integer token")
		}
		if t.kind == floatKind {
			c.error(at, "E4001", "integer literal requires an integer type", "Write `"+v.integer.String()+".0` for a float.")
			return expression{typ: t, bad: true}
		}
		fits = integerFits(v.integer, t)
	case lexer.Float:
		if t.kind != floatKind {
			c.error(at, "E4001", "float literal requires a float type", "")
			return expression{typ: t, bad: true}
		}
		v.float, _ = strconv.ParseFloat(text, t.bits)
		fits = !math.IsInf(v.float, 0)
	default:
		panic("unexpected numeric literal token")
	}
	if negative && t.unsigned {
		c.error(at, "E4002", "unary minus requires a signed type", "")
		return invalid()
	}
	if !fits {
		c.error(at, "E4004", "literal out of range", "")
		return invalid()
	}
	return immediate(t, v)
}
