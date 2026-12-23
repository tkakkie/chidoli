package cgen

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

func (g *generator) emitMapType(t check.Type, name string) {
	key, elem := t.Key(), t.Elem()
	hash, equal := "chd_map_integer_hash", "CHD_MAP_EQUAL"
	if key.Kind() == check.HandleKind {
		hash, equal = "CHD_MAP_HANDLE_HASH", "chd_handle_equal"
	}
	value := g.typeNames[elem]
	storage := value
	if mapArrayStorage(elem) {
		// Array rows use the nested C array form of 14.16. The wrapper
		// form remains the type of the Option payload and of a slice view.
		storage = name + "_value"
		var dims strings.Builder
		base := elem
		for mapArrayStorage(base) {
			fmt.Fprintf(&dims, "[%d]", base.Length())
			base = base.Elem()
		}
		fmt.Fprintf(&g.types, "typedef %s %s%s;\n", g.typeNames[base], storage, dims.String())
		g.assertLayout(storage, elem.Size(), elem.Align())
	}
	fmt.Fprintf(&g.types, "CHD_DEFINE_MAP(%s, %s, %s, %s, %s, %s)\n",
		name, g.typeNames[key], storage, value, hash, equal)
}

func mapArrayStorage(t check.Type) bool {
	return t.Kind() == check.ArrayKind && !t.Columns() && t.Length() > 0
}

func (g *generator) mapCall(n *ast.Call, op builtin.Operation, t check.Type, args []string) string {
	at := n.Callee.Position
	g.calls++
	if op == builtin.AllocateMap {
		return g.storage(at, t, fmt.Sprintf("%s_alloc(%s, %s, %d, %d)",
			g.cType(t), args[0], args[1], g.stopLine(at), at.Column))
	}
	m := g.cType(g.body.Expression(n.Args[0].Value).Type)
	if op == builtin.Clear {
		g.emit(at, "%s_clear(%s);", m, args[0])
		return ""
	}
	result := g.storage(at, t, "")
	var extra string
	if op == builtin.MapPut {
		extra = fmt.Sprintf(", &%s, %d, %d", args[2], g.stopLine(at), at.Column)
	}
	g.emit(at, "%s.tag = %s_%s(%s, %s, &%s.u.e1%s);",
		result, m, n.Callee.Text, args[0], args[1], result, extra)
	return result
}
