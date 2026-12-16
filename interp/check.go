package interp

import "fmt"

type CheckedProgram struct {
	Program    *Program
	Main       *FnDecl
	GlobalVals []Value
}

type localVar struct {
	slot int
	typ  *Type
}

type checkStats struct {
	litVisits   uint64
	placeVisits uint64
}

type checker struct {
	prog       *Program
	structs    map[string]*StructDecl
	funcs      map[string]*FnDecl
	globals    map[string]*LetDecl
	globalVals []Value
	globalDone []bool
	constEv    *evaluator
	stats      checkStats

	curFn  *FnDecl
	scopes []map[string]localVar
}

func Check(prog *Program) (*CheckedProgram, error) {
	cp, _, err := checkWithStats(prog)
	return cp, err
}

func checkWithStats(prog *Program) (cp *CheckedProgram, stats checkStats, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ie, ok := r.(interpErr); ok {
				err = ie.err
				return
			}
			panic(r)
		}
	}()
	c := &checker{
		prog:       prog,
		structs:    make(map[string]*StructDecl, len(prog.Structs)),
		funcs:      make(map[string]*FnDecl, len(prog.Funcs)),
		globals:    make(map[string]*LetDecl, len(prog.Globals)),
		globalVals: make([]Value, len(prog.Globals)),
		globalDone: make([]bool, len(prog.Globals)),
		constEv:    newConstEvaluator(len(prog.Globals)),
	}
	for _, s := range prog.Structs {
		c.structs[s.Name] = s
	}
	for _, f := range prog.Funcs {
		c.funcs[f.Name] = f
	}
	for i, g := range prog.Globals {
		g.Slot, g.IsGlobal = i, true
		c.globals[g.Name] = g
	}
	for _, s := range prog.Structs {
		c.resolveStruct(s)
	}
	for _, g := range prog.Globals {
		c.resolveGlobal(g)
	}
	for _, f := range prog.Funcs {
		f.ParamTypes = make([]*Type, len(f.Params))
		for i, p := range f.Params {
			f.ParamTypes[i] = c.resolveType(p.Type)
		}
		if f.RetType != nil {
			f.ReturnType = c.resolveType(f.RetType)
		}
	}
	for _, f := range prog.Funcs {
		c.checkFunc(f)
		f.FrameCost = computeFrameCost(f, &c.stats.placeVisits)
	}
	for _, f := range prog.Funcs {
		f.code = lowerFunc(f, &c.stats.placeVisits)
	}
	mainFn := c.funcs["main"]
	if mainFn == nil {
		failf("missing main function")
	}
	return &CheckedProgram{Program: prog, Main: mainFn, GlobalVals: c.globalVals}, c.stats, nil
}

func (c *checker) resolveStruct(sd *StructDecl) *Type {
	if sd.Resolved != nil {
		return sd.Resolved
	}
	fields := make([]StructField, len(sd.Fields))
	for i, fd := range sd.Fields {
		fields[i] = StructField{Name: fd.Name, Type: c.resolveType(fd.Type)}
	}
	sd.Resolved = ComputeStructLayout(sd.Name, fields)
	return sd.Resolved
}

func (c *checker) resolveType(te TypeExpr) *Type {
	switch t := te.(type) {
	case *NamedTypeExpr:
		if pt := PrimitiveType(t.Name); pt != nil {
			return pt
		}
		if t.Name == "str" {
			return TypeStr
		}
		if t.Name == "Arena" {
			return TypeArena
		}
		if sd, ok := c.structs[t.Name]; ok {
			return c.resolveStruct(sd)
		}
		failf("unknown type %q at %d:%d", t.Name, t.Pos.Line, t.Pos.Col)
		return nil
	case *ArrayTypeExpr:
		savedFn, savedScopes := c.curFn, c.scopes
		c.curFn, c.scopes = nil, nil
		c.checkExpr(t.Len, nil)
		c.curFn, c.scopes = savedFn, savedScopes
		v, stop := c.evalConst(t.Len)
		if stop != nil {
			failf("const eval stop: %s", stop.Msg)
		}
		n := int64(v.u)
		if n < 0 {
			failf("negative array length %d at %d:%d", n, t.Pos.Line, t.Pos.Col)
		}
		return NewArrayType(c.resolveType(t.Elem), n)
	case *SliceTypeExpr:
		return NewSliceType(c.resolveType(t.Elem))
	case *ListTypeExpr:
		return NewListType(c.resolveType(t.Elem))
	default:
		panic(fmt.Sprintf("unexpected TypeExpr: %T", te))
	}
}

func (c *checker) resolveGlobal(gl *LetDecl) *Type {
	if c.globalDone[gl.Slot] {
		return gl.ResolvedType
	}
	var expected *Type
	if gl.Type != nil {
		expected = c.resolveType(gl.Type)
	}
	savedFn, savedScopes := c.curFn, c.scopes
	c.curFn, c.scopes = nil, nil
	initTyp := c.checkExpr(gl.Init, expected)
	c.curFn, c.scopes = savedFn, savedScopes
	if expected != nil {
		gl.ResolvedType = expected
	} else {
		gl.ResolvedType = initTyp
	}
	v, stop := c.evalConst(gl.Init)
	if stop != nil {
		failf("const eval stop for %s: %s", gl.Name, stop.Msg)
	}
	c.globalVals[gl.Slot] = v
	c.constEv.setGlobal(gl.Slot, gl.ResolvedType, v)
	c.globalDone[gl.Slot] = true
	return gl.ResolvedType
}

func (c *checker) evalConst(e Expr) (Value, *StopError) {
	return c.constEv.evalConstExpr(e)
}

func (c *checker) pushScope() { c.scopes = append(c.scopes, make(map[string]localVar)) }
func (c *checker) popScope()  { c.scopes = c.scopes[:len(c.scopes)-1] }

func (c *checker) addLocal(name string, typ *Type) int {
	slot := c.curFn.NumSlots
	c.curFn.NumSlots++
	c.scopes[len(c.scopes)-1][name] = localVar{slot: slot, typ: typ}
	return slot
}

func (c *checker) lookupLocal(name string) (localVar, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if lv, ok := c.scopes[i][name]; ok {
			return lv, true
		}
	}
	return localVar{}, false
}

func (c *checker) checkFunc(fn *FnDecl) {
	c.curFn, c.scopes = fn, nil
	c.pushScope()
	for i, p := range fn.Params {
		c.addLocal(p.Name, fn.ParamTypes[i])
	}
	c.checkBlock(fn.Body)
	c.popScope()
	c.curFn = nil
}

func (c *checker) checkBlock(b *Block) {
	c.pushScope()
	for _, st := range b.Stmts {
		c.checkStmt(st)
	}
	c.popScope()
}

func (c *checker) checkStmt(st Stmt) {
	switch s := st.(type) {
	case *Block:
		c.checkBlock(s)
	case *LetDecl:
		var expected, typ *Type
		if s.Type != nil {
			expected = c.resolveType(s.Type)
		}
		if s.Init != nil {
			typ = c.checkExpr(s.Init, expected)
		}
		if expected != nil {
			typ = expected
		}
		if typ == nil {
			failf("cannot infer type for %q at %d:%d", s.Name, s.Pos.Line, s.Pos.Col)
		}
		s.ResolvedType = typ
		s.Slot = c.addLocal(s.Name, typ)
	case *AssignStmt:
		tTyp := c.checkExpr(s.Target, nil)
		if s.Op == TokShlEq || s.Op == TokShrEq {
			c.checkDefaultExpected(s.Value, TypeU32)
		} else {
			c.checkExpr(s.Value, tTyp)
		}
	case *CallStmt:
		c.checkCall(s.Call, nil)
	case *IfStmt:
		c.checkDefaultExpected(s.Cond, TypeBool)
		c.checkBlock(s.Then)
		if s.Else != nil {
			c.checkStmt(s.Else)
		}
	case *ForRangeStmt:
		s.IterType = c.checkPair(s.Start, s.End, nil)
		c.pushScope()
		s.Slot = c.addLocal(s.VarName, s.IterType)
		c.checkBlock(s.Body)
		c.popScope()
	case *ForCondStmt:
		if s.Cond != nil {
			c.checkDefaultExpected(s.Cond, TypeBool)
		}
		c.checkBlock(s.Body)
	case *ArenaStmt:
		c.checkExpr(s.Capacity, TypeI64)
		c.pushScope()
		s.Slot = c.addLocal(s.Name, TypeArena)
		c.checkBlock(s.Body)
		c.popScope()
	case *BreakStmt, *ContinueStmt:
	case *ReturnStmt:
		if s.Value != nil {
			c.checkExpr(s.Value, c.curFn.ReturnType)
		}
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

const (
	memoUnknown uint8 = iota
	memoFalse
	memoTrue
)

func boolToMemo(b bool) uint8 {
	if b {
		return memoTrue
	}
	return memoFalse
}

func (c *checker) isLiteralExpr(e Expr) bool {
	c.stats.litVisits++
	switch x := e.(type) {
	case *IntLitExpr, *FloatLitExpr:
		return true
	case *ParenExpr:
		if x.litState != memoUnknown {
			return x.litState == memoTrue
		}
		res := c.isLiteralExpr(x.Inner)
		x.litState = boolToMemo(res)
		return res
	case *UnaryExpr:
		if x.litState != memoUnknown {
			return x.litState == memoTrue
		}
		res := (x.Op == TokMinus || x.Op == TokTilde) && c.isLiteralExpr(x.Operand)
		x.litState = boolToMemo(res)
		return res
	case *BinaryExpr:
		if x.litState != memoUnknown {
			return x.litState == memoTrue
		}
		var res bool
		switch x.Op {
		case TokPlus, TokMinus, TokStar, TokSlash, TokPercent, TokAmp, TokPipe, TokCaret:
			res = c.isLiteralExpr(x.Left) && c.isLiteralExpr(x.Right)
		}
		x.litState = boolToMemo(res)
		return res
	case *BoolLitExpr, *StringLitExpr, *IdentExpr, *FieldExpr, *IndexExpr, *CallExpr, *StructLitExpr, *ArrayLitExpr:
		return false
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

func hasFloatLit(e Expr) bool {
	switch x := e.(type) {
	case *FloatLitExpr:
		return true
	case *IntLitExpr:
		return false
	case *ParenExpr:
		return hasFloatLit(x.Inner)
	case *UnaryExpr:
		return hasFloatLit(x.Operand)
	case *BinaryExpr:
		return hasFloatLit(x.Left) || hasFloatLit(x.Right)
	default:
		panic(fmt.Sprintf("unexpected Expr in hasFloatLit: %T", e))
	}
}

func assignLiteralType(e Expr, typ *Type) {
	switch x := e.(type) {
	case *IntLitExpr:
		x.Typ = typ
	case *FloatLitExpr:
		x.Typ = typ
	case *ParenExpr:
		x.Typ = typ
		assignLiteralType(x.Inner, typ)
	case *UnaryExpr:
		x.Typ = typ
		assignLiteralType(x.Operand, typ)
	case *BinaryExpr:
		x.Typ = typ
		assignLiteralType(x.Left, typ)
		assignLiteralType(x.Right, typ)
	default:
		panic(fmt.Sprintf("unexpected Expr in assignLiteralType: %T", e))
	}
}

func (c *checker) isDefaultExpectedTarget(e Expr) bool {
	for {
		if p, ok := e.(*ParenExpr); ok {
			e = p.Inner
			continue
		}
		break
	}
	if c.isLiteralExpr(e) {
		return true
	}
	if call, ok := e.(*CallExpr); ok && (call.Name == "zeroed" || call.Name == "filled") {
		return true
	}
	if arr, ok := e.(*ArrayLitExpr); ok && len(arr.Elems) == 0 {
		return true
	}
	return false
}

func (c *checker) checkDefaultExpected(e Expr, def *Type) *Type {
	if c.isDefaultExpectedTarget(e) {
		return c.checkExpr(e, def)
	}
	return c.checkExpr(e, nil)
}

func (c *checker) checkPair(left, right Expr, expected *Type) *Type {
	lLit, rLit := c.isLiteralExpr(left), c.isLiteralExpr(right)
	if !lLit && rLit {
		lt := c.checkExpr(left, expected)
		c.checkExpr(right, lt)
		return lt
	}
	if lLit && !rLit {
		rt := c.checkExpr(right, expected)
		c.checkExpr(left, rt)
		return rt
	}
	lt := c.checkExpr(left, expected)
	c.checkExpr(right, expected)
	return lt
}

func (c *checker) checkExpr(e Expr, expected *Type) *Type {
	if c.isLiteralExpr(e) {
		var typ *Type
		if expected != nil && expected.IsNumeric() {
			typ = expected
		} else if hasFloatLit(e) {
			typ = TypeF64
		} else {
			typ = TypeI64
		}
		assignLiteralType(e, typ)
		return typ
	}

	switch x := e.(type) {
	case *BoolLitExpr:
		x.Typ = TypeBool
		return TypeBool
	case *StringLitExpr:
		x.Typ = TypeStr
		return TypeStr
	case *IdentExpr:
		if lv, ok := c.lookupLocal(x.Name); ok {
			x.Slot, x.IsGlobal, x.Typ = lv.slot, false, lv.typ
			return lv.typ
		}
		if gl, ok := c.globals[x.Name]; ok {
			t := c.resolveGlobal(gl)
			x.Slot, x.IsGlobal, x.Typ = gl.Slot, true, t
			return t
		}
		failf("undefined identifier %q at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		return nil
	case *ParenExpr:
		x.Typ = c.checkExpr(x.Inner, expected)
		return x.Typ
	case *UnaryExpr:
		switch x.Op {
		case TokNot:
			c.checkDefaultExpected(x.Operand, TypeBool)
			x.Typ = TypeBool
			return TypeBool
		case TokMinus, TokTilde:
			x.Typ = c.checkExpr(x.Operand, expected)
			return x.Typ
		default:
			panic(fmt.Sprintf("unexpected unary op: %d", x.Op))
		}
	case *BinaryExpr:
		switch x.Op {
		case TokAnd, TokOr:
			c.checkDefaultExpected(x.Left, TypeBool)
			c.checkDefaultExpected(x.Right, TypeBool)
			x.Typ = TypeBool
			return TypeBool
		case TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq:
			c.checkPair(x.Left, x.Right, nil)
			x.Typ = TypeBool
			return TypeBool
		case TokShl, TokShr:
			x.Typ = c.checkExpr(x.Left, expected)
			c.checkDefaultExpected(x.Right, TypeU32)
			return x.Typ
		case TokPlus, TokMinus, TokStar, TokSlash, TokPercent, TokAmp, TokPipe, TokCaret:
			x.Typ = c.checkPair(x.Left, x.Right, expected)
			return x.Typ
		default:
			panic(fmt.Sprintf("unexpected binary op: %d", x.Op))
		}
	case *FieldExpr:
		bt := c.checkExpr(x.Base, nil)
		if (bt.Kind == TyArray || bt.Kind == TySlice || bt.Kind == TyList || bt.Kind == TyStr) && x.Field == "len" {
			x.IsLen, x.Typ = true, TypeI64
			return TypeI64
		}
		idx := bt.FieldIndex(x.Field)
		if idx < 0 {
			failf("unknown field %q at %d:%d", x.Field, x.Pos.Line, x.Pos.Col)
		}
		x.FieldIdx, x.Typ = idx, bt.Fields[idx].Type
		return x.Typ
	case *IndexExpr:
		bt := c.checkExpr(x.Base, nil)
		c.checkDefaultExpected(x.Index, TypeI64)
		switch bt.Kind {
		case TyArray, TySlice, TyList:
			x.Typ = bt.Elem
		case TyStr:
			x.Typ = TypeU8
		default:
			failf("cannot index type %q at %d:%d", bt.Name, x.LBracket.Line, x.LBracket.Col)
		}
		return x.Typ
	case *CallExpr:
		return c.checkCall(x, expected)
	case *StructLitExpr:
		sd, ok := c.structs[x.Name]
		if !ok {
			failf("unknown struct %q at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		}
		st := c.resolveStruct(sd)
		if len(x.Fields) != len(st.Fields) {
			failf("struct literal %q field count mismatch at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		}
		for i := range x.Fields {
			c.checkExpr(x.Fields[i].Value, st.Fields[i].Type)
		}
		x.Typ = st
		return st
	case *ArrayLitExpr:
		if expected != nil && expected.Kind == TyArray {
			for _, el := range x.Elems {
				c.checkExpr(el, expected.Elem)
			}
			x.Typ = expected
			return expected
		}
		if len(x.Elems) == 0 {
			failf("empty array literal without expected type at %d:%d", x.Pos.Line, x.Pos.Col)
		}
		elemTyp := c.checkExpr(x.Elems[0], nil)
		for _, el := range x.Elems[1:] {
			c.checkExpr(el, elemTyp)
		}
		x.Typ = NewArrayType(elemTyp, int64(len(x.Elems)))
		return x.Typ
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

func requireArgs(call *CallExpr, n int) {
	if len(call.Args) != n {
		failf("wrong argument count for %q at %d:%d: got %d, want %d",
			call.Name, call.NamePos.Line, call.NamePos.Col, len(call.Args), n)
	}
}

func (c *checker) checkSliceArg(arg Expr, paramTyp *Type, isRef bool) *Type {
	inner := arg
	for {
		if p, ok := inner.(*ParenExpr); ok {
			inner = p.Inner
			continue
		}
		break
	}
	if isRef {
		if arr, ok := inner.(*ArrayLitExpr); ok {
			return c.checkExpr(arg, NewArrayType(paramTyp.Elem, int64(len(arr.Elems))))
		}
	}
	return c.checkExpr(arg, paramTyp)
}

func (c *checker) checkCall(call *CallExpr, expected *Type) *Type {
	if pt := PrimitiveType(call.Name); pt != nil {
		requireArgs(call, 1)
		call.Kind, call.ConvType, call.Typ = CallConv, pt, pt
		c.checkExpr(call.Args[0], nil)
		return pt
	}
	switch call.Name {
	case "print":
		requireArgs(call, 1)
		call.Kind = CallPrint
		c.checkExpr(call.Args[0], nil)
		return nil
	case "assert":
		requireArgs(call, 1)
		call.Kind = CallAssert
		c.checkExpr(call.Args[0], TypeBool)
		return nil
	case "select":
		requireArgs(call, 3)
		call.Kind = CallSelect
		c.checkExpr(call.Args[0], TypeBool)
		call.Typ = c.checkPair(call.Args[1], call.Args[2], expected)
		return call.Typ
	case "copy":
		requireArgs(call, 1)
		call.Kind = CallCopy
		call.Typ = c.checkExpr(call.Args[0], nil)
		return call.Typ
	case "zeroed":
		requireArgs(call, 0)
		if expected == nil {
			failf("zeroed() without expected type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Kind, call.Typ = CallZeroed, expected
		return expected
	case "filled":
		requireArgs(call, 1)
		if expected == nil || expected.Kind != TyArray {
			failf("filled() without expected array type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Kind, call.Typ = CallFilled, expected
		c.checkExpr(call.Args[0], expected.Elem)
		return expected
	case "clock_ns":
		requireArgs(call, 0)
		call.Kind, call.Typ = CallClockNs, TypeI64
		return TypeI64
	case "wrapping_add", "wrapping_sub", "wrapping_mul":
		requireArgs(call, 2)
		switch call.Name {
		case "wrapping_add":
			call.Kind = CallWrappingAdd
		case "wrapping_sub":
			call.Kind = CallWrappingSub
		case "wrapping_mul":
			call.Kind = CallWrappingMul
		}
		call.Typ = c.checkPair(call.Args[0], call.Args[1], expected)
		return call.Typ
	case "wrapping_neg":
		requireArgs(call, 1)
		call.Kind = CallWrappingNeg
		call.Typ = c.checkExpr(call.Args[0], expected)
		return call.Typ
	case "wrapping_shl":
		requireArgs(call, 2)
		call.Kind = CallWrappingShl
		call.Typ = c.checkExpr(call.Args[0], expected)
		c.checkDefaultExpected(call.Args[1], TypeU32)
		return call.Typ
	case "alloc_zeroed":
		requireArgs(call, 2)
		if expected == nil || expected.Kind != TySlice {
			failf("alloc_zeroed() without expected slice type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Kind, call.Typ = CallAllocZeroed, expected
		c.checkExpr(call.Args[0], TypeArena)
		c.checkExpr(call.Args[1], TypeI64)
		return expected
	case "alloc_filled":
		requireArgs(call, 3)
		if expected == nil || expected.Kind != TySlice {
			failf("alloc_filled() without expected slice type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Kind, call.Typ = CallAllocFilled, expected
		c.checkExpr(call.Args[0], TypeArena)
		c.checkExpr(call.Args[1], TypeI64)
		c.checkExpr(call.Args[2], expected.Elem)
		return expected
	case "alloc_list":
		requireArgs(call, 2)
		if expected == nil || expected.Kind != TyList {
			failf("alloc_list() without expected list type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Kind, call.Typ = CallAllocList, expected
		c.checkExpr(call.Args[0], TypeArena)
		c.checkExpr(call.Args[1], TypeI64)
		return expected
	case "append":
		requireArgs(call, 2)
		call.Kind = CallAppend
		lt := c.checkExpr(call.Args[0], nil)
		if lt == nil || lt.Kind != TyList {
			failf("append() target is not a list at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		c.checkExpr(call.Args[1], lt.Elem)
		return nil
	case "clear":
		requireArgs(call, 1)
		call.Kind = CallClear
		lt := c.checkExpr(call.Args[0], nil)
		if lt == nil || lt.Kind != TyList {
			failf("clear() target is not a list at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		return nil
	case "copy_string":
		requireArgs(call, 2)
		call.Kind, call.Typ = CallCopyString, TypeStr
		c.checkExpr(call.Args[0], TypeArena)
		c.checkSliceArg(call.Args[1], NewSliceType(TypeU8), true)
		return TypeStr
	case "is_utf8":
		requireArgs(call, 1)
		call.Kind, call.Typ = CallIsUTF8, TypeBool
		c.checkSliceArg(call.Args[0], NewSliceType(TypeU8), true)
		return TypeBool
	}
	fn, ok := c.funcs[call.Name]
	if !ok {
		failf("undefined function %q at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
	}
	requireArgs(call, len(fn.Params))
	call.Kind, call.Fn, call.Typ = CallUser, fn, fn.ReturnType
	for i, arg := range call.Args {
		if fn.Params[i].Mode != ModeNone && fn.ParamTypes[i].Kind == TySlice {
			c.checkSliceArg(arg, fn.ParamTypes[i], fn.Params[i].Mode == ModeRef)
		} else {
			c.checkExpr(arg, fn.ParamTypes[i])
		}
	}
	return fn.ReturnType
}

func isPlace(e Expr, visits *uint64) bool {
	if visits != nil {
		*visits++
	}
	switch x := e.(type) {
	case *IdentExpr:
		return true
	case *ParenExpr:
		if x.placeState != memoUnknown {
			return x.placeState == memoTrue
		}
		res := isPlace(x.Inner, visits)
		x.placeState = boolToMemo(res)
		return res
	case *FieldExpr:
		if x.placeState != memoUnknown {
			return x.placeState == memoTrue
		}
		res := !x.IsLen && isPlace(x.Base, visits)
		x.placeState = boolToMemo(res)
		return res
	case *IndexExpr:
		if x.placeState != memoUnknown {
			return x.placeState == memoTrue
		}
		res := isPlace(x.Base, visits)
		x.placeState = boolToMemo(res)
		return res
	case *IntLitExpr, *FloatLitExpr, *BoolLitExpr, *StringLitExpr, *UnaryExpr, *BinaryExpr, *CallExpr, *StructLitExpr, *ArrayLitExpr:
		return false
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

// computeFrameCost computes cost(f) per section 11.3.
func computeFrameCost(fn *FnDecl, placeVisits *uint64) int64 {
	var cost int64 = 256
	for i, pt := range fn.ParamTypes {
		if fn.Params[i].Mode != ModeNone {
			cost += 16
		} else {
			cost += pt.Size
		}
	}
	if fn.ReturnType != nil {
		cost += fn.ReturnType.Size
	}
	return cost + stmtCost(fn.Body, placeVisits)
}

func stmtCost(st Stmt, placeVisits *uint64) int64 {
	switch s := st.(type) {
	case *Block:
		var cost int64
		for _, sub := range s.Stmts {
			cost += stmtCost(sub, placeVisits)
		}
		return cost
	case *LetDecl:
		cost := s.ResolvedType.Size
		if s.Init != nil {
			cost += exprCost(s.Init, false, placeVisits)
		}
		return cost
	case *AssignStmt:
		return exprCost(s.Target, true, placeVisits) + exprCost(s.Value, false, placeVisits)
	case *CallStmt:
		return exprCost(s.Call, false, placeVisits)
	case *IfStmt:
		cost := exprCost(s.Cond, false, placeVisits) + stmtCost(s.Then, placeVisits)
		if s.Else != nil {
			cost += stmtCost(s.Else, placeVisits)
		}
		return cost
	case *ForRangeStmt:
		return s.IterType.Size + exprCost(s.Start, false, placeVisits) + exprCost(s.End, false, placeVisits) + stmtCost(s.Body, placeVisits)
	case *ForCondStmt:
		var cost int64
		if s.Cond != nil {
			cost += exprCost(s.Cond, false, placeVisits)
		}
		return cost + stmtCost(s.Body, placeVisits)
	case *ArenaStmt:
		return 24 + exprCost(s.Capacity, false, placeVisits) + stmtCost(s.Body, placeVisits)
	case *BreakStmt, *ContinueStmt:
		return 0
	case *ReturnStmt:
		if s.Value != nil {
			return exprCost(s.Value, false, placeVisits)
		}
		return 0
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

func exprCost(e Expr, excluded bool, placeVisits *uint64) int64 {
	var self int64
	if !excluded && e.GetType() != nil {
		self = e.GetType().Size
	}
	switch x := e.(type) {
	case *ParenExpr:
		return exprCost(x.Inner, excluded, placeVisits)
	case *IntLitExpr, *FloatLitExpr, *BoolLitExpr, *StringLitExpr, *IdentExpr:
		return self
	case *UnaryExpr:
		return self + exprCost(x.Operand, false, placeVisits)
	case *BinaryExpr:
		return self + exprCost(x.Left, false, placeVisits) + exprCost(x.Right, false, placeVisits)
	case *FieldExpr:
		return self + exprCost(x.Base, isPlace(x.Base, placeVisits), placeVisits)
	case *IndexExpr:
		return self + exprCost(x.Base, isPlace(x.Base, placeVisits), placeVisits) + exprCost(x.Index, false, placeVisits)
	case *CallExpr:
		if x.Kind == CallCopy {
			return self + exprCost(x.Args[0], true, placeVisits)
		}
		cost := self
		for i, arg := range x.Args {
			if argHasMode(x, i) {
				cost += 16 + exprCost(arg, isPlace(arg, placeVisits), placeVisits)
			} else {
				cost += exprCost(arg, false, placeVisits)
			}
		}
		return cost
	case *StructLitExpr:
		cost := self
		for _, f := range x.Fields {
			cost += exprCost(f.Value, false, placeVisits)
		}
		return cost
	case *ArrayLitExpr:
		cost := self
		for _, el := range x.Elems {
			cost += exprCost(el, false, placeVisits)
		}
		return cost
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

func argHasMode(call *CallExpr, i int) bool {
	switch call.Kind {
	case CallUser:
		return call.Fn.Params[i].Mode != ModeNone
	case CallPrint:
		return i == 0 && call.Args[0].GetType() != nil && call.Args[0].GetType().Kind == TyStr
	case CallAllocZeroed, CallAllocFilled, CallAllocList, CallAppend, CallClear, CallIsUTF8:
		return i == 0
	case CallCopyString:
		return i == 0 || i == 1
	case CallConv, CallAssert, CallSelect, CallCopy, CallZeroed, CallFilled, CallClockNs,
		CallWrappingAdd, CallWrappingSub, CallWrappingMul, CallWrappingNeg, CallWrappingShl:
		return false
	default:
		panic(fmt.Sprintf("unexpected CallKind: %d", call.Kind))
	}
}
