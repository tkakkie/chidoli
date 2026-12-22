package cgen

import (
	"fmt"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func (g *generator) columnArrayType(t check.Type) string {
	name := fmt.Sprintf("chd_soa_%d", g.arrayCount)
	g.arrayCount++
	count := g.program.FieldCount(t.Elem())
	if t.Length() == 0 {
		fmt.Fprintf(&g.types, "typedef struct { char unused[%d]; } %s;\n", count, name)
	} else {
		fmt.Fprintln(&g.types, "typedef struct {")
		for i := range count {
			field, ft := g.program.Field(t.Elem(), i)
			fmt.Fprintf(&g.types, "%s %s[%d];\n", g.typeNames[ft], user(field), t.Length())
		}
		fmt.Fprintf(&g.types, "} %s;\n", name)
		for i := range count {
			field, _ := g.program.Field(t.Elem(), i)
			fmt.Fprintf(&g.types, "_Static_assert(offsetof(%s, %s) == %d, \"column offset\");\n",
				name, user(field), t.ColumnOffset(i))
		}
	}
	g.assertLayout(name, t.Size(), t.Align())
	return name
}

func (g *generator) columnEntry(p cPlace, field string, ft check.Type, offset string) cPlace {
	if p.sequence.Kind() == check.SliceKind {
		return cLvalue(fmt.Sprintf("((%s *)(void *)(%s.p + %s))[%s]",
			g.cType(ft), p.designator, offset, p.index))
	}
	if p.sequence.Length() == 0 {
		// This element's bounds check always stops.
		return cLvalue(fmt.Sprintf("(*(%s *)0)", g.cType(ft)))
	}
	return cLvalue(fmt.Sprintf("%s.%s[%s]", p.designator, user(field), p.index))
}

func (g *generator) holdColumnBase(at lexer.Position, p cPlace, mode lexer.Kind) cPlace {
	if p.sequence.Kind() == check.ArrayKind && p.sequence.Length() == 0 {
		return p
	}
	ptr := g.temp()
	qualifier := ""
	if mode == "ref" || p.sequence.Kind() == check.SliceKind {
		qualifier = "const "
	}
	g.emit(at, "%s%s *%s = %s;", qualifier, g.cType(p.sequence), ptr, cLvalue(p.designator).address())
	p.designator = "(*" + ptr + ")"
	return p
}

// Walk the slice layout in int64_t, visiting each requested offset before
// advancing it. Access reaches here only after the index was checked.
func (g *generator) sliceOffsets(at lexer.Position, elem check.Type, length string, count int, visit func(int, string)) string {
	offset := g.temp()
	g.emit(at, "int64_t %s = 0;", offset)
	for i := range count {
		_, ft := g.program.Field(elem, i)
		c := g.cType(ft)
		if i != 0 {
			g.emit(at, "%s = chd_align_up(%s, _Alignof(%s));", offset, offset, c)
		}
		visit(i, offset)
		g.emit(at, "%s += %s * (int64_t)sizeof(%s);", offset, length, c)
	}
	return offset
}

func (g *generator) columnMember(at lexer.Position, p cPlace, index int) cPlace {
	elem := p.sequence.Elem()
	field, ft := g.program.Field(elem, index)
	offset := "0"
	if p.sequence.Kind() == check.SliceKind && index != 0 {
		offset = g.sliceOffsets(at, elem, p.designator+".len", index, func(int, string) {})
		g.emit(at, "%s = chd_align_up(%s, _Alignof(%s));", offset, offset, g.cType(ft))
	}
	return g.columnEntry(p, field, ft, offset)
}

func (g *generator) columnEntries(at lexer.Position, p cPlace, visit func(string, cPlace)) {
	elem := p.sequence.Elem()
	count := g.program.FieldCount(elem)
	entry := func(i int, offset string) {
		field, ft := g.program.Field(elem, i)
		visit(fieldName(elem, field), g.columnEntry(p, field, ft, offset))
	}
	if p.sequence.Kind() == check.SliceKind {
		g.sliceOffsets(at, elem, p.designator+".len", count, entry)
	} else {
		for i := range count {
			entry(i, "")
		}
	}
}

func (g *generator) loadColumnElement(at lexer.Position, p cPlace) string {
	p = g.holdColumnBase(at, p, "ref")
	result := g.storage(at, p.sequence.Elem(), "")
	g.readColumnElement(at, p, result)
	return result
}

func (g *generator) swizzleColumns(at lexer.Position, p cPlace, t check.Type, swizzle string) string {
	p = g.holdColumnBase(at, p, "ref")
	result := cLvalue(g.storage(at, t, ""))
	for i := range len(swizzle) {
		out, _ := g.program.Field(t, i)
		component := g.columnMember(at, p, g.program.FieldIndex(p.sequence.Elem(), swizzle[i:i+1]))
		g.emit(at, "%s", result.member(out).store(component.load()))
	}
	return result.load()
}

func (g *generator) readColumnElement(at lexer.Position, p cPlace, result string) {
	g.columnEntries(at, p, func(field string, src cPlace) {
		g.emit(at, "%s", cLvalue(result).member(field).store(src.load()))
	})
}

func (g *generator) storeColumnElement(at lexer.Position, p cPlace, value string) {
	// The caller has already evaluated the whole RHS into a temporary.
	g.columnEntries(at, p, func(field string, dst cPlace) {
		g.emit(at, "%s", dst.store(cLvalue(value).member(field).load()))
	})
}

func (g *generator) fillColumns(at lexer.Position, t check.Type, base, count, value string) {
	i := g.temp()
	p := cPlace{kind: check.ColumnElementPlace, sequence: t, designator: base, index: i}
	g.columnEntries(at, p, func(field string, dst cPlace) {
		g.emit(at, "for (int32_t %s = 0; %s < (int32_t)%s; ++%s) %s",
			i, i, count, i, dst.store(cLvalue(value).member(field).load()))
	})
}

func (g *generator) allocateColumns(at lexer.Position, t check.Type, zero bool, args []string) string {
	a, n := args[0], args[1]
	r := g.viewHeader(at, t, "NULL", n)
	g.guard(n+" < 0", "R0501", at, "negative allocation count")
	g.emit(at, "if (%s != 0) {", n)
	start := g.temp()
	align := "_Alignof(" + g.cType(t.Elem()) + ")"
	g.emit(at, "int64_t %s = chd_align_up(%s->used, %s);", start, a, align)
	g.guard(fmt.Sprintf("%s > %s->cap || %s > %s->cap - %s", start, a, n, a, start),
		"R0503", at, "allocation exceeds arena capacity")
	bytes := g.sliceOffsets(at, t.Elem(), n, g.program.FieldCount(t.Elem()), func(int, string) {})
	g.emit(at, "%s = chd_align_up(%s, %s);", bytes, bytes, align)
	g.guard(fmt.Sprintf("%s > %s->cap - %s", bytes, a, start), "R0503", at, "allocation exceeds arena capacity")
	g.emit(at, "%s.p = %s->base + %s; %s->used = %s + %s;", r, a, start, a, start, bytes)
	if zero {
		g.emit(at, "memset(%s.p, 0, (size_t)%s);", r, bytes)
	} else {
		g.fillColumns(at, t, r, n, args[2])
	}
	g.emit(at, "}")
	return r
}
