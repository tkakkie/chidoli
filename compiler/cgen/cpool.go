package cgen

import (
	"fmt"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

func (g *generator) poolCall(n *ast.Call, b builtin.Function, t check.Type, args []string) string {
	at := n.Callee.Position
	g.calls++
	if b.Op == builtin.AllocatePool {
		return g.storage(at, t, fmt.Sprintf("%s_alloc(%s, %s, %d, %d)",
			g.cType(t), args[0], args[1], g.stopLine(at), at.Column))
	}
	pool := g.cType(g.body.Expression(n.Args[0].Value).Type)
	var suffix, extra string
	switch b.Op {
	case builtin.PoolElement:
		return g.storage(at, t, fmt.Sprintf("%s_insert(%s, %s, %d, %d)",
			pool, args[0], cLvalue(args[1]).address(), g.stopLine(at), at.Column))
	case builtin.PoolIndex:
		// Negative indices convert to values above the maximum pool length.
		return g.storage(at, t, fmt.Sprintf("%s_handle_at(%s, (uint64_t)%s, %d, %d)",
			pool, args[0], args[1], g.stopLine(at), at.Column))
	case builtin.PoolGet:
		suffix = "get"
	case builtin.PoolSet:
		suffix, extra = "set", ", "+cLvalue(args[2]).address()
	case builtin.PoolRemove:
		suffix = "remove"
	default:
		panic("unexpected pool builtin")
	}
	r := g.storage(at, t, "")
	payload := cLvalue(r + ".u.e1")
	call := fmt.Sprintf("%s_%s(%s, %s, %s%s)", pool, suffix, args[0], args[1], payload.address(), extra)
	g.emit(at, "%s", cLvalue(r+".tag").store(call))
	return r
}
