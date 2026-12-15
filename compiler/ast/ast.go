// Package ast defines the chidoli syntax tree.
package ast

import "github.com/tkakkie/chidoli/compiler/lexer"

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
	expr()
}

type Program struct {
	At
	Decls []Decl
	// TokenCount and TokenBytes describe the parsed source for allocation hints.
	TokenCount int
	TokenBytes int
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

// Member is a parameter or a declared struct field.
type Member struct {
	At
	Name lexer.Token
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
func (*Binding) decl()  {}
func (*Binding) stmt()  {}

type NamedType struct {
	At
	Name lexer.Token
}

type ArrayType struct {
	At
	Length Expr
	Elem   Type
}

func (*NamedType) typ() {}
func (*ArrayType) typ() {}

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

type Jump struct {
	At
	Keyword lexer.Kind // break, continue or return.
	Value   Expr       // Optional return value.
}

func (*Assign) stmt()   {}
func (*CallStmt) stmt() {}
func (*If) stmt()       {}
func (*For) stmt()      {}
func (*Jump) stmt()     {}

type Name struct {
	At
	Token lexer.Token
}

type Literal struct {
	At
	Token lexer.Token
}

type Group struct {
	At
	Value Expr
}

type Unary struct {
	At
	Op    lexer.Token
	Value Expr
}

type Binary struct {
	At
	Left, Right Expr
	Op          lexer.Token
}

type Call struct {
	At
	Callee lexer.Token
	Args   []Expr
}

type ArrayLiteral struct {
	At
	Elems []Expr
}

type StructLiteral struct {
	At
	Name   lexer.Token
	Fields []FieldInit
}

type FieldInit struct {
	At
	Name  lexer.Token
	Value Expr
}

type Field struct {
	At
	Base Expr
	Dot  lexer.Position
	Name lexer.Token
}

type Index struct {
	At
	Base  Expr
	Open  lexer.Position
	Index Expr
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
