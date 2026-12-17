package check

import "github.com/tkakkie/chidoli/compiler/ast"

func (c *checker) cycles(decls []ast.Decl) []ast.Decl {
	containment := make(map[ast.Decl][]ast.Decl)
	dependencies := make(map[ast.Decl][]ast.Decl)
	var nodes []ast.Decl
	for _, decl := range decls {
		add := func(target ast.Decl) { dependencies[decl] = append(dependencies[decl], target) }
		// exhaustiveness: omit *Union *Distinct *Extern
		switch d := decl.(type) {
		case *ast.Struct:
			nodes = append(nodes, d)
			// Lengths check literal shapes without resolving their struct fields.
			length := func(target ast.Decl) {
				if _, ok := target.(*ast.Binding); ok {
					add(target)
				}
			}
			for _, field := range c.fields[d] {
				c.typeReferences(field.Type, length, func(target ast.Decl) {
					add(target)
					containment[d] = append(containment[d], target)
				})
			}
		case *ast.Binding:
			nodes = append(nodes, d)
			c.typeReferences(d.Type, add, add)
			if d.Value != nil {
				c.references(d.Value, add)
			}
		case *ast.Function:
		default:
			panic("unexpected declaration")
		}
	}
	components(nodes, containment, func(component []ast.Decl, cyclic bool) {
		if !cyclic {
			return
		}
		var first *ast.Struct
		for _, d := range component {
			record := d.(*ast.Struct)
			if first == nil || earlier(record, first) {
				first = record
			}
		}
		c.error(first.Name.Position, "E4011", "recursive struct", "")
	})
	order := make([]ast.Decl, 0, len(nodes))
	components(nodes, dependencies, func(component []ast.Decl, cyclic bool) {
		order = append(order, component...)
		if !cyclic {
			return
		}
		var first *ast.Binding
		for _, d := range component {
			if g, ok := d.(*ast.Binding); ok {
				if first == nil || earlier(g, first) {
					first = g
				}
			}
		}
		if first != nil {
			c.error(first.Name.Position, "E7003", "cycle among global constants", "")
		}
	})
	return order
}

func earlier(a, b ast.Node) bool {
	x, y := a.Position(), b.Position()
	return x.Line < y.Line || x.Line == y.Line && x.Column < y.Column
}

func (c *checker) typeReferences(t ast.Type, length, element func(ast.Decl)) {
	// exhaustiveness: omit *OptionType *ResultType
	switch n := t.(type) {
	case nil:
	case *ast.NamedType:
		if record, ok := c.names[n.Name.Text].(*ast.Struct); ok && element != nil {
			element(record)
		}
	case *ast.ArrayType:
		c.references(n.Length, length)
		c.typeReferences(n.Elem, length, element)
	case *ast.SliceType:
		c.typeReferences(n.Elem, length, nil)
	case *ast.ListType:
		c.typeReferences(n.Elem, length, nil)
	default:
		panic("unexpected type syntax")
	}
}

// Cycle edges are syntactic, including arguments of forbidden calls.
func (c *checker) references(e ast.Expr, add func(ast.Decl)) {
	var inline [8]ast.Expr
	stack := inline[:0]
	for {
		// exhaustiveness: omit *CaseValue *Propagate
		switch n := e.(type) {
		case *ast.Name:
			if g, ok := c.names[n.Token.Text].(*ast.Binding); ok {
				add(g)
			}
		case *ast.StructLiteral:
			if record, ok := c.names[n.Name.Text].(*ast.Struct); ok {
				add(record)
			}
			for _, field := range n.Fields {
				c.references(field.Value, add)
			}
		case *ast.ArrayLiteral:
			for _, elem := range n.Elems {
				c.references(elem, add)
			}
		case *ast.Call:
			for _, arg := range n.Args {
				c.references(arg.Value, add)
			}
		case *ast.Binary:
			stack = append(stack, n.Right)
			e = n.Left
			continue
		case *ast.Unary:
			e = n.Value
			continue
		case *ast.Group:
			e = n.Value
			continue
		case *ast.Field:
			e = n.Base
			continue
		case *ast.Index:
			stack = append(stack, n.Index)
			e = n.Base
			continue
		case *ast.Literal:
		default:
			panic("unexpected expression syntax")
		}
		if len(stack) == 0 {
			return
		}
		i := len(stack) - 1
		e = stack[i]
		stack = stack[:i]
	}
}

// Tarjan's algorithm visits components in dependency order. The walk
// stack saves the next edge separately from the stack of active members.
func components(decls []ast.Decl, edges map[ast.Decl][]ast.Decl, report func([]ast.Decl, bool)) {
	type frame struct {
		decl             ast.Decl
		rest             []ast.Decl
		index, low, base int
		self             bool
	}
	// Positive indices belong to active members. A negative index marks
	// a completed component and zero marks a node that has not been seen.
	indices := make(map[ast.Decl]int)
	var members []ast.Decl
	var walk []frame
	push := func(d ast.Decl) {
		index := len(indices) + 1
		indices[d] = index
		walk = append(walk, frame{d, edges[d], index, index, len(members), false})
		members = append(members, d)
	}
	for _, d := range decls {
		if indices[d] != 0 {
			continue
		}
		push(d)
		for len(walk) != 0 {
			i := len(walk) - 1
			f := &walk[i]
			if len(f.rest) != 0 {
				target := f.rest[0]
				f.rest = f.rest[1:]
				f.self = f.self || target == f.decl
				if next := indices[target]; next == 0 {
					push(target)
				} else if next > 0 {
					f.low = min(f.low, next)
				}
				continue
			}
			if f.low == f.index {
				component := members[f.base:]
				for _, member := range component {
					indices[member] = -1
				}
				report(component, f.self || len(component) > 1)
				members = members[:f.base]
			}
			if i != 0 {
				walk[i-1].low = min(walk[i-1].low, f.low)
			}
			walk = walk[:i]
		}
	}
}
