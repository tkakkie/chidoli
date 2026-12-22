package check

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// 6.1, 6.2 and 13.3. Report the literal's own mismatch and suppress
// errors that depend on the rejected expression.
func TestLiteralExpressionDiagnosticAnchors(t *testing.T) {
	for _, stmt := range []string{
		"let x: bool = 2.0 + @1",
		"print(1 == (2.0 + @1))",
		"let y: bool = b + @1",
	} {
		t.Run(stmt, func(t *testing.T) {
			source, at := marked(t, "fn f(b: bool) {\n    "+stmt+"\n}\n\nfn main() {}\n")
			tree := parse(t, source)
			var got []lexer.Diagnostic
			c := newChecker(tree, func(d lexer.Diagnostic) { got = append(got, d) })
			c.declare(tree)
			c.bodyInfo = newBodyInfo(tree)
			c.checkBodies(tree)
			if len(got) != 1 || got[0].Code != "E4001" || got[0].Position != at {
				t.Fatalf("got %+v, want only E4001 at %v", got, at)
			}
		})
	}
}

// 6.1. The invalid literal expression still gives x the type f64.
func TestLiteralExpressionKeepsTypeAfterMismatch(t *testing.T) {
	tree := parse(t, `fn main() {
    let x = 1 + 2.0
    let y: i32 = x
}
`)
	var got []lexer.Diagnostic
	c := newChecker(tree, func(d lexer.Diagnostic) { got = append(got, d) })
	c.declare(tree)
	c.bodyInfo = newBodyInfo(tree)
	c.checkBodies(tree)
	if len(got) != 2 ||
		got[0].Code != "E4001" || got[0].Line != 2 || got[0].Column != 13 ||
		got[1].Code != "E4001" || got[1].Line != 3 || got[1].Column != 18 {
		t.Fatalf("got %+v, want E4001 at 2:13 and 3:18", got)
	}
}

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

// 6.3. Cancel the decimal shift before rounding, including a nonzero
// digit far beyond the midpoint between 1 and its successor.
func TestLongFloatLiteral(t *testing.T) {
	zeros := strings.Repeat("0", 99999)
	for _, tc := range []struct {
		width, midpoint string
		next            float64
	}{
		{"f32", "1.000000059604644775390625", 1 + 0x1p-23},
		{"f64", "1.00000000000000011102230246251565404236316680908203125", 1 + 0x1p-52},
	} {
		for _, test := range []struct {
			name, literal string
			want          float64
		}{
			{"fraction", "0." + zeros + "1e100000", 1},
			{"integer", "10" + zeros + ".0E-100_000", 1},
			{"tie", tc.midpoint + zeros + "e0", 1},
			{"above", tc.midpoint + zeros + "1e0", tc.next},
			{"underflow", "1.0e-" + strings.Repeat("9", 100), 0},
			{"zero", "0.0e" + strings.Repeat("9", 100), 0},
		} {
			t.Run(tc.width+"/"+test.name, func(t *testing.T) {
				p := parse(t, "let x: "+tc.width+" = "+test.literal+"\n\nfn main() {}\n")
				c, ds := analyzeAll(p, nil)
				if ds != nil {
					t.Fatal(ds.Format("test.chi"))
				}
				if got := c.globals[p.Decls[0].(*ast.Binding)].value.float; got != test.want {
					t.Errorf("got %g, want %g", got, test.want)
				}
			})
		}
		t.Run(tc.width+"/overflow", func(t *testing.T) {
			d := Check(parse(t, "let x: "+tc.width+" = 0."+zeros+"1e100400\n\nfn main() {}\n"))
			if d == nil || d.Code != "E4004" {
				t.Errorf("got %v, want E4004", d)
			}
		})
	}
}
