package check

import (
	"slices"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const genericZeroHelp = "There is no zero of every `T`. Use a value that you have: `filled(copy(v))` for an array, `alloc_filled` for a slice; or `None` for an `Option`."

const maxBodyTokens = 1_000_000

func (c *checker) genericBody() bool {
	return c.body != nil && len(c.body.fn.TypeParams) != 0
}

func typeParameterHelp(t *checkedType) string {
	if t != nil && t.kind == parameterKind {
		return "The function must hold for every `T`, so it can only store, pass, return and copy a `T`."
	}
	return ""
}

func (c *checker) checkTypeParameters(fn *ast.Function) {
	g := c.generics[fn]
	if g == nil || fn.Name.Text == "main" {
		return
	}
	used := make([]bool, len(g.params))
	var todo []ast.Type
	for _, p := range fn.Params {
		todo = append(todo, p.Type)
	}
	for len(todo) != 0 {
		i := len(todo) - 1
		node := todo[i]
		todo = todo[:i]
		switch n := node.(type) {
		case *ast.NamedType:
			if p := g.names[n.Name.Unqualified()]; p != nil {
				used[p.parameter] = true
			}
		case *ast.ArrayType:
			todo = append(todo, n.Elem)
		case *ast.SliceType:
			todo = append(todo, n.Elem)
		case *ast.AppliedType:
			todo = append(todo, n.Args...)
		default:
			panic("unexpected parameter type syntax")
		}
	}
	for i, name := range fn.TypeParams {
		if g.names[name.Text] == g.params[i] && !used[i] {
			c.error(name.Position, "E4031", "type parameter is absent from the parameter types", "")
		}
	}
}

type genericCallShape struct {
	layouts     []*checkedType // Result first, followed by parameters.
	layoutError string
}

// Only admitted calls intern function instances in phase 5.
func (g *genericDecl) countedCall(args []*checkedType) *checkedType {
	var prefix *argumentPrefix
	for _, arg := range args {
		prefix = g.instances[argumentKey{prefix, arg}]
		if prefix == nil {
			return nil
		}
	}
	return prefix.instance
}

func (c *checker) countBodyTokens(g *genericDecl, at lexer.Position) bool {
	if g.fn != nil {
		c.bodyTokens += g.fn.HeadTokens
	} else {
		c.bodyTokens += g.tokens
		c.bodyHasTypes = true
	}
	if c.bodyTokens > maxBodyTokens {
		c.bodyLimited = true
		message := "generic call heads exceed the token limit"
		if c.bodyHasTypes {
			message = "generic call heads and type declarations exceed the token limit"
		}
		c.error(at, "E9001", message, "")
		return false
	}
	return true
}

// A type can be named without looking into it. Charge the first inspection
// separately from layout and phase 7 uses. Incomplete lists never share it.
func (c *checker) lookInto(t *checkedType, at lexer.Position) bool {
	g := t.generic
	if c.locals == nil {
		return true
	}
	if c.bodyLimited || g.bodyCounted {
		return !c.bodyLimited
	}
	if !c.countBodyTokens(g.decl, at) {
		return false
	}
	g.bodyCounted = t.hasIdentity()
	return true
}

func (c *checker) genericCall(n *ast.Call, fn *ast.Function, g *genericDecl, target uint32) expression {
	head := c.bodies[fn]
	values := make([]inferenceArgument, len(fn.Params))
	for i, p := range fn.Params {
		values[i] = inferenceArgument{n.Args[i].Value, head.types[p.Type].valueContext()}
	}
	validLayout := true
	settled, typed := c.inferArguments(g, values, func(i int, want *checkedType) expression {
		arg, param := n.Args[i], fn.Params[i]
		if param.Mode.Kind == "" {
			return c.unmarkedArgument(arg, want, false)
		}
		if want != nil {
			// A slice literal needs its element's layout to form an array.
			// Diagnose an invalid parameter type at the call that gives it.
			if _, literal := ungroup(arg.Value).(*ast.ArrayLiteral); literal &&
				param.Mode.Kind == "ref" && want.kind == sliceKind && !want.columns {
				validLayout = validLayout && c.givenLayouts(n.Callee.Position, want)
				if !validLayout {
					c.borrowArgument(arg, unknown, unknown, false, false)
					return invalid()
				}
			}
			return c.borrowArgument(arg, want, want, param.Mode.Kind == "mut", false)
		}
		return c.inferBorrow(arg, values[i].param, param.Mode.Kind == "mut")
	}, func(i int, e expression, want *checkedType) expression {
		if fn.Params[i].Mode.Kind == "" {
			return c.checkCopy(n.Args[i].Value, e, want)
		}
		if want == nil {
			return c.borrowColumnElement(n.Args[i].Value, e, values[i].param)
		}
		return e
	})
	if c.bodyLimited {
		return invalid()
	}
	for _, arg := range settled {
		if arg == nil {
			return invalid()
		}
		if arg == unknown || !arg.hasIdentity() {
			c.countBodyTokens(g, n.Callee.Position)
			return invalid()
		}
	}
	use := g.countedCall(settled)
	if use == nil {
		if !c.countBodyTokens(g, n.Callee.Position) {
			return invalid()
		}
		use = c.instance(g, settled)
	}
	for _, e := range typed {
		if !e.known() {
			return invalid()
		}
	}
	if use.generic.call == nil {
		memo := make(map[*checkedType]*checkedType)
		layouts := make([]*checkedType, 0, len(values)+1)
		layouts = append(layouts, c.substitute(head.types[fn.Result], settled, memo))
		for _, value := range values {
			layouts = append(layouts, c.substitute(value.param, settled, memo))
		}
		use.generic.call = &genericCallShape{layouts: layouts, layoutError: c.layoutGivenTypes(layouts)}
	}
	shape := use.generic.call
	if shape.layoutError != "" {
		c.error(n.Callee.Position, "E4012", shape.layoutError, "")
		return invalid()
	}
	c.nameGeneric(use, n.Callee.Position)
	c.noteGivenTypes(n.Callee.Position, shape.layouts)
	c.body.calls[target].use = use
	result := shape.layouts[0]
	if result == nil {
		return expression{typ: unknown}
	}
	return expression{typ: result}
}

// Keep the actual expression facts for C. Only the type compared by inference
// changes when an argument can be borrowed as a slice.
func (c *checker) inferBorrow(arg ast.Argument, param *checkedType, mutable bool) expression {
	if !c.argumentMode(arg, mutable) {
		return invalid()
	}
	node := arg.Value
	rows := param.kind == sliceKind && !param.columns
	var e expression
	if mutable {
		e = c.mutArgumentPlace(node, nil, rows, param)
		recordMutArgument(e)
		if !c.mutableArgument(node, e) {
			return invalid()
		}
	} else if literal, ok := ungroup(node).(*ast.ArrayLiteral); ok && param.kind == sliceKind && param.columns {
		return c.expr(literal, param)
	} else {
		e = c.recordBodyExpr(ungroup(node), c.accessBase(node, nil, rows, param))
	}
	c.recordBorrow(arg)
	if !e.known() {
		return e
	}
	_, literal := ungroup(node).(*ast.ArrayLiteral)
	if param.kind == sliceKind && e.typ.array() && e.typ.columns == param.columns && (e.place() || literal && rows && !mutable) ||
		rows && e.place() && e.typ.kind == listKind {
		if incompleteArguments(e.typ) {
			return invalid()
		}
		view := *newSliceType(e.typ.elem)
		view.columns = param.columns
		e.typ = c.internComposite(view)
	}
	return e
}

// Check the types the site gives before substituting the surrounding
// function's parameters. A concrete argument can be buried in an open type.
func (c *checker) givenLayouts(at lexer.Position, types ...*checkedType) bool {
	if msg := c.layoutGivenTypes(types); msg != "" {
		c.error(at, "E4012", msg, "")
		return false
	}
	c.noteGivenTypes(at, types)
	return true
}

func (c *checker) noteGivenTypes(at lexer.Position, types []*checkedType) {
	if !c.genericBody() {
		return
	}
	for _, t := range types {
		if t != nil && t.argumentCount() != 0 {
			c.namedUses = append(c.namedUses, genericUse{owner: c.current, at: at, typ: t, given: true})
		}
	}
}

func (c *checker) layoutGivenTypes(types []*checkedType) string {
	type frame struct {
		typ  *checkedType
		next int
	}
	if c.givenLayoutErrors == nil {
		c.givenLayoutErrors = make(map[*checkedType]string)
	}
	var stack []frame
	// Keep the same order as walking the roots on a stack, then visiting
	// each type before its arguments from left to right.
	for i := len(types) - 1; i >= 0; i-- {
		if types[i] == nil {
			continue
		}
		stack = append(stack, frame{types[i], -1})
		var message string
		for len(stack) != 0 {
			last := len(stack) - 1
			f := &stack[last]
			t := f.typ
			cache := c.givenLayoutErrors
			if t.open {
				if c.body.givenLayouts == nil {
					c.body.givenLayouts = make(map[*checkedType]string)
				}
				cache = c.body.givenLayouts
			}
			if f.next == -1 {
				if c.givenTypeSteps != nil {
					(*c.givenTypeSteps)++
				}
				if cached, ok := cache[t]; ok {
					message = cached
					stack = stack[:last]
					continue
				}
				if t.open {
					c.body.noteLayout(t)
				} else {
					c.layout(t)
					message = t.layoutError
				}
				f.next = 0
			}
			if message == "" && f.next < t.argumentCount() {
				child := t.argument(f.next)
				f.next++
				stack = append(stack, frame{child, -1})
				continue
			}
			cache[t] = message
			stack = stack[:last]
		}
		if message != "" {
			return message
		}
	}
	return ""
}

func (b *Body) noteLayout(t *checkedType) {
	if t == nil || !t.open || b.layoutSeen[t] {
		return
	}
	if b.layoutSeen == nil {
		b.layoutSeen = make(map[*checkedType]bool)
	}
	b.layoutSeen[t] = true
	b.layouts = append(b.layouts, t)
}

func (c *checker) specializeNames(g *genericType) []*checkedType {
	if g.members != nil {
		return g.members
	}
	g.memberMemo = make(map[*checkedType]*checkedType)
	g.members = make([]*checkedType, len(g.decl.named))
	for i, t := range g.decl.named {
		g.members[i] = c.substitute(t, g.args, g.memberMemo)
	}
	return g.members
}

func (c *checker) layoutFunction(use *checkedType, origin lexer.Position) (string, bool) {
	g := use.generic
	template := c.bodies[g.decl.fn]
	body := *template
	body.use = g
	g.body = &body
	specialize := func(t *checkedType) *checkedType {
		return c.substitute(t, g.args, g.memberMemo)
	}
	var message string
	layouts := make([]*checkedType, 0, len(template.layouts))
	for _, source := range template.layouts {
		layouts = append(layouts, specialize(source))
	}
	// The ordered walk has paid for this closure. A provisional layout
	// cutoff in phase 5 no longer prevents sizing its constructed shapes.
	walkTypeArguments(layouts, func(t *checkedType) bool {
		if t.layoutLimited {
			t.layoutLimited = false
		}
		return true
	})
	for _, t := range layouts {
		c.layout(t)
		if msg := t.layoutError; msg != "" && (message == "" || msg < message) {
			message = msg
		}
	}
	if message != "" {
		return message, false
	}
	for _, source := range template.frameTypes {
		body.frameCost += c.layout(specialize(source))
	}
	if body.frameCost > stackBudget {
		return "", true
	}
	// Keep the typed body and its check plan shared. Fill the substitution
	// table before exposing it to C, and register types in source order.
	register := func(t *checkedType) {
		if t = specialize(t); t != nil && t != unknown {
			c.layout(t)
			c.compositeTypes = append(c.compositeTypes, t)
		}
	}
	for _, e := range template.expressions {
		register(e.typ)
	}
	nodes := make([]ast.Type, 0, len(template.types))
	for node := range template.types {
		nodes = append(nodes, node)
	}
	slices.SortFunc(nodes, func(a, b ast.Type) int {
		if a.Position().Before(b.Position()) {
			return -1
		}
		if b.Position().Before(a.Position()) {
			return 1
		}
		return 0
	})
	for _, node := range nodes {
		source := template.types[node]
		register(source)
		if source.open && source.array() && source.columns {
			c.useColumn(specialize(source), origin)
		}
	}
	for _, t := range template.copies {
		specialize(t)
	}
	return "", false
}

func (b *Body) concrete(t *checkedType) *checkedType {
	if b.use != nil && t != nil && t.open {
		if resolved := b.use.memberMemo[t]; resolved != nil {
			return resolved
		}
		panic("missing type in function use")
	}
	return t
}
