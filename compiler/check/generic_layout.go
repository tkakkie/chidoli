package check

import "github.com/tkakkie/chidoli/compiler/lexer"

// Finish substituted storage dependencies before using the ordinary layout
// routines. Arguments of handles and pools have no bearing on their layout.
func (c *checker) layoutSpecialized(root *checkedType) {
	if root.generic != nil && !root.generic.decl.ready {
		return
	}
	type frame struct {
		typ  *checkedType
		next int
	}
	stack := []frame{{typ: root}}
	active := map[*checkedType]bool{root: true}
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		t := f.typ
		var child *checkedType
		var count int
		if t.generic != nil {
			members := c.specializeMembers(t)
			count = len(members)
			if f.next < count {
				child = members[f.next]
			}
		} else {
			count = t.argumentCount()
			if f.next < count {
				child = t.argument(f.next)
			}
		}
		if f.next < count {
			if child != nil && child.pending && !active[child] {
				active[child] = true
				stack = append(stack, frame{typ: child})
				continue
			}
			if child != nil && (active[child] || child.layoutError != "") {
				t.layoutError = child.layoutError
				if active[child] {
					t.layoutError = "recursive type"
				}
			}
			f.next++
			continue
		}
		t.pending = false
		if t.layoutError == "" {
			at := lexer.Position{}
			// exhaustiveness: omit unknownKind boolKind integerKind floatKind stringKind sliceKind listKind arenaKind distinctKind poolKind handleKind parameterKind
			switch t.kind {
			case structKind, unionKind:
				c.layoutRecord(t)
				c.copyClass(t)
			case arrayKind:
				c.sizeArray(t, at)
			case optionKind, resultKind:
				var l taggedLayout
				l.add(c, t.elem)
				if t.errType != nil {
					l.add(c, t.errType)
				}
				l.finish(c, t, at)
			default:
				panic("unexpected specialized storage type")
			}
		}
		delete(active, t)
		stack = stack[:i]
	}
}

func (c *checker) checkNamedUses(from int) {
	current := c.current
	for _, use := range c.namedUses[from:] {
		c.current = use.owner
		c.layout(use.typ)
		if message := use.typ.layoutError; message != "" {
			c.error(use.at, "E4012", message, "")
		}
	}
	c.current = current
}

// Copy kind depends on storage, even when layout is still symbolic.
func (c *checker) openCopyClass(root *checkedType) copyKind {
	todo := []*checkedType{root}
	seen := make(map[*checkedType]bool)
	result := copyOrdinary
	for len(todo) != 0 {
		i := len(todo) - 1
		t := todo[i]
		todo = todo[:i]
		if t == nil || seen[t] {
			continue
		}
		seen[t] = true
		switch {
		case t.open && t.generic != nil:
			todo = append(todo, c.specializeMembers(t)...)
		case t.open && (t.kind == optionKind || t.kind == resultKind):
			todo = append(todo, t.elem, t.errType)
		default:
			switch class := c.copyClass(t); class {
			case copyExplicit, copyForbidden:
				return class
			case copyUnknown:
				result = copyUnknown
			case copyOrdinary:
			default:
				panic("unexpected symbolic copy kind")
			}
		}
	}
	return result
}
