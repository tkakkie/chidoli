package interp

import "fmt"

type opKind uint8

const (
	opPushConst opKind = iota + 1
	opPushString
	opLoadIdent
	opStoreNewLocal
	opInitUninitLocal
	opPopN
	opUnary
	opBinary
	opConv
	opJump
	opJumpIfFalse
	opJumpIfFalseKeep
	opJumpIfTrueKeep
	opForRangeCheck
	opForRangeNext
	opOpenArena
	opCloseArenas
	opPlaceIdent
	opPlaceField
	opCheckPlaceIndexBase
	opPlaceIndex
	opCheckPlaceArena
	opReadPlace
	opAssign
	opPlaceLen
	opValLen
	opValField
	opCheckValIndexBase
	opValIndex
	opNewComposite
	opStorePart
	opPushArgVal
	opPushArgRefVal
	opPushArgBorrow
	opPushArgRefSlice
	opCallUser
	opReturnVal
	opReturnVoid
	opBuiltin
)

type instr struct {
	op       opKind
	tok      TokenKind
	callKind CallKind
	flag     bool
	arg      int
	arg2     int
	pos      Pos
	typ      *Type
	typ2     *Type
	fn       *FnDecl
	val      Value
	bytes    []byte
	name     string
}

type loopTarget struct {
	arenaDepth    int
	breakJumps    []int
	continueJumps []int
}

type lowerer struct {
	code        []instr
	arenaDepth  int
	loops       []loopTarget
	placeVisits *uint64
}

func lowerFunc(fn *FnDecl, placeVisits *uint64) []instr {
	l := lowerer{placeVisits: placeVisits}
	l.lowerBlock(fn.Body)
	l.emit(instr{op: opReturnVoid})
	return l.code
}

func lowerExpr(e Expr) []instr {
	var l lowerer
	l.lowerExpr(e)
	l.emit(instr{op: opReturnVal})
	return l.code
}

func (l *lowerer) emit(ins instr) int {
	idx := len(l.code)
	l.code = append(l.code, ins)
	return idx
}

func (l *lowerer) patch(idx, target int) {
	l.code[idx].arg = target
}

func (l *lowerer) lowerBlock(b *Block) {
	for _, st := range b.Stmts {
		l.lowerStmt(st)
	}
}

func (l *lowerer) lowerStmt(st Stmt) {
	switch s := st.(type) {
	case *Block:
		l.lowerBlock(s)
	case *LetDecl:
		if s.Init != nil {
			l.lowerExpr(s.Init)
			l.emit(instr{op: opStoreNewLocal, arg: s.Slot, typ: s.ResolvedType})
		} else {
			l.emit(instr{op: opInitUninitLocal, arg: s.Slot, typ: s.ResolvedType})
		}
	case *AssignStmt:
		if id, ok := s.Target.(*IdentExpr); ok && id.Typ != nil && id.Typ.IsView() && s.Op == TokEq {
			l.lowerExpr(s.Value)
			l.emit(instr{op: opStoreNewLocal, arg: id.Slot, typ: id.Typ})
			return
		}
		l.lowerPlace(s.Target)
		l.emit(instr{op: opCheckPlaceArena})
		l.lowerExpr(s.Value)
		if s.Op == TokEq {
			l.emit(instr{op: opAssign, tok: TokEq})
		} else {
			l.emit(instr{op: opAssign, tok: assignToBinaryOp(s.Op), pos: s.OpPos})
		}
	case *CallStmt:
		l.lowerCall(s.Call)
		if s.Call.Typ != nil {
			l.emit(instr{op: opPopN, arg: 1})
		}
	case *IfStmt:
		l.lowerExpr(s.Cond)
		jFalse := l.emit(instr{op: opJumpIfFalse})
		l.lowerBlock(s.Then)
		if s.Else != nil {
			jEnd := l.emit(instr{op: opJump})
			l.patch(jFalse, len(l.code))
			l.lowerStmt(s.Else)
			l.patch(jEnd, len(l.code))
		} else {
			l.patch(jFalse, len(l.code))
		}
	case *ForRangeStmt:
		l.lowerExpr(s.Start)
		l.lowerExpr(s.End)
		checkPC := len(l.code)
		jExit := l.emit(instr{op: opForRangeCheck, arg2: s.Slot, typ: s.IterType})
		l.loops = append(l.loops, loopTarget{arenaDepth: l.arenaDepth})
		l.lowerBlock(s.Body)
		lt := l.loops[len(l.loops)-1]
		l.loops = l.loops[:len(l.loops)-1]
		stepPC := len(l.code)
		for _, idx := range lt.continueJumps {
			l.patch(idx, stepPC)
		}
		l.emit(instr{op: opForRangeNext, arg: checkPC})
		exitPC := len(l.code)
		l.patch(jExit, exitPC)
		for _, idx := range lt.breakJumps {
			l.patch(idx, exitPC)
		}
		l.emit(instr{op: opPopN, arg: 2})
	case *ForCondStmt:
		checkPC := len(l.code)
		jExit := -1
		if s.Cond != nil {
			l.lowerExpr(s.Cond)
			jExit = l.emit(instr{op: opJumpIfFalse})
		}
		l.loops = append(l.loops, loopTarget{arenaDepth: l.arenaDepth})
		l.lowerBlock(s.Body)
		lt := l.loops[len(l.loops)-1]
		l.loops = l.loops[:len(l.loops)-1]
		for _, idx := range lt.continueJumps {
			l.patch(idx, checkPC)
		}
		l.emit(instr{op: opJump, arg: checkPC})
		exitPC := len(l.code)
		if jExit >= 0 {
			l.patch(jExit, exitPC)
		}
		for _, idx := range lt.breakJumps {
			l.patch(idx, exitPC)
		}
	case *ArenaStmt:
		l.lowerExpr(s.Capacity)
		l.emit(instr{op: opOpenArena, arg: s.Slot, pos: s.Pos})
		l.arenaDepth++
		l.lowerBlock(s.Body)
		l.arenaDepth--
		l.emit(instr{op: opCloseArenas, arg: 1})
	case *BreakStmt:
		lt := &l.loops[len(l.loops)-1]
		if n := l.arenaDepth - lt.arenaDepth; n > 0 {
			l.emit(instr{op: opCloseArenas, arg: n})
		}
		lt.breakJumps = append(lt.breakJumps, l.emit(instr{op: opJump}))
	case *ContinueStmt:
		lt := &l.loops[len(l.loops)-1]
		if n := l.arenaDepth - lt.arenaDepth; n > 0 {
			l.emit(instr{op: opCloseArenas, arg: n})
		}
		lt.continueJumps = append(lt.continueJumps, l.emit(instr{op: opJump}))
	case *ReturnStmt:
		if s.Value != nil {
			l.lowerExpr(s.Value)
			l.emit(instr{op: opReturnVal})
		} else {
			l.emit(instr{op: opReturnVoid})
		}
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

func (l *lowerer) lowerPlace(e Expr) {
	switch x := e.(type) {
	case *ParenExpr:
		l.lowerPlace(x.Inner)
	case *IdentExpr:
		l.emit(instr{op: opPlaceIdent, arg: x.Slot, flag: x.IsGlobal, typ: x.Typ})
	case *FieldExpr:
		l.lowerPlace(x.Base)
		l.emit(instr{op: opPlaceField, arg: x.FieldIdx})
	case *IndexExpr:
		l.lowerPlace(x.Base)
		if k := x.Base.GetType().Kind; k == TySlice || k == TyList || k == TyStr {
			l.emit(instr{op: opCheckPlaceIndexBase})
		}
		l.lowerExpr(x.Index)
		l.emit(instr{op: opPlaceIndex, flag: x.Index.GetType().IsSigned(), pos: x.LBracket})
	default:
		panic(fmt.Sprintf("unexpected place Expr: %T", e))
	}
}

func (l *lowerer) lowerExpr(e Expr) {
	switch x := e.(type) {
	case *IntLitExpr:
		l.emit(instr{op: opPushConst, val: evalIntLit(x)})
	case *FloatLitExpr:
		l.emit(instr{op: opPushConst, val: evalFloatLit(x)})
	case *BoolLitExpr:
		l.emit(instr{op: opPushConst, val: boolVal(x.Val)})
	case *StringLitExpr:
		l.emit(instr{op: opPushString, bytes: x.Val})
	case *IdentExpr:
		l.emit(instr{op: opLoadIdent, arg: x.Slot, flag: x.IsGlobal, typ: x.Typ})
	case *ParenExpr:
		l.lowerExpr(x.Inner)
	case *UnaryExpr:
		l.lowerExpr(x.Operand)
		l.emit(instr{op: opUnary, tok: x.Op, pos: x.OpPos, typ: x.Typ})
	case *BinaryExpr:
		if x.Op == TokAnd {
			l.lowerExpr(x.Left)
			jEnd := l.emit(instr{op: opJumpIfFalseKeep})
			l.lowerExpr(x.Right)
			l.patch(jEnd, len(l.code))
			return
		}
		if x.Op == TokOr {
			l.lowerExpr(x.Left)
			jEnd := l.emit(instr{op: opJumpIfTrueKeep})
			l.lowerExpr(x.Right)
			l.patch(jEnd, len(l.code))
			return
		}
		l.lowerExpr(x.Left)
		l.lowerExpr(x.Right)
		l.emit(instr{op: opBinary, tok: x.Op, pos: x.OpPos, typ: x.Left.GetType()})
	case *FieldExpr:
		if x.IsLen {
			if isPlace(x.Base, l.placeVisits) {
				l.lowerPlace(x.Base)
				l.emit(instr{op: opPlaceLen})
			} else {
				l.lowerExpr(x.Base)
				l.emit(instr{op: opValLen, typ: x.Base.GetType()})
			}
			return
		}
		if isPlace(x.Base, l.placeVisits) {
			l.lowerPlace(x.Base)
			l.emit(instr{op: opPlaceField, arg: x.FieldIdx})
			l.emit(instr{op: opReadPlace})
			return
		}
		l.lowerExpr(x.Base)
		l.emit(instr{op: opValField, arg: x.FieldIdx, typ: x.Base.GetType()})
	case *IndexExpr:
		if isPlace(x.Base, l.placeVisits) {
			l.lowerPlace(x)
			l.emit(instr{op: opReadPlace})
			return
		}
		bt := x.Base.GetType()
		l.lowerExpr(x.Base)
		if k := bt.Kind; k == TySlice || k == TyList || k == TyStr {
			l.emit(instr{op: opCheckValIndexBase, typ: bt})
		}
		l.lowerExpr(x.Index)
		l.emit(instr{op: opValIndex, typ: bt, flag: x.Index.GetType().IsSigned(), pos: x.LBracket})
	case *CallExpr:
		l.lowerCall(x)
	case *StructLitExpr:
		// Each part goes into the value at once, so a call in a later part
		// keeps only bytes of it, not an operand for every part.
		l.emit(instr{op: opNewComposite, typ: x.Typ})
		for i, fi := range x.Fields {
			l.lowerExpr(fi.Value)
			f := x.Typ.Fields[i]
			l.emit(instr{op: opStorePart, arg: int(f.Offset), typ: f.Type})
		}
	case *ArrayLitExpr:
		l.emit(instr{op: opNewComposite, typ: x.Typ})
		for i, el := range x.Elems {
			l.lowerExpr(el)
			l.emit(instr{op: opStorePart, arg: i * int(x.Typ.Elem.Size), typ: x.Typ.Elem})
		}
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

func (l *lowerer) lowerCall(call *CallExpr) {
	switch call.Kind {
	case CallUser:
		borrows := 0
		for i, arg := range call.Args {
			mode := call.Fn.Params[i].Mode
			pt := call.Fn.ParamTypes[i]
			if mode == ModeNone {
				l.lowerExpr(arg)
				l.emit(instr{op: opPushArgVal, typ: pt})
				continue
			}
			if isPlace(arg, l.placeVisits) {
				l.lowerPlace(arg)
				l.emit(instr{op: opPushArgBorrow, typ: pt, flag: mode == ModeMut, name: call.Name})
				borrows++
			} else {
				l.lowerExpr(arg)
				l.emit(instr{op: opPushArgRefVal, typ: pt, typ2: arg.GetType()})
			}
		}
		l.emit(instr{op: opCallUser, fn: call.Fn, pos: call.NamePos, arg: borrows})
	case CallConv:
		l.lowerExpr(call.Args[0])
		l.emit(instr{op: opConv, typ: call.Args[0].GetType(), typ2: call.ConvType, pos: call.NamePos})
	case CallPrint:
		arg := call.Args[0]
		if arg.GetType().Kind == TyStr && isPlace(arg, l.placeVisits) {
			l.lowerPlace(arg)
			l.emit(instr{op: opBuiltin, callKind: CallPrint, typ: TypeStr, flag: true})
		} else {
			l.lowerExpr(arg)
			l.emit(instr{op: opBuiltin, callKind: CallPrint, typ: arg.GetType(), flag: false})
		}
	case CallAssert:
		l.lowerExpr(call.Args[0])
		l.emit(instr{op: opBuiltin, callKind: CallAssert, pos: call.NamePos})
	case CallSelect:
		l.lowerExpr(call.Args[0])
		l.lowerExpr(call.Args[1])
		l.lowerExpr(call.Args[2])
		l.emit(instr{op: opBuiltin, callKind: CallSelect})
	case CallCopy:
		l.lowerPlace(call.Args[0])
		l.emit(instr{op: opReadPlace})
	case CallZeroed:
		l.emit(instr{op: opBuiltin, callKind: CallZeroed, typ: call.Typ})
	case CallFilled:
		l.lowerExpr(call.Args[0])
		l.emit(instr{op: opBuiltin, callKind: CallFilled, typ: call.Typ})
	case CallClockNs:
		l.emit(instr{op: opBuiltin, callKind: CallClockNs})
	case CallWrappingAdd, CallWrappingSub, CallWrappingMul, CallWrappingShl:
		l.lowerExpr(call.Args[0])
		l.lowerExpr(call.Args[1])
		l.emit(instr{op: opBuiltin, callKind: call.Kind, typ: call.Typ, pos: call.NamePos})
	case CallWrappingNeg:
		l.lowerExpr(call.Args[0])
		l.emit(instr{op: opBuiltin, callKind: CallWrappingNeg, typ: call.Typ, pos: call.NamePos})
	case CallAllocZeroed:
		l.lowerPlace(call.Args[0])
		l.emit(instr{op: opPushArgBorrow, typ: TypeArena, flag: true, name: "alloc_zeroed"})
		l.lowerExpr(call.Args[1])
		l.emit(instr{op: opBuiltin, callKind: CallAllocZeroed, typ: call.Typ, pos: call.NamePos})
	case CallAllocFilled:
		l.lowerPlace(call.Args[0])
		l.emit(instr{op: opPushArgBorrow, typ: TypeArena, flag: true, name: "alloc_filled"})
		l.lowerExpr(call.Args[1])
		l.lowerExpr(call.Args[2])
		l.emit(instr{op: opBuiltin, callKind: CallAllocFilled, typ: call.Typ, pos: call.NamePos})
	case CallAllocList:
		l.lowerPlace(call.Args[0])
		l.emit(instr{op: opPushArgBorrow, typ: TypeArena, flag: true, name: "alloc_list"})
		l.lowerExpr(call.Args[1])
		l.emit(instr{op: opBuiltin, callKind: CallAllocList, typ: call.Typ, pos: call.NamePos})
	case CallAppend:
		l.lowerPlace(call.Args[0])
		l.emit(instr{op: opPushArgBorrow, typ: call.Args[0].GetType(), flag: true, name: "append"})
		l.lowerExpr(call.Args[1])
		l.emit(instr{op: opBuiltin, callKind: CallAppend, typ: call.Args[0].GetType().Elem, pos: call.NamePos})
	case CallClear:
		l.lowerPlace(call.Args[0])
		l.emit(instr{op: opBuiltin, callKind: CallClear, typ: call.Args[0].GetType()})
	case CallCopyString:
		l.lowerPlace(call.Args[0])
		l.emit(instr{op: opPushArgBorrow, typ: TypeArena, flag: true, name: "copy_string"})
		borrows := 1
		if isPlace(call.Args[1], l.placeVisits) {
			l.lowerPlace(call.Args[1])
			l.emit(instr{op: opPushArgBorrow, typ: sliceU8Type, flag: false, name: "copy_string"})
			borrows = 2
		} else {
			l.lowerExpr(call.Args[1])
			l.emit(instr{op: opPushArgRefSlice, typ: call.Args[1].GetType()})
		}
		l.emit(instr{op: opBuiltin, callKind: CallCopyString, pos: call.NamePos, arg: borrows})
	case CallIsUTF8:
		arg := call.Args[0]
		if isPlace(arg, l.placeVisits) {
			l.lowerPlace(arg)
			l.emit(instr{op: opBuiltin, callKind: CallIsUTF8, flag: true})
		} else {
			l.lowerExpr(arg)
			l.emit(instr{op: opBuiltin, callKind: CallIsUTF8, typ: arg.GetType(), flag: false})
		}
	default:
		panic(fmt.Sprintf("unexpected CallKind: %d", call.Kind))
	}
}
