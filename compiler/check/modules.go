package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Public interfaces inspect named types and their arguments, but leave the
// members of a named type to that type's own declaration.
func (c *checker) checkModuleInterfaces(p *ast.Program) {
	if len(p.Modules) <= 1 && len(p.Public) == 0 {
		return
	}
	symbols := make(map[string]*ast.Extern)
	visibility := make(map[*checkedType]bool)
	for _, decl := range p.Decls {
		c.current = decl
		if ext, ok := decl.(*ast.Extern); ok {
			symbol := string(ext.Symbol.Value)
			if first := symbols[symbol]; first == nil {
				symbols[symbol] = ext
			} else if first.Name.File != ext.Name.File && !c.sameExternalType(first, ext) {
				c.error(ext.Symbol.Position, "E3007", "conflicting declaration of C function "+symbol, "")
			}
		}
		if !p.Public[decl] {
			continue
		}
		checkType := func(t *checkedType, at lexer.Position) {
			if containsPrivate(t, visibility) {
				c.error(at, "E3011", "private type in a public declaration",
					"Write `pub` before the declaration of the type, or leave it out here.")
			}
		}
		checkWritten := func(types map[ast.Type]*checkedType, node ast.Type) {
			if node != nil {
				checkType(types[node], node.Position())
			}
		}
		switch d := decl.(type) {
		case *ast.Binding:
			if d.Type == nil {
				checkType(c.globals[d].typ, d.Name.Position)
			} else {
				checkWritten(c.types, d.Type)
			}
		case *ast.Function:
			types := c.bodies[d].types
			for _, param := range d.Params {
				checkWritten(types, param.Type)
			}
			checkWritten(types, d.Result)
		case *ast.Extern:
			for _, param := range d.Params {
				checkWritten(c.types, param.Type)
			}
			checkWritten(c.types, d.Result)
		case *ast.Struct, *ast.Union:
			c.recordTypes(d, func(node ast.Type) { checkWritten(c.types, node) })
		case *ast.Resource, *ast.Distinct, *ast.Import:
		default:
			panic("unexpected public declaration")
		}
	}
}

func (c *checker) sameExternalType(a, b *ast.Extern) bool {
	if len(a.Params) != len(b.Params) {
		return false
	}
	same := func(x, y ast.Type) bool {
		first, second := c.types[x], c.types[y]
		return first == unknown || second == unknown || first == second
	}
	for i, param := range a.Params {
		other := b.Params[i]
		if param.Mode.Kind != other.Mode.Kind || !same(param.Type, other.Type) {
			return false
		}
	}
	return same(a.Result, b.Result)
}

func containsPrivate(root *checkedType, memo map[*checkedType]bool) bool {
	if root == nil {
		return false
	}
	type frame struct {
		typ  *checkedType
		next int
	}
	walk := []frame{{typ: root}}
	for len(walk) != 0 {
		i := len(walk) - 1
		front := &walk[i]
		t := front.typ
		if _, known := memo[t]; !known {
			if t.private || front.next == t.argumentCount() {
				memo[t] = t.private
			} else {
				arg := t.argument(front.next)
				if private, known := memo[arg]; !known {
					walk = append(walk, frame{typ: arg})
					continue
				} else if private {
					memo[t] = true
				} else {
					front.next++
					continue
				}
			}
		}
		walk = walk[:i]
	}
	return memo[root]
}

func (c *checker) importTarget(name ast.Reference) (ast.ImportTarget, bool) {
	d, ok := c.names[declarationKey{name.File, name.Qualifier}].(*ast.Import)
	if !ok {
		return ast.ImportTarget{}, false
	}
	target, found := c.syntax.Imports[d]
	return target, found && !target.Missing
}

func (c *checker) lookup(name ast.Reference) ast.Decl {
	key := declarationKey{name.File, name.Text}
	if name.Qualifier == "" {
		return c.names[key]
	}
	target, found := c.importTarget(name)
	if !found {
		return nil
	}
	key.file = target.File
	decl := c.names[key]
	if _, isImport := decl.(*ast.Import); isImport {
		return nil
	}
	return decl
}

// available checks a pair before its role or the parts that depend on it.
func (c *checker) available(name ast.Reference) bool {
	if c.hidden(name) {
		return false
	}
	if name.Qualifier != "" {
		if _, ok := c.importTarget(name); !ok {
			return false // The import could not bind a module.
		}
		decl := c.lookup(name)
		if decl == nil {
			c.wrongName(name)
			return false
		}
		if !c.syntax.Public[decl] {
			c.error(name.Position, "E3010", "private declaration "+name.Spelling(),
				"Write `pub` before its declaration in the other file.")
			return false
		}
	}
	return true
}

func (c *checker) dependency(name ast.Reference) ast.Decl {
	d := c.lookup(name)
	if name.Qualifier != "" && !c.syntax.Public[d] {
		return nil
	}
	return d
}

func (c *checker) importErrors(p *ast.Program) {
	if len(p.Imports) == 0 {
		return
	}
	files := make([]lexer.FileIndex, len(p.Modules))
	edges := make(map[lexer.FileIndex][]lexer.FileIndex)
	var imports []*ast.Import
	for i := range files {
		files[i] = lexer.FileIndex(i)
	}
	for _, decl := range p.Decls {
		d, ok := decl.(*ast.Import)
		if !ok {
			continue
		}
		target, looked := p.Imports[d]
		if !looked {
			continue
		}
		imports = append(imports, d)
		if !target.Missing {
			edges[d.Name.File] = append(edges[d.Name.File], target.File)
		}
	}
	circles := make([]int, len(files))
	next := 0
	components(files, edges, func(group []lexer.FileIndex, cyclic bool) {
		if cyclic {
			next++
			for _, file := range group {
				circles[file] = next
			}
		}
	})
	reported := make([]bool, next+1)
	for _, d := range imports {
		c.current = d
		target := p.Imports[d]
		if target.Missing {
			c.error(d.Name.Position, "E3008", "no file for import "+d.Name.Text, p.Modules[target.File].Path)
		} else if circle := circles[d.Name.File]; circle != 0 && circles[target.File] == circle {
			if c.importCycles == nil {
				c.importCycles = make(map[declarationKey]bool)
			}
			c.importCycles[keyFor(d.Name)] = true
			if !reported[circle] {
				reported[circle] = true
				c.error(d.Name.Position, "E3009", "modules import each other in a circle", "")
			}
		}
	}
}
