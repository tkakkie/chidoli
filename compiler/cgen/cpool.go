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
	valuePointer := func(value string) string {
		p := cLvalue(value)
		if g.nativeArray(elem) {
			return "(const " + g.elementType(elem) + " *)" + p.array().address()
		}
		return p.address()
	}
	var suffix, extra string
	switch b.Op {
	case builtin.PoolElement:
		return g.storage(at, t, fmt.Sprintf("%s_insert(%s, %s, %d, %d)",
			pool, args[0], valuePointer(args[1]), g.stopLine(at), at.Column))
	case builtin.PoolIndex:
		// Negative indices convert to values above the maximum pool length.
		return g.storage(at, t, fmt.Sprintf("%s_handle_at(%s, (uint64_t)%s, %d, %d)",
			pool, args[0], args[1], g.stopLine(at), at.Column))
	case builtin.Get:
		suffix = "get"
	case builtin.PoolSet:
		suffix, extra = "set", ", "+valuePointer(args[2])
	case builtin.Remove:
		suffix = "remove"
	default:
		panic("unexpected pool builtin")
	}
	r := g.storage(at, t, "")
	payload := cLvalue(r + ".u.e1")
	if g.nativeArray(elem) {
		payload = payload.array()
	}
	call := fmt.Sprintf("%s_%s(%s, %s, %s%s)", pool, suffix, args[0], args[1], payload.address(), extra)
	g.emit(at, "%s", cLvalue(r+".tag").store(call))
	return r
}
