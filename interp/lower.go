package interp

import "fmt"

type opKind uint8

const (
	opPushConst opKind = iota + 1
	opPushString
	opLoadIdent
	opMoveIdent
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
	opDefer
	opEndDefer
	opLeave
	opPlaceIdent
	opPlaceField
	opPlacePoolRows
	opPlaceMapKeys
	opPlaceMapValues
	opPlaceSoaCol
	opCheckPlaceIndexBase
	opPlaceIndex
	opCheckPlaceArena
	opReadPlace
	opAssign
	opPlaceLen
	opValLen
	opValField
	opSwizzle
	opCheckValIndexBase
	opValIndex
	opNewComposite
	opStorePart
	opPushArgVal
	opPushArgRefVal
	opPushArgBorrow
	opPushArgRefSlice
	opCallUser
	opCallExtern
	opQuestion
	opReturnVal
	opReturnVoid
	opBuiltin
	opMatch
	opMakeCase
)

// matchTarget is where opMatch goes for one case: the first instruction of
// its arm, and the slot of the payload name, or -1.
type matchTarget struct {
	pc      int
	slot    int
	isBytes bool
}

// instrExtra holds the rare or large fields of an instruction so that instr
// stays below 100 bytes.
type instrExtra struct {
	callKind CallKind
	pos      Pos
	typ2     *Type
	fn       *FnDecl
	ext      *ExternDecl
	bytes    []byte
	name     string
	arms     []matchTarget
}

type instr struct {
	op       opKind
	flag     bool
	isScalar bool
	isBytes  bool
	tok      TokenKind
	arg      int
	arg2     int
	typ      *Type
	extra    *instrExtra
	val      Value
}

// noItem stands for no opDefer or opOpenArena: nothing to do on leaving.
const noItem = -1

type loopTarget struct {
	item          int
	breakJumps    []int
	continueJumps []int
}

type lowerer struct {
	code []instr
	fn   *FnDecl // nil for a constant expression
	// item is the first thing to do on leaving at the current place: the index
	// of the last opDefer or opOpenArena of the blocks around it, or noItem.
	// Each of them has the one before it as arg2. The source tells this order:
	// a defer stands directly in its block, and a statement that no path
	// reaches is an error (8.6).
	item        int
	loops       []loopTarget
	placeVisits *uint64
}

func lowerFunc(fn *FnDecl, placeVisits *uint64) []instr {
	l := lowerer{fn: fn, item: noItem, placeVisits: placeVisits}
	l.lowerBlock(fn.Body)
	l.emit(instr{op: opReturnVoid})
	return l.code
}

func lowerExpr(e Expr) []instr {
	l := lowerer{item: noItem}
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

// leaveTo leaves the blocks inside the place where the item was item. Every way
// out of a block comes here: its end, break, continue, return and `?`.
func (l *lowerer) leaveTo(item int) {
	if l.item != item {
		l.emit(instr{op: opLeave, arg: item})
	}
}

// lowerReturn leaves the function. The value it returns, if any, is on the
// operand stack already, so no registered call can change it (7.12).
func (l *lowerer) lowerReturn(op opKind) {
	l.leaveTo(noItem)
	l.emit(instr{op: op})
}

func (l *lowerer) lowerBlock(b *Block) {
	item := l.item
	for _, st := range b.Stmts {
		l.lowerStmt(st)
	}
	l.leaveTo(item)
	l.item = item
}

func (l *lowerer) lowerStmt(st Stmt) {
	switch s := st.(type) {
	case *Block:
		l.lowerBlock(s)
	case *LetDecl:
		if s.Init != nil {
			l.lowerExpr(s.Init)
			l.emit(instr{op: opStoreNewLocal, arg: s.Slot, isBytes: s.IsBytes, typ: s.ResolvedType})
		} else {
			l.emit(instr{op: opInitUninitLocal, arg: s.Slot, isBytes: s.IsBytes, typ: s.ResolvedType})
		}
	case *AssignStmt:
		// No checked program assigns a view (E5003). The tests of closed arenas
		// run unchecked programs that let a view leave its arena this way.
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
			l.emit(instr{op: opAssign, tok: assignToBinaryOp(s.Op), extra: &instrExtra{pos: s.OpPos, typ2: s.Value.GetType()}})
		}
	case *CallStmt:
		l.lowerCall(s.Call)
		if s.Call.Typ != nil {
			l.emit(instr{op: opPopN, arg: 1})
		}
	case *DeferStmt:
		idx := l.emit(instr{op: opDefer, arg2: l.item})
		l.lowerCall(s.Call)
		l.emit(instr{op: opEndDefer})
		l.patch(idx, len(l.code))
		l.item = idx
	case *IfStmt:
		var endJumps []int
		for cur := s; ; {
			l.lowerExpr(cur.Cond)
			jFalse := l.emit(instr{op: opJumpIfFalse})
			l.lowerBlock(cur.Then)
			if cur.Else == nil {
				l.patch(jFalse, len(l.code))
				break
			}
			endJumps = append(endJumps, l.emit(instr{op: opJump}))
			l.patch(jFalse, len(l.code))
			if next, ok := cur.Else.(*IfStmt); ok {
				cur = next
				continue
			}
			l.lowerStmt(cur.Else)
			break
		}
		endPC := len(l.code)
		for _, jEnd := range endJumps {
			l.patch(jEnd, endPC)
		}
	case *ForRangeStmt:
		l.lowerExpr(s.Start)
		l.lowerExpr(s.End)
		checkPC := len(l.code)
		jExit := l.emit(instr{op: opForRangeCheck, arg2: s.Slot, typ: s.IterType})
		l.loops = append(l.loops, loopTarget{item: l.item})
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
		l.loops = append(l.loops, loopTarget{item: l.item})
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
		item := l.item
		l.item = l.emit(instr{op: opOpenArena, arg: s.Slot, arg2: item, extra: &instrExtra{pos: s.Pos}})
		l.lowerBlock(s.Body)
		l.leaveTo(item)
		l.item = item
	case *BreakStmt:
		lt := &l.loops[len(l.loops)-1]
		l.leaveTo(lt.item)
		lt.breakJumps = append(lt.breakJumps, l.emit(instr{op: opJump}))
	case *ContinueStmt:
		lt := &l.loops[len(l.loops)-1]
		l.leaveTo(lt.item)
		lt.continueJumps = append(lt.continueJumps, l.emit(instr{op: opJump}))
	case *ReturnStmt:
		if s.Value != nil {
			l.lowerExpr(s.Value)
			l.lowerReturn(opReturnVal)
		} else {
			l.lowerReturn(opReturnVoid)
		}
	case *MatchStmt:
		// opMatch pops the value and jumps to the arm of its case, which
		// leaves nothing on the operand stack, so break, continue and return
		// leave an arm as they leave any block.
		l.lowerExpr(s.Subject)
		st := s.Subject.GetType()
		targets := make([]matchTarget, len(st.Cases))
		for i := range targets {
			targets[i] = matchTarget{pc: -1, slot: -1}
		}
		matchPC := l.emit(instr{op: opMatch, typ: st})
		var ends []int
		for _, arm := range s.Arms {
			targets[arm.CaseIdx] = matchTarget{pc: len(l.code), slot: arm.Slot, isBytes: arm.IsBytes}
			l.lowerBlock(arm.Body)
			ends = append(ends, l.emit(instr{op: opJump}))
		}
		l.code[matchPC].extra = &instrExtra{arms: targets}
		for _, j := range ends {
			l.patch(j, len(l.code))
		}
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

func (l *lowerer) lowerPlace(e Expr) {
	var buf [8]Expr
	chain := buf[:0]
	cur := e
	for {
		switch x := cur.(type) {
		case *ParenExpr:
			cur = x.Inner
		case *FieldExpr:
			chain = append(chain, x)
			cur = x.Base
		case *IndexExpr:
			chain = append(chain, x)
			cur = x.Base
		case *IdentExpr:
			l.emit(instr{op: opPlaceIdent, arg: x.Slot, flag: x.IsGlobal, isScalar: x.IsScalar, isBytes: x.IsBytes, typ: x.Typ})
			goto emitChain
		default:
			panic(fmt.Sprintf("unexpected place Expr: %T", cur))
		}
	}
emitChain:
	for i := len(chain) - 1; i >= 0; i-- {
		switch x := chain[i].(type) {
		case *FieldExpr:
			if x.IsRows {
				l.emit(instr{op: opPlacePoolRows, typ: x.Typ})
			} else if x.IsMapKeys {
				l.emit(instr{op: opPlaceMapKeys, typ: x.Typ})
			} else if x.IsMapValues {
				l.emit(instr{op: opPlaceMapValues, typ: x.Typ})
			} else if x.IsSoaCol {
				l.emit(instr{op: opPlaceSoaCol, arg: x.FieldIdx, typ: x.Typ})
			} else {
				l.emit(instr{op: opPlaceField, arg: x.FieldIdx})
			}
		case *IndexExpr:
			// Only reference-stored indexable bases (slices, column slices, lists,
			// strings and pool rows) hold a ref/arena that must be checked before
			// the index runs; arrays and column arrays are byte-stored with a fixed
			// length and check their memory when the resulting place is used.
			if bt := x.Base.GetType(); bt.isIndexable() && bt.storage() == storeRef {
				l.emit(instr{op: opCheckPlaceIndexBase})
			}
			l.lowerExpr(x.Index)
			l.emit(instr{op: opPlaceIndex, flag: x.Index.GetType().IsSigned(), extra: &instrExtra{pos: x.LBracket}})
		default:
			panic(fmt.Sprintf("unexpected place Expr: %T", chain[i]))
		}
	}
}

func (l *lowerer) lowerPostfix(e Expr) {
	var buf [8]Expr
	chain := buf[:0]
	cur := e
	for {
		switch x := cur.(type) {
		case *ParenExpr:
			cur = x.Inner
		case *FieldExpr:
			if x.IsLen {
				if isPlace(x.Base, l.placeVisits) {
					l.lowerPlace(x.Base)
					l.emit(instr{op: opPlaceLen})
					goto emitChain
				}
				chain = append(chain, x)
				cur = x.Base
				continue
			}
			if !x.IsSwizzle && isPlace(x.Base, l.placeVisits) {
				l.lowerPlace(x)
				l.emit(instr{op: opReadPlace})
				goto emitChain
			}
			chain = append(chain, x)
			cur = x.Base
		case *IndexExpr:
			if !x.Base.GetType().IsLanesOrMask() && isPlace(x.Base, l.placeVisits) {
				l.lowerPlace(x)
				l.emit(instr{op: opReadPlace})
				goto emitChain
			}
			chain = append(chain, x)
			cur = x.Base
		default:
			l.lowerExpr(cur)
			goto emitChain
		}
	}
emitChain:
	for i := len(chain) - 1; i >= 0; i-- {
		switch x := chain[i].(type) {
		case *FieldExpr:
			if x.IsLen {
				l.emit(instr{op: opValLen, typ: x.Base.GetType()})
			} else if x.IsSwizzle {
				packed := 0
				for j := range x.SwizzleLen {
					packed |= int(x.Swizzle[j]) << (j * 2)
				}
				l.emit(instr{op: opSwizzle, typ: x.Typ, arg: packed, arg2: x.SwizzleLen})
			} else {
				l.emit(instr{op: opValField, arg: x.FieldIdx, typ: x.Base.GetType()})
			}
		case *IndexExpr:
			bt := x.Base.GetType()
			// Non-place index bases need checkRef only when reference-stored (arrays
			// and column arrays are plain byte values); TyPoolRows is excluded
			// because pool.rows is always a place (20.1) and never a value.
			if bt.isIndexable() && bt.storage() == storeRef && !bt.isRowsView() {
				l.emit(instr{op: opCheckValIndexBase, typ: bt})
			}
			l.lowerExpr(x.Index)
			l.emit(instr{op: opValIndex, typ: bt, flag: x.Index.GetType().IsSigned(), extra: &instrExtra{pos: x.LBracket}})
		default:
			panic(fmt.Sprintf("unexpected postfix Expr: %T", chain[i]))
		}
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
		l.emit(instr{op: opPushString, extra: &instrExtra{bytes: x.Val}})
	case *ByteLitExpr:
		l.emit(instr{op: opPushConst, val: Value{u: uint64(x.Val)}})
	case *IdentExpr:
		l.emit(instr{op: opLoadIdent, arg: x.Slot, flag: x.IsGlobal, isScalar: x.IsScalar, isBytes: x.IsBytes, typ: x.Typ})
	case *MoveExpr:
		l.emit(instr{op: opMoveIdent, arg: x.Slot, isScalar: x.IsScalar, isBytes: x.IsBytes, typ: x.Typ})
	case *ParenExpr, *FieldExpr, *IndexExpr:
		l.lowerPostfix(e)
	case *UnaryExpr:
		l.lowerExpr(x.Operand)
		l.emit(instr{op: opUnary, tok: x.Op, typ: x.Typ, extra: &instrExtra{pos: x.OpPos}})
	case *BinaryExpr:
		var spine []*BinaryExpr
		var cur Expr = x
		for {
			b, ok := cur.(*BinaryExpr)
			if !ok {
				break
			}
			spine = append(spine, b)
			cur = b.Left
		}
		l.lowerExpr(cur)
		for i := len(spine) - 1; i >= 0; i-- {
			b := spine[i]
			if b.Op == TokAnd {
				jEnd := l.emit(instr{op: opJumpIfFalseKeep})
				l.lowerExpr(b.Right)
				l.patch(jEnd, len(l.code))
				continue
			}
			if b.Op == TokOr {
				jEnd := l.emit(instr{op: opJumpIfTrueKeep})
				l.lowerExpr(b.Right)
				l.patch(jEnd, len(l.code))
				continue
			}
			l.lowerExpr(b.Right)
			l.emit(instr{op: opBinary, tok: b.Op, typ: b.Left.GetType(), extra: &instrExtra{pos: b.OpPos, typ2: b.Right.GetType()}})
		}
	case *CallExpr:
		l.lowerCall(x)
	case *StructLitExpr:
		// Each part goes into the value at once, so a call in a later part
		// keeps only bytes of it, not an operand for every part.
		l.emit(instr{op: opNewComposite, typ: x.Typ})
		for i, fi := range x.Fields {
			f := x.Typ.Fields[i]
			if x.Typ.IsPoolStruct && f.Type.Kind == TyPool {
				l.lowerExpr(fi.Value)
				l.emit(instr{op: opStorePart, arg: int(f.Offset), arg2: i, typ: f.Type})
			} else {
				l.lowerCompositePart(fi.Value, int(f.Offset), f.Type)
			}
		}
	case *ArrayLitExpr:
		l.emit(instr{op: opNewComposite, typ: x.Typ})
		stride := int(x.Typ.Elem.Size)
		for i, el := range x.Elems {
			l.lowerCompositePart(el, i*stride, x.Typ.Elem)
		}
	case *CaseValueExpr:
		for _, a := range x.Args {
			l.lowerExpr(a)
		}
		l.emit(instr{op: opMakeCase, typ: x.Typ, arg: x.CaseIdx})
	case *QuestionExpr:
		l.lowerExpr(x.Operand)
		idx := l.emit(instr{op: opQuestion, typ: x.Operand.GetType(), extra: &instrExtra{typ2: l.fn.ReturnType}})
		l.lowerReturn(opReturnVal)
		l.patch(idx, len(l.code))
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

// lowerCompositePart lowers e directly into the composite value on top of the
// operand stack at byte offset off. Nested array literals and non-pool struct
// literals write their parts straight into the outer buffer instead of
// allocating a copy per level.
func (l *lowerer) lowerCompositePart(e Expr, off int, typ *Type) {
	for {
		if p, ok := e.(*ParenExpr); ok {
			e = p.Inner
			continue
		}
		break
	}
	switch x := e.(type) {
	case *ArrayLitExpr:
		if x.Typ.Len > 0 {
			stride := int(x.Typ.Elem.Size)
			for i, el := range x.Elems {
				l.lowerCompositePart(el, off+i*stride, x.Typ.Elem)
			}
		}
		return
	case *StructLitExpr:
		if !x.Typ.IsPoolStruct {
			for i, fi := range x.Fields {
				f := x.Typ.Fields[i]
				l.lowerCompositePart(fi.Value, off+int(f.Offset), f.Type)
			}
			return
		}
	}
	l.lowerExpr(e)
	l.emit(instr{op: opStorePart, arg: off, typ: typ})
}

func (l *lowerer) lowerCall(call *CallExpr) {
	switch call.Kind {
	case CallUser, CallExtern:
		params, paramTypes := callSignature(call)
		isUser := call.Kind == CallUser
		borrows := 0
		for i, arg := range call.Args {
			mode := params[i].Mode
			pt := paramTypes[i]
			if mode == ModeNone || mode == ModeMove {
				l.lowerExpr(arg)
				if isUser && pt.storage() != storeScalar {
					l.emit(instr{op: opPushArgVal, typ: pt})
				}
				continue
			}
			if isPlace(arg, l.placeVisits) {
				l.lowerPlace(arg)
				l.emit(instr{op: opPushArgBorrow, typ: pt, flag: mode == ModeMut, extra: &instrExtra{name: call.Name}})
				borrows++
			} else {
				l.lowerExpr(arg)
				l.emit(instr{op: opPushArgRefVal, typ: pt, extra: &instrExtra{typ2: arg.GetType()}})
			}
		}
		if isUser {
			l.emit(instr{op: opCallUser, arg: borrows, extra: &instrExtra{fn: call.Fn, pos: call.NamePos}})
		} else {
			l.emit(instr{op: opCallExtern, arg: borrows, extra: &instrExtra{ext: call.Extern, pos: call.NamePos}})
		}
	case CallConv:
		l.lowerExpr(call.Args[0])
		l.emit(instr{op: opConv, typ: call.Args[0].GetType(), extra: &instrExtra{typ2: call.ConvType, pos: call.NamePos}})
	case CallUnresolved:
		panic("unresolved call: " + call.Name)
	default:
		l.lowerBuiltin(call)
	}
}

// isPureZeroFill reports whether e is zeroed() or filled(...) over such
// expressions, with no side effects or stops.
func isPureZeroFill(e Expr) bool {
	for {
		p, ok := e.(*ParenExpr)
		if !ok {
			break
		}
		e = p.Inner
	}
	call, ok := e.(*CallExpr)
	if !ok {
		return false
	}
	switch call.Kind {
	case CallZeroed:
		return true
	case CallFilled:
		return len(call.Args) == 1 && isPureZeroFill(call.Args[0])
	default:
		return false
	}
}

// lowerBuiltin lowers the arguments of a built-in by their modes: values go
// to the operand stack, copied places are read whole, and borrowed arguments
// go to the call arguments, a place as a pending borrow. opBuiltin then pops
// them, with ins.arg the number of pending borrows, ins.typ the type of the
// call and ins.extra.typ2 the type of the first argument.
func (l *lowerer) lowerBuiltin(call *CallExpr) {
	// Looked up before the arguments, so that a call without arguments of a
	// kind that is not a built-in fails too.
	if _, ok := builtinTable[call.Kind]; !ok {
		panic(fmt.Sprintf("unexpected CallKind %d: %s", call.Kind, call.Name))
	}
	// An array of length 0 filled with zeroed()/filled(...) holds no elements:
	// do not build the element value.
	if call.Kind == CallFilled && (call.Typ.Kind == TyArray || call.Typ.Kind == TySoaArray) && call.Typ.Len == 0 && len(call.Args) == 1 && isPureZeroFill(call.Args[0]) {
		l.emit(instr{op: opBuiltin, typ: call.Typ, extra: &instrExtra{callKind: CallZeroed, pos: call.NamePos}})
		return
	}
	borrows := 0
	flag := false
	for i, arg := range call.Args {
		p := builtinArg(call, i)
		if p.isIndex {
			flag = arg.GetType().IsSigned()
		}
		switch p.mode {
		case argValue:
			l.lowerExpr(arg)
		case argPlaceRead:
			l.lowerPlace(arg)
			l.emit(instr{op: opReadPlace})
		case argMut, argRef:
			switch {
			case p.mode == argMut || isPlace(arg, l.placeVisits):
				l.lowerPlace(arg)
				l.emit(instr{op: opPushArgBorrow, typ: p.typ, flag: p.mode == argMut, extra: &instrExtra{name: call.Name}})
				borrows++
			case p.typ.Kind == TySlice:
				l.lowerExpr(arg)
				l.emit(instr{op: opPushArgRefSlice, typ: p.typ, extra: &instrExtra{typ2: arg.GetType()}})
			default:
				l.lowerExpr(arg)
				l.emit(instr{op: opPushArgRefVal, typ: p.typ, extra: &instrExtra{typ2: arg.GetType()}})
			}
		default:
			panic(fmt.Sprintf("unexpected argMode: %d", p.mode))
		}
	}
	var argTyp *Type
	if len(call.Args) > 0 {
		argTyp = call.Args[0].GetType()
	}
	l.emit(instr{op: opBuiltin, typ: call.Typ, extra: &instrExtra{callKind: call.Kind, typ2: argTyp, pos: call.NamePos}, arg: borrows, flag: flag})
}
