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
	poolType := g.body.Expression(n.Args[0].Value).Type
	pool := g.cType(poolType)
	elem := poolType.Elem()
	var suffix, extra string
	switch b.Op {
	case builtin.PoolElement:
		return g.storage(at, t, fmt.Sprintf("%s_insert(%s, %s, %d, %d)",
			pool, args[0], g.elementAddress(elem, cLvalue(args[1]), true), g.stopLine(at), at.Column))
	case builtin.PoolIndex:
		// Negative indices convert to values above the maximum pool length.
		return g.storage(at, t, fmt.Sprintf("%s_handle_at(%s, (uint64_t)%s, %d, %d)",
			pool, args[0], args[1], g.stopLine(at), at.Column))
	case builtin.Get:
		suffix = "get"
	case builtin.PoolSet:
		suffix, extra = "set", ", "+g.elementAddress(elem, cLvalue(args[2]), true)
	case builtin.Remove:
		suffix = "remove"
	default:
		panic("unexpected pool builtin")
	}
	r := g.storage(at, t, "")
	payload := g.elementAddress(elem, cLvalue(r+".u.e1"), false)
	call := fmt.Sprintf("%s_%s(%s, %s, %s%s)", pool, suffix, args[0], args[1], payload, extra)
	g.emit(at, "%s", cLvalue(r+".tag").store(call))
	return r
}
