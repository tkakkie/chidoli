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
	loopColumn bool   // A column loop function accesses each column by its parameter.
	rowMember  string // Empty for pool rows.
	wrapper    string // The by-value wrapper type of a native C array.
}

func cLvalue(designator string) cPlace {
	return cPlace{kind: check.OrdinaryPlace, designator: designator}
}

func (g *generator) elementPlace(designator string, t check.Type) cPlace {
	return cPlace{kind: check.OrdinaryPlace, designator: designator, wrapper: g.arrayWrapper(t)}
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
	if p.wrapper != "" {
		return p
	}
	return p.member("e")
}

// elementAddress passes a value or a stored element to a typed pointer (14.16).
func (g *generator) elementAddress(t check.Type, p cPlace, readOnly bool) string {
	if !arrayStorage(t) {
		return p.address()
	}
	addr := p.array().address()
	if readOnly {
		return "(const " + g.elementType(t) + " *)" + addr
	}
	return addr
}

func (p cPlace) copyFrom(src cPlace) string {
	if p.wrapper != "" {
		p = cLvalue("(*(" + p.wrapper + " *)" + p.address() + ")")
	}
	if src.wrapper != "" {
		src = cLvalue("(*(const " + src.wrapper + " *)" + src.address() + ")")
	}
	return p.store(src.load())
}

func (g *generator) loadPlace(at lexer.Position, t check.Type, place cPlace) string {
	if place.wrapper == "" {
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
