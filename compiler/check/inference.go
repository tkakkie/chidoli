package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// inferenceOrder implements the three stable passes in 24.4. Only
// delimiters can nest open expressions, so the lexer bounds this walk.
func (c *checker) inferenceOrder(node ast.Expr) int {
	if c.literalKind(node) != nonLiteral {
		return 1
	}
	switch n := ungroup(node).(type) {
	case *ast.Literal:
		return 1
	case *ast.Name:
		if n.Token.Unqualified() == "None" {
			return 2
		}
	case *ast.ArrayLiteral:
		if len(n.Elems) == 0 {
			return 2
		}
		order := 1
		for _, elem := range n.Elems {
			rank := c.inferenceOrder(elem)
			if rank == 0 {
				return 0
			}
			order = max(order, rank)
		}
		return order
	case *ast.Call:
		if n.Callee.Unqualified() == "Some" && len(n.Args) == 1 && n.Args[0].Mut.Line == 0 {
			return c.inferenceOrder(n.Args[0].Value)
		}
	case *ast.Binary, *ast.Unary, *ast.Field, *ast.Index, *ast.StructLiteral, *ast.CaseValue, *ast.Propagate:
	case *ast.Group:
		panic("ungrouped expression is a group")
	default:
		panic("unexpected expression in inference")
	}
	return 0
}

type inferenceArgument struct {
	node  ast.Expr
	param *checkedType
}

func (c *checker) inferArguments(slots int, values []inferenceArgument,
	typeArgument func(int, *checkedType) expression,
	useArgument func(int, expression, *checkedType) expression,
) ([]*checkedType, []expression) {
	settled := make([]*checkedType, slots)
	typed := make([]expression, len(values))
	order := make([]int, len(values))
	for i, value := range values {
		order[i] = c.inferenceOrder(value.node)
	}
	for rank := 0; rank < 3; rank++ {
		for i, value := range values {
			if order[i] == rank {
				typed[i] = c.inferArgument(i, value, settled, typeArgument, useArgument)
			}
		}
	}
	return settled, typed
}

func (c *checker) inferArgument(i int, arg inferenceArgument, settled []*checkedType,
	typeArgument func(int, *checkedType) expression,
	useArgument func(int, expression, *checkedType) expression,
) expression {
	if !arg.param.open {
		return useArgument(i, typeArgument(i, arg.param), arg.param)
	}
	var unset []int
	unresolved := false
	walkArguments(arg.param, func(t *checkedType) bool {
		if t.kind == parameterKind {
			switch settled[t.parameter] {
			case nil:
				unset = append(unset, t.parameter)
			case unknown:
				unresolved = true
			}
		}
		return t.open
	})
	if len(unset) == 0 && !unresolved {
		want := c.substitute(arg.param, settled, make(map[*checkedType]*checkedType))
		return useArgument(i, typeArgument(i, want), want)
	}
	var inferred map[int]*checkedType
	e := invalid()
	if unresolved {
		typeArgument(i, unknown)
	} else {
		before := c.errorCount
		e = typeArgument(i, nil)
		if e.known() && c.errorCount == before {
			var code string
			inferred, code = c.overlay(arg.param, e.typ, settled)
			switch code {
			case "E4001":
				c.error(anchor(arg.node), code, "type mismatch", "")
				e = invalid()
			case "E4020":
				c.error(anchor(arg.node), code, "type argument must be a value type", "")
				e = invalid()
			case "":
				if inferred == nil {
					e = invalid()
				} else {
					e = useArgument(i, e, nil)
				}
			default:
				panic("unexpected inference error")
			}
		}
		if c.errorCount != before {
			e = invalid()
		}
	}
	for _, i := range unset {
		settled[i] = unknown
		if e.known() {
			settled[i] = inferred[i]
		}
	}
	return e
}

// Provisional bindings belong to one argument. A failed comparison or copy
// discards all of them, leaving prior bindings intact.
func (c *checker) overlay(param, actual *checkedType, settled []*checkedType) (map[int]*checkedType, string) {
	inferred := make(map[int]*checkedType)
	uncertain := false
	type pair struct{ param, actual *checkedType }
	todo := []pair{{param, actual}}
	seen := make(map[pair]bool)
	for len(todo) != 0 {
		last := len(todo) - 1
		p := todo[last]
		todo = todo[:last]
		if seen[p] {
			continue
		}
		seen[p] = true
		a, b := p.param, p.actual
		match := a
		switch {
		case a == unknown || b == unknown:
			uncertain = true
			continue
		case a.kind == parameterKind:
			i := a.parameter
			match = settled[i]
			if match == nil {
				match = inferred[i]
				if match == nil {
					if !b.valueOrUnknown() {
						return nil, "E4020"
					}
					uncertain = uncertain || !b.hasIdentity() && incompleteArguments(b)
					inferred[i] = b
					continue
				}
			}
		case a.open:
			if a.kind != b.kind || a.record != b.record || a.union != b.union ||
				a.columns != b.columns || a.argumentCount() != b.argumentCount() {
				return nil, "E4001"
			}
			if a.array() {
				if a.length < 0 || b.length < 0 {
					uncertain = true
				} else if a.length != b.length {
					return nil, "E4001"
				}
			}
			for i := a.argumentCount() - 1; i >= 0; i-- {
				todo = append(todo, pair{a.argument(i), b.argument(i)})
			}
			continue
		}
		switch c.matchTypes(match, b) {
		case mismatch:
			return nil, "E4001"
		case undetermined:
			uncertain = true
		case matching:
		default:
			panic("unexpected overlay comparison")
		}
	}
	if uncertain {
		return nil, ""
	}
	return inferred, ""
}

func incompleteArguments(root *checkedType) bool {
	incomplete := false
	walkArguments(root, func(t *checkedType) bool {
		incomplete = incomplete || t == unknown || t.array() && t.length < 0
		return !incomplete && !t.hasIdentity()
	})
	return incomplete
}

func walkArguments(t *checkedType, visit func(*checkedType) bool) {
	walkTypeArguments([]*checkedType{t}, visit)
}

func walkTypeArguments(roots []*checkedType, visit func(*checkedType) bool) {
	todo := append([]*checkedType(nil), roots...)
	seen := make(map[*checkedType]bool)
	for len(todo) != 0 {
		last := len(todo) - 1
		t := todo[last]
		todo = todo[:last]
		if t == nil || seen[t] {
			continue
		}
		seen[t] = true
		if visit(t) {
			for i := t.argumentCount() - 1; i >= 0; i-- {
				todo = append(todo, t.argument(i))
			}
		}
	}
}

func (c *checker) genericExpectation(g *genericDecl, want *checkedType, name lexer.Token) *checkedType {
	if want != nil && want != unknown && (want.generic == nil || want.generic.decl != g) {
		c.error(name.Position, "E4001", "literal or case does not match expected type", "")
		return unknown
	}
	return want
}

func (c *checker) inferType(g *genericDecl, name lexer.Token, values []inferenceArgument) (*checkedType, []expression) {
	present := make([]bool, len(g.params))
	for _, value := range values {
		walkArguments(value.param, func(t *checkedType) bool {
			if t.kind == parameterKind {
				present[t.parameter] = true
			}
			return t.open
		})
	}
	for _, named := range present {
		if !named {
			c.error(name.Position, "E4009", "cannot determine type arguments", "")
			for _, value := range values {
				c.useValue(value.node, unknown)
			}
			return unknown, nil
		}
	}
	args, typed := c.inferArguments(len(g.params), values,
		func(i int, want *checkedType) expression { return c.expr(values[i].node, want) },
		func(i int, e expression, want *checkedType) expression { return c.checkCopy(values[i].node, e, want) },
	)
	for _, arg := range args {
		if arg == unknown {
			return unknown, typed
		}
	}
	return c.nameGeneric(c.instance(g, args), name.Position), typed
}
