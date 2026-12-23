package check

import (
	"fmt"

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
			if view := c.locals[name.Token.Unqualified()]; view != nil {
				return &rangeProof{view: view, mutUses: view.mutUses}
			}
		}
	}
	return nil
}

func (c *checker) planIndex(n *ast.Index, base, index expression) {
	t := base.typ
	if t.array() && t.length > 0 {
		if i, negative, known := c.knownNumber(n.Index); known && !negative && i < uint64(t.length) {
			c.body.checks[n.Open] = 0
			return
		}
	}
	if _, name := ungroup(n.Index).(*ast.Name); name && index.local != nil {
		if proof := index.local.rangeProof; proof != nil {
			if proof.view == nil && t.array() && t.length > 0 && proof.arrayEnd <= uint64(t.length) {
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
