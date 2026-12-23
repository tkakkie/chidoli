package check

import "github.com/tkakkie/chidoli/compiler/ast"

var anyList = &checkedType{kind: listKind}
var anyPool = &checkedType{kind: poolKind}
var anyMap = &checkedType{kind: mapKind}
var anyPoolOrMap = &checkedType{kind: poolKind}
var anyListOrMap = &checkedType{kind: listKind}

func (c *checker) uncheckedArguments(n *ast.Call) {
	for _, arg := range n.Args {
		c.uncheckedArgument(arg)
	}
}

func (c *checker) uncheckedArgument(arg ast.Argument) {
	if arg.Mut.Line != 0 {
		c.mutArgumentPlace(arg.Value, unknown, true)
	} else {
		c.expr(arg.Value, unknown)
	}
}

func (c *checker) argumentMode(arg ast.Argument, mutable bool) bool {
	if moving(arg.Value) {
		c.error(arg.Position(), "E4021", "unexpected move", "The function does not take this over. Write `x`, or `mut x` for a `mut` parameter.")
		return false
	}
	marked := arg.Mut.Line != 0
	if marked == mutable {
		return true
	}
	if mutable {
		c.error(anchor(arg.Value), "E4021", "missing mut", "The function changes this argument. Write `mut x`.")
	} else {
		c.error(arg.Mut, "E4021", "unexpected mut", "The function does not change this argument. Write it without `mut`.")
	}
	// The wrong marker supplies no expected type or mutable target (6.20).
	// Still check the expression, allowing rows as with an unknown borrow type.
	if _, field := ungroup(arg.Value).(*ast.Field); field {
		c.accessBase(arg.Value, nil, true)
	} else {
		c.expr(arg.Value, unknown)
	}
	return false
}

func moving(node ast.Expr) bool {
	n, ok := node.(*ast.Name)
	return ok && n.Move.Line != 0
}

func (c *checker) moveArgument(a ast.Argument, want *checkedType) expression {
	if moving(a.Value) {
		return c.expr(a.Value, want)
	}
	if a.Mut.Line == 0 {
		e := c.exprType(a.Value, want)
		if !e.place() {
			return c.recordBodyExpr(ungroup(a.Value), c.require(a.Value, e, want))
		}
	}
	c.error(a.Position(), "E4021", "expected move", "The function takes this over. Write `move x`.")
	return invalid()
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

func (c *checker) borrowArgument(arg ast.Argument, want, mutExpected *checkedType, mutable, utf8Bytes bool) expression {
	e := c.checkBorrow(arg, want, mutExpected, mutable, utf8Bytes)
	c.recordBorrow(arg)
	return e
}

func (c *checker) recordBorrow(arg ast.Argument) {
	c.body.expression(ungroup(arg.Value)).borrowed = true
}

func (c *checker) mutArgumentPlace(node ast.Expr, want *checkedType, allowRows bool) expression {
	// None has the syntax of a place, but its type comes from the parameter.
	if name, ok := ungroup(node).(*ast.Name); ok && name.Ref.Text == "None" {
		// Leave comparison to borrowType. An unknown length can make
		// even a comparison with the same type undetermined.
		return c.recordBodyExpr(name, c.exprType(node, want))
	}
	at := node.Position()
	// A whole keys argument is subject to the read-only rule even
	// when the mutable parameter is not a slice (25.2).
	if field, ok := ungroup(node).(*ast.Field); ok && field.Name.Text == "keys" {
		allowRows = true
	}
	return c.accessBase(node, &at, allowRows)
}

func (c *checker) checkBorrow(arg ast.Argument, want, mutExpected *checkedType, mutable, utf8Bytes bool) expression {
	if !c.argumentMode(arg, mutable) {
		return invalid()
	}
	node := arg.Value
	if mutable {
		place := c.mutArgumentPlace(node, mutExpected, want.kind == sliceKind && !want.columns || want == unknown)
		recordMutArgument(place)
		result := c.borrowType(node, place, want)
		if !c.mutableArgument(node, place) {
			return invalid()
		}
		return c.borrowColumnElement(node, result, want)
	}
	if literal, ok := ungroup(node).(*ast.ArrayLiteral); ok && want.kind == sliceKind && !want.columns {
		array := c.array(literal.Position(), int64(len(literal.Elems)), want.elem)
		if array.size == 0 && !array.open && !array.layoutLimited {
			return c.expr(node, unknown)
		}
		return c.expr(node, array)
	}
	var e expression
	if _, field := ungroup(node).(*ast.Field); field && want.kind == sliceKind && !want.columns {
		e = c.accessBase(node, nil, true)
	} else if want == anyPool || want == anyPoolOrMap {
		e = c.exprType(node, nil)
	} else {
		e = c.exprType(node, want)
	}
	if utf8Bytes && e.known() && e.typ.kind == stringKind {
		c.error(anchor(node), "E4001", "expected bytes", "A string is always valid UTF-8. These take a slice, list or array of `u8`.")
		e = invalid()
	} else {
		e = c.borrowType(node, e, want)
		if e.known() && e.typ.kind == resourceKind && !e.place() && want == e.typ {
			c.error(anchor(node), "E6006", "cannot lend a temporary resource", "Give it a name first, so that it can be ended.")
			return invalid()
		}
	}
	return c.recordBodyExpr(ungroup(node), c.borrowColumnElement(node, e, want))
}

func (c *checker) mutableArgument(node ast.Expr, place expression) bool {
	// A binding's mutability is independent of its type (17.2).
	checkMutable := place.immutableRoot || place.stringElement || !place.bad && (place.place() || place.typ != unknown)
	if checkMutable && (place.local == nil || !place.local.mutable || place.stringElement) {
		c.error(node.Position(), "E5003", "cannot pass an immutable place as mut", "")
		return false
	}
	return true
}

func (c *checker) borrowColumnElement(node ast.Expr, e expression, want *checkedType) expression {
	if want != unknown && e.known() && e.placeKind() == ColumnElementPlace {
		c.error(anchor(node), "E5012", "cannot borrow a column element",
			"An element of a column array or column slice is no single piece of memory. Pass the fields that are needed, `f(mut a[i].x)`, or read the element with `let` or `var`, with `copy` if its type needs it, pass that and write it back.")
		return invalid()
	}
	return e
}

func (c *checker) borrowType(node ast.Expr, e expression, want *checkedType) expression {
	if !e.known() {
		return e
	}
	if want == anyPool || want == anyPoolOrMap {
		if e.typ.kind != poolKind && !(want == anyPoolOrMap && e.typ.kind == mapKind) {
			message := "expected a pool"
			if want == anyPoolOrMap {
				message = "expected a pool or a map"
			}
			c.error(anchor(node), "E4001", message, "")
			return invalid()
		}
		return e
	}
	if want == anyList && e.typ.kind == listKind ||
		want == anyListOrMap && (e.typ.kind == listKind || e.typ.kind == mapKind) {
		return e
	}
	if want == anyMap {
		if e.typ.kind == mapKind {
			return e
		}
		c.error(anchor(node), "E4001", "expected a map", "")
		return invalid()
	}
	if want.kind == sliceKind && e.place() &&
		(e.typ.array() && e.typ.columns == want.columns || e.typ.kind == listKind && !want.columns) {
		match := c.matchTypes(e.typ.elem, want.elem)
		if match == matching && e.typ.array() && e.typ.length < 0 {
			match = undetermined
		}
		return c.requireMatch(node, e, match, want)
	}
	return c.require(node, e, want)
}
