package check

import "github.com/tkakkie/chidoli/compiler/ast"

func (c *checker) cycles(decls []ast.Decl) {
	containment := make(map[ast.Decl][]ast.Decl)
	dependencies := make(map[ast.Decl][]ast.Decl)
	for _, decl := range decls {
		add := func(target ast.Decl) { dependencies[decl] = append(dependencies[decl], target) }
		switch d := decl.(type) {
		case *ast.Struct:
			for _, field := range c.fields[d] {
				c.typeReferences(field.Type, add, func(target ast.Decl) {
					add(target)
					containment[d] = append(containment[d], target)
				})
			}
		case *ast.Binding:
			c.typeReferences(d.Type, add, add)
			if d.Value != nil {
				c.references(d.Value, add)
			}
		case *ast.Function:
		default:
			panic("unexpected declaration")
		}
	}
	cyclicComponents(decls, containment, func(component []ast.Decl) {
		var first *ast.Struct
		for _, d := range component {
			record := d.(*ast.Struct)
			c.recursive[record] = true
			if first == nil || earlier(record, first) {
				first = record
			}
		}
		c.error(first.Name.Position, "E4011", "recursive struct", "")
	})
	cyclicComponents(decls, dependencies, func(component []ast.Decl) {
		var first *ast.Binding
		for _, d := range component {
			if g, ok := d.(*ast.Binding); ok {
				c.globals[g].cyclic = true
				if first == nil || earlier(g, first) {
					first = g
				}
			}
		}
		if first != nil {
			c.error(first.Name.Position, "E7003", "cycle among global constants", "")
		}
	})
}

func earlier(a, b ast.Node) bool {
	x, y := a.Position(), b.Position()
	return x.Line < y.Line || x.Line == y.Line && x.Column < y.Column
}

func (c *checker) typeReferences(t ast.Type, length, element func(ast.Decl)) {
	switch n := t.(type) {
	case nil:
	case *ast.NamedType:
		if record, ok := c.names[n.Name.Text].(*ast.Struct); ok {
			element(record)
		}
	case *ast.ArrayType:
		c.references(n.Length, length)
		c.typeReferences(n.Elem, length, element)
	default:
		panic("unexpected type syntax")
	}
}

// Cycle edges are syntactic, including arguments of forbidden calls.
func (c *checker) references(e ast.Expr, add func(ast.Decl)) {
	var inline [8]ast.Expr
	stack := inline[:0]
	for {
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
				c.references(arg, add)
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

// Tarjan's algorithm finds all cyclic components in source traversal order.
func cyclicComponents(decls []ast.Decl, edges map[ast.Decl][]ast.Decl, report func([]ast.Decl)) {
	type visit struct {
		index, low int
		active     bool
	}
	visits := make(map[ast.Decl]*visit)
	var stack []ast.Decl
	var walk func(ast.Decl)
	walk = func(d ast.Decl) {
		index := len(visits) + 1
		v := &visit{index, index, true}
		visits[d] = v
		base := len(stack)
		stack = append(stack, d)
		self := false
		for _, target := range edges[d] {
			self = self || target == d
			if next := visits[target]; next == nil {
				walk(target)
				v.low = min(v.low, visits[target].low)
			} else if next.active {
				v.low = min(v.low, next.index)
			}
		}
		if v.low == v.index {
			component := stack[base:]
			for _, member := range component {
				visits[member].active = false
			}
			if self || len(component) > 1 {
				report(component)
			}
			stack = stack[:base]
		}
	}
	for _, d := range decls {
		if visits[d] == nil {
			walk(d)
		}
	}
}
