// Package parser builds a Chidoli syntax tree from the lexer's token stream.
package parser

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const (
	maxMembers = 65_536
	maxUnary   = 256

	helpResult   = "Write the result type after `->`: `fn f() -> T`."
	helpRange    = "Loop over indices: `for i in 0..a.len {`."
	helpElse     = "Write `} else {` or `} else if c {` on one line."
	helpOpen     = "Put `{` at the end of the previous line."
	helpStmt     = "Put each statement on its own line."
	helpField    = "Put each field on its own line, without `,`."
	helpOperator = "Break the line after the operator, not before it."
	helpList     = "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."
	helpValue    = "A value cannot stand alone. To return it, write `return x`."
	helpIf       = "`if` is a statement. Use `select(c, a, b)`, or assign or return in both branches."
	helpTernary  = "There is no ternary operator. Use `select(c, a, b)` or `if`."
	helpMethod   = "There is no method syntax. Write `f(x, ...)`."
	helpLen      = "`len` is not a function. Write `a.len`."
	helpLetMut   = "Write `var x = ...` or `var x: T` for a variable that changes."
	helpRefArg   = "An argument for a `ref` parameter has no mark. Write `f(x)`."
	helpMode     = "`ref` and `mut` stand before the type of a parameter, and `mut` before an argument."
	helpListType = "Write the type of the elements in square brackets: `List[T]`."
	helpSumType  = "Write the types in square brackets: `Option[T]` or `Result[T, E]`."
	helpArena    = "Write the capacity in bytes: `arena name(65536) {`."
	helpIndex    = "There are no parts of a slice. Pass the whole and two indices: `f(a, 1, 3)`."
)

type parser struct {
	tokens     []lexer.Token
	next       int
	exprCount  int
	indexDepth int
	layout     []Layout
}

type parseFailure struct{ diagnostic *lexer.Diagnostic }

// Parse expects the tokens from a successful lexer.Scan, including EOF.
// Checks run in anchor order. The expression checks that use an earlier
// anchor run as soon as the whole expression or target is known.
func Parse(tokens []lexer.Token) (*ast.Program, *lexer.Diagnostic) {
	return parse(tokens, nil)
}

func parse(tokens []lexer.Token, layout []Layout) (tree *ast.Program, diagnostic *lexer.Diagnostic) {
	defer func() {
		if failure := recover(); failure != nil {
			if f, ok := failure.(parseFailure); ok {
				diagnostic = f.diagnostic
				return
			}
			panic(failure)
		}
	}()
	p := parser{tokens: tokens, layout: layout}
	program := p.program()
	program.ExprCount = p.exprCount
	return program, nil
}

func (p *parser) peek() lexer.Token { return p.tokens[p.next] }
func (p *parser) prev() lexer.Token { return p.tokens[p.next-1] }

func (p *parser) take() lexer.Token {
	t := p.peek()
	p.next++
	return t
}

func (p *parser) accept(kind lexer.Kind) bool {
	if p.peek().Kind != kind {
		return false
	}
	p.take()
	return true
}

func (p *parser) expect(kind lexer.Kind) lexer.Token {
	if p.peek().Kind != kind {
		p.expected("expected " + string(kind))
	}
	return p.take()
}

func fail(at lexer.Token, code, message, help string) {
	panic(parseFailure{&lexer.Diagnostic{Position: at.Position, Code: code, Message: message, Help: help}})
}

func (p *parser) afterNL() lexer.Token {
	if p.peek().Kind == lexer.NL {
		return p.tokens[p.next+1]
	}
	return p.peek()
}

func (p *parser) expected(message string) {
	p.expectedWithHelp(message, "")
}

func misplacedMode(at lexer.Token, help string) {
	fail(at, "E2010", "misplaced "+string(at.Kind), help)
}

func (p *parser) expectedWithHelp(message, help string) {
	at := p.afterNL()
	if hasKind(at.Kind, "ref", "mut") {
		misplacedMode(at, helpMode)
	}
	if at.Kind == ".." && p.indexDepth > 0 {
		help = helpIndex
	}
	fail(at, "E2001", message, help)
}

func (p *parser) inside() {
	if p.peek().Kind == lexer.NL {
		next := p.afterNL()
		rejectUnsupportedToken(next)
		fail(next, "E2007", "line break inside delimiters", helpList)
	}
}

func rejectUnsupportedToken(t lexer.Token) {
	if hasKind(t.Kind, "match", "type", "distinct", "defer", "union", "extern", "?") {
		fail(t, "E2001", "unexpected token "+t.Text, "")
	}
}

func (p *parser) expectInside(kind lexer.Kind) lexer.Token {
	p.inside()
	return p.expect(kind)
}

func (p *parser) program() *ast.Program {
	program := &ast.Program{At: ast.At(p.peek().Position)}
	p.accept(lexer.NL)
	for p.peek().Kind != lexer.EOF {
		p.mark(p.next, Declaration)
		p.checkLeadingOperator()
		switch p.peek().Kind {
		case "fn":
			program.Decls = append(program.Decls, p.function())
		case "struct":
			program.Decls = append(program.Decls, p.structure())
		case "let":
			program.Decls = append(program.Decls, p.binding())
		default:
			p.expected("expected a top-level declaration")
		}
		p.expect(lexer.NL)
	}
	return program
}

func (p *parser) function() *ast.Function {
	fn := &ast.Function{At: ast.At(p.take().Position), Name: p.expect(lexer.Identifier)}
	p.mark(p.next, TightBefore)
	fn.Params = list(p, p.expect("("), ")", "parameters", func() ast.Member { return p.member(true) })
	if p.peek().Kind == ":" {
		fail(p.peek(), "E2001", "expected a result type after -> or a function body", helpResult)
	}
	if p.accept("->") {
		fn.Result = p.parseType(false)
	}
	fn.Body = p.block(false)
	return fn
}

func (p *parser) structure() *ast.Struct {
	s := &ast.Struct{At: ast.At(p.take().Position), Name: p.expect(lexer.Identifier)}
	open := p.openBody(true)
	p.firstInBody(open, true)
	for p.peek().Kind != "}" {
		p.mark(p.next, Item)
		if p.peek().Kind == lexer.Identifier {
			checkCount(p.peek(), len(s.Fields), "fields")
		}
		s.Fields = append(s.Fields, p.member(false))
		p.endItem(true)
	}
	p.closeBody(false)
	return s
}

func (p *parser) member(inside bool) ast.Member {
	if t := p.peek(); inside && hasKind(t.Kind, "ref", "mut") && p.tokens[p.next+1].Kind == lexer.Identifier {
		misplacedMode(t, "Write the mode before the type: `p: "+string(t.Kind)+" T`.")
	}
	name := p.expect(lexer.Identifier)
	if inside {
		p.inside()
	}
	p.expect(":")
	m := ast.Member{At: ast.At(name.Position), Name: name}
	if inside && hasKind(p.peek().Kind, "ref", "mut") {
		m.Mode = p.take()
	}
	m.Type = p.parseType(inside)
	return m
}

func (p *parser) parseType(inside bool) ast.Type {
	// Consecutive array and slice dimensions do not increase bracket depth.
	var root ast.Type
	tail := &root
	for p.peek().Kind == "[" {
		open := p.take()
		if p.accept("]") {
			p.mark(p.next-1, TightAfter)
			slice := &ast.SliceType{At: ast.At(open.Position)}
			*tail = slice
			tail = &slice.Elem
			continue
		}
		dim := &ast.ArrayType{At: ast.At(open.Position), Length: p.delimitedExpr("]")}
		p.mark(p.next-1, TightAfter)
		*tail = dim
		tail = &dim.Elem
	}
	if inside {
		p.inside()
	}
	name := p.expect(lexer.Identifier)
	at := ast.At(name.Position)
	switch name.Text {
	case "Option", "Result":
		next := p.afterNL()
		if next.Kind != "[" {
			fail(next, "E2001", "expected [ after "+name.Text, helpSumType)
		}
		fail(next, "E2001", name.Text+" types are not supported yet", "")
	case "List":
		if inside {
			p.inside()
		}
		if !p.accept("[") {
			p.expectedWithHelp("expected [ after List", helpListType)
		}
		p.mark(p.next-1, TightBefore)
		*tail = &ast.ListType{At: at, Elem: p.parseType(true)}
		p.expectInside("]")
	default:
		*tail = &ast.NamedType{At: at, Name: name}
	}
	return root
}

func (p *parser) binding() *ast.Binding {
	keyword := p.take()
	if keyword.Kind == "let" && p.peek().Kind == "mut" {
		misplacedMode(p.peek(), helpLetMut)
	}
	b := &ast.Binding{At: ast.At(keyword.Position), Keyword: keyword.Kind, Name: p.expect(lexer.Identifier)}
	if p.accept(":") {
		b.Type = p.parseType(false)
	}
	if p.accept("=") {
		b.Value = p.expression(false, false)
	}
	return b
}

func list[T any](p *parser, open lexer.Token, close lexer.Kind, limited string, element func() T) []T {
	openIndex := p.next - 1
	p.mark(openIndex, ListOpen)
	var items []T
	trailingComma := false
	for p.peek().Kind != close {
		p.mark(p.next, Element)
		p.inside()
		next := p.peek()
		if limited != "" && (next.Kind == lexer.Identifier || open.Kind == "[" && startsExpr(next.Kind)) {
			checkCount(next, len(items), limited)
		}
		items = append(items, element())
		trailingComma = p.accept(",")
		if !trailingComma {
			break
		}
	}
	end := p.expectInside(close)
	before := p.tokens[p.next-2]
	if end.Line != open.Line && (!trailingComma || before.Line == end.Line) {
		fail(end, "E2007", "invalid multi-line list layout", helpList)
	}
	p.mark(p.next-1, ListClose)
	if end.Line != open.Line {
		p.mark(openIndex, Multiline)
	} else if trailingComma {
		p.mark(p.next-2, Omit)
	}
	return items
}

func checkCount(at lexer.Token, count int, what string) {
	if count == maxMembers {
		fail(at, "E9001", "more than 65,536 "+what, "")
	}
}
