package check

import (
	"math"
	"math/big"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Composite constants share subvalues. A zero composite has no children;
// a filled array stores one child, irrespective of its length.
type value struct {
	tag      int
	integer  *big.Int
	float    float64
	boolean  bool
	elements []*value
	repeated *value
}

func (v *value) isZero() bool {
	return v.tag == 0 && len(v.elements) == 0 && v.repeated == nil &&
		(v.integer == nil || v.integer.Sign() == 0) && math.Float64bits(v.float) == 0 && !v.boolean
}

type operation struct {
	args         []expression
	apply        func([]*value) *value
	shortCircuit lexer.Kind
}

func immediate(t *checkedType, v *value) expression {
	return computed(t, nil, func([]*value) *value { return v })
}

func computed(t *checkedType, args []expression, apply func([]*value) *value) expression {
	// An unknown operand prevents evaluation, but by itself does not
	// invalidate a result type supplied by the declaration or context.
	for _, arg := range args {
		if arg.bad {
			return invalid()
		}
	}
	return expression{typ: t, op: &operation{args: args, apply: apply}}
}

func zero(t *checkedType) *value {
	// exhaustiveness: omit stringKind sliceKind listKind arenaKind poolKind mapKind resourceKind parameterKind
	switch t.kind {
	case integerKind:
		return &value{integer: new(big.Int)}
	case distinctKind:
		return zero(t.base)
	case handleKind, unknownKind, boolKind, floatKind, arrayKind, structKind, unionKind, optionKind, resultKind, laneKind:
		return &value{}
	default:
		panic("unexpected zero value type")
	}
}

func (c *checker) globalValue(d *ast.Binding) *value {
	g := c.typeGlobal(d)
	if !g.typed {
		return nil
	}
	if g.evaluated {
		g.initializer = expression{}
		return g.value
	}
	if _, bad := c.problems[d]; bad || c.layout(g.typ) == 0 {
		g.initializer = expression{}
		g.evaluated = true
		return nil
	}
	defer func(outer *global) { c.evaluating = outer }(c.evaluating)
	c.evaluating = g
	g.value = c.evaluate(g.initializer)
	g.initializer = expression{}
	g.evaluated = true
	return g.value
}

// Resolve dependencies before executing any operator of this expression.
func (c *checker) ready(e expression) bool {
	var inline [8][]expression
	stack := inline[:0]
	ready := true
	for {
		if !e.known() || c.layout(e.typ) == 0 {
			return false
		}
		if e.global != nil {
			input := c.globals[e.global]
			if c.evaluating == nil {
				input.needed = true // array length
			} else {
				c.evaluating.inputs = append(c.evaluating.inputs, input)
			}
			if c.globalValue(e.global) == nil {
				// Still record every other input needed by this length.
				ready = false
			}
		} else if args := e.op.args; len(args) != 0 {
			stack = append(stack, args[1:])
			e = args[0]
			continue
		}
		for len(stack) != 0 && len(stack[len(stack)-1]) == 0 {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return ready
		}
		i := len(stack) - 1
		e, stack[i] = stack[i][0], stack[i][1:]
	}
}

func (c *checker) evaluate(e expression) (result *value) {
	if !c.ready(e) {
		return nil
	}
	defer func() {
		if p := recover(); p != nil {
			if s, ok := p.(constantStop); ok {
				c.error(s.at, "E7001", "constant evaluation stops: "+s.reason, "")
				return
			}
			panic(p)
		}
	}()
	return c.execute(e)
}

func (c *checker) execute(e expression) *value {
	type frame struct {
		op   *operation
		next int
		base int
	}
	var inline [8]frame
	stack := inline[:0]
	var operands [8]*value
	values := operands[:0]
descend:
	for {
		var result *value
		switch {
		case e.global != nil:
			result = c.globals[e.global].value
		case len(e.op.args) == 0:
			result = e.op.apply(nil)
		default:
			stack = append(stack, frame{e.op, 1, len(values)})
			e = e.op.args[0]
			continue
		}
		for len(stack) != 0 {
			parent := &stack[len(stack)-1]
			op := parent.op
			short := parent.next == 1 && (op.shortCircuit == "and" && !result.boolean ||
				op.shortCircuit == "or" && result.boolean)
			if !short {
				values = append(values, result)
				if parent.next < len(op.args) {
					e = op.args[parent.next]
					parent.next++
					continue descend
				}
				result = op.apply(values[parent.base:])
				values = values[:parent.base]
			}
			stack = stack[:len(stack)-1]
		}
		return result
	}
}

type constantStop struct {
	at     lexer.Position
	reason string
}

func integerFits(v *big.Int, t *checkedType) bool {
	if t.unsigned {
		return v.Sign() >= 0 && v.BitLen() <= t.bits
	}
	if v.Sign() < 0 {
		v = new(big.Int).Not(v)
	}
	return v.BitLen() < t.bits
}

func convert(v *value, from, to *checkedType, at lexer.Position) *value {
	out := &value{}
	switch {
	case to.kind == floatKind && from.kind == floatKind:
		out.float = v.float
		if to.bits == 32 {
			out.float = float64(float32(v.float))
		}
	case to.kind == floatKind:
		f := new(big.Float).SetInt(v.integer)
		if to.bits == 32 {
			result, _ := f.Float32()
			out.float = float64(result)
		} else {
			out.float, _ = f.Float64()
		}
	default:
		out.integer = v.integer
		if from.kind == floatKind {
			if math.IsNaN(v.float) || math.IsInf(v.float, 0) {
				panic(constantStop{at, "conversion out of range"})
			}
			out.integer, _ = big.NewFloat(v.float).Int(nil)
		}
		if !integerFits(out.integer, to) {
			panic(constantStop{at, "conversion out of range"})
		}
	}
	return out
}

func (c *checker) operatorResult(t *checkedType, op lexer.Token, args ...expression) expression {
	for _, arg := range args {
		if !arg.known() {
			return invalid()
		}
	}
	if !c.constantContext() {
		return expression{typ: t}
	}
	return operationExpr(t, op, args...)
}

func operationExpr(t *checkedType, op lexer.Token, args ...expression) expression {
	e := computed(t, args, func(v []*value) *value {
		if t.lanes() {
			return laneConstant(t, op.Kind, args, v)
		}
		if t.vector() {
			return vectorConstant(t, op.Kind, args, v)
		}
		left := v[0]
		if op.Kind == "not" {
			return &value{boolean: !left.boolean}
		}
		operandType := args[0].typ.underlying()
		if len(v) == 1 {
			if operandType.kind == floatKind {
				return &value{float: -left.float}
			}
			return &value{integer: integerOp(op, operandType, left.integer, nil)}
		}
		right := v[1]
		if operandType.kind == handleKind {
			// The only constant handle is the zero handle.
			return &value{boolean: op.Kind == "=="}
		}
		if operandType.kind == boolKind {
			switch op.Kind {
			case "and", "or":
				return right // The other case short-circuits.
			case "==":
				return &value{boolean: left.boolean == right.boolean}
			case "!=":
				return &value{boolean: left.boolean != right.boolean}
			default:
				panic("unexpected boolean operator")
			}
		}
		if operandType.kind == floatKind {
			if t.kind == boolKind {
				return &value{boolean: compare(op.Kind, left.float, right.float)}
			}
			if operandType.bits == 32 {
				return &value{float: float64(floatOp(op.Kind, float32(left.float), float32(right.float)))}
			}
			return &value{float: floatOp(op.Kind, left.float, right.float)}
		}
		if t.kind == boolKind {
			return &value{boolean: compare(op.Kind, left.integer.Cmp(right.integer), 0)}
		}
		return &value{integer: integerOp(op, operandType, left.integer, right.integer)}
	})
	if e.op != nil {
		e.op.shortCircuit = op.Kind
	}
	return e
}

func compare[T int | float64](op lexer.Kind, a, b T) bool {
	switch op {
	case "==":
		return a == b
	case "!=":
		return a != b
	case "<":
		return a < b
	case "<=":
		return a <= b
	case ">":
		return a > b
	case ">=":
		return a >= b
	default:
		panic("unexpected comparison operator")
	}
}

func floatOp[T float32 | float64](op lexer.Kind, a, b T) T {
	switch op {
	case "+":
		return T(a + b)
	case "-":
		return T(a - b)
	case "*":
		return T(a * b)
	case "/":
		return T(a / b)
	default:
		panic("unexpected float operator")
	}
}

func integerOp(op lexer.Token, t *checkedType, a, b *big.Int) *big.Int {
	v := new(big.Int)
	overflow := constantStop{op.Position, "integer overflow"}
	switch op.Kind {
	case "+":
		v.Add(a, b)
	case "-":
		if b == nil {
			v.Neg(a)
		} else {
			v.Sub(a, b)
		}
	case "*":
		v.Mul(a, b)
	case "/", "%":
		if b.Sign() == 0 {
			panic(constantStop{op.Position, "integer division by zero"})
		}
		if !t.unsigned && b.Cmp(big.NewInt(-1)) == 0 && !integerFits(v.Neg(a), t) {
			panic(overflow)
		}
		if op.Kind == "/" {
			v.Quo(a, b)
		} else {
			v.Rem(a, b)
		}
	case "&":
		v.And(a, b)
	case "|":
		v.Or(a, b)
	case "^":
		v.Xor(a, b)
	case "~":
		v.Not(a)
		if t.unsigned {
			v.Add(v, new(big.Int).Lsh(big.NewInt(1), uint(t.bits)))
		}
	case "<<", ">>":
		if !b.IsUint64() || b.Uint64() >= uint64(t.bits) {
			panic(constantStop{op.Position, "shift amount exceeds width"})
		}
		if op.Kind == "<<" {
			v.Lsh(a, uint(b.Uint64()))
		} else {
			v.Rsh(a, uint(b.Uint64()))
		}
	default:
		panic("unexpected integer operator")
	}
	if !integerFits(v, t) {
		panic(overflow)
	}
	return v
}
