package interp

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

const (
	StackBudget int64 = 64 * 1024 * 1024
	ArenaBudget int64 = 1024 * 1024 * 1024
)

type arenaObj struct {
	id       uint64
	capacity int64
	used     int64
	closed   bool
	allocs   []*memObj
}

type memObj struct {
	id    uint64
	arena *arenaObj
	buf   []byte
}

type listHeader struct {
	mem      *memObj
	elemSize int64
	length   int64
	capacity int64
}

type sliceView struct {
	mem      *memObj
	off      int64
	elemSize int64
	length   int64
	viewID   uint64
}

type strView struct {
	mem *memObj
}

type Value struct {
	u   uint64
	b   []byte
	ref any // *sliceView, *listHeader, *strView, or *arenaObj
}

type localSlot struct {
	mem *memObj
	off int64
	ref any // *sliceView, *listHeader, *strView, or *arenaObj
}

type placeRef struct {
	mem *memObj
	off int64
	typ *Type
	ref any // *sliceView, *listHeader, *strView, or *arenaObj
}

type borrowRec struct {
	isMut   bool
	arenaID uint64
	listPtr *listHeader
	viewID  uint64
	mem     *memObj
	start   int64
	end     int64
}

type StopError struct {
	Code       string
	Pos        Pos
	Msg        string
	IsWriteErr bool
	IsInternal bool
}

type RunOptions struct {
	VirtualClock bool
	WriteLine    func([]byte) error
}

type flowKind int

const (
	flowNormal flowKind = iota
	flowBreak
	flowContinue
	flowReturn
)

type evaluator struct {
	globals         []localSlot
	virtualClock    bool
	clockCalls      uint64
	startTime       time.Time
	stackUsed       int64
	arenaBudgetUsed int64
	nextObjID       uint64
	pendingBorrows  []borrowRec
	writeLine       func([]byte) error
}

func (ev *evaluator) nextID() uint64 {
	ev.nextObjID++
	return ev.nextObjID
}

func stopf(code string, pos Pos, msg string) {
	panic(&StopError{Code: code, Pos: pos, Msg: msg})
}

func internalf(format string, args ...any) {
	panic(&StopError{IsInternal: true, Msg: fmt.Sprintf(format, args...)})
}

func checkArena(mem *memObj) {
	if mem == nil {
		internalf("access through uninitialized view or place")
	}
	if mem.arena != nil && mem.arena.closed {
		internalf("access through closed arena")
	}
}

func checkArenaObj(ar *arenaObj) {
	if ar == nil {
		internalf("access through uninitialized arena")
	}
	if ar.closed {
		internalf("access through closed arena")
	}
}

func (ev *evaluator) allocArena(ar *arenaObj, n, elemSize, elemAlign int64, pos Pos) *memObj {
	checkArenaObj(ar)
	if n < 0 {
		stopf("R0501", pos, "negative allocation count")
	}
	start := ar.used
	if rem := start % elemAlign; rem != 0 {
		start += elemAlign - rem
	}
	if start > ar.capacity {
		stopf("R0503", pos, "arena out of space")
	}
	hi, lo := bits.Mul64(uint64(n), uint64(elemSize))
	if hi != 0 || lo > uint64(ar.capacity-start) {
		stopf("R0503", pos, "arena out of space")
	}
	totalBytes := int64(lo)
	ar.used = start + totalBytes
	m := &memObj{id: ev.nextID(), arena: ar, buf: make([]byte, totalBytes)}
	if totalBytes > 0 { // An empty request has nothing to drop at the close.
		ar.allocs = append(ar.allocs, m)
	}
	return m
}

func (ev *evaluator) checkBorrowConflict(rec borrowRec, callName string) {
	for _, existing := range ev.pendingBorrows {
		if borrowsConflict(existing, rec) {
			internalf("conflicting borrows in call to %s", callName)
		}
	}
}

func (ev *evaluator) pushPendingBorrow(rec borrowRec, callName string) {
	ev.checkBorrowConflict(rec, callName)
	ev.pendingBorrows = append(ev.pendingBorrows, rec)
}

func borrowsConflict(a, b borrowRec) bool {
	if !a.isMut && !b.isMut {
		return false
	}
	if a.arenaID != 0 && a.arenaID == b.arenaID {
		return true
	}
	if a.listPtr != nil && a.listPtr == b.listPtr {
		return true
	}
	if a.viewID != 0 && a.viewID == b.viewID {
		return true
	}
	if a.mem != nil && a.mem == b.mem {
		if a.start < a.end && b.start < b.end {
			return a.start < b.end && b.start < a.end
		}
		if a.start == a.end && b.start == b.end {
			return a.start == b.start
		}
		if a.start == a.end {
			return b.start <= a.start && a.start < b.end
		}
		return a.start <= b.start && b.start < a.end
	}
	return false
}

func (ev *evaluator) newValueSlot(typ *Type, v Value) localSlot {
	switch typ.Kind {
	case TySlice, TyList, TyStr, TyArena:
		return localSlot{ref: v.ref}
	default:
		buf := make([]byte, typ.Size)
		writeVal(buf, 0, typ, v)
		return localSlot{mem: &memObj{id: ev.nextID(), buf: buf}, off: 0}
	}
}

func (ev *evaluator) newUninitSlot(typ *Type) localSlot {
	if typ.IsValue() {
		return localSlot{mem: &memObj{id: ev.nextID(), buf: make([]byte, typ.Size)}, off: 0}
	}
	return localSlot{}
}

func Run(cp *CheckedProgram, opts RunOptions) (stop *StopError) {
	defer func() {
		if r := recover(); r != nil {
			if se, ok := r.(*StopError); ok {
				stop = se
				return
			}
			if ie, ok := r.(interpErr); ok {
				stop = &StopError{IsInternal: true, Msg: ie.err.Error()}
				return
			}
			panic(r)
		}
	}()
	ev := &evaluator{
		globals:      make([]localSlot, len(cp.Program.Globals)),
		virtualClock: opts.VirtualClock,
		startTime:    time.Now(),
		stackUsed:    cp.Main.FrameCost,
		writeLine:    opts.WriteLine,
	}
	for i, g := range cp.Program.Globals {
		if g.ResolvedType != nil {
			ev.globals[i] = ev.newValueSlot(g.ResolvedType, cp.GlobalVals[i])
		}
	}
	ev.callFunc(cp.Main, nil)
	return nil
}

func newConstEvaluator(numGlobals int) *evaluator {
	return &evaluator{globals: make([]localSlot, numGlobals)}
}

func (ev *evaluator) setGlobal(slot int, typ *Type, v Value) {
	ev.globals[slot] = ev.newValueSlot(typ, v)
}

func (ev *evaluator) evalConstExpr(e Expr) (val Value, stop *StopError) {
	defer func() {
		if r := recover(); r != nil {
			if se, ok := r.(*StopError); ok {
				stop = se
				return
			}
			if ie, ok := r.(interpErr); ok {
				stop = &StopError{IsInternal: true, Msg: ie.err.Error()}
				return
			}
			panic(r)
		}
	}()
	return ev.evalExpr(e, nil), nil
}

func zeroVal(typ *Type) Value {
	if typ.IsComposite() {
		return Value{b: make([]byte, typ.Size)}
	}
	return Value{}
}

func readVal(buf []byte, off int64, typ *Type) Value {
	switch typ.Kind {
	case TyI8:
		return Value{u: uint64(int64(int8(buf[off])))}
	case TyU8, TyBool:
		return Value{u: uint64(buf[off])}
	case TyI16:
		return Value{u: uint64(int64(int16(binary.LittleEndian.Uint16(buf[off:]))))}
	case TyU16:
		return Value{u: uint64(binary.LittleEndian.Uint16(buf[off:]))}
	case TyI32:
		return Value{u: uint64(int64(int32(binary.LittleEndian.Uint32(buf[off:]))))}
	case TyU32, TyF32:
		return Value{u: uint64(binary.LittleEndian.Uint32(buf[off:]))}
	case TyI64, TyU64, TyF64:
		return Value{u: binary.LittleEndian.Uint64(buf[off:])}
	case TyStruct, TyArray:
		cp := make([]byte, typ.Size)
		copy(cp, buf[off:off+typ.Size])
		return Value{b: cp}
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", typ.Kind))
	}
}

func writeVal(buf []byte, off int64, typ *Type, v Value) {
	switch typ.Kind {
	case TyI8, TyU8, TyBool:
		buf[off] = byte(v.u)
	case TyI16, TyU16:
		binary.LittleEndian.PutUint16(buf[off:], uint16(v.u))
	case TyI32, TyU32, TyF32:
		binary.LittleEndian.PutUint32(buf[off:], uint32(v.u))
	case TyI64, TyU64, TyF64:
		binary.LittleEndian.PutUint64(buf[off:], v.u)
	case TyStruct, TyArray:
		copy(buf[off:off+typ.Size], v.b)
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", typ.Kind))
	}
}

func (ev *evaluator) callFunc(fn *FnDecl, args []localSlot) Value {
	locals := make([]localSlot, fn.NumSlots)
	copy(locals, args)
	flow, retVal := ev.evalBlock(fn.Body, locals)
	if flow == flowReturn {
		return retVal
	}
	return Value{}
}

func (ev *evaluator) evalBlock(b *Block, locals []localSlot) (flowKind, Value) {
	for _, st := range b.Stmts {
		if flow, val := ev.evalStmt(st, locals); flow != flowNormal {
			return flow, val
		}
	}
	return flowNormal, Value{}
}

func (ev *evaluator) evalLoopIter(body *Block, locals []localSlot) (done bool, flow flowKind, val Value) {
	flow, val = ev.evalBlock(body, locals)
	switch flow {
	case flowNormal, flowContinue:
		return false, flowNormal, Value{}
	case flowBreak:
		return true, flowNormal, Value{}
	case flowReturn:
		return true, flowReturn, val
	default:
		panic(fmt.Sprintf("unexpected flowKind: %d", flow))
	}
}

func (ev *evaluator) evalArenaStmt(s *ArenaStmt, locals []localSlot) (flowKind, Value) {
	capVal := int64(ev.evalExpr(s.Capacity, locals).u)
	if capVal < 0 {
		stopf("R0501", s.Pos, "negative arena capacity")
	}
	if capVal > ArenaBudget-ev.arenaBudgetUsed {
		stopf("R0502", s.Pos, "arena budget exceeded")
	}
	ev.arenaBudgetUsed += capVal
	ar := &arenaObj{id: ev.nextID(), capacity: capVal}
	locals[s.Slot] = localSlot{ref: ar}
	defer func() {
		ar.closed = true
		for _, m := range ar.allocs {
			m.buf = nil
		}
		ar.allocs = nil
		ev.arenaBudgetUsed -= capVal
	}()
	return ev.evalBlock(s.Body, locals)
}

func (ev *evaluator) evalStmt(st Stmt, locals []localSlot) (flowKind, Value) {
	switch s := st.(type) {
	case *Block:
		return ev.evalBlock(s, locals)
	case *LetDecl:
		if s.Init != nil {
			v := ev.evalExpr(s.Init, locals)
			locals[s.Slot] = ev.newValueSlot(s.ResolvedType, v)
		} else {
			locals[s.Slot] = ev.newUninitSlot(s.ResolvedType)
		}
		return flowNormal, Value{}
	case *AssignStmt:
		ev.evalAssign(s, locals)
		return flowNormal, Value{}
	case *CallStmt:
		ev.evalCall(s.Call, locals)
		return flowNormal, Value{}
	case *IfStmt:
		if ev.evalExpr(s.Cond, locals).u != 0 {
			return ev.evalBlock(s.Then, locals)
		}
		if s.Else != nil {
			return ev.evalStmt(s.Else, locals)
		}
		return flowNormal, Value{}
	case *ForRangeStmt:
		startV := ev.evalExpr(s.Start, locals)
		endV := ev.evalExpr(s.End, locals)
		if s.IterType.IsSigned() {
			for cur, end := int64(startV.u), int64(endV.u); cur < end; cur++ {
				locals[s.Slot] = ev.newValueSlot(s.IterType, Value{u: uint64(cur)})
				if done, flow, val := ev.evalLoopIter(s.Body, locals); done {
					return flow, val
				}
			}
		} else {
			for cur, end := startV.u, endV.u; cur < end; cur++ {
				locals[s.Slot] = ev.newValueSlot(s.IterType, Value{u: cur})
				if done, flow, val := ev.evalLoopIter(s.Body, locals); done {
					return flow, val
				}
			}
		}
		return flowNormal, Value{}
	case *ForCondStmt:
		for {
			if s.Cond != nil && ev.evalExpr(s.Cond, locals).u == 0 {
				return flowNormal, Value{}
			}
			if done, flow, val := ev.evalLoopIter(s.Body, locals); done {
				return flow, val
			}
		}
	case *ArenaStmt:
		return ev.evalArenaStmt(s, locals)
	case *BreakStmt:
		return flowBreak, Value{}
	case *ContinueStmt:
		return flowContinue, Value{}
	case *ReturnStmt:
		if s.Value != nil {
			return flowReturn, ev.evalExpr(s.Value, locals)
		}
		return flowReturn, Value{}
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

func (ev *evaluator) evalAssign(s *AssignStmt, locals []localSlot) {
	if id, ok := s.Target.(*IdentExpr); ok && id.Typ != nil && id.Typ.IsView() && s.Op == TokEq {
		rhs := ev.evalExpr(s.Value, locals)
		locals[id.Slot] = ev.newValueSlot(id.Typ, rhs)
		return
	}
	p := ev.resolvePlace(s.Target, locals)
	checkArena(p.mem)
	rhs := ev.evalExpr(s.Value, locals)
	checkArena(p.mem)
	if s.Op == TokEq {
		writeVal(p.mem.buf, p.off, p.typ, rhs)
		return
	}
	res := evalBinaryOp(assignToBinaryOp(s.Op), s.OpPos, p.typ, readVal(p.mem.buf, p.off, p.typ), rhs)
	writeVal(p.mem.buf, p.off, p.typ, res)
}

func assignToBinaryOp(op TokenKind) TokenKind {
	switch op {
	case TokPlusEq:
		return TokPlus
	case TokMinusEq:
		return TokMinus
	case TokStarEq:
		return TokStar
	case TokSlashEq:
		return TokSlash
	case TokPercentEq:
		return TokPercent
	case TokAmpEq:
		return TokAmp
	case TokPipeEq:
		return TokPipe
	case TokCaretEq:
		return TokCaret
	case TokShlEq:
		return TokShl
	case TokShrEq:
		return TokShr
	default:
		panic(fmt.Sprintf("unexpected assign op: %d", op))
	}
}

func (ev *evaluator) resolvePlace(e Expr, locals []localSlot) placeRef {
	switch x := e.(type) {
	case *ParenExpr:
		return ev.resolvePlace(x.Inner, locals)
	case *IdentExpr:
		var s localSlot
		if x.IsGlobal {
			s = ev.globals[x.Slot]
		} else {
			s = locals[x.Slot]
		}
		return placeRef{
			mem: s.mem,
			off: s.off,
			typ: x.Typ,
			ref: s.ref,
		}
	case *FieldExpr:
		base := ev.resolvePlace(x.Base, locals)
		f := base.typ.Fields[x.FieldIdx]
		return placeRef{mem: base.mem, off: base.off + f.Offset, typ: f.Type}
	case *IndexExpr:
		base := ev.resolvePlace(x.Base, locals)
		switch base.typ.Kind {
		case TyArray:
			idx := ev.evalIndex(x.Index, base.typ.Len, x.LBracket, locals)
			return placeRef{mem: base.mem, off: base.off + idx*base.typ.Elem.Size, typ: base.typ.Elem}
		case TySlice:
			sv, _ := base.ref.(*sliceView)
			if sv == nil {
				internalf("access through uninitialized slice")
			}
			checkArena(sv.mem)
			idx := ev.evalIndex(x.Index, sv.length, x.LBracket, locals)
			return placeRef{mem: sv.mem, off: sv.off + idx*sv.elemSize, typ: base.typ.Elem}
		case TyList:
			lh, _ := base.ref.(*listHeader)
			if lh == nil {
				internalf("access through uninitialized list")
			}
			checkArena(lh.mem)
			idx := ev.evalIndex(x.Index, lh.length, x.LBracket, locals)
			return placeRef{mem: lh.mem, off: idx * lh.elemSize, typ: base.typ.Elem}
		case TyStr:
			sv, _ := base.ref.(*strView)
			if sv == nil {
				internalf("access through uninitialized string")
			}
			checkArena(sv.mem)
			idx := ev.evalIndex(x.Index, int64(len(sv.mem.buf)), x.LBracket, locals)
			return placeRef{mem: sv.mem, off: idx, typ: TypeU8}
		default:
			internalf("cannot index type kind %d", base.typ.Kind)
			return placeRef{}
		}
	default:
		internalf("unexpected expression %T as place", e)
		return placeRef{}
	}
}

func (ev *evaluator) evalIndex(idxExpr Expr, length int64, lbr Pos, locals []localSlot) int64 {
	iv := ev.evalExpr(idxExpr, locals)
	if idxExpr.GetType().IsSigned() {
		idx := int64(iv.u)
		if idx < 0 || idx >= length {
			stopf("R0201", lbr, "index out of bounds")
		}
		return idx
	}
	if iv.u >= uint64(length) {
		stopf("R0201", lbr, "index out of bounds")
	}
	return int64(iv.u)
}

func (ev *evaluator) evalExpr(e Expr, locals []localSlot) Value {
	switch x := e.(type) {
	case *IntLitExpr:
		return evalIntLit(x)
	case *FloatLitExpr:
		return evalFloatLit(x)
	case *BoolLitExpr:
		return boolVal(x.Val)
	case *StringLitExpr:
		return Value{ref: &strView{mem: &memObj{id: ev.nextID(), buf: x.Val}}}
	case *IdentExpr:
		var s localSlot
		if x.IsGlobal {
			s = ev.globals[x.Slot]
		} else {
			s = locals[x.Slot]
		}
		switch x.Typ.Kind {
		case TySlice:
			sv, _ := s.ref.(*sliceView)
			if sv == nil {
				internalf("access through uninitialized slice")
			}
			checkArena(sv.mem)
			return Value{ref: sv}
		case TyList:
			lh, _ := s.ref.(*listHeader)
			if lh == nil {
				internalf("access through uninitialized list")
			}
			checkArena(lh.mem)
			return Value{ref: lh}
		case TyStr:
			sv, _ := s.ref.(*strView)
			if sv == nil {
				internalf("access through uninitialized string")
			}
			checkArena(sv.mem)
			return Value{ref: sv}
		case TyArena:
			ar, _ := s.ref.(*arenaObj)
			checkArenaObj(ar)
			return Value{ref: ar}
		default:
			checkArena(s.mem)
			return readVal(s.mem.buf, s.off, x.Typ)
		}
	case *ParenExpr:
		return ev.evalExpr(x.Inner, locals)
	case *UnaryExpr:
		return evalUnaryOp(x.Op, x.OpPos, x.Typ, ev.evalExpr(x.Operand, locals))
	case *BinaryExpr:
		if x.Op == TokAnd || x.Op == TokOr {
			lv := ev.evalExpr(x.Left, locals)
			if (x.Op == TokAnd && lv.u == 0) || (x.Op == TokOr && lv.u != 0) {
				return lv
			}
			return ev.evalExpr(x.Right, locals)
		}
		lv := ev.evalExpr(x.Left, locals)
		rv := ev.evalExpr(x.Right, locals)
		return evalBinaryOp(x.Op, x.OpPos, x.Left.GetType(), lv, rv)
	case *FieldExpr:
		if x.IsLen {
			bt := x.Base.GetType()
			var ref any
			var mem *memObj
			if isPlace(x.Base) {
				p := ev.resolvePlace(x.Base, locals)
				ref, mem = p.ref, p.mem
			} else {
				bv := ev.evalExpr(x.Base, locals)
				ref = bv.ref
			}
			switch bt.Kind {
			case TyArray:
				if mem != nil {
					checkArena(mem)
				}
				return Value{u: uint64(bt.Len)}
			case TySlice:
				sv, _ := ref.(*sliceView)
				if sv == nil {
					internalf("access through uninitialized slice")
				}
				checkArena(sv.mem)
				return Value{u: uint64(sv.length)}
			case TyList:
				lh, _ := ref.(*listHeader)
				if lh == nil {
					internalf("access through uninitialized list")
				}
				checkArena(lh.mem)
				return Value{u: uint64(lh.length)}
			case TyStr:
				sv, _ := ref.(*strView)
				if sv == nil {
					internalf("access through uninitialized string")
				}
				checkArena(sv.mem)
				return Value{u: uint64(len(sv.mem.buf))}
			}
			internalf("unexpected .len receiver type kind %d", bt.Kind)
		}
		if isPlace(x.Base) {
			p := ev.resolvePlace(x.Base, locals)
			checkArena(p.mem)
			f := p.typ.Fields[x.FieldIdx]
			return readVal(p.mem.buf, p.off+f.Offset, f.Type)
		}
		bv := ev.evalExpr(x.Base, locals)
		f := x.Base.GetType().Fields[x.FieldIdx]
		return readVal(bv.b, f.Offset, f.Type)
	case *IndexExpr:
		if isPlace(x.Base) {
			p := ev.resolvePlace(x, locals)
			checkArena(p.mem)
			return readVal(p.mem.buf, p.off, p.typ)
		}
		bv := ev.evalExpr(x.Base, locals)
		bt := x.Base.GetType()
		switch bt.Kind {
		case TyArray:
			idx := ev.evalIndex(x.Index, bt.Len, x.LBracket, locals)
			return readVal(bv.b, idx*bt.Elem.Size, bt.Elem)
		case TySlice:
			sv, _ := bv.ref.(*sliceView)
			if sv == nil {
				internalf("access through uninitialized slice")
			}
			checkArena(sv.mem)
			idx := ev.evalIndex(x.Index, sv.length, x.LBracket, locals)
			checkArena(sv.mem)
			return readVal(sv.mem.buf, sv.off+idx*sv.elemSize, bt.Elem)
		case TyList:
			lh, _ := bv.ref.(*listHeader)
			if lh == nil {
				internalf("access through uninitialized list")
			}
			checkArena(lh.mem)
			idx := ev.evalIndex(x.Index, lh.length, x.LBracket, locals)
			checkArena(lh.mem)
			return readVal(lh.mem.buf, idx*lh.elemSize, bt.Elem)
		case TyStr:
			sv, _ := bv.ref.(*strView)
			if sv == nil {
				internalf("access through uninitialized string")
			}
			checkArena(sv.mem)
			idx := ev.evalIndex(x.Index, int64(len(sv.mem.buf)), x.LBracket, locals)
			checkArena(sv.mem)
			return Value{u: uint64(sv.mem.buf[idx])}
		default:
			internalf("cannot index type kind %d", bt.Kind)
			return Value{}
		}
	case *CallExpr:
		return ev.evalCall(x, locals)
	case *StructLitExpr:
		buf := make([]byte, x.Typ.Size)
		for i, fi := range x.Fields {
			f := x.Typ.Fields[i]
			writeVal(buf, f.Offset, f.Type, ev.evalExpr(fi.Value, locals))
		}
		return Value{b: buf}
	case *ArrayLitExpr:
		buf := make([]byte, x.Typ.Size)
		elemSz := x.Typ.Elem.Size
		for i, el := range x.Elems {
			writeVal(buf, int64(i)*elemSz, x.Typ.Elem, ev.evalExpr(el, locals))
		}
		return Value{b: buf}
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

var sliceU8Type = NewSliceType(TypeU8)

func (ev *evaluator) evalRefSliceArg(arg Expr, locals []localSlot, callName string, push bool) *sliceView {
	if isPlace(arg) {
		p := ev.resolvePlace(arg, locals)
		slot, rec := ev.makeBorrow(p, sliceU8Type, false)
		if push {
			ev.pushPendingBorrow(rec, callName)
		} else {
			ev.checkBorrowConflict(rec, callName)
		}
		return slot.ref.(*sliceView)
	}
	v := ev.evalExpr(arg, locals)
	at := arg.GetType()
	switch at.Kind {
	case TyArray:
		return &sliceView{mem: &memObj{id: ev.nextID(), buf: v.b}, off: 0, elemSize: at.Elem.Size, length: at.Len}
	case TySlice:
		sv, _ := v.ref.(*sliceView)
		if sv == nil {
			internalf("access through uninitialized slice")
		}
		checkArena(sv.mem)
		return sv
	default:
		internalf("expected slice or array literal argument")
		return nil
	}
}

func (ev *evaluator) evalCall(call *CallExpr, locals []localSlot) Value {
	if call.Kind == CallUser {
		return ev.evalUserCall(call, locals)
	}
	return ev.evalBuiltinCall(call, locals)
}

func (ev *evaluator) evalUserCall(call *CallExpr, locals []localSlot) Value {
	base := len(ev.pendingBorrows)
	defer func() {
		if len(ev.pendingBorrows) > base {
			ev.pendingBorrows = ev.pendingBorrows[:base]
		}
	}()
	var args []localSlot
	if len(call.Args) > 0 {
		args = make([]localSlot, len(call.Args))
		for i, arg := range call.Args {
			mode := call.Fn.Params[i].Mode
			pt := call.Fn.ParamTypes[i]
			if mode == ModeNone {
				args[i] = ev.newValueSlot(pt, ev.evalExpr(arg, locals))
				continue
			}
			isMut := mode == ModeMut
			if isPlace(arg) {
				p := ev.resolvePlace(arg, locals)
				slot, rec := ev.makeBorrow(p, pt, isMut)
				ev.pushPendingBorrow(rec, call.Name)
				args[i] = slot
			} else {
				v := ev.evalExpr(arg, locals)
				if pt.Kind == TySlice && arg.GetType().Kind == TyArray {
					mem := &memObj{id: ev.nextID(), buf: v.b}
					args[i] = localSlot{ref: &sliceView{mem: mem, off: 0, elemSize: pt.Elem.Size, length: arg.GetType().Len}}
				} else {
					args[i] = ev.newValueSlot(pt, v)
				}
			}
		}
	}
	ev.pendingBorrows = ev.pendingBorrows[:base]
	if ev.stackUsed+call.Fn.FrameCost > StackBudget {
		stopf("R0401", call.NamePos, "stack budget exceeded")
	}
	ev.stackUsed += call.Fn.FrameCost
	res := ev.callFunc(call.Fn, args)
	ev.stackUsed -= call.Fn.FrameCost
	return res
}

func (ev *evaluator) evalBuiltinCall(call *CallExpr, locals []localSlot) Value {
	switch call.Kind {
	case CallConv:
		return evalConv(call.Args[0].GetType(), call.ConvType, ev.evalExpr(call.Args[0], locals), call.NamePos)
	case CallPrint:
		arg := call.Args[0]
		if arg.GetType().Kind == TyStr {
			var sv *strView
			if isPlace(arg) {
				p := ev.resolvePlace(arg, locals)
				slot, rec := ev.makeBorrow(p, TypeStr, false)
				ev.checkBorrowConflict(rec, "print")
				sv = slot.ref.(*strView)
			} else {
				sv, _ = ev.evalExpr(arg, locals).ref.(*strView)
				if sv == nil {
					internalf("access through uninitialized string")
				}
				checkArena(sv.mem)
			}
			if ev.writeLine != nil {
				line := make([]byte, len(sv.mem.buf)+1)
				copy(line, sv.mem.buf)
				line[len(sv.mem.buf)] = '\n'
				if err := ev.writeLine(line); err != nil {
					panic(&StopError{IsWriteErr: true})
				}
			}
			return Value{}
		}
		v := ev.evalExpr(arg, locals)
		if ev.writeLine != nil {
			if err := ev.writeLine([]byte(formatPrint(arg.GetType(), v) + "\n")); err != nil {
				panic(&StopError{IsWriteErr: true})
			}
		}
		return Value{}
	case CallAssert:
		if ev.evalExpr(call.Args[0], locals).u == 0 {
			stopf("R0301", call.NamePos, "assertion failed")
		}
		return Value{}
	case CallSelect:
		cv := ev.evalExpr(call.Args[0], locals)
		av := ev.evalExpr(call.Args[1], locals)
		bv := ev.evalExpr(call.Args[2], locals)
		if cv.u != 0 {
			return av
		}
		return bv
	case CallCopy:
		p := ev.resolvePlace(call.Args[0], locals)
		checkArena(p.mem)
		return readVal(p.mem.buf, p.off, p.typ)
	case CallZeroed:
		return zeroVal(call.Typ)
	case CallFilled:
		v := ev.evalExpr(call.Args[0], locals)
		buf := make([]byte, call.Typ.Size)
		if call.Typ.Len > 0 {
			elemSz := call.Typ.Elem.Size
			writeVal(buf, 0, call.Typ.Elem, v)
			total := call.Typ.Len * elemSz
			for filled := elemSz; filled < total; {
				n := min(filled, total-filled)
				copy(buf[filled:filled+n], buf[:n])
				filled += n
			}
		}
		return Value{b: buf}
	case CallClockNs:
		if ev.virtualClock {
			val := ev.clockCalls * 1000
			ev.clockCalls++
			return Value{u: val}
		}
		return Value{u: uint64(time.Since(ev.startTime).Nanoseconds())}
	case CallWrappingAdd:
		return truncateInt(call.Typ, ev.evalExpr(call.Args[0], locals).u+ev.evalExpr(call.Args[1], locals).u)
	case CallWrappingSub:
		return truncateInt(call.Typ, ev.evalExpr(call.Args[0], locals).u-ev.evalExpr(call.Args[1], locals).u)
	case CallWrappingMul:
		return truncateInt(call.Typ, ev.evalExpr(call.Args[0], locals).u*ev.evalExpr(call.Args[1], locals).u)
	case CallWrappingNeg:
		return truncateInt(call.Typ, -ev.evalExpr(call.Args[0], locals).u)
	case CallWrappingShl:
		av := ev.evalExpr(call.Args[0], locals)
		nv := ev.evalExpr(call.Args[1], locals)
		if nv.u >= uint64(call.Typ.BitWidth()) {
			stopf("R0103", call.NamePos, "shift amount out of range")
		}
		return truncateInt(call.Typ, av.u<<nv.u)
	case CallAllocZeroed:
		base := len(ev.pendingBorrows)
		defer func() {
			if len(ev.pendingBorrows) > base {
				ev.pendingBorrows = ev.pendingBorrows[:base]
			}
		}()
		slot, rec := ev.makeBorrow(ev.resolvePlace(call.Args[0], locals), TypeArena, true)
		ev.pushPendingBorrow(rec, "alloc_zeroed")
		n := int64(ev.evalExpr(call.Args[1], locals).u)
		ev.pendingBorrows = ev.pendingBorrows[:base]
		elem := call.Typ.Elem
		mem := ev.allocArena(slot.ref.(*arenaObj), n, elem.Size, elem.Align, call.NamePos)
		return Value{ref: &sliceView{mem: mem, off: 0, elemSize: elem.Size, length: n, viewID: ev.nextID()}}
	case CallAllocFilled:
		base := len(ev.pendingBorrows)
		defer func() {
			if len(ev.pendingBorrows) > base {
				ev.pendingBorrows = ev.pendingBorrows[:base]
			}
		}()
		slot, rec := ev.makeBorrow(ev.resolvePlace(call.Args[0], locals), TypeArena, true)
		ev.pushPendingBorrow(rec, "alloc_filled")
		n := int64(ev.evalExpr(call.Args[1], locals).u)
		v := ev.evalExpr(call.Args[2], locals)
		ev.pendingBorrows = ev.pendingBorrows[:base]
		elem := call.Typ.Elem
		mem := ev.allocArena(slot.ref.(*arenaObj), n, elem.Size, elem.Align, call.NamePos)
		if n > 0 {
			elemSz := elem.Size
			writeVal(mem.buf, 0, elem, v)
			total := n * elemSz
			for filled := elemSz; filled < total; {
				chunk := min(filled, total-filled)
				copy(mem.buf[filled:filled+chunk], mem.buf[:chunk])
				filled += chunk
			}
		}
		return Value{ref: &sliceView{mem: mem, off: 0, elemSize: elem.Size, length: n, viewID: ev.nextID()}}
	case CallAllocList:
		base := len(ev.pendingBorrows)
		defer func() {
			if len(ev.pendingBorrows) > base {
				ev.pendingBorrows = ev.pendingBorrows[:base]
			}
		}()
		slot, rec := ev.makeBorrow(ev.resolvePlace(call.Args[0], locals), TypeArena, true)
		ev.pushPendingBorrow(rec, "alloc_list")
		n := int64(ev.evalExpr(call.Args[1], locals).u)
		ev.pendingBorrows = ev.pendingBorrows[:base]
		elem := call.Typ.Elem
		mem := ev.allocArena(slot.ref.(*arenaObj), n, elem.Size, elem.Align, call.NamePos)
		return Value{ref: &listHeader{mem: mem, elemSize: elem.Size, length: 0, capacity: n}}
	case CallAppend:
		base := len(ev.pendingBorrows)
		defer func() {
			if len(ev.pendingBorrows) > base {
				ev.pendingBorrows = ev.pendingBorrows[:base]
			}
		}()
		slot, rec := ev.makeBorrow(ev.resolvePlace(call.Args[0], locals), call.Args[0].GetType(), true)
		ev.pushPendingBorrow(rec, "append")
		v := ev.evalExpr(call.Args[1], locals)
		ev.pendingBorrows = ev.pendingBorrows[:base]
		lh := slot.ref.(*listHeader)
		checkArena(lh.mem)
		if lh.length >= lh.capacity {
			stopf("R0504", call.NamePos, "append to full list")
		}
		writeVal(lh.mem.buf, lh.length*lh.elemSize, call.Args[0].GetType().Elem, v)
		lh.length++
		return Value{}
	case CallClear:
		slot, rec := ev.makeBorrow(ev.resolvePlace(call.Args[0], locals), call.Args[0].GetType(), true)
		ev.checkBorrowConflict(rec, "clear")
		lh := slot.ref.(*listHeader)
		lh.length = 0
		return Value{}
	case CallCopyString:
		base := len(ev.pendingBorrows)
		defer func() {
			if len(ev.pendingBorrows) > base {
				ev.pendingBorrows = ev.pendingBorrows[:base]
			}
		}()
		slot0, rec0 := ev.makeBorrow(ev.resolvePlace(call.Args[0], locals), TypeArena, true)
		ev.pushPendingBorrow(rec0, "copy_string")
		sv := ev.evalRefSliceArg(call.Args[1], locals, "copy_string", true)
		ev.pendingBorrows = ev.pendingBorrows[:base]
		bytes := sv.mem.buf[sv.off : sv.off+sv.length]
		if !isValidUTF8(bytes) {
			stopf("R0505", call.NamePos, "invalid UTF-8")
		}
		mem := ev.allocArena(slot0.ref.(*arenaObj), sv.length, 1, 1, call.NamePos)
		copy(mem.buf, bytes)
		return Value{ref: &strView{mem: mem}}
	case CallIsUTF8:
		sv := ev.evalRefSliceArg(call.Args[0], locals, "is_utf8", false)
		bytes := sv.mem.buf[sv.off : sv.off+sv.length]
		return boolVal(isValidUTF8(bytes))
	default:
		panic(fmt.Sprintf("unexpected CallKind: %d", call.Kind))
	}
}

func (ev *evaluator) makeBorrow(p placeRef, pt *Type, isMut bool) (localSlot, borrowRec) {
	switch pt.Kind {
	case TySlice:
		switch p.typ.Kind {
		case TySlice:
			sv, _ := p.ref.(*sliceView)
			if sv == nil {
				internalf("access through uninitialized slice")
			}
			checkArena(sv.mem)
			rec := borrowRec{
				isMut:  isMut,
				viewID: sv.viewID,
				mem:    sv.mem,
				start:  sv.off,
				end:    sv.off + sv.length*sv.elemSize,
			}
			return localSlot{ref: sv}, rec
		case TyArray:
			checkArena(p.mem)
			sv := &sliceView{mem: p.mem, off: p.off, elemSize: p.typ.Elem.Size, length: p.typ.Len}
			rec := borrowRec{
				isMut: isMut,
				mem:   p.mem,
				start: p.off,
				end:   p.off + p.typ.Len*p.typ.Elem.Size,
			}
			return localSlot{ref: sv}, rec
		case TyList:
			lh, _ := p.ref.(*listHeader)
			if lh == nil {
				internalf("access through uninitialized list")
			}
			checkArena(lh.mem)
			sv := &sliceView{mem: lh.mem, off: 0, elemSize: lh.elemSize, length: lh.length}
			rec := borrowRec{
				isMut:   isMut,
				listPtr: lh,
				mem:     lh.mem,
				start:   0,
				end:     lh.length * lh.elemSize,
			}
			return localSlot{ref: sv}, rec
		default:
			internalf("cannot borrow type kind %d as slice", p.typ.Kind)
			return localSlot{}, borrowRec{}
		}
	case TyList:
		lh, _ := p.ref.(*listHeader)
		if lh == nil {
			internalf("access through uninitialized list")
		}
		checkArena(lh.mem)
		rec := borrowRec{
			isMut:   isMut,
			listPtr: lh,
			mem:     lh.mem,
			start:   0,
			end:     lh.capacity * lh.elemSize,
		}
		return localSlot{ref: lh}, rec
	case TyStr:
		sv, _ := p.ref.(*strView)
		if sv == nil {
			internalf("access through uninitialized string")
		}
		checkArena(sv.mem)
		rec := borrowRec{
			isMut: isMut,
			mem:   sv.mem,
			start: 0,
			end:   int64(len(sv.mem.buf)),
		}
		return localSlot{ref: sv}, rec
	case TyArena:
		ar, _ := p.ref.(*arenaObj)
		checkArenaObj(ar)
		rec := borrowRec{
			isMut:   isMut,
			arenaID: ar.id,
		}
		return localSlot{ref: ar}, rec
	default:
		checkArena(p.mem)
		rec := borrowRec{
			isMut: isMut,
			mem:   p.mem,
			start: p.off,
			end:   p.off + p.typ.Size,
		}
		return localSlot{mem: p.mem, off: p.off}, rec
	}
}

// isValidUTF8 checks the exact byte sequences in spec 5.12.
func isValidUTF8(b []byte) bool {
	i, n := 0, len(b)
	for i < n {
		c0 := b[i]
		switch {
		case c0 <= 0x7F:
			i++
		case c0 >= 0xC2 && c0 <= 0xDF:
			if i+1 >= n || b[i+1] < 0x80 || b[i+1] > 0xBF {
				return false
			}
			i += 2
		case c0 == 0xE0:
			if i+2 >= n || b[i+1] < 0xA0 || b[i+1] > 0xBF || b[i+2] < 0x80 || b[i+2] > 0xBF {
				return false
			}
			i += 3
		case (c0 >= 0xE1 && c0 <= 0xEC) || (c0 >= 0xEE && c0 <= 0xEF):
			if i+2 >= n || b[i+1] < 0x80 || b[i+1] > 0xBF || b[i+2] < 0x80 || b[i+2] > 0xBF {
				return false
			}
			i += 3
		case c0 == 0xED:
			if i+2 >= n || b[i+1] < 0x80 || b[i+1] > 0x9F || b[i+2] < 0x80 || b[i+2] > 0xBF {
				return false
			}
			i += 3
		case c0 == 0xF0:
			if i+3 >= n || b[i+1] < 0x90 || b[i+1] > 0xBF || b[i+2] < 0x80 || b[i+2] > 0xBF || b[i+3] < 0x80 || b[i+3] > 0xBF {
				return false
			}
			i += 4
		case c0 >= 0xF1 && c0 <= 0xF3:
			if i+3 >= n || b[i+1] < 0x80 || b[i+1] > 0xBF || b[i+2] < 0x80 || b[i+2] > 0xBF || b[i+3] < 0x80 || b[i+3] > 0xBF {
				return false
			}
			i += 4
		case c0 == 0xF4:
			if i+3 >= n || b[i+1] < 0x80 || b[i+1] > 0x8F || b[i+2] < 0x80 || b[i+2] > 0xBF || b[i+3] < 0x80 || b[i+3] > 0xBF {
				return false
			}
			i += 4
		default:
			return false
		}
	}
	return true
}

func evalIntLit(e *IntLitExpr) Value {
	clean := strings.ReplaceAll(e.Text, "_", "")
	base := 10
	if strings.HasPrefix(clean, "0x") {
		base, clean = 16, clean[2:]
	} else if strings.HasPrefix(clean, "0b") {
		base, clean = 2, clean[2:]
	}
	u, err := strconv.ParseUint(clean, base, 64)
	if err != nil {
		failf("bad int literal %q: %v", e.Text, err)
	}
	if e.Neg {
		if u == 1<<63 {
			return Value{u: 1 << 63}
		}
		return Value{u: uint64(-int64(u))}
	}
	return Value{u: u}
}

func evalFloatLit(e *FloatLitExpr) Value {
	clean := strings.ReplaceAll(e.Text, "_", "")
	if e.Neg {
		clean = "-" + clean
	}
	switch e.Typ.Kind {
	case TyF32:
		f, err := strconv.ParseFloat(clean, 32)
		if err != nil {
			failf("bad f32 literal %q: %v", e.Text, err)
		}
		return Value{u: uint64(math.Float32bits(float32(f)))}
	case TyF64:
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			failf("bad f64 literal %q: %v", e.Text, err)
		}
		return Value{u: math.Float64bits(f)}
	default:
		failf("unexpected float literal type kind: %d", e.Typ.Kind)
		return Value{}
	}
}

func truncateInt(typ *Type, u uint64) Value {
	switch typ.Kind {
	case TyI8:
		return Value{u: uint64(int64(int8(u)))}
	case TyI16:
		return Value{u: uint64(int64(int16(u)))}
	case TyI32:
		return Value{u: uint64(int64(int32(u)))}
	case TyI64, TyU64:
		return Value{u: u}
	case TyU8:
		return Value{u: u & 0xFF}
	case TyU16:
		return Value{u: u & 0xFFFF}
	case TyU32:
		return Value{u: u & 0xFFFFFFFF}
	default:
		panic(fmt.Sprintf("unexpected integer type kind: %d", typ.Kind))
	}
}

func evalUnaryOp(op TokenKind, pos Pos, typ *Type, v Value) Value {
	switch op {
	case TokNot:
		return boolVal(v.u == 0)
	case TokTilde:
		return truncateInt(typ, ^v.u)
	case TokMinus:
		switch typ.Kind {
		case TyF32:
			return Value{u: uint64(math.Float32bits(-math.Float32frombits(uint32(v.u))))}
		case TyF64:
			return Value{u: math.Float64bits(-math.Float64frombits(v.u))}
		case TyI8, TyI16, TyI32, TyI64:
			x := int64(v.u)
			if x == typ.MinSigned() {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(-x)}
		default:
			panic(fmt.Sprintf("unexpected unary minus type kind: %d", typ.Kind))
		}
	default:
		panic(fmt.Sprintf("unexpected unary op: %d", op))
	}
}

func evalFloatBin[T float32 | float64](op TokenKind, a, b T, toBits func(T) uint64) Value {
	switch op {
	case TokPlus:
		return Value{u: toBits(a + b)}
	case TokMinus:
		return Value{u: toBits(a - b)}
	case TokStar:
		return Value{u: toBits(a * b)}
	case TokSlash:
		return Value{u: toBits(a / b)}
	case TokEqEq:
		return boolVal(a == b)
	case TokNotEq:
		return boolVal(a != b)
	case TokLt:
		return boolVal(a < b)
	case TokLtEq:
		return boolVal(a <= b)
	case TokGt:
		return boolVal(a > b)
	case TokGtEq:
		return boolVal(a >= b)
	default:
		panic(fmt.Sprintf("unexpected float binary op: %d", op))
	}
}

func evalBinaryOp(op TokenKind, pos Pos, typ *Type, lv, rv Value) Value {
	switch {
	case typ.Kind == TyBool:
		switch op {
		case TokEqEq:
			return boolVal(lv.u == rv.u)
		case TokNotEq:
			return boolVal(lv.u != rv.u)
		default:
			panic(fmt.Sprintf("unexpected bool binary op: %d", op))
		}
	case typ.Kind == TyF32:
		return evalFloatBin(op, math.Float32frombits(uint32(lv.u)), math.Float32frombits(uint32(rv.u)),
			func(f float32) uint64 { return uint64(math.Float32bits(f)) })
	case typ.Kind == TyF64:
		return evalFloatBin(op, math.Float64frombits(lv.u), math.Float64frombits(rv.u), math.Float64bits)
	case typ.IsSigned():
		a, b := int64(lv.u), int64(rv.u)
		minV, maxV := typ.MinSigned(), typ.MaxSigned()
		switch op {
		case TokPlus:
			if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) || a+b < minV || a+b > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(a + b)}
		case TokMinus:
			if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) || a-b < minV || a-b > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(a - b)}
		case TokStar:
			if a == 0 || b == 0 {
				return Value{u: 0}
			}
			if (a == math.MinInt64 && b == -1) || (b == math.MinInt64 && a == -1) {
				stopf("R0101", pos, "integer overflow")
			}
			res := a * b
			if res/a != b || res < minV || res > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(res)}
		case TokSlash, TokPercent:
			if b == 0 {
				stopf("R0102", pos, "division by zero")
			}
			if a == minV && b == -1 {
				stopf("R0101", pos, "integer overflow")
			}
			if op == TokSlash {
				return Value{u: uint64(a / b)}
			}
			return Value{u: uint64(a % b)}
		case TokAmp:
			return truncateInt(typ, lv.u&rv.u)
		case TokPipe:
			return truncateInt(typ, lv.u|rv.u)
		case TokCaret:
			return truncateInt(typ, lv.u^rv.u)
		case TokShl:
			if rv.u >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			res := int64(truncateInt(typ, lv.u<<rv.u).u)
			if res>>rv.u != a {
				stopf("R0101", pos, "shift overflow")
			}
			return Value{u: uint64(res)}
		case TokShr:
			if rv.u >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			return Value{u: uint64(a >> rv.u)}
		case TokEqEq:
			return boolVal(a == b)
		case TokNotEq:
			return boolVal(a != b)
		case TokLt:
			return boolVal(a < b)
		case TokLtEq:
			return boolVal(a <= b)
		case TokGt:
			return boolVal(a > b)
		case TokGtEq:
			return boolVal(a >= b)
		default:
			panic(fmt.Sprintf("unexpected signed binary op: %d", op))
		}
	case typ.IsUnsigned():
		a, b, maxV := lv.u, rv.u, typ.MaxUnsigned()
		switch op {
		case TokPlus:
			res, carry := bits.Add64(a, b, 0)
			if carry != 0 || res > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: res}
		case TokMinus:
			if a < b {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: a - b}
		case TokStar:
			hi, lo := bits.Mul64(a, b)
			if hi != 0 || lo > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: lo}
		case TokSlash, TokPercent:
			if b == 0 {
				stopf("R0102", pos, "division by zero")
			}
			if op == TokSlash {
				return Value{u: a / b}
			}
			return Value{u: a % b}
		case TokAmp:
			return Value{u: a & b}
		case TokPipe:
			return Value{u: a | b}
		case TokCaret:
			return Value{u: a ^ b}
		case TokShl:
			if b >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			res := (a << b) & maxV
			if res>>b != a {
				stopf("R0101", pos, "shift overflow")
			}
			return Value{u: res}
		case TokShr:
			if b >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			return Value{u: a >> b}
		case TokEqEq:
			return boolVal(a == b)
		case TokNotEq:
			return boolVal(a != b)
		case TokLt:
			return boolVal(a < b)
		case TokLtEq:
			return boolVal(a <= b)
		case TokGt:
			return boolVal(a > b)
		case TokGtEq:
			return boolVal(a >= b)
		default:
			panic(fmt.Sprintf("unexpected unsigned binary op: %d", op))
		}
	default:
		panic(fmt.Sprintf("unexpected binary op type kind: %d", typ.Kind))
	}
}

func boolVal(b bool) Value {
	if b {
		return Value{u: 1}
	}
	return Value{u: 0}
}

func evalConv(from, to *Type, v Value, pos Pos) Value {
	if from.IsInt() && to.IsInt() {
		if from.IsSigned() && to.IsSigned() {
			x := int64(v.u)
			if x < to.MinSigned() || x > to.MaxSigned() {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: uint64(x)}
		}
		if from.IsSigned() && to.IsUnsigned() {
			x := int64(v.u)
			if x < 0 || uint64(x) > to.MaxUnsigned() {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: uint64(x)}
		}
		if from.IsUnsigned() && to.IsSigned() {
			if v.u > uint64(to.MaxSigned()) {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: v.u}
		}
		if v.u > to.MaxUnsigned() {
			stopf("R0104", pos, "conversion out of range")
		}
		return Value{u: v.u}
	}
	if from.IsInt() && to.IsFloat() {
		if from.IsSigned() {
			if to.Kind == TyF32 {
				return Value{u: uint64(math.Float32bits(float32(int64(v.u))))}
			}
			return Value{u: math.Float64bits(float64(int64(v.u)))}
		}
		if to.Kind == TyF32 {
			return Value{u: uint64(math.Float32bits(float32(v.u)))}
		}
		return Value{u: math.Float64bits(float64(v.u))}
	}
	if from.IsFloat() && to.IsInt() {
		var f float64
		if from.Kind == TyF32 {
			f = float64(math.Float32frombits(uint32(v.u)))
		} else {
			f = math.Float64frombits(v.u)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			stopf("R0104", pos, "float conversion out of range")
		}
		t := math.Trunc(f)
		switch to.Kind {
		case TyI8, TyI16, TyI32:
			if t < float64(to.MinSigned()) || t > float64(to.MaxSigned()) {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(int64(t))}
		case TyI64:
			if t < -9223372036854775808.0 || t >= 9223372036854775808.0 {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(int64(t))}
		case TyU8, TyU16, TyU32:
			if t < 0 || t > float64(to.MaxUnsigned()) {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(t)}
		case TyU64:
			if t < 0 || t >= 18446744073709551616.0 {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(t)}
		default:
			panic(fmt.Sprintf("unexpected integer target kind: %d", to.Kind))
		}
	}
	if from.Kind == TyF64 && to.Kind == TyF32 {
		return Value{u: uint64(math.Float32bits(float32(math.Float64frombits(v.u))))}
	}
	if from.Kind == TyF32 && to.Kind == TyF64 {
		return Value{u: math.Float64bits(float64(math.Float32frombits(uint32(v.u))))}
	}
	panic(fmt.Sprintf("unexpected conversion %d -> %d", from.Kind, to.Kind))
}

func formatPrint(typ *Type, v Value) string {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		return strconv.FormatInt(int64(v.u), 10)
	case TyU8, TyU16, TyU32, TyU64:
		return strconv.FormatUint(v.u, 10)
	case TyBool:
		if v.u != 0 {
			return "true"
		}
		return "false"
	case TyF32:
		return formatFloat(float64(math.Float32frombits(uint32(v.u))), 9)
	case TyF64:
		return formatFloat(math.Float64frombits(v.u), 17)
	default:
		panic(fmt.Sprintf("unexpected print type kind: %d", typ.Kind))
	}
}

func formatFloat(f float64, prec int) string {
	if math.IsNaN(f) {
		return "nan"
	}
	if math.IsInf(f, 1) {
		return "inf"
	}
	if math.IsInf(f, -1) {
		return "-inf"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	return strconv.FormatFloat(f, 'g', prec, 64)
}
