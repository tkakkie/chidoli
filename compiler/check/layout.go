package check

import (
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxTypeSize = 16 << 20
const maxTypeDepth = 1000

// A pending composite already has a type even though its storage
// dependencies have not been laid out yet.
func (t *checkedType) layoutFailed() bool {
	return t.size == 0 && !t.pending && !t.open && !t.layoutLimited
}

// MaxAlignment is the largest type alignment supported by arenas and pools.
// Every type alignment must divide it for column padding to repeat.
const MaxAlignment = 8

// The C representation of each view and pool has 8-byte alignment (14.3).
const viewAlignment = 8
const sliceSize = 16 // Also the size of str.

var primitives = func() map[string]*checkedType {
	types := make(map[string]*checkedType)
	for name, info := range builtin.Types {
		if !info.Primitive {
			continue
		}
		if name == "bool" {
			types[name] = &checkedType{kind: boolKind, declaredName: name, size: 1, align: 1}
			continue
		}
		bits, err := strconv.Atoi(name[1:])
		if err != nil {
			panic(fmt.Sprintf("invalid primitive type name %q: %v", name, err))
		}
		size := int64(bits / 8)
		kind := integerKind
		if name[0] == 'f' {
			kind = floatKind
		}
		types[name] = &checkedType{kind: kind, declaredName: name, bits: bits, unsigned: name[0] == 'u', size: size, align: size}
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

func (c *checker) registerBodyComposite(t *checkedType) *checkedType {
	if c.locals != nil && len(c.body.fn.TypeParams) == 0 {
		c.compositeTypes = append(c.compositeTypes, t)
	}
	return t
}

func (c *checker) arrayLayout(at lexer.Position, length int64, elem *checkedType, columns bool) *checkedType {
	t := checkedType{kind: arrayKind, elem: elem, length: length, columns: columns}
	if elem.open {
		t.open, t.pending = true, true
		typ := c.internShape(t)
		if c.locals != nil && c.body != nil {
			c.body.noteLayout(typ)
		}
		return typ
	}
	if columns {
		if existing := c.composites[t.key()]; existing != nil && existing.size != 0 {
			return c.registerBodyComposite(existing)
		}
	}
	if length >= 0 {
		if deferred := c.deferElementLayout(at, t); deferred != nil {
			return deferred
		}
	}
	c.sizeArray(&t, at)
	t.pending = t.layoutLimited && t.length >= 0
	if t.layoutError != "" {
		t.length = -1
	}
	return c.registerBodyComposite(c.internComposite(t))
}

func (c *checker) sizeArray(t *checkedType, at lexer.Position) {
	size := c.layout(t.elem)
	t.layoutLimited = t.elem.layoutLimited
	if t.length < 0 || size == 0 {
		return
	}
	depth := t.elem.depth + 1
	switch {
	case t.columns:
		c.layoutColumns(t, at, depth)
	case t.length > maxTypeSize/size:
		c.layoutLimit(t, at, "type exceeds 16 MiB")
	case depth > maxTypeDepth:
		c.layoutLimit(t, at, "type depth exceeds 1,000")
	case t.length == 0:
		t.size, t.align, t.depth = 1, 1, depth
	default:
		t.size, t.align, t.depth = t.length*size, t.elem.align, depth
	}
}

func (c *checker) layoutColumns(t *checkedType, at lexer.Position, depth int) {
	record := t.elem.record
	fields := c.fields[record]
	if t.length == 0 {
		c.setLayout(t, at, int64(len(fields)), 1, depth)
		return
	}
	sizes := c.columnSizes[t.elem]
	if sizes == nil {
		if c.columnSizes == nil {
			c.columnSizes = make(map[*checkedType]*[MaxAlignment]columnSize)
		}
		sizes = new([MaxAlignment]columnSize)
		c.columnSizes[t.elem] = sizes
	}
	residue := t.length % MaxAlignment
	size := &sizes[residue]
	if size.payload == 0 {
		// Adding MaxAlignment rows adds a multiple of every field alignment.
		// Use a positive sample even for residue zero.
		sample := (t.length-1)%MaxAlignment + 1
		layout := columnLayout{length: sample, align: 1}
		for i := range fields {
			ft := c.fieldType(t.elem, i)
			if ft.align <= 0 || MaxAlignment%ft.align != 0 {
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
		c.layoutLimit(t, at, "type exceeds 16 MiB")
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
	return c.registerBodyComposite(t)
}

// Containment order stops at pools and handles. In Handle[[2]Cell]
// inside Cell, the array has an identity now but can only be sized
// after Cell. Revisit such arguments inside out, in resolution order.
func (c *checker) deferElementLayout(at lexer.Position, t checkedType) *checkedType {
	if !c.preparing || t.elem.size != 0 && (t.errType == nil || t.errType.size != 0) ||
		!t.elem.hasIdentity() || t.errType != nil && !t.errType.hasIdentity() {
		return nil
	}
	// In a generic program the shape can itself be a storage dependency
	// of a specialization. Give the layout walk access to it immediately.
	t.pending = len(c.generics) != 0
	deferred := c.internShape(t)
	decl := c.current
	c.afterPrepare = append(c.afterPrepare, func() {
		c.current = decl
		if t.pending {
			c.layout(deferred)
			if deferred.layoutError != "" && t.elem.layoutError == "" && (t.errType == nil || t.errType.layoutError == "") {
				c.error(at, "E4012", deferred.layoutError, "")
			}
			return
		}
		// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind stringKind sliceKind listKind poolKind mapKind handleKind arenaKind unionKind distinctKind resourceKind parameterKind laneKind
		switch t.kind {
		case arrayKind:
			resolved := c.arrayLayout(at, t.length, t.elem, t.columns)
			if resolved.layoutError != "" {
				c.composites[t.key()].layoutError = resolved.layoutError
			}
		case optionKind, resultKind:
			c.tagged(at, t.elem, t.errType)
		default:
			panic("unexpected deferred layout type")
		}
	})
	return deferred
}

func (c *checker) layout(t *checkedType) int64 {
	if t == nil {
		return 0
	}
	if t.open || t.layoutLimited {
		return 0
	}
	if t.pending {
		if t.interned {
			c.layoutSpecialized(t)
		}
		return t.size
	}
	if t.generic != nil {
		return t.size
	}
	switch t.kind {
	case structKind, unionKind:
		if c.preparing && len(c.generics) != 0 && !t.layoutStarted {
			return 0
		}
	case unknownKind, boolKind, integerKind, floatKind, arrayKind, stringKind, sliceKind, listKind, arenaKind, resourceKind, distinctKind, optionKind, resultKind, poolKind, mapKind, handleKind, parameterKind, laneKind:
		return t.size
	default:
		panic("unexpected layout type")
	}
	return c.layoutRecord(t)
}

func (c *checker) layoutRecord(t *checkedType) int64 {
	record := t.record
	if t.layoutStarted {
		return t.size
	}
	t.layoutStarted = true
	// A dependency reached through a specialization can have a different
	// owner from the written type that requested its layout.
	if t.generic == nil && len(c.generics) != 0 {
		owner := ast.Decl(t.record)
		if t.union != nil {
			owner = t.union
		}
		restore := c.current
		c.current = owner
		defer func() {
			c.current = restore
			c.unsizedDeclaration = c.unsizedDeclaration || t.size == 0
		}()
	}
	if t.union != nil {
		if len(t.cases) == 0 {
			return 0
		}
		var layout taggedLayout
		for tag, item := range t.cases {
			if item.Payload != nil {
				payload := c.payloadType(t, tag)
				layout.add(c, payload)
				t.layoutLimited = t.layoutLimited || payload.layoutLimited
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
	for i := range fields {
		ft := c.fieldType(t, i)
		if c.layout(ft) == 0 {
			valid = false
			t.layoutLimited = t.layoutLimited || ft.layoutLimited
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
		c.layoutLimit(t, at, "type exceeds 16 MiB")
	case depth > maxTypeDepth:
		c.layoutLimit(t, at, "type depth exceeds 1,000")
	default:
		t.size, t.align, t.depth = size, align, depth
	}
}

func (c *checker) layoutLimit(t *checkedType, at lexer.Position, message string) {
	t.layoutError = message
	if at.Line != 0 && t.generic == nil {
		c.error(at, "E4012", message, "")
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
	case copyOrdinary, copyForbidden:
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
	if elem.open || errType != nil && errType.open {
		t.open, t.pending = true, true
		typ := c.internShape(t)
		if c.locals != nil && c.body != nil {
			c.body.noteLayout(typ)
		}
		return typ
	}
	if c.lengthLiteral != nil && *c.lengthLiteral {
		return &t
	}
	if deferred := c.deferElementLayout(at, t); deferred != nil {
		return deferred
	}
	var l taggedLayout
	l.add(c, elem)
	if errType != nil {
		l.add(c, errType)
	}
	l.finish(c, &t, at)
	t.layoutLimited = elem.layoutLimited || errType != nil && errType.layoutLimited
	t.pending = t.layoutLimited
	return c.registerBodyComposite(c.internComposite(t))
}

// Layout notices use the checked sizes and offsets (12.11). Each group
// stays together when merged with the other notices in source order.
func (c *checker) layoutNotices(program *ast.Program) map[lexer.Position][]Notice {
	groups := make(map[lexer.Position][]Notice)
	uses := make(map[ast.Decl][]*checkedType)
	for _, t := range c.genericUses {
		uses[t.generic.decl.decl] = append(uses[t.generic.decl.decl], t)
	}
	for _, decl := range program.Decls {
		types := uses[decl]
		if c.generics[decl] == nil {
			types = []*checkedType{c.records[decl]}
		}
		for _, t := range types {
			c.recordNotices(groups, decl, t)
		}
	}
	for _, named := range c.orderedColumns(c.firstColumnTypes()) {
		t, at := named.typ, named.at
		var contentsSize int64
		members := []Notice{{Position: at}}
		layout := columnLayout{length: t.length, align: 1}
		for i, field := range c.fields[t.elem.record] {
			offset, size := layout.add(c.fieldType(t.elem, i))
			contentsSize += size
			text := fmt.Sprintf("  column %s: offset %d, size %d", field.Name.Text, offset, size)
			members = append(members, Notice{at, text})
		}
		members[0].Text = fmt.Sprintf("%s: size %d, alignment %d, padding %d",
			named.spelling, t.size, t.align, t.size-contentsSize)
		groups[at] = append(groups[at], members...)
	}
	return groups
}

func (c *checker) recordNotices(groups map[lexer.Position][]Notice, decl ast.Decl, typ *checkedType) {
	var name lexer.Token
	var kind string
	var contentsSize int64
	var members []Notice
	switch d := decl.(type) {
	case *ast.Struct:
		name, kind = d.Name, "struct"
		for i, field := range c.fields[d] {
			size := c.fieldType(typ, i).size
			contentsSize += size
			text := fmt.Sprintf("  field %s: offset %d, size %d", field.Name.Text, typ.fieldOffsets[i], size)
			members = append(members, Notice{field.Name.Position, text})
		}
	case *ast.Union:
		name, kind = d.Name, "union"
		var largestPayload int64
		for tag, item := range typ.cases {
			text := fmt.Sprintf("  case %s: no payload", item.Name.Text)
			if item.Payload != nil {
				size := c.payloadType(typ, tag).size
				largestPayload = max(largestPayload, size)
				text = fmt.Sprintf("  case %s: offset %d, size %d", item.Name.Text, typ.payloadOffset, size)
			}
			members = append(members, Notice{item.Name.Position, text})
		}
		contentsSize = 4 + largestPayload
	case *ast.Binding, *ast.Resource, *ast.Distinct, *ast.Extern, *ast.Function, *ast.Import:
		return
	default:
		panic("unexpected declaration syntax")
	}
	spelling := name.Text
	if typ.generic != nil {
		spelling = name.Text + typ.generic.spelling[len(typ.generic.decl.spelling):]
	}
	text := fmt.Sprintf("%s %s: size %d, alignment %d, padding %d",
		kind, spelling, typ.size, typ.align, typ.size-contentsSize)
	groups[name.Position] = append(groups[name.Position], Notice{name.Position, text})
	groups[name.Position] = append(groups[name.Position], members...)
}

// Column array types are interned. Include instantiated column types at
// their use's origin, and concrete column arrays at their written "soa".
func (c *checker) firstColumnTypes() map[*checkedType]lexer.Position {
	first := make(map[*checkedType]lexer.Position)
	for typ, at := range c.useColumns {
		first[typ] = at
	}
	add := func(types map[ast.Type]*checkedType) {
		for node, t := range types {
			at := node.Position()
			if t.array() && t.columns && !t.open && (first[t].Line == 0 || at.Before(first[t])) {
				first[t] = at
			}
		}
	}
	add(c.types)
	for _, body := range c.bodies {
		add(body.types)
	}
	return first
}

type namedColumns struct {
	typ      *checkedType
	at       lexer.Position
	spelling string
}

func (c *checker) orderedColumns(first map[*checkedType]lexer.Position) []namedColumns {
	types := make([]namedColumns, 0, len(first))
	for t, at := range first {
		types = append(types, namedColumns{t, at, typeSpelling(t, math.MaxInt)})
	}
	sort.Slice(types, func(i, j int) bool {
		if types[i].at == types[j].at {
			return types[i].spelling < types[j].spelling
		}
		return types[i].at.Before(types[j].at)
	})
	return types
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
	total = 0
	for _, t := range c.orderedColumns(first) {
		total += len(c.fields[t.typ.elem.record])
		if total > maxColumns {
			return &Diagnostics{Diagnostic: lexer.Diagnostic{
				Position: t.at,
				Code:     "E9001",
				Message:  "column array types exceed 262,144 columns",
			}}
		}
	}
	panic("column count changed")
}
