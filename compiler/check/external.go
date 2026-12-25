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
		if mode == "" {
			var name ast.Reference
			switch n := node.(type) {
			case *ast.NamedType:
				name = n.Name
			case *ast.AppliedType:
				name = n.Name
			case *ast.ArrayType, *ast.SliceType:
				return
			default:
				panic("unexpected external type syntax")
			}
			if decl := c.lookup(name); decl != nil && c.hidden(name) {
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
			!t.columns && shape.status == cValueValid && (mode == "ref" || !badBits)
		if shape.status == cValueUnknown && !t.columns && (mode == "ref" || !badBits) {
			c.types[node] = unknown
			return
		}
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

type cValueStatus uint8

// Order by how decisively a part rules out a C value with bool.
const (
	cValueValid cValueStatus = iota
	cValueUnknown
	cValueInvalid
)

type cValueShape struct {
	status  cValueStatus
	badBits bool // C could write a representation that is not a value.
}

func (c *checker) externalShape(t *checkedType) cValueShape {
	if t == nil {
		return cValueShape{status: cValueUnknown}
	}
	t = t.underlying()
	// exhaustiveness: omit distinctKind
	switch t.kind {
	case integerKind, floatKind:
		return cValueShape{}
	case boolKind:
		return cValueShape{badBits: true}
	case unionKind, optionKind, resultKind, handleKind:
		return cValueShape{status: cValueInvalid, badBits: true}
	case laneKind:
		return cValueShape{status: cValueInvalid, badBits: t.mask()}
	case arrayKind, structKind:
		if t.kind == structKind && (c.cyclic[t.record] || len(c.fields[t.record]) == 0 ||
			t.layoutError != "" || t.generic != nil && t.size == 0) {
			return cValueShape{status: cValueUnknown}
		}
		if shape, ok := c.externalShapes[t]; ok {
			return shape
		}
		if c.externalShapes == nil {
			c.externalShapes = make(map[*checkedType]cValueShape)
		}
		c.externalShapes[t] = cValueShape{status: cValueUnknown}
		var shape cValueShape
		if t.array() {
			shape = c.externalShape(t.elem)
			switch {
			case t.columns || t.length == 0:
				shape.status = cValueInvalid
			case t.length < 0:
				shape.status = max(shape.status, cValueUnknown)
			}
		} else {
			if t.generic != nil {
				shape.status = cValueInvalid
			}
			for i, field := range c.fields[t.record] {
				ft := c.types[field.Type]
				if t.generic != nil {
					ft = c.fieldType(t, i)
				}
				part := c.externalShape(ft)
				shape.status = max(shape.status, part.status)
				shape.badBits = shape.badBits || part.badBits
			}
		}
		c.externalShapes[t] = shape
		return shape
	case unknownKind, parameterKind:
		return cValueShape{status: cValueUnknown}
	case stringKind, sliceKind, listKind, mapKind, poolKind, arenaKind, resourceKind:
		return cValueShape{status: cValueInvalid}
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
