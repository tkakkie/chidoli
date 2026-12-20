package cgen

import (
	"fmt"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

// rowsPool returns the pool place behind a checked rows pseudo-field.
func (g *generator) rowsPool(e ast.Expr) ast.Expr {
	if field, ok := check.Ungroup(e).(*ast.Field); ok && field.Name.Text == "rows" &&
		g.program.Expression(field.Base).Type.Kind() == check.PoolKind {
		return field.Base
	}
	return nil
}

func (g *generator) poolCall(n *ast.Call, b builtin.Function, t check.Type, args []string) string {
	at := n.Callee.Position
	g.calls++
	if b.Op == builtin.AllocatePool {
		return g.storage(at, t, fmt.Sprintf("%s_alloc(%s, %s, %d, %d)",
			g.cType(t), args[0], args[1], at.Line, at.Column))
	}
	pool := g.cType(g.program.Expression(n.Args[0].Value).Type)
	switch b.Op {
	case builtin.PoolElement:
		return g.storage(at, t, fmt.Sprintf("%s_insert(%s, &%s, %d, %d)",
			pool, args[0], args[1], at.Line, at.Column))
	case builtin.PoolIndex:
		// Negative indices convert to values above the maximum pool length.
		return g.storage(at, t, fmt.Sprintf("%s_handle_at(%s, (uint64_t)%s, %d, %d)",
			pool, args[0], args[1], at.Line, at.Column))
	case builtin.PoolHandle, builtin.PoolSet:
		r := g.storage(at, t, "")
		extra := ""
		if b.Op == builtin.PoolSet {
			extra = ", &" + args[2]
		}
		g.emit(at, "%s.tag = %s_%s(%s, %s, &%s.u.e1%s);",
			r, pool, n.Callee.Text, args[0], args[1], r, extra)
		return r
	default:
		panic("unexpected pool builtin")
	}
}
