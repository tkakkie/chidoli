package parser

import (
	"fmt"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const (
	notPrec     = 3
	comparePrec = 4
	unaryPrec   = 11
)

var binaryPrecedence = map[lexer.Kind]int{
	"or": 1, "and": 2,
	"==": comparePrec, "!=": comparePrec, "<": comparePrec, "<=": comparePrec, ">": comparePrec, ">=": comparePrec,
	"|": 5, "^": 6, "&": 7, "<<": 8, ">>": 8,
	"+": 9, "-": 9, "*": 10, "/": 10, "%": 10,
}

func startsExpr(kind lexer.Kind) bool {
	return hasKind(kind, lexer.Identifier, lexer.Integer, lexer.Float, lexer.String, lexer.Byte, "true", "false", "(", "[", "-", "~", "not")
}

func (p *parser) expression(header, inside bool) ast.Expr {
	return p.binary(1, 0, header, inside)
}

func (p *parser) exprAt(pos lexer.Position) ast.ExprAt {
	at := ast.NewExprAt(pos, p.exprCount)
	p.exprCount++
	return at
}

func (p *parser) binary(minPrec, unaryRun int, header, inside bool) ast.Expr {
	left := p.operand(minPrec, unaryRun, header, inside)
	compared := false
	for {
		op := p.peek()
		prec := binaryPrecedence[op.Kind]
		if prec < minPrec {
			return left
		}
		if prec == comparePrec {
			if compared {
				fail(op, "E2005", "comparisons cannot be chained", "")
			}
			compared = true
		}
		p.take()
		right := p.binary(prec+1, 0, header, inside)
		left = &ast.Binary{ExprAt: p.exprAt(left.Position()), Left: left, Right: right, Op: op}
	}
}

func (p *parser) operand(minPrec, unaryRun int, header, inside bool) ast.Expr {
	t := p.peek()
	if hasKind(t.Kind, "-", "~") || t.Kind == "not" && minPrec <= notPrec {
		if unaryRun == maxUnary {
			fail(t, "E9001", "more than 256 consecutive unary operators", "")
		}
		if t.Kind != "not" {
			p.mark(p.next, TightAfter)
		}
		p.take()
		binding := unaryPrec
		if t.Kind == "not" {
			binding = notPrec
		}
		return &ast.Unary{ExprAt: p.exprAt(t.Position), Op: t, Value: p.binary(binding, unaryRun+1, header, inside)}
	}

	e := p.primary(header, inside)
	for hasKind(p.peek().Kind, ".", "[") {
		at := p.exprAt(e.Position())
		switch p.peek().Kind {
		case ".":
			dot := p.take()
			if inside {
				p.inside()
			}
			name := p.expect(lexer.Identifier)
			if p.peek().Kind == "(" {
				base, _ := e.(*ast.Name)
				var receiver ast.Reference
				if base != nil {
					receiver = base.Ref
				}
				p.methodSyntax(dot, name, receiver)
			}
			e = &ast.Field{ExprAt: at, Base: e, Dot: dot.Position, Name: name}
		case "[":
			p.mark(p.next, TightBefore)
			open := p.take()
			p.indexDepth++
			index := p.delimitedExpr("]")
			p.indexDepth--
			if p.peek().Kind == "(" {
				fail(p.peek(), "E2001", "unexpected ( after an index", "A call has no types in brackets; they follow from the arguments.")
			}
			e = &ast.Index{ExprAt: at, Base: e, Open: open.Position, Index: index}
		default:
			panic("unexpected postfix operator")
		}
	}
	if question := p.peek(); question.Kind == "?" {
		p.mark(p.next, TightBefore)
		p.take()
		next := p.peek()
		if hasKind(next.Kind, ".", "[", "?") {
			fail(next, "E2001", "unexpected postfix token after ?", "")
		}
		if startsExpr(next.Kind) && next.Kind != "-" {
			fail(next, "E2001", "unexpected operand after ?", helpTernary)
		}
		e = &ast.Propagate{ExprAt: p.exprAt(e.Position()), Value: e, Question: question.Position}
	}
	return e
}

func (p *parser) primary(header, inside bool) ast.Expr {
	if inside {
		p.inside()
	}
	t := p.peek()
	at := p.exprAt(t.Position)
	switch t.Kind {
	case lexer.Integer, lexer.Float, lexer.String, lexer.Byte, "true", "false":
		return &ast.Literal{ExprAt: at, Token: p.take()}
	case lexer.Identifier:
		p.take()
		name := p.qualify(t, inside)
		if p.peek().Kind == "(" {
			return p.call(name, at)
		}
		if typeName(name.Text) {
			switch p.peek().Kind {
			case ".":
				return p.caseValue(name, at, inside)
			case "{":
				if !header {
					p.mark(p.next, TightBefore)
					fields := list(p, p.take(), "}", 0, p.fieldInit)
					return &ast.StructLiteral{ExprAt: at, Name: name, Fields: fields}
				}
			}
		}
		return &ast.Name{ExprAt: at, Ref: name}
	case "(":
		p.take()
		return &ast.Group{ExprAt: at, Value: p.delimitedExpr(")")}
	case "[":
		elems := list(p, p.take(), "]", maxMembers, func() ast.Expr { return p.expression(false, true) })
		return &ast.ArrayLiteral{ExprAt: at, Elems: elems}
	case "if":
		fail(t, "E2009", "if used as an expression", helpIf)
	case "match":
		fail(t, "E2009", "match used as an expression", helpMatch)
	default:
		p.expected("expected an expression")
	}
	panic("unreachable")
}

func typeName(text string) bool { return text[0] >= 'A' && text[0] <= 'Z' }

func (p *parser) methodSyntax(dot, name lexer.Token, receiver ast.Reference) {
	help := helpMethod
	if name.Text == "len" {
		help = helpLen
	} else if x := receiver.Unqualified(); builtin.Importable(x) && !p.hasImportConflict(x) {
		help += fmt.Sprintf(" To call a function of the file `%s.chi`, write `import %s` at the top of this file.", x, x)
	}
	fail(dot, "E2002", "method syntax", help)
}

// Only a method error needs to scan the entire file for names that would
// conflict with an import suggestion. Fields and cases do not conflict.
func (p *parser) hasImportConflict(name string) bool {
	depth := 0
	signature := false
	for i, token := range p.tokens {
		switch token.Kind {
		case "{", lexer.NL:
			if depth == 0 {
				signature = false
			}
			if token.Kind == "{" {
				depth++
			}
		case "[", "(":
			depth++
		case "}", "]", ")":
			depth = max(0, depth-1)
		case "fn":
			signature = depth == 0
			if signature && p.tokens[i+1].Text == name {
				return true
			}
		case "import", "struct", "union", "type", "let", "var", "arena", "resource":
			if p.tokens[i+1].Text == name {
				return true
			}
		case "for":
			if p.tokens[i+1].Text == name && p.tokens[i+2].Kind == "in" {
				return true
			}
		case lexer.Identifier:
			if token.Text == name && (signature && depth == 1 && p.tokens[i+1].Kind == ":" || p.patternBindingAt(i)) {
				return true
			}
		}
	}
	return false
}

func (p *parser) patternBindingAt(i int) bool {
	if i < 2 || p.tokens[i-1].Kind != "(" || p.tokens[i+1].Kind != ")" || p.tokens[i+2].Kind != "{" {
		return false
	}
	start := i - 2
	for start >= 2 && p.tokens[start-1].Kind == "." {
		start -= 2
	}
	return start != 0 && hasKind(p.tokens[start-1].Kind, lexer.NL, "{")
}

func (p *parser) call(name ast.Reference, at ast.ExprAt) *ast.Call {
	p.mark(p.next, TightBefore)
	args := list(p, p.expect("("), ")", 0, p.argument)
	p.callCount++
	return &ast.Call{ExprAt: at, Callee: name, Args: args, Close: p.tokens[p.next-1].Position}
}

func (p *parser) caseValue(union ast.Reference, at ast.ExprAt, inside bool) *ast.CaseValue {
	p.take() // .
	if inside {
		p.inside()
	}
	c := &ast.CaseValue{ExprAt: at, Union: union, Case: p.expect(lexer.Identifier)}
	if p.peek().Kind == "(" {
		p.mark(p.next, TightBefore)
		open := p.take()
		c.Open = open.Position
		c.Args = list(p, open, ")", 0, func() ast.Expr { return p.expression(false, true) })
	}
	return c
}

func (p *parser) moveExpression(header, inside bool) ast.Expr {
	if p.peek().Kind != "move" {
		return p.expression(header, inside)
	}
	at := p.take().Position
	start := p.peek()
	e := p.expression(header, inside)
	name, ok := e.(*ast.Name)
	if !ok || name.Ref.Text == "None" || name.Ref.Qualifier != "" {
		fail(start, "E5008", "move needs a variable name", "")
	}
	name.Move = at
	return name
}

func (p *parser) argument() ast.Argument {
	var arg ast.Argument
	t := p.peek()
	if t.Kind == "ref" {
		misplacedMode(t, helpRefArg)
	}
	if t.Kind == "mut" {
		arg.Mut = p.take().Position
	}
	start := p.peek()
	if arg.Mut.Line != 0 {
		arg.Value = p.expression(false, true)
	} else {
		arg.Value = p.moveExpression(false, true)
	}
	if arg.Mut.Line != 0 && !isTarget(arg.Value) {
		fail(start, "E5008", "invalid mut argument target", "")
	}
	return arg
}

func (p *parser) delimitedExpr(close lexer.Kind) ast.Expr {
	e := p.expression(false, true)
	p.expectInside(close)
	return e
}

func (p *parser) fieldInit() ast.FieldInit {
	name := p.expect(lexer.Identifier)
	p.expectInside(":")
	return ast.FieldInit{At: ast.At(name.Position), Name: name, Value: p.expression(false, true)}
}
