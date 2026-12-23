package check

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

// Every planned place comes from a token, through the parser and the checker.
func TestPlanKeepsFileOfSource(t *testing.T) {
	tokens, d := lexer.ScanFile([]byte(`fn f(a: [2]i64, n: i64, s: u32, xs: ref []i64) -> i64 {
    var sum: i64 = a[0] + a[n]
    sum += i64(i32(n)) << s
    for i in 0..xs.len {
        sum -= -xs[i] / n
    }
    return wrapping_shl(sum, s)
}

fn main() {}
`), 3)
	if d != nil {
		t.Fatal(d)
	}
	tree, d := parser.Parse(tokens)
	if d != nil {
		t.Fatal(d)
	}
	p, ds := AnalyzeForTranslation(tree)
	if ds != nil {
		t.Fatalf("%+v", ds)
	}
	proved, remaining := 0, 0
	plans := p.Body(tree.Decls[0].(*ast.Function)).checks
	for at, checks := range plans {
		if at.File != 3 {
			t.Errorf("planned place %+v is not in file 3", at)
		}
		if checks == 0 {
			proved++
		} else {
			remaining++
		}
	}
	// Proved: a[0], i64 and xs[i]. Remaining: +, a[n], +=, i32, <<, -=, -, / and wrapping_shl.
	if proved != 3 || remaining != 9 {
		t.Errorf("%d proved and %d remaining places, want 3 and 9: %v", proved, remaining, plans)
	}
}

// The position of a missing main is made up, so it must take the file along.
func TestMissingMainNamesItsFile(t *testing.T) {
	for _, source := range []string{"", "\n  fn helper() {}\n"} {
		tokens, d := lexer.ScanFile([]byte(source), 3)
		if d != nil {
			t.Fatal(d)
		}
		tree, d := parser.Parse(tokens)
		if d != nil {
			t.Fatal(d)
		}
		want := lexer.Position{File: 3, Line: 1, Column: 1}
		if d := Check(tree); d == nil || d.Code != "E3006" || d.Position != want {
			t.Errorf("%q: diagnostic = %+v, want E3006 at %+v", source, d, want)
		}
	}
}

func TestCheckPlanKeysIncludeFile(t *testing.T) {
	scan := func(source string, file lexer.FileIndex) lexer.Position {
		t.Helper()
		tokens, d := lexer.ScanFile([]byte(source), file)
		if d != nil {
			t.Fatal(d)
		}
		return tokens[2].Position
	}
	kept := scan("first\n+ second", 1)
	proved := scan("other\n- second", 2)
	if kept != (lexer.Position{File: 1, Line: 2, Column: 1}) ||
		proved != (lexer.Position{File: 2, Line: 2, Column: 1}) ||
		!kept.Before(proved) || proved.Before(kept) {
		t.Fatalf("unexpected positions or order: %+v, %+v", kept, proved)
	}
	if !kept.Before(lexer.Position{File: 2, Line: 1, Column: 1}) {
		t.Fatal("file order must take precedence over line order")
	}
	if pos := ast.NewExprAt(kept, 7).Position(); pos != kept {
		t.Fatalf("expression position = %+v, want %+v", pos, kept)
	}
	p := Body{checks: make(map[lexer.Position]runtimeChecks)}
	p.checks[kept] = overflowCheck
	p.checks[proved] = 0
	if len(p.checks) != 2 || p.Checks(kept) != OverflowCheck || p.Checks(proved) != 0 {
		t.Fatalf("same coordinates in different files must preserve both plans: %v", p.checks)
	}
}

func TestChecksPanicsAtUnplannedPosition(t *testing.T) {
	at := lexer.Position{File: 1, Line: 2, Column: 3}
	p := Body{checks: map[lexer.Position]runtimeChecks{at: 0}}
	defer func() {
		const want = "missing runtime check plan at file 2, line 2, column 3"
		if got := recover(); got != want {
			t.Errorf("panic = %v, want %q", got, want)
		}
	}()
	at.File = 2
	p.Checks(at)
}
