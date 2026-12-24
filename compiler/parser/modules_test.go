package parser_test

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
)

func TestQualifiedPatternWithoutCase(t *testing.T) {
	p := accepted(t, `import level

fn main() {
    match value {
        level.Nothing {}
        level.Nothing(x) {}
        level.Shape.Nothing {}
    }
}
`)
	arms := p.Decls[1].(*ast.Function).Body.Stmts[0].(*ast.Match).Arms
	for i, want := range []struct{ union, caseName, binding string }{
		{"Nothing", "", ""},
		{"Nothing", "", "x"},
		{"Shape", "Nothing", ""},
	} {
		got := arms[i].Pattern
		if got.Union.Qualifier != "level" || got.Union.Text != want.union || got.Case.Text != want.caseName || got.Binding.Text != want.binding {
			t.Errorf("arm %d: got %+v, want %+v", i, got, want)
		}
	}
}

func TestImportModeDiagnostics(t *testing.T) {
	const mode = "`ref` and `mut` stand before the type of a parameter, and `mut` before an argument."
	const move = "`move x` stands only as an argument, after the `=` of a `let` or `var`, after `return` and after `match`."
	const single = "Write one import on each line, with the name of the file without `.chi`: `import level`."
	for _, prefix := range []string{"import ", "import level "} {
		rejected(t, prefix+"@mut", "E2010", mode)
		rejected(t, prefix+"@ref", "E2010", mode)
		rejected(t, prefix+"@move", "E2010", move)
		rejected(t, prefix+"@.chi", "E2001", single)
	}
}
