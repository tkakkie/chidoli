package interp

type Program struct {
	Funcs   []*FnDecl
	Structs []*StructDecl
	Globals []*LetDecl
}

type FnDecl struct {
	Name       string
	Pos        Pos
	Params     []Param
	RetType    TypeExpr
	Body       *Block
	ParamTypes []*Type
	ReturnType *Type // nil if no return type
	NumSlots   int
	FrameCost  int64
	code       []instr
}

type ParamMode int

const (
	ModeNone ParamMode = iota
	ModeRef
	ModeMut
)

type Param struct {
	Name string
	Pos  Pos
	Mode ParamMode
	Type TypeExpr
}

type StructDecl struct {
	Name     string
	Pos      Pos
	Fields   []FieldDecl
	Resolved *Type
}

type FieldDecl struct {
	Name string
	Pos  Pos
	Type TypeExpr
}

type TypeExpr interface{ typeExprNode() }

type NamedTypeExpr struct {
	Name string
	Pos  Pos
}
type ArrayTypeExpr struct {
	Len  Expr
	Elem TypeExpr
	Pos  Pos
}
type SliceTypeExpr struct {
	Elem TypeExpr
	Pos  Pos
}
type ListTypeExpr struct {
	Elem TypeExpr
	Pos  Pos
}

func (*NamedTypeExpr) typeExprNode() {}
func (*ArrayTypeExpr) typeExprNode() {}
func (*SliceTypeExpr) typeExprNode() {}
func (*ListTypeExpr) typeExprNode()  {}

type Stmt interface{ stmtNode() }

type Block struct{ Stmts []Stmt }
type LetDecl struct {
	Name         string
	Pos          Pos
	IsVar        bool
	Type         TypeExpr
	Init         Expr
	Slot         int
	IsGlobal     bool
	ResolvedType *Type
}
type AssignStmt struct {
	Target Expr
	Op     TokenKind
	OpPos  Pos
	Value  Expr
}
type CallStmt struct{ Call *CallExpr }
type IfStmt struct {
	Cond Expr
	Then *Block
	Else Stmt // nil, *IfStmt, or *Block
}
type ForRangeStmt struct {
	VarName  string
	VarPos   Pos
	Start    Expr
	End      Expr
	Body     *Block
	Slot     int
	IterType *Type
}
type ForCondStmt struct {
	Cond Expr // nil for `for {}`
	Body *Block
}
type ArenaStmt struct {
	Name     string
	Pos      Pos
	Capacity Expr
	Body     *Block
	Slot     int
}
type BreakStmt struct{ Pos Pos }
type ContinueStmt struct{ Pos Pos }
type ReturnStmt struct {
	Pos   Pos
	Value Expr
}

func (*Block) stmtNode()        {}
func (*LetDecl) stmtNode()      {}
func (*AssignStmt) stmtNode()   {}
func (*CallStmt) stmtNode()     {}
func (*IfStmt) stmtNode()       {}
func (*ForRangeStmt) stmtNode() {}
func (*ForCondStmt) stmtNode()  {}
func (*ArenaStmt) stmtNode()    {}
func (*BreakStmt) stmtNode()    {}
func (*ContinueStmt) stmtNode() {}
func (*ReturnStmt) stmtNode()   {}

type Expr interface {
	exprNode()
	GetType() *Type
}

type IntLitExpr struct {
	Text string
	Neg  bool
	Pos  Pos
	Typ  *Type
}
type FloatLitExpr struct {
	Text string
	Neg  bool
	Pos  Pos
	Typ  *Type
}
type BoolLitExpr struct {
	Val bool
	Pos Pos
	Typ *Type
}
type StringLitExpr struct {
	Val []byte
	Pos Pos
	Typ *Type
}
type IdentExpr struct {
	Name     string
	Pos      Pos
	Typ      *Type
	Slot     int
	IsGlobal bool
}
type ParenExpr struct {
	Inner      Expr
	Pos        Pos
	Typ        *Type
	litState   uint8
	placeState uint8
}
type UnaryExpr struct {
	Op       TokenKind
	OpPos    Pos
	Operand  Expr
	Typ      *Type
	litState uint8
}
type BinaryExpr struct {
	Op          TokenKind
	OpPos       Pos
	Left, Right Expr
	Typ         *Type
	litState    uint8
}
type FieldExpr struct {
	Base       Expr
	Field      string
	Pos        Pos
	Typ        *Type
	IsLen      bool
	FieldIdx   int
	placeState uint8
}
type IndexExpr struct {
	Base, Index Expr
	LBracket    Pos
	Typ         *Type
	placeState  uint8
}

type CallKind int

const (
	CallUnresolved CallKind = iota
	CallUser
	CallConv
	CallPrint
	CallAssert
	CallSelect
	CallCopy
	CallZeroed
	CallFilled
	CallClockNs
	CallWrappingAdd
	CallWrappingSub
	CallWrappingMul
	CallWrappingNeg
	CallWrappingShl
	CallAllocZeroed
	CallAllocFilled
	CallAllocList
	CallAppend
	CallClear
	CallCopyString
	CallIsUTF8
)

type CallExpr struct {
	Name     string
	NamePos  Pos
	Args     []Expr
	ArgMut   []bool
	Typ      *Type
	Kind     CallKind
	Fn       *FnDecl
	ConvType *Type
}
type StructLitExpr struct {
	Name   string
	Pos    Pos
	Fields []FieldInit
	Typ    *Type
}
type FieldInit struct {
	Name  string
	Pos   Pos
	Value Expr
}
type ArrayLitExpr struct {
	Pos   Pos
	Elems []Expr
	Typ   *Type
}

func (*IntLitExpr) exprNode()    {}
func (*FloatLitExpr) exprNode()  {}
func (*BoolLitExpr) exprNode()   {}
func (*StringLitExpr) exprNode() {}
func (*IdentExpr) exprNode()     {}
func (*ParenExpr) exprNode()     {}
func (*UnaryExpr) exprNode()     {}
func (*BinaryExpr) exprNode()    {}
func (*FieldExpr) exprNode()     {}
func (*IndexExpr) exprNode()     {}
func (*CallExpr) exprNode()      {}
func (*StructLitExpr) exprNode() {}
func (*ArrayLitExpr) exprNode()  {}

func (e *IntLitExpr) GetType() *Type    { return e.Typ }
func (e *FloatLitExpr) GetType() *Type  { return e.Typ }
func (e *BoolLitExpr) GetType() *Type   { return e.Typ }
func (e *StringLitExpr) GetType() *Type { return e.Typ }
func (e *IdentExpr) GetType() *Type     { return e.Typ }
func (e *ParenExpr) GetType() *Type     { return e.Typ }
func (e *UnaryExpr) GetType() *Type     { return e.Typ }
func (e *BinaryExpr) GetType() *Type    { return e.Typ }
func (e *FieldExpr) GetType() *Type     { return e.Typ }
func (e *IndexExpr) GetType() *Type     { return e.Typ }
func (e *CallExpr) GetType() *Type      { return e.Typ }
func (e *StructLitExpr) GetType() *Type { return e.Typ }
func (e *ArrayLitExpr) GetType() *Type  { return e.Typ }
