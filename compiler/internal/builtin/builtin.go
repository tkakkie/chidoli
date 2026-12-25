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
)

type Function struct {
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
}

var functions = map[string]Function{
	"Some":           {Op: Tagged, Arity: 1, Constant: true, Option: true, Tag: 1},
	"Ok":             {Op: Tagged, Arity: 1, Constant: true},
	"Err":            {Op: Tagged, Arity: 1, Constant: true, Tag: 1},
	"ok_or":          {Op: OptionOr, Arity: 2},
	"checked_add":    {Op: Checked, Arity: 2, Operator: "add"},
	"checked_sub":    {Op: Checked, Arity: 2, Operator: "sub"},
	"checked_mul":    {Op: Checked, Arity: 2, Operator: "mul"},
	"checked_div":    {Op: Checked, Arity: 2, Operator: "div"},
	"checked_rem":    {Op: Checked, Arity: 2, Operator: "rem"},
	"saturating_add": {Op: Saturating, Arity: 2, Operator: "add"},
	"saturating_sub": {Op: Saturating, Arity: 2, Operator: "sub"},
	"saturating_mul": {Op: Saturating, Arity: 2, Operator: "mul"},
	"print":          {Op: Print, Arity: 1, NoResult: true, BorrowString: true},
	"assert":         {Op: Assert, Arity: 1, NoResult: true},
	"select":         {Op: Select, Arity: 3},
	"copy":           {Op: Copy, Arity: 1, Constant: true, ReuseArgSlot: true},
	"zeroed":         {Op: Zeroed, Constant: true, ValueContext: true},
	"filled":         {Op: Filled, Arity: 1, Constant: true, ValueContext: true},
	"clock_ns":       {Op: Clock},
	"wrapping_add":   {Op: Wrapping, Arity: 2, Operator: "+"},
	"wrapping_sub":   {Op: Wrapping, Arity: 2, Operator: "-"},
	"wrapping_mul":   {Op: Wrapping, Arity: 2, Operator: "*"},
	"wrapping_neg":   {Op: Negate, Arity: 1},
	"wrapping_shl":   {Op: Shift, Arity: 2},
	"alloc_zeroed":   {Op: AllocateZeroed, Arity: 2, Params: [2]Param{MutArena}},
	"alloc_filled":   {Op: AllocateFilled, Arity: 3, Params: [2]Param{MutArena}},
	"alloc_list":     {Op: AllocateList, Arity: 2, Params: [2]Param{MutArena}},
	"alloc_pool":     {Op: AllocatePool, Arity: 2, Params: [2]Param{MutArena}},
	"alloc_map":      {Op: AllocateMap, Arity: 2, Params: [2]Param{MutArena}},
	"insert":         {Op: PoolElement, Arity: 2, Params: [2]Param{MutPool}},
	"get":            {Op: Get, Arity: 2, Params: [2]Param{RefPoolOrMap}},
	"set":            {Op: PoolSet, Arity: 3, PreservesRows: true, Params: [2]Param{MutPool}},
	"remove":         {Op: Remove, Arity: 2, Params: [2]Param{MutPoolOrMap}},
	"put":            {Op: MapPut, Arity: 3, Params: [2]Param{MutMap}},
	"handle_at":      {Op: PoolIndex, Arity: 2, Params: [2]Param{RefPool}},
	"append":         {Op: Append, Arity: 2, NoResult: true, Params: [2]Param{MutList}},
	"clear":          {Op: Clear, Arity: 1, NoResult: true, Params: [2]Param{MutListOrMap}},
	"copy_string":    {Op: CopyString, Arity: 2, Params: [2]Param{MutArena, RefUTF8}},
	"is_utf8":        {Op: IsUTF8, Arity: 1, Params: [2]Param{RefUTF8}},
	"dot":            {Op: Dot, Arity: 2},
	"cross":          {Op: Cross, Arity: 2},
	"sqrt":           {Op: Sqrt, Arity: 1},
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
