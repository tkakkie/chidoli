package check

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxDiagnostics = 20

// Diagnostics holds the first error and the rest of the report (17.3).
type Diagnostics struct {
	lexer.Diagnostic
	Rest []lexer.Diagnostic
	More int
}

func (ds *Diagnostics) Format(path string) string {
	var out strings.Builder
	out.WriteString(ds.Diagnostic.Format(path))
	for _, d := range ds.Rest {
		out.WriteByte('\n')
		out.WriteString(d.Format(path))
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

func (c *checker) hidden(name string) bool {
	return c.doubtful[name] && c.declared[c.current] != name && c.locals[name] == nil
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

func analyzeAll(p *ast.Program, copies map[lexer.Position]*checkedType) (*checker, *Diagnostics) {
	// Freeze the set before rechecking any use (17.2). Only phase 4
	// contributes names, but a body may supply the fallback diagnostic.
	doubtful := make(map[string]bool)
	var neededStops []*ast.Binding
	var fallback *Diagnostics
	for {
		c := newChecker(p, nil)
		c.copies, c.limitHelp = copies, maxDiagnostics
		c.checks = make(map[lexer.Position]runtimeChecks)
		if fallback != nil {
			c.doubtful = doubtful
		}
		c.problems = make(map[ast.Decl]lexer.Diagnostic)
		c.report = func(d lexer.Diagnostic) {
			if fallback == nil && c.locals == nil && d.Code != "E9001" {
				if c.current == nil {
					doubtful["main"] = true
				} else {
					doubtful[c.declared[c.current]] = true
				}
			}
			if _, ok := c.problems[c.current]; !ok {
				c.problems[c.current] = d
			}
		}
		c.declare(p)
		for _, d := range neededStops {
			c.globals[d].needed = true
		}
		order := c.cycles(p.Decls)
		c.prepare(order)
		c.sizeDeclarations(p)
		c.bodyInfo = newBodyInfo(p)
		c.checkBodies(p)
		c.reportStops(order)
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
			if len(c.problems) == 0 && p.PoolUse != "" {
				panic("pools and handles are not implemented: " + p.PoolUse)
			}
		}
		return c, c.diagnostics(p)
	}
}
