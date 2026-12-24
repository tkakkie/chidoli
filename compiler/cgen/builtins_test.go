package cgen

import (
	"bufio"
	"io"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

func TestBuiltinCodeRejectsMissingBorrow(t *testing.T) {
	const mismatch = "clear argument 1: borrow does not match builtin parameter mode"
	for _, test := range []struct {
		name, wantPanic string
	}{
		{"unchanged", ""},
		{"missing borrow", mismatch},
		{"missing mut marker", mismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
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
			info := checked.Body(fn).Expression(call.Args[0].Value)
			if !info.Borrowed {
				t.Fatal("checker did not record the borrow")
			}
			switch test.name {
			case "missing borrow":
				// Use the same list type without a borrow, keeping the mut marker.
				call.Args[0].Value = fn.Body.Stmts[0].(*ast.Binding).Value
				if arg := checked.Body(fn).Expression(call.Args[0].Value); arg.Borrowed || arg.Type != info.Type {
					t.Fatal("expected an unborrowed list of the same type")
				}
			case "missing mut marker":
				call.Args[0].Mut.Line = 0
			}
			g := generator{
				program:      checked,
				tree:         program,
				body:         checked.Body(fn),
				maxAlignment: check.MaxAlignment,
				typeNames:    make(map[check.Type]string),
			}
			g.sourcePaths("builtin.chi")
			g.cType(info.Type)
			g.code = bufio.NewWriter(io.Discard)
			if test.wantPanic != "" {
				defer func() {
					if got := recover(); got != test.wantPanic {
						t.Errorf("callCode panic = %v, want %q", got, test.wantPanic)
					}
				}()
			}
			g.callCode(call, check.Type{})
		})
	}
}
