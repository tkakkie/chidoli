package interp

import (
	"math"
	"math/bits"
)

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

func checkMap(m *mapObj) {
	if m == nil {
		internalf("access through uninitialized map")
	}
	checkArena(m.mem)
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
