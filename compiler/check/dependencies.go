package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

func (c *checker) cycles(decls []ast.Decl) []ast.Decl {
	containment := make(map[ast.Decl][]ast.Decl)
	dependencies := make(map[ast.Decl][]ast.Decl)
	var nodes []ast.Decl
	stored := c.genericDependencies(decls)
	for _, decl := range decls {
		add := func(target ast.Decl) { dependencies[decl] = append(dependencies[decl], target) }
		element := func(target ast.Decl) {
			add(target)
			containment[decl] = append(containment[decl], target)
		}
		switch d := decl.(type) {
		case *ast.Struct, *ast.Union:
			nodes = append(nodes, d)
			for _, target := range stored[d] {
				element(target)
			}
			// Lengths check literal shapes without resolving their fields or payloads.
			length := func(target ast.Decl) {
				if _, ok := target.(*ast.Binding); ok {
					add(target)
				}
			}
			if stored != nil {
				element = nil // The projected graph already accounts for containment.
			}
			if u, ok := d.(*ast.Union); ok {
				for _, item := range c.records[u].cases {
					c.typeReferences(item.Payload, length, element, nil)
				}
			} else {
				for _, field := range c.fields[d.(*ast.Struct)] {
					c.typeReferences(field.Type, length, element, nil)
				}
			}
		case *ast.Binding:
			nodes = append(nodes, d)
			c.typeReferences(d.Type, add, add, add)
			if d.Value != nil {
				c.references(d.Value, add)
			}
		case *ast.Function, *ast.Extern, *ast.Resource, *ast.Distinct, *ast.Import:
		default:
			panic("unexpected declaration")
		}
	}
	components(nodes, containment, func(component []ast.Decl, cyclic bool) {
		if !cyclic {
			return
		}
		var first ast.Decl
		for _, d := range component {
			c.cyclic[d] = true
			t := c.records[d]
			t.layoutStarted, t.copyKind = true, copyUnknown
			if first == nil || earlier(d, first) {
				first = d
			}
		}
		c.current = first
		if u, ok := first.(*ast.Union); ok {
			c.error(u.Name.Position, "E4011", "recursive union", "")
		} else {
			c.error(first.(*ast.Struct).Name.Position, "E4011", "recursive struct", "")
		}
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
				c.cyclic[g] = true
				c.globals[g].typing, c.globals[g].evaluated = true, true
				if first == nil || earlier(g, first) {
					first = g
				}
			}
		}
		if first != nil {
			c.current = first
			c.error(first.Name.Position, "E7003", "cycle among global constants", "")
			// A length can close a cycle through several records. Prepare
			// those records in containment order before the constants.
			// Outside this component, users still need the declared types
			// of cyclic constants (6.10).
			if len(component) > 1 {
				order = order[:len(order)-len(component)]
				order = appendCycle(order, component, containment)
			}
		}
	})
	return order
}

func appendCycle(order, group []ast.Decl, containment map[ast.Decl][]ast.Decl) []ast.Decl {
	edges := make(map[ast.Decl][]ast.Decl)
	var records, constants []ast.Decl
	for _, d := range group {
		if _, ok := d.(*ast.Binding); ok {
			constants = append(constants, d)
		} else {
			records = append(records, d)
			edges[d] = nil
		}
	}
	for _, d := range records {
		for _, target := range containment[d] {
			if _, inside := edges[target]; inside {
				edges[d] = append(edges[d], target)
			}
		}
	}
	components(records, edges, func(group []ast.Decl, _ bool) {
		order = append(order, group...)
	})
	return append(order, constants...)
}

func earlier(a, b ast.Node) bool {
	return a.Position().Before(b.Position())
}

// Length dependencies and names in a global's declared type follow the
// written syntax through forbidden views. Record containment stops at views.
func (c *checker) typeReferences(t ast.Type, length, element, viewElement func(ast.Decl)) {
	for {
		switch n := t.(type) {
		case nil:
			return
		case *ast.NamedType:
			d := c.dependency(n.Name)
			if typ := c.records[d]; element != nil && typ != nil && (typ.record != nil || typ.union != nil) && c.generics[d] == nil {
				element(d)
			}
			return
		case *ast.ArrayType:
			c.references(n.Length, length)
			t = n.Elem
		case *ast.SliceType:
			t, element = n.Elem, viewElement
		case *ast.AppliedType:
			info := builtin.Types[n.Name.Unqualified()]
			if info.Arity != 0 {
				if !info.StoresArgs {
					element = viewElement
				}
			} else {
				d := c.dependency(n.Name)
				if g := c.generics[d]; g != nil && g.fn == nil && len(g.params) == len(n.Args) && element != nil {
					element(d)
				}
				element = viewElement
			}
			for _, arg := range n.Args[:len(n.Args)-1] {
				c.typeReferences(arg, length, element, viewElement)
			}
			t = n.Args[len(n.Args)-1]
		default:
			panic("unexpected type syntax")
		}
	}
}

// Cycle edges are syntactic, including arguments of forbidden calls.
func (c *checker) references(e ast.Expr, add func(ast.Decl)) {
	var inline [8]ast.Expr
	stack := inline[:0]
	for {
		switch n := e.(type) {
		case *ast.Propagate:
			e = n.Value
			continue
		case *ast.CaseValue:
			if u, ok := c.dependency(n.Union).(*ast.Union); ok {
				add(u)
			}
			for _, arg := range n.Args {
				c.references(arg, add)
			}
		case *ast.Name:
			if g, ok := c.dependency(n.Ref).(*ast.Binding); ok {
				add(g)
			}
		case *ast.StructLiteral:
			if record, ok := c.dependency(n.Name).(*ast.Struct); ok {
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
func components[N comparable](decls []N, edges map[N][]N, report func([]N, bool)) {
	type frame struct {
		decl             N
		rest             []N
		index, low, base int
		self             bool
	}
	// Positive indices belong to active members. A negative index marks
	// a completed component and zero marks a node that has not been seen.
	indices := make(map[N]int)
	var members []N
	var walk []frame
	push := func(d N) {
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
