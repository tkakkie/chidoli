// Package builtin describes the built-in functions recognized by the compiler.
package builtin

import "regexp"

var SnakeName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

func Predeclared(name string) bool {
	switch name {
	case "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f32", "f64",
		"bool", "str", "Arena", "List", "Option", "Result", "None", "Pool", "Handle",
		"Vec2", "Vec3", "Vec4", "Map":
		return true
	}
	return Lookup(name).Op != Unknown
}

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
