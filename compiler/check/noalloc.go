package check

import (
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type memoryGraph map[*ast.Function]*memoryFunction

type memoryFunction struct {
	fn       *ast.Function
	callers  []memoryCaller
	best     memorySite
	distance int // Sites on the shortest route to a source, including the source.
}

type memoryCaller struct {
	function *memoryFunction
	at       lexer.Position
}

type memorySite struct {
	at       lexer.Position
	callee   *memoryFunction
	name     lexer.Token // Direct source only.
	external bool
}

func (g memoryGraph) function(fn *ast.Function) *memoryFunction {
	node := g[fn]
	if node == nil {
		node = &memoryFunction{fn: fn}
		g[fn] = node
	}
	return node
}

func (node *memoryFunction) direct(site memorySite) {
	if node.distance == 0 || site.at.Before(node.best.at) {
		node.best, node.distance = site, 1
	}
}

func (g memoryGraph) call(fn *ast.Function, name ast.Reference, target CallTarget) {
	if callee, ok := target.Decl.(*ast.Function); ok {
		if !callee.NoAlloc {
			node := g.function(callee)
			node.callers = append(node.callers, memoryCaller{g.function(fn), name.Position})
		}
	} else if ext, ok := target.Decl.(*ast.Extern); ok {
		if !ext.NoAlloc {
			g.function(fn).direct(memorySite{at: name.Position, name: ext.Name, external: true})
		}
	} else if target.Builtin.Allocation == builtin.TakesMemory {
		g.function(fn).direct(memorySite{at: name.Position, name: lexer.Token{Text: name.Text}})
	}
}

// Walking backwards from the sources visits each reachable function once.
// Equal distances can change the chosen call site, but never the queue.
func (g memoryGraph) reachSources() {
	var queue []*memoryFunction
	for _, node := range g {
		if node.distance == 1 && !node.fn.NoAlloc {
			queue = append(queue, node)
		}
	}
	for i := 0; i < len(queue); i++ {
		callee := queue[i]
		distance := callee.distance + 1
		for _, call := range callee.callers {
			node := call.function
			site := memorySite{at: call.at, callee: callee}
			if node.fn.NoAlloc {
				// Within a marked function, phase 6 compares anchors.
				if node.best.at.Line == 0 || site.at.Before(node.best.at) {
					node.best = site
				}
			} else if node.distance == 0 {
				node.best, node.distance = site, distance
				queue = append(queue, node)
			} else if node.distance == distance && site.at.Before(node.best.at) {
				node.best = site
			}
		}
	}
}

const noAllocCode = "E5018"

func (c *checker) checkNoAlloc(program *ast.Program) {
	graph := c.memory
	c.memory = nil
	if len(graph) == 0 {
		return
	}
	graph.reachSources()
	reported := 0
	for _, decl := range program.Decls {
		fn, ok := decl.(*ast.Function)
		if !ok {
			continue
		}
		first, hasError := c.problems[fn]
		if fn.NoAlloc {
			if node := graph[fn]; node != nil && node.best.at.Line != 0 {
				site := node.best
				if !hasError || site.at.Before(first.Position) || site.at == first.Position && noAllocCode < first.Code {
					d := lexer.Diagnostic{
						Code: noAllocCode, Position: site.at,
						Message: "function marked `@noalloc` reaches something that takes memory",
					}
					if reported < maxDiagnostics {
						d.Help = site.help(program, fn.Name.File)
					}
					c.problems[fn], hasError = d, true
				}
			}
		}
		if hasError {
			reported++
		}
	}
}

func (site memorySite) help(program *ast.Program, file lexer.FileIndex) string {
	if site.callee == nil {
		if site.external {
			return "Mark its declaration with `@noalloc` if the C function takes no memory from the system."
		}
		return "A function marked `@noalloc` takes no memory. Make the storage in a caller and pass it, as `mut List[T]` or `mut []T`, or remove the mark."
	}
	var names []lexer.Token
	for site.callee != nil {
		names = append(names, site.callee.fn.Name)
		site = site.callee.best
	}
	functions := len(names)
	if site.external || site.name.Text != "arena" {
		functions++
	}
	names = append(names, site.name)

	var help strings.Builder
	for i, name := range names {
		if functions > 8 && i >= 4 && i < functions-4 {
			if i == 4 {
				help.WriteString(", which calls …")
			}
			continue
		}
		switch i {
		case 0:
		case 1:
			help.WriteString(" calls ")
		default:
			help.WriteString(", which calls ")
		}
		help.WriteByte('`')
		if (i != len(names)-1 || site.external) && name.File != file {
			help.WriteString(program.QualifiedName(name, "."))
		} else {
			help.WriteString(name.Text)
		}
		help.WriteByte('`')
	}
	help.WriteByte('.')
	return help.String()
}
