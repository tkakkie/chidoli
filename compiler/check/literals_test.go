package check

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
)

// Rule 12.6 requires linear front-end work. Typing a nonliteral chain asks
// for the classification of each suffix, so one walk must cache them all.
func TestLiteralKindCachesNestedExpressions(t *testing.T) {
	const depth = 12
	source := "fn f(x: i64) {\n    print(" +
		strings.Repeat("- ~(", depth) + "x + 1" + strings.Repeat(")", depth) +
		")\n}\nfn main() {}\n"
	program := parse(t, source)
	fn := program.Decls[0].(*ast.Function)
	arg := fn.Body.Stmts[0].(*ast.CallStmt).Call.Args[0]
	c := newChecker(program, nil)
	if kind := c.literalKind(arg); kind != nonLiteral {
		t.Fatalf("literalKind = %v, want nonLiteral", kind)
	}
	for e := arg; ; {
		if _, ok := e.(*ast.Name); ok {
			break
		}
		if kind := c.literals[e.ExprID()]; kind != nonLiteral {
			t.Errorf("cached classification of %T at %v = %v, want nonLiteral", e, e.Position(), kind)
		}
		switch n := e.(type) {
		case *ast.Group:
			e = n.Value
		case *ast.Unary:
			e = n.Value
		case *ast.Binary:
			e = n.Left
		default:
			t.Fatalf("unexpected expression %T", e)
		}
	}
}
