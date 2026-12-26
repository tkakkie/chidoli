// Package ast defines the Chidoli syntax tree.
package ast

import (
	"strings"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

type Node interface {
	Position() lexer.Position
}

type At lexer.Position

func (at At) Position() lexer.Position { return lexer.Position(at) }

// Reference is a use of a name, possibly qualified by a module. Its position is at
// Text, the member identifier in a qualified name.
type Reference struct {
	Text      string
	Qualifier string
	lexer.Position
}

// Unqualified returns the spelling used to recognize predeclared names.
func (r Reference) Unqualified() string {
	if r.Qualifier != "" {
		return ""
	}
	return r.Text
}

func (r Reference) Spelling() string {
	if r.Qualifier != "" {
		return r.Qualifier + "." + r.Text
	}
	return r.Text
}

type Decl interface {
	Node
	decl()
}

type Stmt interface {
	Node
	stmt()
}

type Type interface {
	Node
	typ()
}

type Expr interface {
	Node
	ExprID() int
	expr()
}

// ExprAt identifies an expression in a parsed program.
type ExprAt struct {
	pos lexer.Position
	// The lexer caps a file at one million tokens, which bounds parser IDs.
	id uint32
}

func NewExprAt(pos lexer.Position, id int) ExprAt {
	return ExprAt{pos: pos, id: uint32(id)}
}

func (at ExprAt) Position() lexer.Position { return at.pos }
func (at ExprAt) ExprID() int              { return int(at.id) }

type Program struct {
	At
	Modules []Module
	Decls   []Decl
	Public  map[Decl]bool
	Imports map[*Import]ImportTarget
	// ExprCount is the number of expressions, with IDs starting at zero.
	ExprCount int
	// TokenCount includes line endings and EOF.
	TokenCount int
}

type Import struct {
	At
	Name lexer.Token
}

func (*Import) decl() {}

// ImportTarget is recorded once for each import the loader looks for.
type ImportTarget struct {
	File    lexer.FileIndex
	Missing bool
}

// Module describes a source file in program order. The main module has index zero.
type Module struct {
	Name, Path string
	Lines      int32
}

func (p *Program) SourcePath(at lexer.Position, mainPath string) string {
	if p != nil && int(at.File) < len(p.Modules) && p.Modules[at.File].Path != "" {
		return p.Modules[at.File].Path
	}
	return mainPath
}

func (p *Program) QualifiedName(name lexer.Token, separator string) string {
	if int(name.File) < len(p.Modules) {
		if module := p.Modules[name.File].Name; module != "" {
			return module + separator + name.Text
		}
	}
	return name.Text
}

type Function struct {
	At
	NoAlloc   bool
	BodyCalls uint32 // Number of call nodes parsed in the body.
	Generic
	Name   lexer.Token
	Params []Member
	Result Type
	Body   *Block
	// HeadTokens counts a generic head from fn to before the opening brace, excluding NL.
	HeadTokens int
	// DeclTokens counts the entire declaration, including modifiers, excluding NL.
	DeclTokens int
	// Body expressions occupy [ExprStart, ExprEnd) in the program's IDs.
	ExprStart, ExprEnd int
}

type Struct struct {
	At
	Name   lexer.Token
	Fields []Member
	Generic
}

type Union struct {
	At
	Name  lexer.Token
	Cases []UnionCase
	Generic
}

type Generic struct {
	TypeParams []lexer.Token
	Tokens     int
}

type UnionCase struct {
	At
	Name    lexer.Token
	Payload Type
}

type Resource struct {
	At
	Name lexer.Token
}

type Distinct struct {
	At
	Name lexer.Token
	Base Type
}

type Extern struct {
	At
	NoAlloc bool
	Symbol  lexer.Token
	Name    lexer.Token
	Params  []Member
	Result  Type
}

func (e *Extern) Head() *Function {
	return &Function{Name: e.Name, Params: e.Params, Result: e.Result}
}

// Member is a parameter or a declared struct field.
type Member struct {
	At
	Name lexer.Token
	Mode lexer.Token // ref, mut or move for a marked parameter, zero otherwise.
	Type Type
}

// Binding is a let or var declaration.
type Binding struct {
	At
	Keyword lexer.Kind
	Name    lexer.Token
	Type    Type
	Value   Expr
}

func (*Function) decl() {}
func (*Struct) decl()   {}
func (*Union) decl()    {}
func (*Resource) decl() {}
func (*Distinct) decl() {}
func (*Extern) decl()   {}
func (*Binding) decl()  {}
func (*Binding) stmt()  {}

// Built-in type names with special syntax or type rules.
const (
	StringName = "str"
	ArenaName  = "Arena"
	ListName   = "List"
	MapName    = "Map"
	OptionName = "Option"
	ResultName = "Result"
	PoolName   = "Pool"
	HandleName = "Handle"
)

type NamedType struct {
	At
	Name Reference
}

type ArrayType struct {
	At
	SoA    lexer.Position
	Length Expr
	Elem   Type
}

type SliceType struct {
	At
	SoA  lexer.Position
	Elem Type
}

func (a *ArrayType) Position() lexer.Position {
	if a.SoA.Line != 0 {
		return a.SoA
	}
	return a.At.Position()
}

func (s *SliceType) Position() lexer.Position {
	if s.SoA.Line != 0 {
		return s.SoA
	}
	return s.At.Position()
}

// AppliedType is a type name followed by bracketed type arguments.
type AppliedType struct {
	At
	Name Reference
	Args []Type
}

func (*NamedType) typ()   {}
func (*ArrayType) typ()   {}
func (*SliceType) typ()   {}
func (*AppliedType) typ() {}

type Block struct {
	At
	Stmts []Stmt
	Close lexer.Position
}

type Assign struct {
	At
	Target Expr
	Op     lexer.Token
	Value  Expr
}

// BinaryOp returns the underlying operator, with an empty kind for plain assignment.
func (a *Assign) BinaryOp() lexer.Token {
	op := a.Op
	op.Kind = lexer.Kind(strings.TrimSuffix(string(op.Kind), "="))
	return op
}

type CallStmt struct {
	At
	Call *Call
}

type If struct {
	At
	Cond   Expr
	Then   *Block
	ElseIf *If
	Else   *Block
}

type For struct {
	At
	Counter    lexer.Token // Present for a range loop.
	Start, End Expr
	Cond       Expr
	Body       *Block
}

type Arena struct {
	At
	Name     lexer.Token
	Capacity Expr
	Body     *Block
}

type Match struct {
	At
	Value Expr
	Arms  []Arm
}

type Arm struct {
	Pattern
	Body *Block
}

type Pattern struct {
	At
	Union   Reference   // Union is zero for an unqualified case.
	Case    lexer.Token // Zero for a qualified union name without a case.
	Binding lexer.Token // Zero for a pattern without a payload binding.
}

type Defer struct {
	At
	Call *Call
}

type Jump struct {
	At
	Keyword lexer.Kind // break, continue or return.
	Value   Expr       // Optional return value.
}

func (*Assign) stmt()   {}
func (*CallStmt) stmt() {}
func (*If) stmt()       {}
func (*For) stmt()      {}
func (*Arena) stmt()    {}
func (*Match) stmt()    {}
func (*Defer) stmt()    {}
func (*Jump) stmt()     {}

type Name struct {
	ExprAt
	Move lexer.Position
	Ref  Reference
}

type Literal struct {
	ExprAt
	Token lexer.Token // String tokens carry their decoded bytes in Value.
}

type Group struct {
	ExprAt
	Value Expr
}

type Unary struct {
	ExprAt
	Op    lexer.Token
	Value Expr
}

type Binary struct {
	ExprAt
	Left, Right Expr
	Op          lexer.Token
}

type Call struct {
	ExprAt
	Callee Reference
	Close  lexer.Position
	Args   []Argument
}

type Argument struct {
	Mut   lexer.Position // The position of mut, or zero for an unmarked argument.
	Value Expr
}

func (a Argument) Position() lexer.Position {
	if n, ok := a.Value.(*Name); ok && n.Move.Line != 0 {
		return n.Move
	}
	if a.Mut.Line != 0 {
		return a.Mut
	}
	return a.Value.Position()
}

type ArrayLiteral struct {
	ExprAt
	Elems []Expr
}

type StructLiteral struct {
	ExprAt
	Name   Reference
	Fields []FieldInit
}

type FieldInit struct {
	At
	Name  lexer.Token
	Value Expr
}

type Field struct {
	ExprAt
	Base Expr
	Dot  lexer.Position
	Name lexer.Token
}

type Index struct {
	ExprAt
	Base  Expr
	Open  lexer.Position
	Index Expr
}

type CaseValue struct {
	ExprAt
	Union Reference
	Case  lexer.Token
	Open  lexer.Position // Zero when no parentheses were written.
	Args  []Expr
}

type Propagate struct {
	ExprAt
	Value    Expr
	Question lexer.Position
}

func (*Name) expr()          {}
func (*Literal) expr()       {}
func (*Group) expr()         {}
func (*Unary) expr()         {}
func (*Binary) expr()        {}
func (*Call) expr()          {}
func (*ArrayLiteral) expr()  {}
func (*StructLiteral) expr() {}
func (*Field) expr()         {}
func (*Index) expr()         {}
func (*CaseValue) expr()     {}
func (*Propagate) expr()     {}
