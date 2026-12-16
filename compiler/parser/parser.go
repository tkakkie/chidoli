// Package parser builds a chidoli syntax tree from the lexer's token stream.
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
	helpMethod   = "There is no method syntax. Write `f(x, ...)`."
	helpLen      = "`len` is not a function. Write `a.len`."
)

type parser struct {
	tokens    []lexer.Token
	next      int
	exprCount int
}

type parseFailure struct{ diagnostic *lexer.Diagnostic }

// Parse expects the tokens from a successful lexer.Scan, including EOF.
// Checks run in anchor order. The expression checks that use an earlier
// anchor run as soon as the whole expression or target is known.
func Parse(tokens []lexer.Token) (tree *ast.Program, diagnostic *lexer.Diagnostic) {
	defer func() {
		if failure := recover(); failure != nil {
			if f, ok := failure.(parseFailure); ok {
				diagnostic = f.diagnostic
				return
			}
			panic(failure)
		}
	}()
	p := parser{tokens: tokens}
	program := p.program()
	program.ExprCount = p.exprCount
	return program, nil
}

func (p *parser) tokenAt(index int) lexer.Token {
	t := p.tokens[index]
	// Until the v0.0.2 parser task, reject the new lexer tokens with a
	// regular syntax diagnostic at the token itself.
	if hasKind(t.Kind, lexer.String, "ref", "mut", "arena") {
		fail(t, "E2001", "unexpected "+string(t.Kind)+" token", "")
	}
	return t
}

func (p *parser) peek() lexer.Token { return p.tokenAt(p.next) }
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
		return p.tokenAt(p.next + 1)
	}
	return p.peek()
}

func (p *parser) expected(message string) {
	fail(p.afterNL(), "E2001", message, "")
}

func (p *parser) inside() {
	if p.peek().Kind == lexer.NL {
		fail(p.afterNL(), "E2007", "line break inside delimiters", helpList)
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
	name := p.expect(lexer.Identifier)
	if inside {
		p.inside()
	}
	p.expect(":")
	return ast.Member{At: ast.At(name.Position), Name: name, Type: p.parseType(inside)}
}

func (p *parser) parseType(inside bool) ast.Type {
	// Consecutive array dimensions do not increase the lexer's bracket depth.
	var root ast.Type
	tail := &root
	for p.peek().Kind == "[" {
		open := p.take()
		dim := &ast.ArrayType{At: ast.At(open.Position), Length: p.delimitedExpr("]")}
		*tail = dim
		tail = &dim.Elem
	}
	if inside {
		p.inside()
	}
	name := p.expect(lexer.Identifier)
	*tail = &ast.NamedType{At: ast.At(name.Position), Name: name}
	return root
}

func (p *parser) binding() *ast.Binding {
	keyword := p.take()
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
	var items []T
	trailingComma := false
	for p.peek().Kind != close {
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
	return items
}

func checkCount(at lexer.Token, count int, what string) {
	if count == maxMembers {
		fail(at, "E9001", "more than 65,536 "+what, "")
	}
}
