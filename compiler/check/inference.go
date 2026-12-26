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
		switch n.Token.Kind {
		case "true", "false", lexer.String:
			return 1
		case lexer.Byte:
			return 0
		case lexer.Integer, lexer.Float:
			panic("numeric literal already classified")
		default:
			panic("unexpected literal token")
		}
	case *ast.Name:
		if n.Ref.Unqualified() == "None" {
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

type inferenceShape struct {
	parameters []int
	binding    inferenceBinding // No prior bindings.
}

type inferenceBinding struct {
	want     *checkedType
	overlays map[*checkedType]overlayResult
}

type inferenceKey struct {
	prev *inferenceBinding
	slot int
	typ  *checkedType
}

type overlayResult struct {
	inferred       map[int]*checkedType
	code           string
	layoutMismatch bool
}

func (c *checker) inferenceShape(param *checkedType) *inferenceShape {
	if shape := c.inferenceShapes[param]; shape != nil {
		return shape
	}
	shape := &inferenceShape{}
	walkArguments(param, func(t *checkedType) bool {
		if c.inferenceSteps != nil {
			(*c.inferenceSteps)++
		}
		if t.kind == parameterKind {
			shape.parameters = append(shape.parameters, t.parameter)
		}
		return t.open
	})
	if c.inferenceShapes == nil {
		c.inferenceShapes = make(map[*checkedType]*inferenceShape)
	}
	c.inferenceShapes[param] = shape
	return shape
}

func (c *checker) inferenceBinding(prev *inferenceBinding, slot int, typ *checkedType) *inferenceBinding {
	key := inferenceKey{prev, slot, typ}
	binding := c.inferenceBindings[key]
	if binding == nil {
		if c.inferenceBindings == nil {
			c.inferenceBindings = make(map[inferenceKey]*inferenceBinding)
		}
		binding = &inferenceBinding{}
		c.inferenceBindings[key] = binding
	}
	return binding
}

func (c *checker) inferArguments(g *genericDecl, values []inferenceArgument,
	typeArgument func(int, *checkedType) expression,
	useArgument func(int, expression, *checkedType) expression,
) ([]*checkedType, []expression) {
	settled := make([]*checkedType, len(g.params))
	typed := make([]expression, len(values))
	order := make([]int, len(values))
	for i, value := range values {
		order[i] = c.inferenceOrder(value.node)
	}
	for rank := 0; rank < 3; rank++ {
		for i, value := range values {
			if order[i] == rank {
				// A nested place can reach the limit between arguments or parts.
				if c.bodyLimited {
					typed[i] = useArgument(i, typeArgument(i, unknown), unknown)
				} else {
					typed[i] = c.inferArgument(i, value, settled, typeArgument, useArgument)
				}
			}
		}
	}
	return settled, typed
}

func (c *checker) inferArgument(i int, arg inferenceArgument, settled []*checkedType,
	typeArgument func(int, *checkedType) expression,
	useArgument func(int, expression, *checkedType) expression,
) expression {
	var binding *inferenceBinding
	var unset []int
	unresolved := false
	if arg.param.open {
		shape := c.inferenceShape(arg.param)
		binding = &shape.binding
		for _, slot := range shape.parameters {
			switch typ := settled[slot]; typ {
			case nil:
				unset = append(unset, slot)
			case unknown:
				unresolved = true
			default:
				if arg.param.kind != parameterKind {
					binding = c.inferenceBinding(binding, slot, typ)
				}
			}
		}
	}
	if len(unset) == 0 && !unresolved {
		want := arg.param
		if want.kind == parameterKind {
			want = settled[want.parameter]
		} else if binding != nil {
			want = binding.want
			if want == nil {
				want = c.substitute(arg.param, settled, make(map[*checkedType]*checkedType))
				if want.hasIdentity() {
					binding.want = want
				}
			}
		}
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
			result := c.inferOverlay(arg.param, e.typ, settled, binding)
			inferred = result.inferred
			switch result.code {
			case "E4001":
				help := ""
				_, literal := ungroup(arg.node).(*ast.ArrayLiteral)
				if result.layoutMismatch && !literal {
					help = sequenceLayoutHelp
				}
				if columnHelp := c.columnLengthHelp(arg.node, e.typ, arg.param); columnHelp != "" {
					help = columnHelp
				}
				c.error(anchor(arg.node), result.code, "type mismatch", help)
				e = invalid()
			case "E4020":
				c.error(anchor(arg.node), result.code, "type argument must be a value type", "")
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

func (c *checker) inferOverlay(param, actual *checkedType, settled []*checkedType, binding *inferenceBinding) overlayResult {
	// Inference reuses only the type comparison. Argument typing, errors
	// and copy checks still run at each site with its own context.
	if param.kind == parameterKind {
		return c.overlay(param, actual, settled)
	}
	result, ok := binding.overlays[actual]
	if !ok {
		result = c.overlay(param, actual, settled)
		if result.code == "E4001" && differentSequenceLayouts(actual, param) {
			// Compare the elements with provisional bindings and cache the
			// answer with the whole comparison.
			result.layoutMismatch = c.overlay(param.elem, actual.elem, settled).inferred != nil
		}
		if binding.overlays == nil {
			binding.overlays = make(map[*checkedType]overlayResult)
		}
		binding.overlays[actual] = result
	}
	return result
}

// Provisional bindings belong to one argument. A failed comparison or copy
// discards all of them, leaving prior bindings intact.
func (c *checker) overlay(param, actual *checkedType, settled []*checkedType) overlayResult {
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
		if c.inferenceSteps != nil {
			(*c.inferenceSteps)++
		}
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
						return overlayResult{code: "E4020"}
					}
					uncertain = uncertain || !b.hasIdentity() && incompleteArguments(b)
					inferred[i] = b
					continue
				}
			}
		case a.open:
			if a.kind != b.kind || a.record != b.record || a.union != b.union ||
				a.columns != b.columns || a.argumentCount() != b.argumentCount() {
				return overlayResult{code: "E4001"}
			}
			if a.array() {
				if a.length < 0 || b.length < 0 {
					uncertain = true
				} else if a.length != b.length {
					return overlayResult{code: "E4001"}
				}
			}
			for i := a.argumentCount() - 1; i >= 0; i-- {
				todo = append(todo, pair{a.argument(i), b.argument(i)})
			}
			continue
		}
		switch c.matchTypes(match, b) {
		case mismatch:
			return overlayResult{code: "E4001"}
		case undetermined:
			uncertain = true
		case matching:
		default:
			panic("unexpected overlay comparison")
		}
	}
	if uncertain {
		return overlayResult{}
	}
	return overlayResult{inferred: inferred}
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

func (c *checker) genericExpectation(g *genericDecl, want *checkedType, name ast.Reference) (typ, inspection *checkedType) {
	if want == nil || want == unknown {
		return want, nil
	}
	if want.generic == nil || want.generic.decl != g {
		c.error(name.Position, "E4001", "literal or case does not match expected type", "")
		return unknown, nil
	}
	if c.bodyLimited {
		return unknown, nil
	}
	// A layout error makes the parts' expectations and the result unknown,
	// but the caller still charges the settled list after checking the parts.
	return c.nameGeneric(want, name.Position), want
}

func (c *checker) canInferType(g *genericDecl, values []inferenceArgument) bool {
	present := make([]bool, len(g.params))
	missing := len(g.params)
	for _, value := range values {
		if value.param != nil && value.param.open {
			for _, slot := range c.inferenceShape(value.param).parameters {
				if !present[slot] {
					present[slot] = true
					missing--
				}
			}
		}
	}
	return missing == 0
}

func (c *checker) inferType(g *genericDecl, name ast.Reference, values []inferenceArgument) (*checkedType, []expression) {
	if !c.canInferType(g, values) {
		c.error(name.Position, "E4009", "cannot determine type arguments", "")
		for _, value := range values {
			c.useValue(value.node, unknown)
		}
		return unknown, nil
	}
	settled, typed := c.inferArguments(g, values,
		func(i int, want *checkedType) expression { return c.expr(values[i].node, want) },
		func(i int, e expression, want *checkedType) expression { return c.checkCopy(values[i].node, e, want) },
	)
	if c.bodyLimited {
		return unknown, typed
	}
	for _, arg := range settled {
		if arg == unknown {
			if c.locals != nil {
				c.countBodyTokens(g, name.Position)
			}
			return unknown, typed
		}
	}
	t := c.instance(g, settled)
	if !c.lookInto(t, name.Position) {
		return unknown, typed
	}
	return c.nameGeneric(t, name.Position), typed
}
