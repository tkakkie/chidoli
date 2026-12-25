package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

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
				if p := g.names[t.Name.Unqualified()]; p != nil {
					if !stored[p] {
						stored[p] = true
						todo = append(todo, waiting[p]...)
						delete(waiting, p)
					}
					continue
				}
			}
			d := c.dependency(t.Name)
			if typ := c.records[d]; c.generics[d] == nil && typ != nil && (typ.record != nil || typ.union != nil) {
				edges[u.owner] = append(edges[u.owner], d)
			}
		case *ast.AppliedType:
			info := builtin.Types[t.Name.Unqualified()]
			if info.StoresArgs {
				for _, arg := range t.Args {
					todo = append(todo, use{u.owner, arg})
				}
			} else if info.Arity == 0 {
				d := c.dependency(t.Name)
				if g := c.generics[d]; g != nil && c.records[d] != nil && len(g.params) == len(t.Args) {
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
	for _, g := range c.generics {
		for i, p := range g.params {
			if stored[p] {
				g.stored = append(g.stored, i)
			}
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
				if p := g.names[t.Name.Unqualified()]; p != nil {
					edges[params[p]] = append(edges[params[p]], v.id)
				}
			case *ast.ArrayType:
				add(t.Elem, 0)
			case *ast.SliceType:
				add(t.Elem, 0)
			case *ast.AppliedType:
				target := c.generics[c.dependency(t.Name)]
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

// Only calls can name functions. Type declarations cannot be on a cycle
// through a function, so phase 4 has already checked the other cycles.
func (c *checker) growingFunctionCycle(decls []ast.Decl) *Diagnostics {
	var nodes []*checkedType
	edges := make(map[*checkedType][]*checkedType)
	owners := make(map[*checkedType]*genericDecl)
	for _, decl := range decls {
		g := c.generics[decl]
		if g == nil || g.fn == nil {
			continue
		}
		for _, param := range g.params {
			owners[param] = g
			nodes = append(nodes, param)
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	var arguments []*checkedType
	seen := make(map[*checkedType]bool)
	for _, decl := range decls {
		g := c.generics[decl]
		if g == nil || g.fn == nil {
			continue
		}
		for _, use := range g.named {
			if !use.functionUse() || !use.open || seen[use] {
				continue
			}
			seen[use] = true
			for i, arg := range use.generic.args {
				if !arg.open {
					continue
				}
				edges[arg] = append(edges[arg], use.generic.decl.params[i])
				arguments = append(arguments, arg)
			}
		}
	}
	walkTypeArguments(arguments, func(t *checkedType) bool {
		if !t.open || t.kind == parameterKind {
			return false
		}
		nodes = append(nodes, t)
		for i := range t.argumentCount() {
			child := t.argument(i)
			if child.open {
				edges[child] = append(edges[child], t)
			}
		}
		return true
	})
	var first *genericDecl
	components(nodes, edges, func(group []*checkedType, cyclic bool) {
		if !cyclic {
			return
		}
		grows := false
		for _, t := range group {
			grows = grows || t.kind != parameterKind
		}
		if grows {
			for _, t := range group {
				if owner := owners[t]; owner != nil && (first == nil || earlier(owner.decl, first.decl)) {
					first = owner
				}
			}
		}
	})
	if first == nil {
		return nil
	}
	return &Diagnostics{Diagnostic: lexer.Diagnostic{
		Position: first.name.Position, Code: "E4033", Message: "generic functions require an unbounded chain of uses",
	}}
}
