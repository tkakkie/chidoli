package interp

import "fmt"

// argMode is how a built-in takes one of its arguments (10.1, 6.20).
type argMode uint8

const (
	// argValue: the argument is evaluated and passed as a value.
	argValue argMode = iota
	// argPlaceRead: the argument is a place whose whole value is read, as the
	// operand of copy (9.4); 11.3 does not count the place.
	argPlaceRead
	// argMut: the argument is a place borrowed as mut.
	argMut
	// argRef: the argument is borrowed as ref: a place, or a value that is
	// kept until the call returns.
	argRef
)

// builtinParam is one parameter of a built-in. typ is the type a borrowed
// argument is taken as (a ref []u8 takes an array or list too); nil means the
// argument's own type. isIndex marks a value argument whose signedness is
// passed to execution as the instruction flag.
type builtinParam struct {
	mode    argMode
	typ     *Type
	isIndex bool
}

// builtinInfo describes a built-in function. Its parameters decide the modes
// of its arguments for typing, frame costs (11.3), lowering and execution.
type builtinInfo struct {
	name   string
	params []builtinParam
	// refIfStr: an argument of type str is borrowed as ref (print, 10.1).
	refIfStr bool
}

func values(n int) []builtinParam {
	return make([]builtinParam, n)
}

var (
	mutArena = builtinParam{mode: argMut, typ: TypeArena}
	mutOwn   = builtinParam{mode: argMut}
	refOwn   = builtinParam{mode: argRef}
	refBytes = builtinParam{mode: argRef, typ: sliceU8Type}
	refF32s  = builtinParam{mode: argRef, typ: sliceF32Type}
	mutF32s  = builtinParam{mode: argMut, typ: sliceF32Type}
	value    = builtinParam{mode: argValue}
	index    = builtinParam{mode: argValue, isIndex: true}
)

var builtinTable = map[CallKind]builtinInfo{
	CallPrint:         {name: "print", params: values(1), refIfStr: true},
	CallAssert:        {name: "assert", params: values(1)},
	CallSelect:        {name: "select", params: values(3)},
	CallCopy:          {name: "copy", params: []builtinParam{{mode: argPlaceRead}}},
	CallZeroed:        {name: "zeroed", params: values(0)},
	CallFilled:        {name: "filled", params: values(1)},
	CallClockNs:       {name: "clock_ns", params: values(0)},
	CallWrappingAdd:   {name: "wrapping_add", params: values(2)},
	CallWrappingSub:   {name: "wrapping_sub", params: values(2)},
	CallWrappingMul:   {name: "wrapping_mul", params: values(2)},
	CallWrappingNeg:   {name: "wrapping_neg", params: values(1)},
	CallWrappingShl:   {name: "wrapping_shl", params: values(2)},
	CallCheckedAdd:    {name: "checked_add", params: values(2)},
	CallCheckedSub:    {name: "checked_sub", params: values(2)},
	CallCheckedMul:    {name: "checked_mul", params: values(2)},
	CallCheckedDiv:    {name: "checked_div", params: values(2)},
	CallCheckedRem:    {name: "checked_rem", params: values(2)},
	CallSaturatingAdd: {name: "saturating_add", params: values(2)},
	CallSaturatingSub: {name: "saturating_sub", params: values(2)},
	CallSaturatingMul: {name: "saturating_mul", params: values(2)},
	CallOkOr:          {name: "ok_or", params: values(2)},
	CallAllocZeroed:   {name: "alloc_zeroed", params: []builtinParam{mutArena, value}},
	CallAllocFilled:   {name: "alloc_filled", params: []builtinParam{mutArena, value, value}},
	CallAllocList:     {name: "alloc_list", params: []builtinParam{mutArena, value}},
	CallAppend:        {name: "append", params: []builtinParam{mutOwn, value}},
	CallClear:         {name: "clear", params: []builtinParam{mutOwn}},
	CallCopyString:    {name: "copy_string", params: []builtinParam{mutArena, refBytes}},
	CallIsUTF8:        {name: "is_utf8", params: []builtinParam{refBytes}},
	CallAllocPool:     {name: "alloc_pool", params: []builtinParam{mutArena, value}},
	CallInsert:        {name: "insert", params: []builtinParam{mutOwn, value}},
	CallGet:           {name: "get", params: []builtinParam{refOwn, value}},
	CallSet:           {name: "set", params: []builtinParam{mutOwn, value, value}},
	CallRemove:        {name: "remove", params: []builtinParam{mutOwn, value}},
	CallHandleAt:      {name: "handle_at", params: []builtinParam{refOwn, index}},
	CallDot:           {name: "dot", params: values(2)},
	CallCross:         {name: "cross", params: values(2)},
	CallSqrt:          {name: "sqrt", params: values(1)},
	CallAllocMap:      {name: "alloc_map", params: []builtinParam{mutArena, value}},
	CallPut:           {name: "put", params: []builtinParam{mutOwn, value, value}},
	CallLoad4:         {name: "load4", params: []builtinParam{refF32s, index}},
	CallLoad8:         {name: "load8", params: []builtinParam{refF32s, index}},
	CallStore4:        {name: "store4", params: []builtinParam{mutF32s, index, value}},
	CallStore8:        {name: "store8", params: []builtinParam{mutF32s, index, value}},
	CallAnyOf:         {name: "any_of", params: values(1)},
	CallAllOf:         {name: "all_of", params: values(1)},
	CallCountOf:       {name: "count_of", params: values(1)},
}

var builtinByName = func() map[string]CallKind {
	m := make(map[string]CallKind, len(builtinTable))
	for k, info := range builtinTable {
		m[info.name] = k
	}
	return m
}()

// builtinArg is the parameter of a built-in for argument i of a checked call,
// with the type a borrowed argument is taken as.
func builtinArg(call *CallExpr, i int) builtinParam {
	info, ok := builtinTable[call.Kind]
	if !ok {
		panic("not a built-in call: " + call.Name)
	}
	p := info.params[i]
	if info.refIfStr && call.Args[i].GetType().Kind == TyStr {
		return builtinParam{mode: argRef, typ: TypeStr}
	}
	if p.mode == argMut || p.mode == argRef {
		if p.typ == nil {
			p.typ = call.Args[i].GetType()
		}
	}
	return p
}

func paramArgMode(m ParamMode) argMode {
	switch m {
	case ModeNone, ModeMove:
		return argValue
	case ModeRef:
		return argRef
	case ModeMut:
		return argMut
	default:
		panic(fmt.Sprintf("unexpected ParamMode: %d", m))
	}
}

func callSignature(call *CallExpr) ([]Param, []*Type) {
	switch call.Kind {
	case CallUser:
		return call.Fn.Params, call.Fn.ParamTypes
	case CallExtern:
		return call.Extern.Params, call.Extern.ParamTypes
	default:
		panic(fmt.Sprintf("unexpected CallKind for signature: %d", call.Kind))
	}
}

// callArgMode is how argument i of a checked call is passed: to a parameter
// with a mode or not, of a built-in too (6.20, 11.3).
func callArgMode(call *CallExpr, i int) argMode {
	switch call.Kind {
	case CallUser, CallExtern:
		params, _ := callSignature(call)
		return paramArgMode(params[i].Mode)
	case CallConv:
		return argValue
	case CallUnresolved:
		panic("unresolved call: " + call.Name)
	default:
		return builtinArg(call, i).mode
	}
}
