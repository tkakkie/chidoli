package interp

import "fmt"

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

type strView struct {
	mem    *memObj
	off    int64
	length int64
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
	soaLen   int64      // column array/slice length for an element ps[i] (typ.Kind != TySoaColumn) or a column ps.field (typ.Kind == TySoaColumn)
	soaIndex int64      // element index i for an element ps[i], or field index for a column ps.field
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
