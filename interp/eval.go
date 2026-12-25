package interp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"
	"weak"
)

const (
	StackBudget int64 = 64 * 1024 * 1024
	ArenaBudget int64 = 1024 * 1024 * 1024

	// maxFrameByteLocal is the largest byte-stored local variable placed in
	// frame.bytes instead of allocating its own memObj and localSlot.
	maxFrameByteLocal int64 = 256
	// maxFrameBytes is the most bytes a single call frame reserves in
	// frame.bytes. Locals that would exceed it get their own memObj.
	maxFrameBytes int64 = 4096
)

func isFrameByteType(typ *Type) bool {
	return typ != nil && typ.storage() == storeBytes && typ.Size <= maxFrameByteLocal
}

// appendWeak appends a weak pointer to p, first compacting away entries whose
// targets were already collected whenever s is at capacity. When compaction
// leaves the slice more than half full, it grows to twice the live length so
// appends stay amortized.
func appendWeak[T any](s []weak.Pointer[T], p *T) []weak.Pointer[T] {
	if len(s) == cap(s) && len(s) > 0 {
		n := 0
		for _, wp := range s {
			if wp.Value() != nil {
				s[n] = wp
				n++
			}
		}
		if n > cap(s)/2 {
			grown := make([]weak.Pointer[T], n, 2*n)
			copy(grown, s[:n])
			s = grown
		} else {
			clear(s[n:])
			s = s[:n]
		}
	}
	return append(s, weak.Make(p))
}

type arenaObj struct {
	capacity int64
	used     int64
	closed   bool
	mem      *memObj
	// Weak pointers let out-of-scope pools and maps be collected while the
	// arena is open, while still clearing tables of live ones on close.
	pools []weak.Pointer[poolObj]
	maps  []weak.Pointer[mapObj]
}

type wordState = uint8

const (
	wordUndeclared wordState = iota
	wordUninit
	wordInit
	wordMoved
)

type memObj struct {
	arena    *arenaObj
	buf      []byte
	words    []wordState // non-nil for a frame's scalar or byte-local block
	slotOffs []int64     // nil for scalar block (off>>3); sorted offsets for frame byte block
	uninit   bool        // whole-block uninit flag (unused when words != nil)
	moved    bool        // whole-block moved flag for byte-stored resources (unused when words != nil)
}

func newScalarMem(n int) *memObj {
	raw := make([]byte, n*9)
	return &memObj{
		buf:   raw[: n*8 : n*8],
		words: raw[n*8:],
	}
}

func newBytesMem(totalBytes int64, slotOffs []int64) *memObj {
	raw := make([]byte, totalBytes+int64(len(slotOffs)))
	return &memObj{
		buf:      raw[:totalBytes:totalBytes],
		words:    raw[totalBytes:],
		slotOffs: slotOffs,
	}
}

func (m *memObj) wordIndex(off int64) int {
	if m.slotOffs == nil {
		return int(off >> 3)
	}
	lo, hi := 0, len(m.slotOffs)
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if m.slotOffs[mid] <= off {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

func (m *memObj) setScalar(slot int, typ *Type, v Value) {
	writeVal(m.buf, int64(slot)*8, typ, v)
	m.words[slot] = wordInit
}

func (m *memObj) setScalarUninit(slot int) {
	m.words[slot] = wordUninit
}

func (m *memObj) setBytes(slot int, typ *Type, v Value) {
	writeVal(m.buf, m.slotOffs[slot], typ, v)
	m.words[slot] = wordInit
}

func (m *memObj) setBytesUninit(slot int) {
	m.words[slot] = wordUninit
}

func (m *memObj) markMoved(off int64) {
	if m.words != nil {
		m.words[m.wordIndex(off)] = wordMoved
		return
	}
	m.moved = true
}

func (m *memObj) markInit(off int64, whole bool) {
	if m.words != nil {
		w := m.wordIndex(off)
		if m.words[w] == wordInit {
			return
		}
		if whole {
			m.words[w] = wordInit
			return
		}
		internalf("partial initialization of uninitialized variable")
	}
	if !m.uninit {
		return
	}
	if whole {
		m.uninit = false
		return
	}
	internalf("partial initialization of uninitialized variable")
}

func checkPlaceMem(mem *memObj, off int64) {
	checkArena(mem)
	if mem.words != nil && mem.words[mem.wordIndex(off)] == wordUndeclared {
		internalf("access through uninitialized view or place")
	}
}

func checkInit(mem *memObj, off int64) {
	if mem.words != nil {
		switch mem.words[mem.wordIndex(off)] {
		case wordUndeclared:
			internalf("access through uninitialized view or place")
		case wordUninit:
			internalf("read of uninitialized memory")
		case wordMoved:
			internalf("use of moved resource")
		}
		return
	}
	if mem.uninit {
		internalf("read of uninitialized memory")
	}
	if mem.moved {
		internalf("use of moved resource")
	}
}

type listHeader struct {
	mem      *memObj
	off      int64
	elemType *Type
	length   int64
	capacity int64
}

type sliceView struct {
	mem      *memObj
	off      int64
	elemType *Type
	length   int64
	owner    any  // *listHeader or *poolObj when seen as a slice; nil for a plain slice
	readOnly bool // true for a slice made from map keys (25.2)
}

type soaSliceView struct {
	mem       *memObj
	off       int64
	elemType  *Type
	length    int64
	totalSize int64 // total size of soa [length]T; 0 when length == 0
}

type soaColKey struct {
	sv    *soaSliceView
	field int
}

type poolSlot struct {
	gen  uint32
	row  uint32
	live bool
}

type poolObj struct {
	id        uint32
	mem       *memObj
	rowsOff   int64
	elemSize  int64
	elemType  *Type
	capacity  int64
	length    int64
	initGen   uint32
	freeStack []uint32
	slots     []poolSlot
	rowToSlot []uint32
}

type poolStructObj struct {
	typ   *Type
	mem   *memObj
	pools []*poolObj // indexed by field index; nil for non-pool fields
}

type mapObj struct {
	mem         *memObj
	keysOff     int64
	valsOff     int64
	keyType     *Type
	valType     *Type
	capacity    int64
	length      int64
	version     uint64 // incremented when rows are added, removed, or cleared
	indexScalar map[uint64]int64
	indexHandle map[[12]byte]int64
	keysTag     byte
	valsTag     byte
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
	mem      *memObj
	off      int64
	ref      any // *sliceView, *listHeader, *strView, or *arenaObj
	readOnly bool
}

// placeBound tracks a dynamic container element (a list element, pool row, or
// map row) that a place is rooted in, so accesses after clear, remove, or map
// row changes are caught.
type placeBound struct {
	owner   any    // *listHeader, *poolObj, or *mapObj, or nil when unbounded
	index   int64  // element index in list or row index in pool/map
	version uint64 // mapObj.version when the place was formed
}

func (b placeBound) check(verb string) {
	var kind string
	var length int64
	switch o := b.owner.(type) {
	case nil:
		return
	case *listHeader:
		kind, length = "list element", o.length
	case *poolObj:
		kind, length = "pool row", o.length
	case *mapObj:
		if b.version != o.version {
			internalf("%s map row %d after map was modified", verb, b.index)
		}
		kind, length = "map row", o.length
	default:
		panic(fmt.Sprintf("unexpected placeBound owner %T", b.owner))
	}
	if b.index >= length {
		internalf("%s %s %d past length %d", verb, kind, b.index, length)
	}
}

type placeRef struct {
	mem      *memObj
	off      int64
	typ      *Type
	ref      any        // *sliceView, *soaSliceView, *listHeader, *strView, *arenaObj, *poolObj, or *poolStructObj
	bound    placeBound // non-nil owner when rooted in a list element or pool row
	whole    bool       // true only for a variable itself, not a field or element
	readOnly bool       // true for a place derived from a str
	soaLen   int64      // > 0 when this place is an element ps[i] of a column array or slice
	soaIndex int64      // element index i when soaLen > 0
}

type borrowRec struct {
	isMut      bool
	obj        any            // *arenaObj, *listHeader, *poolObj, *mapObj, *sliceView, or *strView
	poolStruct *poolStructObj // expands to all pools in poolStruct.pools
	mapObj     *mapObj        // expands to keys and values tags and spans
	mem        *memObj
	start      int64
	end        int64
}

// borrowIndex holds the pending borrows of one kind (mut or ref) for overlap
// queries: counts of borrowed objects (arenas, lists, pools and views), counts
// of whole-borrowed pool structs (so repeated borrows of one struct enter its
// spans once), and a tree of byte spans for each memory.
type borrowIndex struct {
	count       int
	objs        map[any]int
	poolStructs map[*poolStructObj]int
	spans       map[*memObj]*spanNode
}

type StopError struct {
	Code       string
	File       string
	Pos        Pos
	Msg        string
	IsWriteErr bool
	IsReadErr  bool // the copy of the record cannot be read (19.5)
	IsMemErr   bool
	IsExtern   bool // a call of an external function, which the interpreter cannot make (12.5)
	IsInternal bool
}

type RunOptions struct {
	VirtualClock bool
	Replay       *Record // nil for a run without --replay (18)
	WriteLine    func([]byte) error
	AllocArena   func(size int64) ([]byte, error)
	FreeArena    func([]byte)
}

type frame struct {
	fn      *FnDecl
	code    []instr
	pc      int
	scalars *memObj
	bytes   *memObj
	locals  []localSlot
	// item is the innermost thing still to do when the function is left: the
	// index in code of an opDefer or opOpenArena, which names the one to do
	// after it, or noItem. So a frame needs no memory for each registered call.
	item int
	// resumePC is the opLeave that started the registered call that runs.
	resumePC   int
	opBase     int
	placeBase  int
	argBase    int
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
	replay          *Record
	clockCalls      uint64
	startTime       time.Time
	stackUsed       int64
	arenaBudgetUsed int64
	poolsMade       uint32
	initialSlotGen  uint32 // 0 means 1 (default); tests may set a higher starting generation
	pendingBorrows  []borrowRec
	mutBorrows      borrowIndex
	refBorrows      borrowIndex
	borrowChecks    uint64
	indexSteps      uint64 // tree nodes visited adding and removing borrows
	poolFieldVisits uint64 // pool struct fields visited during borrow setup
	writeLine       func([]byte) error
	allocArenaMem   func(int64) ([]byte, error)
	freeArenaMem    func([]byte)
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

func checkPool(p *poolObj) {
	if p == nil {
		internalf("access through uninitialized pool")
	}
	checkArena(p.mem)
}

func checkMap(m *mapObj) {
	if m == nil {
		internalf("access through uninitialized map")
	}
	checkArena(m.mem)
}

func (ps *poolStructObj) poolCount() int {
	if ps.typ != nil && ps.typ.poolFieldIdx != nil {
		return len(ps.typ.poolFieldIdx)
	}
	return len(ps.pools)
}

func (ps *poolStructObj) poolAt(i int) *poolObj {
	if ps.typ != nil && ps.typ.poolFieldIdx != nil {
		return ps.pools[ps.typ.poolFieldIdx[i]]
	}
	return ps.pools[i]
}

func checkPoolStruct(ps *poolStructObj, visits *uint64) {
	if ps == nil {
		internalf("access through uninitialized pool struct")
	}
	for i := range ps.poolCount() {
		if visits != nil {
			*visits++
		}
		if p := ps.poolAt(i); p != nil {
			checkArena(p.mem)
		}
	}
}

func sameType(a, b *Type) bool {
	return a != nil && (a == b || a.Equal(b))
}

// checkRefType checks that ref is a value of the reference-stored type typ,
// with the same kind and element type (5.8).
func checkRefType(typ *Type, ref any) {
	switch typ.Kind {
	case TySlice:
		sv, ok := ref.(*sliceView)
		if !ok || sv == nil {
			internalf("expected slice, got %T", ref)
		}
		if !sameType(sv.elemType, typ.Elem) {
			internalf("slice element type mismatch")
		}
	case TySoaSlice:
		sv, ok := ref.(*soaSliceView)
		if !ok || sv == nil {
			internalf("expected column slice, got %T", ref)
		}
		if !sameType(sv.elemType, typ.Elem) {
			internalf("column slice element type mismatch")
		}
	case TyList:
		lh, ok := ref.(*listHeader)
		if !ok || lh == nil {
			internalf("expected list, got %T", ref)
		}
		if !sameType(lh.elemType, typ.Elem) {
			internalf("list element type mismatch")
		}
	case TyStr:
		sv, ok := ref.(*strView)
		if !ok || sv == nil {
			internalf("expected string, got %T", ref)
		}
	case TyArena:
		ar, ok := ref.(*arenaObj)
		if !ok || ar == nil {
			internalf("expected arena, got %T", ref)
		}
	case TyPool:
		p, ok := ref.(*poolObj)
		if !ok || p == nil {
			internalf("expected pool, got %T", ref)
		}
		if !sameType(p.elemType, typ.Elem) {
			internalf("pool element type mismatch")
		}
	case TyMap:
		m, ok := ref.(*mapObj)
		if !ok || m == nil {
			internalf("expected map, got %T", ref)
		}
		if !sameType(m.keyType, typ.Key) || !sameType(m.valType, typ.Elem) {
			internalf("map type mismatch")
		}
	case TyStruct:
		ps, ok := ref.(*poolStructObj)
		if !ok || ps == nil {
			internalf("expected pool struct, got %T", ref)
		}
		if !sameType(ps.typ, typ) {
			internalf("pool struct type mismatch")
		}
	default:
		internalf("unexpected reference type kind %d", typ.Kind)
	}
}

// checkRef checks that a reference/view/container value is initialized and its
// arena(s) are still open.
func checkRef(kind TypeKind, ref any) {
	checkRefCounted(kind, ref, nil)
}

func (ev *evaluator) checkRef(kind TypeKind, ref any) {
	checkRefCounted(kind, ref, &ev.poolFieldVisits)
}

func checkRefCounted(kind TypeKind, ref any, poolVisits *uint64) {
	switch kind {
	case TySlice:
		sv, _ := ref.(*sliceView)
		if sv == nil {
			internalf("access through uninitialized slice")
		}
		checkArena(sv.mem)
	case TySoaSlice:
		sv, _ := ref.(*soaSliceView)
		if sv == nil {
			internalf("access through uninitialized column slice")
		}
		checkArena(sv.mem)
	case TyList:
		lh, _ := ref.(*listHeader)
		if lh == nil {
			internalf("access through uninitialized list")
		}
		checkArena(lh.mem)
	case TyStr:
		sv, _ := ref.(*strView)
		if sv == nil {
			internalf("access through uninitialized string")
		}
		checkArena(sv.mem)
	case TyArena:
		ar, _ := ref.(*arenaObj)
		checkArenaObj(ar)
	case TyPool, TyPoolRows:
		pool, _ := ref.(*poolObj)
		checkPool(pool)
	case TyMap, TyMapKeys, TyMapValues:
		m, _ := ref.(*mapObj)
		checkMap(m)
	case TyStruct:
		ps, _ := ref.(*poolStructObj)
		checkPoolStruct(ps, poolVisits)
	default:
		internalf("unexpected view type kind %d", kind)
	}
}

func (p placeRef) borrowRec(isMut bool) borrowRec {
	switch p.typ.Kind {
	case TySlice:
		return sliceBorrowRec(p.ref.(*sliceView), isMut)
	case TySoaSlice:
		return soaSliceBorrowRec(p.ref.(*soaSliceView), isMut)
	case TyList:
		return listBorrowRec(p.ref.(*listHeader), isMut)
	case TyStr:
		return strBorrowRec(p.ref.(*strView), isMut)
	case TyArena:
		return borrowRec{isMut: isMut, obj: p.ref.(*arenaObj)}
	case TyPool, TyPoolRows:
		return poolBorrowRec(p.ref.(*poolObj), isMut)
	case TyMap:
		return mapBorrowRec(p.ref.(*mapObj), isMut)
	case TyMapKeys:
		return mapKeysBorrowRec(p.ref.(*mapObj), isMut)
	case TyMapValues:
		return mapValuesBorrowRec(p.ref.(*mapObj), isMut)
	case TySoaColumn:
		internalf("unexpected direct borrowRec for column place")
		return borrowRec{}
	case TyStruct:
		if p.typ.IsPoolStruct {
			return poolStructBorrowRec(p.ref.(*poolStructObj), isMut)
		}
		return borrowRec{isMut: isMut, mem: p.mem, start: p.off, end: p.off + p.typ.Size}
	default:
		return borrowRec{isMut: isMut, mem: p.mem, start: p.off, end: p.off + p.typ.Size}
	}
}

// checkBytePlace checks that a byte-stored place has an open arena, its
// dynamic bound (list element or pool row) is in range, and (when needInit)
// its memory is initialized. Unlike evaluator.checkPlace, it does not check
// for pending mut borrows: makeBorrow calls checkBytePlace and relies on
// pushPendingBorrow to check borrow conflicts instead.
func (p placeRef) checkBytePlace(verb string, needInit bool) {
	checkPlaceMem(p.mem, p.off)
	p.bound.check(verb)
	if needInit {
		checkInit(p.mem, p.off)
	}
}

// checkPlace checks that p is valid for an access: its container/arena is open,
// its dynamic bound (list element or pool row) is in range, (when needInit) its
// memory is initialized, and no pending mut borrow conflicts with it.
func (ev *evaluator) checkPlace(p placeRef, verb string, needInit bool) {
	if p.typ.storage() == storeRef {
		ev.checkRef(p.typ.Kind, p.ref)
	} else {
		p.checkBytePlace(verb, needInit)
	}
	if ev.mutBorrows.count > 0 {
		if p.soaLen > 0 {
			l := p.typ.getSoaLayout()
			pad := p.typ.soaPadFor(l, alignRem(p.soaLen))
			for fi, f := range p.typ.Fields {
				start := p.off + l.colOffset(pad, p.soaLen, fi) + p.soaIndex*f.Type.Size
				ev.checkMutRead(borrowRec{mem: p.mem, start: start, end: start + f.Type.Size})
			}
			return
		}
		ev.checkMutRead(p.borrowRec(false))
	}
}

func makeHandle(poolID, slot, gen uint32) Value {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[0:4], poolID)
	binary.LittleEndian.PutUint32(b[4:8], slot)
	binary.LittleEndian.PutUint32(b[8:12], gen)
	return Value{ref: b}
}

func unpackHandle(v Value) (poolID, slot, gen uint32) {
	b := v.bytes()
	return binary.LittleEndian.Uint32(b[0:4]),
		binary.LittleEndian.Uint32(b[4:8]),
		binary.LittleEndian.Uint32(b[8:12])
}

func (ev *evaluator) allocPool(ar *arenaObj, n int64, elem *Type, pos Pos) *poolObj {
	starts := ev.reserveArena(ar, n, "negative pool capacity", pos,
		arenaRange{align: 8, elem: 12},
		arenaRange{align: 8, elem: elem.Size},
	)
	if ev.poolsMade == math.MaxUint32 {
		stopf("R0507", pos, "no pool id left")
	}
	ev.poolsMade++
	initGen := ev.initialSlotGen
	if initGen == 0 {
		initGen = 1
	}
	p := &poolObj{
		id:       ev.poolsMade,
		mem:      ar.mem,
		rowsOff:  starts[1],
		elemSize: elem.Size,
		elemType: elem,
		capacity: n,
		initGen:  initGen,
	}
	if n > 0 {
		ar.pools = appendWeak(ar.pools, p)
	}
	return p
}

func (p *poolObj) rowOff(row int64) int64 {
	return p.rowsOff + row*p.elemSize
}

func (p *poolObj) readRow(row int64) Value {
	return readVal(p.mem.buf, p.rowOff(row), p.elemType)
}

func (p *poolObj) writeRow(row int64, v Value) {
	writeVal(p.mem.buf, p.rowOff(row), p.elemType, v)
}

func (p *poolObj) moveRow(dst, src int64) {
	dstOff := p.rowOff(dst)
	srcOff := p.rowOff(src)
	copy(p.mem.buf[dstOff:dstOff+p.elemSize], p.mem.buf[srcOff:srcOff+p.elemSize])
}

func (p *poolObj) rowsSpan() (int64, int64) {
	return p.rowsOff, p.rowsOff + p.capacity*p.elemSize
}

func (p *poolObj) rowsSlice() *sliceView {
	return &sliceView{
		mem:      p.mem,
		off:      p.rowsOff,
		elemType: p.elemType,
		length:   p.length,
		owner:    p,
	}
}

func (p *poolObj) insert(v Value, pos Pos) Value {
	checkPool(p)
	row := p.length
	var sIdx uint32
	if n := len(p.freeStack); n > 0 {
		sIdx = p.freeStack[n-1]
		p.freeStack = p.freeStack[:n-1]
		p.slots[sIdx].live = true
		p.slots[sIdx].row = uint32(row)
	} else if int64(len(p.slots)) < p.capacity {
		sIdx = uint32(len(p.slots))
		p.slots = append(p.slots, poolSlot{
			gen:  p.initGen,
			row:  uint32(row),
			live: true,
		})
	} else {
		stopf("R0506", pos, "insert into full pool")
	}
	p.writeRow(row, v)
	p.rowToSlot = append(p.rowToSlot, sIdx)
	p.length++
	return makeHandle(p.id, sIdx, p.slots[sIdx].gen)
}

// lookupHandle checks whether hv finds a live element in p (5.17, 10.10).
func (p *poolObj) lookupHandle(hv Value) (row int64, slot uint32, ok bool) {
	hid, hslot, hgen := unpackHandle(hv)
	if hid != p.id || uint64(hslot) >= uint64(len(p.slots)) || !p.slots[hslot].live || p.slots[hslot].gen != hgen {
		return 0, 0, false
	}
	return int64(p.slots[hslot].row), hslot, true
}

func (p *poolObj) remove(hv Value, optTyp *Type) Value {
	checkPool(p)
	row, hslot, ok := p.lookupHandle(hv)
	if !ok {
		return makeCase(optTyp, 0, Value{})
	}
	s := &p.slots[hslot]
	old := p.readRow(row)
	lastRow := p.length - 1
	if row != lastRow {
		p.moveRow(row, lastRow)
		movedSlot := p.rowToSlot[lastRow]
		p.rowToSlot[row] = movedSlot
		p.slots[movedSlot].row = uint32(row)
	}
	p.rowToSlot = p.rowToSlot[:lastRow]
	p.length--
	s.live = false
	s.gen++
	if s.gen != math.MaxUint32 {
		p.freeStack = append(p.freeStack, hslot)
	}
	return makeCase(optTyp, 1, old)
}

func (ev *evaluator) allocMap(ar *arenaObj, n int64, keyTyp, valTyp *Type, pos Pos) *mapObj {
	var tableBytes uint64
	if n > 0 {
		if n > math.MaxInt64/8 {
			tableBytes = math.MaxUint64
		} else {
			b := uint64(1) << bits.Len64(uint64(2*n-1))
			tableBytes = 4 * b
		}
	}
	starts := ev.reserveArena(ar, n, "negative map capacity", pos,
		arenaRange{align: 4, extra: tableBytes},
		arenaRange{align: keyTyp.Align, elem: keyTyp.Size},
		arenaRange{align: valTyp.Align, elem: valTyp.Size},
	)
	m := &mapObj{
		mem:      ar.mem,
		keysOff:  starts[1],
		valsOff:  starts[2],
		keyType:  keyTyp,
		valType:  valTyp,
		capacity: n,
	}
	if n > 0 {
		ar.maps = appendWeak(ar.maps, m)
	}
	return m
}

func (m *mapObj) keyOff(row int64) int64 { return m.keysOff + row*m.keyType.Size }
func (m *mapObj) valOff(row int64) int64 { return m.valsOff + row*m.valType.Size }

func (m *mapObj) readKey(row int64) Value     { return readVal(m.mem.buf, m.keyOff(row), m.keyType) }
func (m *mapObj) writeKey(row int64, k Value) { writeVal(m.mem.buf, m.keyOff(row), m.keyType, k) }
func (m *mapObj) readVal(row int64) Value     { return readVal(m.mem.buf, m.valOff(row), m.valType) }
func (m *mapObj) writeVal(row int64, v Value) { writeVal(m.mem.buf, m.valOff(row), m.valType, v) }

func (m *mapObj) keysSpan() (int64, int64) { return m.keysOff, m.keysOff + m.capacity*m.keyType.Size }
func (m *mapObj) valsSpan() (int64, int64) { return m.valsOff, m.valsOff + m.capacity*m.valType.Size }

func (m *mapObj) keysSlice() *sliceView {
	return &sliceView{
		mem:      m.mem,
		off:      m.keysOff,
		elemType: m.keyType,
		length:   m.length,
		owner:    &m.keysTag,
		readOnly: true,
	}
}

func (m *mapObj) valsSlice() *sliceView {
	return &sliceView{
		mem:      m.mem,
		off:      m.valsOff,
		elemType: m.valType,
		length:   m.length,
		owner:    &m.valsTag,
	}
}

func handleKey(k Value) [12]byte {
	var hk [12]byte
	copy(hk[:], k.bytes())
	return hk
}

func (m *mapObj) lookupKey(k Value) (int64, bool) {
	if m.keyType.Kind == TyHandle {
		row, ok := m.indexHandle[handleKey(k)]
		return row, ok
	}
	row, ok := m.indexScalar[k.u]
	return row, ok
}

func (m *mapObj) setKeyIndex(k Value, row int64) {
	if m.keyType.Kind == TyHandle {
		if m.indexHandle == nil {
			m.indexHandle = make(map[[12]byte]int64)
		}
		m.indexHandle[handleKey(k)] = row
		return
	}
	if m.indexScalar == nil {
		m.indexScalar = make(map[uint64]int64)
	}
	m.indexScalar[k.u] = row
}

func (m *mapObj) deleteKeyIndex(k Value) {
	if m.keyType.Kind == TyHandle {
		delete(m.indexHandle, handleKey(k))
		return
	}
	delete(m.indexScalar, k.u)
}

func (m *mapObj) put(k, v Value, optTyp *Type, pos Pos) Value {
	checkMap(m)
	if row, ok := m.lookupKey(k); ok {
		old := m.readVal(row)
		m.writeVal(row, v)
		return makeCase(optTyp, 1, old)
	}
	if m.length >= m.capacity {
		stopf("R0508", pos, "put into full map")
	}
	row := m.length
	m.writeKey(row, k)
	m.writeVal(row, v)
	m.setKeyIndex(k, row)
	m.length++
	m.version++
	return makeCase(optTyp, 0, Value{})
}

func (m *mapObj) get(k Value, optTyp *Type) Value {
	checkMap(m)
	row, ok := m.lookupKey(k)
	if !ok {
		return makeCase(optTyp, 0, Value{})
	}
	return makeCase(optTyp, 1, m.readVal(row))
}

func (m *mapObj) remove(k Value, optTyp *Type) Value {
	checkMap(m)
	row, ok := m.lookupKey(k)
	if !ok {
		return makeCase(optTyp, 0, Value{})
	}
	old := m.readVal(row)
	m.deleteKeyIndex(k)
	lastRow := m.length - 1
	if row != lastRow {
		lastKey := m.readKey(lastRow)
		dstK, srcK := m.keyOff(row), m.keyOff(lastRow)
		copy(m.mem.buf[dstK:dstK+m.keyType.Size], m.mem.buf[srcK:srcK+m.keyType.Size])
		dstV, srcV := m.valOff(row), m.valOff(lastRow)
		copy(m.mem.buf[dstV:dstV+m.valType.Size], m.mem.buf[srcV:srcV+m.valType.Size])
		m.setKeyIndex(lastKey, row)
	}
	m.length--
	m.version++
	return makeCase(optTyp, 1, old)
}

func (m *mapObj) clear() {
	checkMap(m)
	m.length = 0
	m.version++
	clear(m.indexScalar)
	clear(m.indexHandle)
}

type arenaRange struct {
	align int64
	elem  int64
	extra uint64
}

// reserveArena reserves one or more aligned ranges in ar for n elements,
// checking the arena state, n >= 0 (R0501), and arena capacity (R0503), then
// advancing ar.used. It returns the starting offset of each range.
func (ev *evaluator) reserveArena(ar *arenaObj, n int64, negMsg string, pos Pos, ranges ...arenaRange) [3]int64 {
	checkArenaObj(ar)
	if n < 0 {
		stopf("R0501", pos, negMsg)
	}
	var starts [3]int64
	cur := ar.used
	for i, r := range ranges {
		start := roundUp(cur, r.align)
		if start > ar.capacity {
			stopf("R0503", pos, "arena out of space")
		}
		avail := uint64(ar.capacity - start)
		hi, lo := bits.Mul64(uint64(n), uint64(r.elem))
		if hi != 0 || lo > avail || r.extra > avail-lo {
			stopf("R0503", pos, "arena out of space")
		}
		starts[i] = start
		cur = start + int64(lo+r.extra)
	}
	ar.used = cur
	return starts
}

func (ev *evaluator) allocArena(ar *arenaObj, n, elemSize, elemAlign int64, pos Pos) (*memObj, int64) {
	starts := ev.reserveArena(ar, n, "negative allocation count", pos,
		arenaRange{align: elemAlign, elem: elemSize},
	)
	return ar.mem, starts[0]
}

// allocSoaArena allocates a column slice of n elements of struct type elem
// per 21.6 and 10.5.
func (ev *evaluator) allocSoaArena(ar *arenaObj, n int64, elem *Type, pos Pos) (*memObj, int64, int64) {
	r := arenaRange{align: 1}
	if n > 0 {
		l := elem.getSoaLayout()
		pad := elem.soaPadFor(l, alignRem(n))
		var totalPad uint64
		if pad != nil {
			totalPad = uint64(pad[len(elem.Fields)])
		}
		r = arenaRange{
			align: elem.Align,
			elem:  l.sizePrefix[len(elem.Fields)],
			extra: totalPad,
		}
	}
	starts := ev.reserveArena(ar, n, "negative allocation count", pos, r)
	return ar.mem, starts[0], ar.used - starts[0]
}

func (idx *borrowIndex) addObj(obj any) {
	if idx.objs == nil {
		idx.objs = make(map[any]int)
	}
	idx.objs[obj]++
}

func (idx *borrowIndex) removeObj(obj any) {
	if n := idx.objs[obj] - 1; n <= 0 {
		delete(idx.objs, obj)
	} else {
		idx.objs[obj] = n
	}
}

func (idx *borrowIndex) addSpan(mem *memObj, start, end int64, steps *uint64) {
	if mem != nil && start < end {
		if idx.spans == nil {
			idx.spans = make(map[*memObj]*spanNode)
		}
		idx.spans[mem] = spanInsert(idx.spans[mem], start, end, steps)
	}
}

func (idx *borrowIndex) removeSpan(mem *memObj, start, end int64, steps *uint64) {
	if mem != nil && start < end {
		if root := spanRemove(idx.spans[mem], start, end, steps); root != nil {
			idx.spans[mem] = root
		} else {
			delete(idx.spans, mem)
		}
	}
}

func (idx *borrowIndex) overlapsSpan(mem *memObj, start, end int64, comparisons *uint64) bool {
	return mem != nil && start < end && spanOverlaps(idx.spans[mem], start, end, comparisons)
}

// add notes rec as pending; steps counts the tree nodes visited.
func (idx *borrowIndex) add(rec borrowRec, steps *uint64) {
	idx.count++
	if rec.obj != nil {
		idx.addObj(rec.obj)
	}
	if rec.poolStruct != nil {
		if idx.poolStructs == nil {
			idx.poolStructs = make(map[*poolStructObj]int)
		}
		idx.poolStructs[rec.poolStruct]++
		if idx.poolStructs[rec.poolStruct] > 1 {
			return
		}
		for i := range rec.poolStruct.poolCount() {
			if p := rec.poolStruct.poolAt(i); p != nil {
				idx.addObj(p)
				start, end := p.rowsSpan()
				idx.addSpan(p.mem, start, end, steps)
			}
		}
	}
	if rec.mapObj != nil {
		m := rec.mapObj
		idx.addObj(&m.keysTag)
		idx.addObj(&m.valsTag)
		ks, ke := m.keysSpan()
		idx.addSpan(m.mem, ks, ke, steps)
		vs, ve := m.valsSpan()
		idx.addSpan(m.mem, vs, ve, steps)
	}
	idx.addSpan(rec.mem, rec.start, rec.end, steps)
}

// remove ends rec; steps counts the tree nodes visited.
func (idx *borrowIndex) remove(rec borrowRec, steps *uint64) {
	idx.count--
	if rec.obj != nil {
		idx.removeObj(rec.obj)
	}
	if rec.poolStruct != nil {
		if n := idx.poolStructs[rec.poolStruct] - 1; n > 0 {
			idx.poolStructs[rec.poolStruct] = n
			return
		}
		delete(idx.poolStructs, rec.poolStruct)
		for i := range rec.poolStruct.poolCount() {
			if p := rec.poolStruct.poolAt(i); p != nil {
				idx.removeObj(p)
				start, end := p.rowsSpan()
				idx.removeSpan(p.mem, start, end, steps)
			}
		}
	}
	if rec.mapObj != nil {
		m := rec.mapObj
		idx.removeObj(&m.keysTag)
		idx.removeObj(&m.valsTag)
		ks, ke := m.keysSpan()
		idx.removeSpan(m.mem, ks, ke, steps)
		vs, ve := m.valsSpan()
		idx.removeSpan(m.mem, vs, ve, steps)
	}
	idx.removeSpan(rec.mem, rec.start, rec.end, steps)
}

func (idx *borrowIndex) conflicts(rec borrowRec, comparisons *uint64) bool {
	if idx.count == 0 {
		return false
	}
	if rec.obj != nil && idx.objs[rec.obj] > 0 {
		*comparisons++
		return true
	}
	if rec.poolStruct != nil {
		if idx.poolStructs[rec.poolStruct] > 0 {
			*comparisons++
			return true
		}
		for i := range rec.poolStruct.poolCount() {
			if p := rec.poolStruct.poolAt(i); p != nil {
				if idx.objs[p] > 0 {
					*comparisons++
					return true
				}
				start, end := p.rowsSpan()
				if idx.overlapsSpan(p.mem, start, end, comparisons) {
					return true
				}
			}
		}
	}
	if rec.mapObj != nil {
		m := rec.mapObj
		if idx.objs[&m.keysTag] > 0 || idx.objs[&m.valsTag] > 0 {
			*comparisons++
			return true
		}
		ks, ke := m.keysSpan()
		if idx.overlapsSpan(m.mem, ks, ke, comparisons) {
			return true
		}
		vs, ve := m.valsSpan()
		if idx.overlapsSpan(m.mem, vs, ve, comparisons) {
			return true
		}
	}
	return idx.overlapsSpan(rec.mem, rec.start, rec.end, comparisons)
}

func sliceBorrowRec(sv *sliceView, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   sliceViewKey(sv),
		mem:   sv.mem,
		start: sv.off,
		end:   sv.off + sv.length*sv.elemType.Size,
	}
}

func soaSliceBorrowRec(sv *soaSliceView, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   sv,
		mem:   sv.mem,
		start: sv.off,
		end:   sv.off + sv.totalSize,
	}
}

func poolBorrowRec(p *poolObj, isMut bool) borrowRec {
	start, end := p.rowsSpan()
	return borrowRec{
		isMut: isMut,
		obj:   p,
		mem:   p.mem,
		start: start,
		end:   end,
	}
}

func mapBorrowRec(m *mapObj, isMut bool) borrowRec {
	return borrowRec{
		isMut:  isMut,
		obj:    m,
		mapObj: m,
	}
}

func mapKeysBorrowRec(m *mapObj, isMut bool) borrowRec {
	start, end := m.keysSpan()
	return borrowRec{
		isMut: isMut,
		obj:   &m.keysTag,
		mem:   m.mem,
		start: start,
		end:   end,
	}
}

func mapValuesBorrowRec(m *mapObj, isMut bool) borrowRec {
	start, end := m.valsSpan()
	return borrowRec{
		isMut: isMut,
		obj:   &m.valsTag,
		mem:   m.mem,
		start: start,
		end:   end,
	}
}

func poolStructBorrowRec(ps *poolStructObj, isMut bool) borrowRec {
	return borrowRec{
		isMut:      isMut,
		poolStruct: ps,
		mem:        ps.mem,
		start:      0,
		end:        int64(len(ps.mem.buf)),
	}
}

func listBorrowRec(lh *listHeader, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   lh,
		mem:   lh.mem,
		start: lh.off,
		end:   lh.off + lh.capacity*lh.elemType.Size,
	}
}

func strBorrowRec(sv *strView, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   sv,
		mem:   sv.mem,
		start: sv.off,
		end:   sv.off + sv.length,
	}
}

func (ev *evaluator) checkBorrowConflict(rec borrowRec, callName string) {
	if ev.mutBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("conflicting borrows in call to %s", callName)
	}
	if rec.isMut && ev.refBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("conflicting borrows in call to %s", callName)
	}
}

func (ev *evaluator) checkMutRead(rec borrowRec) {
	if ev.mutBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("read of place with pending mut borrow")
	}
}

func (ev *evaluator) pushPendingBorrow(rec borrowRec, callName string) {
	if rec.poolStruct != nil {
		ev.pushPoolStructBorrow(rec, callName, false)
		return
	}
	ev.checkBorrowConflict(rec, callName)
	ev.pendingBorrows = append(ev.pendingBorrows, rec)
	if rec.isMut {
		ev.mutBorrows.add(rec, &ev.indexSteps)
	} else {
		ev.refBorrows.add(rec, &ev.indexSteps)
	}
}

// pushPoolStructBorrow checks arenas (when checkArenas is true), checks borrow
// conflicts, and registers rec in a single pass over rec.poolStruct's pools.
func (ev *evaluator) pushPoolStructBorrow(rec borrowRec, callName string, checkArenas bool) {
	ps := rec.poolStruct
	dst := &ev.refBorrows
	if rec.isMut {
		dst = &ev.mutBorrows
	}
	hasMut := ev.mutBorrows.count > 0
	checkRefIdx := rec.isMut && ev.refBorrows.count > 0
	if hasMut {
		if ev.mutBorrows.poolStructs[ps] > 0 {
			ev.borrowChecks++
			internalf("conflicting borrows in call to %s", callName)
		}
		if ev.mutBorrows.overlapsSpan(rec.mem, rec.start, rec.end, &ev.borrowChecks) {
			internalf("conflicting borrows in call to %s", callName)
		}
	}
	if checkRefIdx {
		if ev.refBorrows.poolStructs[ps] > 0 {
			ev.borrowChecks++
			internalf("conflicting borrows in call to %s", callName)
		}
		if ev.refBorrows.overlapsSpan(rec.mem, rec.start, rec.end, &ev.borrowChecks) {
			internalf("conflicting borrows in call to %s", callName)
		}
	}
	if dst.poolStructs[ps] > 0 {
		ev.pendingBorrows = append(ev.pendingBorrows, rec)
		dst.count++
		dst.poolStructs[ps]++
		return
	}
	n := ps.poolCount()
	for i := range n {
		ev.poolFieldVisits++
		p := ps.poolAt(i)
		if p == nil {
			continue
		}
		if checkArenas && (p.mem == nil || (p.mem.arena != nil && p.mem.arena.closed)) {
			checkArena(p.mem)
		}
		start, end := p.rowsSpan()
		if hasMut {
			if ev.mutBorrows.objs[p] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.mutBorrows.overlapsSpan(p.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		if checkRefIdx {
			if ev.refBorrows.objs[p] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.refBorrows.overlapsSpan(p.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		dst.addObj(p)
		dst.addSpan(p.mem, start, end, &ev.indexSteps)
	}
	ev.pendingBorrows = append(ev.pendingBorrows, rec)
	dst.count++
	if dst.poolStructs == nil {
		dst.poolStructs = make(map[*poolStructObj]int)
	}
	dst.poolStructs[ps] = 1
	dst.addSpan(rec.mem, rec.start, rec.end, &ev.indexSteps)
}

func (ev *evaluator) newValueSlot(typ *Type, v Value) localSlot {
	switch typ.storage() {
	case storeRef:
		checkRefType(typ, v.ref)
		return localSlot{ref: v.ref}
	case storeScalar, storeBytes:
		buf := make([]byte, typ.Size)
		writeVal(buf, 0, typ, v)
		return localSlot{mem: &memObj{buf: buf}, off: 0}
	default:
		panic(fmt.Sprintf("unexpected storage of type kind %d", typ.Kind))
	}
}

func (ev *evaluator) newUninitSlot(typ *Type) localSlot {
	switch typ.storage() {
	case storeRef:
		return localSlot{}
	case storeScalar, storeBytes:
		return localSlot{mem: &memObj{buf: make([]byte, typ.Size), uninit: true}, off: 0}
	default:
		panic(fmt.Sprintf("unexpected storage of type kind %d", typ.Kind))
	}
}

func Run(cp *CheckedProgram, opts RunOptions) *StopError {
	stop, _ := runWithStats(cp, opts)
	return stop
}

func runWithStats(cp *CheckedProgram, opts RunOptions) (*StopError, uint64) {
	stop, st := runWithAllStats(cp, opts)
	return stop, st.borrowChecks
}

// runStats counts the work of the run-time watcher of borrows: borrowChecks
// the pending borrows compared in overlap queries, indexSteps the work of
// adding and removing them.
type runStats struct {
	borrowChecks    uint64
	indexSteps      uint64
	poolFieldVisits uint64
}

func runWithAllStats(cp *CheckedProgram, opts RunOptions) (stop *StopError, st runStats) {
	return runWithPoolState(cp, opts, 0, 1)
}

func runWithPoolState(cp *CheckedProgram, opts RunOptions, startPoolsMade, startSlotGen uint32) (stop *StopError, st runStats) {
	allocFn, freeFn := opts.AllocArena, opts.FreeArena
	if allocFn == nil {
		allocFn, freeFn = osAllocArena, osFreeArena
	} else if freeFn == nil {
		// Memory from elsewhere must never reach osFreeArena.
		freeFn = func([]byte) {}
	}
	globals := cp.Globals
	if globals == nil && cp.Program != nil {
		globals = cp.Program.Globals
	}
	ev := &evaluator{
		globals:        make([]localSlot, len(globals)),
		virtualClock:   opts.VirtualClock,
		replay:         opts.Replay,
		startTime:      time.Now(),
		stackUsed:      cp.Main.FrameCost,
		poolsMade:      startPoolsMade,
		initialSlotGen: startSlotGen,
		writeLine:      opts.WriteLine,
		allocArenaMem:  allocFn,
		freeArenaMem:   freeFn,
	}
	defer func() {
		st = runStats{borrowChecks: ev.borrowChecks, indexSteps: ev.indexSteps, poolFieldVisits: ev.poolFieldVisits}
		// A stop runs no registered call (7.12); the memory goes back.
		for len(ev.openArenas) > 0 {
			ev.closeLastArena()
		}
		if r := recover(); r != nil {
			if se, ok := r.(*StopError); ok {
				if se.File == "" {
					if len(ev.frames) > 0 && ev.frames[len(ev.frames)-1].fn != nil {
						se.File = ev.frames[len(ev.frames)-1].fn.File
					} else if cp.Main != nil {
						se.File = cp.Main.File
					}
				}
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
	for i, g := range globals {
		if g.ResolvedType != nil {
			ev.globals[i] = ev.newValueSlot(g.ResolvedType, cp.GlobalVals[i])
		}
	}
	ev.pushFrame(cp.Main, cp.Main.code)
	ev.exec()
	if ev.replay != nil {
		ev.replay.finish(cp.Main.Pos)
	}
	return nil, runStats{borrowChecks: ev.borrowChecks, indexSteps: ev.indexSteps, poolFieldVisits: ev.poolFieldVisits}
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
	ev.pushFrame(nil, lowerExpr(e))
	ev.exec()
	return ev.popOp(), nil
}

// zeroVal is the zero value of a value type (10.1, 5.16): all bytes zero,
// which is also the first case of every union, Option and Result.
func zeroVal(typ *Type) Value {
	switch typ.storage() {
	case storeBytes:
		return Value{ref: make([]byte, typ.Size)}
	case storeScalar:
		return Value{}
	default:
		panic(fmt.Sprintf("zero value of type kind %d", typ.Kind))
	}
}

func readVal(buf []byte, off int64, typ *Type) Value {
	switch typ.storage() {
	case storeScalar:
		var u uint64
		switch typ.Size {
		case 1:
			u = uint64(buf[off])
		case 2:
			u = uint64(binary.LittleEndian.Uint16(buf[off:]))
		case 4:
			u = uint64(binary.LittleEndian.Uint32(buf[off:]))
		case 8:
			u = binary.LittleEndian.Uint64(buf[off:])
		default:
			panic(fmt.Sprintf("unexpected scalar size %d of type kind %d", typ.Size, typ.Kind))
		}
		if typ.IsSigned() {
			return truncateInt(typ, u)
		}
		return Value{u: u}
	case storeBytes:
		cp := make([]byte, typ.Size)
		copy(cp, buf[off:off+typ.Size])
		return Value{ref: cp}
	default:
		panic(fmt.Sprintf("read of type kind %d from memory", typ.Kind))
	}
}

func writeVal(buf []byte, off int64, typ *Type, v Value) {
	switch typ.storage() {
	case storeScalar:
		switch typ.Size {
		case 1:
			buf[off] = byte(v.u)
		case 2:
			binary.LittleEndian.PutUint16(buf[off:], uint16(v.u))
		case 4:
			binary.LittleEndian.PutUint32(buf[off:], uint32(v.u))
		case 8:
			binary.LittleEndian.PutUint64(buf[off:], v.u)
		default:
			panic(fmt.Sprintf("unexpected scalar size %d of type kind %d", typ.Size, typ.Kind))
		}
	case storeBytes:
		b, ok := v.ref.([]byte)
		if !ok || int64(len(b)) != typ.Size {
			panic(fmt.Sprintf("value of %d bytes stored as type kind %d of size %d", len(b), typ.Kind, typ.Size))
		}
		copy(buf[off:off+typ.Size], b)
	default:
		panic(fmt.Sprintf("write of type kind %d to memory", typ.Kind))
	}
}

func readSoaElem(buf []byte, baseOff int64, elem *Type, n, idx int64) Value {
	dst := make([]byte, elem.Size)
	l := elem.getSoaLayout()
	pad := elem.soaPadFor(l, alignRem(n))
	for fi, f := range elem.Fields {
		fSz := f.Type.Size
		srcOff := baseOff + l.colOffset(pad, n, fi) + idx*fSz
		copy(dst[f.Offset:f.Offset+fSz], buf[srcOff:srcOff+fSz])
	}
	return Value{ref: dst}
}

func writeSoaElem(buf []byte, baseOff int64, elem *Type, n, idx int64, v Value) {
	src, ok := v.ref.([]byte)
	if !ok || int64(len(src)) != elem.Size {
		panic(fmt.Sprintf("value of %d bytes stored as soa element of size %d", len(src), elem.Size))
	}
	l := elem.getSoaLayout()
	pad := elem.soaPadFor(l, alignRem(n))
	for fi, f := range elem.Fields {
		fSz := f.Type.Size
		dstOff := baseOff + l.colOffset(pad, n, fi) + idx*fSz
		copy(buf[dstOff:dstOff+fSz], src[f.Offset:f.Offset+fSz])
	}
}

// repeatBytes fills dst by repeating its first elemSize bytes.
func repeatBytes(dst []byte, elemSize int64) {
	total := int64(len(dst))
	for filled := elemSize; filled < total; {
		chunk := min(filled, total-filled)
		copy(dst[filled:filled+chunk], dst[:chunk])
		filled += chunk
	}
}

func fillSoaColumns(dst []byte, elem *Type, n int64, v Value) {
	if n <= 0 {
		return
	}
	src := v.bytes()
	l := elem.getSoaLayout()
	pad := elem.soaPadFor(l, alignRem(n))
	for fi, f := range elem.Fields {
		fSz := f.Type.Size
		colOff := l.colOffset(pad, n, fi)
		col := dst[colOff : colOff+n*fSz]
		copy(col[:fSz], src[f.Offset:f.Offset+fSz])
		repeatBytes(col, fSz)
	}
}

// caseTag reads the tag of a union, Option or Result value (5.5). A tag that
// names no case can only come from memory never written as such a value.
func caseTag(typ *Type, b []byte) int {
	tag := binary.LittleEndian.Uint32(b)
	if uint64(tag) >= uint64(len(typ.Cases)) {
		internalf("invalid tag %d of a value of %s", tag, typ.Name)
	}
	return int(tag)
}

// makeCase builds a value of case idx of a union, Option or Result, with the
// payload v if the case has one.
func makeCase(typ *Type, idx int, v Value) Value {
	b := make([]byte, typ.Size)
	binary.LittleEndian.PutUint32(b, uint32(idx))
	if pt := typ.Cases[idx].Payload; pt != nil {
		writeVal(b, typ.PayloadOff, pt, v)
	}
	return Value{ref: b}
}

// payloadOf reads a copy of the payload of case idx. It never reads the
// payload of another case than the one the value has.
func payloadOf(typ *Type, idx int, b []byte) Value {
	if tag := caseTag(typ, b); tag != idx {
		internalf("read of the payload of case %s of a value of case %s", typ.Cases[idx].Name, typ.Cases[tag].Name)
	}
	pt := typ.Cases[idx].Payload
	if pt == nil {
		internalf("read of the payload of case %s, which has none", typ.Cases[idx].Name)
	}
	return readVal(b, typ.PayloadOff, pt)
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

var (
	sliceU8Type  = NewSliceType(TypeU8)
	sliceF32Type = NewSliceType(TypeF32)
)

// makeTempSlice wraps a temporary array value as a sliceView for a ref []T
// parameter, checking the element type as makeBorrow does.
func makeTempSlice(pt, argTyp *Type, v Value) localSlot {
	if argTyp == nil || argTyp.Kind != TyArray || !sameType(argTyp.Elem, pt.Elem) {
		internalf("cannot borrow temporary as slice")
	}
	b, ok := v.ref.([]byte)
	if !ok || int64(len(b)) != argTyp.Size {
		internalf("temporary array size mismatch")
	}
	return localSlot{ref: &sliceView{
		mem:      &memObj{buf: b},
		off:      0,
		elemType: pt.Elem,
		length:   argTyp.Len,
	}}
}

func (ev *evaluator) makeBorrow(p placeRef, pt *Type, isMut bool) (localSlot, borrowRec) {
	if p.soaLen > 0 && p.typ.Kind != TySoaColumn {
		internalf("cannot borrow element of column array or slice")
	}
	if isMut && p.readOnly {
		internalf("cannot borrow read-only place as mut")
	}
	if pt.Kind == TySoaSlice {
		if (p.typ.Kind != TySoaSlice && p.typ.Kind != TySoaArray) || !sameType(p.typ.Elem, pt.Elem) {
			internalf("cannot borrow type kind %d as column slice", p.typ.Kind)
		}
		switch p.typ.Kind {
		case TySoaSlice:
			checkRef(TySoaSlice, p.ref)
			checkRefType(pt, p.ref)
			sv := p.ref.(*soaSliceView)
			return localSlot{ref: sv}, soaSliceBorrowRec(sv, isMut)
		case TySoaArray:
			p.checkBytePlace("access to", true)
			var totalSize int64
			if p.typ.Len > 0 {
				totalSize = p.typ.Size
			}
			sv := &soaSliceView{
				mem:       p.mem,
				off:       p.off,
				elemType:  p.typ.Elem,
				length:    p.typ.Len,
				totalSize: totalSize,
			}
			rec := borrowRec{
				isMut: isMut,
				obj:   sv,
				mem:   p.mem,
				start: p.off,
				end:   p.off + p.typ.Size,
			}
			return localSlot{ref: sv}, rec
		}
	}
	if pt.Kind == TySlice {
		if !sameType(p.typ.Elem, pt.Elem) {
			internalf("cannot borrow type kind %d as slice", p.typ.Kind)
		}
		switch p.typ.Kind {
		case TySlice:
			checkRef(TySlice, p.ref)
			checkRefType(pt, p.ref)
			sv := p.ref.(*sliceView)
			if isMut && sv.readOnly {
				internalf("cannot borrow read-only place as mut")
			}
			return localSlot{ref: sv, readOnly: sv.readOnly}, sliceBorrowRec(sv, isMut)
		case TyArray:
			p.checkBytePlace("access to", true)
			sv := &sliceView{
				mem:      p.mem,
				off:      p.off,
				elemType: p.typ.Elem,
				length:   p.typ.Len,
				readOnly: p.readOnly,
			}
			rec := borrowRec{
				isMut: isMut,
				obj:   sv,
				mem:   p.mem,
				start: p.off,
				end:   p.off + p.typ.Size,
			}
			return localSlot{ref: sv, readOnly: p.readOnly}, rec
		case TyList:
			checkRef(TyList, p.ref)
			lh := p.ref.(*listHeader)
			if !sameType(lh.elemType, pt.Elem) {
				internalf("list element type mismatch")
			}
			sv := &sliceView{
				mem:      lh.mem,
				off:      lh.off,
				elemType: lh.elemType,
				length:   lh.length,
				owner:    lh,
			}
			return localSlot{ref: sv}, sliceBorrowRec(sv, isMut)
		case TyPoolRows:
			checkRef(TyPoolRows, p.ref)
			pool := p.ref.(*poolObj)
			if !sameType(pool.elemType, pt.Elem) {
				internalf("pool element type mismatch")
			}
			sv := pool.rowsSlice()
			return localSlot{ref: sv}, sliceBorrowRec(sv, isMut)
		case TyMapKeys:
			checkRef(TyMapKeys, p.ref)
			m := p.ref.(*mapObj)
			if !sameType(m.keyType, pt.Elem) {
				internalf("map key type mismatch")
			}
			sv := m.keysSlice()
			return localSlot{ref: sv, readOnly: true}, mapKeysBorrowRec(m, isMut)
		case TyMapValues:
			checkRef(TyMapValues, p.ref)
			m := p.ref.(*mapObj)
			if !sameType(m.valType, pt.Elem) {
				internalf("map value type mismatch")
			}
			sv := m.valsSlice()
			return localSlot{ref: sv}, mapValuesBorrowRec(m, isMut)
		case TySoaColumn:
			var sv *sliceView
			var rec borrowRec
			if soaSV, ok := p.ref.(*soaSliceView); ok {
				checkRef(TySoaSlice, soaSV)
				sv = &sliceView{
					mem:      soaSV.mem,
					off:      p.off,
					elemType: p.typ.Elem,
					length:   p.soaLen,
					readOnly: p.readOnly,
				}
				if p.soaLen > 0 {
					rec = sliceBorrowRec(sv, isMut)
				} else {
					rec = borrowRec{isMut: isMut, obj: soaColKey{sv: soaSV, field: int(p.soaIndex)}}
				}
			} else {
				p.checkBytePlace("access to", true)
				sv = &sliceView{
					mem:      p.mem,
					off:      p.off,
					elemType: p.typ.Elem,
					length:   p.soaLen,
					readOnly: p.readOnly,
				}
				end := p.off + p.soaLen*p.typ.Elem.Size
				if p.soaLen == 0 {
					end = p.off + 1
				}
				rec = borrowRec{
					isMut: isMut,
					obj:   sv,
					mem:   p.mem,
					start: p.off,
					end:   end,
				}
			}
			return localSlot{ref: sv, readOnly: p.readOnly}, rec
		default:
			internalf("cannot borrow type kind %d as slice", p.typ.Kind)
			return localSlot{}, borrowRec{}
		}
	}
	if !p.typ.Equal(pt) {
		internalf("cannot borrow type kind %d as kind %d", p.typ.Kind, pt.Kind)
	}
	switch pt.Kind {
	case TyList, TyPool, TyMap, TyStr, TyArena:
		checkRef(pt.Kind, p.ref)
		checkRefType(pt, p.ref)
		return localSlot{ref: p.ref}, p.borrowRec(isMut)
	case TyStruct:
		if pt.IsPoolStruct {
			ev.checkRef(TyStruct, p.ref)
			checkRefType(pt, p.ref)
			return localSlot{ref: p.ref}, p.borrowRec(isMut)
		}
		p.checkBytePlace("access to", true)
		return localSlot{mem: p.mem, off: p.off, readOnly: p.readOnly}, p.borrowRec(isMut)
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool,
		TyArray, TySoaArray, TyUnion, TyOption, TyResult, TyDistinct, TyHandle, TyResource,
		TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		p.checkBytePlace("access to", true)
		return localSlot{mem: p.mem, off: p.off, readOnly: p.readOnly}, p.borrowRec(isMut)
	default:
		panic(fmt.Sprintf("unexpected borrowed type kind %d", pt.Kind))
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
	switch e.Typ.Prim().Kind {
	case TyF32:
		f, ok := parseFloatLit(e.Text, e.Neg, 32)
		if !ok {
			failf("f32 literal %q is infinite", e.Text)
		}
		return Value{u: uint64(math.Float32bits(float32(f)))}
	case TyF64:
		f, ok := parseFloatLit(e.Text, e.Neg, 64)
		if !ok {
			failf("f64 literal %q is infinite", e.Text)
		}
		return Value{u: math.Float64bits(f)}
	default:
		failf("unexpected float literal type kind: %d", e.Typ.Kind)
		return Value{}
	}
}

// parseFloatLit rounds a float literal of 2.8 (with its folded sign) to the
// nearest value of a float of bitSize bits, ties to even (6.3). It returns
// false when the result is infinite. strconv.ParseFloat alone is not enough:
// it stops reading exponent digits past a few, so a long mantissa with a
// large exponent comes out wrong. The literal is first brought to the form
// 0.D * 10^E, with D starting with a nonzero digit, at most 801 digits of
// it (the 801st standing for all those cut off, so a tie is still seen as
// one, as ParseFloat keeps 800), and E clamped where the result is surely
// zero or infinite.
func parseFloatLit(text string, neg bool, bitSize int) (float64, bool) {
	clean := strings.ReplaceAll(text, "_", "")
	mant, expText := clean, ""
	if i := strings.IndexAny(clean, "eE"); i >= 0 {
		mant, expText = clean[:i], clean[i+1:]
	}
	intPart, fracPart, _ := strings.Cut(mant, ".")
	digits := intPart + fracPart
	first := strings.IndexFunc(digits, func(r rune) bool { return r != '0' })
	sign, zero := "", 0.0
	if neg {
		sign, zero = "-", math.Copysign(0, -1)
	}
	if first < 0 {
		return zero, true
	}
	sig := strings.TrimRight(digits[first:], "0")
	if len(sig) > 800 {
		sig = sig[:800] + "1"
	}
	// The value is 0.sig * 10^(len(intPart) - first + exp).
	const limit = 1 << 40 // far beyond any exponent that is not zero or infinite
	exp := int64(0)
	expNeg := strings.HasPrefix(expText, "-")
	for _, c := range strings.TrimLeft(expText, "+-") {
		if exp < limit {
			exp = exp*10 + int64(c-'0')
		}
	}
	if expNeg {
		exp = -exp
	}
	e10 := int64(len(intPart)-first) + exp
	switch {
	case e10 > 400: // at least 10^400
		return math.Inf(1), false
	case e10 < -400: // below 10^-401, under half the smallest subnormal
		return zero, true
	}
	f, err := strconv.ParseFloat(sign+"0."+sig+"e"+strconv.FormatInt(e10, 10), bitSize)
	if err != nil {
		return f, false
	}
	return f, true
}

func truncateInt(typ *Type, u uint64) Value {
	switch typ.Prim().Kind {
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
	typ = typ.Prim()
	switch op {
	case TokNot:
		return boolVal(v.u == 0)
	case TokTilde:
		if typ.IsMask() {
			src := v.bytes()
			dst := make([]byte, len(src))
			for off := 0; off < len(src); off += 4 {
				u := ^binary.LittleEndian.Uint32(src[off:])
				binary.LittleEndian.PutUint32(dst[off:], u)
			}
			return Value{ref: dst}
		}
		return truncateInt(typ, ^v.u)
	case TokMinus:
		if typ.IsVector() || typ.IsLanes() {
			src := v.bytes()
			dst := make([]byte, len(src))
			for off := 0; off < len(src); off += 4 {
				u := binary.LittleEndian.Uint32(src[off:]) ^ (1 << 31)
				binary.LittleEndian.PutUint32(dst[off:], u)
			}
			return Value{ref: dst}
		}
		switch typ.Kind {
		case TyF32:
			return Value{u: uint64(uint32(v.u) ^ (1 << 31))}
		case TyF64:
			return Value{u: v.u ^ (1 << 63)}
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
		return Value{u: toBits(T(a + b))}
	case TokMinus:
		return Value{u: toBits(T(a - b))}
	case TokStar:
		return Value{u: toBits(T(a * b))}
	case TokSlash:
		return Value{u: toBits(T(a / b))}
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

// intArith computes a + b, a - b, a * b, a / b or a % b of an integer type
// (6.5). It gives the stop code instead of the value where the operator stops.
func intArith(op TokenKind, typ *Type, lv, rv Value) (Value, string) {
	if typ.IsSigned() {
		a, b := int64(lv.u), int64(rv.u)
		minV, maxV := typ.MinSigned(), typ.MaxSigned()
		switch op {
		case TokPlus:
			if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) || a+b < minV || a+b > maxV {
				return Value{}, "R0101"
			}
			return Value{u: uint64(a + b)}, ""
		case TokMinus:
			if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) || a-b < minV || a-b > maxV {
				return Value{}, "R0101"
			}
			return Value{u: uint64(a - b)}, ""
		case TokStar:
			if a == 0 || b == 0 {
				return Value{u: 0}, ""
			}
			if (a == math.MinInt64 && b == -1) || (b == math.MinInt64 && a == -1) {
				return Value{}, "R0101"
			}
			res := a * b
			if res/a != b || res < minV || res > maxV {
				return Value{}, "R0101"
			}
			return Value{u: uint64(res)}, ""
		case TokSlash, TokPercent:
			if b == 0 {
				return Value{}, "R0102"
			}
			if a == minV && b == -1 {
				return Value{}, "R0101"
			}
			if op == TokSlash {
				return Value{u: uint64(a / b)}, ""
			}
			return Value{u: uint64(a % b)}, ""
		default:
			panic(fmt.Sprintf("unexpected integer arithmetic op: %d", op))
		}
	}
	a, b, maxV := lv.u, rv.u, typ.MaxUnsigned()
	switch op {
	case TokPlus:
		res, carry := bits.Add64(a, b, 0)
		if carry != 0 || res > maxV {
			return Value{}, "R0101"
		}
		return Value{u: res}, ""
	case TokMinus:
		if a < b {
			return Value{}, "R0101"
		}
		return Value{u: a - b}, ""
	case TokStar:
		hi, lo := bits.Mul64(a, b)
		if hi != 0 || lo > maxV {
			return Value{}, "R0101"
		}
		return Value{u: lo}, ""
	case TokSlash, TokPercent:
		if b == 0 {
			return Value{}, "R0102"
		}
		if op == TokSlash {
			return Value{u: a / b}, ""
		}
		return Value{u: a % b}, ""
	default:
		panic(fmt.Sprintf("unexpected integer arithmetic op: %d", op))
	}
}

// checkedArith is a checked_ function (10.8): Some of the result, or None
// where the operator would stop.
func checkedArith(op TokenKind, optTyp *Type, lv, rv Value) Value {
	elem := optTyp.Cases[1].Payload
	res, stop := intArith(op, elem, lv, rv)
	if stop != "" {
		return makeCase(optTyp, 0, Value{})
	}
	return makeCase(optTyp, 1, res)
}

// saturatingArith is a saturating_ function (10.8): the result, or the limit
// of the type nearest to it.
func saturatingArith(op TokenKind, typ *Type, lv, rv Value) Value {
	res, stop := intArith(op, typ, lv, rv)
	if stop == "" {
		return res
	}
	if typ.IsUnsigned() {
		if op == TokMinus {
			return Value{u: 0}
		}
		return Value{u: typ.MaxUnsigned()}
	}
	a, b := int64(lv.u), int64(rv.u)
	var tooLarge bool
	switch op {
	case TokPlus:
		tooLarge = a > 0
	case TokMinus:
		tooLarge = b < 0
	case TokStar:
		tooLarge = (a < 0) == (b < 0)
	default:
		panic(fmt.Sprintf("unexpected saturating op: %d", op))
	}
	if tooLarge {
		return Value{u: uint64(typ.MaxSigned())}
	}
	return Value{u: uint64(typ.MinSigned())}
}

func readF32(b []byte, i int) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
}

func writeF32(b []byte, i int, f float32) {
	binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(f))
}

func evalVecBin(op TokenKind, lt, rt *Type, lv, rv Value) Value {
	switch {
	case lt.IsVector() && rt.IsVector():
		if lt != rt {
			panic(fmt.Sprintf("mismatched vector types in evalVecBin: %s, %s", lt.Name, rt.Name))
		}
		a, b := lv.bytes(), rv.bytes()
		n := len(lt.Fields)
		dst := make([]byte, n*4)
		switch op {
		case TokPlus:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)+readF32(b, i)))
			}
		case TokMinus:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)-readF32(b, i)))
			}
		default:
			panic(fmt.Sprintf("unexpected vector binary op: %d", op))
		}
		return Value{ref: dst}
	case lt.IsVector() && rt.Kind == TyF32:
		a := lv.bytes()
		s := math.Float32frombits(uint32(rv.u))
		n := len(lt.Fields)
		dst := make([]byte, n*4)
		switch op {
		case TokStar:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)*s))
			}
		case TokSlash:
			for i := range n {
				writeF32(dst, i, float32(readF32(a, i)/s))
			}
		default:
			panic(fmt.Sprintf("unexpected vector-scalar binary op: %d", op))
		}
		return Value{ref: dst}
	case lt.Kind == TyF32 && rt.IsVector():
		s := math.Float32frombits(uint32(lv.u))
		a := rv.bytes()
		n := len(rt.Fields)
		dst := make([]byte, n*4)
		switch op {
		case TokStar:
			for i := range n {
				writeF32(dst, i, float32(s*readF32(a, i)))
			}
		default:
			panic(fmt.Sprintf("unexpected scalar-vector binary op: %d", op))
		}
		return Value{ref: dst}
	default:
		panic(fmt.Sprintf("unexpected vector operand kinds: %d, %d", lt.Kind, rt.Kind))
	}
}

func evalDot(vecTyp *Type, av, bv Value) Value {
	a, b := av.bytes(), bv.bytes()
	n := len(vecTyp.Fields)
	sum := float32(readF32(a, 0) * readF32(b, 0))
	for i := 1; i < n; i++ {
		prod := float32(readF32(a, i) * readF32(b, i))
		sum = float32(sum + prod)
	}
	return Value{u: uint64(math.Float32bits(sum))}
}

func evalCross(av, bv Value) Value {
	a, b := av.bytes(), bv.bytes()
	ax, ay, az := readF32(a, 0), readF32(a, 1), readF32(a, 2)
	bx, by, bz := readF32(b, 0), readF32(b, 1), readF32(b, 2)
	dst := make([]byte, 12)
	writeF32(dst, 0, float32(float32(ay*bz)-float32(az*by)))
	writeF32(dst, 1, float32(float32(az*bx)-float32(ax*bz)))
	writeF32(dst, 2, float32(float32(ax*by)-float32(ay*bx)))
	return Value{ref: dst}
}

func evalSqrt(typ *Type, v Value) Value {
	switch typ.Kind {
	case TyF32:
		x := math.Float32frombits(uint32(v.u))
		return Value{u: uint64(math.Float32bits(float32(math.Sqrt(float64(x)))))}
	case TyF64:
		x := math.Float64frombits(v.u)
		return Value{u: math.Float64bits(math.Sqrt(x))}
	case TyF32x4, TyF32x8:
		src := v.bytes()
		n := int(typ.Len)
		dst := make([]byte, n*4)
		for i := range n {
			x := readF32(src, i)
			writeF32(dst, i, float32(math.Sqrt(float64(x))))
		}
		return Value{ref: dst}
	default:
		panic(fmt.Sprintf("unexpected sqrt type kind: %d", typ.Kind))
	}
}

func writeMaskLane(b []byte, i int, v bool) {
	if v {
		binary.LittleEndian.PutUint32(b[i*4:], 0xffffffff)
	}
}

func evalLanesBin(op TokenKind, typ *Type, lv, rv Value) Value {
	a, b := lv.bytes(), rv.bytes()
	n := int(typ.Len)
	dst := make([]byte, n*4)
	switch op {
	case TokPlus:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)+readF32(b, i)))
		}
	case TokMinus:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)-readF32(b, i)))
		}
	case TokStar:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)*readF32(b, i)))
		}
	case TokSlash:
		for i := range n {
			writeF32(dst, i, float32(readF32(a, i)/readF32(b, i)))
		}
	case TokEqEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) == readF32(b, i))
		}
	case TokNotEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) != readF32(b, i))
		}
	case TokLt:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) < readF32(b, i))
		}
	case TokLtEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) <= readF32(b, i))
		}
	case TokGt:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) > readF32(b, i))
		}
	case TokGtEq:
		for i := range n {
			writeMaskLane(dst, i, readF32(a, i) >= readF32(b, i))
		}
	default:
		panic(fmt.Sprintf("unexpected lanes binary op: %d", op))
	}
	return Value{ref: dst}
}

func evalMaskBin(op TokenKind, lv, rv Value) Value {
	a, b := lv.bytes(), rv.bytes()
	dst := make([]byte, len(a))
	switch op {
	case TokAmp:
		for off := 0; off < len(a); off += 4 {
			u := binary.LittleEndian.Uint32(a[off:]) & binary.LittleEndian.Uint32(b[off:])
			binary.LittleEndian.PutUint32(dst[off:], u)
		}
	case TokPipe:
		for off := 0; off < len(a); off += 4 {
			u := binary.LittleEndian.Uint32(a[off:]) | binary.LittleEndian.Uint32(b[off:])
			binary.LittleEndian.PutUint32(dst[off:], u)
		}
	default:
		panic(fmt.Sprintf("unexpected mask binary op: %d", op))
	}
	return Value{ref: dst}
}

func evalBinaryOp(op TokenKind, pos Pos, lt, rt *Type, lv, rv Value) Value {
	if lt.IsVector() || rt.IsVector() {
		return evalVecBin(op, lt, rt, lv, rv)
	}
	typ := lt.Prim()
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
	case typ.Kind == TyHandle:
		switch op {
		case TokEqEq:
			return boolVal(bytes.Equal(lv.bytes(), rv.bytes()))
		case TokNotEq:
			return boolVal(!bytes.Equal(lv.bytes(), rv.bytes()))
		default:
			panic(fmt.Sprintf("unexpected handle binary op: %d", op))
		}
	case typ.Kind == TyF32:
		return evalFloatBin(op, math.Float32frombits(uint32(lv.u)), math.Float32frombits(uint32(rv.u)),
			func(f float32) uint64 { return uint64(math.Float32bits(f)) })
	case typ.Kind == TyF64:
		return evalFloatBin(op, math.Float64frombits(lv.u), math.Float64frombits(rv.u), math.Float64bits)
	case typ.IsInt():
		switch op {
		case TokPlus, TokMinus, TokStar, TokSlash, TokPercent:
			res, stop := intArith(op, typ, lv, rv)
			if stop == "R0101" {
				stopf(stop, pos, "integer overflow")
			}
			if stop != "" {
				stopf(stop, pos, "division by zero")
			}
			return res
		}
		signed := typ.IsSigned()
		switch op {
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
			if signed {
				res := int64(truncateInt(typ, lv.u<<rv.u).u)
				if res>>rv.u != int64(lv.u) {
					stopf("R0101", pos, "shift overflow")
				}
				return Value{u: uint64(res)}
			}
			res := (lv.u << rv.u) & typ.MaxUnsigned()
			if res>>rv.u != lv.u {
				stopf("R0101", pos, "shift overflow")
			}
			return Value{u: res}
		case TokShr:
			if rv.u >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			if signed {
				return Value{u: uint64(int64(lv.u) >> rv.u)}
			}
			return Value{u: lv.u >> rv.u}
		case TokEqEq:
			return boolVal(lv.u == rv.u)
		case TokNotEq:
			return boolVal(lv.u != rv.u)
		case TokLt, TokLtEq, TokGt, TokGtEq:
			var c int
			if signed {
				c = cmpOrdered(int64(lv.u), int64(rv.u))
			} else {
				c = cmpOrdered(lv.u, rv.u)
			}
			switch op {
			case TokLt:
				return boolVal(c < 0)
			case TokLtEq:
				return boolVal(c <= 0)
			case TokGt:
				return boolVal(c > 0)
			default:
				return boolVal(c >= 0)
			}
		default:
			panic(fmt.Sprintf("unexpected integer binary op: %d", op))
		}
	case typ.IsLanes():
		return evalLanesBin(op, typ, lv, rv)
	case typ.IsMask():
		return evalMaskBin(op, lv, rv)
	default:
		panic(fmt.Sprintf("unexpected binary op type kind: %d", typ.Kind))
	}
}

func cmpOrdered[T int64 | uint64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func boolVal(b bool) Value {
	if b {
		return Value{u: 1}
	}
	return Value{u: 0}
}

func evalConv(from, to *Type, v Value, pos Pos) Value {
	// A conversion between a distinct type and its base type keeps the value
	// and never stops (5.15).
	if from.Prim() == to.Prim() {
		return v
	}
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

// sliceViewKey is the identity of a slice view in the borrow checks: the
// view itself, except for a list or pool rows seen as a slice, which count as
// the list or pool.
func sliceViewKey(sv *sliceView) any {
	if sv.owner != nil {
		return sv.owner
	}
	return sv
}
