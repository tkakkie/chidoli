package check

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Cache classification since the parser represents long operator chains
// as left-associated trees.
func (c *checker) literalKind(e ast.Expr) lexer.Kind {
	if kind, ok := c.literals[e]; ok {
		return kind
	}
	var kind lexer.Kind
	switch n := e.(type) {
	case *ast.Literal:
		switch n.Token.Kind {
		case lexer.Float, lexer.Integer:
			kind = n.Token.Kind
		case "true", "false":
		default:
			panic("unexpected literal token")
		}
	case *ast.Group:
		kind = c.literalKind(n.Value)
	case *ast.Unary:
		switch n.Op.Kind {
		case "-", "~":
			kind = c.literalKind(n.Value)
		case "not":
		default:
			panic("unexpected unary operator")
		}
	case *ast.Binary:
		switch n.Op.Kind {
		case "+", "-", "*", "/", "%", "&", "|", "^":
			left, right := c.literalKind(n.Left), c.literalKind(n.Right)
			if left != "" && right != "" {
				kind = lexer.Integer
				if left == lexer.Float || right == lexer.Float {
					kind = lexer.Float
				}
			}
		case "==", "!=", "<", "<=", ">", ">=", "<<", ">>", "and", "or":
		default:
			panic("unexpected binary operator")
		}
	case *ast.Name, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral, *ast.Field, *ast.Index:
	default:
		panic("unexpected expression syntax")
	}
	c.literals[e] = kind
	return kind
}

func (c *checker) literalExpr(e ast.Expr, t *valueType) expression {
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
		left, right := c.literalExpr(n.Left, t), c.literalExpr(n.Right, t)
		if left.bad || right.bad {
			if left.typ == t && left.bad || right.typ == t && right.bad {
				return expression{typ: t, bad: true}
			}
			return invalid()
		}
		return c.recordBodyExpr(n, c.numericOperator(n.Op, left, right))
	default:
		panic("unexpected literal expression")
	}
}

func (c *checker) number(token lexer.Token, at lexer.Position, t *valueType, negative bool) expression {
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
		if t.floating {
			c.error(at, "E4001", "integer literal requires an integer type", "Write `"+v.integer.String()+".0` for a float.")
			return expression{typ: t, bad: true}
		}
		fits = integerFits(v.integer, t)
	case lexer.Float:
		if !t.floating {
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
