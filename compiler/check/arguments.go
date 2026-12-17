package check

import "github.com/tkakkie/chidoli/compiler/ast"

var (
	anyList        = &checkedType{kind: listKind}
	byteSliceParam = &checkedType{kind: sliceKind, elem: primitives["u8"], size: 16}
)

func (c *checker) uncheckedArguments(n *ast.Call) {
	for _, arg := range n.Args {
		c.uncheckedArgument(arg)
	}
}

func (c *checker) uncheckedArgument(arg ast.Argument) {
	if arg.Mut.Line != 0 {
		at := arg.Value.Position()
		c.accessBase(arg.Value, &at)
	} else {
		c.expr(arg.Value, unknown)
	}
}

func (c *checker) argumentMode(arg ast.Argument, mutable bool) bool {
	marked := arg.Mut.Line != 0
	if marked == mutable {
		return true
	}
	if mutable {
		c.error(anchor(arg.Value), "E4021", "missing mut", "The function changes this argument. Write `mut x`.")
	} else {
		c.error(arg.Mut, "E4021", "unexpected mut", "The function does not change this argument. Write it without `mut`.")
	}
	c.uncheckedArgument(arg)
	return false
}

func (c *checker) unmarkedArgument(arg ast.Argument, want *checkedType, copyValue bool) expression {
	if !c.argumentMode(arg, false) {
		return invalid()
	}
	if copyValue {
		return c.useValue(arg.Value, want)
	}
	return c.expr(arg.Value, want)
}

func (c *checker) borrowArgument(arg ast.Argument, want *checkedType, mutable bool) expression {
	e := c.checkBorrow(arg, want, mutable)
	c.recordBorrow(arg)
	return e
}

func (c *checker) recordBorrow(arg ast.Argument) {
	c.bodyInfo.expressions[ungroup(arg.Value).ExprID()].borrowed = true
}

func (c *checker) checkBorrow(arg ast.Argument, want *checkedType, mutable bool) expression {
	if !c.argumentMode(arg, mutable) {
		return invalid()
	}
	node := arg.Value
	if mutable {
		at := node.Position()
		place := c.accessBase(node, &at)
		result := c.borrowType(node, place, want)
		if place.known() && (place.local == nil || !place.local.mutable || place.stringElement) {
			c.error(at, "E5003", "cannot pass an immutable place as mut", "")
			return invalid()
		}
		return result
	}
	if literal, ok := ungroup(node).(*ast.ArrayLiteral); ok && want.kind == sliceKind {
		array := c.array(literal.Position(), int64(len(literal.Elems)), want.elem)
		if array.size == 0 {
			return c.expr(node, unknown)
		}
		return c.expr(node, array)
	}
	e := c.borrowType(node, c.exprType(node, want), want)
	return c.recordBodyExpr(ungroup(node), e)
}

func (c *checker) borrowType(node ast.Expr, e expression, want *checkedType) expression {
	if !e.known() {
		return e
	}
	if want == anyList && e.typ.kind == listKind {
		return e
	}
	if want == byteSliceParam {
		if e.typ.kind == stringKind {
			c.error(anchor(node), "E4001", "expected bytes", "A string is always valid UTF-8. These take a slice, list or array of `u8`.")
			return invalid()
		}
		want = c.internComposite(*want)
	}
	if want.kind == sliceKind && e.place() && (e.typ.array() || e.typ.kind == listKind) {
		match := matchTypes(e.typ.elem, want.elem)
		if match == matching && e.typ.array() && e.typ.length < 0 {
			match = undetermined
		}
		return c.requireMatch(node, e, match)
	}
	return c.require(node, e, want)
}
