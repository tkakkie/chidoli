package parser_test

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
)

func TestDenseExpressionIDs(t *testing.T) {
	tree := accepted(t, `let size: i64 = 2 + 2
let offsets: [size][1]i64 = [[1], [2], [3], [4]]

struct Bucket {
    values: [size]i64
    scale: f64
}

fn transform(input: [size]i64, delta: i64) -> [(2 + 2) * 1]i64 {
    var bucket: Bucket = Bucket{values: copy(input), scale: 1.0}
    var scratch: [size + 0]i64 = zeroed()
    for i in (offsets[0][0] - 1)..bucket.values.len {
        if not false {
            scratch[(i + 0)] = -(delta + 1)
            bucket.values[i] = wrapping_add(scratch[i], delta)
        } else if i == 0 {
            continue
        } else {
            print(bucket.scale)
        }
    }
    for delta < 0 {
        break
    }
    return copy(bucket.values)
}

fn main() {}

fn new_syntax(input: ref [2][]i32, output: mut List[[1]i32]) {
    arena scratch(4 * 64) {
        f("yes", mut output[(1 + 0)])
    }
}

fn unpack(input: Option[[2]i32]) -> Result[[2]i32, [1]i32] {
    defer print(1 + 2)
    let values = ok_or(input, [0])?
    match Some(values[0]) {
        Some(x) {
            print(x)
        }
        None {
            return Err([1])
        }
    }
    return Ok(values)
}

fn vectors() {
    var rows: soa [size + 1]Bucket = zeroed()
    rows[1].scale += 2.0
    let v = Vec2{x: 1.0, y: 2.0}
    print(dot(v.yx, v * 2.0))
}
`)

	seen := make(map[int]ast.Expr)
	var walk func(ast.Node)
	walk = func(node ast.Node) {
		if expr, ok := node.(ast.Expr); ok {
			id := expr.ExprID()
			if id < 0 || id >= tree.ExprCount {
				t.Fatalf("%T at %v has ID %d outside [0, %d)", expr, expr.Position(), id, tree.ExprCount)
			}
			if previous, ok := seen[id]; ok {
				t.Fatalf("ID %d shared by %T at %v and %T at %v",
					id, previous, previous.Position(), expr, expr.Position())
			}
			seen[id] = expr
		}
		switch n := node.(type) {
		case *ast.Program:
			for _, decl := range n.Decls {
				walk(decl)
			}
		case *ast.Function:
			for _, param := range n.Params {
				walk(param.Type)
			}
			walk(n.Result)
			walk(n.Body)
		case *ast.Struct:
			for _, field := range n.Fields {
				walk(field.Type)
			}
		case *ast.Binding:
			walk(n.Type)
			walk(n.Value)
		case *ast.ArrayType:
			walk(n.Length)
			walk(n.Elem)
		case *ast.SliceType:
			walk(n.Elem)
		case *ast.ListType:
			walk(n.Elem)
		case *ast.OptionType:
			walk(n.Elem)
		case *ast.ResultType:
			walk(n.Elem)
			walk(n.Error)
		case *ast.PoolSyntaxType:
			walk(n.Elem)
		case *ast.Block:
			for _, stmt := range n.Stmts {
				walk(stmt)
			}
		case *ast.Assign:
			walk(n.Target)
			walk(n.Value)
		case *ast.CallStmt:
			walk(n.Call)
		case *ast.Defer:
			walk(n.Call)
		case *ast.Match:
			walk(n.Value)
			for _, arm := range n.Arms {
				walk(arm.Body)
			}
		case *ast.If:
			walk(n.Cond)
			walk(n.Then)
			if n.ElseIf != nil {
				walk(n.ElseIf)
			}
			if n.Else != nil {
				walk(n.Else)
			}
		case *ast.For:
			walk(n.Start)
			walk(n.End)
			walk(n.Cond)
			walk(n.Body)
		case *ast.Arena:
			walk(n.Capacity)
			walk(n.Body)
		case *ast.Jump:
			walk(n.Value)
		case *ast.Group:
			walk(n.Value)
		case *ast.Propagate:
			walk(n.Value)
		case *ast.Unary:
			walk(n.Value)
		case *ast.Binary:
			walk(n.Left)
			walk(n.Right)
		case *ast.Call:
			for _, arg := range n.Args {
				walk(arg.Value)
			}
		case *ast.ArrayLiteral:
			for _, elem := range n.Elems {
				walk(elem)
			}
		case *ast.StructLiteral:
			for _, field := range n.Fields {
				walk(field.Value)
			}
		case *ast.Field:
			walk(n.Base)
		case *ast.Index:
			walk(n.Base)
			walk(n.Index)
		case nil, *ast.NamedType, *ast.Name, *ast.Literal:
		default:
			t.Fatalf("unexpected AST node %T", node)
		}
	}
	walk(tree)
	if len(seen) != tree.ExprCount {
		t.Fatalf("visited %d unique expressions, want ExprCount %d", len(seen), tree.ExprCount)
	}
}
