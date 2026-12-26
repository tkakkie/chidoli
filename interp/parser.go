package interp

import "fmt"

type interpErr struct{ err error }

func failf(format string, args ...any) {
	panic(interpErr{err: fmt.Errorf(format, args...)})
}

type parser struct {
	tokens      []Token
	pos         int
	noStructLit bool
	imports     map[string]bool
}

func Parse(tokens []Token) (prog *Program, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ie, ok := r.(interpErr); ok {
				err = ie.err
				return
			}
			panic(r)
		}
	}()
	p := &parser{tokens: tokens}
	return p.parseProgram(), nil
}

func (p *parser) peek() Token {
	if p.pos >= len(p.tokens) {
		return p.tokens[len(p.tokens)-1]
	}
	return p.tokens[p.pos]
}

func (p *parser) peekAt(offset int) Token {
	idx := p.pos + offset
	if idx >= len(p.tokens) {
		return p.tokens[len(p.tokens)-1]
	}
	return p.tokens[idx]
}

func (p *parser) next() Token {
	tok := p.peek()
	if p.pos < len(p.tokens)-1 {
		p.pos++
	}
	return tok
}

func (p *parser) expect(kind TokenKind) Token {
	tok := p.peek()
	if tok.Kind != kind {
		failf("syntax error at %d:%d: unexpected token %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
	}
	return p.next()
}

func (p *parser) skipNL() {
	for p.peek().Kind == TokNL {
		p.next()
	}
}

func (p *parser) parseProgram() *Program {
	prog := &Program{}
	p.skipNL()
	for p.peek().Kind == TokImport {
		impTok := p.next()
		nameTok := p.expect(TokIdent)
		if nameTok.Pos.Line != impTok.Pos.Line {
			failf("E2006: import name must be on the same line at %d:%d", nameTok.Pos.Line, nameTok.Pos.Col)
		}
		prog.Imports = append(prog.Imports, ImportDecl{Name: nameTok.Text, Pos: nameTok.Pos})
		if p.imports == nil {
			p.imports = make(map[string]bool)
		}
		p.imports[nameTok.Text] = true
		if p.peek().Kind == TokNL {
			p.skipNL()
		} else if p.peek().Kind != TokEOF {
			tok := p.peek()
			failf("syntax error at %d:%d: expected newline, got %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
	}
	for p.peek().Kind != TokEOF {
		hasNoalloc := false
		if p.peek().Kind == TokAtNoalloc {
			markTok := p.next()
			if p.peek().Kind != TokNL {
				tok := p.peek()
				failf("syntax error at %d:%d: expected newline after %q, got %q", tok.Pos.Line, tok.Pos.Col, markTok.Text, tok.Text)
			}
			p.skipNL()
			hasNoalloc = true
		}
		if p.peek().Kind == TokPub {
			p.next()
		}
		if hasNoalloc && p.peek().Kind != TokFn && p.peek().Kind != TokExtern {
			tok := p.peek()
			failf("syntax error at %d:%d: @noalloc only allowed before fn or extern, got %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
		switch p.peek().Kind {
		case TokFn:
			prog.Funcs = append(prog.Funcs, p.parseFnDecl())
		case TokStruct:
			prog.Structs = append(prog.Structs, p.parseStructDecl())
		case TokUnion:
			prog.Unions = append(prog.Unions, p.parseUnionDecl())
		case TokType:
			prog.Distincts = append(prog.Distincts, p.parseDistinctDecl())
		case TokExtern:
			prog.Externs = append(prog.Externs, p.parseExternDecl())
		case TokLet:
			gl := p.parseLetDecl(false)
			gl.IsGlobal = true
			prog.Globals = append(prog.Globals, gl)
		case TokIdent:
			if p.peek().Text == "resource" {
				prog.Resources = append(prog.Resources, p.parseResourceDecl())
			} else {
				tok := p.peek()
				failf("syntax error at %d:%d: unexpected top-level token %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
			}
		default:
			tok := p.peek()
			failf("syntax error at %d:%d: unexpected top-level token %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
		if p.peek().Kind == TokNL {
			p.skipNL()
		} else if p.peek().Kind != TokEOF {
			tok := p.peek()
			failf("syntax error at %d:%d: expected newline, got %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
	}
	return prog
}

func (p *parser) parseTypeParams() []string {
	if p.peek().Kind != TokLBracket {
		return nil
	}
	p.next()
	var params []string
	params = append(params, p.expect(TokIdent).Text)
	for p.peek().Kind == TokComma {
		p.next()
		params = append(params, p.expect(TokIdent).Text)
	}
	p.expect(TokRBracket)
	return params
}

func (p *parser) countNonNLTokens(start, end int) int {
	n := 0
	for i := start; i < end; i++ {
		if p.tokens[i].Kind != TokNL {
			n++
		}
	}
	return n
}

func (p *parser) parseFnDecl() *FnDecl {
	start := p.pos
	p.expect(TokFn)
	nameTok := p.expect(TokIdent)
	typeParams := p.parseTypeParams()
	params := p.parseParams()
	var retType TypeExpr
	if p.peek().Kind == TokArrow {
		p.next()
		retType = p.parseType()
	}
	body := p.parseBlock()
	var tokCount int
	if len(typeParams) > 0 {
		tokCount = p.countNonNLTokens(start, p.pos)
	}
	return &FnDecl{Name: nameTok.Text, Pos: nameTok.Pos, TypeParams: typeParams, TokenCount: tokCount, Params: params, RetType: retType, Body: body}
}

func (p *parser) parseParams() []Param {
	p.expect(TokLParen)
	var params []Param
	for p.peek().Kind != TokRParen {
		pName := p.expect(TokIdent)
		p.expect(TokColon)
		mode := ModeNone
		if p.peek().Kind == TokRef {
			p.next()
			mode = ModeRef
		} else if p.peek().Kind == TokMut {
			p.next()
			mode = ModeMut
		} else if p.peek().Kind == TokIdent && p.peek().Text == "move" {
			p.next()
			p.skipNL()
			mode = ModeMove
		}
		params = append(params, Param{Name: pName.Text, Pos: pName.Pos, Mode: mode, Type: p.parseType()})
		if p.peek().Kind != TokComma {
			break
		}
		p.next()
	}
	p.expect(TokRParen)
	return params
}

func (p *parser) parseExternDecl() *ExternDecl {
	p.expect(TokExtern)
	cName := p.expect(TokString)
	p.expect(TokFn)
	nameTok := p.expect(TokIdent)
	params := p.parseParams()
	var retType TypeExpr
	if p.peek().Kind == TokArrow {
		p.next()
		retType = p.parseType()
	}
	return &ExternDecl{CName: cName.Text, Name: nameTok.Text, Pos: nameTok.Pos, Params: params, RetType: retType}
}

func (p *parser) parseUnionDecl() *UnionDecl {
	start := p.pos
	p.expect(TokUnion)
	nameTok := p.expect(TokIdent)
	typeParams := p.parseTypeParams()
	p.expect(TokLBrace)
	p.skipNL()
	var cases []CaseDecl
	for p.peek().Kind != TokRBrace {
		cName := p.expect(TokIdent)
		var payload TypeExpr
		if p.peek().Kind == TokLParen {
			p.next()
			payload = p.parseType()
			p.expect(TokRParen)
		}
		cases = append(cases, CaseDecl{Name: cName.Text, Pos: cName.Pos, Payload: payload})
		if p.peek().Kind == TokNL {
			p.skipNL()
		} else if p.peek().Kind != TokRBrace {
			tok := p.peek()
			failf("syntax error at %d:%d: expected newline after case, got %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
	}
	p.expect(TokRBrace)
	var tokCount int
	if len(typeParams) > 0 {
		tokCount = p.countNonNLTokens(start, p.pos)
	}
	return &UnionDecl{Name: nameTok.Text, Pos: nameTok.Pos, TypeParams: typeParams, TokenCount: tokCount, Cases: cases}
}

func (p *parser) parseDistinctDecl() *DistinctDecl {
	p.expect(TokType)
	nameTok := p.expect(TokIdent)
	p.expect(TokEq)
	p.expect(TokDistinct)
	return &DistinctDecl{Name: nameTok.Text, Pos: nameTok.Pos, Base: p.parseType()}
}

func (p *parser) parseResourceDecl() *ResourceDecl {
	p.next() // resource
	p.skipNL()
	nameTok := p.expect(TokIdent)
	return &ResourceDecl{Name: nameTok.Text, Pos: nameTok.Pos}
}

func (p *parser) parseStructDecl() *StructDecl {
	start := p.pos
	p.expect(TokStruct)
	nameTok := p.expect(TokIdent)
	typeParams := p.parseTypeParams()
	p.expect(TokLBrace)
	p.skipNL()
	var fields []FieldDecl
	for p.peek().Kind != TokRBrace {
		fName := p.expect(TokIdent)
		p.expect(TokColon)
		fields = append(fields, FieldDecl{Name: fName.Text, Pos: fName.Pos, Type: p.parseType()})
		if p.peek().Kind == TokNL {
			p.skipNL()
		} else if p.peek().Kind != TokRBrace {
			tok := p.peek()
			failf("syntax error at %d:%d: expected newline after field, got %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
	}
	p.expect(TokRBrace)
	var tokCount int
	if len(typeParams) > 0 {
		tokCount = p.countNonNLTokens(start, p.pos)
	}
	return &StructDecl{Name: nameTok.Text, Pos: nameTok.Pos, TypeParams: typeParams, TokenCount: tokCount, Fields: fields}
}

func (p *parser) parseType() TypeExpr {
	if isSoa := p.peek().Kind == TokSoa; isSoa || p.peek().Kind == TokLBracket {
		start := p.peek().Pos
		if isSoa {
			p.next()
		}
		lbr := p.expect(TokLBracket)
		var lenExpr Expr
		if p.peek().Kind != TokRBracket {
			lenExpr = p.parseExprAllowStructLit()
		}
		p.expect(TokRBracket)
		elem := p.parseType()
		switch {
		case isSoa && lenExpr == nil:
			return &SoaSliceTypeExpr{Elem: elem, Pos: start}
		case isSoa:
			return &SoaArrayTypeExpr{Len: lenExpr, Elem: elem, Pos: lbr.Pos}
		case lenExpr == nil:
			return &SliceTypeExpr{Elem: elem, Pos: lbr.Pos}
		default:
			return &ArrayTypeExpr{Len: lenExpr, Elem: elem, Pos: lbr.Pos}
		}
	}
	tok := p.expect(TokIdent)
	if p.imports[tok.Text] && p.peek().Kind == TokDot {
		p.next()
		nameTok := p.expect(TokIdent)
		var typeArgs []TypeExpr
		if p.peek().Kind == TokLBracket {
			p.next()
			typeArgs = append(typeArgs, p.parseType())
			for p.peek().Kind == TokComma {
				p.next()
				typeArgs = append(typeArgs, p.parseType())
			}
			p.expect(TokRBracket)
		}
		return &NamedTypeExpr{Module: tok.Text, Name: nameTok.Text, TypeArgs: typeArgs, Pos: nameTok.Pos}
	}
	switch tok.Text {
	case "List", "Option", "Pool", "Handle":
		p.expect(TokLBracket)
		elem := p.parseType()
		p.expect(TokRBracket)
		switch tok.Text {
		case "List":
			return &ListTypeExpr{Elem: elem, Pos: tok.Pos}
		case "Option":
			return &OptionTypeExpr{Elem: elem, Pos: tok.Pos}
		case "Pool":
			return &PoolTypeExpr{Elem: elem, Pos: tok.Pos}
		default:
			return &HandleTypeExpr{Elem: elem, Pos: tok.Pos}
		}
	case "Result":
		p.expect(TokLBracket)
		ok := p.parseType()
		p.expect(TokComma)
		err := p.parseType()
		p.expect(TokRBracket)
		return &ResultTypeExpr{Ok: ok, Err: err, Pos: tok.Pos}
	case "Map":
		if p.peek().Kind == TokLBracket {
			p.next()
			key := p.parseType()
			p.expect(TokComma)
			val := p.parseType()
			p.expect(TokRBracket)
			return &MapTypeExpr{Key: key, Val: val, Pos: tok.Pos}
		}
	}
	var typeArgs []TypeExpr
	if p.peek().Kind == TokLBracket {
		p.next()
		typeArgs = append(typeArgs, p.parseType())
		for p.peek().Kind == TokComma {
			p.next()
			typeArgs = append(typeArgs, p.parseType())
		}
		p.expect(TokRBracket)
	}
	return &NamedTypeExpr{Name: tok.Text, TypeArgs: typeArgs, Pos: tok.Pos}
}

func (p *parser) parseBlock() *Block {
	p.expect(TokLBrace)
	p.skipNL()
	var stmts []Stmt
	for p.peek().Kind != TokRBrace {
		stmts = append(stmts, p.parseStmt())
		if p.peek().Kind == TokNL {
			p.skipNL()
		} else if p.peek().Kind != TokRBrace {
			tok := p.peek()
			failf("syntax error at %d:%d: expected newline after statement, got %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
	}
	p.expect(TokRBrace)
	return &Block{Stmts: stmts}
}

func (p *parser) parseStmt() Stmt {
	switch p.peek().Kind {
	case TokLet:
		return p.parseLetDecl(false)
	case TokVar:
		return p.parseLetDecl(true)
	case TokIf:
		return p.parseIfStmt()
	case TokFor:
		return p.parseForStmt()
	case TokArena:
		return p.parseArenaStmt()
	case TokMatch:
		return p.parseMatchStmt()
	case TokDefer:
		kw := p.next()
		call, ok := p.parseExpr().(*CallExpr)
		if !ok {
			failf("syntax error at %d:%d: defer needs a call", kw.Pos.Line, kw.Pos.Col)
		}
		return &DeferStmt{Pos: kw.Pos, Call: call}
	case TokBreak:
		return &BreakStmt{Pos: p.next().Pos}
	case TokContinue:
		return &ContinueStmt{Pos: p.next().Pos}
	case TokReturn:
		tok := p.next()
		var val Expr
		if p.peek().Kind != TokNL && p.peek().Kind != TokRBrace && p.peek().Kind != TokEOF {
			val = p.parseExpr()
		}
		return &ReturnStmt{Pos: tok.Pos, Value: val}
	default:
		lhs := p.parseExpr()
		if isAssignOp(p.peek().Kind) {
			opTok := p.next()
			return &AssignStmt{Target: lhs, Op: opTok.Kind, OpPos: opTok.Pos, Value: p.parseExpr()}
		}
		if call, ok := lhs.(*CallExpr); ok {
			return &CallStmt{Call: call}
		}
		tok := p.peek()
		failf("syntax error at %d:%d: invalid statement", tok.Pos.Line, tok.Pos.Col)
		return nil
	}
}

func (p *parser) parseLetDecl(isVar bool) *LetDecl {
	p.next()
	nameTok := p.expect(TokIdent)
	var typ TypeExpr
	if p.peek().Kind == TokColon {
		p.next()
		typ = p.parseType()
	}
	var initExpr Expr
	if p.peek().Kind == TokEq {
		p.next()
		initExpr = p.parseExpr()
	}
	return &LetDecl{Name: nameTok.Text, Pos: nameTok.Pos, IsVar: isVar, Type: typ, Init: initExpr}
}

func (p *parser) parseExprNoStructLit() Expr {
	saved := p.noStructLit
	p.noStructLit = true
	e := p.parseExpr()
	p.noStructLit = saved
	return e
}

func (p *parser) parseExprAllowStructLit() Expr {
	saved := p.noStructLit
	p.noStructLit = false
	e := p.parseExpr()
	p.noStructLit = saved
	return e
}

func (p *parser) parseIfStmt() *IfStmt {
	p.expect(TokIf)
	root := &IfStmt{
		Cond: p.parseExprNoStructLit(),
		Then: p.parseBlock(),
	}
	cur := root
	for p.peek().Kind == TokElse {
		p.next()
		if p.peek().Kind == TokIf {
			p.next()
			next := &IfStmt{
				Cond: p.parseExprNoStructLit(),
				Then: p.parseBlock(),
			}
			cur.Else = next
			cur = next
			continue
		}
		cur.Else = p.parseBlock()
		break
	}
	return root
}

func (p *parser) parseForStmt() Stmt {
	p.expect(TokFor)
	if p.peek().Kind == TokLBrace {
		return &ForCondStmt{Body: p.parseBlock()}
	}
	if p.peek().Kind == TokIdent && p.peekAt(1).Kind == TokIn {
		varTok := p.next()
		p.next() // in
		start := p.parseExprNoStructLit()
		p.expect(TokDotDot)
		end := p.parseExprNoStructLit()
		return &ForRangeStmt{VarName: varTok.Text, VarPos: varTok.Pos, Start: start, End: end, Body: p.parseBlock()}
	}
	cond := p.parseExprNoStructLit()
	return &ForCondStmt{Cond: cond, Body: p.parseBlock()}
}

func (p *parser) parseArenaStmt() *ArenaStmt {
	arenaTok := p.expect(TokArena)
	nameTok := p.expect(TokIdent)
	p.expect(TokLParen)
	capExpr := p.parseExprAllowStructLit()
	p.expect(TokRParen)
	return &ArenaStmt{Name: nameTok.Text, Pos: arenaTok.Pos, Capacity: capExpr, Body: p.parseBlock()}
}

// parseMatchStmt reads `match e {` and its arms (3.18): each a pattern
// `[Union.]Case[(name)]` and a block, on its own line.
func (p *parser) parseMatchStmt() *MatchStmt {
	kw := p.expect(TokMatch)
	subject := p.parseExprNoStructLit()
	p.expect(TokLBrace)
	p.skipNL()
	var arms []*MatchArm
	for p.peek().Kind != TokRBrace {
		first := p.expect(TokIdent)
		var arm *MatchArm
		if p.imports[first.Text] && p.peek().Kind == TokDot {
			p.next()
			u := p.expect(TokIdent)
			arm = &MatchArm{Module: first.Text, Union: u.Text, Case: u.Text, CasePos: u.Pos, Slot: -1}
			if p.peek().Kind == TokDot {
				p.next()
				c := p.expect(TokIdent)
				arm.Case, arm.CasePos = c.Text, c.Pos
			}
		} else {
			arm = &MatchArm{Case: first.Text, CasePos: first.Pos, Slot: -1}
			if p.peek().Kind == TokDot {
				p.next()
				c := p.expect(TokIdent)
				arm.Union, arm.Case = first.Text, c.Text
			}
		}
		if p.peek().Kind == TokLParen {
			p.next()
			b := p.expect(TokIdent)
			arm.Binding, arm.BindingPos = b.Text, b.Pos
			p.expect(TokRParen)
		}
		arm.Body = p.parseBlock()
		arms = append(arms, arm)
		if p.peek().Kind == TokNL {
			p.skipNL()
		} else if p.peek().Kind != TokRBrace {
			tok := p.peek()
			failf("syntax error at %d:%d: expected newline after arm, got %q", tok.Pos.Line, tok.Pos.Col, tok.Text)
		}
	}
	p.expect(TokRBrace)
	return &MatchStmt{Pos: kw.Pos, Subject: subject, Arms: arms}
}

func isAssignOp(k TokenKind) bool {
	switch k {
	case TokEq, TokPlusEq, TokMinusEq, TokStarEq, TokSlashEq, TokPercentEq,
		TokAmpEq, TokPipeEq, TokCaretEq, TokShlEq, TokShrEq:
		return true
	case TokEOF, TokNL, TokIdent, TokInt, TokFloat, TokString, TokByte,
		TokFn, TokStruct, TokLet, TokVar, TokIf, TokElse, TokFor, TokIn, TokBreak, TokContinue, TokReturn,
		TokAnd, TokOr, TokNot, TokTrue, TokFalse, TokRef, TokMut, TokArena,
		TokMatch, TokType, TokDistinct, TokDefer, TokUnion, TokExtern, TokSoa, TokImport, TokPub, TokAtNoalloc,
		TokPlus, TokMinus, TokStar, TokSlash, TokPercent, TokAmp, TokPipe, TokCaret, TokTilde, TokShl, TokShr,
		TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq,
		TokLParen, TokRParen, TokLBracket, TokRBracket, TokLBrace, TokRBrace, TokComma, TokColon, TokDot, TokDotDot, TokArrow,
		TokQuestion:
		return false
	default:
		panic(fmt.Sprintf("unexpected token kind: %d", k))
	}
}

func (p *parser) parseBinLeft(sub func() Expr, ops ...TokenKind) Expr {
	left := sub()
	for {
		matched := false
		for _, op := range ops {
			if p.peek().Kind == op {
				matched = true
				break
			}
		}
		if !matched {
			return left
		}
		opTok := p.next()
		left = &BinaryExpr{Op: opTok.Kind, OpPos: opTok.Pos, Left: left, Right: sub()}
	}
}

func (p *parser) parseExpr() Expr  { return p.parseBinLeft(p.parseAnd, TokOr) }
func (p *parser) parseAnd() Expr   { return p.parseBinLeft(p.parseNot, TokAnd) }
func (p *parser) parseBor() Expr   { return p.parseBinLeft(p.parseBxor, TokPipe) }
func (p *parser) parseBxor() Expr  { return p.parseBinLeft(p.parseBand, TokCaret) }
func (p *parser) parseBand() Expr  { return p.parseBinLeft(p.parseShift, TokAmp) }
func (p *parser) parseShift() Expr { return p.parseBinLeft(p.parseAdd, TokShl, TokShr) }
func (p *parser) parseAdd() Expr   { return p.parseBinLeft(p.parseMul, TokPlus, TokMinus) }
func (p *parser) parseMul() Expr   { return p.parseBinLeft(p.parseUnary, TokStar, TokSlash, TokPercent) }

func wrapUnary(ops []Token, e Expr) Expr {
	for i := len(ops) - 1; i >= 0; i-- {
		e = &UnaryExpr{Op: ops[i].Kind, OpPos: ops[i].Pos, Operand: e}
	}
	return e
}

func (p *parser) parseNot() Expr {
	var ops []Token
	for p.peek().Kind == TokNot {
		ops = append(ops, p.next())
	}
	return wrapUnary(ops, p.parseCmp())
}

func (p *parser) parseCmp() Expr {
	left := p.parseBor()
	switch p.peek().Kind {
	case TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq:
		op := p.next()
		return &BinaryExpr{Op: op.Kind, OpPos: op.Pos, Left: left, Right: p.parseBor()}
	}
	return left
}

func (p *parser) parseUnary() Expr {
	var ops []Token
	for p.peek().Kind == TokMinus || p.peek().Kind == TokTilde {
		op := p.next()
		// Fold unary '-' directly on a numeric literal token (6.3, 11.3).
		if op.Kind == TokMinus {
			if p.peek().Kind == TokInt {
				return wrapUnary(ops, &IntLitExpr{Text: p.next().Text, Neg: true, Pos: op.Pos})
			}
			if p.peek().Kind == TokFloat {
				return wrapUnary(ops, &FloatLitExpr{Text: p.next().Text, Neg: true, Pos: op.Pos})
			}
		}
		ops = append(ops, op)
	}
	return wrapUnary(ops, p.parsePostfix())
}

func (p *parser) parsePostfix() Expr {
	base := p.parsePrimary()
	for {
		if p.peek().Kind == TokDot {
			p.next()
			f := p.expect(TokIdent)
			base = &FieldExpr{Base: base, Field: f.Text, Pos: f.Pos}
		} else if p.peek().Kind == TokLBracket {
			lbr := p.next()
			idx := p.parseExprAllowStructLit()
			p.expect(TokRBracket)
			base = &IndexExpr{Base: base, Index: idx, LBracket: lbr.Pos}
		} else if p.peek().Kind == TokQuestion {
			q := p.next()
			return &QuestionExpr{Operand: base, Pos: q.Pos}
		} else {
			return base
		}
	}
}

// parseArgs reads the arguments of a call or case value after its `(`,
// recording `mut` where a call has it, up to and including the `)`.
func (p *parser) parseArgs() ([]Expr, []bool, []Pos) {
	var args []Expr
	var argMut []bool
	var argMutPos []Pos
	for p.peek().Kind != TokRParen {
		var isMut bool
		var mutPos Pos
		if p.peek().Kind == TokMut {
			mutPos = p.next().Pos
			isMut = true
		}
		args = append(args, p.parseExprAllowStructLit())
		argMut = append(argMut, isMut)
		argMutPos = append(argMutPos, mutPos)
		if p.peek().Kind != TokComma {
			break
		}
		p.next()
	}
	p.expect(TokRParen)
	return args, argMut, argMutPos
}

func isUpper(s string) bool {
	return len(s) > 0 && s[0] >= 'A' && s[0] <= 'Z'
}

func (p *parser) parsePrimary() Expr {
	tok := p.peek()
	switch tok.Kind {
	case TokInt:
		p.next()
		return &IntLitExpr{Text: tok.Text, Pos: tok.Pos}
	case TokFloat:
		p.next()
		return &FloatLitExpr{Text: tok.Text, Pos: tok.Pos}
	case TokString:
		p.next()
		return &StringLitExpr{Val: []byte(tok.Text), Pos: tok.Pos}
	case TokByte:
		p.next()
		return &ByteLitExpr{Val: tok.Text[0], Pos: tok.Pos}
	case TokTrue:
		p.next()
		return &BoolLitExpr{Val: true, Pos: tok.Pos}
	case TokFalse:
		p.next()
		return &BoolLitExpr{Val: false, Pos: tok.Pos}
	case TokLParen:
		p.next()
		inner := p.parseExprAllowStructLit()
		p.expect(TokRParen)
		return &ParenExpr{Inner: inner, Pos: tok.Pos}
	case TokLBracket:
		p.next()
		var elems []Expr
		for p.peek().Kind != TokRBracket {
			elems = append(elems, p.parseExprAllowStructLit())
			if p.peek().Kind != TokComma {
				break
			}
			p.next()
		}
		p.expect(TokRBracket)
		return &ArrayLitExpr{Pos: tok.Pos, Elems: elems}
	case TokIdent:
		p.next()
		if tok.Text == "move" {
			if p.peek().Kind == TokIdent {
				nameTok := p.next()
				return &MoveExpr{Name: nameTok.Text, Pos: tok.Pos, NamePos: nameTok.Pos}
			}
			// 2.4, 2.12: `move` is a keyword in v0.0.6, so no NL stands after
			// it, whereas in v0.0.5 it is an identifier. A `move`, NL, name is
			// a move expression when followed by `,` (in a multi-line list,
			// 3.11), `{` (`match`), or NL (a statement is never a name alone);
			// no v0.0.5 statement starts with a name followed by `,` or `{`.
			if p.peek().Kind == TokNL && p.peekAt(1).Kind == TokIdent {
				switch p.peekAt(2).Kind {
				case TokNL, TokComma, TokLBrace:
					p.next()
					nameTok := p.next()
					return &MoveExpr{Name: nameTok.Text, Pos: tok.Pos, NamePos: nameTok.Pos}
				}
			}
		}
		if p.imports[tok.Text] && p.peek().Kind == TokDot {
			mod := tok.Text
			p.next()
			nameTok := p.expect(TokIdent)
			if isUpper(nameTok.Text) && p.peek().Kind == TokDot {
				p.next()
				c := p.expect(TokIdent)
				cv := &CaseValueExpr{Module: mod, Union: nameTok.Text, Case: c.Text, Pos: nameTok.Pos}
				if p.peek().Kind == TokLParen {
					p.next()
					cv.Args, _, _ = p.parseArgs()
				}
				return cv
			}
			if p.peek().Kind == TokLParen {
				p.next()
				args, argMut, argMutPos := p.parseArgs()
				return &CallExpr{Module: mod, Name: nameTok.Text, NamePos: nameTok.Pos, Args: args, ArgMut: argMut, ArgMutPos: argMutPos}
			}
			if !p.noStructLit && isUpper(nameTok.Text) && p.peek().Kind == TokLBrace {
				p.next()
				var fields []FieldInit
				for p.peek().Kind != TokRBrace {
					fName := p.expect(TokIdent)
					p.expect(TokColon)
					fields = append(fields, FieldInit{Name: fName.Text, Pos: fName.Pos, Value: p.parseExprAllowStructLit()})
					if p.peek().Kind != TokComma {
						break
					}
					p.next()
				}
				p.expect(TokRBrace)
				return &StructLitExpr{Module: mod, Name: nameTok.Text, Pos: nameTok.Pos, Fields: fields}
			}
			return &IdentExpr{Module: mod, Name: nameTok.Text, Pos: nameTok.Pos}
		}
		// An upper-case name followed by `.` begins a case value (3.6).
		if isUpper(tok.Text) && p.peek().Kind == TokDot {
			p.next()
			c := p.expect(TokIdent)
			cv := &CaseValueExpr{Union: tok.Text, Case: c.Text, Pos: tok.Pos}
			if p.peek().Kind == TokLParen {
				p.next()
				cv.Args, _, _ = p.parseArgs()
			}
			return cv
		}
		// None, Some, Ok and Err are predeclared and never rebound (2.6).
		if tok.Text == "None" {
			return &CaseValueExpr{Case: tok.Text, Pos: tok.Pos}
		}
		if p.peek().Kind == TokLParen {
			p.next()
			args, argMut, argMutPos := p.parseArgs()
			switch tok.Text {
			case "Some", "Ok", "Err":
				return &CaseValueExpr{Case: tok.Text, Pos: tok.Pos, Args: args}
			}
			return &CallExpr{Name: tok.Text, NamePos: tok.Pos, Args: args, ArgMut: argMut, ArgMutPos: argMutPos}
		}
		if !p.noStructLit && isUpper(tok.Text) && p.peek().Kind == TokLBrace {
			p.next()
			var fields []FieldInit
			for p.peek().Kind != TokRBrace {
				fName := p.expect(TokIdent)
				p.expect(TokColon)
				fields = append(fields, FieldInit{Name: fName.Text, Pos: fName.Pos, Value: p.parseExprAllowStructLit()})
				if p.peek().Kind != TokComma {
					break
				}
				p.next()
			}
			p.expect(TokRBrace)
			return &StructLitExpr{Name: tok.Text, Pos: tok.Pos, Fields: fields}
		}
		return &IdentExpr{Name: tok.Text, Pos: tok.Pos}
	default:
		failf("syntax error at %d:%d: unexpected token %q in expression", tok.Pos.Line, tok.Pos.Col, tok.Text)
		return nil
	}
}
