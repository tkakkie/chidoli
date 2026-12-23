package check

import (
	"slices"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Finish substituted storage dependencies before using the ordinary layout
// routines. Arguments of handles and pools have no bearing on their layout.
func (c *checker) layoutSpecialized(root *checkedType) {
	type frame struct {
		typ  *checkedType
		next int
		args []*checkedType
	}
	stack := []frame{{typ: root, next: -1}}
	active := map[*checkedType]bool{root: true}
	budget, limit := &c.programLayoutBudget, maxUseTokens
	inside := c.generics[c.current] != nil
	var rootBudget useBudget
	if inside {
		// Before reachability is known, concrete names in generic
		// declarations may draw from either of the two phase 7 budgets.
		// A single closure must still fit in one budget.
		budget, limit = &c.genericLayoutBudget, 2*maxUseTokens
	}
walk:
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		t := f.typ
		if f.next == -1 {
			if t.generic != nil {
				if !t.generic.decl.ready {
					return
				}
				// Cached members have already been expanded, either here
				// or by the use walk after it accounted for the origin.
				if t.generic.members == nil {
					if inside && !rootBudget.add(t, maxUseTokens) || !budget.add(t, limit) {
						break walk
					}
				}
				f.args = c.specializeMembers(t)
			}
			f.next = 0
		}
		count := t.argumentCount()
		if t.generic != nil {
			count = len(f.args)
		}
		if t.layoutError == "" && f.next < count {
			var child *checkedType
			if t.generic != nil {
				child = f.args[f.next]
			} else {
				child = t.argument(f.next)
			}
			switch {
			case child == nil:
			case child.layoutLimited:
				break walk
			case active[child]:
				t.layoutError = "recursive type"
			case child.layoutError != "":
				t.layoutError = child.layoutError
			case child.pending && child.hasIdentity():
				active[child] = true
				stack = append(stack, frame{typ: child, next: -1})
				continue
			case child.generic == nil && (child.record != nil || child.union != nil) && !child.layoutStarted:
				// Preparation owns the layout of non-generic declarations.
				// This use may have been reached through an unstored argument.
				return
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
	// A later request for an unfinished ancestor would hit the same limit.
	// The ordered use walk can still lay out an affordable earlier origin.
	for _, f := range stack {
		f.typ.layoutLimited = true
	}
}

func (c *checker) checkNamedUses(from int) {
	current := c.current
	for _, use := range c.namedUses[from:] {
		if use.typ.functionUse() {
			continue
		}
		c.current = use.owner
		c.layout(use.typ)
		if message := use.typ.layoutError; message != "" {
			c.error(use.at, "E4012", message, "")
		}
	}
	c.current = current
}

type copyShape struct {
	class  copyKind
	params []int
}

// Copy classification is an OR over stored parts. Describe that dependency
// once per declaration, without instantiating its members for every argument.
func (c *checker) genericCopy(g *genericDecl) copyShape {
	if !g.ready {
		return copyShape{class: copyUnknown}
	}
	if g.copy != nil && (g.copyStep == 0 || c.preparing && g.copyStep == c.prepareStep) {
		return *g.copy
	}
	if c.copyShapeSteps != nil {
		(*c.copyShapeSteps)++
	}
	var members []*checkedType
	c.recordTypes(g.decl, func(t ast.Type) { members = append(members, c.types[t]) })
	shape := c.symbolicCopy(members)
	g.copy, g.copyStep = &shape, 0
	if c.preparing && shape.class == copyUnknown {
		g.copyStep = c.prepareStep
	}
	return shape
}

func (c *checker) symbolicCopy(todo []*checkedType) copyShape {
	seen := make(map[*checkedType]bool)
	result := copyShape{class: copyOrdinary}
	for len(todo) != 0 {
		i := len(todo) - 1
		t := todo[i]
		todo = todo[:i]
		if t == nil || seen[t] {
			continue
		}
		seen[t] = true
		var class copyKind
		switch {
		case t.kind == parameterKind:
			result.params = append(result.params, t.parameter)
			continue
		case t.generic != nil:
			shape := c.genericCopy(t.generic.decl)
			for _, i := range shape.params {
				todo = append(todo, t.generic.args[i])
			}
			class = shape.class
		case t.kind == optionKind || t.kind == resultKind:
			todo = append(todo, t.elem, t.errType)
			continue
		case c.preparing && (t.record != nil || t.union != nil) && !t.layoutStarted:
			class = copyUnknown
		default:
			class = c.copyClass(t)
		}
		switch class {
		case copyExplicit, copyForbidden:
			return copyShape{class: class}
		case copyUnknown:
			result.class = copyUnknown
		case copyOrdinary:
		default:
			panic("unexpected symbolic copy kind")
		}
	}
	slices.Sort(result.params)
	result.params = slices.Compact(result.params)
	return result
}

func (c *checker) symbolicCopyClass(t *checkedType) copyKind {
	shape := c.symbolicCopy([]*checkedType{t})
	if len(shape.params) != 0 {
		return copyExplicit
	}
	return shape.class
}
