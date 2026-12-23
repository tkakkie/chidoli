package check

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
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
	return c.arrayLayout(at, length, elem, false)
}

func (c *checker) arrayLayout(at lexer.Position, length int64, elem *checkedType, columns bool) *checkedType {
	t := checkedType{kind: arrayKind, elem: elem, length: length, columns: columns}
	if columns {
		if existing := c.composites[t.key()]; existing != nil && existing.size != 0 {
			if c.body != nil {
				c.compositeTypes = append(c.compositeTypes, existing)
			}
			return existing
		}
	}
	if length >= 0 && c.deferElementLayout(at, t) {
		return c.internShape(t)
	}
	if size := c.layout(elem); length >= 0 && size != 0 {
		depth := elem.depth + 1
		switch {
		case columns:
			c.layoutColumns(&t, at, depth)
			if t.size == 0 {
				t.length = -1
			}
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
	if c.body != nil {
		c.compositeTypes = append(c.compositeTypes, result)
	}
	return result
}

func (c *checker) layoutColumns(t *checkedType, at lexer.Position, depth int) {
	record := t.elem.record
	fields := c.fields[record]
	if t.length == 0 {
		c.setLayout(t, at, int64(len(fields)), 1, depth)
		return
	}
	sizes := c.columnSizes[record]
	if sizes == nil {
		if c.columnSizes == nil {
			c.columnSizes = make(map[*ast.Struct]*[viewAlignment]columnSize)
		}
		sizes = new([viewAlignment]columnSize)
		c.columnSizes[record] = sizes
	}
	residue := t.length % viewAlignment
	size := &sizes[residue]
	if size.payload == 0 {
		// Adding eight rows adds a multiple of every field alignment
		// to each column's end. Only the residue changes the padding.
		// Use eight for residue zero to model a positive length.
		sample := (t.length-1)%viewAlignment + 1
		layout := columnLayout{length: sample, align: 1}
		for _, field := range fields {
			ft := c.resolveField(field.Type)
			if ft.align <= 0 || viewAlignment%ft.align != 0 {
				panic("unsupported column alignment")
			}
			layout.add(ft)
			size.payload += ft.size
		}
		size.padding = roundUp(layout.end, layout.align) - sample*size.payload
		size.align = layout.align
	}
	// Bound the product before multiplying by the requested length.
	if t.length > (maxTypeSize-size.padding)/size.payload {
		c.error(at, "E4012", "type exceeds 16 MiB", "")
		return
	}
	c.setLayout(t, at, t.length*size.payload+size.padding, size.align, depth)
}

type columnSize struct{ payload, padding, align int64 }

type columnLayout struct{ length, end, align int64 }

func (l *columnLayout) add(field *checkedType) (offset, size int64) {
	size = 1
	if l.length != 0 {
		l.align = max(l.align, field.align)
		l.end = roundUp(l.end, field.align)
		size = l.length * field.size
	}
	offset = l.end
	l.end += size
	return offset, size
}

func (c *checker) handle(elem *checkedType) *checkedType {
	if elem == unknown {
		return unknown
	}
	t := c.internComposite(checkedType{kind: handleKind, elem: elem, size: 12, align: 4})
	if c.body != nil {
		c.compositeTypes = append(c.compositeTypes, t)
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
			c.arrayLayout(at, t.length, t.elem, t.columns)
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
		// The field count and individual size limits keep the sum within int64.
		offsets[i] = roundUp(size, ft.align)
		size = offsets[i] + ft.size
		align = max(align, ft.align)
		depth = max(depth, ft.depth+1)
	}
	if valid {
		size = roundUp(size, align)
		c.setLayout(t, record.Name.Position, size, align, depth)
		// A record that exceeds the size or depth limit has no field offsets.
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
		// A rejected layout or a payloadless union has no payload offset.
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
	if c.body != nil {
		c.compositeTypes = append(c.compositeTypes, result)
	}
	return result
}

// Layout notices use the checked sizes and offsets (12.11). Each group
// stays together when merged with the other notices in source order.
func (c *checker) layoutNotices(program *ast.Program) map[lexer.Position][]Notice {
	groups := make(map[lexer.Position][]Notice)
	for _, decl := range program.Decls {
		typ := c.records[decl]
		var name lexer.Token
		var kind string
		var contentsSize int64
		var members []Notice
		switch d := decl.(type) {
		case *ast.Struct:
			name, kind = d.Name, "struct"
			for i, field := range c.fields[d] {
				size := c.resolveField(field.Type).size
				contentsSize += size
				text := fmt.Sprintf("  field %s: offset %d, size %d", field.Name.Text, typ.fieldOffsets[i], size)
				members = append(members, Notice{field.Name.Position, text})
			}
		case *ast.Union:
			name, kind = d.Name, "union"
			var largestPayload int64
			for _, item := range typ.cases {
				text := fmt.Sprintf("  case %s: no payload", item.Name.Text)
				if item.Payload != nil {
					size := c.resolve(item.Payload).size
					largestPayload = max(largestPayload, size)
					text = fmt.Sprintf("  case %s: offset %d, size %d", item.Name.Text, typ.payloadOffset, size)
				}
				members = append(members, Notice{item.Name.Position, text})
			}
			contentsSize = 4 + largestPayload
		case *ast.Binding, *ast.Distinct, *ast.Extern, *ast.Function:
			continue
		default:
			panic("unexpected declaration syntax")
		}
		text := fmt.Sprintf("%s %s: size %d, alignment %d, padding %d",
			kind, name.Text, typ.size, typ.align, typ.size-contentsSize)
		groups[name.Position] = append([]Notice{{name.Position, text}}, members...)
	}
	for t, node := range c.firstColumnTypes() {
		at := node.Position()
		var contentsSize int64
		members := []Notice{{Position: at}}
		layout := columnLayout{length: t.length, align: 1}
		for _, field := range c.fields[t.elem.record] {
			offset, size := layout.add(c.resolveField(field.Type))
			contentsSize += size
			text := fmt.Sprintf("  column %s: offset %d, size %d", field.Name.Text, offset, size)
			members = append(members, Notice{at, text})
		}
		members[0].Text = fmt.Sprintf("soa [%d]%s: size %d, alignment %d, padding %d",
			t.length, t.elem.record.Name.Text, t.size, t.align, t.size-contentsSize)
		groups[at] = members
	}
	return groups
}

// Column array types are interned. Only types named in the source count.
func (c *checker) firstColumnTypes() map[*checkedType]ast.Type {
	first := make(map[*checkedType]ast.Type)
	add := func(types map[ast.Type]*checkedType) {
		for node, t := range types {
			if t.array() && t.columns && (first[t] == nil || earlier(node, first[t])) {
				first[t] = node
			}
		}
	}
	add(c.types)
	for _, body := range c.bodies {
		add(body.types)
	}
	return first
}

func (c *checker) columnLimit() *Diagnostics {
	const maxColumns = 262_144
	first := c.firstColumnTypes()
	total := 0
	for t := range first {
		total += len(c.fields[t.elem.record])
		if total > maxColumns {
			break
		}
	}
	if total <= maxColumns {
		return nil
	}
	type namedColumns struct {
		node  ast.Type
		count int
	}
	types := make([]namedColumns, 0, len(first))
	for t, node := range first {
		types = append(types, namedColumns{node, len(c.fields[t.elem.record])})
	}
	sort.Slice(types, func(i, j int) bool { return earlier(types[i].node, types[j].node) })
	total = 0
	for _, t := range types {
		total += t.count
		if total > maxColumns {
			return &Diagnostics{Diagnostic: lexer.Diagnostic{
				Position: t.node.Position(),
				Code:     "E9001",
				Message:  "column array types exceed 262,144 columns",
			}}
		}
	}
	panic("column count changed")
}
