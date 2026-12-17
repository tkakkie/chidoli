package parser

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func stmtStart(kind lexer.Kind) bool {
	return hasKind(kind, lexer.Identifier, "let", "var", "if", "for", "arena", "break", "continue", "return")
}

func hasKind(kind lexer.Kind, choices ...lexer.Kind) bool {
	for _, choice := range choices {
		if kind == choice {
			return true
		}
	}
	return false
}

func (p *parser) checkLeadingOperator() {
	t := p.peek()
	if binaryPrecedence[t.Kind] != 0 || hasKind(t.Kind, "~", ".") {
		fail(t, "E2007", "statement starts with an operator", helpOperator)
	}
}

func (p *parser) openBody(fields bool) lexer.Token {
	t := p.afterNL()
	if t.Kind == "{" {
		if p.peek().Kind == lexer.NL || p.prev().Line != t.Line {
			fail(t, "E2006", "opening brace must end the header line", helpOpen)
		}
		p.mark(p.next, BodyOpen)
		return p.take()
	}
	if !fields && stmtStart(t.Kind) {
		fail(t, "E2004", "expected a block", "")
	}
	p.expected("expected {")
	panic("unreachable")
}

func (p *parser) firstInBody(open lexer.Token, fields bool) {
	next := p.peek()
	if next.Line != open.Line || hasKind(next.Kind, "}", lexer.EOF) {
		return
	}
	switch {
	case fields && next.Kind == ",":
		fail(next, "E2006", "unexpected comma in struct body", helpField)
	case fields && next.Kind == lexer.Identifier:
		fail(next, "E2006", "field must start on a new line", "")
	case !fields && stmtStart(next.Kind):
		fail(next, "E2006", "statement must start on a new line", helpStmt)
	case !fields && next.Kind == "else":
		fail(next, "E2003", "unexpected else", helpElse)
	default:
		p.expected("expected a new line after {")
	}
}

func (p *parser) endItem(fields bool) {
	if p.accept(lexer.NL) {
		return
	}
	t := p.peek()
	switch {
	case t.Kind == "}":
		fail(t, "E2006", "closing brace must start its line", "")
	case fields && t.Kind == ",":
		fail(t, "E2006", "unexpected comma after field", helpField)
	case fields && t.Kind == lexer.Identifier:
		fail(t, "E2006", "field must start on a new line", "")
	case !fields && stmtStart(t.Kind):
		fail(t, "E2006", "statement must start on a new line", helpStmt)
	default:
		p.expected("expected a statement terminator")
	}
}

func (p *parser) closeBody(allowElse bool) lexer.Token {
	p.mark(p.next, BodyClose)
	close := p.expect("}")
	next := p.peek()
	if next.Line == close.Line && !hasKind(next.Kind, lexer.NL, lexer.EOF) && !(allowElse && next.Kind == "else") {
		rejectUnsupportedToken(next)
		fail(next, "E2006", "unexpected token after closing brace", "")
	}
	return close
}

func (p *parser) block(allowElse bool) *ast.Block {
	open := p.openBody(false)
	b := &ast.Block{At: ast.At(open.Position)}
	p.firstInBody(open, false)
	for p.peek().Kind != "}" {
		b.Stmts = append(b.Stmts, p.statement())
		p.endItem(false)
	}
	b.Close = p.closeBody(allowElse).Position
	return b
}

func (p *parser) statement() ast.Stmt {
	p.mark(p.next, Item)
	p.checkLeadingOperator()
	t := p.peek()
	at := ast.At(t.Position)
	switch t.Kind {
	case "let", "var":
		return p.binding()
	case "if":
		return p.ifStmt()
	case "for":
		return p.forStmt()
	case "arena":
		return p.arenaStmt()
	case "break", "continue", "return":
		p.take()
		jump := &ast.Jump{At: at, Keyword: t.Kind}
		if t.Kind == "return" && (startsExpr(p.peek().Kind) || p.peek().Kind == "if") {
			jump.Value = p.expression(false, false)
		}
		return jump
	case "else":
		fail(t, "E2003", "unexpected else", helpElse)
	default:
		return p.exprStmt()
	}
	panic("unreachable")
}

func (p *parser) ifStmt() *ast.If {
	// Else-if chains can be long without increasing bracket nesting.
	var root *ast.If
	tail := &root
	for {
		p.mark(p.next, Item)
		at := ast.At(p.expect("if").Position)
		branch := &ast.If{At: at, Cond: p.expression(true, false), Then: p.block(true)}
		*tail = branch
		if p.peek().Kind != "else" {
			return root
		}
		otherwise := p.take()
		next := p.peek()
		if hasKind(next.Kind, "{", "if") && next.Line != otherwise.Line {
			fail(next, "E2003", "else and its body must start on the same line", helpElse)
		}
		if next.Kind != "if" {
			branch.Else = p.block(false)
			return root
		}
		tail = &branch.ElseIf
	}
}

func (p *parser) forStmt() *ast.For {
	f := &ast.For{At: ast.At(p.take().Position)}
	t := p.peek()
	switch {
	case t.Kind == "{":
	case t.Kind == lexer.Identifier && p.tokens[p.next+1].Kind == "in":
		f.Counter = p.take()
		p.take() // in
		f.Start = p.expression(true, false)
		if !p.accept("..") {
			p.expectedWithHelp("expected .. in the range loop", helpRange)
		}
		f.End = p.expression(true, false)
	case stmtStart(t.Kind) && t.Kind != lexer.Identifier:
		fail(t, "E2004", "expected a loop header or block", "")
	default:
		f.Cond = p.expression(true, false)
	}
	f.Body = p.block(false)
	return f
}

func (p *parser) arenaStmt() *ast.Arena {
	a := &ast.Arena{At: ast.At(p.take().Position), Name: p.expect(lexer.Identifier)}
	if p.afterNL().Kind == "{" {
		p.expectedWithHelp("expected an arena capacity", helpArena)
	}
	p.mark(p.next, TightBefore)
	p.expect("(")
	a.Capacity = p.delimitedExpr(")")
	a.Body = p.block(false)
	return a
}

func (p *parser) exprStmt() ast.Stmt {
	start := p.peek()
	e := p.expression(false, false)
	if assignmentOps[p.peek().Kind] {
		if !isTarget(e) {
			fail(start, "E5008", "invalid assignment target", "")
		}
		return &ast.Assign{At: ast.At(start.Position), Target: e, Op: p.take(), Value: p.expression(false, false)}
	}
	if call, ok := e.(*ast.Call); ok {
		return &ast.CallStmt{At: ast.At(start.Position), Call: call}
	}
	if hasKind(p.peek().Kind, lexer.NL, lexer.EOF) {
		fail(start, "E2008", "expression used as a statement", helpValue)
	}
	p.endItem(false)
	panic("unreachable")
}

var assignmentOps = map[lexer.Kind]bool{
	"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true,
	"&=": true, "|=": true, "^=": true, "<<=": true, ">>=": true,
}

func isTarget(e ast.Expr) bool {
	for {
		switch n := e.(type) {
		case *ast.Name:
			return true
		case *ast.Field:
			e = n.Base
		case *ast.Index:
			e = n.Base
		case *ast.Literal, *ast.Group, *ast.Unary, *ast.Binary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral:
			return false
		default:
			panic("unexpected assignment target node")
		}
	}
}
