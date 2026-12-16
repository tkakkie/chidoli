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
	mem      *memObj
}

type memObj struct {
	id     uint64
	arena  *arenaObj
	buf    []byte
	uninit bool      // false means all bytes in buf are initialized
	inited []memSpan // sorted, merged, disjoint [start, end) spans when uninit is true
}

func (m *memObj) markInit(off, size int64) {
	if !m.uninit || size <= 0 {
		return
	}
	start, end := off, off+size
	if start <= 0 && end >= int64(len(m.buf)) {
		m.uninit = false
		m.inited = nil
		return
	}
	// Find first span with span.end >= start.
	lo, hi := 0, len(m.inited)
	for lo < hi {
		mid := lo + (hi-lo)/2
		if m.inited[mid].end < start {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	i := lo
	j := i
	for j < len(m.inited) && m.inited[j].start <= end {
		if m.inited[j].start < start {
			start = m.inited[j].start
		}
		if m.inited[j].end > end {
			end = m.inited[j].end
		}
		j++
	}
	merged := memSpan{start: start, end: end}
	if i == j {
		m.inited = append(m.inited, memSpan{})
		copy(m.inited[i+1:], m.inited[i:])
		m.inited[i] = merged
	} else {
		m.inited[i] = merged
		if j > i+1 {
			copy(m.inited[i+1:], m.inited[j:])
			m.inited = m.inited[:len(m.inited)-(j-i-1)]
		}
	}
	if len(m.inited) == 1 && m.inited[0].start <= 0 && m.inited[0].end >= int64(len(m.buf)) {
		m.uninit = false
		m.inited = nil
	}
}

func (m *memObj) isInit(off, size int64) bool {
	if !m.uninit || size <= 0 {
		return true
	}
	start, end := off, off+size
	lo, hi := 0, len(m.inited)
	for lo < hi {
		mid := lo + (hi-lo)/2
		if m.inited[mid].start <= start {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	idx := lo - 1
	return idx >= 0 && m.inited[idx].end >= end
}

func checkInit(mem *memObj, off, size int64) {
	if !mem.isInit(off, size) {
		internalf("read of uninitialized memory")
	}
}

type listHeader struct {
	mem      *memObj
	off      int64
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
	mem    *memObj
	off    int64
	length int64
}

type Value struct {
	u   uint64
	ref any // []byte, *sliceView, *listHeader, *strView, or *arenaObj
}

func (v Value) bytes() []byte {
	b, _ := v.ref.([]byte)
	return b
}

type localSlot struct {
	mem *memObj
	off int64
	ref any // *sliceView, *listHeader, *strView, or *arenaObj
}

type placeRef struct {
	mem     *memObj
	off     int64
	typ     *Type
	ref     any         // *sliceView, *listHeader, *strView, or *arenaObj
	list    *listHeader // non-nil when rooted in a list element
	listIdx int64       // element index in list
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

type memSpan struct {
	start int64
	end   int64
}

type borrowIndex struct {
	count  int
	arenas map[uint64]int
	lists  map[*listHeader]int
	views  map[uint64]int
	mems   map[*memObj]map[memSpan]int
}

type StopError struct {
	Code       string
	Pos        Pos
	Msg        string
	IsWriteErr bool
	IsMemErr   bool
	IsInternal bool
}

type RunOptions struct {
	VirtualClock bool
	WriteLine    func([]byte) error
	AllocArena   func(size int64) ([]byte, error)
	FreeArena    func([]byte)
}

type frame struct {
	fn         *FnDecl
	code       []instr
	pc         int
	locals     []localSlot
	opBase     int
	arenaBase  int
	borrowBase int
}

type evaluator struct {
	globals         []localSlot
	frames          []frame
	operands        []Value
	places          []placeRef
	callArgs        []localSlot
	openArenas      []*arenaObj
	virtualClock    bool
	clockCalls      uint64
	startTime       time.Time
	stackUsed       int64
	arenaBudgetUsed int64
	nextObjID       uint64
	pendingBorrows  []borrowRec
	mutBorrows      borrowIndex
	refBorrows      borrowIndex
	borrowChecks    uint64
	writeLine       func([]byte) error
	allocArenaMem   func(int64) ([]byte, error)
	freeArenaMem    func([]byte)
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

func (ev *evaluator) allocArena(ar *arenaObj, n, elemSize, elemAlign int64, pos Pos) (*memObj, int64) {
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
	return ar.mem, start
}

func (idx *borrowIndex) add(rec borrowRec) {
	idx.count++
	if rec.arenaID != 0 {
		if idx.arenas == nil {
			idx.arenas = make(map[uint64]int)
		}
		idx.arenas[rec.arenaID]++
	}
	if rec.listPtr != nil {
		if idx.lists == nil {
			idx.lists = make(map[*listHeader]int)
		}
		idx.lists[rec.listPtr]++
	}
	if rec.viewID != 0 {
		if idx.views == nil {
			idx.views = make(map[uint64]int)
		}
		idx.views[rec.viewID]++
	}
	if rec.mem != nil {
		if idx.mems == nil {
			idx.mems = make(map[*memObj]map[memSpan]int)
		}
		spans := idx.mems[rec.mem]
		if spans == nil {
			spans = make(map[memSpan]int)
			idx.mems[rec.mem] = spans
		}
		spans[memSpan{start: rec.start, end: rec.end}]++
	}
}

func (idx *borrowIndex) remove(rec borrowRec) {
	idx.count--
	if rec.arenaID != 0 {
		if n := idx.arenas[rec.arenaID] - 1; n <= 0 {
			delete(idx.arenas, rec.arenaID)
		} else {
			idx.arenas[rec.arenaID] = n
		}
	}
	if rec.listPtr != nil {
		if n := idx.lists[rec.listPtr] - 1; n <= 0 {
			delete(idx.lists, rec.listPtr)
		} else {
			idx.lists[rec.listPtr] = n
		}
	}
	if rec.viewID != 0 {
		if n := idx.views[rec.viewID] - 1; n <= 0 {
			delete(idx.views, rec.viewID)
		} else {
			idx.views[rec.viewID] = n
		}
	}
	if rec.mem != nil {
		if spans := idx.mems[rec.mem]; spans != nil {
			sp := memSpan{start: rec.start, end: rec.end}
			if n := spans[sp] - 1; n <= 0 {
				delete(spans, sp)
				if len(spans) == 0 {
					delete(idx.mems, rec.mem)
				}
			} else {
				spans[sp] = n
			}
		}
	}
}

func (idx *borrowIndex) conflicts(rec borrowRec, comparisons *uint64) bool {
	if rec.arenaID != 0 && idx.arenas[rec.arenaID] > 0 {
		*comparisons++
		return true
	}
	if rec.listPtr != nil && idx.lists[rec.listPtr] > 0 {
		*comparisons++
		return true
	}
	if rec.viewID != 0 && idx.views[rec.viewID] > 0 {
		*comparisons++
		return true
	}
	if rec.mem != nil {
		for sp := range idx.mems[rec.mem] {
			*comparisons++
			if spansOverlap(sp.start, sp.end, rec.start, rec.end) {
				return true
			}
		}
	}
	return false
}

func spansOverlap(aStart, aEnd, bStart, bEnd int64) bool {
	if aStart < aEnd && bStart < bEnd {
		return aStart < bEnd && bStart < aEnd
	}
	if aStart == aEnd && bStart == bEnd {
		return aStart == bStart
	}
	if aStart == aEnd {
		return bStart <= aStart && aStart < bEnd
	}
	return aStart <= bStart && bStart < aEnd
}

func (ev *evaluator) checkBorrowConflict(rec borrowRec, callName string) {
	if ev.mutBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("conflicting borrows in call to %s", callName)
	}
	if rec.isMut && ev.refBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("conflicting borrows in call to %s", callName)
	}
}

func (ev *evaluator) checkMutReadMem(mem *memObj, start, end int64, list *listHeader) {
	rec := borrowRec{listPtr: list, mem: mem, start: start, end: end}
	if ev.mutBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("read of place with pending mut borrow")
	}
}

func (ev *evaluator) checkMutReadRec(rec borrowRec) {
	if ev.mutBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("read of place with pending mut borrow")
	}
}

func (ev *evaluator) pushPendingBorrow(rec borrowRec, callName string) {
	ev.checkBorrowConflict(rec, callName)
	ev.pendingBorrows = append(ev.pendingBorrows, rec)
	if rec.isMut {
		ev.mutBorrows.add(rec)
	} else {
		ev.refBorrows.add(rec)
	}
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
		return localSlot{mem: &memObj{id: ev.nextID(), buf: make([]byte, typ.Size), uninit: true}, off: 0}
	}
	return localSlot{}
}

func Run(cp *CheckedProgram, opts RunOptions) *StopError {
	stop, _ := runWithStats(cp, opts)
	return stop
}

func runWithStats(cp *CheckedProgram, opts RunOptions) (stop *StopError, borrowChecks uint64) {
	allocFn := opts.AllocArena
	if allocFn == nil {
		allocFn = osAllocArena
	}
	freeFn := opts.FreeArena
	if freeFn == nil {
		freeFn = osFreeArena
	}
	ev := &evaluator{
		globals:       make([]localSlot, len(cp.Program.Globals)),
		virtualClock:  opts.VirtualClock,
		startTime:     time.Now(),
		stackUsed:     cp.Main.FrameCost,
		writeLine:     opts.WriteLine,
		allocArenaMem: allocFn,
		freeArenaMem:  freeFn,
	}
	defer func() {
		borrowChecks = ev.borrowChecks
		ev.closeArenasTo(0)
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
	for i, g := range cp.Program.Globals {
		if g.ResolvedType != nil {
			ev.globals[i] = ev.newValueSlot(g.ResolvedType, cp.GlobalVals[i])
		}
	}
	ev.pushFrame(cp.Main, cp.Main.code, 0)
	ev.exec()
	return nil, ev.borrowChecks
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
	ev.frames = ev.frames[:0]
	ev.operands = ev.operands[:0]
	ev.places = ev.places[:0]
	ev.callArgs = ev.callArgs[:0]
	ev.openArenas = ev.openArenas[:0]
	ev.popBorrows(len(ev.pendingBorrows))
	ev.pushFrame(nil, lowerExpr(e), 0)
	ev.exec()
	return ev.popOp(), nil
}

func zeroVal(typ *Type) Value {
	if typ.IsComposite() {
		return Value{ref: make([]byte, typ.Size)}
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
		return Value{ref: cp}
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
		copy(buf[off:off+typ.Size], v.bytes())
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", typ.Kind))
	}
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

var sliceU8Type = NewSliceType(TypeU8)

func (ev *evaluator) makeBorrow(p placeRef, pt *Type, isMut bool) (localSlot, borrowRec) {
	if p.list != nil && p.listIdx >= p.list.length {
		internalf("access to list element %d past length %d", p.listIdx, p.list.length)
	}
	switch pt.Kind {
	case TySlice:
		switch p.typ.Kind {
		case TySlice:
			sv, _ := p.ref.(*sliceView)
			if sv == nil {
				internalf("access through uninitialized slice")
			}
			checkArena(sv.mem)
			checkInit(sv.mem, sv.off, sv.length*sv.elemSize)
			mem := sv.mem
			end := sv.off + sv.length*sv.elemSize
			if sv.viewID != 0 && sv.off == end {
				mem = nil
			}
			rec := borrowRec{
				isMut:  isMut,
				viewID: sv.viewID,
				mem:    mem,
				start:  sv.off,
				end:    end,
			}
			return localSlot{ref: sv}, rec
		case TyArray:
			checkArena(p.mem)
			checkInit(p.mem, p.off, p.typ.Size)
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
			sv := &sliceView{mem: lh.mem, off: lh.off, elemSize: lh.elemSize, length: lh.length}
			mem := lh.mem
			end := lh.off + lh.length*lh.elemSize
			if lh.off == end {
				mem = nil
			}
			rec := borrowRec{
				isMut:   isMut,
				listPtr: lh,
				mem:     mem,
				start:   lh.off,
				end:     end,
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
		mem := lh.mem
		end := lh.off + lh.capacity*lh.elemSize
		if lh.off == end {
			mem = nil
		}
		rec := borrowRec{
			isMut:   isMut,
			listPtr: lh,
			mem:     mem,
			start:   lh.off,
			end:     end,
		}
		return localSlot{ref: lh}, rec
	case TyStr:
		sv, _ := p.ref.(*strView)
		if sv == nil {
			internalf("access through uninitialized string")
		}
		checkArena(sv.mem)
		mem := sv.mem
		end := sv.off + sv.length
		if sv.off == end {
			mem = nil
		}
		rec := borrowRec{
			isMut: isMut,
			mem:   mem,
			start: sv.off,
			end:   end,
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
		checkInit(p.mem, p.off, p.typ.Size)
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
