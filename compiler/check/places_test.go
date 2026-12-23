package check

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
)

// 9.2 and 20.1. The pool pseudo-field and its elements have different
// place kinds. Parentheses preserve the kind, and a swizzle is a value.
func TestCheckedPlaceKinds(t *testing.T) {
	c := checkPools(t, `struct Label {
    rows: [1]i64
}

let fixed = 1

fn make_vec() -> Vec2 {
    return zeroed()
}

fn read(xs: ref []Vec2) {}

fn change(xs: mut []Vec2) {}

fn inspect(p: mut Pool[Vec2], label: ref Label, v: ref Vec2) {
    read((p.rows))
    change(mut p.rows)
    let n = (p.rows).len
    let x = (p.rows)[0].x
    let row = label.rows[0]
    let swizzle = v.yx
    let component = make_vec().x
    let global = fixed
    p.rows[0] = v
}

fn main() {}
`, "")
	fn := c.names[declarationKey{name: "inspect"}].(*ast.Function)
	stmts := fn.Body.Stmts
	refRows := stmts[0].(*ast.CallStmt).Call.Args[0].Value
	mutRows := stmts[1].(*ast.CallStmt).Call.Args[0].Value
	length := stmts[2].(*ast.Binding).Value.(*ast.Field)
	component := stmts[3].(*ast.Binding).Value.(*ast.Field)
	index := component.Base.(*ast.Index)
	fieldIndex := stmts[4].(*ast.Binding).Value.(*ast.Index)
	swizzle := stmts[5].(*ast.Binding).Value
	callField := stmts[6].(*ast.Binding).Value
	global := stmts[7].(*ast.Binding).Value
	target := stmts[8].(*ast.Assign).Target.(*ast.Index)
	for _, tc := range []struct {
		label string
		node  ast.Expr
		want  PlaceKind
	}{
		{"ref rows", refRows, PoolRowsPlace},
		{"mut rows", mutRows, PoolRowsPlace},
		{"rows of length", length.Base, PoolRowsPlace},
		{"length", length, NotPlace},
		{"rows of index", index.Base, PoolRowsPlace},
		{"pool receiver", ungroup(index.Base).(*ast.Field).Base, OrdinaryPlace},
		{"row", index, OrdinaryPlace},
		{"row component", component, OrdinaryPlace},
		{"struct field called rows", fieldIndex.Base, OrdinaryPlace},
		{"array element", fieldIndex, OrdinaryPlace},
		{"swizzle", swizzle, NotPlace},
		{"field of call result", callField, NotPlace},
		{"global constant", global, OrdinaryPlace},
		{"assignment target", target, OrdinaryPlace},
		{"rows of assignment target", target.Base, PoolRowsPlace},
	} {
		if got := c.Body(fn).Expression(tc.node).Place; got != tc.want {
			t.Errorf("%s has place kind %v, want %v", tc.label, got, tc.want)
		}
	}
}

// 8.8 and 20.1. A grouped rows access holds the pool field for the loop body.
func TestInsertIntoHeldPoolField(t *testing.T) {
	checkPools(t, `struct World {
    bodies: Pool[i64]
}

fn main() {
    arena a(128) {
        var w = World{bodies: alloc_pool(mut a, 1)}
        for i in 0..(w.bodies.rows).len {
            let h = insert(mut w.bodies, 0)
        }
    }
}
`, "E5011")
}
