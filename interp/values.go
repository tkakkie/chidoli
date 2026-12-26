package interp

import (
	"encoding/binary"
	"fmt"
)

type Value struct {
	u   uint64
	ref any // []byte, *sliceView, *listHeader, *strView, or *arenaObj
}

func (v Value) bytes() []byte {
	b, _ := v.ref.([]byte)
	return b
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
