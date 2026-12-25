package check

import (
	"fmt"
	"slices"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type runtimeChecks uint8

const (
	overflowCheck runtimeChecks = 1 << iota
	zeroCheck
	shiftCheck
	conversionCheck
	boundsCheck
)

// The order is the stop-code order required by 12.10.
var listedChecks = [...]struct {
	mask runtimeChecks
	text string
}{
	{overflowCheck, "overflow check"},
	{zeroCheck, "zero check"},
	{shiftCheck, "shift check"},
	{conversionCheck, "conversion check"},
	{boundsCheck, "bounds check"},
}

// Notice is one line of successful check output, without the source path.
type Notice struct {
	lexer.Position
	Text string
}

// Notices uses the original tokens to report copies, checks and type layouts in source order.
func Notices(program *ast.Program, tokens []lexer.Token, includeChecks, includeLayout bool) ([]Notice, *Diagnostics) {
	c, diagnostic := analyzeAll(program)
	if diagnostic != nil {
		return nil, diagnostic
	}
	var layouts map[lexer.Position][]Notice
	if includeLayout {
		layouts = c.layoutNotices(program)
	}
	copies := make(map[lexer.Position]*checkedType)
	for at, typ := range c.declarationCopies {
		copies[at] = typ
	}
	var plans map[lexer.Position]runtimeChecks
	if includeChecks {
		plans = make(map[lexer.Position]runtimeChecks)
	}
	// A copy site has one notice, using the largest size across bodies (24.8).
	addCopies := func(body *Body) {
		for at, symbolic := range body.copies {
			typ := body.concrete(symbolic)
			if prev := copies[at]; prev == nil || prev.size < typ.size {
				copies[at] = typ
			}
		}
	}
	for _, body := range c.bodies {
		if len(body.fn.TypeParams) == 0 {
			addCopies(body)
		}
		if includeChecks {
			for at, checks := range body.checks {
				plans[at] |= checks
			}
		}
	}
	for _, use := range c.functionUses {
		addCopies(use.generic.body)
	}
	var notices []Notice
	for _, token := range tokens {
		at := token.Position
		notices = append(notices, layouts[at]...)
		if typ := copies[at]; typ != nil {
			notices = append(notices, Notice{at, fmt.Sprintf("copy of %d bytes", typ.size)})
		}
		if remaining := plans[at]; remaining != 0 {
			for _, check := range listedChecks {
				if remaining&check.mask != 0 {
					notices = append(notices, Notice{at, check.text})
				}
			}
		}
	}
	return notices, nil
}

// Rule 12.10. Plan checks while typing function bodies. Consumers read the
// body's plan after all pending list proofs are resolved.

func (c *checker) runtimeType(e ast.Expr) *checkedType {
	return c.body.expression(ungroup(e)).typ
}

func (c *checker) planExpression(e ast.Expr, result *expression) {
	if !result.known() {
		return
	}
	t := typeRange(result.typ.underlying())
	if t.typ == nil {
		if n, ok := e.(*ast.Call); ok && c.body.Call(n).Builtin.Op == builtin.PoolIndex {
			c.body.checks[n.Callee.Position] = boundsCheck
		}
		return
	}
	var r integerRange
	switch n := e.(type) {
	case *ast.Literal:
		value := c.body.expression(n).number
		r = integerRange{value, value, t.typ}
	case *ast.Name:
		r = c.nameRange(*result, t)
	case *ast.Field:
		if base := c.runtimeType(n.Base); n.Name.Text == "len" && base != nil && base.indexable() {
			r = t
			r.low = 0
			if base.array() && base.length >= 0 {
				r.low, r.high = uint64(base.length), uint64(base.length)
			}
		}
	case *ast.Unary:
		if foldedLiteral(n) != nil {
			value := c.body.expression(n).number
			r = integerRange{value, value, t.typ}
		} else if n.Op.Kind == "-" {
			r = c.planArithmetic(n.Op.Position, "neg", t, c.expressionRange(n.Value), integerRange{})
		}
	case *ast.Binary:
		switch n.Op.Kind {
		case "+", "-", "*", "/", "%", "<<", ">>", "&":
			r = c.planArithmetic(n.Op.Position, n.Op.Kind, t, c.expressionRange(n.Left), c.expressionRange(n.Right))
		}
	case *ast.Call:
		target := c.body.Call(n)
		switch {
		case target.Builtin.Op == builtin.Shift:
			b := c.expressionRange(n.Args[1].Value)
			c.body.checks[n.Callee.Position] = shiftChecks(t, b)
		case target.Builtin.Op == builtin.Select:
			a, b := c.expressionRange(n.Args[1].Value), c.expressionRange(n.Args[2].Value)
			if a.typ != nil && b.typ != nil {
				a, b = a.cut(t), b.cut(t)
				r = a
				if lessInteger(b.low, t.typ, a.low, t.typ) {
					r.low = b.low
				}
				if lessInteger(a.high, t.typ, b.high, t.typ) {
					r.high = b.high
				}
			}
		case target.Conversion.t != nil:
			arg := n.Args[0].Value
			a := c.expressionRange(arg)
			r = a.cut(t)
			from := c.runtimeType(arg)
			var checks runtimeChecks
			if result.typ.integer() && from != nil &&
				(from.kind == floatKind || from.integer() && !a.within(t)) {
				checks = conversionCheck
			}
			c.body.checks[n.Callee.Position] = checks
		}
	case *ast.Group, *ast.Index, *ast.ArrayLiteral, *ast.StructLiteral, *ast.CaseValue, *ast.Propagate:
	default:
		panic("unexpected expression syntax")
	}
	c.ranges[e.ExprID()-c.body.fn.ExprStart] = r
}

// integerConversionLimits reports the guards needed when source and target
// types alone do not guarantee a conversion. Both guards share a stop code.
func integerConversionLimits(to, from *checkedType) (low, high bool) {
	if !to.integer() || !from.integer() {
		return false, false
	}
	target, source := typeRange(to), typeRange(from)
	low = lessInteger(source.low, from, target.low, to)
	high = lessInteger(target.high, to, source.high, from)
	return low, high
}

func (c *checker) planAssignment(n *ast.Assign, left expression) {
	if !left.known() || n.Op.Kind == "=" {
		return
	}
	if left.typ.lanes() {
		c.columnLoop.countValues(3)
	}
	if !c.wideIndex(n.Target) {
		c.columnLoop.countValues(1)
	}
	// The old value of an assignment target always has its type range.
	t := typeRange(left.typ.underlying())
	if t.typ != nil {
		switch op := n.BinaryOp().Kind; op {
		case "+", "-", "*", "/", "%", "<<", ">>":
			c.planArithmetic(n.Op.Position, op, t, t, c.expressionRange(n.Value))
		}
	}
}

func shiftChecks(t, b integerRange) runtimeChecks {
	if b.typ == nil || b.high >= uint64(t.typ.bits) {
		return shiftCheck
	}
	return 0
}

func (c *checker) planArithmetic(at lexer.Position, op lexer.Kind, t, a, b integerRange) integerRange {
	var checks runtimeChecks
	switch op {
	case "+", "-", "*", "neg":
		checks = overflowCheck
	case "/", "%":
		if !b.excludesZero() {
			checks |= zeroCheck
		}
		if !t.typ.unsigned && (a.typ == nil || a.low == t.low) && b.containsMinusOne() {
			checks |= overflowCheck
		}
	case "<<", ">>":
		checks = shiftChecks(t, b)
		if op == "<<" {
			if checks == 0 && b.nonnegative() {
				if _, fits := c.rangeMath.arithmeticRange(op, t, a, b); fits {
					c.body.checks[at] = 0
					return t
				}
			}
			c.body.checks[at] = checks | overflowCheck
			return t // 30.1 gives left shift the type range.
		}
	case "&":
	default:
		panic("unexpected checked operator")
	}
	r, fits := c.rangeMath.arithmeticRange(op, t, a, b)
	if fits && (op == "+" || op == "-" || op == "*" || op == "neg") {
		checks = 0
	}
	if op != "&" {
		c.body.checks[at] = checks
	}
	return r
}

type rangeProof struct {
	counter     integerRange
	nonnegative bool
	arrayEnd    uint64
	view        *local
	mutUses     int
	listIndices []lexer.Position
}

// Capture the bounds before introducing the counter. Each index consults
// the facts of its own counter, including inside nested loops.
func (c *checker) declareRangeCounter(loop *ast.For, t *checkedType) *rangeProof {
	var proof *rangeProof
	if t.integer() {
		a, b := c.expressionRange(loop.Start), c.expressionRange(loop.End)
		counter := typeRange(t)
		if lessInteger(a.low, t, b.high, t) {
			counter.low, counter.high = a.low, b.high-1
		}
		proof = &rangeProof{counter: counter, nonnegative: a.nonnegative(), arrayEnd: b.high}
		if proof.nonnegative {
			if negative(b.high, t) {
				proof.arrayEnd = 0
			}
			if end, ok := ungroup(loop.End).(*ast.Field); ok && end.Name.Text == "len" {
				if name, ok := ungroup(end.Base).(*ast.Name); ok {
					decl, global := c.body.Name(name)
					if view := c.locals[decl.Text]; global == nil && view != nil && view.name.Position == decl.Position {
						proof.view, proof.mutUses = view, view.mutUses
					}
				}
			}
		}
	}
	mark := len(c.localNames)
	c.declareLocal(&loop.Counter, t, nil)
	if len(c.localNames) > mark {
		c.locals[loop.Counter.Text].rangeProof = proof
	}
	return proof
}

// fixedIndexLength identifies the fixed-size sequences of 30.2 item 6.
func fixedIndexLength(t *checkedType) int64 {
	if t.array() || t.lanes() {
		return t.length
	}
	return -1
}

func (c *checker) planIndex(n *ast.Index, base, index expression) {
	c.recordColumnIndex(n, base, index)
	t := base.typ
	length := fixedIndexLength(t)
	var proof *rangeProof
	if _, named := ungroup(n.Index).(*ast.Name); named && index.local != nil {
		proof = index.local.rangeProof
	}
	if length > 0 {
		r := c.expressionRange(n.Index)
		if r.nonnegative() && r.high < uint64(length) ||
			proof != nil && proof.nonnegative && proof.arrayEnd <= uint64(length) {
			c.body.checks[n.Open] = 0
			return
		}
	}
	if _, named := ungroup(n.Base).(*ast.Name); named && proof != nil &&
		proof.view != nil && proof.view == base.local {
		if t.kind == sliceKind || t.kind == stringKind {
			c.body.checks[n.Open] = 0
			return
		}
		if t.kind == listKind {
			// Resolve after typing the whole loop, including nested
			// statements and deferred calls.
			proof.listIndices = append(proof.listIndices, n.Open)
		}
	}
	c.body.checks[n.Open] = boundsCheck
}

func (c *checker) finishRange(proof *rangeProof) {
	if proof != nil && proof.view != nil && proof.view.mutUses == proof.mutUses {
		for _, at := range proof.listIndices {
			c.body.checks[at] = 0
		}
	}
}

// ColumnLoop is the rule 21.9 plan. Indices identifies the accesses
// covered by the range guard. Body.Checks supplies the checked copy.
type ColumnLoop struct {
	Slices  []*ast.Name
	Indices map[lexer.Position]bool
	Pragma  bool
}

func (b *Body) ColumnLoop(loop *ast.For) ColumnLoop { return b.columnLoops[loop] }

type columnRange struct {
	loop    *ast.For
	calls   int // Length of Body.calls before the loop body.
	values  int // Counted parts of the loop body other than calls.
	nested  bool
	slices  []*ast.Name
	seen    map[*local]bool
	indices []*ast.Index
}

func (r *columnRange) countValues(n int) {
	if r != nil {
		r.values += n
	}
}

// wideIndex reports whether the place has an index of 64 bits.
func (c *checker) wideIndex(e ast.Expr) bool {
	for {
		if index, ok := e.(*ast.Index); ok {
			if t := c.runtimeType(index.Index).underlying(); t.integer() && t.bits == 64 {
				return true
			}
			e = index.Base
		} else if field, ok := e.(*ast.Field); ok {
			e = field.Base
		} else if group, ok := e.(*ast.Group); ok {
			e = group.Value
		} else {
			return false
		}
	}
}

func (c *checker) recordColumnIndex(n *ast.Index, base, index expression) {
	r := c.columnLoop
	if r == nil || r.nested || base.typ.kind != sliceKind || !base.typ.columns ||
		base.local == nil || !base.local.name.Position.Before(r.loop.Position()) ||
		index.local == nil || index.local.name != &r.loop.Counter {
		return
	}
	name, named := ungroup(n.Base).(*ast.Name)
	_, counter := ungroup(n.Index).(*ast.Name)
	if !named || !counter {
		return
	}
	// A column slice cannot be assigned as a whole (21.4).
	if !r.seen[base.local] {
		if r.seen == nil {
			r.seen = make(map[*local]bool)
		}
		r.seen[base.local] = true
		r.slices = append(r.slices, name)
	}
	r.indices = append(r.indices, n)
}

// Without optimization each copy of a body has its own storage for temporary
// values, while the cost of 11.3 counts the source once. Most parts of a body
// stay below the limit of 11.8 even in two copies. Checked conversions from a
// float to an integer, nested selects of one-byte values and the negation of an
// i8 do not if there are many, and are not counted yet (#913). Column fields
// and small whole elements are transferred without calls. Larger whole elements
// contribute more to the cost of 11.3, leaving room for helper arguments. Loops
// emitted twice share this budget. Their extra storage must leave room in the
// fixed 4 × 256 byte allowance for the rest of the function, including
// dedicated call slots. A user or external call counts once plus once per
// parameter, and a swizzle counts once. A compound assignment counts three
// times for a lanes or mask value and once more if its target has no 64-bit
// index. A 64-bit index contributes more to the frame cost of 11.3. Loops that
// fit are selected in source order.
const maxColumnLoopValues = 16

func (c *checker) finishColumnRange(r *columnRange) {
	if r == nil || r.nested || !slices.ContainsFunc(r.indices, func(n *ast.Index) bool {
		return c.body.checks[n.Open]&boundsCheck != 0
	}) {
		return
	}
	values := c.body.columnValues + r.values
	for _, call := range c.body.calls[r.calls:] {
		if fn, ok := call.Decl.(*ast.Function); ok {
			values += 1 + len(fn.Params)
		} else if ext, ok := call.Decl.(*ast.Extern); ok {
			values += 1 + len(ext.Params)
		}
	}
	if values > maxColumnLoopValues {
		return
	}
	c.body.columnValues = values
	plan := ColumnLoop{Slices: r.slices, Indices: make(map[lexer.Position]bool, len(r.indices))}
	for _, n := range r.indices {
		plan.Indices[n.Open] = true
	}
	if len(plan.Slices) == 1 && c.plainColumnType(c.runtimeType(plan.Slices[0]).elem) {
		slice, _ := c.body.Name(plan.Slices[0])
		plan.Pragma = c.independentBlock(r.loop.Body, r.loop, slice, plan.Indices)
	}
	if c.body.columnLoops == nil {
		c.body.columnLoops = make(map[*ast.For]ColumnLoop)
	}
	c.body.columnLoops[r.loop] = plan
}

func (c *checker) plainColumnType(t *checkedType) bool {
	if t == nil || t.open {
		return false
	}
	switch t.kind {
	case integerKind, floatKind, boolKind:
		return true
	case distinctKind:
		return c.plainColumnType(t.base)
	case structKind:
		if t.vectorWidth != 0 {
			return true
		}
		if plain, visited := c.plainColumns[t]; visited {
			return plain
		}
		if c.plainColumns == nil {
			c.plainColumns = make(map[*checkedType]bool)
		}
		// A rejected recursive record may still reach body checking.
		c.plainColumns[t] = false
		for i := range c.fields[t.record] {
			if !c.plainColumnType(c.fieldType(t, i)) {
				return false
			}
		}
		c.plainColumns[t] = true
		return true
	case unknownKind, arrayKind, stringKind, sliceKind, listKind, mapKind, poolKind, handleKind, arenaKind, unionKind, resourceKind, optionKind, resultKind, parameterKind, laneKind:
		return false
	default:
		panic("unexpected column element type")
	}
}

func (c *checker) independentBlock(block *ast.Block, loop *ast.For, slice lexer.Token, indices map[lexer.Position]bool) bool {
	read := func(e ast.Expr) bool { return c.independentExpression(e, loop, slice, indices, false) }
	for _, stmt := range block.Stmts {
		switch n := stmt.(type) {
		case *ast.Binding:
			if n.Value != nil && !read(n.Value) {
				return false
			}
		case *ast.Assign:
			if c.body.checks[n.Op.Position] != 0 ||
				!c.independentExpression(n.Target, loop, slice, indices, true) || !read(n.Value) {
				return false
			}
		case *ast.If:
			for branch := n; branch != nil; branch = branch.ElseIf {
				if !read(branch.Cond) || !c.independentBlock(branch.Then, loop, slice, indices) ||
					branch.Else != nil && !c.independentBlock(branch.Else, loop, slice, indices) {
					return false
				}
			}
		case *ast.CallStmt, *ast.For, *ast.Arena, *ast.Match, *ast.Defer, *ast.Jump:
			return false
		default:
			panic("unexpected statement syntax")
		}
	}
	return true
}

func (c *checker) independentExpression(e ast.Expr, loop *ast.For, slice lexer.Token, indices map[lexer.Position]bool, write bool) bool {
	type operand struct {
		expr  ast.Expr
		write bool
	}
	var inline [8]operand
	pending := append(inline[:0], operand{e, write})
	for len(pending) != 0 {
		last := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		e, write := last.expr, last.write
		switch n := e.(type) {
		case *ast.Name:
			name, global := c.body.Name(n)
			t := c.runtimeType(n)
			if n.Move.Line != 0 || name.Text == "" || t == nil {
				return false
			}
			if global == nil && loop.Position().Before(name.Position) {
				continue
			}
			if write || !(t.numeric() || t.kind == boolKind || global == nil && t.vectorWidth != 0) {
				return false
			}
			if local := c.locals[name.Text]; global == nil && local != nil && local.indirect {
				return false
			}
		case *ast.Field:
			if !write && n.Name.Text == "len" {
				if base, ok := ungroup(n.Base).(*ast.Name); ok {
					if name, _ := c.body.Name(base); name.Position == slice.Position {
						continue
					}
				}
			}
			pending = append(pending, operand{n.Base, write})
		case *ast.Index:
			if indices[n.Open] {
				continue
			}
			if c.body.checks[n.Open] != 0 {
				return false
			}
			pending = append(pending, operand{n.Base, write}, operand{n.Index, false})
		case *ast.Group:
			pending = append(pending, operand{n.Value, write})
		case *ast.Unary:
			if c.body.checks[n.Op.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Value, false})
		case *ast.Binary:
			if c.body.checks[n.Op.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Right, false}, operand{n.Left, false})
		case *ast.Call:
			if len(n.Args) != 1 || c.body.Call(n).Conversion.t == nil || c.body.checks[n.Callee.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Args[0].Value, false})
		case *ast.Literal:
			if n.Token.Kind == lexer.String {
				return false
			}
		case *ast.StructLiteral:
			for _, field := range n.Fields {
				pending = append(pending, operand{field.Value, false})
			}
		case *ast.ArrayLiteral, *ast.CaseValue, *ast.Propagate:
			return false
		default:
			panic("unexpected expression syntax")
		}
	}
	return true
}
