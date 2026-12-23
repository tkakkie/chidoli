package check

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
)

func checkPools(t *testing.T, source, code string) *checker {
	t.Helper()
	p := parse(t, source)
	c, d := analyze(p)
	if d != nil && d.Code != code || d == nil && code != "" {
		t.Fatalf("got %+v, want diagnostic %q", d, code)
	}
	return c
}

func TestHandleDiagnostics(t *testing.T) {
	// 6.9 forbids select in a constant and skips its arguments.
	checkPools(t, `struct Tag {
    id: i64
}

let zero: i64 = 0
let none_yet: Handle[Tag] = select(1 / zero == 1, zeroed(), zeroed())

fn main() {
    print(none_yet == none_yet)
}
`, "E7002")
	// 6.9, 6.10. A constant containing a handle must still be evaluated.
	checkPools(t, `struct Tag {
    parent: Handle[Tag]
    id: i64
}

let zero: i64 = 0
let bad: Tag = Tag{parent: zeroed(), id: 1 / zero}

fn main() {}
`, "E7001")
	// 5.5, 5.14. Some must infer a type so the assignment is checked.
	checkPools(t, poolRecords+`
fn read(world: ref World) {
    let option = Some(copy(world.cells.rows[0]))
    let wrong: i64 = option
}

fn main() {}
`, "E4001")
	// 5.6. The array exceeds 16 MiB by eight bytes.
	checkPools(t, `fn accept(xs: ref [1398102]Handle[i32]) {}

fn main() {}
`, "E4012")
	checkPools(t, "fn accept(xs: ref "+strings.Repeat("[1]", maxTypeDepth+1)+"Handle[i32]) {}\n\nfn main() {}\n", "E4012")
	checkPools(t, `let a: [1398101]Handle[i32] = zeroed()
let b: [1398101]Handle[i32] = zeroed()
let c: [1398101]Handle[i32] = zeroed()
let d: [1398101]Handle[i32] = zeroed()
let e: [2]Handle[i32] = zeroed()

fn main() {}
`, "E9001")
}

const poolRecords = `struct World {
    tag: u8
    cells: Pool[[2]Cell]
}

struct Cell {
    parent: Handle[Cell]
}
`

// 5.5, 5.6, 5.11 and 5.17. A handle does not contain its element.
func TestPoolLayout(t *testing.T) {
	c := checkPools(t, poolRecords+`
fn accept(h: Handle[Cell]) {}

fn main() {}
`, "")
	world := c.records[c.names[declarationKey{name: "World"}]]
	pool := c.types[world.record.Fields[1].Type]
	cell := c.records[c.names[declarationKey{name: "Cell"}]]
	handle := c.types[cell.record.Fields[0].Type]
	fn := c.names[declarationKey{name: "accept"}].(*ast.Function)
	if !handle.interned || handle != c.Body(fn).types[fn.Params[0].Type] {
		t.Error("recursive and parameter handles must have the same identity")
	}
	if got := c.Body(fn).FrameCost(); got != 256+12 {
		t.Errorf("frame cost = %d, want 268", got)
	}
	for _, tc := range []struct {
		typ         *checkedType
		size, align int64
		depth       int
	}{
		{handle, 12, 4, 0},
		{cell, 12, 4, 1},
		{pool.elem, 24, 4, 2},
		{pool, 40, 8, 0},
		{world, 48, 8, 1},
	} {
		if x := tc.typ; x.size != tc.size || x.align != tc.align || x.depth != tc.depth {
			t.Errorf("kind %v has layout (%d, %d, %d), want (%d, %d, %d)", x.kind, x.size, x.align, x.depth, tc.size, tc.align, tc.depth)
		}
	}
}

// 5.4, 5.6 and 5.17. Only the handle breaks containment.
func TestRecursiveHandleArgument(t *testing.T) {
	c := checkPools(t, `struct Cell {
    parent: Handle[Option[[2]Cell]]
}

fn accept(h: Handle[Option[[2]Cell]]) {}

fn main() {}
`, "")
	cell := c.records[c.names[declarationKey{name: "Cell"}]]
	handle := c.types[cell.record.Fields[0].Type]
	fn := c.names[declarationKey{name: "accept"}].(*ast.Function)
	if handle != c.Body(fn).types[fn.Params[0].Type] || handle.elem.size != 28 || handle.elem.elem.size != 24 {
		t.Error("recursive handle must share its fully laid out argument with the parameter")
	}
	checkPools(t, `struct Cell {
    parent: Handle[[1398102]Cell]
}

fn main() {}
`, "E4012")
}

// 8.7. Both direct allocations may share storage, including grouped places.
func TestGroupedPoolAllocations(t *testing.T) {
	p := parse(t, `struct World {
    a: Pool[i32]
    b: Pool[i32]
}

fn main() {
    arena storage(1024) {
        var world = World{
            a: alloc_pool(mut storage, 4),
            b: (alloc_pool(mut storage, 4)),
        }
        let h = insert(mut world.a, 1)
        print(h == h)
    }
}
`)
	// The parser rejects mut (storage) with E5008. Exercise the flow
	// checker's handling of that shape independently of the parser.
	arena := p.Decls[1].(*ast.Function).Body.Stmts[0].(*ast.Arena)
	literal := arena.Body.Stmts[0].(*ast.Binding).Value.(*ast.StructLiteral)
	for _, field := range literal.Fields {
		arg := &ungroup(field.Value).(*ast.Call).Args[0]
		arg.Value = &ast.Group{Value: arg.Value}
	}
	if d := Check(p); d != nil {
		t.Fatal(d.Format("test.chi"))
	}
}
