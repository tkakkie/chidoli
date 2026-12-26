package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type local struct {
	name       *lexer.Token
	typ        *checkedType
	binding    *ast.Binding // nil for a parameter, range counter, payload or arena
	mutable    bool
	indirect   bool // A parameter with a ref or mut mode.
	rangeProof *rangeProof
	mutUses    int
}

func (c *checker) checkBodies(program *ast.Program) {
	for _, decl := range program.Decls {
		if fn, ok := decl.(*ast.Function); ok && fn.NoAlloc {
			c.memory = make(memoryGraph)
			break
		}
	}
	for _, decl := range program.Decls {
		fn, ok := decl.(*ast.Function)
		if !ok {
			continue
		}
		c.current = fn
		c.body = c.bodies[fn]
		c.beginRanges()
		c.missingHelp = nil
		c.locals = make(map[string]*local)
		c.nextBindingID = 0
		for i := range fn.Params {
			param := &fn.Params[i]
			c.locals[param.Name.Text] = &local{
				name: &param.Name,
				typ:  c.body.types[param.Type].valueContext(), mutable: param.Mode.Kind == "mut",
				indirect: param.Mode.Kind == "ref" || param.Mode.Kind == "mut",
			}
		}
		c.result = c.body.types[fn.Result].valueContext()
		firstUse := len(c.namedUses)
		c.block(fn.Body)
		c.checkNamedUses(firstUse)
		c.body.layoutSeen = nil
		c.body.givenLayouts = nil
		if d := c.problems[fn]; d.Code == "E4026" && c.limitHelp > 0 {
			d.Help = c.missingHelp()
			c.problems[fn] = d
			c.limitHelp--
		}
		c.result = nil
		c.body.bindingCount = c.nextBindingID
		c.body = nil
		c.locals = nil
	}
}

func (c *checker) declareLocal(name *lexer.Token, typ *checkedType, binding *ast.Binding) {
	if c.locals[name.Text] != nil || c.names[keyFor(*name)] != nil || predeclared(name.Text) || c.typeParameter(name.Text) != nil {
		c.error(name.Position, "E3002", "redeclared name "+name.Text, "")
		if !predeclared(name.Text) {
			c.naming(*name, false)
		}
		return
	}
	c.naming(*name, false)
	mutable := typ.kind == arenaKind
	if binding != nil {
		mutable = binding.Keyword == "var"
	}
	c.locals[name.Text] = &local{name: name, typ: typ, binding: binding, mutable: mutable}
	c.localNames = append(c.localNames, name.Text)
}

func (c *checker) leaveScope(mark int) {
	for _, name := range c.localNames[mark:] {
		delete(c.locals, name)
	}
	c.localNames = c.localNames[:mark]
}

func (c *checker) block(block *ast.Block) {
	c.finishStatement()
	mark := len(c.localNames)
	for _, stmt := range block.Stmts {
		c.statement(stmt)
		c.finishStatement()
	}
	c.leaveScope(mark)
}

func (c *checker) statement(stmt ast.Stmt) {
	switch n := stmt.(type) {
	case *ast.Match:
		c.match(n)
	case *ast.Defer:
		c.inDefer = true
		c.bodyCall(n.Call, nil, true)
		c.inDefer = false
	case *ast.Binding:
		t := c.resolveIn(n.Type, localType).valueContext()
		if n.Value != nil {
			c.initializer = ungroup(n.Value)
			initializer := c.useValue(n.Value, t)
			c.initializer = nil
			if t == nil {
				t = initializer.typ
			}
		} else if t == nil {
			c.error(n.Name.Position, "E4009", "cannot determine type of local", "")
			t = unknown
		} else if t.owns() {
			c.error(n.Name.Position, "E4022", "resource requires an initializer", "")
		} else if t.view() || t.managed() {
			var help string
			// exhaustiveness: omit unknownKind boolKind integerKind floatKind handleKind arrayKind arenaKind unionKind distinctKind optionKind resultKind resourceKind parameterKind laneKind
			switch t.kind {
			case mapKind:
				help = "Write `var m: Map[K, V] = alloc_map(mut a, n)`."
			case sliceKind, listKind, poolKind, structKind:
				help = "Write the allocation in the declaration: `var x: []T = alloc_zeroed(mut a, n)`; use `alloc_list` for a list, `alloc_pool` for a pool, its literal for a pool struct."
			case stringKind:
				help = "Write the string in the declaration: `let x = \"...\"`."
			default:
				panic("unexpected view type")
			}
			c.error(n.Name.Position, "E4022", "declaration requires an initializer", help)
		}
		c.declareLocal(&n.Name, t, n)
		c.body.bindings[n] = bodyBinding{typ: t, id: c.nextBindingID}
		c.nextBindingID++
	case *ast.Assign:
		c.assignment(n)
	case *ast.CallStmt:
		c.bodyCall(n.Call, nil, true)
	case *ast.If:
		for branch := n; branch != nil; branch = branch.ElseIf {
			c.condition(branch.Cond)
			c.block(branch.Then)
			if branch.Else != nil {
				c.block(branch.Else)
			}
		}
	case *ast.For:
		mark := len(c.localNames)
		var proof *rangeProof
		outer := c.columnLoop
		if outer != nil {
			outer.nested = true
		}
		if n.Start != nil {
			start, end := c.pair(n.Start, n.End, nil, false)
			t := unknown
			if start.known() && end.known() {
				if start.typ.integer() {
					t = start.typ
				} else {
					c.error(anchor(n.Start), "E4001", "range bounds must be integers", "")
				}
			}
			proof = c.declareRangeCounter(n, t)
			c.body.counters[n] = t
		} else if n.Cond != nil {
			c.condition(n.Cond)
		}
		c.columnLoop = nil
		if n.Start != nil {
			c.columnLoop = &columnRange{loop: n, calls: len(c.body.calls)}
		}
		c.block(n.Body)
		candidate := c.columnLoop
		c.columnLoop = outer
		c.finishRange(proof)
		c.finishColumnRange(candidate)
		c.leaveScope(mark)
	case *ast.Jump:
		switch n.Keyword {
		case "return":
			result := c.result
			if (n.Value == nil) != (result == nil) {
				c.error(n.Position(), "E4016", "return does not match the function's result declaration", "")
				result = unknown
			}
			if n.Value != nil {
				c.useValue(n.Value, result)
			}
		case "break", "continue": // Checked during flow analysis.
		default:
			panic("unexpected jump keyword")
		}
	case *ast.Arena:
		if c.memory != nil {
			c.memory.function(c.body.fn).direct(memorySite{at: n.Position(), name: lexer.Token{Text: "arena"}})
		}
		c.expr(n.Capacity, primitives["i64"])
		mark := len(c.localNames)
		c.declareLocal(&n.Name, arenaType, nil)
		c.block(n.Body)
		c.leaveScope(mark)
	default:
		panic("unexpected statement syntax")
	}
}

func (c *checker) condition(node ast.Expr) {
	e := c.defaultExpr(node, primitives["bool"])
	if e.known() && e.typ.kind != boolKind {
		help := ""
		if e.typ.mask() {
			help = maskConditionHelp
		}
		c.error(anchor(node), "E4003", "condition must be bool", help)
	}
}

// Accesses on an assignment target or mut argument must form a place,
// including intermediate accesses. Index expressions are ordinary expressions.
// Target accesses bypass expr, so record their expression facts here.
func (c *checker) accessBase(node ast.Expr, target *lexer.Position, sliceArg sliceArgument) expression {
	var inline [8]ast.Expr
	stack := inline[:0]
	for {
		// exhaustiveness: omit *Group
		switch n := ungroup(node).(type) {
		case *ast.Field:
			stack = append(stack, n)
			node = n.Base
		case *ast.Index:
			stack = append(stack, n)
			node = n.Base
		case *ast.Name, *ast.Literal, *ast.Unary, *ast.Binary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral, *ast.CaseValue, *ast.Propagate:
			base := c.expr(node, nil)
			for i := len(stack) - 1; i >= 0; i-- {
				// exhaustiveness: omit *ArrayLiteral *Binary *Call *Group *Literal *Name
				// exhaustiveness: omit *StructLiteral *Unary
				// exhaustiveness: omit *CaseValue *Propagate
				switch access := stack[i].(type) {
				case *ast.Field:
					if target != nil && !c.constantContext() && base.known() && base.typ.indexable() && access.Name.Text == "len" {
						c.error(*target, "E5008", "length cannot be used as a target", "")
						base = invalid()
						continue
					}
					if elem := base.typ.rowElement(access.Name.Text); elem != nil && !c.constantContext() {
						// Pool and map rows are slice-shaped only for these accesses.
						allowed := sliceArg == plainSliceArgument || sliceArg == unknownSliceArgument ||
							sliceArg == mutableKeysArgument && access.Name.Text == "keys"
						length := false
						if i > 0 {
							next, field := stack[i-1].(*ast.Field)
							length = field && next.Name.Text == "len"
							allowed = !field || length
						}
						if target != nil && access.Name.Text == "keys" && !length && (i > 0 || allowed) {
							c.error(*target, "E5003", "map keys cannot be changed", "")
							base = invalid()
						} else if !allowed {
							c.error(access.Name.Position, "E4029", access.Name.Text+" requires indexing, length or a slice borrow", "")
							base = invalid()
						} else {
							base.typ = c.sliceType(elem)
							base.placeForm = RowsPlace
						}
					} else if base.known() && base.typ.columns && access.Name.Text != "len" && !c.constantContext() {
						var next ast.Expr
						if i > 0 {
							next = stack[i-1]
						}
						base = c.columnField(access, base, next, sliceArg)
					} else {
						base = c.field(access, base)
						if target != nil && base.swizzle != "" {
							c.error(*target, "E5008", "swizzle cannot be used as a target",
								"A swizzle is a value. Assign the fields one by one.")
							base = invalid()
						}
					}
				case *ast.Index:
					if target != nil && base.known() && base.typ.lanes() && !c.constantContext() {
						c.error(*target, "E5008", "lane cannot be used as a target", laneTargetHelp)
						c.expr(access.Index, unknown)
						base = invalid()
					} else {
						base = c.index(access, base)
					}
				default:
					panic("unexpected access syntax")
				}
				if i != 0 || target != nil {
					base = c.recordBodyExpr(stack[i], base)
				}
			}
			return base
		default:
			panic("unexpected expression syntax")
		}
	}
}

// Keep only the fact needed for 8.3. The access is still invalid for
// call results, and must not become a place for flow analysis.
func (base expression) unknownAccess() expression {
	e := invalid()
	e.immutableRoot = base.immutableRoot || base.global != nil ||
		base.local != nil && !base.local.mutable
	return e
}

func (base expression) subplace(typ *checkedType) expression {
	return rootedExpression(typ, base.local, base.global)
}

func (c *checker) field(n *ast.Field, base expression) expression {
	if c.constantContext() {
		return c.forbidden(n.Dot)
	}
	if !base.known() {
		if n.Name.Text == "len" || vectors[4].swizzle(n.Name.Text) != "" {
			// An access that might be a length or swizzle cannot establish
			// that the chain is a place, even if its root is immutable.
			return invalid()
		}
		return base.unknownAccess()
	}
	if base.typ.indexable() && n.Name.Text == "len" {
		return expression{typ: primitives["i64"]}
	}
	if base.typ.kind == structKind {
		if i, ok := c.fieldIndex[base.typ.record][n.Name.Text]; ok {
			if base.typ.generic != nil && !c.lookInto(base.typ, n.Name.Position) {
				return base.unknownAccess()
			}
			e := base.subplace(c.fieldType(base.typ, i))
			e.member = i
			return e
		}
		if swizzle := base.typ.swizzle(n.Name.Text); swizzle != "" {
			c.columnLoop.countValues(1)
			return expression{typ: vectors[len(swizzle)], swizzle: swizzle}
		}
	}
	help := typeParameterHelp(base.typ)
	if base.typ.kind == mapKind && n.Name.Text == "len" {
		help = "The number of entries is `m.keys.len`."
	}
	c.error(n.Name.Position, "E4005", "unknown field "+n.Name.Text, help)
	return invalid()
}

func (c *checker) index(n *ast.Index, base expression) expression {
	i := c.defaultExpr(n.Index, primitives["i64"])
	if c.constantContext() {
		return c.forbidden(n.Open)
	}
	if base.known() && !base.typ.indexable() && !base.typ.lanes() || i.known() && !i.typ.integer() {
		c.error(n.Open, "E4006", "indexing requires a sequence and an integer index", "")
		return invalid()
	}
	if !base.known() || !i.known() {
		e := base.unknownAccess()
		e.stringElement = base.known() && base.typ.kind == stringKind
		return e
	}
	c.planIndex(n, base, i)
	if base.typ.lanes() {
		return expression{typ: base.typ.elem}
	}
	e := base.subplace(base.typ.elem)
	if base.typ.columns {
		e.placeForm = ColumnElementPlace
	}
	e.stringElement = base.typ.kind == stringKind
	return e
}

func (c *checker) assignment(n *ast.Assign) {
	at := anchor(n.Target)
	left := c.accessBase(n.Target, &at, noSliceArgument)
	want := unknown
	if left.known() {
		want = left.typ
	}
	if left.immutableRoot || left.stringElement || !left.bad && left.place() {
		_, simple := n.Target.(*ast.Name)
		mutable := false
		if left.local != nil {
			binding := left.local.binding
			mutable = left.local.mutable || binding != nil && simple && n.Op.Kind == "=" && binding.Value == nil
		}
		if !mutable || !left.typ.valueOrUnknown() || left.stringElement {
			c.error(at, "E5003", "assignment to an immutable place", "")
			c.expr(n.Value, unknown)
			return
		}
	}
	switch n.Op.Kind {
	case "=":
		c.useValue(n.Value, want)
	case "<<=", ">>=":
		c.shiftAmount(n.Op.Position, n.Value)
		c.shiftLeft(n.Op, left)
	case "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=":
		op := n.BinaryOp()
		if left.known() && left.typ.vector() && (op.Kind == "*" || op.Kind == "/") {
			c.multiplySecond(op, n.Target, n.Value, firstOperand{value: left}, nil, false, false)
		} else {
			right := c.exprType(n.Value, want)
			right = c.recordBodyExpr(ungroup(n.Value), c.requireOperand(n.Value, right, want, left.typ, op.Kind))
			c.numericOperator(op, left, right)
		}
	default:
		panic("unexpected assignment operator")
	}
	c.planAssignment(n, left)
}

func (c *checker) shiftAmount(at lexer.Position, node ast.Expr) expression {
	e := c.defaultExpr(node, primitives["u32"])
	if e.known() && (!e.typ.integer() || !e.typ.unsigned) {
		c.error(at, "E4015", "shift amount must be unsigned", "")
		return invalid()
	}
	return e
}

func (c *checker) shiftLeft(op lexer.Token, e expression) expression {
	if e.known() && !e.typ.underlying().integer() {
		return c.badOperator(op, e)
	}
	return e
}
