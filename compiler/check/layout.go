package check

import (
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxTypeSize = 16 << 20
const maxTypeDepth = 1000

// The C representation of each view and pool has 8-byte alignment (14.3).
const viewAlignment = 8
const sliceSize = 16 // Also the size of str.

var primitives = func() map[string]*checkedType {
	types := map[string]*checkedType{"bool": {kind: boolKind, size: 1, align: 1}}
	for _, name := range strings.Fields("i8 i16 i32 i64 u8 u16 u32 u64 f32 f64") {
		bits, _ := strconv.Atoi(name[1:])
		size := int64(bits / 8)
		kind := integerKind
		if name[0] == 'f' {
			kind = floatKind
		}
		types[name] = &checkedType{kind: kind, bits: bits, unsigned: name[0] == 'u', size: size, align: size}
	}
	return types
}()
var stringType = newStringType()
var arenaType = &checkedType{kind: arenaKind}

func newStringType() *checkedType {
	return &checkedType{kind: stringKind, elem: primitives["u8"], size: sliceSize, align: viewAlignment}
}

func newSliceType(elem *checkedType) *checkedType {
	return &checkedType{kind: sliceKind, elem: elem, size: sliceSize, align: viewAlignment}
}

func newListType(elem *checkedType) *checkedType {
	return &checkedType{kind: listKind, elem: elem, size: 24, align: viewAlignment}
}

func newPoolType(elem *checkedType) *checkedType {
	return &checkedType{kind: poolKind, elem: elem, size: 40, align: viewAlignment}
}

func newDistinctType(base *checkedType) *checkedType {
	return &checkedType{kind: distinctKind, base: base, size: base.size, align: base.align}
}

func (c *checker) array(at lexer.Position, length int64, elem *checkedType) *checkedType {
	t := checkedType{kind: arrayKind, elem: elem, length: length}
	if length >= 0 && c.deferElementLayout(at, t) {
		return c.internShape(t)
	}
	if size := c.layout(elem); length >= 0 && size != 0 {
		depth := elem.depth + 1
		switch {
		case length > maxTypeSize/size:
			c.error(at, "E4012", "type exceeds 16 MiB", "")
			t.length = -1
		case depth > maxTypeDepth:
			c.error(at, "E4012", "type depth exceeds 1,000", "")
			t.length = -1
		case length == 0:
			t.size, t.align, t.depth = 1, 1, depth
		default:
			t.size, t.align, t.depth = length*size, elem.align, depth
		}
	}
	result := c.internComposite(t)
	if c.bodyInfo != nil {
		c.bodyInfo.compositeTypes = append(c.bodyInfo.compositeTypes, result)
	}
	return result
}

func (c *checker) handle(elem *checkedType) *checkedType {
	if elem == unknown {
		return unknown
	}
	t := c.internComposite(checkedType{kind: handleKind, elem: elem, size: 12, align: 4})
	if c.bodyInfo != nil {
		c.bodyInfo.compositeTypes = append(c.bodyInfo.compositeTypes, t)
	}
	return t
}

// Containment order stops at pools and handles. In Handle[[2]Cell]
// inside Cell, the array has an identity now but can only be sized
// after Cell. Revisit such arguments inside out, in resolution order.
func (c *checker) deferElementLayout(at lexer.Position, t checkedType) bool {
	if !c.preparing || t.elem.size != 0 && (t.errType == nil || t.errType.size != 0) ||
		!t.elem.hasIdentity() || t.errType != nil && !t.errType.hasIdentity() {
		return false
	}
	decl := c.current
	c.afterPrepare = append(c.afterPrepare, func() {
		c.current = decl
		// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind stringKind sliceKind listKind poolKind handleKind arenaKind unionKind distinctKind
		switch t.kind {
		case arrayKind:
			c.array(at, t.length, t.elem)
		case optionKind, resultKind:
			c.tagged(at, t.elem, t.errType)
		default:
			panic("unexpected deferred layout type")
		}
	})
	return true
}

func (c *checker) layout(t *checkedType) int64 {
	if t == nil {
		return 0
	}
	switch t.kind {
	case structKind, unionKind:
	case unknownKind, boolKind, integerKind, floatKind, arrayKind, stringKind, sliceKind, listKind, arenaKind, distinctKind, optionKind, resultKind, poolKind, handleKind:
		return t.size
	default:
		panic("unexpected layout type")
	}
	record := t.record
	if t.layoutStarted {
		return t.size
	}
	t.layoutStarted = true
	if t.union != nil {
		if len(t.cases) == 0 {
			return 0
		}
		var layout taggedLayout
		for _, item := range t.cases {
			if item.Payload != nil {
				layout.add(c, c.resolve(item.Payload))
			}
		}
		layout.finish(c, t, t.union.Name.Position)
		return t.size
	}
	size, align := int64(0), int64(1)
	depth := 0
	valid := true
	fields := c.fields[record]
	offsets := make([]int64, len(fields))
	for i, field := range fields {
		ft := c.resolveField(field.Type)
		if c.layout(ft) == 0 {
			valid = false
			continue
		}
		if size <= maxTypeSize {
			offsets[i] = roundUp(size, ft.align)
			size = offsets[i] + ft.size
		}
		align = max(align, ft.align)
		depth = max(depth, ft.depth+1)
	}
	if valid {
		size = roundUp(size, align)
		c.setLayout(t, record.Name.Position, size, align, depth)
		if t.size != 0 {
			t.fieldOffsets = offsets
		}
	}
	return t.size
}

func (c *checker) setLayout(t *checkedType, at lexer.Position, size, align int64, depth int) {
	switch {
	case size > maxTypeSize:
		c.error(at, "E4012", "type exceeds 16 MiB", "")
	case depth > maxTypeDepth:
		c.error(at, "E4012", "type depth exceeds 1,000", "")
	default:
		t.size, t.align, t.depth = size, align, depth
	}
}

func roundUp(size, align int64) int64 { return (size + align - 1) &^ (align - 1) }

// Unions and both bracketed types share the layout of a tag and one payload.
type taggedLayout struct {
	size, align int64
	depth       int
	incomplete  bool
	copy        copyKind
}

func (l *taggedLayout) add(c *checker, payload *checkedType) {
	if c.layout(payload) == 0 {
		l.incomplete = true
	}
	l.size = max(l.size, payload.size)
	l.align = max(l.align, payload.align)
	l.depth = max(l.depth, payload.depth)
	switch c.copyClass(payload) {
	case copyExplicit:
		l.copy = copyExplicit
	case copyUnknown:
		if l.copy != copyExplicit {
			l.copy = copyUnknown
		}
	case copyOrdinary:
	default:
		panic("unexpected payload copy kind")
	}
}

func (l taggedLayout) finish(c *checker, t *checkedType, at lexer.Position) {
	t.copyKind = l.copy
	if t.copyKind == copyUnchecked {
		t.copyKind = copyOrdinary
	}
	if !l.incomplete {
		align := max(4, l.align)
		c.setLayout(t, at, roundUp(align+l.size, align), align, l.depth+1)
		if t.size != 0 && l.size != 0 {
			t.payloadOffset = align
		}
	}
}

func (c *checker) tagged(at lexer.Position, elem, errType *checkedType) *checkedType {
	if elem == unknown || errType == unknown {
		return unknown
	}
	t := checkedType{kind: optionKind, elem: elem, errType: errType}
	if errType != nil {
		t.kind = resultKind
	}
	if c.lengthLiteral != nil && *c.lengthLiteral {
		return &t
	}
	if c.deferElementLayout(at, t) {
		return c.internShape(t)
	}
	var l taggedLayout
	l.add(c, elem)
	if errType != nil {
		l.add(c, errType)
	}
	l.finish(c, &t, at)
	result := c.internComposite(t)
	if c.bodyInfo != nil {
		c.bodyInfo.compositeTypes = append(c.bodyInfo.compositeTypes, result)
	}
	return result
}
