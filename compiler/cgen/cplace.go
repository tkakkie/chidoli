package cgen

import (
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// cPlace is a lowered location. Access lowering evaluates its indices and
// checks before any of these operations use it.
type cPlace struct {
	kind       check.PlaceKind
	designator string
	sequence   check.Type
	index      string
	rowMember  string // Empty for pool rows.
	rowCast    string // Array wrapper type, when rows are C arrays.
	native     bool   // A C array, as opposed to its by-value wrapper.
}

func cLvalue(designator string) cPlace {
	return cPlace{kind: check.OrdinaryPlace, designator: designator}
}

func (g *generator) elementPlace(designator string, t check.Type) cPlace {
	p := cLvalue(designator)
	p.native = g.nativeArray(t)
	return p
}

func (p cPlace) lvalue() string {
	switch p.kind {
	case check.OrdinaryPlace:
		return p.designator
	case check.RowsPlace:
		panic("rows require an index, length or slice borrow")
	case check.ColumnElementPlace:
		panic("a column element has no whole designator")
	default:
		panic("unexpected C place kind")
	}
}

func (p cPlace) load() string              { return p.lvalue() }
func (p cPlace) store(value string) string { return p.lvalue() + " = " + value + ";" }
func (p cPlace) address() string           { return "&" + p.lvalue() }

func (p cPlace) member(name string) cPlace {
	return cLvalue(p.lvalue() + "." + name)
}

func (p cPlace) array() cPlace {
	if p.native {
		return p
	}
	return p.member("e")
}

func (p cPlace) copyFrom(src cPlace) string {
	if p.native || src.native {
		to, from := p.array(), src.array()
		return "__builtin_memmove(" + to.address() + ", " + from.address() + ", sizeof " + to.lvalue() + ");"
	}
	return p.store(src.load())
}

func (g *generator) loadPlace(at lexer.Position, t check.Type, place cPlace) string {
	if !place.native {
		return g.storage(at, t, place.load())
	}
	value := g.storage(at, t, "")
	g.emit(at, "%s", cLvalue(value).copyFrom(place))
	return value
}

func (p cPlace) rowsView() (data, length string) {
	if p.kind != check.RowsPlace {
		panic("expected a rows place")
	}
	member := p.rowMember
	length = p.designator + ".len"
	if member == "" {
		member = "rows"
		length = "(int64_t)" + length
	}
	data = p.designator + "." + member
	return data, length
}
