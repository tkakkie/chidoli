package cgen

import (
	"bufio"
	"io"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

func TestBuiltinCodeRejectsMissingBorrow(t *testing.T) {
	for _, name := range []string{"missing borrow", "missing mut marker"} {
		t.Run(name, func(t *testing.T) {
			program := parse(t, `fn clear_list(frame: mut Arena) {
    var xs: List[i64] = alloc_list(mut frame, 2)
    clear(mut xs)
}

fn main() {}
`)
			checked, diagnostic := check.AnalyzeForTranslation(program)
			if diagnostic != nil {
				t.Fatal(diagnostic)
			}
			fn := program.Decls[0].(*ast.Function)
			call := fn.Body.Stmts[1].(*ast.CallStmt).Call
			info := checked.Expression(call.Args[0].Value)
			if !info.Borrowed {
				t.Fatal("checker did not record the borrow")
			}
			if name == "missing borrow" {
				// Use the same list type without a borrow, keeping the mut marker.
				call.Args[0].Value = fn.Body.Stmts[0].(*ast.Binding).Value
				if arg := checked.Expression(call.Args[0].Value); arg.Borrowed || arg.Type != info.Type {
					t.Fatal("expected an unborrowed list of the same type")
				}
			} else {
				call.Args[0].Mut.Line = 0
			}
			g := generator{
				program:   checked,
				typeNames: make(map[check.Type]string),
			}
			g.cType(info.Type)
			g.code = bufio.NewWriter(io.Discard)
			defer func() {
				const want = "clear argument 1: borrow does not match builtin parameter mode"
				if got := recover(); got != want {
					t.Errorf("callCode panic = %v, want %q", got, want)
				}
			}()
			g.callCode(call, check.Type{})
		})
	}
}
