package interp

import "fmt"

type TypeKind int

const (
	TyI8 TypeKind = iota
	TyI16
	TyI32
	TyI64
	TyU8
	TyU16
	TyU32
	TyU64
	TyF32
	TyF64
	TyBool
	TyStruct
	TyArray
	TySlice
	TyList
	TyStr
	TyArena
)

type StructField struct {
	Name   string
	Type   *Type
	Offset int64
}

type Type struct {
	Kind   TypeKind
	Name   string
	Size   int64
	Align  int64
	Fields []StructField
	Elem   *Type
	Len    int64
}

var (
	TypeI8    = &Type{Kind: TyI8, Name: "i8", Size: 1, Align: 1}
	TypeI16   = &Type{Kind: TyI16, Name: "i16", Size: 2, Align: 2}
	TypeI32   = &Type{Kind: TyI32, Name: "i32", Size: 4, Align: 4}
	TypeI64   = &Type{Kind: TyI64, Name: "i64", Size: 8, Align: 8}
	TypeU8    = &Type{Kind: TyU8, Name: "u8", Size: 1, Align: 1}
	TypeU16   = &Type{Kind: TyU16, Name: "u16", Size: 2, Align: 2}
	TypeU32   = &Type{Kind: TyU32, Name: "u32", Size: 4, Align: 4}
	TypeU64   = &Type{Kind: TyU64, Name: "u64", Size: 8, Align: 8}
	TypeF32   = &Type{Kind: TyF32, Name: "f32", Size: 4, Align: 4}
	TypeF64   = &Type{Kind: TyF64, Name: "f64", Size: 8, Align: 8}
	TypeBool  = &Type{Kind: TyBool, Name: "bool", Size: 1, Align: 1}
	TypeStr   = &Type{Kind: TyStr, Name: "str", Size: 16, Align: 1}
	TypeArena = &Type{Kind: TyArena, Name: "Arena", Size: 0, Align: 1}
)

var primitiveTypes = map[string]*Type{
	"i8":   TypeI8,
	"i16":  TypeI16,
	"i32":  TypeI32,
	"i64":  TypeI64,
	"u8":   TypeU8,
	"u16":  TypeU16,
	"u32":  TypeU32,
	"u64":  TypeU64,
	"f32":  TypeF32,
	"f64":  TypeF64,
	"bool": TypeBool,
}

func PrimitiveType(name string) *Type {
	return primitiveTypes[name]
}

func NewArrayType(elem *Type, length int64) *Type {
	if length == 0 {
		return &Type{Kind: TyArray, Elem: elem, Len: 0, Size: 1, Align: 1}
	}
	return &Type{Kind: TyArray, Elem: elem, Len: length, Size: length * elem.Size, Align: elem.Align}
}

func NewSliceType(elem *Type) *Type {
	return &Type{Kind: TySlice, Elem: elem, Size: 16, Align: 1}
}

func NewListType(elem *Type) *Type {
	return &Type{Kind: TyList, Elem: elem, Size: 24, Align: 1}
}

func ComputeStructLayout(name string, fields []StructField) *Type {
	var offset int64
	var maxAlign int64 = 1
	laid := make([]StructField, len(fields))
	for i, f := range fields {
		a := f.Type.Align
		if a > maxAlign {
			maxAlign = a
		}
		if rem := offset % a; rem != 0 {
			offset += a - rem
		}
		laid[i] = StructField{Name: f.Name, Type: f.Type, Offset: offset}
		offset += f.Type.Size
	}
	if rem := offset % maxAlign; rem != 0 {
		offset += maxAlign - rem
	}
	return &Type{Kind: TyStruct, Name: name, Size: offset, Align: maxAlign, Fields: laid}
}

func (t *Type) IsSigned() bool {
	switch t.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		return true
	case TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStruct, TyArray, TySlice, TyList, TyStr, TyArena:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) IsUnsigned() bool {
	switch t.Kind {
	case TyU8, TyU16, TyU32, TyU64:
		return true
	case TyI8, TyI16, TyI32, TyI64, TyF32, TyF64, TyBool, TyStruct, TyArray, TySlice, TyList, TyStr, TyArena:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) IsInt() bool {
	return t.IsSigned() || t.IsUnsigned()
}

func (t *Type) IsFloat() bool {
	switch t.Kind {
	case TyF32, TyF64:
		return true
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyBool, TyStruct, TyArray, TySlice, TyList, TyStr, TyArena:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) IsNumeric() bool {
	return t.IsInt() || t.IsFloat()
}

func (t *Type) IsComposite() bool {
	switch t.Kind {
	case TyStruct, TyArray:
		return true
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TySlice, TyList, TyStr, TyArena:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) IsView() bool {
	switch t.Kind {
	case TySlice, TyList, TyStr:
		return true
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStruct, TyArray, TyArena:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) IsValue() bool {
	switch t.Kind {
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStruct, TyArray:
		return true
	case TySlice, TyList, TyStr, TyArena:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) BitWidth() uint {
	switch t.Kind {
	case TyI8, TyU8:
		return 8
	case TyI16, TyU16:
		return 16
	case TyI32, TyU32:
		return 32
	case TyI64, TyU64:
		return 64
	default:
		panic(fmt.Sprintf("BitWidth on non-integer type kind: %d", t.Kind))
	}
}

func (t *Type) MinSigned() int64 {
	switch t.Kind {
	case TyI8:
		return -128
	case TyI16:
		return -32768
	case TyI32:
		return -2147483648
	case TyI64:
		return -9223372036854775808
	default:
		panic(fmt.Sprintf("MinSigned on non-signed type kind: %d", t.Kind))
	}
}

func (t *Type) MaxSigned() int64 {
	switch t.Kind {
	case TyI8:
		return 127
	case TyI16:
		return 32767
	case TyI32:
		return 2147483647
	case TyI64:
		return 9223372036854775807
	default:
		panic(fmt.Sprintf("MaxSigned on non-signed type kind: %d", t.Kind))
	}
}

func (t *Type) MaxUnsigned() uint64 {
	switch t.Kind {
	case TyU8:
		return 0xFF
	case TyU16:
		return 0xFFFF
	case TyU32:
		return 0xFFFFFFFF
	case TyU64:
		return 0xFFFFFFFFFFFFFFFF
	default:
		panic(fmt.Sprintf("MaxUnsigned on non-unsigned type kind: %d", t.Kind))
	}
}

func (t *Type) FieldIndex(name string) int {
	for i, f := range t.Fields {
		if f.Name == name {
			return i
		}
	}
	return -1
}
