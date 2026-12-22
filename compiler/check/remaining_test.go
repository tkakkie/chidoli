package check

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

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
	p := Program{checks: make(map[lexer.Position]runtimeChecks)}
	p.checks[kept] = overflowCheck
	p.checks[proved] = 0
	if len(p.checks) != 2 || p.Checks(kept) != OverflowCheck || p.Checks(proved) != 0 {
		t.Fatalf("same coordinates in different files must preserve both plans: %v", p.checks)
	}
}

func TestChecksPanicsAtUnplannedPosition(t *testing.T) {
	at := lexer.Position{File: 1, Line: 2, Column: 3}
	p := Program{checks: map[lexer.Position]runtimeChecks{at: 0}}
	defer func() {
		const want = "missing runtime check plan at file 2, line 2, column 3"
		if got := recover(); got != want {
			t.Errorf("panic = %v, want %q", got, want)
		}
	}()
	at.File = 2
	p.Checks(at)
}
