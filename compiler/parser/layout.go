package parser

import "github.com/tkakkie/chidoli/compiler/lexer"

// Layout flags record the grammar's layout decisions by token index.
type Layout uint16

const (
	Declaration Layout = 1 << iota
	Item
	Element
	BodyOpen
	BodyClose
	ListOpen
	ListClose
	Multiline
	TightBefore
	TightAfter
	Omit
	GlobalLet
)

// ParseLayout checks syntax as Parse does and returns the token roles for formatting.
func ParseLayout(tokens []lexer.Token) ([]Layout, *lexer.Diagnostic) {
	layout := make([]Layout, len(tokens))
	if _, diagnostic := parse(tokens, layout, 0, nil); diagnostic != nil {
		return nil, diagnostic
	}
	return layout, nil
}

func (p *parser) mark(index int, role Layout) {
	if p.layout != nil {
		p.layout[index] |= role
	}
}
