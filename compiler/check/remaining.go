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

// The negative flag distinguishes negative integers from large u64 values.
// Negative values carry their two's-complement bits.
func (c *checker) knownNumber(e ast.Expr) (bits uint64, negative, known bool) {
	e = ungroup(e)
	info := c.body.expression(e)
	if !info.typ.underlying().integer() {
		return 0, false, false
	}
	switch n := e.(type) {
	case *ast.Name:
		if _, decl := c.body.Name(n); decl != nil && info.typ.integer() {
			if v := c.globals[decl].value; v != nil {
				return Constant{v}.IntegerBits(), v.integer.Sign() < 0, true
			}
		}
	case *ast.Unary:
		if foldedLiteral(n) != nil {
			return info.number, int64(info.number) < 0, true
		}
	case *ast.Literal:
		return info.number, false, true
	case *ast.Group, *ast.Binary, *ast.Call, *ast.Field, *ast.Index, *ast.ArrayLiteral, *ast.StructLiteral, *ast.CaseValue, *ast.Propagate:
		return 0, false, false
	default:
		panic("unexpected expression syntax")
	}
	return 0, false, false
}

func (c *checker) planExpression(e ast.Expr, result *expression) {
	if !result.known() || result.typ == nil {
		return
	}
	t := result.typ
	switch n := e.(type) {
	case *ast.Unary:
		if n.Op.Kind == "-" && foldedLiteral(n) == nil {
			c.planArithmetic(n.Op.Position, n.Op.Kind, t, nil)
		}
	case *ast.Binary:
		c.planArithmetic(n.Op.Position, n.Op.Kind, t, n.Right)
	case *ast.Call:
		target := c.body.Call(n)
		op := target.Builtin.Op
		switch {
		case op == builtin.Shift && len(n.Args) == 2:
			c.planArithmetic(n.Callee.Position, "wrapping_shl", t, n.Args[1].Value)
		case op == builtin.PoolIndex:
			c.body.checks[n.Callee.Position] = boundsCheck
		case t.integer() && t == target.Conversion.t && len(n.Args) == 1:
			from := c.runtimeType(n.Args[0].Value)
			low, high := integerConversionLimits(t, from)
			var checks runtimeChecks
			if from != nil && (from.kind == floatKind || low || high) {
				checks = conversionCheck
			}
			c.body.checks[n.Callee.Position] = checks
		}
	case *ast.Group, *ast.Literal, *ast.Name, *ast.Field, *ast.Index, *ast.ArrayLiteral, *ast.StructLiteral, *ast.CaseValue, *ast.Propagate:
	default:
		panic("unexpected expression syntax")
	}
}

// integerConversionLimits reports which ends of the source range extend
// beyond the target range. The two tests share the same stop code.
func integerConversionLimits(to, from *checkedType) (low, high bool) {
	if !to.integer() || !from.integer() {
		return false, false
	}
	low = !from.unsigned && (to.unsigned || from.bits > to.bits)
	high = from.bits-boolNumber(!from.unsigned) > to.bits-boolNumber(!to.unsigned)
	return low, high
}

// Assignments do not change range bounds. Compound assignments use the
// same arithmetic checks as the corresponding binary expressions.
func (c *checker) planAssignment(n *ast.Assign, left expression) {
	if left.known() && n.Op.Kind != "=" {
		if !c.wideIndex(n.Target) {
			c.columnLoop.countValue()
		}
		c.planArithmetic(n.Op.Position, n.BinaryOp().Kind, left.typ, n.Value)
	}
}

func (c *checker) planArithmetic(at lexer.Position, op lexer.Kind, t *checkedType, rhs ast.Expr) {
	t = t.underlying()
	if !t.integer() {
		return
	}
	var checks runtimeChecks
	switch op {
	case "+", "-", "*":
		checks = overflowCheck
	case "/", "%":
		bits, negative, known := c.knownNumber(rhs)
		if !known || bits == 0 {
			checks |= zeroCheck
		}
		if !t.unsigned && (!known || negative && bits == ^uint64(0)) {
			checks |= overflowCheck
		}
	case "<<", ">>", "wrapping_shl":
		bits, negative, known := c.knownNumber(rhs)
		if !known || negative || bits >= uint64(t.bits) {
			checks |= shiftCheck
		}
		if op == "<<" {
			checks |= overflowCheck
		}
	default:
		return
	}
	c.body.checks[at] = checks
}

type rangeProof struct {
	arrayEnd    uint64
	view        *local
	mutUses     int
	listIndices []lexer.Position
}

// Capture the bounds before introducing the counter. Each index can then
// consult its own counter even inside another loop.
func (c *checker) declareRangeCounter(loop *ast.For, t *checkedType) *rangeProof {
	var proof *rangeProof
	if t != unknown {
		proof = c.rangeBounds(loop)
	}
	mark := len(c.localNames)
	c.declareLocal(&loop.Counter, t, nil)
	if counter := c.locals[loop.Counter.Text]; counter != nil && len(c.localNames) > mark {
		counter.rangeProof = proof
	}
	return proof
}

func (c *checker) rangeBounds(loop *ast.For) *rangeProof {
	if _, negative, known := c.knownNumber(loop.Start); !known || negative {
		return nil
	}
	if end, negative, known := c.knownNumber(loop.End); known {
		if negative {
			end = 0
		}
		return &rangeProof{arrayEnd: end}
	}
	if end, ok := ungroup(loop.End).(*ast.Field); ok && end.Name.Text == "len" {
		t := c.runtimeType(end.Base)
		if t == nil {
			return nil
		}
		if t.array() && t.length >= 0 {
			return &rangeProof{arrayEnd: uint64(t.length)}
		}
		if name, ok := ungroup(end.Base).(*ast.Name); ok && t.view() {
			if view := c.locals[name.Ref.Unqualified()]; view != nil {
				return &rangeProof{view: view, mutUses: view.mutUses}
			}
		}
	}
	return nil
}

func (c *checker) planIndex(n *ast.Index, base, index expression) {
	c.recordColumnIndex(n, base, index)
	t := base.typ
	fixed := (t.array() || t.lanes()) && t.length > 0
	if fixed {
		if i, negative, known := c.knownNumber(n.Index); known && !negative && i < uint64(t.length) {
			c.body.checks[n.Open] = 0
			return
		}
	}
	if _, name := ungroup(n.Index).(*ast.Name); name && index.local != nil {
		if proof := index.local.rangeProof; proof != nil {
			if proof.view == nil && fixed && proof.arrayEnd <= uint64(t.length) {
				c.body.checks[n.Open] = 0
				return
			}
			if _, name := ungroup(n.Base).(*ast.Name); name && proof.view != nil && proof.view == base.local {
				if t.kind != listKind {
					c.body.checks[n.Open] = 0
					return
				}
				// A later statement, nested loop or defer can mutate the list.
				// Resolve these candidates after typing the whole loop body.
				proof.listIndices = append(proof.listIndices, n.Open)
			}
		}
	}
	c.body.checks[n.Open] = boundsCheck
}

// Only passing the list itself as mut invalidates a list length proof.
// Each enclosing range compares against its own snapshot of the count.
func recordMutArgument(place expression) {
	if place.local != nil && place.typ.kind == listKind {
		place.local.mutUses++
	}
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

func (r *columnRange) countValue() {
	if r != nil {
		r.values++
	}
}

// wideIndex reports whether the place has an index of 64 bits. Its cost pays for
// the temporary values of two compound assignments to the place.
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
// stay below the limit of 11.8 also in two copies. Calls, swizzles and compound
// assignments (but those of wideIndex) can be above it, so the loops of a
// function that are in the C twice have together at most this many of them,
// arguments included. The first loops in the source come first; others are
// written once.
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
