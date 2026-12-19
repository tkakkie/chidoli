package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Type and Constant are comparable handles. Copies preserve identity without
// exposing a pointer through which the underlying object could be replaced.
// The zero values denote an absent type or constant.
type Type struct{ t *checkedType }
type Constant struct{ v *value }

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
	ArenaKind    = arenaKind
	UnionKind    = unionKind
	DistinctKind = distinctKind
	OptionKind   = optionKind
	ResultKind   = resultKind
)

func BoolType() Type { return Type{primitives["bool"]} }

func (t Type) Kind() typeKind   { return t.t.kind }
func (t Type) Bits() int        { return t.t.bits }
func (t Type) Unsigned() bool   { return t.t.unsigned }
func (t Type) Elem() Type       { return Type{t.t.elem} }
func (t Type) Underlying() Type { return Type{t.t.underlying()} }
func (t Type) Length() int64    { return t.t.length }
func (t Type) Size() int64      { return t.t.size }
func (t Type) Align() int64     { return t.t.align }
func (t Type) Depth() int       { return t.t.depth }
func (t Type) Name() string {
	if t.t.kind == unionKind {
		return t.t.union.Name.Text
	}
	return t.t.record.Name.Text
}

func (v Constant) IsZero() bool { return v.v.isZero() }
func (v Constant) Tag() int     { return v.v.tag }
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

func (p *Program) Checks(at lexer.Position) runtimeChecks { return p.checks[at] }
func (p *Program) DeclType(d ast.Decl) Type               { return Type{p.records[d]} }
func (p *Program) Resolve(t ast.Type) Type                { return Type{p.types[t]} }
func (p *Program) ByteSlice() Type                        { return Type{p.byteSlice} }
func (p *Program) FieldCount(t Type) int                  { return len(p.fields[t.t.record]) }
func (p *Program) Field(t Type, i int) (string, Type) {
	f := p.fields[t.t.record][i]
	return f.Name.Text, p.Resolve(f.Type)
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

// Expression is a copy of the facts used to evaluate an expression. Number
// holds integer bits or a rounded float encoded as float64.
type Expression struct {
	Type            Type
	Number          uint64
	Place, Borrowed bool
}

func (p *Program) Expression(e ast.Expr) Expression {
	x := p.bodyInfo.expressions[ungroup(e).ExprID()]
	if x.typ == nil {
		panic("missing checked expression")
	}
	return Expression{Type{x.typ}, x.number, x.place, x.borrowed}
}

func (p *Program) MainPosition() lexer.Position { return p.names["main"].(*ast.Function).Name.Position }

// Parameters provides indexed access without exposing the parameter slice.
type Parameters struct{ params []ast.Member }

func (p *Program) Callee(name string) (params Parameters, external, ok bool) {
	decl := p.names[name]
	if f, ok := decl.(*ast.Function); ok {
		return Parameters{f.Params}, false, true
	}
	if e, ok := decl.(*ast.Extern); ok {
		return Parameters{e.Params}, true, true
	}
	return Parameters{}, false, false
}
func (p *Program) Parameter(params Parameters, i int) (string, lexer.Kind, Type) {
	a := &params.params[i]
	if a.Mode.Kind == "" {
		return a.Name.Text, "", Type{}
	}
	return a.Name.Text, a.Mode.Kind, p.Resolve(a.Type)
}
func (p *Program) BuiltinParam(name string, i int, arg Type) (lexer.Kind, Type) {
	b := builtins[name]
	a := b.param(i)
	switch {
	case a.utf8Bytes:
		return a.mode, p.ByteSlice()
	case a.mode == "" && b.borrowString && arg.Kind() == stringKind:
		return "ref", arg
	case a.typ == anyList:
		return a.mode, arg
	default:
		return a.mode, Type{a.typ}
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
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind arrayKind stringKind sliceKind listKind arenaKind distinctKind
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
	switch name {
	case "None", "Ok":
		return 0
	case "Some", "Err":
		return 1
	default:
		panic("unexpected case")
	}
}
