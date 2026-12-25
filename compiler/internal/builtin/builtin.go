// Package builtin describes the built-in types and functions recognized by the compiler.
package builtin

import (
	"regexp"

	"github.com/tkakkie/chidoli/compiler/ast"
)

var SnakeName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// Importable checks whether an import can bind a spelling in an empty scope.
func Importable(name string) bool {
	return !Predeclared(name) && SnakeName.MatchString(name)
}

type Operation uint8

const (
	Unknown Operation = iota
	Tagged
	OptionOr
	Checked
	Saturating
	Wrapping
	Negate
	Shift
	Print
	Assert
	Select
	Copy
	Zeroed
	Filled
	Clock
	AllocateZeroed
	AllocateFilled
	AllocateList
	AllocatePool
	AllocateMap
	PoolElement
	Get
	PoolSet
	Remove
	PoolIndex
	MapPut
	Append
	Clear
	CopyString
	IsUTF8
	Dot
	Cross
	Sqrt
	LaneLoad
	LaneStore
	MaskReduce
)

type Param uint8

const (
	Value Param = iota
	MutArena
	MutList
	MutPool
	RefPool
	RefPoolOrMap
	MutPoolOrMap
	MutListOrMap
	MutMap
	RefUTF8
	RefFloats
	MutFloats
)

type Allocation uint8

const (
	NoAllocation Allocation = iota + 1
	TakesMemory
)

type Function struct {
	Allocation    Allocation
	Operator      string // Arithmetic operator or runtime helper suffix.
	Op            Operation
	Arity         uint8
	Params        [2]Param // Further parameters are passed by value.
	Constant      bool
	NoResult      bool
	ValueContext  bool // Preserve the expected type when defaulting a value.
	BorrowString  bool // Borrow string arguments and pass other arguments by value.
	ReuseArgSlot  bool // The argument's temporary also holds the result.
	PreservesRows bool
	Option        bool // Tagged constructor returns an Option.
	Tag           uint8
	Lanes         uint8
}

var functions = map[string]Function{
	"Some":           {Allocation: NoAllocation, Op: Tagged, Arity: 1, Constant: true, Option: true, Tag: 1},
	"Ok":             {Allocation: NoAllocation, Op: Tagged, Arity: 1, Constant: true},
	"Err":            {Allocation: NoAllocation, Op: Tagged, Arity: 1, Constant: true, Tag: 1},
	"ok_or":          {Allocation: NoAllocation, Op: OptionOr, Arity: 2},
	"checked_add":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "add"},
	"checked_sub":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "sub"},
	"checked_mul":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "mul"},
	"checked_div":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "div"},
	"checked_rem":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "rem"},
	"saturating_add": {Allocation: NoAllocation, Op: Saturating, Arity: 2, Operator: "add"},
	"saturating_sub": {Allocation: NoAllocation, Op: Saturating, Arity: 2, Operator: "sub"},
	"saturating_mul": {Allocation: NoAllocation, Op: Saturating, Arity: 2, Operator: "mul"},
	"print":          {Allocation: NoAllocation, Op: Print, Arity: 1, NoResult: true, BorrowString: true},
	"assert":         {Allocation: NoAllocation, Op: Assert, Arity: 1, NoResult: true},
	"select":         {Allocation: NoAllocation, Op: Select, Arity: 3},
	"copy":           {Allocation: NoAllocation, Op: Copy, Arity: 1, Constant: true, ReuseArgSlot: true},
	"zeroed":         {Allocation: NoAllocation, Op: Zeroed, Constant: true, ValueContext: true},
	"filled":         {Allocation: NoAllocation, Op: Filled, Arity: 1, Constant: true, ValueContext: true},
	"clock_ns":       {Allocation: NoAllocation, Op: Clock},
	"wrapping_add":   {Allocation: NoAllocation, Op: Wrapping, Arity: 2, Operator: "+"},
	"wrapping_sub":   {Allocation: NoAllocation, Op: Wrapping, Arity: 2, Operator: "-"},
	"wrapping_mul":   {Allocation: NoAllocation, Op: Wrapping, Arity: 2, Operator: "*"},
	"wrapping_neg":   {Allocation: NoAllocation, Op: Negate, Arity: 1},
	"wrapping_shl":   {Allocation: NoAllocation, Op: Shift, Arity: 2},
	"alloc_zeroed":   {Allocation: TakesMemory, Op: AllocateZeroed, Arity: 2, Params: [2]Param{MutArena}},
	"alloc_filled":   {Allocation: TakesMemory, Op: AllocateFilled, Arity: 3, Params: [2]Param{MutArena}},
	"alloc_list":     {Allocation: TakesMemory, Op: AllocateList, Arity: 2, Params: [2]Param{MutArena}},
	"alloc_pool":     {Allocation: TakesMemory, Op: AllocatePool, Arity: 2, Params: [2]Param{MutArena}},
	"alloc_map":      {Allocation: TakesMemory, Op: AllocateMap, Arity: 2, Params: [2]Param{MutArena}},
	"insert":         {Allocation: NoAllocation, Op: PoolElement, Arity: 2, Params: [2]Param{MutPool}},
	"get":            {Allocation: NoAllocation, Op: Get, Arity: 2, Params: [2]Param{RefPoolOrMap}},
	"set":            {Allocation: NoAllocation, Op: PoolSet, Arity: 3, PreservesRows: true, Params: [2]Param{MutPool}},
	"remove":         {Allocation: NoAllocation, Op: Remove, Arity: 2, Params: [2]Param{MutPoolOrMap}},
	"put":            {Allocation: NoAllocation, Op: MapPut, Arity: 3, Params: [2]Param{MutMap}},
	"handle_at":      {Allocation: NoAllocation, Op: PoolIndex, Arity: 2, Params: [2]Param{RefPool}},
	"append":         {Allocation: NoAllocation, Op: Append, Arity: 2, NoResult: true, Params: [2]Param{MutList}},
	"clear":          {Allocation: NoAllocation, Op: Clear, Arity: 1, NoResult: true, Params: [2]Param{MutListOrMap}},
	"copy_string":    {Allocation: TakesMemory, Op: CopyString, Arity: 2, Params: [2]Param{MutArena, RefUTF8}},
	"is_utf8":        {Allocation: NoAllocation, Op: IsUTF8, Arity: 1, Params: [2]Param{RefUTF8}},
	"dot":            {Allocation: NoAllocation, Op: Dot, Arity: 2},
	"cross":          {Allocation: NoAllocation, Op: Cross, Arity: 2},
	"sqrt":           {Allocation: NoAllocation, Op: Sqrt, Arity: 1},
	"load4":          {Allocation: NoAllocation, Op: LaneLoad, Arity: 2, Lanes: 4, Params: [2]Param{RefFloats}},
	"load8":          {Allocation: NoAllocation, Op: LaneLoad, Arity: 2, Lanes: 8, Params: [2]Param{RefFloats}},
	"store4":         {Allocation: NoAllocation, Op: LaneStore, Arity: 3, Lanes: 4, Params: [2]Param{MutFloats}, NoResult: true},
	"store8":         {Allocation: NoAllocation, Op: LaneStore, Arity: 3, Lanes: 8, Params: [2]Param{MutFloats}, NoResult: true},
	"any_of":         {Allocation: NoAllocation, Op: MaskReduce, Arity: 1, Operator: "|"},
	"all_of":         {Allocation: NoAllocation, Op: MaskReduce, Arity: 1, Operator: "&"},
	"count_of":       {Allocation: NoAllocation, Op: MaskReduce, Arity: 1, Operator: "+"},
}

// Lookup returns a function with operation Unknown for an undeclared name.
func Lookup(name string) Function { return functions[name] }

func (f Function) Param(i int) Param {
	if i >= len(f.Params) {
		return Value
	}
	return f.Params[i]
}

type Type struct {
	Primitive   bool
	VectorWidth int
	Lanes       int64
	Mask        bool
	Arity       int  // Required type arguments.
	StoresArgs  bool // Type arguments contribute to the enclosing layout.
}

var Types = map[string]Type{
	"bool":         {Primitive: true},
	"i8":           {Primitive: true},
	"i16":          {Primitive: true},
	"i32":          {Primitive: true},
	"i64":          {Primitive: true},
	"u8":           {Primitive: true},
	"u16":          {Primitive: true},
	"u32":          {Primitive: true},
	"u64":          {Primitive: true},
	"f32":          {Primitive: true},
	"f64":          {Primitive: true},
	"Vec2":         {VectorWidth: 2},
	"Vec3":         {VectorWidth: 3},
	"Vec4":         {VectorWidth: 4},
	"f32x4":        {Lanes: 4},
	"f32x8":        {Lanes: 8},
	"boolx4":       {Lanes: 4, Mask: true},
	"boolx8":       {Lanes: 8, Mask: true},
	ast.StringName: {},
	ast.ArenaName:  {},
	ast.ListName:   {Arity: 1},
	ast.OptionName: {Arity: 1, StoresArgs: true},
	ast.ResultName: {Arity: 2, StoresArgs: true},
	ast.PoolName:   {Arity: 1},
	ast.HandleName: {Arity: 1},
	ast.MapName:    {Arity: 2},
}

func Predeclared(name string) bool {
	_, isType := Types[name]
	return isType || name == "None" || Lookup(name).Op != Unknown
}
