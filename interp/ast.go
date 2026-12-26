package interp

type ImportDecl struct {
	Name string
	Pos  Pos
}

type Module struct {
	Name string // "" for the main module; the import name for others (23.1)
	Path string // path as given (23.1)
	Src  []byte // raw bytes of the file (23.14)
	Prog *Program

	imports   map[string]*Module
	structs   map[string]*StructDecl
	unions    map[string]*UnionDecl
	distincts map[string]*DistinctDecl
	resources map[string]*ResourceDecl
	funcs     map[string]*FnDecl
	externs   map[string]*ExternDecl
	globals   map[string]*LetDecl
}

type Program struct {
	Imports   []ImportDecl
	Funcs     []*FnDecl
	Structs   []*StructDecl
	Unions    []*UnionDecl
	Distincts []*DistinctDecl
	Resources []*ResourceDecl
	Externs   []*ExternDecl
	Globals   []*LetDecl
	Modules   []*Module
}

type FnDecl struct {
	Name       string
	Pos        Pos
	File       string
	Mod        *Module
	TypeParams []string
	TokenCount int
	Params     []Param
	RetType    TypeExpr
	Body       *Block
	ParamTypes []*Type
	ReturnType *Type // nil if no return type
	// NumScalars counts value-mode scalar parameters and scalar locals
	// (stored in frame.scalars); NumSlots counts all other parameters and
	// locals (stored in frame.locals). NumScalarParams and NumSlotParams
	// count the parameters in each group.
	NumSlots        int
	NumScalars      int
	NumScalarParams int
	NumSlotParams   int
	ByteSlotOffs    []int64
	FrameBytes      int64
	FrameCost       int64
	code            []instr
}

type ParamMode int

const (
	ModeNone ParamMode = iota
	ModeRef
	ModeMut
	ModeMove
)

type Param struct {
	Name string
	Pos  Pos
	Mode ParamMode
	Type TypeExpr
}

type StructDecl struct {
	Name       string
	Pos        Pos
	Mod        *Module
	TypeParams []string
	TokenCount int
	Fields     []FieldDecl
	Resolved   *Type
}

type FieldDecl struct {
	Name string
	Pos  Pos
	Type TypeExpr
}

type UnionDecl struct {
	Name       string
	Pos        Pos
	Mod        *Module
	TypeParams []string
	TokenCount int
	Cases      []CaseDecl
	Resolved   *Type
}

// CaseDecl is a case of a union; Payload is nil for a case without one.
type CaseDecl struct {
	Name    string
	Pos     Pos
	Payload TypeExpr
}

type DistinctDecl struct {
	Name     string
	Pos      Pos
	Mod      *Module
	Base     TypeExpr
	Resolved *Type
}

// ResourceDecl declares a resource type (26.1).
type ResourceDecl struct {
	Name     string
	Pos      Pos
	Mod      *Module
	Resolved *Type
}

// ExternDecl declares an external function (3.21).
type ExternDecl struct {
	CName      string
	Name       string
	Pos        Pos
	Mod        *Module
	Params     []Param
	RetType    TypeExpr
	ParamTypes []*Type
	ReturnType *Type // nil if no return type
}

type TypeExpr interface{ typeExprNode() }

type NamedTypeExpr struct {
	Module   string
	Name     string
	TypeArgs []TypeExpr
	Pos      Pos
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
type SoaArrayTypeExpr struct {
	Len  Expr
	Elem TypeExpr
	Pos  Pos
}
type SoaSliceTypeExpr struct {
	Elem TypeExpr
	Pos  Pos
}
type ListTypeExpr struct {
	Elem TypeExpr
	Pos  Pos
}
type OptionTypeExpr struct {
	Elem TypeExpr
	Pos  Pos
}
type ResultTypeExpr struct {
	Ok, Err TypeExpr
	Pos     Pos
}
type PoolTypeExpr struct {
	Elem TypeExpr
	Pos  Pos
}
type MapTypeExpr struct {
	Key, Val TypeExpr
	Pos      Pos
}
type HandleTypeExpr struct {
	Elem TypeExpr
	Pos  Pos
}

func (*NamedTypeExpr) typeExprNode()    {}
func (*ArrayTypeExpr) typeExprNode()    {}
func (*SliceTypeExpr) typeExprNode()    {}
func (*SoaArrayTypeExpr) typeExprNode() {}
func (*SoaSliceTypeExpr) typeExprNode() {}
func (*ListTypeExpr) typeExprNode()     {}
func (*OptionTypeExpr) typeExprNode()   {}
func (*ResultTypeExpr) typeExprNode()   {}
func (*PoolTypeExpr) typeExprNode()     {}
func (*MapTypeExpr) typeExprNode()      {}
func (*HandleTypeExpr) typeExprNode()   {}

type Stmt interface{ stmtNode() }

type Block struct{ Stmts []Stmt }
type LetDecl struct {
	Name         string
	Pos          Pos
	Mod          *Module
	IsVar        bool
	Type         TypeExpr
	Init         Expr
	Slot         int
	IsGlobal     bool
	IsBytes      bool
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

// MatchStmt is `match e { arms }` (7.10).
type MatchStmt struct {
	Pos     Pos
	Subject Expr
	Arms    []*MatchArm
}

// MatchArm is one arm. Union is empty for Some, None, Ok and Err. Binding is
// the payload name, empty if there is none.
type MatchArm struct {
	Module     string
	Union      string
	Case       string
	CasePos    Pos
	Binding    string
	BindingPos Pos
	Body       *Block
	// Set by the checker.
	CaseIdx     int
	Slot        int
	IsBytes     bool
	PayloadType *Type
}

// DeferStmt is `defer call` (7.12).
type DeferStmt struct {
	Pos  Pos
	Call *CallExpr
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
func (*MatchStmt) stmtNode()    {}
func (*DeferStmt) stmtNode()    {}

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
type ByteLitExpr struct {
	Val byte
	Pos Pos
	Typ *Type
}
type IdentExpr struct {
	Module string
	Name   string
	Pos    Pos
	Typ    *Type
	// Slot indexes frame.scalars when IsScalar is true, frame.bytes when
	// IsBytes is true, and frame.locals otherwise (or evaluator.globals
	// when IsGlobal is true).
	Slot     int
	IsGlobal bool
	IsScalar bool
	IsBytes  bool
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
	Base        Expr
	Field       string
	Pos         Pos
	Typ         *Type
	IsLen       bool
	IsRows      bool
	IsMapKeys   bool
	IsMapValues bool
	IsSoaCol    bool
	IsSwizzle   bool
	Swizzle     [4]uint8
	SwizzleLen  int
	FieldIdx    int
	placeState  uint8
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
	CallExtern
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
	CallOkOr
	CallCheckedAdd
	CallCheckedSub
	CallCheckedMul
	CallCheckedDiv
	CallCheckedRem
	CallSaturatingAdd
	CallSaturatingSub
	CallSaturatingMul
	CallAllocPool
	CallInsert
	CallGet
	CallSet
	CallRemove
	CallHandleAt
	CallDot
	CallCross
	CallSqrt
	CallAllocMap
	CallPut
	CallLoad4
	CallLoad8
	CallStore4
	CallStore8
	CallAnyOf
	CallAllOf
	CallCountOf
	callKindEnd
)

type CallExpr struct {
	Module    string
	Name      string
	NamePos   Pos
	Args      []Expr
	ArgMut    []bool
	ArgMutPos []Pos
	Typ       *Type
	Kind      CallKind
	Fn        *FnDecl
	Extern    *ExternDecl
	ConvType  *Type
}
type StructLitExpr struct {
	Module string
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

// CaseValueExpr is a value of a case (3.6, 5.13): `Shape.Circle(r)`,
// `Shape.Nothing`, or, with Union empty, `Some(x)`, `None`, `Ok(x)` and
// `Err(x)` (5.14).
type CaseValueExpr struct {
	Module  string
	Union   string
	Case    string
	Pos     Pos
	Args    []Expr
	Typ     *Type
	CaseIdx int
}

// QuestionExpr is `e?` (7.11).
type QuestionExpr struct {
	Operand Expr
	Pos     Pos
	Typ     *Type
}

// MoveExpr is `move x` (26.2).
type MoveExpr struct {
	Name     string
	Pos      Pos
	NamePos  Pos
	Typ      *Type
	Slot     int
	IsScalar bool
	IsBytes  bool
}

func (*IntLitExpr) exprNode()    {}
func (*FloatLitExpr) exprNode()  {}
func (*BoolLitExpr) exprNode()   {}
func (*StringLitExpr) exprNode() {}
func (*ByteLitExpr) exprNode()   {}
func (*IdentExpr) exprNode()     {}
func (*ParenExpr) exprNode()     {}
func (*UnaryExpr) exprNode()     {}
func (*BinaryExpr) exprNode()    {}
func (*FieldExpr) exprNode()     {}
func (*IndexExpr) exprNode()     {}
func (*CallExpr) exprNode()      {}
func (*StructLitExpr) exprNode() {}
func (*ArrayLitExpr) exprNode()  {}
func (*CaseValueExpr) exprNode() {}
func (*QuestionExpr) exprNode()  {}
func (*MoveExpr) exprNode()      {}

func (e *IntLitExpr) GetType() *Type    { return e.Typ }
func (e *FloatLitExpr) GetType() *Type  { return e.Typ }
func (e *BoolLitExpr) GetType() *Type   { return e.Typ }
func (e *StringLitExpr) GetType() *Type { return e.Typ }
func (e *ByteLitExpr) GetType() *Type   { return e.Typ }
func (e *IdentExpr) GetType() *Type     { return e.Typ }
func (e *ParenExpr) GetType() *Type     { return e.Typ }
func (e *UnaryExpr) GetType() *Type     { return e.Typ }
func (e *BinaryExpr) GetType() *Type    { return e.Typ }
func (e *FieldExpr) GetType() *Type     { return e.Typ }
func (e *IndexExpr) GetType() *Type     { return e.Typ }
func (e *CallExpr) GetType() *Type      { return e.Typ }
func (e *StructLitExpr) GetType() *Type { return e.Typ }
func (e *ArrayLitExpr) GetType() *Type  { return e.Typ }
func (e *CaseValueExpr) GetType() *Type { return e.Typ }
func (e *QuestionExpr) GetType() *Type  { return e.Typ }
func (e *MoveExpr) GetType() *Type      { return e.Typ }
