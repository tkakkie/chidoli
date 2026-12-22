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
	HandleKind   = handleKind
	ArenaKind    = arenaKind
	UnionKind    = unionKind
	DistinctKind = distinctKind
	OptionKind   = optionKind
	ResultKind   = resultKind
)

func BoolType() Type { return Type{primitives["bool"]} }

func (t Type) Kind() TypeKind     { return t.t.kind }
func (t Type) Bits() int          { return t.t.bits }
func (t Type) Unsigned() bool     { return t.t.unsigned }
func (t Type) Elem() Type         { return Type{t.t.elem} }
func (t Type) Underlying() Type   { return Type{t.t.underlying()} }
func (t Type) Length() int64      { return t.t.length }
func (t Type) Size() int64        { return t.t.size }
func (t Type) Align() int64       { return t.t.align }
func (t Type) Depth() int         { return t.t.depth }
func (t Type) VectorWidth() int   { return t.t.vectorWidth }
func (t Type) IsPoolStruct() bool { return t.t.poolStruct }
func (t Type) Columns() bool      { return t.t.columns }
func (t Type) Name() string {
	if t.t.kind == unionKind {
		return t.t.union.Name.Text
	}
	return t.t.record.Name.Text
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
func (p *Program) Checks(at lexer.Position) RuntimeChecks {
	checks, planned := p.checks[at]
	if !planned {
		panic(fmt.Sprintf("missing runtime check plan at file %d, line %d, column %d", at.File, at.Line, at.Column))
	}
	return checks
}

func (p *Program) Decl(name string) ast.Decl { return p.names[name] }
func (p *Program) DeclType(d ast.Decl) Type  { return Type{p.records[d]} }
func (p *Program) Resolve(t ast.Type) Type   { return Type{p.types[t]} }
func (p *Program) ByteSlice() Type           { return Type{p.byteSlice} }
func (p *Program) FieldCount(t Type) int     { return len(p.fields[t.t.record]) }
func (p *Program) FieldIndex(t Type, name string) int {
	i, ok := p.fieldIndex[t.t.record][name]
	if !ok {
		panic("missing checked field")
	}
	return i
}
func (p *Program) Field(t Type, i int) (string, Type) {
	f := p.fields[t.t.record][i]
	return f.Name.Text, p.Resolve(f.Type)
}

// ColumnOffsets walks the array layout without retaining per-array offsets.
func (p *Program) ColumnOffsets(t Type) iter.Seq2[string, int64] {
	return func(yield func(string, int64) bool) {
		layout := columnLayout{length: t.Length(), align: 1}
		for _, field := range p.fields[t.Elem().t.record] {
			offset, _ := layout.add(p.Resolve(field.Type).t)
			if !yield(field.Name.Text, offset) {
				return
			}
		}
	}
}
func (p *Program) Global(b *ast.Binding) (Type, Constant) {
	g := p.globals[b]
	return Type{g.typ}, Constant{g.value}
}
func (p *Program) FrameCost(f *ast.Function) int64 { return p.bodyInfo.frameCosts[f] }
func (p *Program) Exits(f *ast.Function) (hasDefer, propagates bool) {
	e := p.bodyInfo.exits[f]
	return e.hasDefer, e.propagates
}
func (p *Program) Binding(b *ast.Binding) Type      { return Type{p.bodyInfo.bindings[b].typ} }
func (p *Program) Counter(f *ast.For) Type          { return Type{p.bodyInfo.counters[f]} }
func (p *Program) PayloadBinding(b *ast.Block) Type { return Type{p.bodyInfo.payloads[b]} }
func (p *Program) CompositeCount() int              { return len(p.bodyInfo.compositeTypes) }
func (p *Program) Composite(i int) Type             { return Type{p.bodyInfo.compositeTypes[i]} }

type PlaceKind uint8

const (
	NotPlace PlaceKind = iota
	OrdinaryPlace
	PoolRowsPlace
	ColumnElementPlace
)

func (k PlaceKind) IsPlace() bool {
	switch k {
	case NotPlace:
		return false
	case OrdinaryPlace, PoolRowsPlace, ColumnElementPlace:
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
}

func (p *Program) Expression(e ast.Expr) Expression {
	x := p.bodyInfo.expressions[ungroup(e).ExprID()]
	if x.typ == nil {
		panic("missing checked expression")
	}
	return Expression{Type{x.typ}, x.number, x.place, x.borrowed, x.stable, x.swizzle}
}

func builtinParam(param builtin.Param, bytes *checkedType) (lexer.Kind, *checkedType) {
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
	case builtin.RefUTF8:
		return "ref", bytes
	default:
		panic("unexpected builtin parameter")
	}
}

func (p *Program) BuiltinParam(b builtin.Function, i int, arg Type) (lexer.Kind, Type) {
	mode, typ := builtinParam(b.Param(i), p.byteSlice)
	switch {
	case mode == "" && b.BorrowString && arg.Kind() == stringKind:
		return "ref", arg
	case typ == anyList || typ == anyPool:
		return mode, arg
	default:
		return mode, Type{typ}
	}
}
func (p *Program) IsConversion(name string) bool { return p.conversionType(name) != nil }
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
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind arrayKind stringKind sliceKind listKind arenaKind distinctKind poolKind handleKind
	switch t.t.kind {
	case unionKind:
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

func (t Type) CaseTag(name string) int {
	if t.t.kind == unionKind {
		return t.t.caseByName[name]
	}
	if name == "None" {
		return 0
	}
	if b := builtin.Lookup(name); b.Op == builtin.Tagged {
		return int(b.Tag)
	}
	panic("unexpected case")
}
