package check

import "github.com/tkakkie/chidoli/compiler/ast"

// Each trie node represents a path prefix. uses counts all places with
// that prefix, including the mut argument itself. end marks an exact use.
type placeTrie struct {
	children map[string]*placeTrie
	uses     int
	end      bool
}

func (f *flowCheck) checkBorrows() {
	if len(f.muts) != 0 {
		var root placeTrie
		for _, place := range f.places {
			f.borrowPath(&root, place, true)
		}
		for _, arg := range f.muts {
			if f.borrowPath(&root, arg.Value, false) {
				f.error(arg.Mut, "E5009", "place passed as mut is used elsewhere in the statement")
			}
		}
	}
	f.places = f.places[:0]
	f.muts = f.muts[:0]
}

// Insert every maximal place once, then query only mut paths. Each step
// costs one trie lookup. Index expressions have their own places in f.expr.
func (f *flowCheck) borrowPath(t *placeTrie, node ast.Expr, insert bool) bool {
	var inline [8]string
	steps := inline[:0]
collect:
	for {
		// exhaustiveness: omit *Group *Literal *Unary *Binary *Call *ArrayLiteral *StructLiteral
		// exhaustiveness: omit *CaseValue *Propagate
		switch n := ungroup(node).(type) {
		case *ast.Field:
			steps = append(steps, n.Name.Text)
			node = n.Base
		case *ast.Index:
			steps = append(steps, "") // All indices match, and no field is empty.
			node = n.Base
		case *ast.Name:
			steps = append(steps, n.Token.Text)
			break collect
		default:
			panic("unexpected place syntax")
		}
	}
	for i := len(steps) - 1; i >= 0; i-- {
		f.borrowSteps++
		if !insert && t.end {
			return true // Another place ends at a proper prefix.
		}
		step := steps[i]
		child := t.children[step]
		if insert {
			if child == nil {
				if t.children == nil {
					t.children = make(map[string]*placeTrie)
				}
				child = &placeTrie{}
				t.children[step] = child
			}
			child.uses++
		}
		t = child
	}
	if insert {
		t.end = true
		return false
	}
	return t.uses > 1 // Equal or longer path.
}
