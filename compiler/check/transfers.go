package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Inference can visit operands out of order. A call produces its result
// at its closing parenthesis. A question can exempt only one transfer,
// so the two earliest positions suffice regardless of visitation order.
type transfers struct {
	first, second, move lexer.Position
	questions           []*ast.Propagate
}

func (s *transfers) transfer(at lexer.Position, move bool) {
	if move && (s.move.Line == 0 || at.Before(s.move)) {
		s.move = at
	}
	if s.first.Line == 0 || at.Before(s.first) {
		s.second, s.first = s.first, at
	} else if at != s.first && (s.second.Line == 0 || at.Before(s.second)) {
		s.second = at
	}
}

func (c *checker) finishStatement() {
	if c.first.Line != 0 {
		for _, q := range c.questions {
			at := c.first
			if at == origin(q.Value) {
				at = c.second
			}
			if at.Line != 0 && at.Before(q.Question) {
				help := "Give the first resource a name in a statement of its own, with a `defer`."
				if c.move.Line != 0 && c.move.Before(q.Question) {
					help = "Write `match` on the result of the call, or put the `?` in a statement of its own."
				}
				c.error(q.Question, "E5016", "propagation after a resource transfer", help)
			}
		}
	}
	c.transfers = transfers{questions: c.questions[:0]}
}

func origin(e ast.Expr) lexer.Position {
	for {
		// exhaustiveness: omit *Group
		switch n := ungroup(e).(type) {
		case *ast.Name:
			return n.Move
		case *ast.Propagate:
			e = n.Value
		case *ast.Call:
			name := n.Callee.Unqualified()
			if len(n.Args) == 0 || name != "Some" && name != "Ok" && name != "ok_or" {
				return n.Close
			}
			e = n.Args[0].Value
		case *ast.CaseValue, *ast.Literal, *ast.Field, *ast.Index, *ast.ArrayLiteral, *ast.StructLiteral, *ast.Unary, *ast.Binary:
			return lexer.Position{}
		default:
			panic("unexpected resource origin")
		}
	}
}
