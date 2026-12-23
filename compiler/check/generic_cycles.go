package check

import "github.com/tkakkie/chidoli/compiler/ast"

// recordTypes visits the fields and cases that contribute to a declaration.
func (c *checker) recordTypes(d ast.Decl, visit func(ast.Type)) {
	t := c.records[d]
	if t == nil {
		return
	}
	for _, f := range c.fields[t.record] {
		visit(f.Type)
	}
	for _, item := range t.cases {
		if item.Payload != nil {
			visit(item.Payload)
		}
	}
}

// Containment through an application follows only parameters that the
// declaration stores. Defer an argument subtree until its parameter is
// known to be stored, and visit each such subtree once.
func (c *checker) genericDependencies(decls []ast.Decl) map[ast.Decl][]ast.Decl {
	if len(c.generics) == 0 {
		return nil
	}
	c.growingCycles(decls)
	type use struct {
		owner ast.Decl
		typ   ast.Type
	}
	edges := make(map[ast.Decl][]ast.Decl)
	stored := make(map[*checkedType]bool)
	waiting := make(map[*checkedType][]use)
	var todo []use
	for _, d := range decls {
		c.recordTypes(d, func(t ast.Type) { todo = append(todo, use{d, t}) })
	}
	for len(todo) != 0 {
		i := len(todo) - 1
		u := todo[i]
		todo = todo[:i]
		switch t := u.typ.(type) {
		case *ast.ArrayType:
			todo = append(todo, use{u.owner, t.Elem})
		case *ast.SliceType:
		case *ast.NamedType:
			if g := c.generics[u.owner]; g != nil {
				if p := g.names[t.Name.Text]; p != nil {
					if !stored[p] {
						stored[p] = true
						todo = append(todo, waiting[p]...)
						delete(waiting, p)
					}
					continue
				}
			}
			d := c.names[t.Name.Text]
			if typ := c.records[d]; c.generics[d] == nil && typ != nil && (typ.record != nil || typ.union != nil) {
				edges[u.owner] = append(edges[u.owner], d)
			}
		case *ast.AppliedType:
			switch t.Name.Text {
			case ast.OptionName, ast.ResultName:
				for _, arg := range t.Args {
					todo = append(todo, use{u.owner, arg})
				}
			case ast.ListName, ast.HandleName, ast.PoolName:
			default:
				d := c.names[t.Name.Text]
				if g := c.generics[d]; g != nil && len(g.params) == len(t.Args) {
					edges[u.owner] = append(edges[u.owner], d)
					for i, p := range g.params {
						arg := use{u.owner, t.Args[i]}
						if stored[p] {
							todo = append(todo, arg)
						} else {
							waiting[p] = append(waiting[p], arg)
						}
					}
				}
			}
		default:
			panic("unexpected containment syntax")
		}
	}
	return edges
}

// Represent each type expression by a vertex between the parameters in
// it and its uses as an argument. This shares the inner part of nested
// arguments instead of adding an edge for every ancestor of every name.
func (c *checker) growingCycles(decls []ast.Decl) {
	var nodes []int
	edges := make(map[int][]int)
	growth := make(map[int]int)
	params := make(map[*checkedType]int)
	owners := make(map[int]ast.Decl)
	node := func() int {
		id := len(nodes) + 1
		nodes = append(nodes, id)
		return id
	}
	for _, d := range decls {
		if g := c.generics[d]; g != nil {
			for _, p := range g.params {
				id := node()
				params[p], owners[id] = id, d
			}
		}
	}
	type visit struct {
		typ ast.Type
		id  int
	}
	for _, d := range decls {
		g := c.generics[d]
		if g == nil {
			continue
		}
		var todo []visit
		c.recordTypes(d, func(t ast.Type) { todo = append(todo, visit{t, node()}) })
		for len(todo) != 0 {
			last := len(todo) - 1
			v := todo[last]
			todo = todo[:last]
			add := func(t ast.Type, target int) {
				id := node()
				if target != 0 {
					edges[id] = append(edges[id], target)
				}
				edges[id] = append(edges[id], v.id)
				growth[id] = v.id
				todo = append(todo, visit{t, id})
			}
			switch t := v.typ.(type) {
			case *ast.NamedType:
				if p := g.names[t.Name.Text]; p != nil {
					edges[params[p]] = append(edges[params[p]], v.id)
				}
			case *ast.ArrayType:
				add(t.Elem, 0)
			case *ast.SliceType:
				add(t.Elem, 0)
			case *ast.AppliedType:
				target := c.generics[c.names[t.Name.Text]]
				for i, arg := range t.Args {
					id := 0
					if target != nil && len(t.Args) == len(target.params) {
						id = params[target.params[i]]
					}
					add(arg, id)
				}
			default:
				panic("unexpected generic dependency syntax")
			}
		}
	}
	groups := make(map[ast.Decl][]ast.Decl)
	inGroup := make(map[int]bool)
	components(nodes, edges, func(group []int, cyclic bool) {
		if !cyclic {
			return
		}
		for _, id := range group {
			inGroup[id] = true
		}
		grows := false
		for _, id := range group {
			grows = grows || inGroup[growth[id]]
		}
		var first ast.Decl
		for _, id := range group {
			delete(inGroup, id)
			if d := owners[id]; grows && d != nil {
				if first == nil {
					first = d
				}
				groups[d] = append(groups[d], first)
				groups[first] = append(groups[first], d)
			}
		}
	})
	components(decls, groups, func(group []ast.Decl, cyclic bool) {
		if !cyclic {
			return
		}
		first := group[0]
		for _, d := range group {
			c.cyclic[d] = true
			if earlier(d, first) {
				first = d
			}
		}
		c.current = first
		c.error(c.generics[first].name.Position, "E4033", "generic types require an unbounded chain of uses", "")
	})
}
