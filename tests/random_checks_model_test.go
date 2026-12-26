package tests

import (
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

// intRange is an inclusive arbitrary-precision integer range [lo, hi] (rule 30.1).
type intRange struct {
	lo, hi *big.Int
}

func (r intRange) contains(v *big.Int) bool {
	return r.lo.Cmp(v) <= 0 && v.Cmp(r.hi) <= 0
}

func (r intRange) within(outer intRange) bool {
	return r.lo.Cmp(outer.lo) >= 0 && r.hi.Cmp(outer.hi) <= 0
}

func baseIntType(t *interp.Type) (kind interp.TypeKind, bits int, signed bool, r intRange, ok bool) {
	if t == nil {
		return 0, 0, false, intRange{}, false
	}
	for t.Kind == interp.TyDistinct {
		t = t.Base
	}
	one := big.NewInt(1)
	switch t.Kind {
	case interp.TyI8:
		bits, signed = 8, true
	case interp.TyI16:
		bits, signed = 16, true
	case interp.TyI32:
		bits, signed = 32, true
	case interp.TyI64:
		bits, signed = 64, true
	case interp.TyU8:
		bits, signed = 8, false
	case interp.TyU16:
		bits, signed = 16, false
	case interp.TyU32:
		bits, signed = 32, false
	case interp.TyU64:
		bits, signed = 64, false
	default:
		return 0, 0, false, intRange{}, false
	}
	if signed {
		hi := new(big.Int).Sub(new(big.Int).Lsh(one, uint(bits-1)), one)
		lo := new(big.Int).Neg(new(big.Int).Lsh(one, uint(bits-1)))
		return t.Kind, bits, true, intRange{lo: lo, hi: hi}, true
	}
	hi := new(big.Int).Sub(new(big.Int).Lsh(one, uint(bits)), one)
	return t.Kind, bits, false, intRange{lo: big.NewInt(0), hi: hi}, true
}

func bigMin(xs ...*big.Int) *big.Int {
	m := xs[0]
	for _, x := range xs[1:] {
		if x.Cmp(m) < 0 {
			m = x
		}
	}
	return new(big.Int).Set(m)
}

func bigMax(xs ...*big.Int) *big.Int {
	m := xs[0]
	for _, x := range xs[1:] {
		if x.Cmp(m) > 0 {
			m = x
		}
	}
	return new(big.Int).Set(m)
}

func cutRange(r, tyRange intRange) intRange {
	if r.lo.Cmp(r.hi) > 0 {
		return tyRange
	}
	lo := bigMax(r.lo, tyRange.lo)
	hi := bigMin(r.hi, tyRange.hi)
	if lo.Cmp(hi) > 0 {
		return tyRange
	}
	return intRange{lo: lo, hi: hi}
}

func unwrapParen(e interp.Expr) interp.Expr {
	for {
		p, ok := e.(*interp.ParenExpr)
		if !ok {
			return e
		}
		e = p.Inner
	}
}

func parseIntLitBig(lit *interp.IntLitExpr) (*big.Int, error) {
	s := strings.ReplaceAll(lit.Text, "_", "")
	v, ok := new(big.Int).SetString(s, 0)
	if !ok {
		return nil, fmt.Errorf("bad integer literal %q", lit.Text)
	}
	if lit.Neg {
		v.Neg(v)
	}
	return v, nil
}

type predictedCheck struct {
	line int
	col  int
	code int // 0 for copy; 101, 102, 103, 104, 201 for checks (12.10)
	text string
}

type forLoopInfo struct {
	aRange       intRange
	bRange       intRange
	endLenVarID  int // > 0 when `for i in a..x.len` with x a slice/soa-slice/list/str
	endLenMutate bool
}

type varBinding struct {
	id   int
	rng  *intRange
	loop *forLoopInfo
}

type checksPredictor struct {
	fileName string
	prog     *interp.Program
	globals  map[string]*interp.LetDecl
	globVals map[string]*big.Int
	globDone map[string]bool
	scopes   []map[string]*varBinding
	nextID   int
	out      []predictedCheck
	err      error // the first node the model does not know
}

func predictChecksRaw(src, fileName string) ([]predictedCheck, error) {
	toks, err := interp.Lex([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("lex: %w", err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	if _, err := interp.Check(prog); err != nil {
		return nil, fmt.Errorf("check: %w", err)
	}
	p := &checksPredictor{
		fileName: fileName,
		prog:     prog,
		globals:  map[string]*interp.LetDecl{},
		globVals: map[string]*big.Int{},
		globDone: map[string]bool{},
	}
	for _, g := range prog.Globals {
		p.globals[g.Name] = g
	}
	// Global scope bindings for global constants.
	p.pushScope()
	for _, g := range prog.Globals {
		var r *intRange
		if _, _, _, _, ok := baseIntType(g.ResolvedType); ok {
			v, ok := p.evalGlobalInt(g.Name)
			if !ok {
				return nil, fmt.Errorf("predictChecks cannot evaluate the constant %s", g.Name)
			}
			r = &intRange{lo: v, hi: v}
		}
		p.bind(g.Name, r, nil)
		// 12.7: copies in global constants are listed; checks in constant contexts are not (12.10).
		p.scanConstCopies(g.Init)
	}
	for _, fn := range prog.Funcs {
		if len(fn.TypeParams) > 0 {
			return nil, fmt.Errorf("predictChecks does not support generic function %s (rule 24.8)", fn.Name)
		}
		p.pushScope()
		for _, param := range fn.Params {
			p.bind(param.Name, nil, nil)
		}
		p.walkBlock(fn.Body)
		p.popScope()
	}
	p.popScope()
	if p.err != nil {
		return nil, p.err
	}

	slices.SortFunc(p.out, func(a, b predictedCheck) int {
		if a.line != b.line {
			return a.line - b.line
		}
		if a.col != b.col {
			return a.col - b.col
		}
		return a.code - b.code
	})
	return p.out, nil
}

// predictChecks computes the exact `chidoli check --checks` lines for a
// single-file program without generic functions, from rules 12.7, 12.10,
// 30.1 and 30.2 alone.
func predictChecks(src, fileName string) ([]string, error) {
	raw, err := predictChecksRaw(src, fileName)
	if err != nil {
		return nil, err
	}
	lines := make([]string, len(raw))
	for i, c := range raw {
		lines[i] = fmt.Sprintf("%s:%d:%d: %s", fileName, c.line, c.col, c.text)
	}
	return lines, nil
}

func (p *checksPredictor) pushScope() {
	p.scopes = append(p.scopes, map[string]*varBinding{})
}

func (p *checksPredictor) popScope() {
	p.scopes = p.scopes[:len(p.scopes)-1]
}

func (p *checksPredictor) bind(name string, rng *intRange, loop *forLoopInfo) *varBinding {
	p.nextID++
	b := &varBinding{id: p.nextID, rng: rng, loop: loop}
	p.scopes[len(p.scopes)-1][name] = b
	return b
}

func (p *checksPredictor) lookup(name string) *varBinding {
	for i := len(p.scopes) - 1; i >= 0; i-- {
		if b, ok := p.scopes[i][name]; ok {
			return b
		}
	}
	return nil
}

func (p *checksPredictor) emit(pos interp.Pos, code int, text string) {
	p.out = append(p.out, predictedCheck{line: pos.Line, col: pos.Col, code: code, text: text})
}

func (p *checksPredictor) unknown(node any) {
	if p.err == nil {
		p.err = fmt.Errorf("predictChecks does not know %T", node)
	}
}

func (p *checksPredictor) scanConstCopies(e interp.Expr) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *interp.ParenExpr:
		p.scanConstCopies(x.Inner)
	case *interp.UnaryExpr:
		p.scanConstCopies(x.Operand)
	case *interp.BinaryExpr:
		p.scanConstCopies(x.Left)
		p.scanConstCopies(x.Right)
	case *interp.FieldExpr:
		p.scanConstCopies(x.Base)
	case *interp.IndexExpr:
		p.scanConstCopies(x.Base)
		p.scanConstCopies(x.Index)
	case *interp.CallExpr:
		if x.Kind == interp.CallCopy && x.Typ != nil {
			p.emit(x.NamePos, 0, fmt.Sprintf("copy of %d bytes", x.Typ.Size))
		}
		for _, a := range x.Args {
			p.scanConstCopies(a)
		}
	case *interp.StructLitExpr:
		for _, f := range x.Fields {
			p.scanConstCopies(f.Value)
		}
	case *interp.ArrayLitExpr:
		for _, el := range x.Elems {
			p.scanConstCopies(el)
		}
	case *interp.CaseValueExpr:
		for _, a := range x.Args {
			p.scanConstCopies(a)
		}
	case *interp.IntLitExpr, *interp.FloatLitExpr, *interp.BoolLitExpr, *interp.StringLitExpr, *interp.ByteLitExpr, *interp.IdentExpr:
	default:
		p.unknown(e)
	}
}

func (p *checksPredictor) evalGlobalInt(name string) (*big.Int, bool) {
	if p.globDone[name] {
		v, ok := p.globVals[name]
		return v, ok
	}
	p.globDone[name] = true
	g, ok := p.globals[name]
	if !ok || g.Init == nil {
		return nil, false
	}
	v, ok := p.evalConstInt(g.Init)
	if ok {
		p.globVals[name] = v
	}
	return v, ok
}

func (p *checksPredictor) evalConstInt(e interp.Expr) (*big.Int, bool) {
	switch x := e.(type) {
	case *interp.ParenExpr:
		return p.evalConstInt(x.Inner)
	case *interp.IntLitExpr:
		v, err := parseIntLitBig(x)
		return v, err == nil
	case *interp.ByteLitExpr:
		return big.NewInt(int64(x.Val)), true
	case *interp.IdentExpr:
		if x.IsGlobal {
			return p.evalGlobalInt(x.Name)
		}
		return nil, false
	case *interp.FieldExpr:
		if x.IsLen && x.Base != nil && x.Base.GetType() != nil {
			bt := x.Base.GetType()
			if bt.Kind == interp.TyArray || bt.Kind == interp.TySoaArray {
				return big.NewInt(bt.Len), true
			}
		}
		return nil, false
	case *interp.UnaryExpr:
		v, ok := p.evalConstInt(x.Operand)
		if !ok {
			return nil, false
		}
		if x.Op == interp.TokMinus {
			return new(big.Int).Neg(v), true
		}
		if _, _, signed, r, ok := baseIntType(x.GetType()); ok && x.Op == interp.TokTilde {
			if signed {
				return new(big.Int).Not(v), true
			}
			return new(big.Int).Sub(r.hi, v), true
		}
		return nil, false
	case *interp.BinaryExpr:
		l, ok1 := p.evalConstInt(x.Left)
		r, ok2 := p.evalConstInt(x.Right)
		if !ok1 || !ok2 {
			return nil, false
		}
		switch x.Op {
		case interp.TokPlus:
			return new(big.Int).Add(l, r), true
		case interp.TokMinus:
			return new(big.Int).Sub(l, r), true
		case interp.TokStar:
			return new(big.Int).Mul(l, r), true
		case interp.TokSlash:
			if r.Sign() == 0 {
				return nil, false
			}
			return new(big.Int).Quo(l, r), true
		case interp.TokPercent:
			if r.Sign() == 0 {
				return nil, false
			}
			return new(big.Int).Rem(l, r), true
		case interp.TokAmp:
			return new(big.Int).And(l, r), true
		case interp.TokPipe:
			return new(big.Int).Or(l, r), true
		case interp.TokCaret:
			return new(big.Int).Xor(l, r), true
		case interp.TokShl:
			return new(big.Int).Lsh(l, uint(r.Uint64())), true
		case interp.TokShr:
			return new(big.Int).Rsh(l, uint(r.Uint64())), true
		}
		return nil, false
	case *interp.CallExpr:
		if x.Kind == interp.CallConv && len(x.Args) == 1 {
			if _, _, _, dstRange, ok := baseIntType(x.GetType()); ok {
				arg := x.Args[0]
				if _, _, _, _, ok := baseIntType(arg.GetType()); ok {
					v, ok := p.evalConstInt(arg)
					if !ok || !dstRange.contains(v) {
						return nil, false
					}
					return v, true
				}
				if _, ok := baseFloatKind(arg.GetType()); ok {
					f, ok := p.evalConstFloat(arg)
					if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
						return nil, false
					}
					v, _ := new(big.Float).SetFloat64(math.Trunc(f)).Int(nil)
					if !dstRange.contains(v) {
						return nil, false
					}
					return v, true
				}
			}
			return nil, false
		}
		if x.Kind == interp.CallZeroed {
			return new(big.Int), true
		}
		return nil, false
	}
	return nil, false
}

func baseFloatKind(t *interp.Type) (interp.TypeKind, bool) {
	if t == nil {
		return 0, false
	}
	if t.Kind == interp.TyDistinct {
		t = t.Base
	}
	if t != nil && (t.Kind == interp.TyF32 || t.Kind == interp.TyF64) {
		return t.Kind, true
	}
	return 0, false
}

// evalConstFloat gives false for what it does not know, such as operators with
// two operands (6.9): the caller then fails, it never predicts a wrong list.
func (p *checksPredictor) evalConstFloat(e interp.Expr) (float64, bool) {
	switch x := e.(type) {
	case *interp.ParenExpr:
		return p.evalConstFloat(x.Inner)
	case *interp.FloatLitExpr:
		kind, ok := baseFloatKind(x.GetType())
		if !ok {
			return 0, false
		}
		bitSize := 64
		if kind == interp.TyF32 {
			bitSize = 32
		}
		f, err := strconv.ParseFloat(strings.ReplaceAll(x.Text, "_", ""), bitSize)
		if err != nil {
			return 0, false
		}
		if x.Neg {
			f = -f
		}
		if kind == interp.TyF32 {
			return float64(float32(f)), true
		}
		return f, true
	case *interp.IdentExpr:
		if x.IsGlobal {
			if g, ok := p.globals[x.Name]; ok && g.Init != nil {
				return p.evalConstFloat(g.Init)
			}
		}
		return 0, false
	case *interp.UnaryExpr:
		if x.Op != interp.TokMinus {
			return 0, false
		}
		f, ok := p.evalConstFloat(x.Operand)
		if !ok {
			return 0, false
		}
		if kind, ok := baseFloatKind(x.GetType()); ok && kind == interp.TyF32 {
			return float64(-float32(f)), true
		}
		return -f, true
	case *interp.CallExpr:
		if x.Kind == interp.CallZeroed {
			return 0, true
		}
		if x.Kind == interp.CallConv && len(x.Args) == 1 {
			dstKind, ok := baseFloatKind(x.GetType())
			if !ok {
				return 0, false
			}
			arg := x.Args[0]
			if _, _, _, _, ok := baseIntType(arg.GetType()); ok {
				v, ok := p.evalConstInt(arg)
				if !ok {
					return 0, false
				}
				if dstKind == interp.TyF32 {
					f32, _ := new(big.Float).SetInt(v).Float32()
					return float64(f32), true
				}
				f64, _ := new(big.Float).SetInt(v).Float64()
				return f64, true
			}
			if _, ok := baseFloatKind(arg.GetType()); ok {
				f, ok := p.evalConstFloat(arg)
				if !ok {
					return 0, false
				}
				if dstKind == interp.TyF32 {
					return float64(float32(f)), true
				}
				return f, true
			}
		}
		return 0, false
	}
	return 0, false
}

func (p *checksPredictor) walkBlock(b *interp.Block) {
	if b == nil {
		return
	}
	p.pushScope()
	for _, s := range b.Stmts {
		p.walkStmt(s)
	}
	p.popScope()
}

func (p *checksPredictor) walkStmt(s interp.Stmt) {
	switch st := s.(type) {
	case *interp.Block:
		p.walkBlock(st)
	case *interp.LetDecl:
		var initRng *intRange
		if st.Init != nil {
			r, ok := p.walkExpr(st.Init)
			if !st.IsVar && ok {
				rr := r
				initRng = &rr
			}
		}
		p.bind(st.Name, initRng, nil)
	case *interp.AssignStmt:
		p.walkExpr(st.Target)
		rhsRng, rhsOK := p.walkExpr(st.Value)
		if st.Op != interp.TokEq {
			p.checkCompoundAssign(st, rhsRng, rhsOK)
		}
	case *interp.CallStmt:
		p.walkExpr(st.Call)
	case *interp.IfStmt:
		p.walkExpr(st.Cond)
		p.walkBlock(st.Then)
		if st.Else != nil {
			p.walkStmt(st.Else)
		}
	case *interp.ForRangeStmt:
		aRng, _ := p.walkExpr(st.Start)
		bRng, _ := p.walkExpr(st.End)
		_, _, _, tyRng, _ := baseIntType(st.IterType)
		one := big.NewInt(1)
		loopRng := cutRange(intRange{lo: aRng.lo, hi: new(big.Int).Sub(bRng.hi, one)}, tyRng)
		info := &forLoopInfo{aRange: aRng, bRange: bRng}
		if fe, ok := unwrapParen(st.End).(*interp.FieldExpr); ok && fe.IsLen {
			if id, ok := unwrapParen(fe.Base).(*interp.IdentExpr); ok {
				if bt := id.GetType(); bt != nil && (bt.Kind == interp.TySlice || bt.Kind == interp.TySoaSlice || bt.Kind == interp.TyList || bt.Kind == interp.TyStr) {
					if xb := p.lookup(id.Name); xb != nil {
						info.endLenVarID = xb.id
						if bt.Kind == interp.TyList {
							info.endLenMutate = p.blockHasMutArg(st.Body, id.Name, xb.id)
						}
					}
				}
			}
		}
		p.pushScope()
		p.bind(st.VarName, &loopRng, info)
		if st.Body != nil {
			for _, bs := range st.Body.Stmts {
				p.walkStmt(bs)
			}
		}
		p.popScope()
	case *interp.ForCondStmt:
		if st.Cond != nil {
			p.walkExpr(st.Cond)
		}
		p.walkBlock(st.Body)
	case *interp.ArenaStmt:
		p.walkExpr(st.Capacity)
		p.pushScope()
		p.bind(st.Name, nil, nil)
		if st.Body != nil {
			for _, bs := range st.Body.Stmts {
				p.walkStmt(bs)
			}
		}
		p.popScope()
	case *interp.ReturnStmt:
		if st.Value != nil {
			p.walkExpr(st.Value)
		}
	case *interp.MatchStmt:
		p.walkExpr(st.Subject)
		for _, arm := range st.Arms {
			p.pushScope()
			if arm.Binding != "" {
				p.bind(arm.Binding, nil, nil)
			}
			if arm.Body != nil {
				for _, bs := range arm.Body.Stmts {
					p.walkStmt(bs)
				}
			}
			p.popScope()
		}
	case *interp.DeferStmt:
		p.walkExpr(st.Call)
	case *interp.BreakStmt, *interp.ContinueStmt:
	default:
		p.unknown(s)
	}
}

// blockHasMutArg reports whether block b contains a `mut` argument that is
// the variable name (resolving to varID) (rule 30.2 item 7).
func (p *checksPredictor) blockHasMutArg(b *interp.Block, name string, varID int) bool {
	if b == nil {
		return false
	}
	var found bool
	var walkE func(e interp.Expr)
	walkE = func(e interp.Expr) {
		if e == nil || found {
			return
		}
		switch x := e.(type) {
		case *interp.ParenExpr:
			walkE(x.Inner)
		case *interp.UnaryExpr:
			walkE(x.Operand)
		case *interp.BinaryExpr:
			walkE(x.Left)
			walkE(x.Right)
		case *interp.FieldExpr:
			walkE(x.Base)
		case *interp.IndexExpr:
			walkE(x.Base)
			walkE(x.Index)
		case *interp.CallExpr:
			for i, a := range x.Args {
				if i < len(x.ArgMut) && x.ArgMut[i] {
					if id, ok := unwrapParen(a).(*interp.IdentExpr); ok && id.Name == name {
						if b := p.lookup(id.Name); b != nil && b.id == varID {
							found = true
							return
						}
					}
				}
				walkE(a)
			}
		case *interp.StructLitExpr:
			for _, f := range x.Fields {
				walkE(f.Value)
			}
		case *interp.ArrayLitExpr:
			for _, el := range x.Elems {
				walkE(el)
			}
		case *interp.CaseValueExpr:
			for _, a := range x.Args {
				walkE(a)
			}
		case *interp.QuestionExpr:
			walkE(x.Operand)
		}
	}
	var walkS func(s interp.Stmt)
	var walkB func(bl *interp.Block)
	walkB = func(bl *interp.Block) {
		if bl == nil || found {
			return
		}
		p.pushScope()
		for _, s := range bl.Stmts {
			walkS(s)
		}
		p.popScope()
	}
	walkS = func(s interp.Stmt) {
		if s == nil || found {
			return
		}
		switch st := s.(type) {
		case *interp.Block:
			walkB(st)
		case *interp.LetDecl:
			walkE(st.Init)
			p.bind(st.Name, nil, nil)
		case *interp.AssignStmt:
			walkE(st.Target)
			walkE(st.Value)
		case *interp.CallStmt:
			walkE(st.Call)
		case *interp.IfStmt:
			walkE(st.Cond)
			walkB(st.Then)
			walkS(st.Else)
		case *interp.ForRangeStmt:
			walkE(st.Start)
			walkE(st.End)
			p.pushScope()
			p.bind(st.VarName, nil, nil)
			if st.Body != nil {
				for _, bs := range st.Body.Stmts {
					walkS(bs)
				}
			}
			p.popScope()
		case *interp.ForCondStmt:
			walkE(st.Cond)
			walkB(st.Body)
		case *interp.ArenaStmt:
			walkE(st.Capacity)
			p.pushScope()
			p.bind(st.Name, nil, nil)
			if st.Body != nil {
				for _, bs := range st.Body.Stmts {
					walkS(bs)
				}
			}
			p.popScope()
		case *interp.ReturnStmt:
			walkE(st.Value)
		case *interp.MatchStmt:
			walkE(st.Subject)
			for _, arm := range st.Arms {
				p.pushScope()
				if arm.Binding != "" {
					p.bind(arm.Binding, nil, nil)
				}
				if arm.Body != nil {
					for _, bs := range arm.Body.Stmts {
						walkS(bs)
					}
				}
				p.popScope()
			}
		case *interp.DeferStmt:
			walkE(st.Call)
		}
	}
	walkB(b)
	return found
}

func (p *checksPredictor) checkCompoundAssign(st *interp.AssignStmt, rhsRng intRange, rhsOK bool) {
	_, bits, signed, tyRng, ok := baseIntType(st.Target.GetType())
	if !ok || !rhsOK {
		return
	}
	// Rule 30.1: the operand on the left of an op= is a place, so it has the range of its type.
	lhsRng := tyRng
	switch st.Op {
	case interp.TokPlusEq:
		raw := intRange{lo: new(big.Int).Add(lhsRng.lo, rhsRng.lo), hi: new(big.Int).Add(lhsRng.hi, rhsRng.hi)}
		if !raw.within(tyRng) {
			p.emit(st.OpPos, 101, "overflow check")
		}
	case interp.TokMinusEq:
		raw := intRange{lo: new(big.Int).Sub(lhsRng.lo, rhsRng.hi), hi: new(big.Int).Sub(lhsRng.hi, rhsRng.lo)}
		if !raw.within(tyRng) {
			p.emit(st.OpPos, 101, "overflow check")
		}
	case interp.TokStarEq:
		raw := mulRange(lhsRng, rhsRng)
		if !raw.within(tyRng) {
			p.emit(st.OpPos, 101, "overflow check")
		}
	case interp.TokSlashEq, interp.TokPercentEq:
		p.checkDiv(st.OpPos, signed, tyRng, lhsRng, rhsRng)
	case interp.TokShlEq:
		p.checkShl(st.OpPos, bits, tyRng, lhsRng, rhsRng)
	case interp.TokShrEq:
		if rhsRng.hi.Cmp(big.NewInt(int64(bits))) >= 0 {
			p.emit(st.OpPos, 103, "shift check")
		}
	}
}

func mulRange(a, b intRange) intRange {
	p1 := new(big.Int).Mul(a.lo, b.lo)
	p2 := new(big.Int).Mul(a.lo, b.hi)
	p3 := new(big.Int).Mul(a.hi, b.lo)
	p4 := new(big.Int).Mul(a.hi, b.hi)
	return intRange{lo: bigMin(p1, p2, p3, p4), hi: bigMax(p1, p2, p3, p4)}
}

func (p *checksPredictor) checkDiv(pos interp.Pos, signed bool, tyRng, a, b intRange) {
	negOne := big.NewInt(-1)
	if signed {
		// 30.2 item 3: R0101 left out if al > typeMin or -1 is not in [bl, bh].
		if !(a.lo.Cmp(tyRng.lo) > 0 || !b.contains(negOne)) {
			p.emit(pos, 101, "overflow check")
		}
	}
	// 30.2 item 2: R0102 left out if bl > 0 or bh < 0.
	if !(b.lo.Sign() > 0 || b.hi.Sign() < 0) {
		p.emit(pos, 102, "zero check")
	}
}

func (p *checksPredictor) checkShl(pos interp.Pos, bits int, tyRng, a, b intRange) {
	w := big.NewInt(int64(bits))
	// 30.2 item 1: R0101 left out if bh < bits, bl >= 0, and all four a*{lo,hi} * 2^b*{lo,hi} lie in tyRng.
	r0101Omit := false
	if b.hi.Cmp(w) < 0 && b.lo.Sign() >= 0 {
		bl := uint(b.lo.Uint64())
		bh := uint(b.hi.Uint64())
		v1 := new(big.Int).Lsh(a.lo, bl)
		v2 := new(big.Int).Lsh(a.lo, bh)
		v3 := new(big.Int).Lsh(a.hi, bl)
		v4 := new(big.Int).Lsh(a.hi, bh)
		if tyRng.contains(v1) && tyRng.contains(v2) && tyRng.contains(v3) && tyRng.contains(v4) {
			r0101Omit = true
		}
	}
	if !r0101Omit {
		p.emit(pos, 101, "overflow check")
	}
	// 30.2 item 4: R0103 left out if bh < bits.
	if b.hi.Cmp(w) >= 0 {
		p.emit(pos, 103, "shift check")
	}
}

func shrFloor(v, n *big.Int, bits int) *big.Int {
	if n.Cmp(big.NewInt(int64(bits))) >= 0 {
		if v.Sign() < 0 {
			return big.NewInt(-1)
		}
		return big.NewInt(0)
	}
	return new(big.Int).Rsh(v, uint(n.Uint64()))
}

func (p *checksPredictor) walkExpr(e interp.Expr) (intRange, bool) {
	if e == nil {
		return intRange{}, false
	}
	_, bits, signed, tyRng, isInt := baseIntType(e.GetType())
	switch x := e.(type) {
	case *interp.ParenExpr:
		return p.walkExpr(x.Inner)
	case *interp.IntLitExpr:
		v, err := parseIntLitBig(x)
		if err != nil || !isInt {
			return tyRng, isInt
		}
		return cutRange(intRange{lo: v, hi: v}, tyRng), true
	case *interp.ByteLitExpr:
		if !isInt {
			return tyRng, isInt
		}
		v := big.NewInt(int64(x.Val))
		return cutRange(intRange{lo: v, hi: v}, tyRng), true
	case *interp.IdentExpr:
		if !isInt {
			return intRange{}, false
		}
		if b := p.lookup(x.Name); b != nil && b.rng != nil {
			return *b.rng, true
		}
		return tyRng, true
	case *interp.FieldExpr:
		p.walkExpr(x.Base)
		if x.IsLen {
			bt := x.Base.GetType()
			if bt != nil && (bt.Kind == interp.TyArray || bt.Kind == interp.TySoaArray) {
				n := big.NewInt(bt.Len)
				return cutRange(intRange{lo: n, hi: n}, tyRng), true
			}
			return cutRange(intRange{lo: big.NewInt(0), hi: big.NewInt(9223372036854775807)}, tyRng), true
		}
		return tyRng, isInt
	case *interp.UnaryExpr:
		ar, aOK := p.walkExpr(x.Operand)
		if !isInt || !aOK {
			return tyRng, isInt
		}
		if x.Op == interp.TokMinus {
			raw := intRange{lo: new(big.Int).Neg(ar.hi), hi: new(big.Int).Neg(ar.lo)}
			if !raw.within(tyRng) {
				p.emit(x.OpPos, 101, "overflow check")
			}
			return cutRange(raw, tyRng), true
		}
		return tyRng, true
	case *interp.BinaryExpr:
		ar, aOK := p.walkExpr(x.Left)
		br, bOK := p.walkExpr(x.Right)
		if !isInt || !aOK || !bOK {
			return tyRng, isInt
		}
		switch x.Op {
		case interp.TokPlus:
			raw := intRange{lo: new(big.Int).Add(ar.lo, br.lo), hi: new(big.Int).Add(ar.hi, br.hi)}
			if !raw.within(tyRng) {
				p.emit(x.OpPos, 101, "overflow check")
			}
			return cutRange(raw, tyRng), true
		case interp.TokMinus:
			raw := intRange{lo: new(big.Int).Sub(ar.lo, br.hi), hi: new(big.Int).Sub(ar.hi, br.lo)}
			if !raw.within(tyRng) {
				p.emit(x.OpPos, 101, "overflow check")
			}
			return cutRange(raw, tyRng), true
		case interp.TokStar:
			raw := mulRange(ar, br)
			if !raw.within(tyRng) {
				p.emit(x.OpPos, 101, "overflow check")
			}
			return cutRange(raw, tyRng), true
		case interp.TokSlash:
			p.checkDiv(x.OpPos, signed, tyRng, ar, br)
			if br.lo.Sign() > 0 || br.hi.Sign() < 0 {
				q1 := new(big.Int).Quo(ar.lo, br.lo)
				q2 := new(big.Int).Quo(ar.lo, br.hi)
				q3 := new(big.Int).Quo(ar.hi, br.lo)
				q4 := new(big.Int).Quo(ar.hi, br.hi)
				return cutRange(intRange{lo: bigMin(q1, q2, q3, q4), hi: bigMax(q1, q2, q3, q4)}, tyRng), true
			}
			return tyRng, true
		case interp.TokPercent:
			p.checkDiv(x.OpPos, signed, tyRng, ar, br)
			if br.lo.Sign() > 0 || br.hi.Sign() < 0 {
				absBL := new(big.Int).Abs(br.lo)
				absBH := new(big.Int).Abs(br.hi)
				m := new(big.Int).Sub(bigMax(absBL, absBH), big.NewInt(1))
				var lo, hi *big.Int
				if ar.lo.Sign() >= 0 {
					lo = big.NewInt(0)
				} else {
					lo = bigMax(new(big.Int).Neg(m), ar.lo)
				}
				if ar.hi.Sign() <= 0 {
					hi = big.NewInt(0)
				} else {
					hi = bigMin(m, ar.hi)
				}
				return cutRange(intRange{lo: lo, hi: hi}, tyRng), true
			}
			return tyRng, true
		case interp.TokAmp:
			aNonNeg := ar.lo.Sign() >= 0
			bNonNeg := br.lo.Sign() >= 0
			switch {
			case aNonNeg && bNonNeg:
				return cutRange(intRange{lo: big.NewInt(0), hi: bigMin(ar.hi, br.hi)}, tyRng), true
			case aNonNeg:
				return cutRange(intRange{lo: big.NewInt(0), hi: new(big.Int).Set(ar.hi)}, tyRng), true
			case bNonNeg:
				return cutRange(intRange{lo: big.NewInt(0), hi: new(big.Int).Set(br.hi)}, tyRng), true
			default:
				return tyRng, true
			}
		case interp.TokShl:
			p.checkShl(x.OpPos, bits, tyRng, ar, br)
			return tyRng, true
		case interp.TokShr:
			if br.hi.Cmp(big.NewInt(int64(bits))) >= 0 {
				p.emit(x.OpPos, 103, "shift check")
			}
			r1 := shrFloor(ar.lo, br.lo, bits)
			r2 := shrFloor(ar.lo, br.hi, bits)
			r3 := shrFloor(ar.hi, br.lo, bits)
			r4 := shrFloor(ar.hi, br.hi, bits)
			return cutRange(intRange{lo: bigMin(r1, r2, r3, r4), hi: bigMax(r1, r2, r3, r4)}, tyRng), true
		}
		return tyRng, true
	case *interp.IndexExpr:
		p.walkExpr(x.Base)
		ir, iOK := p.walkExpr(x.Index)
		if !p.indexCheckOmitted(x.Base, x.Index, ir, iOK) {
			p.emit(x.LBracket, 201, "bounds check")
		}
		return tyRng, isInt
	case *interp.CallExpr:
		argRngs := make([]intRange, len(x.Args))
		argOK := make([]bool, len(x.Args))
		for i, a := range x.Args {
			argRngs[i], argOK[i] = p.walkExpr(a)
		}
		switch x.Kind {
		case interp.CallCopy:
			if x.Typ != nil {
				p.emit(x.NamePos, 0, fmt.Sprintf("copy of %d bytes", x.Typ.Size))
			}
		case interp.CallWrappingShl:
			if len(x.Args) == 2 && argOK[1] {
				if _, aBits, _, _, ok := baseIntType(x.Args[0].GetType()); ok {
					if argRngs[1].hi.Cmp(big.NewInt(int64(aBits))) >= 0 {
						p.emit(x.NamePos, 103, "shift check")
					}
				}
			}
		case interp.CallConv:
			if len(x.Args) == 1 && isInt {
				_, _, _, srcTyRng, srcIsInt := baseIntType(x.Args[0].GetType())
				if srcIsInt {
					// 12.10: no check if dst type has every value of src type;
					// 30.2 item 5: left out if argument range lies in dst type range.
					if !srcTyRng.within(tyRng) && !(argOK[0] && argRngs[0].within(tyRng)) {
						p.emit(x.NamePos, 104, "conversion check")
					}
					if argOK[0] {
						return cutRange(argRngs[0], tyRng), true
					}
				} else {
					// Float to integer conversion always keeps R0104.
					p.emit(x.NamePos, 104, "conversion check")
				}
			}
		case interp.CallSelect:
			if len(x.Args) == 3 && isInt && x.Args[0].GetType() != nil && x.Args[0].GetType().Kind == interp.TyBool {
				if argOK[1] && argOK[2] {
					raw := intRange{lo: bigMin(argRngs[1].lo, argRngs[2].lo), hi: bigMax(argRngs[1].hi, argRngs[2].hi)}
					return cutRange(raw, tyRng), true
				}
			}
		case interp.CallHandleAt, interp.CallLoad4, interp.CallLoad8, interp.CallStore4, interp.CallStore8:
			p.emit(x.NamePos, 201, "bounds check")
		}
		return tyRng, isInt
	case *interp.StructLitExpr:
		for _, f := range x.Fields {
			p.walkExpr(f.Value)
		}
	case *interp.ArrayLitExpr:
		for _, el := range x.Elems {
			p.walkExpr(el)
		}
	case *interp.CaseValueExpr:
		for _, a := range x.Args {
			p.walkExpr(a)
		}
	case *interp.QuestionExpr:
		p.walkExpr(x.Operand)
	case *interp.FloatLitExpr, *interp.BoolLitExpr, *interp.StringLitExpr, *interp.MoveExpr:
	default:
		p.unknown(e)
	}
	return tyRng, isInt
}

func fixedElemCount(t *interp.Type) (int64, bool) {
	if t == nil {
		return 0, false
	}
	switch t.Kind {
	case interp.TyArray, interp.TySoaArray:
		return t.Len, true
	case interp.TyF32x4, interp.TyBoolx4:
		return 4, true
	case interp.TyF32x8, interp.TyBoolx8:
		return 8, true
	}
	return 0, false
}

func (p *checksPredictor) indexCheckOmitted(base, idx interp.Expr, ir intRange, iOK bool) bool {
	bt := base.GetType()
	if bt == nil {
		return false
	}
	// Rule 30.2 item 6: fixed-size array, column array, lanes or mask.
	if n, ok := fixedElemCount(bt); ok {
		if n > 0 && iOK {
			if ir.lo.Sign() >= 0 && ir.hi.Cmp(big.NewInt(n-1)) <= 0 {
				return true
			}
		}
		if n > 0 {
			if id, ok := unwrapParen(idx).(*interp.IdentExpr); ok {
				if b := p.lookup(id.Name); b != nil && b.loop != nil {
					if b.loop.aRange.lo.Sign() >= 0 && b.loop.bRange.hi.Cmp(big.NewInt(n)) <= 0 {
						return true
					}
				}
			}
		}
		return false
	}
	// Rule 30.2 item 7: slice, column slice, list, string.
	if bt.Kind == interp.TySlice || bt.Kind == interp.TySoaSlice || bt.Kind == interp.TyList || bt.Kind == interp.TyStr {
		xID, ok1 := unwrapParen(base).(*interp.IdentExpr)
		iID, ok2 := unwrapParen(idx).(*interp.IdentExpr)
		if !ok1 || !ok2 {
			return false
		}
		xb := p.lookup(xID.Name)
		ib := p.lookup(iID.Name)
		if xb == nil || ib == nil || ib.loop == nil {
			return false
		}
		if ib.loop.endLenVarID == xb.id && ib.loop.aRange.lo.Sign() >= 0 && !ib.loop.endLenMutate {
			return true
		}
	}
	return false
}

// compareChecksOutput checks that `chidoli check --checks` matches want lines
// exactly, place by place (rules 12.10, 30.1, 30.2).
func compareChecksOutput(gotOut string, want []string) error {
	var got []string
	if gotOut != "" {
		if !strings.HasSuffix(gotOut, "\n") {
			return fmt.Errorf("check --checks output missing trailing newline: %q", gotOut)
		}
		got = strings.Split(strings.TrimSuffix(gotOut, "\n"), "\n")
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("check --checks mismatch (got %d lines, want %d lines):\n%s",
			len(got), len(want),
			diffOutput(strings.Join(want, "\n")+"\n", strings.Join(got, "\n")+"\n"))
	}
	return nil
}

// TestChecksModelSpecCases checks predictChecks against `chidoli check --checks`
// on targeted cases covering every row of 30.1 and every item of 30.2 with
// real ranges (loop variables, &, select, >>, %) just inside and just past
// both ends.
func TestChecksModelSpecCases(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compiler --checks spec cases in -short mode")
	}
	const compilerDir = "../compiler/cmd/chidoli"
	requireImplDir(t, "compiler", compilerDir)
	compBin := buildImpl(t, compilerDir, "chidoli")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout}

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "let_init_vs_var_vs_late_let",
			src: `fn main() {
    let a: [4]i32 = [1, 2, 3, 4]
    let k: i64 = 3
    var v: i64 = 3
    let u: i64
    u = 3
    print(a[k])
    print(a[v])
    print(a[u])
}
`,
		},
		{
			name: "shl_r0101_and_r0103",
			src: `fn main() {
    let a: i8 = 63
    let b: i8 = 64
    let c: i8 = -64
    let d: i8 = -65
    let s1: u32 = 1
    let s8: u32 = 8
    print(a << s1)
    print(b << s1)
    print(c << s1)
    print(d << s1)
    print(a << s8)
}
`,
		},
		{
			name: "div_both_ranges",
			src: `fn main() {
    let x: i8 = -127
    let y: i8 = -128
    var z: i8 = 5
    print(x / -1)
    print(y / -1)
    print(y / -2)
    print(z / -1)
    print(z / 2)
    print(z / 0)
}
`,
		},
		{
			name: "arith_add_sub_mul_neg",
			src: `fn main() {
    let a: i8 = 100
    let b: i8 = 27
    let c: i8 = 28
    print(a + b)
    print(a + c)
    let lo: i8 = -127
    let mn: i8 = -128
    print(-lo)
    print(-mn)
    let m1: i8 = 11
    let m2: i8 = 11
    let m3: i8 = 12
    print(m1 * m2)
    print(m1 * m3)
    print(mn - 0)
    print(mn - 1)
}
`,
		},
		{
			name: "conv_and_select_nested",
			src: `fn f(c: bool) {
    let x: i32 = select(c, 0, 255)
    let y: i32 = select(c, 0, 256)
    let z: i32 = select(c, -1, 10)
    print(u8(x))
    print(u8(y))
    print(u8(z))
    let w: i64 = i64(u8(x)) + 1
    let a: [257]i32 = zeroed()
    print(a[w])
}

fn main() {
    f(true)
}
`,
		},
		{
			name: "loop_cut_and_empty_loop",
			src: `fn main() {
    let a: [4]i32 = [1, 2, 3, 4]
    for i in 5..3 {
        print(a[i])
    }
    for j in 0..4 {
        let k = j * 2 - 3
        print(k + 10)
    }
    let m: i8 = 127
    for q in 0..4 {
        print(m + i8(q))
    }
}
`,
		},
		{
			name: "rem_and_bitand_and_shr",
			src: `fn f(x: i32, u: u32) {
    let a: [8]i32 = zeroed()
    let r = x % 8
    print(a[r])
    print(a[r & 7])
    let p = u % 8
    print(a[p])
    let s = (u & 15) >> 1
    print(a[s])
    let t = (u & 16) >> 1
    print(a[t])
}

fn main() {
    f(3, 5)
}
`,
		},
		{
			name: "ranges_add_sub_neg_mul",
			src: `fn f(c: bool) {
    let a: [4]i32 = zeroed()
    let a7: [7]i32 = zeroed()
    for i in 0..4 {
        print(a[3 - i])
        print(a[2 - i])
        print(a[1 - i])
        print(a[4 - i])
        print(a[-i + 3])
        print(a[-i + 2])
        print(a[-i + 4])
    }
    for i in -3..1 {
        print(a[-i])
        print(a[-i - 1])
        print(a[-i + 1])
    }
    for i in -1..2 {
        print(a[i + 1])
        print(a[i + 0])
        print(a[i + 2])
        print(a[i + 3])
        print(a[i * -1 + 1])
        print(a[i * i])
        print(a[i * i + 1])
        print(a[i * i + 2])
        print(a[i * i + 3])
    }
    let k = select(c, 1, 2) - select(c, 0, 1)
    print(a[k])
    print(a[k - 1])
    print(a[k + 1])
    print(a[k + 2])
    let u: i64 = select(c, -2, -1)
    let v: i64 = select(c, -2, 1)
    print(a7[u * v + 2])
    print(a7[u * v + 1])
    print(a7[u * v + 3])
    let s: i8 = select(c, -2, 2)
    print(s + 125)
    print(s + 126)
    print(s + -126)
    print(s + -127)
    print(125 - s)
    print(126 - s)
    print(-126 - s)
    print(-127 - s)
    let p: i8 = select(c, -127, 127)
    let q: i8 = select(c, -128, 0)
    print(-p)
    print(-q)
    let ms: i8 = select(c, -16, 15)
    let ms2: i8 = select(c, -17, 15)
    print(ms * 8)
    print(ms * -8)
    print(ms2 * 8)
}

fn main() {
    f(true)
}
`,
		},
		{
			// Each corner is the lower or the upper end of some line: the
			// index fits exactly, then lies one below and one above.
			name: "range_corners",
			src: `fn f(c: bool) {
    let a5: [5]i32 = zeroed()
    let a6: [6]i32 = zeroed()
    let p: i64 = select(c, 2, 3)
    let n: i64 = select(c, -3, -2)
    let b: i64 = select(c, 6, 12)
    let m: i64 = select(c, -12, -6)
    let s: u32 = select(c, 1, 2)
    print(a6[p * p - 4])
    print(a6[p * p - 5])
    print(a6[p * p - 3])
    print(a6[n * n - 4])
    print(a6[n * n - 5])
    print(a6[n * n - 3])
    print(a6[n * p + 9])
    print(a6[n * p + 8])
    print(a6[n * p + 10])
    print(a6[p * n + 9])
    print(a6[p * n + 8])
    print(a6[p * n + 10])
    print(a5[b / p - 2])
    print(a5[b / p - 3])
    print(a5[b / p - 1])
    print(a5[m / p + 6])
    print(a5[m / p + 5])
    print(a5[m / p + 7])
    print(a5[b / n + 6])
    print(a5[b / n + 5])
    print(a5[b / n + 7])
    print(a5[m / n - 2])
    print(a5[m / n - 3])
    print(a5[m / n - 1])
    print(a6[(b >> s) - 1])
    print(a6[(b >> s) - 2])
    print(a6[(b >> s) + 0])
    print(a5[(m >> s) + 6])
    print(a5[(m >> s) + 5])
    print(a5[(m >> s) + 7])
}

fn main() {
    f(true)
}
`,
		},
		{
			name: "rem_divisor_range",
			src: `fn f(c: bool, w: i64) {
    let a: [9]i32 = zeroed()
    let p: i64 = select(c, 3, 5)
    let n: i64 = select(c, -5, -3)
    print(a[w % p + 4])
    print(a[w % p + 3])
    print(a[w % p + 5])
    print(a[w % n + 4])
    print(a[w % n + 3])
    print(a[w % n + 5])
}

fn main() {
    f(true, 7)
}
`,
		},
		{
			name: "op_assign",
			src: `fn f(n: i8, u: u8) {
    var x: i8 = 1
    x += 0
    x += 1
    x += -1
    x -= 0
    x -= 1
    x -= -1
    x *= 1
    x *= 2
    x *= -1
    x /= 2
    x /= -1
    x /= n
    x %= 3
    x %= -1
    x %= n
    x <<= 0
    x <<= 1
    x >>= 7
    x >>= 8
    var y: u8 = 1
    y /= 2
    y /= u
    y %= u
}

fn main() {
    f(1, 1)
}
`,
		},
		{
			name: "const_not_zeroed",
			src: `let g: i64 = ~0
let z: i64 = zeroed()
let u: u8 = ~250

fn main() {
    let a: [6]i32 = zeroed()
    print(a[g + 1])
    print(a[g])
    print(a[z])
    print(a[z - 1])
    print(a[u])
    print(a[u + 1])
}
`,
		},
		{
			name: "ranges_div_rem_shifts",
			src: `fn f(c: bool, j: i64, w: i32) {
    let a: [4]i32 = zeroed()
    let a5: [5]i32 = zeroed()
    let a7: [7]i32 = zeroed()
    let a9: [9]i32 = zeroed()
    print((w / -3) * 3)
    print((w / -2) * 2)
    print(-(w % 7))
    let n: i64 = select(c, -6, 6)
    let dn: i64 = select(c, -3, -2)
    let dp: i64 = select(c, 2, 3)
    print(a7[n / dn + 3])
    print(a7[n / dn + 2])
    print(a7[n / dn + 4])
    print(a7[n / dp + 3])
    print(a7[n / dp + 2])
    print(a7[n / dp + 4])
    for i in -2..3 {
        let r = i % 7
        print(a5[r + 2])
        print(a5[r + 1])
        print(a5[r + 3])
    }
    for i in -1..10 {
        let r1 = i % 4
        print(a5[r1 + 1])
        print(a5[r1])
        print(a5[r1 + 2])
    }
    for i in -10..2 {
        let r2 = i % 4
        print(a5[r2 + 3])
        print(a5[r2 + 2])
        print(a5[r2 + 4])
    }
    print(a[(j >> 63) + 1])
    print(a[j >> 63])
    print(a[(j >> 63) + 3])
    print(a[(j >> 63) + 4])
    let v: i64 = select(c, -8, 8)
    let sh: u32 = select(c, 1, 2)
    print(a9[(v >> sh) + 4])
    print(a9[(v >> sh) + 3])
    print(a9[(v >> sh) + 5])
    let shhi: u32 = select(c, 63, 64)
    print(a[(v >> shhi) + 1])
    print(a[v >> shhi])
    let s1: i8 = select(c, -32, 31)
    let s2: i8 = select(c, -32, 32)
    let s3: i8 = select(c, -33, 31)
    let sh8: u32 = select(c, 0, 8)
    print(s1 << sh)
    print(s2 << sh)
    print(s3 << sh)
    print(s1 << sh8)
    let zero: i8 = 0
    print(zero << sh8)
    print(zero << sh)
}

fn main() {
    f(true, 1, 5)
}
`,
		},
		{
			name: "ranges_conv_select_bitand_reversed_lanes",
			src: `fn f(c: bool, w: i64) {
    let a: [4]i32 = zeroed()
    let s1: i32 = select(c, -128, 127)
    let s2: i32 = select(c, -129, 127)
    let s3: i32 = select(c, -128, 128)
    print(i8(s1))
    print(i8(s2))
    print(i8(s3))
    for i in 0..3 {
        for j in 1..4 {
            print(a[select(c, i, j)])
            print(a[select(c, i - 1, j)])
            print(a[select(c, i, j + 1)])
        }
    }
    print(a[select(c, 1, 0)])
    print(a[select(c, 1, -1)])
    print(a[w & 3])
    print(a[w & 4])
    print(a[(w & 3) - 1])
    print(a[3 & w])
    let neg: i64 = select(c, -4, -1)
    print(a[neg & w])
    for i in 3..2 {
        print(a[i])
        print(a[i + 1])
    }
    for i in 2..2 {
        print(a[i])
        print(a[i + 1])
    }
    let v4: f32x4 = zeroed()
    let m4: boolx4 = zeroed()
    let v8: f32x8 = zeroed()
    let m8: boolx8 = zeroed()
    for i in 0..4 {
        print(v4[i])
        print(v4[i - 1])
        print(v4[i + 1])
        print(m4[i])
        print(m4[i - 1])
        print(m4[i + 1])
        print(m4[i & 3])
        print(m4[w & 3])
        print(m4[w & 4])
    }
    for i in 0..5 {
        print(v4[i])
        print(m4[i])
    }
    for i in 0..8 {
        print(v8[i])
        print(v8[i - 1])
        print(v8[i + 1])
        print(m8[i])
        print(m8[i - 1])
        print(m8[i + 1])
    }
}

fn main() {
    f(true, 1)
}
`,
		},
		{
			name: "global_const_f32_round_keeps_bounds",
			src: `let j: i64 = 16777217
let i: i64 = i64(f32(j)) - 16777217

fn main() {
    let a: [1]i32 = [1]
    print(a[i])
}
`,
		},
		{
			name: "global_const_f32_round_omits_bounds",
			src: `let j: i64 = 16777217
let i: i64 = i64(f32(j)) - 16777216

fn main() {
    let a: [1]i32 = [1]
    print(a[i])
}
`,
		},
		{
			name: "global_const_float_lit_to_int",
			src: `let i: i64 = i64(1.0)

fn main() {
    let a: [2]i32 = [1, 2]
    print(a[i])
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fn := tc.name + ".chi"
			want, err := predictChecks(tc.src, fn)
			if err != nil {
				t.Fatalf("predictChecks: %v\nprogram:\n%s", err, tc.src)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, fn), []byte(tc.src), 0o644); err != nil {
				t.Fatal(err)
			}
			res := compRunner.execCmd(dir, compBin, "check", "--checks", fn)
			if err := compRunner.checkExecOK(res, 0, "check --checks", nil); err != nil {
				t.Fatalf("%v\nprogram:\n%s", err, tc.src)
			}
			if res.stderr != "" {
				t.Fatalf("check --checks stderr: %q\nprogram:\n%s", res.stderr, tc.src)
			}
			if err := compareChecksOutput(res.stdout, want); err != nil {
				t.Fatalf("%v\nprogram:\n%s", err, tc.src)
			}
		})
	}
}

func stopCodeStr(code int) string {
	return fmt.Sprintf("R%04d", code)
}

// TestChecksProbesMatch30Model verifies that every probe's own kept and omitted
// lists in random_checks_test.go (both quiet and stopping) match the rule
// 30.1/30.2 predictor at its checked place.
func TestChecksProbesMatch30Model(t *testing.T) {
	t.Parallel()
	runN := checksProgramCount(defaultRandomCount)
	mismatches := 0
	for i := 0; i < runN; i++ {
		src, probes := generateChecksModel(1, i)
		raw, err := predictChecksRaw(src, fmt.Sprintf("chk_%d.chi", i))
		if err != nil {
			t.Fatalf("index %d: %v", i, err)
		}
		at := map[[2]int][]string{}
		for _, c := range raw {
			if c.code > 0 {
				k := [2]int{c.line, c.col}
				at[k] = append(at[k], stopCodeStr(c.code))
			}
		}
		for _, p := range probes {
			if p.stopLine == 0 || p.stopCol == 0 {
				mismatches++
				if mismatches <= 10 {
					t.Errorf("index %d (%s): probe location not found (expr=%q tok=%q)", i, p.key, p.stopExpr, p.stopTok)
				}
				continue
			}
			got := at[[2]int{p.stopLine, p.stopCol}]
			want := slices.Clone(p.kept)
			slices.Sort(want)
			omittedPresent := false
			for _, om := range p.omitted {
				if slices.Contains(got, om) {
					omittedPresent = true
				}
			}
			if !slices.Equal(got, want) || omittedPresent {
				mismatches++
				if mismatches <= 10 {
					t.Errorf("index %d (%s at %d:%d, stop=%q): 30.1/30.2 predicts kept=%v, probe model says kept=%v omitted=%v",
						i, p.key, p.stopLine, p.stopCol, p.stop, got, want, p.omitted)
				}
			}
		}
	}
	if mismatches > 10 {
		t.Errorf("... and %d more probe mismatches", mismatches-10)
	}
}

func TestChecksModelRejectsGeneric(t *testing.T) {
	t.Parallel()
	const src = `fn id[T](x: T) -> T {
    return x
}

fn main() {
    print(id(1))
}
`
	if _, err := predictChecks(src, "gen.chi"); err == nil {
		t.Fatal("predictChecks accepted a program with a generic function, want error")
	}
}

func TestChecksModelByteLiterals(t *testing.T) {
	t.Parallel()
	src := `let base = 'A'
let g_arr: [2]u8 = ['0', '1']
let g_copy: [2]u8 = copy(g_arr)

fn main() {
    let ok_arr: ['A' + 1]u8 = zeroed()
    let short_arr: ['A']u8 = zeroed()
    print(ok_arr[base])
    print(ok_arr['A'])
    print(short_arr['A'])
    print('z' + 133)
    print('z' + 134)
    print(g_copy[0])
}
`
	got, err := predictChecks(src, "b.chi")
	if err != nil {
		t.Fatalf("predictChecks: %v", err)
	}
	want := []string{
		"b.chi:3:21: copy of 2 bytes",
		"b.chi:10:20: bounds check",
		"b.chi:12:15: overflow check",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("predictChecks =\n%v\nwant:\n%v", got, want)
	}
}

func TestCompareChecksOutput(t *testing.T) {
	t.Parallel()
	want := []string{
		"a.chi:3:11: bounds check",
		"a.chi:4:15: overflow check",
	}
	if err := compareChecksOutput("", nil); err != nil {
		t.Fatalf("empty match failed: %v", err)
	}
	if err := compareChecksOutput("a.chi:3:11: bounds check\na.chi:4:15: overflow check\n", want); err != nil {
		t.Fatalf("exact match failed: %v", err)
	}
	for _, tc := range []struct {
		name    string
		gotOut  string
		wantSub string
	}{
		{"missing_newline", "a.chi:3:11: bounds check\na.chi:4:15: overflow check", "missing trailing newline"},
		{"missing_line", "a.chi:3:11: bounds check\n", "got 1 lines, want 2 lines"},
		{"extra_line", "a.chi:3:11: bounds check\na.chi:4:15: overflow check\na.chi:5:11: zero check\n", "got 3 lines, want 2 lines"},
		{"wrong_position", "a.chi:3:12: bounds check\na.chi:4:15: overflow check\n", "check --checks mismatch"},
		{"wrong_operation", "a.chi:3:11: overflow check\na.chi:4:15: overflow check\n", "check --checks mismatch"},
		{"wrong_order", "a.chi:4:15: overflow check\na.chi:3:11: bounds check\n", "check --checks mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkErrSubstr(t, compareChecksOutput(tc.gotOut, want), tc.wantSub)
		})
	}
}
