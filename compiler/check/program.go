package check

import (
	"fmt"
	"iter"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Type and Constant are comparable handles. Copies preserve identity without
// exposing a pointer through which the underlying object could be replaced.
// The zero values denote an absent type or constant.
type Type struct{ t *checkedType }
type Constant struct{ v *value }

type TypeKind = typeKind
type RuntimeChecks = runtimeChecks

const (
	UnknownKind  = unknownKind
	BoolKind     = boolKind
	IntegerKind  = integerKind
	FloatKind    = floatKind
	StructKind   = structKind
	ArrayKind    = arrayKind
	StringKind   = stringKind
	SliceKind    = sliceKind
	ListKind     = listKind
	PoolKind     = poolKind
	MapKind      = mapKind
	HandleKind   = handleKind
	ArenaKind    = arenaKind
	UnionKind    = unionKind
	ResourceKind = resourceKind
	DistinctKind = distinctKind
	OptionKind   = optionKind
	ResultKind   = resultKind
	LaneKind     = laneKind
)

func BoolType() Type            { return Type{primitives["bool"]} }
func VectorType(width int) Type { return Type{vectors[width]} }
func MaskType(width int64) Type { return Type{laneTypes[[2]int64{width, 1}]} }

func (t Type) Mask() bool { return t.t.mask() }
func (t Type) LaneName() string {
	if !t.t.lanes() {
		panic("expected a lane or mask type")
	}
	return t.t.declaredName
}
func (t Type) PrimitiveName() string {
	if !t.t.numeric() && t.t.kind != boolKind {
		panic("expected a primitive type")
	}
	return t.t.declaredName
}

func (t Type) Kind() TypeKind     { return t.t.kind }
func (t Type) Bits() int          { return t.t.bits }
func (t Type) Unsigned() bool     { return t.t.unsigned }
func (t Type) Elem() Type         { return Type{t.t.elem} }
func (t Type) Key() Type          { return Type{t.t.keyType} }
func (t Type) Underlying() Type   { return Type{t.t.underlying()} }
func (t Type) Length() int64      { return t.t.length }
func (t Type) Size() int64        { return t.t.size }
func (t Type) Align() int64       { return t.t.align }
func (t Type) Depth() int         { return t.t.depth }
func (t Type) VectorWidth() int   { return t.t.vectorWidth }
func (t Type) IsPoolStruct() bool { return t.t.poolStruct }
func (t Type) Columns() bool      { return t.t.columns }
func (t Type) UseNumber() int {
	if t.t.generic != nil {
		return t.t.generic.number
	}
	return 0
}
func (t Type) NameToken() lexer.Token {
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind arrayKind stringKind sliceKind listKind arenaKind optionKind resultKind poolKind mapKind handleKind parameterKind laneKind
	switch t.t.kind {
	case unionKind:
		return t.t.union.Name
	case structKind:
		return t.t.record.Name
	case resourceKind:
		return t.t.resource.Name
	case distinctKind:
		return t.t.distinct.Name
	default:
		panic("unnamed type")
	}
}

func (v Constant) IsZero() bool { return v.v.isZero() }
func (v Constant) Tag() int     { return v.v.tag }

// IntegerBits can use the value's sign in place of type signedness because the checker rejects negative unsigned values.
func (v Constant) IntegerBits() uint64 {
	if v.v.integer.Sign() < 0 {
		return uint64(v.v.integer.Int64())
	}
	return v.v.integer.Uint64()
}
func (v Constant) Float() float64         { return v.v.float }
func (v Constant) Bool() bool             { return v.v.boolean }
func (v Constant) Len() int               { return len(v.v.elements) }
func (v Constant) Element(i int) Constant { return Constant{v.v.elements[i]} }
func (v Constant) Repeated() Constant     { return Constant{v.v.repeated} }

const (
	StackBudget     = stackBudget
	OverflowCheck   = overflowCheck
	ZeroCheck       = zeroCheck
	ShiftCheck      = shiftCheck
	ConversionCheck = conversionCheck
	BoundsCheck     = boundsCheck
)

// Checks returns the checks still required at a planned site. It panics if the
// checker never planned the site.
func (b *Body) Checks(at lexer.Position) RuntimeChecks {
	checks, planned := b.checks[at]
	if !planned {
		panic(fmt.Sprintf("missing runtime check plan at file %d, line %d, column %d", at.File, at.Line, at.Column))
	}
	return checks
}

func (p *Program) Main() *ast.Function      { return p.main }
func (p *Program) Externals() []*ast.Extern { return p.externs }
func (p *Program) DeclType(d ast.Decl) Type {
	if s, ok := d.(*ast.Struct); ok && len(s.TypeParams) != 0 {
		return Type{}
	}
	if u, ok := d.(*ast.Union); ok && len(u.TypeParams) != 0 {
		return Type{}
	}
	return Type{p.records[d]}
}
func (p *Program) GenericUses() iter.Seq[Type] {
	return func(yield func(Type) bool) {
		for _, t := range p.genericUses {
			if !yield(Type{t}) {
				return
			}
		}
	}
}
func (p *Program) Resolve(t ast.Type) Type         { return Type{p.types[t]} }
func (p *Program) ByteSlice() Type                 { return Type{p.byteSlice} }
func (p *Program) FieldCount(t Type) int           { return len(p.fields[t.t.record]) }
func (p *Program) FieldOffset(t Type, i int) int64 { return t.t.fieldOffsets[i] }
func (p *Program) Field(t Type, i int) (string, Type) {
	f := p.fields[t.t.record][i]
	if t.t.generic != nil {
		return f.Name.Text, Type{t.t.generic.members[i]}
	}
	return f.Name.Text, p.Resolve(f.Type)
}

// ColumnOffsets walks the array layout without retaining per-array offsets.
func (p *Program) ColumnOffsets(t Type) iter.Seq2[string, int64] {
	return func(yield func(string, int64) bool) {
		layout := columnLayout{length: t.Length(), align: 1}
		for i := range p.FieldCount(t.Elem()) {
			name, field := p.Field(t.Elem(), i)
			offset, _ := layout.add(field.t)
			if !yield(name, offset) {
				return
			}
		}
	}
}
func (p *Program) Global(b *ast.Binding) (Type, Constant) {
	g := p.globals[b]
	return Type{g.typ}, Constant{g.value}
}
func (p *Program) Body(f *ast.Function) *Body { return p.bodies[f] }
func (p *Program) FunctionUses() iter.Seq2[*ast.Function, *Body] {
	return func(yield func(*ast.Function, *Body) bool) {
		for _, t := range p.functionUses {
			if !yield(t.generic.decl.fn, t.generic.body) {
				return
			}
		}
	}
}

func (p *Program) CompositeCount() int    { return len(p.compositeTypes) }
func (p *Program) Composite(i int) Type   { return Type{p.compositeTypes[i]} }
func (b *Body) FrameCost() int64          { return b.frameCost }
func (b *Body) FunctionName() lexer.Token { return b.fn.Name }
func (b *Body) Resolve(t ast.Type) Type   { return Type{b.concrete(b.types[t])} }
func (b *Body) UseNumber() int {
	if b.use == nil {
		return 0
	}
	return b.use.number
}
func (b *Body) Exits() (hasDefer, propagates bool) {
	return b.exits.hasDefer, b.exits.propagates
}
func (b *Body) Binding(node *ast.Binding) Type { return Type{b.concrete(b.bindings[node].typ)} }
func (b *Body) Counter(node *ast.For) Type     { return Type{b.concrete(b.counters[node])} }
func (b *Body) MatchArm(node *ast.Block) (tag int, payload Type) {
	arm := b.arms[node]
	return arm.tag, Type{b.concrete(arm.payload)}
}

// CallTarget is the callable selected during checking.
type CallTarget struct {
	Decl       ast.Decl
	Builtin    builtin.Function
	Conversion Type
	use        *checkedType
}

func (t CallTarget) SpecializedBody() *Body {
	if t.use == nil {
		return nil
	}
	return t.use.generic.body
}

func (b *Body) Call(node *ast.Call) CallTarget {
	if index := b.expression(node).index; index != 0 {
		target := b.calls[index-1]
		target.use = b.concrete(target.use)
		return target
	}
	return CallTarget{}
}

// Name returns the declaration token and, for a global, its binding.
// None has no declaration token.
func (b *Body) Name(node *ast.Name) (lexer.Token, *ast.Binding) {
	info := b.expression(node)
	if info.binding != nil {
		if info.global {
			return info.binding.Name, info.binding
		}
		return info.binding.Name, nil
	}
	if info.token != nil {
		return *info.token, nil
	}
	return lexer.Token{}, nil
}

type PlaceKind uint8

const (
	NotPlace PlaceKind = iota
	OrdinaryPlace
	RowsPlace
	ColumnElementPlace
	ColumnPlace
)

func (k PlaceKind) IsPlace() bool {
	switch k {
	case NotPlace:
		return false
	case OrdinaryPlace, RowsPlace, ColumnElementPlace, ColumnPlace:
		return true
	default:
		panic("unexpected place kind")
	}
}

// Expression is a copy of the facts used to evaluate an expression. Number
// holds integer bits or a rounded float encoded as float64.
// Stable marks places whose binding cannot change during expression evaluation.
type Expression struct {
	Type     Type
	Number   uint64
	Place    PlaceKind
	Borrowed bool
	Stable   bool
	Swizzle  string
	Member   int // Struct field or column index, or union case tag.
}

func (b *Body) Expression(e ast.Expr) Expression {
	e = ungroup(e)
	x := b.expression(e)
	if x.typ == nil {
		panic("missing checked expression")
	}
	var swizzle string
	if _, field := e.(*ast.Field); field && x.token != nil {
		swizzle = x.token.Text
	}
	var member int
	if _, call := e.(*ast.Call); !call {
		member = int(x.index)
	}
	return Expression{Type{b.concrete(x.typ)}, x.number, x.place, x.borrowed, x.stable, swizzle, member}
}

func builtinParam(param builtin.Param) (lexer.Kind, *checkedType) {
	switch param {
	case builtin.Value:
		return "", nil
	case builtin.MutArena:
		return "mut", arenaType
	case builtin.MutList:
		return "mut", anyList
	case builtin.MutPool:
		return "mut", anyPool
	case builtin.RefPool:
		return "ref", anyPool
	case builtin.RefPoolOrMap:
		return "ref", anyPoolOrMap
	case builtin.MutPoolOrMap:
		return "mut", anyPoolOrMap
	case builtin.MutListOrMap:
		return "mut", anyListOrMap
	case builtin.MutMap:
		return "mut", anyMap
	case builtin.RefUTF8:
		return "ref", nil
	case builtin.RefFloats:
		return "ref", nil
	case builtin.MutFloats:
		return "mut", nil
	default:
		panic("unexpected builtin parameter")
	}
}

func (p *Program) BuiltinParam(b builtin.Function, i int, arg Type) (lexer.Kind, Type) {
	param := b.Param(i)
	mode, typ := builtinParam(param)
	switch {
	case param == builtin.RefUTF8:
		return mode, Type{p.byteSlice}
	case param == builtin.RefFloats || param == builtin.MutFloats:
		return mode, Type{p.floatSlice}
	case mode == "" && b.BorrowString && arg.Kind() == stringKind:
		return "ref", arg
	case typ == anyList || typ == anyPool || typ == anyPoolOrMap || typ == anyListOrMap || typ == anyMap:
		return mode, arg
	default:
		return mode, Type{typ}
	}
}
func IntegerConversionLimits(to, from Type) (low, high bool) {
	return integerConversionLimits(to.t, from.t)
}

// Ungroup strips parentheses from the supplied expression. The result belongs
// to the caller, not to a table in Program.
func Ungroup(e ast.Expr) ast.Expr     { return ungroup(e) }
func FoldedLiteral(n *ast.Unary) bool { return foldedLiteral(n) != nil }
func (t Type) CaseCount() int {
	if t.t.kind == unionKind {
		return len(t.t.cases)
	}
	return 2
}

// Tags are declaration indices, including cases without storage (5.5).
func (p *Program) Payload(t Type, tag int) Type {
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind arrayKind stringKind sliceKind listKind arenaKind distinctKind poolKind mapKind handleKind resourceKind parameterKind laneKind
	switch t.t.kind {
	case unionKind:
		if t.t.generic != nil {
			return Type{t.t.generic.members[tag]}
		}
		return p.Resolve(t.t.cases[tag].Payload)
	case optionKind:
		if tag == 0 {
			return Type{}
		}
		return t.Elem()
	case resultKind:
		if tag == 0 {
			return t.Elem()
		}
		return Type{t.t.errType}
	default:
		panic("unexpected tagged type")
	}
}
