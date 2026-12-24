package check

import (
	"math/bits"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const stackBudget = 64 * 1024 * 1024

// Body holds the facts for one check of a function body.
type Body struct {
	fn           *ast.Function
	expressions  []bodyExpression
	bindings     map[*ast.Binding]bodyBinding
	counters     map[*ast.For]*checkedType
	arms         map[*ast.Block]matchArm
	types        map[ast.Type]*checkedType
	checks       map[lexer.Position]runtimeChecks
	columnLoops  map[*ast.For]ColumnLoop
	columnValues int // What maxColumnLoopValues limits, in the loops of columnLoops.
	calls        []CallTarget
	copies       map[lexer.Position]*checkedType
	bindingCount int
	frameCost    int64
	frameTypes   []*checkedType
	layouts      []*checkedType
	layoutSeen   map[*checkedType]bool
	givenLayouts map[*checkedType]string
	use          *genericType
	exits        exitInfo
}

func newBody(fn *ast.Function) *Body {
	return &Body{
		fn:          fn,
		expressions: make([]bodyExpression, fn.ExprEnd-fn.ExprStart),
		calls:       make([]CallTarget, 0, fn.BodyCalls),
		bindings:    make(map[*ast.Binding]bodyBinding),
		counters:    make(map[*ast.For]*checkedType),
		arms:        make(map[*ast.Block]matchArm),
		types:       make(map[ast.Type]*checkedType),
		checks:      make(map[lexer.Position]runtimeChecks),
	}
}

func (b *Body) contains(at lexer.Position) bool {
	return b.fn.Position().Before(at) && at.Before(b.fn.Body.Close)
}

func (b *Body) expression(node ast.Expr) *bodyExpression {
	return &b.expressions[node.ExprID()-b.fn.ExprStart]
}

type bodyExpression struct {
	typ      *checkedType
	binding  *ast.Binding // Local root, or the global declaration for a name.
	token    *lexer.Token // Declaration of a non-binding local, or swizzle field.
	index    uint32       // Call target index plus one, field index, or case tag.
	place    PlaceKind
	borrowed bool
	stable   bool
	global   bool
	number   uint64 // Integer bits or the rounded float encoded as float64.
}

func (e bodyExpression) localBinding() *ast.Binding {
	if e.global {
		return nil
	}
	return e.binding
}

type matchArm struct {
	name    *lexer.Token
	tag     int
	payload *checkedType
}

type bodyBinding struct {
	typ *checkedType
	id  int
}

func (c *checker) recordBodyExpr(node ast.Expr, e expression) expression {
	if !c.constantContext() {
		info := c.body.expression(node)
		info.typ, info.place = e.typ, e.placeKind()
		if _, call := node.(*ast.Call); !call {
			info.index = uint32(e.member)
		}
		info.binding, info.borrowed, info.global = nil, false, false
		info.token = nil
		info.stable = e.global != nil
		if e.local != nil {
			local := e.local
			info.binding = local.binding
			info.stable = !local.mutable && !local.indirect && (local.binding == nil || local.binding.Value != nil)
		}
		if _, ok := node.(*ast.Name); ok {
			if e.local != nil && info.binding == nil {
				info.token = e.local.name
			} else if e.global != nil {
				info.binding, info.global = e.global, true
			}
		} else if e.swizzle != "" {
			info.token = &node.(*ast.Field).Name
		}
		c.planExpression(node, &e)
	}
	return e
}

type exitInfo struct{ hasDefer, propagates bool }

type flowCheck struct {
	*Body
	first     *lexer.Diagnostic
	frameCost int64
	exitInfo
	ownerDepth, top int
	slots           map[*lexer.Token]int
	pins            []int
	pinned          map[int]bool
	deferring       bool
	setDepth        int
	localDepth      []int
	places          []ast.Expr
	muts            []ast.Argument
	sharedArena     map[ast.Expr]bool
	rangeEnd        bool
	rowReads        []placeStep
	held            map[placeStep]int
	borrowSteps     int // Counts borrow analysis work for borrow_flow_test.go.
}

type flowPath struct {
	owners    *owners
	reachable bool
	definite  *initSet
	possible  *initSet // Only tracked for let declarations without an initializer.
}

type flowLoop struct {
	depth         int
	mark          int
	breaks, backs []flowPath
}

func (c *checker) checkFlow(program *ast.Program) {
	var f flowCheck
	for _, decl := range program.Decls {
		switch n := decl.(type) {
		case *ast.Function:
			f.Body = c.bodies[n]
			f.ownerDepth = bits.Len(uint(f.bindingCount + len(n.Params) + len(f.arms)))
			f.slots = nil
			count := f.bindingCount
			f.setDepth = bits.Len(uint(count))
			if cap(f.localDepth) < count {
				f.localDepth = make([]int, count, max(count, 2*cap(f.localDepth)))
			} else {
				f.localDepth = f.localDepth[:count]
				clear(f.localDepth)
			}
			f.exitInfo = exitInfo{}
			f.frameCost = 256
			c.layout(f.types[n.Result])
			f.addStorage(f.types[n.Result])
			for _, p := range n.Params {
				if p.Mode.Kind == "ref" || p.Mode.Kind == "mut" {
					f.frameCost += 16
				} else {
					c.layout(f.types[p.Type])
					f.addStorage(f.types[p.Type])
				}
			}
			end := f.block(n.Body, flowPath{reachable: true}, nil)
			f.Body.frameCost = f.frameCost
			f.exits = f.exitInfo
			if n.Result != nil && end.reachable {
				f.error(n.Body.Close, "E5005", "function can reach the end without returning a value")
			}
			if len(n.TypeParams) == 0 && f.frameCost > stackBudget {
				f.error(n.Name.Position, "E4019", "function frame cost exceeds the stack budget")
			}
			if f.first != nil {
				c.problems[n] = *f.first
				f.first = nil
			}
		case *ast.Struct, *ast.Binding, *ast.Union, *ast.Resource, *ast.Distinct, *ast.Extern, *ast.Import:
		default:
			panic("unexpected declaration")
		}
	}
}

func (f *flowCheck) addStorage(t *checkedType) {
	if t == nil {
		return
	}
	if len(f.fn.TypeParams) != 0 {
		f.frameTypes = append(f.frameTypes, t)
	} else {
		f.frameCost += t.size
	}
}

func (f *flowCheck) error(at lexer.Position, code, message string) {
	help := ""
	if code == "E5009" {
		help = "Nothing else in the statement may use what is passed as `mut`. Bind the value with `let` first, or pass the whole and the indices: `f(mut a, i, j)`."
	}
	f.errorWithHelp(at, code, message, help)
}

func (f *flowCheck) errorWithHelp(at lexer.Position, code, message, help string) {
	d := f.first
	if d == nil || at.Before(d.Position) || at == d.Position && code < d.Code {
		f.first = &lexer.Diagnostic{Position: at, Code: code, Message: message, Help: help}
	}
}

func (f *flowCheck) join(a, b flowPath, entry *owners, line int32) flowPath {
	if !a.reachable {
		return b
	}
	if !b.reachable {
		return a
	}
	return flowPath{
		reachable: true,
		owners:    mergeOwners(a.owners, b.owners, entry, line),
		definite:  mergeInit(a.definite, b.definite, false),
		possible:  mergeInit(a.possible, b.possible, true),
	}
}

// Combine adjacent paths in balanced rounds, so one changed slot per
// arm never causes a growing prefix to be rescanned for every later arm.
func (f *flowCheck) meet(at lexer.Position, paths []flowPath) flowPath {
	if len(paths) == 0 {
		return flowPath{}
	}
	for len(paths) > 1 {
		for i := 0; i < len(paths); i += 2 {
			a := paths[i]
			if i+1 < len(paths) {
				a = f.join(a, paths[i+1], nil, 0)
			}
			paths[i/2] = a
		}
		paths = paths[:(len(paths)+1)/2]
	}
	end := paths[0]
	end.owners = f.settle(end.owners, at)
	return end
}

func (f *flowCheck) block(block *ast.Block, path flowPath, loop *flowLoop) flowPath {
	mark, pins := f.top, len(f.pins)
	if block == f.fn.Body {
		for i := range f.fn.Params {
			p := &f.fn.Params[i]
			if p.Mode.Kind == "move" {
				f.owner(&path, &p.Name)
			}
		}
	}
	if arm := f.arms[block]; arm.payload.owns() {
		f.owner(&path, arm.name)
	}
	// A header (including each else if) ends before its block, even if empty.
	f.checkBorrows()
	for _, stmt := range block.Stmts {
		path = f.statement(stmt, path, loop)
		f.checkBorrows()
	}
	path = f.leave(path, mark, block.Close)
	f.top = mark
	for _, id := range f.pins[pins:] {
		delete(f.pinned, id)
	}
	f.pins = f.pins[:pins]
	return path
}

func (f *flowCheck) statement(stmt ast.Stmt, path flowPath, loop *flowLoop) flowPath {
	// The frame cost and loop placement checks apply throughout the source.
	if !path.reachable {
		f.error(stmt.Position(), "E5006", "unreachable statement")
	}
	switch n := stmt.(type) {
	case *ast.Match:
		f.expr(n.Value, &path, true, true)
		ends := make([]flowPath, 0, len(n.Arms))
		for _, arm := range n.Arms {
			if payload := f.arms[arm.Body].payload; payload != nil {
				f.addStorage(payload)
			}
			ends = append(ends, f.block(arm.Body, path, loop))
		}
		return f.meet(n.Position(), ends)
	case *ast.Defer:
		f.hasDefer = true
		f.deferring = true
		f.arguments(n.Call, &path)
		f.deferring = false
	case *ast.Binding:
		b := f.bindings[n]
		f.addStorage(b.typ)
		if loop != nil {
			f.localDepth[b.id] = loop.depth
		}
		if n.Value != nil {
			f.expr(n.Value, &path, true, true)
			if path.reachable {
				path.definite = path.definite.add(b.id, f.setDepth)
				if b.typ.owns() {
					f.owner(&path, &n.Name)
				}
			}
		}
	case *ast.Assign:
		path = f.assign(n, path, loop)
	case *ast.CallStmt:
		// A statement call has no result and adds only its arguments.
		f.arguments(n.Call, &path)
	case *ast.If:
		type branchEnd struct {
			at    lexer.Position
			then  flowPath
			entry *owners
		}
		var ends []branchEnd
		for branch := n; branch != nil; branch = branch.ElseIf {
			f.expr(branch.Cond, &path, true, true)
			ends = append(ends, branchEnd{branch.Position(), f.block(branch.Then, path, loop), path.owners})
			if branch.Else != nil {
				path = f.block(branch.Else, path, loop)
			}
		}
		for i := len(ends) - 1; i >= 0; i-- {
			path = f.join(ends[i].then, path, ends[i].entry, ends[i].at.Line)
			path.owners = f.settle(path.owners, ends[i].at)
		}
		return path
	case *ast.For:
		mark := len(f.rowReads)
		if n.Start != nil {
			f.addStorage(f.counters[n])
			f.expr(n.Start, &path, true, true)
			f.rangeEnd = true
			f.expr(n.End, &path, true, true)
			f.rangeEnd = false
			for _, key := range f.rowReads[mark:] {
				if f.held == nil {
					f.held = make(map[placeStep]int)
				}
				f.held[key]++
			}
		}
		inner := flowLoop{depth: 1, mark: f.top, backs: []flowPath{path}}
		entry := path.owners
		if n.Cond != nil {
			f.expr(n.Cond, &path, true, true)
		}
		if n.Start != nil || n.Cond != nil {
			inner.breaks = append(inner.breaks, path)
		}
		if loop != nil {
			inner.depth += loop.depth
		}
		// Later iterations can only improve initialization of outer locals.
		// Outer lets assigned in a loop already violate 8.4, and every inner
		// declaration starts fresh. The first iteration covers all checks.
		back := f.block(n.Body, path, &inner)
		inner.backs = append(inner.backs, back)
		for _, key := range f.rowReads[mark:] {
			f.held[key]--
		}
		f.rowReads = f.rowReads[:mark]
		head := f.meet(n.Position(), inner.backs)
		end := f.meet(n.Position(), inner.breaks)
		end.owners = loopExit(entry, head.owners, end.owners)
		return end
	case *ast.Jump:
		switch n.Keyword {
		case "return":
			if n.Value != nil {
				f.expr(n.Value, &path, true, true)
			}
			f.leave(path, 0, n.Position())
		case "break", "continue":
			if loop == nil {
				f.error(n.Position(), "E5007", string(n.Keyword)+" outside a loop")
			} else if path.reachable {
				path = f.leave(path, loop.mark, n.Position())
				if n.Keyword == "break" {
					loop.breaks = append(loop.breaks, path)
				} else {
					loop.backs = append(loop.backs, path)
				}
			}
		default:
			panic("unexpected jump keyword")
		}
		return flowPath{}
	case *ast.Arena:
		// The room for alignment in the arena region follows from this (14.13).
		f.frameCost += 24
		f.expr(n.Capacity, &path, true, true)
		return f.block(n.Body, path, loop)
	default:
		panic("unexpected statement syntax")
	}
	return path
}

func (f *flowCheck) assign(n *ast.Assign, path flowPath, loop *flowLoop) flowPath {
	// The target itself adds no size. Its indices are value expressions.
	f.expr(n.Target, &path, false, n.Op.Kind != "=")
	f.expr(n.Value, &path, true, true)
	if !path.reachable {
		return path
	}
	binding := f.expressionInfo(n.Target).localBinding()
	// Writes through mut parameters, views and pools never initialize locals.
	if binding == nil || !f.bindings[binding].typ.valueOrUnknown() {
		return path
	}
	id := f.bindings[binding].id
	if _, simple := n.Target.(*ast.Name); !simple {
		if !path.definite.has(id, f.setDepth) {
			f.error(n.Position(), "E5004", "initialize the whole variable before assigning a field or element")
		}
		return path
	}
	if binding.Keyword == "let" {
		if path.possible.has(id, f.setDepth) || loop != nil && loop.depth > f.localDepth[id] {
			f.error(n.Position(), "E5002", "let may be assigned more than once")
		}
		path.possible = path.possible.add(id, f.setDepth)
	}
	path.definite = path.definite.add(id, f.setDepth)
	return path
}

func (f *flowCheck) expressionInfo(node ast.Expr) bodyExpression {
	info := *f.expression(ungroup(node))
	if info.typ == nil {
		panic("missing body type information for expression")
	}
	return info
}

func (f *flowCheck) arguments(call *ast.Call, path *flowPath) {
	b := f.Call(call).Builtin
	for _, arg := range call.Args {
		info := f.expressionInfo(arg.Value)
		if info.borrowed {
			f.frameCost += 16
		}
		if arg.Mut.Line != 0 {
			f.muts = append(f.muts, arg)
			isMap := info.typ.kind == mapKind
			if (info.typ.managed() || isMap) && !b.PreservesRows && f.held[f.rowsPath(arg.Value)] > 0 {
				help := ""
				if isMap {
					help = "Collect the keys in a list first, or end the loop with a number read before it."
				}
				f.errorWithHelp(arg.Mut, "E5011", "cannot change rows held by a range loop", help)
			}
		}
		count := !b.ReuseArgSlot && !(info.borrowed && info.place.IsPlace())
		f.expr(arg.Value, path, count, true)
	}
}

// count and read apply to the expression itself or, for a place, its base.
// An index is always a separate value expression, including on a target.
func (f *flowCheck) expr(node ast.Expr, path *flowPath, count, read bool) {
	var inline [8]ast.Expr
	stack := inline[:0]
	receiver := false
	for {
		node = ungroup(node)
		info := f.expressionInfo(node)
		isPlace := info.place.IsPlace()
		if isPlace && !receiver {
			f.places = append(f.places, node)
		}
		receiver = isPlace
		if count {
			f.addStorage(info.typ)
		}
		// exhaustiveness: omit *Group
		switch n := node.(type) {
		case *ast.Propagate:
			f.propagates = true
			f.expr(n.Value, path, true, true)
			f.leave(*path, 0, n.Question)
			if path.reachable {
				path.owners = path.owners.forgetLive()
			}
		case *ast.CaseValue:
			for _, arg := range n.Args {
				f.expr(arg, path, true, true)
			}
		case *ast.Name:
			if info.typ.owns() && isPlace {
				f.useOwner(path, n)
			}
			if b := info.localBinding(); read && path.reachable && b != nil &&
				!path.definite.has(f.bindings[b].id, f.setDepth) {
				f.error(n.Position(), "E5001", "possibly uninitialized read of "+n.Ref.Text)
			}
		case *ast.Literal:
		case *ast.Unary:
			if foldedLiteral(n) == nil {
				f.expr(n.Value, path, true, true)
			}
		case *ast.Binary:
			stack = append(stack, n.Right)
			node, count, read = n.Left, true, true
			continue
		case *ast.Call:
			f.arguments(n, path)
		case *ast.ArrayLiteral:
			for _, elem := range n.Elems {
				f.expr(elem, path, true, true)
			}
		case *ast.StructLiteral:
			if info.typ.poolStruct {
				f.shareAllocations(n)
			}
			for _, field := range n.Fields {
				f.expr(field.Value, path, true, true)
			}
		case *ast.Field:
			base := f.expressionInfo(n.Base)
			// A sequence length is not a place, so its receiver counts for 8.7.
			length := base.typ.indexable() && n.Name.Text == "len"
			if length && f.rangeEnd && base.place == RowsPlace {
				owner := ungroup(n.Base).(*ast.Field).Base
				f.rowReads = append(f.rowReads, f.rowsPath(owner))
				if field, ok := ungroup(owner).(*ast.Field); ok {
					f.rowReads = append(f.rowReads, f.rowsPath(field.Base))
				}
			}
			node, count, read = n.Base, count && !base.place.IsPlace(), read && !length
			continue
		case *ast.Index:
			stack = append(stack, n.Index)
			node, count = n.Base, count && !f.expressionInfo(n.Base).place.IsPlace()
			continue
		default:
			panic("unexpected expression syntax")
		}
		if len(stack) == 0 {
			return
		}
		i := len(stack) - 1
		node, count, read = stack[i], true, true
		receiver = false
		stack = stack[:i]
	}
}

// initSet is a persistent set keyed by binding ID. Branches share unchanged
// subtrees, so joins inspect changes without copying all in-scope bindings.
// IDs are unique within a function, including in sibling scopes.
type initSet struct {
	left, right *initSet
}

var initLeaf = &initSet{}

func (s *initSet) has(id, depth int) bool {
	for s != nil && depth > 0 {
		depth--
		if id&(1<<depth) == 0 {
			s = s.left
		} else {
			s = s.right
		}
	}
	return s != nil
}

func (s *initSet) add(id, depth int) *initSet {
	if depth == 0 {
		return initLeaf
	}
	var next initSet
	if s != nil {
		next = *s
	}
	depth--
	if id&(1<<depth) == 0 {
		next.left = next.left.add(id, depth)
	} else {
		next.right = next.right.add(id, depth)
	}
	if s != nil && next == *s {
		return s
	}
	return &next
}

func mergeInit(a, b *initSet, union bool) *initSet {
	if a == b {
		return a
	}
	if a == nil || b == nil {
		if !union {
			return nil
		}
		if a == nil {
			return b
		}
		return a
	}
	next := initSet{
		left:  mergeInit(a.left, b.left, union),
		right: mergeInit(a.right, b.right, union),
	}
	if next == *a {
		return a
	}
	if next == *b {
		return b
	}
	if next.left == nil && next.right == nil {
		return nil
	}
	return &next
}
