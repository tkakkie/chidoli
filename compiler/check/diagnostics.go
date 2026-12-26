package check

import (
	"fmt"
	"maps"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxDiagnostics = 20

// Diagnostics holds the first error and the rest of the report (17.3).
type Diagnostics struct {
	lexer.Diagnostic
	Rest    []lexer.Diagnostic
	More    int
	program *ast.Program
}

func FileDiagnostic(p *ast.Program, d *lexer.Diagnostic) *Diagnostics {
	return &Diagnostics{Diagnostic: *d, program: p}
}

func (ds *Diagnostics) Format(path string) string {
	var out strings.Builder
	format := func(d lexer.Diagnostic) string {
		if ds.program != nil {
			return d.Format(ds.program.SourcePath(d.Position, path))
		}
		return d.Format(path)
	}
	out.WriteString(format(ds.Diagnostic))
	for _, d := range ds.Rest {
		out.WriteByte('\n')
		out.WriteString(format(d))
	}
	if ds.More > 0 {
		fmt.Fprintf(&out, "\nmore errors: %d", ds.More)
	}
	return out.String()
}

func (c *checker) diagnostics(p *ast.Program) *Diagnostics {
	if len(c.problems) == 0 {
		return nil
	}
	ds := &Diagnostics{More: max(0, len(c.problems)-maxDiagnostics)}
	ds.Diagnostic = c.problems[nil] // Missing main precedes every declaration.
	for _, decl := range p.Decls {
		if d, ok := c.problems[decl]; ok {
			if ds.Code == "" {
				ds.Diagnostic = d
			} else {
				ds.Rest = append(ds.Rest, d)
			}
			if len(ds.Rest) == maxDiagnostics-1 {
				break
			}
		}
	}
	return ds
}

func (c *checker) hidden(name ast.Reference) bool {
	key := declarationKey{name.File, name.Text}
	if name.Qualifier != "" {
		if c.doubtful[declarationKey{name.File, name.Qualifier}] {
			return true
		}
		target, found := c.importTarget(name)
		return found && c.doubtful[declarationKey{target.File, name.Text}]
	}
	return c.doubtful[key] && c.declared[c.current] != key && c.locals[name.Text] == nil
}

// Values needed for lengths are computed before the size limit is known.
// Propagate that need backwards and the cutoff forwards, so speculative
// evaluation cannot introduce an E7001 after the cutoff (13.3).
func (c *checker) reportStops(order []ast.Decl) {
	for i := len(order) - 1; i >= 0; i-- {
		if d, ok := order[i].(*ast.Binding); ok && c.globals[d].needed {
			for _, input := range c.globals[d].inputs {
				input.needed = true
			}
		}
	}
	for _, decl := range order {
		if d, ok := decl.(*ast.Binding); ok {
			g := c.globals[d]
			for _, input := range g.inputs {
				g.blocked = g.blocked || input.blocked
			}
			if g.stop != nil && (g.needed || !g.blocked) {
				c.current = d
				c.report(*g.stop)
			}
		}
	}
}

// checkTypes runs the declaration and body checks before flow analysis.
func (c *checker) checkTypes(p *ast.Program, neededStops []*ast.Binding) {
	c.declare(p)
	for _, d := range neededStops {
		c.globals[d].needed = true
	}
	order := c.cycles(p.Decls)
	c.prepare(order)
	c.sizeDeclarations(p)
	c.checkModuleInterfaces(p)
	c.checkNamedUses(0)
	c.checkBodies(p)
	c.reportStops(order)
}

func analyzeAll(p *ast.Program) (_ *checker, diagnostic *Diagnostics) {
	defer func() {
		if diagnostic != nil {
			diagnostic.program = p
		}
	}()
	// Freeze the set before rechecking any use (17.2). Only phase 4
	// contributes names, but a body may supply the fallback diagnostic.
	doubtful := make(map[declarationKey]bool)
	var neededStops []*ast.Binding
	var fallback *Diagnostics
	for {
		c := newChecker(p, nil)
		c.limitHelp = maxDiagnostics
		if fallback != nil {
			c.doubtful = doubtful
		}
		c.problems = make(map[ast.Decl]lexer.Diagnostic)
		c.report = func(d lexer.Diagnostic) {
			if fallback == nil && c.locals == nil && d.Code != "E9001" {
				if c.current == nil {
					doubtful[declarationKey{p.Position().File, "main"}] = true
				} else {
					doubtful[c.declared[c.current]] = true
				}
			}
			if _, ok := c.problems[c.current]; !ok {
				c.problems[c.current] = d
			}
		}
		c.checkTypes(p, neededStops)
		if fallback == nil {
			maps.Copy(doubtful, c.importCycles)
		}
		if fallback == nil && len(doubtful) > 0 {
			// Hiding a stopped constant can erase the length's dependency
			// on it. Keep that need, but recheck the stop itself (13.3).
			for d, g := range c.globals {
				if g.needed && g.stop != nil {
					neededStops = append(neededStops, d)
				}
			}
			for decl := range c.cyclic {
				doubtful[c.declared[decl]] = true
			}
			fallback = &Diagnostics{Diagnostic: c.diagnostics(p).Diagnostic}
			continue
		}
		if len(c.problems) == 0 {
			if fallback != nil {
				return c, fallback
			}
			c.literals = nil
			c.checkFlow(p)
			c.checkNoAlloc(p)
		}
		if len(c.problems) == 0 {
			if ds := c.growingFunctionCycle(p.Decls); ds != nil {
				return c, ds
			}
			if ds := c.collectUses(); ds != nil {
				return c, ds
			}
			if ds := c.columnLimit(); ds != nil {
				return c, ds
			}
			for _, decl := range p.Decls {
				if d, ok := decl.(*ast.Binding); ok {
					if t := c.globals[d].typ; t == nil || t == unknown {
						panic("unknown type for global constant " + d.Name.Text)
					}
				}
			}
			return c, nil
		}
		return c, c.diagnostics(p)
	}
}
