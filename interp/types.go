package interp

import (
	"fmt"
	"sync"
	"sync/atomic"
)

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
	TySoaArray
	TySoaSlice
	TyList
	TyStr
	TyArena
	TyUnion
	TyOption
	TyResult
	TyDistinct
	TyPool
	TyHandle
	TyPoolRows
	TyMap
	TyMapKeys
	TyMapValues
	TySoaColumn
	TyResource
	TyF32x4
	TyF32x8
	TyBoolx4
	TyBoolx8
)

type StructField struct {
	Name   string
	Type   *Type
	Offset int64
}

// UnionCase is one case of a union, Option or Result (5.5, 5.13, 5.14).
// Payload is nil for a case without a payload.
type UnionCase struct {
	Name    string
	Payload *Type
}

type Type struct {
	Kind    TypeKind
	Name    string
	ModName string
	Size    int64
	Align   int64
	Fields  []StructField
	Key     *Type
	Elem    *Type
	Len     int64
	// Cases and PayloadOff describe a union, Option or Result: the tag is
	// 4 bytes at offset 0, every payload starts at PayloadOff (5.5).
	Cases      []UnionCase
	PayloadOff int64
	// Base is the type after `distinct` (5.15).
	Base *Type
	// IsPoolStruct is true for a struct with at least one Pool[T] field (5.9).
	IsPoolStruct bool
	poolFieldIdx []int // field indices of Pool[T] fields when IsPoolStruct is true
	// GenDecl and TypeArgs identify an instantiation of a generic struct or
	// union (24.2).
	GenDecl  any
	TypeArgs []*Type
	instKey  string
	elemKey  string // canonical key of Handle[T]'s element while Elem is deferred

	fieldIndex map[string]int
	caseIndex  map[string]int

	// singleInner is the innermost type below levels with a single part
	// (distinct types, one-field structs, arrays of length 1), or nil if this
	// type is no such level. It is set when the type is made.
	singleInner *Type

	soa atomic.Pointer[soaLayout]
}

var soaLayoutMu sync.Mutex

// maxAlign is the largest alignment of any type (5.5); it is a power of two.
const maxAlign = 8

// alignRem returns n modulo maxAlign for n > 0.
func alignRem(n int64) int64 {
	return n & (maxAlign - 1)
}

// soaLayout holds column offset data once per struct element type (21.2).
// For any length n > 0, column i starts at n*sizePrefix[i] + pad[r][i] and the
// total size is n*sizePrefix[m] + pad[r][m] (m = len(Fields), r = alignRem(n)).
// Every alignment divides maxAlign (5.5), so padding depends only on alignRem(n)
// and is identically zero when alignRem(n) == 0.
type soaLayout struct {
	sizePrefix  []int64
	pad         [maxAlign]atomic.Pointer[[]int64]
	tablesBuilt atomic.Int64
}

func (t *Type) getSoaLayout() *soaLayout {
	if l := t.soa.Load(); l != nil {
		return l
	}
	soaLayoutMu.Lock()
	defer soaLayoutMu.Unlock()
	if l := t.soa.Load(); l != nil {
		return l
	}
	prefix := make([]int64, len(t.Fields)+1)
	var sum int64
	for i, f := range t.Fields {
		prefix[i] = sum
		sum += f.Type.Size
	}
	prefix[len(t.Fields)] = sum
	l := &soaLayout{sizePrefix: prefix}
	l.tablesBuilt.Store(1)
	t.soa.Store(l)
	return l
}

func (t *Type) soaPadFor(l *soaLayout, r int64) []int64 {
	if r == 0 {
		return nil
	}
	if p := l.pad[r].Load(); p != nil {
		return *p
	}
	soaLayoutMu.Lock()
	defer soaLayoutMu.Unlock()
	if p := l.pad[r].Load(); p != nil {
		return *p
	}
	pad := make([]int64, len(t.Fields)+1)
	var off, cumPad int64
	for i, f := range t.Fields {
		aligned := roundUp(off, f.Type.Align)
		cumPad += aligned - off
		pad[i] = cumPad
		off = aligned + r*f.Type.Size
	}
	aligned := roundUp(off, t.Align)
	cumPad += aligned - off
	pad[len(t.Fields)] = cumPad
	l.pad[r].Store(&pad)
	l.tablesBuilt.Add(1)
	return pad
}

// colOffset returns the byte offset of column fi for length n > 0 using pad,
// the padding table for alignRem(n) (nil when alignRem(n) == 0). Passing
// fi == len(Fields) gives the whole size.
func (l *soaLayout) colOffset(pad []int64, n int64, fi int) int64 {
	off := n * l.sizePrefix[fi]
	if pad != nil {
		off += pad[fi]
	}
	return off
}

// SoaColOffset returns the byte offset of column fi in a soa [length]t layout (21.2).
func (t *Type) SoaColOffset(length int64, fi int) int64 {
	if length == 0 {
		return int64(fi)
	}
	l := t.getSoaLayout()
	return l.colOffset(t.soaPadFor(l, alignRem(length)), length, fi)
}

func (t *Type) soaLayoutTables() int64 {
	if l := t.soa.Load(); l != nil {
		return l.tablesBuilt.Load()
	}
	return 0
}

// nameIndexMin is the smallest field or case count for which Type builds a
// name-to-index map; smaller types keep the linear scan.
const nameIndexMin = 16

var (
	TypeI8     = &Type{Kind: TyI8, Name: "i8", Size: 1, Align: 1}
	TypeI16    = &Type{Kind: TyI16, Name: "i16", Size: 2, Align: 2}
	TypeI32    = &Type{Kind: TyI32, Name: "i32", Size: 4, Align: 4}
	TypeI64    = &Type{Kind: TyI64, Name: "i64", Size: 8, Align: 8}
	TypeU8     = &Type{Kind: TyU8, Name: "u8", Size: 1, Align: 1}
	TypeU16    = &Type{Kind: TyU16, Name: "u16", Size: 2, Align: 2}
	TypeU32    = &Type{Kind: TyU32, Name: "u32", Size: 4, Align: 4}
	TypeU64    = &Type{Kind: TyU64, Name: "u64", Size: 8, Align: 8}
	TypeF32    = &Type{Kind: TyF32, Name: "f32", Size: 4, Align: 4}
	TypeF64    = &Type{Kind: TyF64, Name: "f64", Size: 8, Align: 8}
	TypeBool   = &Type{Kind: TyBool, Name: "bool", Size: 1, Align: 1}
	TypeStr    = &Type{Kind: TyStr, Name: "str", Size: 16, Align: 1}
	TypeArena  = &Type{Kind: TyArena, Name: "Arena", Size: 0, Align: 1}
	TypeF32x4  = &Type{Kind: TyF32x4, Name: "f32x4", Size: 16, Align: 4, Elem: TypeF32, Len: 4}
	TypeF32x8  = &Type{Kind: TyF32x8, Name: "f32x8", Size: 32, Align: 4, Elem: TypeF32, Len: 8}
	TypeBoolx4 = &Type{Kind: TyBoolx4, Name: "boolx4", Size: 16, Align: 4, Elem: TypeBool, Len: 4}
	TypeBoolx8 = &Type{Kind: TyBoolx8, Name: "boolx8", Size: 32, Align: 4, Elem: TypeBool, Len: 8}

	TypeVec2 = ComputeStructLayout("Vec2", []StructField{
		{Name: "x", Type: TypeF32},
		{Name: "y", Type: TypeF32},
	})
	TypeVec3 = ComputeStructLayout("Vec3", []StructField{
		{Name: "x", Type: TypeF32},
		{Name: "y", Type: TypeF32},
		{Name: "z", Type: TypeF32},
	})
	TypeVec4 = ComputeStructLayout("Vec4", []StructField{
		{Name: "x", Type: TypeF32},
		{Name: "y", Type: TypeF32},
		{Name: "z", Type: TypeF32},
		{Name: "w", Type: TypeF32},
	})
)

var vectorTypes = map[string]*Type{
	"Vec2": TypeVec2,
	"Vec3": TypeVec3,
	"Vec4": TypeVec4,
}

func VectorType(name string) *Type {
	return vectorTypes[name]
}

func VectorTypeOfLen(n int) *Type {
	switch n {
	case 2:
		return TypeVec2
	case 3:
		return TypeVec3
	case 4:
		return TypeVec4
	default:
		panic(fmt.Sprintf("unexpected vector length: %d", n))
	}
}

func (t *Type) IsVector() bool {
	return t == TypeVec2 || t == TypeVec3 || t == TypeVec4
}

var lanesAndMaskTypes = map[string]*Type{
	"f32x4":  TypeF32x4,
	"f32x8":  TypeF32x8,
	"boolx4": TypeBoolx4,
	"boolx8": TypeBoolx8,
}

func LanesOrMaskType(name string) *Type {
	return lanesAndMaskTypes[name]
}

func (t *Type) IsLanes() bool {
	return t.Kind == TyF32x4 || t.Kind == TyF32x8
}

func (t *Type) IsMask() bool {
	return t.Kind == TyBoolx4 || t.Kind == TyBoolx8
}

func (t *Type) IsLanesOrMask() bool {
	return t.IsLanes() || t.IsMask()
}

func (t *Type) MaskType() *Type {
	switch t.Kind {
	case TyF32x4:
		return TypeBoolx4
	case TyF32x8:
		return TypeBoolx8
	default:
		panic(fmt.Sprintf("MaskType on non-lanes type kind: %d", t.Kind))
	}
}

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
	var inner *Type
	if length == 1 {
		inner = unwrapSingle(elem)
	}
	return &Type{Kind: TyArray, Elem: elem, Len: length, Size: length * elem.Size, Align: elem.Align, singleInner: inner}
}

func NewSliceType(elem *Type) *Type {
	return &Type{Kind: TySlice, Elem: elem, Size: 16, Align: 1}
}

func NewSoaArrayType(elem *Type, length int64) *Type {
	if length == 0 {
		return &Type{
			Kind:  TySoaArray,
			Elem:  elem,
			Len:   0,
			Size:  int64(len(elem.Fields)),
			Align: 1,
		}
	}
	l := elem.getSoaLayout()
	size := l.colOffset(elem.soaPadFor(l, alignRem(length)), length, len(elem.Fields))
	return &Type{
		Kind:  TySoaArray,
		Elem:  elem,
		Len:   length,
		Size:  size,
		Align: elem.Align,
	}
}

func NewSoaSliceType(elem *Type) *Type {
	return &Type{Kind: TySoaSlice, Elem: elem, Size: 16, Align: 1}
}

func NewListType(elem *Type) *Type {
	return &Type{Kind: TyList, Elem: elem, Size: 24, Align: 1}
}

func NewPoolType(elem *Type) *Type {
	return &Type{Kind: TyPool, Elem: elem, Size: 40, Align: 8}
}

func NewHandleType(elem *Type) *Type {
	return &Type{Kind: TyHandle, Elem: elem, Size: 12, Align: 4}
}

func NewPoolRowsType(elem *Type) *Type {
	return &Type{Kind: TyPoolRows, Elem: elem, Size: 0, Align: 1}
}

func NewMapType(key, val *Type) *Type {
	return &Type{Kind: TyMap, Name: "Map", Key: key, Elem: val, Size: 40, Align: 8}
}

func NewMapKeysType(key *Type) *Type {
	return &Type{Kind: TyMapKeys, Elem: key, Size: 0, Align: 1}
}

func NewMapValuesType(val *Type) *Type {
	return &Type{Kind: TyMapValues, Elem: val, Size: 0, Align: 1}
}

func NewSoaColumnType(elem *Type) *Type {
	return &Type{Kind: TySoaColumn, Elem: elem, Size: 0, Align: 1}
}

func roundUp(n, align int64) int64 {
	if rem := n % align; rem != 0 {
		return n + align - rem
	}
	return n
}

func ComputeStructLayout(name string, fields []StructField) *Type {
	var offset int64
	var align int64 = 1
	var isPoolStruct bool
	var poolFieldIdx []int
	var fieldIndex map[string]int
	if len(fields) >= nameIndexMin {
		fieldIndex = make(map[string]int, len(fields))
	}
	laid := make([]StructField, len(fields))
	for i, f := range fields {
		if f.Type.Kind == TyPool {
			isPoolStruct = true
			poolFieldIdx = append(poolFieldIdx, i)
		}
		a := f.Type.Align
		if a > align {
			align = a
		}
		offset = roundUp(offset, a)
		laid[i] = StructField{Name: f.Name, Type: f.Type, Offset: offset}
		offset += f.Type.Size
		if fieldIndex != nil {
			if _, exists := fieldIndex[f.Name]; !exists {
				fieldIndex[f.Name] = i
			}
		}
	}
	var singleInner *Type
	if len(laid) == 1 {
		singleInner = unwrapSingle(laid[0].Type)
	}
	return &Type{
		Kind:         TyStruct,
		Name:         name,
		Size:         roundUp(offset, align),
		Align:        align,
		Fields:       laid,
		IsPoolStruct: isPoolStruct,
		poolFieldIdx: poolFieldIdx,
		fieldIndex:   fieldIndex,
		singleInner:  singleInner,
	}
}

// newTaggedType lays out a union, Option or Result as 5.5 says: a 4-byte tag,
// then every payload at the first offset from 4 on that is a multiple of the
// largest payload alignment.
func newTaggedType(kind TypeKind, name string, cases []UnionCase) *Type {
	var payAlign, paySize int64 = 1, 0
	hasPayload := false
	var caseIndex map[string]int
	if len(cases) >= nameIndexMin {
		caseIndex = make(map[string]int, len(cases))
	}
	for i, c := range cases {
		if caseIndex != nil {
			if _, exists := caseIndex[c.Name]; !exists {
				caseIndex[c.Name] = i
			}
		}
		if c.Payload == nil {
			continue
		}
		hasPayload = true
		payAlign = max(payAlign, c.Payload.Align)
		paySize = max(paySize, c.Payload.Size)
	}
	align := max(4, payAlign)
	off := roundUp(4, payAlign)
	size := int64(4)
	if hasPayload {
		size = off + paySize
	}
	return &Type{
		Kind:       kind,
		Name:       name,
		Size:       roundUp(size, align),
		Align:      align,
		Cases:      cases,
		PayloadOff: off,
		caseIndex:  caseIndex,
	}
}

func NewUnionType(name string, cases []UnionCase) *Type {
	return newTaggedType(TyUnion, name, cases)
}

// NewOptionType is laid out as a union with the cases None and Some(T).
func NewOptionType(elem *Type) *Type {
	t := newTaggedType(TyOption, "Option", []UnionCase{{Name: "None"}, {Name: "Some", Payload: elem}})
	t.Elem = elem
	return t
}

// NewResultType is laid out as a union with the cases Ok(T) and Err(E).
func NewResultType(ok, err *Type) *Type {
	return newTaggedType(TyResult, "Result", []UnionCase{{Name: "Ok", Payload: ok}, {Name: "Err", Payload: err}})
}

func NewDistinctType(name string, base *Type) *Type {
	return &Type{Kind: TyDistinct, Name: name, Size: base.Size, Align: base.Align, Base: base, singleInner: unwrapSingle(base)}
}

func NewResourceType(name, modName string) *Type {
	return &Type{Kind: TyResource, Name: name, ModName: modName, Size: 8, Align: 8}
}

// IsResourceType reports whether t is a resource R, Option[R], or Result[R, E] (26.1).
func (t *Type) IsResourceType() bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case TyResource:
		return true
	case TyOption:
		return t.Elem != nil && t.Elem.Kind == TyResource
	case TyResult:
		return len(t.Cases) > 0 && t.Cases[0].Payload != nil && t.Cases[0].Payload.Kind == TyResource
	default:
		return false
	}
}

// Prim returns the base type of a distinct type, which sets how its values are
// stored and computed (5.15), and t itself for every other type.
func (t *Type) Prim() *Type {
	if t.Kind == TyDistinct {
		return t.Base
	}
	return t
}

// storage is how a value of a type is held, apart from what the type is.
type storage int

const (
	// storeScalar: Value.u, stored in Size bytes, little endian; signed
	// integers are sign-extended when read.
	storeScalar storage = iota + 1
	// storeBytes: Value.ref is a []byte of exactly Size bytes.
	storeBytes
	// storeRef: Value.ref is a *sliceView, *listHeader, *strView or
	// *arenaObj; nothing is stored in bytes.
	storeRef
)

func (t *Type) storage() storage {
	switch t.Kind {
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyResource:
		return storeScalar
	case TyStruct:
		if t.IsPoolStruct {
			return storeRef
		}
		return storeBytes
	case TyArray, TySoaArray, TyUnion, TyOption, TyResult, TyHandle, TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		return storeBytes
	case TySlice, TySoaSlice, TyList, TyStr, TyArena, TyPool, TyPoolRows, TyMap, TyMapKeys, TyMapValues, TySoaColumn:
		return storeRef
	case TyDistinct:
		return t.Base.storage()
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

type numClass uint8

const (
	numNone numClass = iota
	numSigned
	numUnsigned
	numFloat
)

func (t *Type) numClass() numClass {
	switch t.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		return numSigned
	case TyU8, TyU16, TyU32, TyU64:
		return numUnsigned
	case TyF32, TyF64:
		return numFloat
	case TyBool, TyStruct, TyArray, TySlice, TySoaArray, TySoaSlice, TyList, TyStr, TyArena,
		TyUnion, TyOption, TyResult, TyPool, TyHandle, TyPoolRows, TyMap, TyMapKeys, TyMapValues, TySoaColumn, TyResource,
		TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		return numNone
	case TyDistinct:
		return t.Base.numClass()
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) IsSigned() bool   { return t.numClass() == numSigned }
func (t *Type) IsUnsigned() bool { return t.numClass() == numUnsigned }

func (t *Type) IsInt() bool {
	return t.IsSigned() || t.IsUnsigned()
}

func (t *Type) IsFloat() bool { return t.numClass() == numFloat }

// IsNumeric includes a distinct type with a numeric base type (5.15).
func (t *Type) IsNumeric() bool {
	return t.IsInt() || t.IsFloat()
}

func (t *Type) IsView() bool {
	switch t.Kind {
	case TySlice, TySoaSlice, TyList, TyStr, TyMap:
		return true
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStruct, TyArray, TySoaArray, TyArena,
		TyUnion, TyOption, TyResult, TyDistinct, TyPool, TyHandle, TyPoolRows, TyMapKeys, TyMapValues, TySoaColumn, TyResource,
		TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

// isRowsView reports a pool.rows, map.keys or map.values pseudo-place (20.1, 25.2).
func (t *Type) isRowsView() bool {
	return t.Kind == TyPoolRows || t.Kind == TyMapKeys || t.Kind == TyMapValues
}

// IsMapKey reports whether t is a valid key type for Map[K, V] (25.1).
func (t *Type) IsMapKey() bool {
	p := t.Prim()
	return p.IsInt() || p.Kind == TyBool || t.Kind == TyHandle
}

// isIndexable reports whether a type can be indexed and has .len (arrays,
// slices, column arrays and slices, lists, strings, pool rows, and map rows).
func (t *Type) isIndexable() bool {
	switch t.Kind {
	case TyArray, TySlice, TySoaArray, TySoaSlice, TyList, TyStr, TyPoolRows, TyMapKeys, TyMapValues:
		return true
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool,
		TyStruct, TyArena, TyUnion, TyOption, TyResult, TyDistinct, TyPool, TyHandle, TyMap, TySoaColumn, TyResource,
		TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

// IsManaged reports a Pool[T] or a struct with a Pool[T] field (5.9).
func (t *Type) IsManaged() bool {
	return t.Kind == TyPool || (t.Kind == TyStruct && t.IsPoolStruct)
}

// IsNoCopy reports a view, an arena, a managed type or a resource type (5.9, 9.6, 26.1).
func (t *Type) IsNoCopy() bool {
	return t.IsView() || t.Kind == TyArena || t.IsManaged() || t.IsResourceType()
}

// Equal reports whether t and other denote the same Chidoli type.
func (t *Type) Equal(other *Type) bool {
	if t == other {
		return true
	}
	if t == nil || other == nil || t.Kind != other.Kind {
		return false
	}
	switch t.Kind {
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStr, TyArena,
		TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		return true
	case TyStruct, TyUnion:
		if t.GenDecl != nil && t.GenDecl == other.GenDecl && len(t.TypeArgs) == len(other.TypeArgs) {
			for i := range t.TypeArgs {
				if !t.TypeArgs[i].Equal(other.TypeArgs[i]) {
					return false
				}
			}
			return true
		}
		return false
	case TyDistinct, TyResource:
		return false
	case TyArray, TySoaArray:
		return t.Len == other.Len && t.Elem.Equal(other.Elem)
	case TySlice, TySoaSlice, TyList, TyOption, TyPool, TyHandle, TyPoolRows, TyMapKeys, TyMapValues, TySoaColumn:
		return t.Elem.Equal(other.Elem)
	case TyMap:
		return t.Key.Equal(other.Key) && t.Elem.Equal(other.Elem)
	case TyResult:
		return t.Cases[0].Payload.Equal(other.Cases[0].Payload) && t.Cases[1].Payload.Equal(other.Cases[1].Payload)
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

// IsTagged reports a union, Option or Result.
func (t *Type) IsTagged() bool {
	switch t.Kind {
	case TyUnion, TyOption, TyResult:
		return true
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStruct, TyArray, TySoaArray,
		TySlice, TySoaSlice, TyList, TyStr, TyArena, TyDistinct, TyPool, TyHandle, TyPoolRows, TyMap, TyMapKeys, TyMapValues, TySoaColumn, TyResource,
		TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		return false
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", t.Kind))
	}
}

func (t *Type) BitWidth() uint {
	switch t.Prim().Kind {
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
	switch t.Prim().Kind {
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
	switch t.Prim().Kind {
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
	switch t.Prim().Kind {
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
	if t.fieldIndex != nil {
		if i, ok := t.fieldIndex[name]; ok {
			return i
		}
		return -1
	}
	for i, f := range t.Fields {
		if f.Name == name {
			return i
		}
	}
	return -1
}

// CaseIndex is the number of a case of a union, Option or Result, or -1.
func (t *Type) CaseIndex(name string) int {
	if t.caseIndex != nil {
		if i, ok := t.caseIndex[name]; ok {
			return i
		}
		return -1
	}
	for i, c := range t.Cases {
		if c.Name == name {
			return i
		}
	}
	return -1
}
