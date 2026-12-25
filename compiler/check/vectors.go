package check

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const vectorComponents = "xyzw"

var vectors = func() [5]*checkedType {
	var types [5]*checkedType
	for name, info := range builtin.Types {
		width := info.VectorWidth
		if width == 0 {
			continue
		}
		record := &ast.Struct{Name: lexer.Token{Text: name}}
		t := &checkedType{
			kind: structKind, record: record, vectorWidth: width,
			size: int64(4 * width), align: 4, depth: 1,
			copyKind: copyOrdinary, layoutStarted: true, fieldOffsets: make([]int64, width),
		}
		for i := range width {
			record.Fields = append(record.Fields, ast.Member{
				Name: lexer.Token{Text: vectorComponents[i : i+1]},
				Type: &ast.NamedType{Name: ast.Reference{Text: "f32"}},
			})
			t.fieldOffsets[i] = int64(4 * i)
		}
		types[width] = t
	}
	return types
}()

func (t *checkedType) vector() bool { return t != nil && t.vectorWidth != 0 }

func (c *checker) predeclareVectors() {
	for _, t := range vectors[2:] {
		fields := make(map[string]int)
		for i := range t.record.Fields {
			f := &t.record.Fields[i]
			fields[f.Name.Text] = i
			c.fields[t.record] = append(c.fields[t.record], f)
			c.types[f.Type] = primitives["f32"]
		}
		c.fieldIndex[t.record] = fields
	}
}

// A swizzle stores its component names in output order. The empty string
// denotes an ordinary field access.
func (t *checkedType) swizzle(name string) string {
	if t.vector() && len(name) >= 2 && len(name) <= 4 &&
		strings.IndexFunc(name, func(r rune) bool { return !strings.ContainsRune(vectorComponents[:t.vectorWidth], r) }) < 0 {
		return name
	}
	return ""
}

func vectorCallHelp(t *checkedType) string {
	fields := make([]string, t.vectorWidth)
	for i := range fields {
		fields[i] = fmt.Sprintf("%c: %d.0", vectorComponents[i], boolNumber(i == 0))
	}
	return fmt.Sprintf("Name the components: `%s{%s}`.", t.record.Name.Text, strings.Join(fields, ", "))
}

func multiplyWant(want *checkedType) *checkedType {
	if want.vector() {
		return nil
	}
	return want
}

// Only the comparison of the second operand itself is delayed. Its
// children still get the expectation (22.4).
func (c *checker) multiplySecond(op lexer.Token, firstNode, second ast.Expr, operand firstOperand, want *checkedType, mixed, reversed bool) expression {
	first := operand.value
	f32 := primitives["f32"]
	if reversed && op.Kind == "/" && first.known() && first.typ.vector() {
		c.expr(second, unknown) // Here the second operand is a literal expression.
		return c.vectorOperatorError(op, unknown, first.typ)
	}
	otherWant := c.partnerWant(want, first, mixed)
	if !first.known() {
		otherWant = unknown
	} else if first.typ.vector() {
		otherWant = f32
	}
	other := c.exprType(second, otherWant)
	if operand.rejected != nil {
		c.laneSpreadHelp(firstNode, operand.rejected, other.typ, c.literalKind(second) != nonLiteral, op.Kind)
	}
	if other.known() {
		switch {
		case other.typ.vector() && first.known() && (first.typ.vector() || op.Kind == "/"):
			c.recordBodyExpr(ungroup(second), other)
			return c.vectorOperatorError(op, first.typ, other.typ)
		case other.typ.vector() && !first.known():
			// Any mismatch at the root depends on the first operand.
		case other.typ.vector():
			if first.typ != f32 {
				c.require(firstNode, first, f32)
				c.recordBodyExpr(ungroup(second), other)
				return invalid()
			}
			other = c.require(second, other, want)
		default:
			other = c.requireOperand(second, other, otherWant, first.typ, op.Kind)
			if first.known() && !first.typ.vector() {
				other = c.requireOperand(second, other, first.typ, first.typ, op.Kind)
			}
		}
	}
	c.recordBodyExpr(ungroup(second), other)
	if !first.known() || !other.known() {
		return invalid()
	}
	result := first.typ
	if other.typ.vector() {
		result = other.typ
	}
	left, right := first, other
	if reversed {
		left, right = other, first
	}
	if result.vector() {
		return c.operatorResult(result, op, left, right)
	}
	return c.numericOperator(op, left, right)
}

func (c *checker) vectorOperatorError(op lexer.Token, left, right *checkedType) expression {
	if left.kind == parameterKind || right.kind == parameterKind {
		return c.badOperator(op, expression{typ: left}, expression{typ: right})
	}
	help := ""
	switch {
	case op.Kind == "*" && left == right && left.vector():
		help = "Write `dot(a, b)` for the dot product, or multiply the components one by one."
	case op.Kind == "/" && right.vector():
		help = "Divide the components one by one."
	}
	c.error(op.Position, "E4002", "operator not defined for the operand type", help)
	return invalid()
}

func vectorConstant(t *checkedType, op lexer.Kind, args []expression, values []*value) *value {
	out := &value{elements: make([]*value, t.vectorWidth)}
	component := func(operand, i int) float32 {
		v := values[operand]
		if !args[operand].typ.vector() {
			return float32(v.float)
		}
		if len(v.elements) == 0 {
			return 0 // zeroed()
		}
		return float32(v.elements[i].float)
	}
	allZero := true
	for i := range out.elements {
		a := component(0, i)
		result := -a
		if len(args) == 2 {
			result = floatOp(op, a, component(1, i))
		}
		out.elements[i] = &value{float: float64(result)}
		allZero = allZero && out.elements[i].isZero()
	}
	if allZero {
		return &value{}
	}
	return out
}
