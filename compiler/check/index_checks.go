package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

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
