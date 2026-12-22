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
	// Positions from the lexer fit within the 4 MiB source limit.
	line, column uint32
	id           int
}

func NewExprAt(pos lexer.Position, id int) ExprAt {
	return ExprAt{line: uint32(pos.Line), column: uint32(pos.Column), id: id}
}

func (at ExprAt) Position() lexer.Position {
	return lexer.Position{Line: int(at.line), Column: int(at.column)}
}

func (at ExprAt) ExprID() int { return at.id }

type Program struct {
	At
	Decls []Decl
	// ExprCount is the number of expressions, with IDs starting at zero.
	ExprCount int
	// TokenCount includes line endings and EOF.
	TokenCount int
}

type Function struct {
	At
	Name   lexer.Token
	Params []Member
	Result Type
	Body   *Block
}

type Struct struct {
	At
	Name   lexer.Token
	Fields []Member
}

type Union struct {
	At
	Name  lexer.Token
	Cases []UnionCase
}

type UnionCase struct {
	At
	Name    lexer.Token
	Payload Type
}

type Distinct struct {
	At
	Name lexer.Token
	Base Type
}

type Extern struct {
	At
	Symbol lexer.Token
	Name   lexer.Token
	Params []Member
	Result Type
}

func (e *Extern) Head() *Function {
	return &Function{Name: e.Name, Params: e.Params, Result: e.Result}
}

// Member is a parameter or a declared struct field.
type Member struct {
	At
	Name lexer.Token
	Mode lexer.Token // ref or mut for a marked parameter, zero otherwise.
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
func (*Distinct) decl() {}
func (*Extern) decl()   {}
func (*Binding) decl()  {}
func (*Binding) stmt()  {}

// Built-in type names with special syntax or type rules.
const (
	StringName = "str"
	ArenaName  = "Arena"
	ListName   = "List"
	OptionName = "Option"
	ResultName = "Result"
	PoolName   = "Pool"
	HandleName = "Handle"
)

type NamedType struct {
	At
	Name lexer.Token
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

type ListType struct {
	At
	Elem Type
}

type OptionType struct {
	At
	Elem Type
}

type ResultType struct {
	At
	Elem, Error Type
}

// PoolSyntaxType represents Pool[T] and Handle[T] in the source.
type PoolSyntaxType struct {
	At
	Name lexer.Token
	Elem Type
}

func (*NamedType) typ()      {}
func (*ArrayType) typ()      {}
func (*SliceType) typ()      {}
func (*ListType) typ()       {}
func (*OptionType) typ()     {}
func (*ResultType) typ()     {}
func (*PoolSyntaxType) typ() {}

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
	Union, Case lexer.Token // Union is zero for an unqualified case.
	Binding     lexer.Token // Zero for a pattern without a payload binding.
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
	Token lexer.Token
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
	Callee lexer.Token
	Args   []Argument
}

type Argument struct {
	Mut   lexer.Position // The position of mut, or zero for an unmarked argument.
	Value Expr
}

func (a Argument) Position() lexer.Position {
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
	Name   lexer.Token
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
	Union, Case lexer.Token
	Open        lexer.Position // Zero when no parentheses were written.
	Args        []Expr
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
