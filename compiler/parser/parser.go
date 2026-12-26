// Package parser builds a Chidoli syntax tree from the lexer's token stream.
package parser

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const (
	maxMembers    = 65_536
	maxTypeParams = 64
	maxExtern     = 127
	maxUnary      = 256

	helpResult   = "Write the result type after `->`: `fn f() -> T`."
	helpRange    = "Loop over indices: `for i in 0..a.len {`."
	helpElse     = "Write `} else {` or `} else if c {` on one line."
	helpOpen     = "Put `{` at the end of the previous line."
	helpStmt     = "Put each statement on its own line."
	helpField    = "Put each field on its own line, without `,`."
	helpOperator = "Break the line after the operator, not before it."
	helpQuestion = "Put `?` on the same line as the operand it belongs to."
	helpList     = "In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator."
	helpValue    = "A value cannot stand alone. To return it, write `return x`."
	helpIf       = "`if` is a statement. Use `select(c, a, b)`, or assign or return in both branches."
	helpMatch    = "`match` is a statement. Declare `let x: T` and assign it in every arm, or return in every arm."
	helpTernary  = "There is no ternary operator. Use `select(c, a, b)` or `if`."
	helpMethod   = "There is no method syntax. Write `f(x, ...)`."
	helpLen      = "`len` is not a function. Write `a.len`."
	helpLetMut   = "Write `var x = ...` or `var x: T` for a variable that changes."
	helpRefArg   = "An argument for a `ref` parameter has no mark. Write `f(x)`."
	helpMode     = "`ref` and `mut` stand before the type of a parameter, and `mut` before an argument."

	helpType     = "Write the types in square brackets, such as `List[T]` or `Result[T, E]`."
	helpDistinct = "Write `type Name = distinct T`. There are no second names for a type."
	helpExtern   = "Write the name in C first: `extern \"InitWindow\" fn init_window()`."
	helpArm      = "`match` has no arm for all other cases. Write an arm for each case."
	helpArena    = "Write the capacity in bytes: `arena name(65536) {`."
	helpIndex    = "There are no parts of a slice. Pass the whole and two indices: `f(a, 1, 3)`."
	helpImport   = "Write one import on each line, with the name of the file without `.chi`: `import level`."
)

type parser struct {
	tokens     []lexer.Token
	next       int
	exprCount  int
	indexDepth int
	callCount  uint32
	layout     []Layout

	imports map[string]bool
}

type parseFailure struct{ diagnostic *lexer.Diagnostic }

// Parse expects the tokens from a successful lexer.Scan, including EOF.
// Checks run in anchor order. The expression checks that use an earlier
// anchor run as soon as the whole expression or target is known.
func Parse(tokens []lexer.Token) (*ast.Program, *lexer.Diagnostic) {
	return parse(tokens, nil, 0, nil)
}

// ParseModule assigns program-wide expression IDs and calls onImport after
// the first complete import of each name, before parsing the rest of the file.
func ParseModule(tokens []lexer.Token, firstExpr int, onImport func(*ast.Import) *lexer.Diagnostic) (*ast.Program, *lexer.Diagnostic) {
	return parse(tokens, nil, firstExpr, onImport)
}

func parse(tokens []lexer.Token, layout []Layout, firstExpr int, onImport func(*ast.Import) *lexer.Diagnostic) (tree *ast.Program, diagnostic *lexer.Diagnostic) {
	defer func() {
		if failure := recover(); failure != nil {
			if f, ok := failure.(parseFailure); ok {
				diagnostic = f.diagnostic
				return
			}
			panic(failure)
		}
	}()
	p := parser{tokens: tokens, layout: layout, exprCount: firstExpr}
	program := p.program(onImport)
	program.ExprCount = p.exprCount
	program.TokenCount = len(p.tokens)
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
	panic(parseFailure{modeDiagnostic(at, help)})
}

func modeDiagnostic(at lexer.Token, help string) *lexer.Diagnostic {
	return &lexer.Diagnostic{Position: at.Position, Code: "E2010", Message: "misplaced " + string(at.Kind), Help: help}
}

func (p *parser) expectedWithHelp(message, help string) {
	at := p.afterNL()
	if at.Kind == "move" {
		misplacedMode(at, "`move x` stands only as an argument, after the `=` of a `let` or `var`, after `return` and after `match`.")
	}
	if hasKind(at.Kind, "ref", "mut") {
		misplacedMode(at, helpMode)
	}
	if at.Kind == ".." && p.indexDepth > 0 {
		help = helpIndex
	}
	if at.Kind == "soa" && help == "" {
		help = helpSoA
	}
	fail(at, "E2001", message, help)
}

func (p *parser) inside() {
	if p.peek().Kind == lexer.NL {
		next := p.afterNL()
		if next.Kind == "?" {
			fail(next, "E2007", "line starts with ?", helpQuestion)
		}
		fail(next, "E2007", "line break inside delimiters", helpList)
	}
}

func (p *parser) expectInside(kind lexer.Kind) lexer.Token {
	p.inside()
	return p.expect(kind)
}

func (p *parser) program(onImport func(*ast.Import) *lexer.Diagnostic) *ast.Program {
	program := &ast.Program{At: ast.At(p.peek().Position), Modules: []ast.Module{{}}}
	p.accept(lexer.NL)
	for p.peek().Kind == "import" {
		p.mark(p.next, Declaration)
		start := p.take()
		name := p.peek()
		if name.Kind != lexer.Identifier {
			p.expectedWithHelp("expected a module name", helpImport)
		}
		if name.Line != start.Line {
			fail(name, "E2006", "module name must be on the import line", "")
		}
		p.take()
		if p.peek().Kind != lexer.NL {
			p.expectedWithHelp("expected end of import", helpImport)
		}
		p.take()
		d := &ast.Import{At: ast.At(start.Position), Name: name}
		program.Decls = append(program.Decls, d)
		if p.imports == nil {
			p.imports = make(map[string]bool)
		}
		if !p.imports[name.Text] {
			p.imports[name.Text] = true
			if onImport != nil {
				if diagnostic := onImport(d); diagnostic != nil {
					panic(parseFailure{diagnostic})
				}
			}
		}
	}
	for p.peek().Kind != lexer.EOF {
		p.mark(p.next, Declaration)
		p.checkLeadingOperator()
		if p.peek().Kind == "import" {
			fail(p.peek(), "E2001", "import after a declaration", "Imports stand first in the file.")
		}
		noAlloc := p.accept("@noalloc")
		if noAlloc {
			if !p.accept(lexer.NL) {
				p.expectedWithHelp("expected end of line after @noalloc", "`@noalloc` stands on a line of its own, before the function.")
			}
			// The head starts at declaration indentation, but belongs to
			// the declaration that already started at the mark.
			p.mark(p.next, Item)
		}
		public := p.accept("pub")
		if noAlloc && !hasKind(p.peek().Kind, "fn", "extern") {
			p.expected("expected a function after @noalloc")
		}
		if public && p.peek().Kind == "let" {
			p.mark(p.next-1, GlobalLet)
		}
		var decl ast.Decl
		switch p.peek().Kind {
		case "fn":
			fn := p.function()
			fn.NoAlloc = noAlloc
			if noAlloc {
				fn.DeclTokens++
			}
			if public {
				fn.DeclTokens++
			}
			decl = fn
		case "struct":
			decl = p.structure()
		case "union":
			decl = p.union()
		case "type":
			decl = p.distinct()
		case "resource":
			decl = &ast.Resource{At: ast.At(p.take().Position), Name: p.expect(lexer.Identifier)}
		case "extern":
			ext := p.extern()
			ext.NoAlloc = noAlloc
			decl = ext
		case "let":
			decl = p.binding(false)
		default:
			p.expected("expected a top-level declaration")
		}
		program.Decls = append(program.Decls, decl)
		if public {
			if program.Public == nil {
				program.Public = make(map[ast.Decl]bool)
			}
			program.Public[decl] = true
		}
		p.expect(lexer.NL)
	}
	return program
}

func (p *parser) qualify(name lexer.Token, inside bool) ast.Reference {
	if p.imports[name.Text] && p.accept(".") {
		if inside {
			p.inside()
		}
		member := p.expect(lexer.Identifier)
		return ast.Reference{Text: member.Text, Qualifier: name.Text, Position: member.Position}
	}
	return ast.Reference{Text: name.Text, Position: name.Position}
}

func (p *parser) function() *ast.Function {
	start := p.next
	fn := &ast.Function{At: ast.At(p.take().Position), Name: p.expect(lexer.Identifier)}
	fn.TypeParams = p.typeParams()
	fn.Params, fn.Result = p.signature(false)
	fn.HeadTokens = p.genericTokens(start, fn.TypeParams)
	fn.ExprStart = p.exprCount
	calls := p.callCount
	fn.Body = p.block(false)
	fn.BodyCalls = p.callCount - calls
	fn.ExprEnd = p.exprCount
	fn.DeclTokens = p.tokenCount(start)
	if len(fn.TypeParams) != 0 {
		fn.Tokens = fn.DeclTokens
	}
	return fn
}

func (p *parser) signature(external bool) ([]ast.Member, ast.Type) {
	p.mark(p.next, TightBefore)
	open := p.expect("(")
	limit := maxMembers
	if external {
		limit = maxExtern
	}
	params := list(p, open, ")", limit, func() ast.Member { return p.member(true) })
	if p.peek().Kind == ":" {
		fail(p.peek(), "E2001", "expected a result type after -> or a function body", helpResult)
	}
	if p.accept("->") {
		return params, p.parseType(false)
	}
	return params, nil
}

func (p *parser) structure() *ast.Struct {
	start := p.next
	s := &ast.Struct{At: ast.At(p.take().Position), Name: p.expect(lexer.Identifier)}
	s.TypeParams = p.typeParams()
	open := p.openBody(structBody)
	p.firstInBody(open, structBody)
	for p.peek().Kind != "}" {
		p.mark(p.next, Item)
		if p.peek().Kind == lexer.Identifier {
			checkCount(p.peek(), len(s.Fields), maxMembers, "fields")
		}
		s.Fields = append(s.Fields, p.member(false))
		p.endItem(structBody)
	}
	p.closeBody(false)
	s.Tokens = p.genericTokens(start, s.TypeParams)
	return s
}

func (p *parser) union() *ast.Union {
	first := p.next
	start := p.take()
	u := &ast.Union{At: ast.At(start.Position), Name: p.expect(lexer.Identifier)}
	u.TypeParams = p.typeParams()
	open := p.openBody(unionBody)
	p.firstInBody(open, unionBody)
	for p.peek().Kind != "}" {
		p.mark(p.next, Item)
		name := p.expect(lexer.Identifier)
		checkCount(name, len(u.Cases), maxMembers, "cases")
		c := ast.UnionCase{At: ast.At(name.Position), Name: name}
		if p.accept("(") {
			p.mark(p.next-1, TightBefore)
			c.Payload = p.parseType(true)
			p.expectInside(")")
		}
		u.Cases = append(u.Cases, c)
		p.endItem(unionBody)
	}
	p.closeBody(false)
	u.Tokens = p.genericTokens(first, u.TypeParams)
	return u
}

func (p *parser) typeParams() []lexer.Token {
	if !p.accept("[") {
		return nil
	}
	p.mark(p.next-1, TightBefore)
	names := []lexer.Token{p.expectInside(lexer.Identifier)}
	for p.accept(",") {
		name := p.expectInside(lexer.Identifier)
		if len(names) == maxTypeParams {
			fail(name, "E9001", "more than 64 type parameters", "")
		}
		names = append(names, name)
	}
	p.expectInside("]")
	return names
}

func (p *parser) genericTokens(start int, params []lexer.Token) int {
	if len(params) == 0 {
		return 0
	}
	return p.tokenCount(start)
}

func (p *parser) tokenCount(start int) int {
	count := 0
	for i := start; i < p.next; i++ {
		if p.tokens[i].Kind != lexer.NL {
			count++
		}
	}
	return count
}

func (p *parser) distinct() *ast.Distinct {
	start := p.take()
	name := p.expect(lexer.Identifier)
	if !p.accept("=") {
		help := helpDistinct
		if p.afterNL().Kind == "distinct" {
			help = ""
		}
		p.expectedWithHelp("expected =", help)
	}
	if !p.accept("distinct") {
		p.expectedWithHelp("expected distinct", helpDistinct)
	}
	return &ast.Distinct{At: ast.At(start.Position), Name: name, Base: p.parseType(false)}
}

func (p *parser) extern() *ast.Extern {
	start := p.take()
	if p.peek().Kind != lexer.String {
		p.expectedWithHelp("expected external symbol string", helpExtern)
	}
	symbol := p.take()
	p.expect("fn")
	decl := &ast.Extern{At: ast.At(start.Position), Symbol: symbol, Name: p.expect(lexer.Identifier)}
	decl.Params, decl.Result = p.signature(true)
	return decl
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
	if inside && hasKind(p.peek().Kind, "ref", "mut", "move") {
		m.Mode = p.take()
	}
	m.Type = p.parseType(inside)
	return m
}

const helpSoA = "`soa` stands before an array or slice type: `soa [N]T` or `soa []T`."

func (p *parser) parseType(inside bool) ast.Type {
	// Consecutive array and slice dimensions do not increase bracket depth.
	var root ast.Type
	tail := &root
	for hasKind(p.peek().Kind, "[", "soa") {
		var soa lexer.Position
		if p.accept("soa") {
			soa = p.prev().Position
			if p.peek().Kind != "[" {
				p.expectedWithHelp("expected [ after soa", helpSoA)
			}
		}
		open := p.take()
		if p.accept("]") {
			p.mark(p.next-1, TightAfter)
			slice := &ast.SliceType{At: ast.At(open.Position), SoA: soa}
			*tail = slice
			tail = &slice.Elem
			continue
		}
		dim := &ast.ArrayType{At: ast.At(open.Position), SoA: soa, Length: p.delimitedExpr("]")}
		p.mark(p.next-1, TightAfter)
		*tail = dim
		tail = &dim.Elem
	}
	if inside {
		p.inside()
	}
	name := p.expect(lexer.Identifier)
	at := ast.At(name.Position)
	ref := p.qualify(name, inside)
	arity := builtin.Types[ref.Unqualified()].Arity
	if arity == 0 {
		if !p.accept("[") {
			*tail = &ast.NamedType{At: at, Name: ref}
			return root
		}
		p.mark(p.next-1, TightBefore)
		args := []ast.Type{p.parseType(true)}
		for p.accept(",") {
			args = append(args, p.parseType(true))
		}
		p.expectInside("]")
		*tail = &ast.AppliedType{At: at, Name: ref, Args: args}
		return root
	}
	if inside {
		p.inside()
	}
	if !p.accept("[") {
		if ref.Unqualified() == ast.MapName {
			p.expectedWithHelp("expected [ after Map", "Write the types in square brackets: `Map[K, V]`.")
		}
		p.expectedWithHelp("expected [ after "+name.Text, helpType)
	}
	p.mark(p.next-1, TightBefore)
	args := make([]ast.Type, arity)
	for i := range args {
		if i != 0 {
			p.expectInside(",")
		}
		args[i] = p.parseType(true)
	}
	p.expectInside("]")
	*tail = &ast.AppliedType{At: at, Name: ref, Args: args}
	return root
}

func (p *parser) binding(local bool) *ast.Binding {
	keyword := p.take()
	if keyword.Kind == "let" && p.peek().Kind == "mut" {
		misplacedMode(p.peek(), helpLetMut)
	}
	b := &ast.Binding{At: ast.At(keyword.Position), Keyword: keyword.Kind, Name: p.expect(lexer.Identifier)}
	if p.accept(":") {
		b.Type = p.parseType(false)
	}
	if p.accept("=") {
		if local {
			b.Value = p.moveExpression(false, false)
		} else {
			b.Value = p.expression(false, false)
		}
	}
	return b
}

func list[T any](p *parser, open lexer.Token, close lexer.Kind, limit int, element func() T) []T {
	openIndex := p.next - 1
	p.mark(openIndex, ListOpen)
	var items []T
	trailingComma := false
	for p.peek().Kind != close {
		p.mark(p.next, Element)
		p.inside()
		next := p.peek()
		if limit != 0 && (next.Kind == lexer.Identifier || open.Kind == "[" && startsExpr(next.Kind)) {
			what := "parameters"
			if open.Kind == "[" {
				what = "array elements"
			}
			checkCount(next, len(items), limit, what)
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

func checkCount(at lexer.Token, count, limit int, what string) {
	if count == limit {
		if limit == maxExtern {
			fail(at, "E9001", "more than 127 external parameters", "")
		}
		fail(at, "E9001", "more than 65,536 "+what, "")
	}
}
