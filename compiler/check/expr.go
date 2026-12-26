package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type expression struct {
	typ           *checkedType
	bad           bool
	immutableRoot bool // Access known to be immutable despite its unknown type.
	placeForm     PlaceKind
	global        *ast.Binding
	local         *local
	stringElement bool
	swizzle       string
	member        int
	op            *operation
}

func invalid() expression        { return expression{typ: unknown, bad: true} }
func (e expression) known() bool { return !e.bad && e.typ != unknown }

func rootedExpression(typ *checkedType, local *local, global *ast.Binding) expression {
	return expression{typ: typ, local: local, global: global, placeForm: OrdinaryPlace}
}

func (e expression) place() bool { return e.local != nil || e.global != nil }

func (e expression) placeKind() PlaceKind {
	if !e.place() {
		return NotPlace
	}
	return e.placeForm
}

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
		case *ast.Propagate:
			e = n.Value
		case *ast.CaseValue:
			return n.Position()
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
func (c *checker) expr(e ast.Expr, want *checkedType) expression {
	return c.recordBodyExpr(ungroup(e), c.require(e, c.exprType(e, want), want))
}

// exprType propagates the expectation to operands. The caller checks the
// result against the expectation, allowing borrow arguments to adapt it.
func (c *checker) exprType(e ast.Expr, want *checkedType) expression {
	if kind := c.literalKind(e); kind != nonLiteral {
		if want == unknown {
			return expression{typ: unknown}
		}
		t := want
		if !t.underlying().numeric() {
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
	case *ast.Propagate:
		value := c.expr(n.Value, nil)
		if c.constantContext() {
			return c.forbidden(n.Question)
		}
		c.questions = append(c.questions, n)
		if c.inDefer {
			c.error(n.Question, "E5010", "cannot propagate from a deferred call", "")
			return invalid()
		}
		if !value.known() {
			return invalid()
		}
		t := value.typ
		if t.kind != optionKind && t.kind != resultKind {
			c.error(n.Question, "E4027", "expected Option or Result before ?", "")
			return invalid()
		}
		if t.owns() && value.place() {
			c.error(anchor(n.Value), "E6004", "cannot propagate a stored resource", "Write `match move x {`, or put the `?` directly after the call.")
		} else {
			c.checkCopy(n.Value, value, nil)
		}
		result := c.result
		if result == nil || result != unknown && (result.kind != t.kind ||
			t.kind == resultKind && c.matchTypes(t.errType, result.errType) == mismatch) {
			c.error(n.Question, "E4028", "cannot propagate to this function's result",
				"Give the function a result that fits, make a `Result` of an `Option` with `ok_or`, or write a `match`.")
			return invalid()
		}
		return expression{typ: t.elem}
	case *ast.CaseValue:
		return c.caseValue(n, want)
	case *ast.Name:
		if !c.available(n.Ref) {
			return invalid()
		}
		if n.Ref.Unqualified() == "None" {
			return c.constructor(n.Ref, nil, builtin.Function{Op: builtin.Tagged, Option: true}, want)
		}
		if l := c.locals[n.Ref.Unqualified()]; l != nil {
			if c.constantContext() {
				return c.forbidden(n.Ref.Position)
			}
			result = rootedExpression(l.typ, l, nil)
		} else if d, ok := c.lookup(n.Ref).(*ast.Binding); ok {
			g := c.typeGlobal(d)
			t := g.typ
			if t == nil {
				t = unknown
			}
			result = rootedExpression(t, nil, d)
		} else {
			c.wrongName(n.Ref)
			return invalid()
		}
		if n.Move.Line != 0 && result.known() {
			if c.shortCircuit {
				c.error(n.Move, "E5017", "move in a short-circuit operand", "")
			}
			c.transfer(n.Move, true)
			if !result.typ.owns() {
				c.error(n.Position(), "E4034", "move requires a resource", "")
				return invalid()
			}
			if result.local != nil && result.local.indirect {
				c.error(n.Position(), "E6005", "cannot move a borrowed resource", "A parameter with `ref` or `mut` is lent. Take it with `move`.")
				return invalid()
			}
		}
	case *ast.Literal:
		switch n.Token.Kind {
		case lexer.Byte:
			result = c.scalarLiteral(n, primitives["u8"], uint64(n.Token.Value[0]))
		case lexer.String:
			if c.constantContext() {
				return c.forbidden(n.Position())
			}
			result = expression{typ: stringType}
		case "true", "false":
			result = expression{typ: primitives["bool"]}
			if c.constantContext() {
				result = immediate(result.typ, &value{boolean: n.Token.Kind == "true"})
			}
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
		result = c.structLiteral(n, want)
	case *ast.Field, *ast.Index:
		var columnWant *checkedType
		if want == unknown {
			columnWant = unknown
		}
		return c.accessBase(n, nil, want == unknown, columnWant)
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

func (c *checker) require(node ast.Expr, e expression, want *checkedType) expression {
	if !e.known() || want == nil || want == unknown {
		return e
	}
	if want == selectConditionType || want == assertConditionType {
		if e.typ.mask() {
			if want == selectConditionType {
				return e
			}
			c.error(anchor(node), "E4001", "type mismatch", maskConditionHelp)
			return invalid()
		}
		want = primitives["bool"]
	}
	return c.requireMatch(node, e, c.matchTypes(e.typ, want), want)
}

const sequenceLayoutHelp = "The two layouts are different types. Declare both with the same one, or copy the elements in a loop."

func differentSequenceLayouts(actual, want *checkedType) bool {
	return actual.columns != want.columns &&
		(actual.array() || actual.kind == sliceKind || actual.kind == listKind) &&
		(want.array() || want.kind == sliceKind) &&
		actual.elem != nil && want.elem != nil
}

func (c *checker) requireMatch(node ast.Expr, e expression, match int, want *checkedType) expression {
	switch match {
	case mismatch:
		help := ""
		if differentSequenceLayouts(e.typ, want) && c.matchTypes(e.typ.elem, want.elem) == matching {
			help = sequenceLayoutHelp
		}
		c.error(anchor(node), "E4001", "type mismatch", help)
		if c.literalKind(node) != nonLiteral {
			e.bad = true
			return e
		}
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

func (c *checker) matchTypes(a, b *checkedType) int {
	if a.kind == b.kind && !(a.interned && b.interned) {
		structural := a.generic != nil || b.generic != nil
		switch a.kind {
		case arrayKind, sliceKind, listKind, poolKind, handleKind, optionKind, resultKind, mapKind:
			structural = true
		case unknownKind, boolKind, integerKind, floatKind, structKind, stringKind, arenaKind, unionKind, resourceKind, distinctKind, parameterKind, laneKind:
		default:
			panic("unexpected type comparison")
		}
		if structural {
			// Only structural comparisons can walk a type. Its shape is fixed
			// at construction, even when its layout is still unknown.
			pair := [2]*checkedType{a, b}
			if result, ok := c.typeMatches[pair]; ok {
				return result
			}
			if result, ok := c.typeMatches[[2]*checkedType{b, a}]; ok {
				return result
			}
			result := c.walkTypeMatch(a, b)
			if c.typeMatches == nil {
				c.typeMatches = make(map[[2]*checkedType]int)
			}
			c.typeMatches[pair] = result
			return result
		}
	}
	return c.walkTypeMatch(a, b)
}

func (c *checker) walkTypeMatch(a, b *checkedType) int {
	result := matching
	for {
		if c.typeMatchSteps != nil {
			(*c.typeMatchSteps)++
		}
		if a.kind == unknownKind || b.kind == unknownKind {
			return undetermined
		}
		if a.kind != b.kind || a.columns != b.columns {
			return mismatch
		}
		if a.interned && b.interned {
			if a == b {
				return result
			}
			return mismatch
		}
		if a.generic != nil || b.generic != nil {
			switch c.matchGenericTypes(a, b) {
			case matching:
				return result
			case mismatch:
				return mismatch
			case undetermined:
				return undetermined
			default:
				panic("unexpected generic type comparison")
			}
		}
		// An incomplete type can still have a definite kind, length or element
		// mismatch. Follow only the parts that lack canonical identities.
		// exhaustiveness: omit unknownKind
		switch a.kind {
		case arrayKind:
			if a.length < 0 || b.length < 0 {
				result = undetermined
			} else if a.length != b.length {
				return mismatch
			}
		case resultKind:
			switch c.matchTypes(a.errType, b.errType) {
			case mismatch:
				return mismatch
			case undetermined:
				result = undetermined
			}
		case mapKind:
			switch c.matchTypes(a.keyType, b.keyType) {
			case mismatch:
				return mismatch
			case undetermined:
				result = undetermined
			}
		case sliceKind, listKind, poolKind, handleKind, optionKind:
		case boolKind, integerKind, floatKind, structKind, stringKind, arenaKind, unionKind, resourceKind, distinctKind, parameterKind, laneKind:
			if a == b {
				return result
			}
			return mismatch
		default:
			panic("unexpected type comparison")
		}
		a, b = a.elem, b.elem
	}
}

func (c *checker) matchGenericTypes(a, b *checkedType) int {
	if a.generic == nil || b.generic == nil || a.generic.decl != b.generic.decl {
		return mismatch
	}
	result := matching
	for i, arg := range a.generic.args {
		switch c.matchTypes(arg, b.generic.args[i]) {
		case mismatch:
			return mismatch
		case undetermined:
			result = undetermined
		case matching:
		default:
			panic("unexpected generic argument comparison")
		}
	}
	return result
}

func (c *checker) useValue(node ast.Expr, want *checkedType) expression {
	return c.checkCopy(node, c.expr(node, want), want)
}

func (c *checker) checkCopy(node ast.Expr, e expression, want *checkedType) expression {
	if e.known() && e.place() && want != unknown && !moving(node) {
		switch c.copyClass(e.typ) {
		case copyForbidden:
			c.forbidCopy(node, e.typ)
			e.bad = true
		case copyExplicit:
			c.error(anchor(node), "E6001", "implicit copy", "Write `copy(x)` to copy it.")
			e.bad = true
		case copyOrdinary, copyUnknown:
		default:
			panic("unexpected copy classification")
		}
	}
	return e
}

func (c *checker) forbidCopy(node ast.Expr, t *checkedType) {
	if t.owns() {
		c.error(anchor(node), "E6004", "cannot copy a resource", "Write `move x` to give it away.")
		return
	}
	help := "It cannot be copied. Pass it to a function, with two indices for a part of it."
	if t.kind == arenaKind {
		help = "An arena cannot be copied. Pass it to a function with `mut`: `f(mut a)`."
	}
	if t.managed() {
		help = "Pass it with `ref` or `mut`. Copy an element with `get(pool, h)`, or, when its `Option` is too large or too deep (5.6), read `pool.rows[i]`, with `copy` for an explicit-copy type."
	}
	if t.kind == mapKind {
		help = "Pass it with `ref` or `mut`."
	}
	c.error(anchor(node), "E6003", "cannot copy this place", help)
}

type copyKind uint8

const (
	copyUnchecked copyKind = iota
	copyUnknown
	copyOrdinary
	copyExplicit
	copyForbidden
)

func (c *checker) copyClass(t *checkedType) copyKind {
	// A failed generic layout suppresses copy diagnostics.
	if t.generic != nil && t.layoutError != "" {
		return copyUnknown
	}
	if !t.valueOrUnknown() {
		return copyForbidden
	}
	if t.generic != nil {
		return c.symbolicCopyClass(t)
	}
	switch t.kind {
	case arrayKind, parameterKind:
		return copyExplicit
	case unknownKind:
		return copyUnknown
	case boolKind, integerKind, floatKind, distinctKind, handleKind, laneKind:
		return copyOrdinary
	case unionKind, optionKind, resultKind:
		if t.open || t.pending && (!t.interned || t.layoutLimited) {
			return c.symbolicCopyClass(t)
		}
		c.layout(t)
		if t.copyKind == copyUnchecked {
			return copyUnknown
		}
		return t.copyKind
	case resourceKind, stringKind, sliceKind, listKind, arenaKind, poolKind, mapKind:
		panic("valueOrUnknown accepted a non-value type")
	case structKind:
	default:
		panic("unexpected copy type")
	}
	if t.copyKind != copyUnchecked {
		return t.copyKind
	}
	result := copyOrdinary
	for i := range c.fields[t.record] {
		switch c.copyClass(c.fieldType(t, i)) {
		case copyExplicit:
			t.copyKind = copyExplicit
			return copyExplicit
		case copyUnknown:
			result = copyUnknown
		case copyOrdinary:
		default:
			panic("unexpected copy classification")
		}
	}
	t.copyKind = result
	return result
}

func (c *checker) defaultExpr(e ast.Expr, want *checkedType) expression {
	return c.expr(e, c.defaultWant(e, want))
}

func (c *checker) defaultWant(e ast.Expr, want *checkedType) *checkedType {
	// exhaustiveness: omit *Group
	switch n := ungroup(e).(type) {
	case *ast.ArrayLiteral:
		if len(n.Elems) == 0 {
			return want
		}
	case *ast.Call:
		if builtin.Lookup(n.Callee.Unqualified()).ValueContext {
			return want
		}
	case *ast.Name, *ast.Literal, *ast.Unary, *ast.Binary, *ast.StructLiteral, *ast.Field, *ast.Index, *ast.CaseValue, *ast.Propagate:
	default:
		panic("unexpected expression syntax")
	}
	if want.numeric() && c.literalKind(e) != nonLiteral {
		return want
	}
	return nil
}

func (c *checker) pair(left, right ast.Expr, want *checkedType, copyValues bool) (expression, expression) {
	return c.argumentPair(ast.Argument{Value: left}, ast.Argument{Value: right}, want, copyValues)
}

func (c *checker) argumentPair(left, right ast.Argument, want *checkedType, copyValues bool) (expression, expression) {
	leftLiteral, rightLiteral := c.literalKind(left.Value) != nonLiteral, c.literalKind(right.Value) != nonLiteral
	first, second := left, right
	if leftLiteral && !rightLiteral {
		first, second = right, left
	}
	a := c.unmarkedArgument(first, want, copyValues)
	b := invalid()
	if c.argumentMode(second, false) {
		b = c.pairSecond(second.Value, want, a, leftLiteral != rightLiteral, copyValues, "")
	}
	if first == right {
		return b, a
	}
	return a, b
}

func (c *checker) partnerWant(want *checkedType, a expression, mixed bool) *checkedType {
	if !a.known() && (want != nil || mixed) {
		return unknown
	} else if mixed && a.typ.underlying().numeric() {
		return a.typ
	}
	return want
}

func (c *checker) pairSecond(second ast.Expr, want *checkedType, a expression, mixed, copyValues bool, op lexer.Kind) expression {
	otherWant := c.partnerWant(want, a, mixed)
	b := c.exprType(second, otherWant)
	b = c.recordBodyExpr(ungroup(second), c.requireOperand(second, b, otherWant, a.typ, op))
	if a.known() {
		b = c.requireOperand(second, b, a.typ, a.typ, op)
	}
	if copyValues {
		b = c.checkCopy(second, b, otherWant)
	}
	return b
}

type firstOperand struct {
	value    expression
	rejected *checkedType // For 28.7 help only, never recorded as the expression type.
}

func (c *checker) requireOperatorFirst(node ast.Expr, e expression, want *checkedType) firstOperand {
	first := firstOperand{value: c.recordBodyExpr(ungroup(node), c.require(node, e, want))}
	if first.value.bad && e.known() {
		first.rejected = e.typ
	}
	return first
}

func (c *checker) unary(n *ast.Unary, want *checkedType) expression {
	switch n.Op.Kind {
	case "not":
		arg := c.defaultExpr(n.Value, primitives["bool"])
		if arg.known() && arg.typ.kind != boolKind {
			return c.badOperator(n.Op, arg)
		}
		return c.operatorResult(primitives["bool"], n.Op, arg)
	case "-", "~":
		return c.numericOperator(n.Op, c.expr(n.Value, want))
	default:
		panic("unexpected unary operator")
	}
}

func (c *checker) binary(n *ast.Binary, want *checkedType) expression {
	// Right operands nest by precedence or delimiters. Only the left
	// spine can grow with the token limit.
	type frame struct {
		node *ast.Binary
		want *checkedType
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
		case "*", "/":
			leftWant = multiplyWant(want)
		case "+", "-", "%", "&", "|", "^":
		default:
			panic("unexpected binary operator")
		}
		if paired && c.literalKind(n.Left) != nonLiteral && c.literalKind(n.Right) == nonLiteral {
			// Type the nonliteral first. The literal has its own walk.
			if n.Op.Kind == "*" || n.Op.Kind == "/" {
				right := c.exprType(n.Right, leftWant)
				rightWant := leftWant
				if n.Op.Kind == "/" && right.typ.vector() {
					rightWant = nil
				}
				first := c.requireOperatorFirst(n.Right, right, rightWant)
				result = c.multiplySecond(n.Op, n.Right, n.Left, first, leftWant, true, true)
				break
			}
			right := c.requireOperatorFirst(n.Right, c.exprType(n.Right, leftWant), leftWant)
			left := c.pairSecond(n.Left, leftWant, right.value, true, false, n.Op.Kind)
			if right.rejected != nil {
				c.laneSpreadHelp(n.Right, right.rejected, left.typ, true, n.Op.Kind)
			}
			result = c.numericOperator(n.Op, left, right.value)
			break
		}
		if left, ok := ungroup(n.Left).(*ast.Binary); ok && c.literalKind(n.Left) == nonLiteral {
			stack = append(stack, frame{n, want})
			n, want = left, leftWant
			continue
		}
		left := c.requireOperatorFirst(n.Left, c.exprType(n.Left, leftWant), leftWant)
		result = c.binaryAfterLeft(n, want, left)
		break
	}

	for len(stack) != 0 {
		left := c.requireOperatorFirst(n, result, want)
		i := len(stack) - 1
		n, want = stack[i].node, stack[i].want
		stack = stack[:i]
		result = c.binaryAfterLeft(n, want, left)
	}
	return result
}

func (c *checker) binaryAfterLeft(n *ast.Binary, want *checkedType, first firstOperand) expression {
	a := first.value
	op := n.Op
	switch op.Kind {
	case "*", "/":
		return c.multiplySecond(op, n.Left, n.Right, first, multiplyWant(want), c.literalKind(n.Right) != nonLiteral, false)
	case "and", "or":
		t := primitives["bool"]
		previous := c.shortCircuit
		c.shortCircuit = true
		b := c.defaultExpr(n.Right, t)
		c.shortCircuit = previous
		if a.known() && a.typ != t || b.known() && b.typ != t {
			return c.badOperator(op, a, b)
		}
		return c.operatorResult(t, op, a, b)
	case "<<", ">>":
		b := c.shiftAmount(op.Position, n.Right)
		a = c.shiftLeft(op, a)
		return c.operatorResult(a.typ, op, a, b)
	case "==", "!=", "<", "<=", ">", ">=":
		b := c.pairSecond(n.Right, nil, a, (c.literalKind(n.Left) != nonLiteral) != (c.literalKind(n.Right) != nonLiteral), false, op.Kind)
		if a.typ.lanes() && !a.typ.mask() {
			c.laneComparisonHelp(n.Right, a.typ)
		}
		if b.typ.lanes() && !b.typ.mask() {
			c.laneComparisonHelp(n.Left, b.typ)
		}
		return c.numericOperator(op, a, b)
	case "+", "-", "%", "&", "|", "^":
		b := c.pairSecond(n.Right, want, a, (c.literalKind(n.Left) != nonLiteral) != (c.literalKind(n.Right) != nonLiteral), false, op.Kind)
		if first.rejected != nil {
			c.laneSpreadHelp(n.Left, first.rejected, b.typ, c.literalKind(n.Right) != nonLiteral, op.Kind)
		}
		return c.numericOperator(op, a, b)
	default:
		panic("unexpected binary operator")
	}
}

func (c *checker) badOperator(op lexer.Token, operands ...expression) expression {
	if op.Kind == "and" || op.Kind == "or" || op.Kind == "not" {
		for _, operand := range operands {
			if operand.typ.mask() {
				c.error(op.Position, "E4002", "operator not defined for the operand type", maskConditionHelp)
				return invalid()
			}
		}
	}
	help := ""
	for _, operand := range operands {
		if help = typeParameterHelp(operand.typ); help != "" {
			break
		}
	}
	c.error(op.Position, "E4002", "operator not defined for the operand type", help)
	return invalid()
}

func (c *checker) numericOperator(op lexer.Token, args ...expression) expression {
	for _, arg := range args {
		if !arg.known() {
			return invalid()
		}
	}
	t := args[0].typ.underlying()
	if t.lanes() {
		result := t
		valid := false
		switch op.Kind {
		case "-", "+", "*", "/":
			valid = !t.mask()
		case "==", "!=", "<", "<=", ">", ">=":
			valid = !t.mask()
			result = laneTypes[[2]int64{t.length, 1}]
			if valid {
				c.registerLane(result)
			}
		case "&", "|", "~":
			valid = t.mask()
		case "%", "^":
		default:
			panic("unexpected lane operator")
		}
		if !valid {
			return c.badOperator(op, args...)
		}
		return c.operatorResult(result, op, args...)
	}
	result, valid := args[0].typ, t.numeric()
	switch op.Kind {
	case "-", "+", "*", "/":
		valid = valid && (len(args) != 1 || !t.unsigned)
		valid = valid || t.vector() && (op.Kind == "-" || op.Kind == "+")
	case "%", "&", "|", "^", "~":
		valid = t.integer()
	case "==", "!=":
		valid = valid || t.kind == boolKind || t.kind == handleKind
		result = primitives["bool"]
	case "<", "<=", ">", ">=":
		result = primitives["bool"]
	default:
		panic("unexpected numeric operator")
	}
	if !valid {
		return c.badOperator(op, args...)
	}
	return c.operatorResult(result, op, args...)
}
