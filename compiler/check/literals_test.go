package check

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
)

func TestLiteralKindClassifications(t *testing.T) {
	for _, test := range []struct {
		expr string
		want literalClass
	}{
		{"(1 + x) + 2", nonLiteral},
		{"1 + 2.0", floatLiteral},
		{"-(1 + 2)", integerLiteral},
		{"~(1) + 2", integerLiteral},
		{"not true", nonLiteral},
		{"(1 < 2)", nonLiteral},
		{"x + 1", nonLiteral},
	} {
		t.Run(test.expr, func(t *testing.T) {
			program := parse(t, "fn f(x: i64) {\n    print("+test.expr+")\n}\nfn main() {}\n")
			fn := program.Decls[0].(*ast.Function)
			arg := fn.Body.Stmts[0].(*ast.CallStmt).Call.Args[0].Value
			c := newChecker(program, nil)
			if got := c.literalKind(arg); got != test.want {
				t.Errorf("initial classification = %v, want %v", got, test.want)
			}
			if got := c.literals[arg.ExprID()]; got != test.want {
				t.Errorf("stored classification = %v, want %v", got, test.want)
			}
			if got := c.literalKind(arg); got != test.want {
				t.Errorf("cached classification = %v, want %v", got, test.want)
			}
		})
	}
}

// Rule 12.6 requires linear front-end work. Typing a nonliteral chain asks
// for the classification of each suffix, so one walk must cache them all.
func TestLiteralKindCachesNestedExpressions(t *testing.T) {
	const depth = 12
	source := "fn f(x: i64) {\n    print(" +
		strings.Repeat("- ~(", depth) + "x + 1" + strings.Repeat(")", depth) +
		")\n}\nfn main() {}\n"
	program := parse(t, source)
	fn := program.Decls[0].(*ast.Function)
	arg := fn.Body.Stmts[0].(*ast.CallStmt).Call.Args[0].Value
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
