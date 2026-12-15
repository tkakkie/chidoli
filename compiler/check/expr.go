package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type expression struct {
	typ       *valueType
	bad       bool // Some errors preserve the type, but prevent its contextual use.
	global    *ast.Binding
	local     *local
	copyError bool
	op        *operation
}

func invalid() expression        { return expression{typ: unknown, bad: true} }
func (e expression) known() bool { return !e.bad && e.typ != unknown }

func (e expression) place() bool { return e.local != nil || e.global != nil }

func ungroup(e ast.Expr) ast.Expr {
	for {
		g, ok := e.(*ast.Group)
		if !ok {
			return e
		}
		e = g.Value
	}
}

func anchor(e ast.Expr) lexer.Position {
	switch n := ungroup(e).(type) {
	case *ast.Binary:
		return anchor(n.Left)
	case *ast.Field:
		return anchor(n.Base)
	case *ast.Index:
		return anchor(n.Base)
	case *ast.Name, *ast.Literal, *ast.Unary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral:
		return n.Position()
	default:
		panic("unexpected expression syntax")
	}
}

// A nil expectation means no context. The unknown sentinel means a required
// context could not be determined, so context-dependent inference is disabled.
func (c *checker) expr(e ast.Expr, want *valueType) expression {
	if kind := c.literalKind(e); kind != "" {
		if want == unknown {
			return expression{typ: unknown}
		}
		t := want
		if !t.numeric() {
			t = primitives["i64"]
			if kind == lexer.Float {
				t = primitives["f64"]
			}
		}
		return c.require(e, c.literalExpr(e, t), want)
	}
	var result expression
	switch n := ungroup(e).(type) {
	case *ast.Name:
		if local := c.locals[n.Token.Text]; local != nil {
			if c.constantContext() {
				return c.forbidden(n.Token.Position)
			}
			result = expression{typ: local.typ, local: local}
		} else if d, ok := c.names[n.Token.Text].(*ast.Binding); ok {
			g := c.typeGlobal(d)
			t := g.typ
			if t == nil || g.cyclic && d.Type == nil {
				t = unknown
			}
			result = expression{typ: t, global: d}
		} else {
			c.wrongName(n.Token)
			return invalid()
		}
	case *ast.Literal:
		if n.Token.Kind != "true" && n.Token.Kind != "false" {
			panic("unexpected literal token")
		}
		result = immediate(primitives["bool"], &value{boolean: n.Token.Kind == "true"})
	case *ast.Unary:
		result = c.unary(n, want)
	case *ast.Binary:
		result = c.binary(n, want)
	case *ast.Call:
		result = c.call(n, want)
	case *ast.ArrayLiteral:
		result = c.arrayLiteral(n, want)
	case *ast.StructLiteral:
		result = c.structLiteral(n)
	case *ast.Field:
		result = c.field(n, nil)
	case *ast.Index:
		result = c.index(n, nil)
	default:
		panic("unexpected expression syntax")
	}
	return c.recordBodyExpr(ungroup(e), c.require(e, result, want))
}

func (c *checker) constantContext() bool { return c.locals == nil || c.inLength }

func (c *checker) forbidden(at lexer.Position) expression {
	c.error(at, "E7002", "not allowed in a constant expression", "")
	return invalid()
}

func (c *checker) require(node ast.Expr, e expression, want *valueType) expression {
	if !e.known() || want == nil || want == unknown {
		return e
	}
	switch matchTypes(e.typ, want) {
	case mismatch:
		c.error(anchor(node), "E4001", "type mismatch", "")
		return invalid()
	case undetermined:
		return expression{typ: unknown}
	case matching:
		return e
	default:
		panic("unexpected type comparison")
	}
}

const (
	matching = iota
	mismatch
	undetermined
)

func matchTypes(a, b *valueType) int {
	result := matching
	for a.elem != nil && b.elem != nil {
		if a.length < 0 || b.length < 0 {
			result = undetermined
		} else if a.length != b.length {
			return mismatch
		}
		a, b = a.elem, b.elem
	}
	if a == unknown || b == unknown {
		return undetermined
	}
	if a != b {
		return mismatch
	}
	return result
}

func (c *checker) useValue(node ast.Expr, want *valueType) expression {
	return c.checkCopy(node, c.expr(node, want), want)
}

func (c *checker) checkCopy(node ast.Expr, e expression, want *valueType) expression {
	if e.known() && e.place() && want != unknown && c.explicitCopy(e.typ, make(map[*ast.Struct]bool)) == 1 {
		c.error(anchor(node), "E6001", "implicit copy", "Write `copy(x)` to copy it.")
		e.bad, e.copyError = true, true
	}
	return e
}

// explicitCopy returns 1 for explicit-copy, 0 for ordinary, and -1 for unknown.
func (c *checker) explicitCopy(t *valueType, active map[*ast.Struct]bool) int {
	if t.elem != nil {
		return 1
	}
	if t == unknown || t.record != nil && active[t.record] {
		return -1
	}
	if t.record == nil {
		return 0
	}
	if t.copyKind != 0 {
		return t.copyKind - 1
	}
	active[t.record] = true
	defer delete(active, t.record)
	result := 0
	for _, f := range c.fields[t.record] {
		switch c.explicitCopy(c.resolve(f.Type), active) {
		case 1:
			t.copyKind = 2
			return 1
		case -1:
			result = -1
		case 0:
		default:
			panic("unexpected copy classification")
		}
	}
	if result == 0 {
		t.copyKind = 1
	}
	return result
}

func (c *checker) defaultExpr(e ast.Expr, want *valueType) expression {
	switch n := ungroup(e).(type) {
	case *ast.ArrayLiteral:
		if len(n.Elems) == 0 {
			return c.expr(e, want)
		}
	case *ast.Call:
		if n.Callee.Text == "zeroed" || n.Callee.Text == "filled" {
			return c.expr(e, want)
		}
	case *ast.Name, *ast.Literal, *ast.Unary, *ast.Binary, *ast.StructLiteral, *ast.Field, *ast.Index:
	default:
		panic("unexpected expression syntax")
	}
	if c.literalKind(e) != "" && want.numeric() {
		return c.expr(e, want)
	}
	return c.expr(e, nil)
}

func (c *checker) pair(left, right ast.Expr, want *valueType, copyValues bool) (expression, expression) {
	leftLiteral, rightLiteral := c.literalKind(left) != "", c.literalKind(right) != ""
	first, second := left, right
	if leftLiteral && !rightLiteral {
		first, second = right, left
	}
	a := c.expr(first, want)
	if copyValues {
		a = c.checkCopy(first, a, want)
	}
	firstKnown := a.known() || a.copyError
	otherWant := want
	if !firstKnown && (want != nil || leftLiteral != rightLiteral) {
		otherWant = unknown
	} else if leftLiteral != rightLiteral && a.typ.numeric() {
		otherWant = a.typ
	}
	b := c.expr(second, otherWant)
	if firstKnown {
		b = c.require(second, b, a.typ)
	}
	if copyValues {
		b = c.checkCopy(second, b, otherWant)
	}
	if first == right {
		return b, a
	}
	return a, b
}

func (c *checker) unary(n *ast.Unary, want *valueType) expression {
	switch n.Op.Kind {
	case "not":
		arg := c.defaultExpr(n.Value, primitives["bool"])
		if arg.known() && arg.typ != primitives["bool"] {
			return c.badOperator(n.Op, "E4002")
		}
		return operationExpr(primitives["bool"], n.Op, arg)
	case "-", "~":
		return c.numericOperator(n.Op, c.expr(n.Value, want))
	default:
		panic("unexpected unary operator")
	}
}

func (c *checker) binary(n *ast.Binary, want *valueType) expression {
	op := n.Op
	switch op.Kind {
	case "and", "or":
		t := primitives["bool"]
		a, b := c.defaultExpr(n.Left, t), c.defaultExpr(n.Right, t)
		if a.known() && a.typ != t || b.known() && b.typ != t {
			return c.badOperator(op, "E4002")
		}
		return operationExpr(t, op, a, b)
	case "<<", ">>":
		a := c.expr(n.Left, want)
		b := c.shiftAmount(op, n.Right)
		a = c.shiftLeft(op, a)
		return operationExpr(a.typ, op, a, b)
	case "==", "!=", "<", "<=", ">", ">=":
		a, b := c.pair(n.Left, n.Right, nil, false)
		return c.numericOperator(op, a, b)
	case "+", "-", "*", "/", "%", "&", "|", "^":
		a, b := c.pair(n.Left, n.Right, want, false)
		return c.numericOperator(op, a, b)
	default:
		panic("unexpected binary operator")
	}
}

func (c *checker) badOperator(op lexer.Token, code string) expression {
	message := "operator not defined for the operand type"
	if code == "E4015" {
		message = "shift amount must be unsigned"
	}
	c.error(op.Position, code, message, "")
	return invalid()
}

func (c *checker) numericOperator(op lexer.Token, args ...expression) expression {
	for _, arg := range args {
		if !arg.known() {
			return invalid()
		}
	}
	t := args[0].typ
	result, valid := t, t.numeric()
	switch op.Kind {
	case "-", "+", "*", "/":
		valid = valid && (len(args) != 1 || !t.unsigned)
	case "%", "&", "|", "^", "~":
		valid = t.integer()
	case "==", "!=":
		valid = valid || t == primitives["bool"]
		result = primitives["bool"]
	case "<", "<=", ">", ">=":
		result = primitives["bool"]
	default:
		panic("unexpected numeric operator")
	}
	if !valid {
		return c.badOperator(op, "E4002")
	}
	return operationExpr(result, op, args...)
}
