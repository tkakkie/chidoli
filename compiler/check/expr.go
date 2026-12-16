package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type expression struct {
	typ           *valueType
	bad           bool // Some errors preserve the type, but prevent its contextual use.
	global        *ast.Binding
	local         *local
	copyError     bool
	stringElement bool
	op            *operation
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
	for {
		// exhaustiveness: omit *Group
		switch n := ungroup(e).(type) {
		case *ast.Binary:
			e = n.Left
		case *ast.Field:
			e = n.Base
		case *ast.Index:
			e = n.Base
		case *ast.Name, *ast.Literal, *ast.Unary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral:
			return n.Position()
		default:
			panic("unexpected expression syntax")
		}
	}
}

// A nil expectation means no context. The unknown sentinel means a required
// context could not be determined, so context-dependent inference is disabled.
func (c *checker) expr(e ast.Expr, want *valueType) expression {
	return c.recordBodyExpr(ungroup(e), c.require(e, c.exprType(e, want), want))
}

// exprType propagates the expectation to operands. The caller checks the
// result against the expectation, allowing borrow arguments to adapt it.
func (c *checker) exprType(e ast.Expr, want *valueType) expression {
	if kind := c.literalKind(e); kind != nonLiteral {
		if want == unknown {
			return expression{typ: unknown}
		}
		t := want
		if !t.numeric() {
			t = primitives["i64"]
			if kind == floatLiteral {
				t = primitives["f64"]
			}
		}
		return c.literalExpr(e, t)
	}
	var result expression
	// exhaustiveness: omit *Group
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
		switch n.Token.Kind {
		case lexer.String:
			if c.constantContext() {
				return c.forbidden(n.Position())
			}
			result = expression{typ: stringType}
		case "true", "false":
			result = immediate(primitives["bool"], &value{boolean: n.Token.Kind == "true"})
		default:
			panic("unexpected literal token")
		}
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
	case *ast.Field, *ast.Index:
		return c.accessBase(n, nil)
	default:
		panic("unexpected expression syntax")
	}
	return result
}

func (c *checker) constantContext() bool { return c.locals == nil || c.lengthLiteral != nil }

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
		if a.kind != b.kind {
			return mismatch
		}
		if a.array() {
			if a.length < 0 || b.length < 0 {
				result = undetermined
			} else if a.length != b.length {
				return mismatch
			}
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
	if e.known() && e.place() && want != unknown {
		if e.typ.kind != valueKind {
			c.forbidCopy(node, e.typ)
			e.bad, e.copyError = true, true
		} else if c.explicitCopy(e.typ, make(map[*ast.Struct]bool)) == 1 {
			c.error(anchor(node), "E6001", "implicit copy", "Write `copy(x)` to copy it.")
			e.bad, e.copyError = true, true
		}
	}
	return e
}

func (c *checker) forbidCopy(node ast.Expr, t *valueType) {
	help := "It cannot be copied. Pass it to a function, with two indices for a part of it."
	if t == arenaType {
		help = "An arena cannot be copied. Pass it to a function with `mut`: `f(mut a)`."
	}
	c.error(anchor(node), "E6003", "cannot copy a view or arena", help)
}

// explicitCopy returns 1 for explicit-copy, 0 for ordinary, and -1 for unknown.
func (c *checker) explicitCopy(t *valueType, active map[*ast.Struct]bool) int {
	if t.array() {
		return 1
	}
	if t == unknown || t.record != nil && active[t.record] {
		return -1
	}
	if t.record == nil {
		return 0
	}
	if t.copyKind != 0 {
		if c.failures != nil {
			c.replay(t.record)
		}
		if t.copyKind < 0 {
			return -1
		}
		return t.copyKind - 1
	}
	if c.preparing {
		defer c.finishCapture(t.record, c.startCapture())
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
	} else if c.preparing {
		t.copyKind = -1
	}
	return result
}

func (c *checker) defaultExpr(e ast.Expr, want *valueType) expression {
	return c.expr(e, c.defaultWant(e, want))
}

func (c *checker) defaultWant(e ast.Expr, want *valueType) *valueType {
	// exhaustiveness: omit *Group
	switch n := ungroup(e).(type) {
	case *ast.ArrayLiteral:
		if len(n.Elems) == 0 {
			return want
		}
	case *ast.Call:
		if n.Callee.Text == "zeroed" || n.Callee.Text == "filled" {
			return want
		}
	case *ast.Name, *ast.Literal, *ast.Unary, *ast.Binary, *ast.StructLiteral, *ast.Field, *ast.Index:
	default:
		panic("unexpected expression syntax")
	}
	if want.numeric() && c.literalKind(e) != nonLiteral {
		return want
	}
	return nil
}

func (c *checker) pair(left, right ast.Expr, want *valueType, copyValues bool) (expression, expression) {
	return c.argumentPair(ast.Argument{Value: left}, ast.Argument{Value: right}, want, copyValues)
}

func (c *checker) argumentPair(left, right ast.Argument, want *valueType, copyValues bool) (expression, expression) {
	leftLiteral, rightLiteral := c.literalKind(left.Value) != nonLiteral, c.literalKind(right.Value) != nonLiteral
	first, second := left, right
	if leftLiteral && !rightLiteral {
		first, second = right, left
	}
	a := c.unmarkedArgument(first, want, copyValues)
	b := invalid()
	if c.argumentMode(second, false) {
		b = c.pairSecond(second.Value, want, a, leftLiteral != rightLiteral, copyValues)
	}
	if first == right {
		return b, a
	}
	return a, b
}

func (c *checker) pairSecond(second ast.Expr, want *valueType, a expression, mixed, copyValues bool) expression {
	firstKnown := a.known() || a.copyError
	otherWant := want
	if !firstKnown && (want != nil || mixed) {
		otherWant = unknown
	} else if mixed && a.typ.numeric() {
		otherWant = a.typ
	}
	b := c.expr(second, otherWant)
	if firstKnown {
		b = c.require(second, b, a.typ)
	}
	if copyValues {
		b = c.checkCopy(second, b, otherWant)
	}
	return b
}

func (c *checker) unary(n *ast.Unary, want *valueType) expression {
	switch n.Op.Kind {
	case "not":
		arg := c.defaultExpr(n.Value, primitives["bool"])
		if arg.known() && arg.typ != primitives["bool"] {
			return c.badOperator(n.Op, "E4002")
		}
		return c.operatorResult(primitives["bool"], n.Op, arg)
	case "-", "~":
		return c.numericOperator(n.Op, c.expr(n.Value, want))
	default:
		panic("unexpected unary operator")
	}
}

func (c *checker) binary(n *ast.Binary, want *valueType) expression {
	// Right operands nest by precedence or delimiters. Only the left
	// spine can grow with the token limit.
	type frame struct {
		node *ast.Binary
		want *valueType
	}
	var inline [8]frame
	stack := inline[:0]
	var result expression
	for {
		leftWant, paired := want, true
		switch n.Op.Kind {
		case "and", "or":
			leftWant, paired = c.defaultWant(n.Left, primitives["bool"]), false
		case "<<", ">>":
			paired = false
		case "==", "!=", "<", "<=", ">", ">=":
			leftWant = nil
		case "+", "-", "*", "/", "%", "&", "|", "^":
		default:
			panic("unexpected binary operator")
		}
		if paired && c.literalKind(n.Left) != nonLiteral && c.literalKind(n.Right) == nonLiteral {
			// Type the nonliteral first. The literal has its own walk.
			right := c.expr(n.Right, leftWant)
			left := c.pairSecond(n.Left, leftWant, right, true, false)
			result = c.numericOperator(n.Op, left, right)
			break
		}
		if left, ok := ungroup(n.Left).(*ast.Binary); ok && c.literalKind(n.Left) == nonLiteral {
			stack = append(stack, frame{n, want})
			n, want = left, leftWant
			continue
		}
		result = c.binaryAfterLeft(n, want, c.expr(n.Left, leftWant))
		break
	}

	for len(stack) != 0 {
		result = c.recordBodyExpr(n, c.require(n, result, want))
		i := len(stack) - 1
		n, want = stack[i].node, stack[i].want
		stack = stack[:i]
		result = c.binaryAfterLeft(n, want, result)
	}
	return result
}

func (c *checker) binaryAfterLeft(n *ast.Binary, want *valueType, a expression) expression {
	op := n.Op
	switch op.Kind {
	case "and", "or":
		t := primitives["bool"]
		b := c.defaultExpr(n.Right, t)
		if a.known() && a.typ != t || b.known() && b.typ != t {
			return c.badOperator(op, "E4002")
		}
		return c.operatorResult(t, op, a, b)
	case "<<", ">>":
		b := c.shiftAmount(op, n.Right)
		a = c.shiftLeft(op, a)
		return c.operatorResult(a.typ, op, a, b)
	case "==", "!=", "<", "<=", ">", ">=":
		want = nil
		fallthrough
	case "+", "-", "*", "/", "%", "&", "|", "^":
		b := c.pairSecond(n.Right, want, a, (c.literalKind(n.Left) != nonLiteral) != (c.literalKind(n.Right) != nonLiteral), false)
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
	return c.operatorResult(result, op, args...)
}
