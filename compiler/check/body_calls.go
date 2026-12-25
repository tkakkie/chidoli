package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

func (c *checker) byteSliceType() *checkedType {
	return c.sliceType(primitives["u8"])
}

func (c *checker) sliceType(elem *checkedType) *checkedType {
	return c.internComposite(*newSliceType(elem))
}

// builtinArgument uses want and copyValue only for parameters without a mode.
func (c *checker) builtinArgument(n *ast.Call, b builtin.Function, i int, want *checkedType, copyValue bool) expression {
	arg, param := n.Args[i], b.Param(i)
	mode, typ := builtinParam(param)
	if param == builtin.RefUTF8 {
		typ = c.byteSliceType()
	}
	if param == builtin.RefFloats || param == builtin.MutFloats {
		if c.floatSlice == nil {
			c.floatSlice = c.sliceType(primitives["f32"])
			c.compositeTypes = append(c.compositeTypes, c.floatSlice)
		}
		typ = c.floatSlice
	}
	if mode != "" {
		return c.borrowArgument(arg, typ, nil, mode == "mut", param == builtin.RefUTF8)
	}
	e := c.unmarkedArgument(arg, want, copyValue)
	if b.BorrowString && e.typ.kind == stringKind {
		c.recordBorrow(arg)
	}
	return e
}

func (c *checker) bodyCall(n *ast.Call, want *checkedType, statement bool) expression {
	name := n.Callee.Unqualified()
	if !c.available(n.Callee) {
		c.uncheckedArguments(n)
		return invalid()
	}
	decl := c.lookup(n.Callee)
	fn, userFunction := decl.(*ast.Function)
	if ext, ok := decl.(*ast.Extern); ok {
		fn, userFunction = ext.Head(), true
	}
	b := builtin.Lookup(name)
	conversion := c.conversionType(n.Callee)
	if !userFunction && b.Op == builtin.Unknown && conversion == nil {
		if t := namedBuiltinTypes[name]; t.vector() {
			c.error(n.Callee.Position, "E3005", "name used in the wrong role: "+name, vectorCallHelp(t))
		} else if t.lanes() {
			c.error(n.Callee.Position, "E3005", "name used in the wrong role: "+name, laneCallHelp(t))
		} else {
			c.wrongName(n.Callee)
		}
		c.uncheckedArguments(n)
		return invalid()
	}
	info := c.body.expression(n)
	target := CallTarget{Decl: decl, Builtin: b, Conversion: Type{conversion}}
	if info.index == 0 {
		if c.memory != nil {
			c.memory.call(c.body.fn, n.Callee, target)
		}
		c.body.calls = append(c.body.calls, target)
		info.index = uint32(len(c.body.calls))
	} else {
		c.body.calls[info.index-1] = target
	}

	noResult := userFunction && fn.Result == nil || b.NoResult
	if statement && !noResult {
		c.error(n.Callee.Position, "E4017", "call result cannot be discarded", "")
		return invalid()
	}
	if !statement && noResult {
		c.error(n.Callee.Position, "E4017", "call does not return a value", "")
	}

	if conversion != nil {
		return c.conversionCall(n, conversion)
	}
	if userFunction {
		if !c.arity(n, len(fn.Params)) {
			return invalid()
		}
		if g := c.generics[fn]; g != nil {
			return c.genericCall(n, fn, g, info.index-1)
		}
		types := c.types
		if body := c.bodies[fn]; body != nil {
			types = body.types
		}
		t := unknown
		if fn.Result != nil {
			t = types[fn.Result].valueContext()
		}
		for i, node := range n.Args {
			param := fn.Params[i]
			want := types[param.Type].valueContext()
			var arg expression
			if param.Mode.Kind == "" {
				arg = c.unmarkedArgument(node, want, true)
			} else if param.Mode.Kind == "move" {
				arg = c.moveArgument(node, want)
			} else {
				arg = c.borrowArgument(node, want, want, param.Mode.Kind == "mut", false)
			}
			if arg.bad {
				t = unknown
			}
		}
		return expression{typ: t}
	}
	if !c.arity(n, int(b.Arity)) {
		return invalid()
	}
	if b.Constant {
		return c.constantBuiltinCall(n, b, want)
	}
	return c.builtinCall(n, b, want)
}

func (c *checker) builtinCall(n *ast.Call, entry builtin.Function, want *checkedType) expression {
	switch entry.Op {
	case builtin.Dot:
		a, b := c.argumentPair(n.Args[0], n.Args[1], nil, false)
		if a.known() && b.known() {
			if a.typ.vector() {
				return expression{typ: primitives["f32"]}
			}
			c.error(anchor(n.Args[0].Value), "E4001", "dot requires vectors", "")
		}
	case builtin.Cross:
		t := vectors[3]
		a := c.unmarkedArgument(n.Args[0], t, false)
		b := c.unmarkedArgument(n.Args[1], t, false)
		if a.known() && b.known() {
			return expression{typ: t}
		}
	case builtin.Sqrt:
		arg := c.unmarkedArgument(n.Args[0], want, false)
		if arg.known() {
			if arg.typ.kind == floatKind || arg.typ.lanes() && !arg.typ.mask() {
				return expression{typ: arg.typ}
			}
			c.error(anchor(n.Args[0].Value), "E4001", "sqrt requires f32, f64 or floating-point lanes", "")
		}
	case builtin.OptionOr:
		return c.constructor(n.Callee, n.Args, entry, want)
	case builtin.Print:
		arg := c.builtinArgument(n, entry, 0, nil, false)
		if arg.known() && !arg.typ.numeric() && arg.typ.kind != boolKind && arg.typ.kind != stringKind {
			c.error(anchor(n.Args[0].Value), "E4001", "print requires a primitive value or string", typeParameterHelp(arg.typ))
		}
	case builtin.Assert:
		c.builtinArgument(n, entry, 0, assertConditionType, false)
	case builtin.LaneLoad, builtin.LaneStore:
		return c.laneTransfer(n, entry)
	case builtin.MaskReduce:
		// As for loads, only an error in the argument invalidates the result.
		before := c.errorCount
		arg := c.builtinArgument(n, entry, 0, nil, false)
		if c.errorCount != before {
			return invalid()
		}
		if arg.known() && !arg.typ.mask() {
			c.error(anchor(n.Args[0].Value), "E4001", "expected a mask", "")
			return invalid()
		}
		if entry.Operator == "+" {
			return expression{typ: primitives["i64"]}
		}
		return expression{typ: primitives["bool"]}
	case builtin.Clock:
		return expression{typ: primitives["i64"]}
	case builtin.Select:
		if want != nil && !want.valueOrUnknown() {
			c.error(n.Callee.Position, "E4001", "select requires a value type", "")
			c.uncheckedArguments(n)
			return invalid()
		}
		before := c.errorCount
		cond := c.builtinArgument(n, entry, 0, selectConditionType, false)
		a, b := c.argumentPair(n.Args[1], n.Args[2], want, true)
		if want == nil && a.known() && b.known() && !a.typ.valueOrUnknown() {
			c.error(anchor(n.Args[1].Value), "E4001", "select requires a value type", "")
			return invalid()
		}
		if a.known() && b.known() && cond.known() && cond.typ.mask() &&
			(!a.typ.lanes() || a.typ.length != cond.typ.length) {
			first := n.Args[1].Value
			if c.literalKind(first) != nonLiteral && c.literalKind(n.Args[2].Value) == nonLiteral {
				first = n.Args[2].Value
			}
			c.error(anchor(first), "E4001", "expected lanes or a mask of the same width", "")
			return invalid()
		}
		if c.errorCount == before && a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case builtin.Saturating, builtin.Wrapping:
		return c.integerPair(n, want)
	case builtin.Checked:
		if want != nil && want != unknown {
			if want.kind != optionKind {
				c.error(n.Position(), "E4001", "checked arithmetic requires an Option result", "")
				c.uncheckedArguments(n)
				return invalid()
			}
			want = want.elem
		}
		if value := c.integerPair(n, want); value.known() {
			return expression{typ: c.tagged(n.Position(), value.typ, nil)}
		}
	case builtin.Negate:
		return c.integerArgument(n.Args[0].Value, c.builtinArgument(n, entry, 0, want, false))
	case builtin.Shift:
		a := c.builtinArgument(n, entry, 0, want, false)
		b := invalid()
		if c.argumentMode(n.Args[1], false) {
			b = c.shiftAmount(n.Callee.Position, n.Args[1].Value)
		}
		a = c.integerArgument(n.Args[0].Value, a)
		if a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case builtin.AllocateZeroed, builtin.AllocateFilled, builtin.AllocateList, builtin.AllocatePool, builtin.AllocateMap:
		return c.allocation(n, entry, want)
	case builtin.PoolElement, builtin.Get, builtin.PoolSet, builtin.Remove, builtin.PoolIndex, builtin.MapPut:
		return c.rowCall(n, entry)
	case builtin.Append, builtin.Clear:
		list := c.builtinArgument(n, entry, 0, nil, false)
		if entry.Op == builtin.Append {
			elem := unknown
			if list.known() {
				elem = list.typ.elem
			}
			c.builtinArgument(n, entry, 1, elem, true)
		}
	case builtin.CopyString:
		arena := c.builtinArgument(n, entry, 0, nil, false)
		bytes := c.builtinArgument(n, entry, 1, nil, false)
		if arena.known() && bytes.known() {
			return expression{typ: stringType}
		}
	case builtin.IsUTF8:
		if bytes := c.builtinArgument(n, entry, 0, nil, false); bytes.known() {
			return expression{typ: primitives["bool"]}
		}
	default:
		panic("unexpected builtin call: " + n.Callee.Text)
	}
	return invalid()
}

func (c *checker) rowCall(n *ast.Call, b builtin.Function) expression {
	p := c.builtinArgument(n, b, 0, nil, false)
	elem, key := unknown, unknown
	if p.known() {
		elem = p.typ.elem
		if p.typ.kind == mapKind {
			key = p.typ.keyType
		} else {
			key = c.handle(elem)
		}
	}
	switch b.Op {
	case builtin.PoolIndex:
		i := c.indexArgument(n.Args[1])
		if i.known() && p.known() {
			return expression{typ: key}
		}
	case builtin.PoolElement:
		if c.builtinArgument(n, b, 1, elem, true).known() && p.known() {
			return expression{typ: key}
		}
	case builtin.Get, builtin.PoolSet, builtin.Remove, builtin.MapPut:
		ok := c.builtinArgument(n, b, 1, key, true).known()
		if b.Op == builtin.PoolSet || b.Op == builtin.MapPut {
			ok = c.builtinArgument(n, b, 2, elem, true).known() && ok
		}
		if ok && p.known() {
			if c.genericBody() && !c.givenLayouts(n.Position(), elem) {
				return invalid()
			}
			return expression{typ: c.tagged(n.Position(), elem, nil)}
		}
	default:
		panic("unexpected pool or map builtin")
	}
	return invalid()
}

func (c *checker) allocation(n *ast.Call, b builtin.Function, want *checkedType) expression {
	var kind typeKind
	switch b.Op {
	case builtin.AllocateZeroed, builtin.AllocateFilled:
		kind = sliceKind
	case builtin.AllocateList:
		kind = listKind
	case builtin.AllocatePool:
		kind = poolKind
	case builtin.AllocateMap:
		kind = mapKind
	default:
		panic("unexpected allocation view")
	}
	if want == nil || want != unknown && want.kind != kind {
		if want == nil {
			c.error(n.Callee.Position, "E4009", "cannot determine allocation type", "")
		} else {
			c.error(n.Callee.Position, "E4001", "allocation requires a matching type", "")
		}
		c.uncheckedArguments(n)
		return invalid()
	}
	arena := c.builtinArgument(n, b, 0, nil, false)
	count := c.builtinArgument(n, b, 1, primitives["i64"], false)
	valid := arena.known() && count.known()
	if b.Op == builtin.AllocateZeroed && want != unknown && c.storesParameter(want.elem) {
		c.error(n.Callee.Position, "E4020", "allocation element has a type parameter", genericZeroHelp)
		valid = false
	}
	if b.Op == builtin.AllocateFilled {
		elem := unknown
		if want != unknown {
			elem = want.elem
		}
		v := c.builtinArgument(n, b, 2, elem, true)
		valid = valid && v.known()
	}
	if !valid {
		return invalid()
	}
	return expression{typ: want}
}

func (c *checker) integerPair(n *ast.Call, want *checkedType) expression {
	a, b := c.argumentPair(n.Args[0], n.Args[1], want, false)
	if !b.known() {
		return invalid()
	}
	return c.integerArgument(n.Args[0].Value, a)
}

func (c *checker) integerArgument(node ast.Expr, e expression) expression {
	if !e.known() {
		return invalid()
	}
	if !e.typ.underlying().integer() {
		c.error(anchor(node), "E4001", "argument must have an integer type", "")
		return invalid()
	}
	return expression{typ: e.typ}
}
