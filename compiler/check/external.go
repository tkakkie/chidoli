package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func (c *checker) external(node ast.Type, mode lexer.Kind, result bool) {
	t := c.resolveIn(node, externalType)
	if t == unknown {
		// A known declaration in this position rules out a primitive even
		// when a diagnostic in the declaration hides its type.
		if n, ok := node.(*ast.NamedType); ok && mode == "" && c.hidden(n.Name) {
			if decl := c.lookup(n.Name); decl != nil {
				c.error(node.Position(), "E4020", "invalid C function type", externalHelp(c.records[decl], mode, result, false))
			}
		}
		return
	}
	var allowed, badBits bool
	switch mode {
	case "":
		allowed = t.numeric() || t.kind == boolKind || result && t.kind == optionKind && t.elem.kind == resourceKind
	case "move":
		allowed = t.kind == resourceKind
	case "ref", "mut":
		value := t
		if t.kind == sliceKind {
			value = t.elem
		}
		shape := c.externalShape(value)
		badBits = shape.badBits
		allowed = t.kind == resourceKind || mode == "ref" && t.kind == stringKind ||
			!t.columns && shape.valid && (mode == "ref" || !badBits)
	default:
		panic("unexpected C mode")
	}
	at := node.Position()
	if !allowed {
		c.error(at, "E4020", "invalid C function type", externalHelp(t, mode, result, badBits))
		c.types[node] = unknown
		return
	}
	if result && t.kind == optionKind {
		t = t.elem
	}
	if (result || mode == "move") && t.kind == resourceKind && t.resource.Name.File != at.File {
		c.error(at, "E4035", "C must take or give a resource in its declaring module", "")
	}
}

type cValueShape struct {
	valid   bool // A C value with bool.
	badBits bool // C could write a representation that is not a value.
}

func (c *checker) externalShape(t *checkedType) cValueShape {
	if t == nil {
		return cValueShape{}
	}
	t = t.underlying()
	// exhaustiveness: omit distinctKind
	switch t.kind {
	case integerKind, floatKind:
		return cValueShape{valid: true}
	case boolKind:
		return cValueShape{valid: true, badBits: true}
	case unionKind, optionKind, resultKind, handleKind:
		return cValueShape{badBits: true}
	case arrayKind, structKind:
		if shape, ok := c.externalShapes[t]; ok {
			return shape
		}
		if c.externalShapes == nil {
			c.externalShapes = make(map[*checkedType]cValueShape)
		}
		c.externalShapes[t] = cValueShape{} // An erroneous recursive type is invalid.
		var shape cValueShape
		if t.array() {
			shape = c.externalShape(t.elem)
			shape.valid = shape.valid && !t.columns && t.length > 0
		} else {
			fields := c.fields[t.record]
			shape.valid = t.generic == nil && len(fields) > 0
			for i, field := range fields {
				ft := c.types[field.Type]
				if t.generic != nil && i < len(t.generic.members) {
					ft = t.generic.members[i]
				}
				part := c.externalShape(ft)
				shape.valid = shape.valid && part.valid
				shape.badBits = shape.badBits || part.badBits
			}
		}
		c.externalShapes[t] = shape
		return shape
	case unknownKind, parameterKind, stringKind, sliceKind, listKind, mapKind, poolKind, arenaKind, resourceKind:
		return cValueShape{}
	default:
		panic("unexpected C value kind")
	}
}

func externalHelp(t *checkedType, mode lexer.Kind, result, badBits bool) string {
	const primitive = "A C function takes and returns only numbers and `bool`."
	switch {
	case t == nil:
		return primitive
	case result && t.kind == resourceKind:
		return "Opening can fail: write `Option[R]`. A null pointer of C is `None`."
	case mode == "mut" && badBits:
		return "C could write bytes that are no value. Pass numbers and convert them."
	case t.kind == listKind || t.kind == mapKind || t.kind == poolKind || t.kind == arenaKind:
		return "C cannot use it. Let the C function take a slice, `ref []T` or `mut []T`."
	case !result && mode == "" && t.kind == structKind:
		return "Pass it with `ref`: C gets a pointer."
	case !result && mode == "" && t.kind == stringKind:
		return "Write `ref` before the type: `p: ref str`."
	case !result && mode == "" && t.kind == sliceKind:
		return "Write `ref` or `mut` before the type, for example `p: ref []T`."
	case result && t.kind == stringKind:
		return "A string cannot be returned. Let the caller pass a list of `u8` as `mut` to fill."
	case result && t.kind == sliceKind:
		return "Let the caller make it, and pass it as `mut`."
	case mode == "" && !t.owns():
		return primitive
	default:
		return ""
	}
}
