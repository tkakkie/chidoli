package cgen

import "github.com/tkakkie/chidoli/compiler/check"

// cPlace is a lowered location. Access lowering evaluates its indices and
// checks before any of these operations use it.
type cPlace struct {
	kind       check.PlaceKind
	designator string
	sequence   check.Type
	index      string
}

func cLvalue(designator string) cPlace {
	return cPlace{kind: check.OrdinaryPlace, designator: designator}
}

func (p cPlace) lvalue() string {
	switch p.kind {
	case check.OrdinaryPlace:
		return p.designator
	case check.PoolRowsPlace:
		panic("pool rows require an index, length or slice borrow")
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

func (p cPlace) rowsView() (data, length string) {
	if p.kind != check.PoolRowsPlace {
		panic("expected a pool rows place")
	}
	base := p.designator
	return cLvalue(base + ".rows").load(), "(int64_t)" + cLvalue(base+".len").load()
}
