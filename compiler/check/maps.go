package check

import "github.com/tkakkie/chidoli/compiler/ast"

func (c *checker) mapType(n *ast.AppliedType, position typePosition) *checkedType {
	if position == valueTypeOnly || position == fieldType {
		c.error(n.Position(), "E4020", "type is not allowed here", "")
		if !c.deferViewElements(func() { c.mapArguments(n) }) {
			c.mapArguments(n)
		}
		return unknown
	}
	key, elem := c.mapArguments(n)
	if key == unknown || elem == unknown {
		return unknown
	}
	return &checkedType{kind: mapKind, keyType: key, elem: elem, size: 40, align: viewAlignment}
}

func (c *checker) mapArguments(n *ast.AppliedType) (key, elem *checkedType) {
	// Resolve the key before applying its more restrictive type rule.
	key = c.resolveIn(n.Args[0], mapKeyType).valueContext()
	base := key.underlying()
	if key != unknown && !base.integer() && base.kind != boolKind && key.kind != handleKind {
		c.error(n.Args[0].Position(), "E4020", "invalid map key type",
			"A key is an integer, a `bool`, a handle, or a distinct type of an integer or a `bool`.")
		key = unknown
	}
	return key, c.resolve(n.Args[1])
}

func (t *checkedType) rowElement(field string) *checkedType {
	switch {
	case t.kind == poolKind && field == "rows", t.kind == mapKind && field == "values":
		return t.elem
	case t.kind == mapKind && field == "keys":
		return t.keyType
	default:
		return nil
	}
}
