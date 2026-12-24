package parser

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func stmtStart(kind lexer.Kind) bool {
	return statementParser(kind) != nil
}

func statementParser(kind lexer.Kind) func(*parser) ast.Stmt {
	switch kind {
	case lexer.Identifier:
		return (*parser).exprStmt
	case "let", "var":
		return func(p *parser) ast.Stmt { return p.binding(true) }
	case "if":
		return func(p *parser) ast.Stmt { return p.ifStmt() }
	case "for":
		return func(p *parser) ast.Stmt { return p.forStmt() }
	case "arena":
		return func(p *parser) ast.Stmt { return p.arenaStmt() }
	case "match":
		return (*parser).matchStmt
	case "defer":
		return (*parser).deferStmt
	case "break", "continue", "return":
		return (*parser).jumpStmt
	default:
		return nil
	}
}

type bodyKind uint8

const (
	blockBody bodyKind = iota
	structBody
	unionBody
	matchBody
)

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
	if t.Kind == "?" {
		fail(t, "E2007", "line starts with ?", helpQuestion)
	}
	if binaryPrecedence[t.Kind] != 0 || hasKind(t.Kind, "~", ".") {
		fail(t, "E2007", "statement starts with an operator", helpOperator)
	}
}

func (p *parser) openBody(kind bodyKind) lexer.Token {
	t := p.afterNL()
	if t.Kind == "{" {
		if p.peek().Kind == lexer.NL || p.prev().Line != t.Line {
			fail(t, "E2006", "opening brace must end the header line", helpOpen)
		}
		p.mark(p.next, BodyOpen)
		return p.take()
	}
	if kind == blockBody && stmtStart(t.Kind) {
		fail(t, "E2004", "expected a block", "")
	}
	p.expected("expected {")
	panic("unreachable")
}

func (p *parser) firstInBody(open lexer.Token, kind bodyKind) {
	next := p.peek()
	if next.Line != open.Line || hasKind(next.Kind, "}", lexer.EOF) {
		return
	}
	switch {
	case kind == structBody && next.Kind == ",":
		fail(next, "E2006", "unexpected comma in struct body", helpField)
	case kind != blockBody && hasKind(next.Kind, lexer.Identifier, ","):
		fail(next, "E2006", "body item must start on a new line", "")
	case kind == blockBody && stmtStart(next.Kind):
		fail(next, "E2006", "statement must start on a new line", helpStmt)
	case kind == blockBody && next.Kind == "else":
		fail(next, "E2003", "unexpected else", helpElse)
	case kind == matchBody && next.Kind == "else":
		fail(next, "E2001", "expected a match arm", helpArm)
	default:
		p.expected("expected a new line after {")
	}
}

func (p *parser) endItem(kind bodyKind) {
	if p.accept(lexer.NL) {
		return
	}
	t := p.peek()
	switch {
	case t.Kind == "}":
		fail(t, "E2006", "closing brace must start its line", "")
	case kind == structBody && t.Kind == ",":
		fail(t, "E2006", "unexpected comma after field", helpField)
	case (kind == structBody || kind == unionBody) && hasKind(t.Kind, lexer.Identifier, ","):
		fail(t, "E2006", "body item must start on a new line", "")
	case kind == blockBody && stmtStart(t.Kind) && p.prev().Kind != "?":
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
		fail(next, "E2006", "unexpected token after closing brace", "")
	}
	return close
}

func (p *parser) block(allowElse bool) *ast.Block {
	open := p.openBody(blockBody)
	b := &ast.Block{At: ast.At(open.Position)}
	p.firstInBody(open, blockBody)
	for p.peek().Kind != "}" {
		b.Stmts = append(b.Stmts, p.statement())
		p.endItem(blockBody)
	}
	b.Close = p.closeBody(allowElse).Position
	return b
}

func (p *parser) statement() ast.Stmt {
	p.mark(p.next, Item)
	p.checkLeadingOperator()
	t := p.peek()
	if t.Kind == "else" {
		fail(t, "E2003", "unexpected else", helpElse)
	}
	if parse := statementParser(t.Kind); parse != nil {
		return parse(p)
	}
	return p.exprStmt()
}

func (p *parser) jumpStmt() ast.Stmt {
	t := p.take()
	jump := &ast.Jump{At: ast.At(t.Position), Keyword: t.Kind}
	if next := p.peek().Kind; t.Kind == "return" && (startsExpr(next) || hasKind(next, "if", "match", "move")) {
		jump.Value = p.moveExpression(false, false)
	}
	return jump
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

func (p *parser) matchStmt() ast.Stmt {
	start := p.take()
	m := &ast.Match{At: ast.At(start.Position), Value: p.moveExpression(true, false)}
	open := p.openBody(matchBody)
	p.firstInBody(open, matchBody)
	for p.peek().Kind != "}" {
		p.mark(p.next, Item)
		if p.peek().Kind == "else" {
			fail(p.peek(), "E2001", "expected a match arm", helpArm)
		}
		name := p.expect(lexer.Identifier)
		checkCount(name, len(m.Arms), maxMembers, "arms")
		pattern := ast.Pattern{At: ast.At(name.Position)}
		ref := p.qualify(name, false)
		if p.accept(".") {
			pattern.Union = ref
			pattern.Case = p.expect(lexer.Identifier)
		} else if ref.Qualifier != "" {
			pattern.Union = ref
		} else {
			pattern.Case = name
		}
		if p.accept("(") {
			p.mark(p.next-1, TightBefore)
			p.inside()
			pattern.Binding = p.expect(lexer.Identifier)
			p.expectInside(")")
		}
		m.Arms = append(m.Arms, ast.Arm{Pattern: pattern, Body: p.block(false)})
		p.expect(lexer.NL)
	}
	p.closeBody(false)
	return m
}

func (p *parser) deferStmt() ast.Stmt {
	start := p.take()
	name := p.expect(lexer.Identifier)
	at := p.exprAt(name.Position)
	ref := p.qualify(name, false)
	if !typeName(ref.Text) {
		p.checkMethodSuffix(ref)
	}
	call := p.call(ref, at)
	p.checkMethodSuffix(ast.Reference{})
	return &ast.Defer{At: ast.At(start.Position), Call: call}
}

func (p *parser) checkMethodSuffix(receiver ast.Reference) {
	if p.peek().Kind == "." {
		field := p.tokens[p.next+1]
		if field.Kind == lexer.Identifier && p.tokens[p.next+2].Kind == "(" {
			p.methodSyntax(p.peek(), field, receiver)
		}
	}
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
	p.endItem(blockBody)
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
		case *ast.Literal, *ast.Group, *ast.Unary, *ast.Binary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral,
			*ast.CaseValue, *ast.Propagate:
			return false
		default:
			panic("unexpected assignment target node")
		}
	}
}
