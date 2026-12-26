package interp

import (
	"encoding/binary"
	"math"
)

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

func checkPool(p *poolObj) {
	if p == nil {
		internalf("access through uninitialized pool")
	}
	checkArena(p.mem)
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
	starts, newUsed := ev.planArena(ar, n, "negative pool capacity", pos,
		arenaRange{align: 8, elem: 12},
		arenaRange{align: 8, elem: elem.Size},
	)
	if ev.poolsMade == math.MaxUint32 {
		stopf("R0507", pos, "no pool id left")
	}
	ar.used = newUsed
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
