package interp

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

const StackBudget int64 = 64 * 1024 * 1024

type Value struct {
	u uint64
	b []byte
}

type StopError struct {
	Code       string
	Pos        Pos
	Msg        string
	IsWriteErr bool
}

type RunOptions struct {
	VirtualClock bool
	WriteLine    func([]byte) error
}

type flowKind int

const (
	flowNormal flowKind = iota
	flowBreak
	flowContinue
	flowReturn
)

type evaluator struct {
	globals      []Value
	virtualClock bool
	clockCalls   uint64
	startTime    time.Time
	stackUsed    int64
	writeLine    func([]byte) error
}

func stopf(code string, pos Pos, msg string) {
	panic(&StopError{Code: code, Pos: pos, Msg: msg})
}

func Run(cp *CheckedProgram, opts RunOptions) (stop *StopError) {
	defer func() {
		if r := recover(); r != nil {
			if se, ok := r.(*StopError); ok {
				stop = se
				return
			}
			panic(r)
		}
	}()
	ev := &evaluator{
		globals:      cp.GlobalVals,
		virtualClock: opts.VirtualClock,
		startTime:    time.Now(),
		stackUsed:    cp.Main.FrameCost,
		writeLine:    opts.WriteLine,
	}
	ev.callFunc(cp.Main, nil)
	return nil
}

func evalConstExpr(e Expr, globals []Value) (val Value, stop *StopError) {
	defer func() {
		if r := recover(); r != nil {
			if se, ok := r.(*StopError); ok {
				stop = se
				return
			}
			panic(r)
		}
	}()
	ev := &evaluator{globals: globals}
	return ev.evalExpr(e, nil), nil
}

func zeroVal(typ *Type) Value {
	if typ.IsComposite() {
		return Value{b: make([]byte, typ.Size)}
	}
	return Value{}
}

func cloneVal(typ *Type, v Value) Value {
	if typ.IsComposite() {
		cp := make([]byte, len(v.b))
		copy(cp, v.b)
		return Value{b: cp}
	}
	return v
}

func readVal(buf []byte, off int64, typ *Type) Value {
	switch typ.Kind {
	case TyI8:
		return Value{u: uint64(int64(int8(buf[off])))}
	case TyU8, TyBool:
		return Value{u: uint64(buf[off])}
	case TyI16:
		return Value{u: uint64(int64(int16(binary.LittleEndian.Uint16(buf[off:]))))}
	case TyU16:
		return Value{u: uint64(binary.LittleEndian.Uint16(buf[off:]))}
	case TyI32:
		return Value{u: uint64(int64(int32(binary.LittleEndian.Uint32(buf[off:]))))}
	case TyU32, TyF32:
		return Value{u: uint64(binary.LittleEndian.Uint32(buf[off:]))}
	case TyI64, TyU64, TyF64:
		return Value{u: binary.LittleEndian.Uint64(buf[off:])}
	case TyStruct, TyArray:
		cp := make([]byte, typ.Size)
		copy(cp, buf[off:off+typ.Size])
		return Value{b: cp}
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", typ.Kind))
	}
}

func writeVal(buf []byte, off int64, typ *Type, v Value) {
	switch typ.Kind {
	case TyI8, TyU8, TyBool:
		buf[off] = byte(v.u)
	case TyI16, TyU16:
		binary.LittleEndian.PutUint16(buf[off:], uint16(v.u))
	case TyI32, TyU32, TyF32:
		binary.LittleEndian.PutUint32(buf[off:], uint32(v.u))
	case TyI64, TyU64, TyF64:
		binary.LittleEndian.PutUint64(buf[off:], v.u)
	case TyStruct, TyArray:
		copy(buf[off:off+typ.Size], v.b)
	default:
		panic(fmt.Sprintf("unexpected type kind: %d", typ.Kind))
	}
}

func (ev *evaluator) callFunc(fn *FnDecl, args []Value) Value {
	locals := make([]Value, fn.NumSlots)
	for i, arg := range args {
		locals[i] = cloneVal(fn.ParamTypes[i], arg)
	}
	flow, retVal := ev.evalBlock(fn.Body, locals)
	if flow == flowReturn {
		return retVal
	}
	return Value{}
}

func (ev *evaluator) evalBlock(b *Block, locals []Value) (flowKind, Value) {
	for _, st := range b.Stmts {
		if flow, val := ev.evalStmt(st, locals); flow != flowNormal {
			return flow, val
		}
	}
	return flowNormal, Value{}
}

func (ev *evaluator) evalLoopIter(body *Block, locals []Value) (done bool, flow flowKind, val Value) {
	flow, val = ev.evalBlock(body, locals)
	switch flow {
	case flowNormal, flowContinue:
		return false, flowNormal, Value{}
	case flowBreak:
		return true, flowNormal, Value{}
	case flowReturn:
		return true, flowReturn, val
	default:
		panic(fmt.Sprintf("unexpected flowKind: %d", flow))
	}
}

func (ev *evaluator) evalStmt(st Stmt, locals []Value) (flowKind, Value) {
	switch s := st.(type) {
	case *Block:
		return ev.evalBlock(s, locals)
	case *LetDecl:
		if s.Init != nil {
			locals[s.Slot] = cloneVal(s.ResolvedType, ev.evalExpr(s.Init, locals))
		}
		return flowNormal, Value{}
	case *AssignStmt:
		ev.evalAssign(s, locals)
		return flowNormal, Value{}
	case *CallStmt:
		ev.evalCall(s.Call, locals)
		return flowNormal, Value{}
	case *IfStmt:
		if ev.evalExpr(s.Cond, locals).u != 0 {
			return ev.evalBlock(s.Then, locals)
		}
		if s.Else != nil {
			return ev.evalStmt(s.Else, locals)
		}
		return flowNormal, Value{}
	case *ForRangeStmt:
		startV := ev.evalExpr(s.Start, locals)
		endV := ev.evalExpr(s.End, locals)
		if s.IterType.IsSigned() {
			for cur, end := int64(startV.u), int64(endV.u); cur < end; cur++ {
				locals[s.Slot] = Value{u: uint64(cur)}
				if done, flow, val := ev.evalLoopIter(s.Body, locals); done {
					return flow, val
				}
			}
		} else {
			for cur, end := startV.u, endV.u; cur < end; cur++ {
				locals[s.Slot] = Value{u: cur}
				if done, flow, val := ev.evalLoopIter(s.Body, locals); done {
					return flow, val
				}
			}
		}
		return flowNormal, Value{}
	case *ForCondStmt:
		for {
			if s.Cond != nil && ev.evalExpr(s.Cond, locals).u == 0 {
				return flowNormal, Value{}
			}
			if done, flow, val := ev.evalLoopIter(s.Body, locals); done {
				return flow, val
			}
		}
	case *BreakStmt:
		return flowBreak, Value{}
	case *ContinueStmt:
		return flowContinue, Value{}
	case *ReturnStmt:
		if s.Value != nil {
			return flowReturn, ev.evalExpr(s.Value, locals)
		}
		return flowReturn, Value{}
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

func (ev *evaluator) evalAssign(s *AssignStmt, locals []Value) {
	if id, ok := s.Target.(*IdentExpr); ok {
		rhs := ev.evalExpr(s.Value, locals)
		if s.Op == TokEq {
			locals[id.Slot] = cloneVal(id.Typ, rhs)
		} else {
			locals[id.Slot] = evalBinaryOp(assignToBinaryOp(s.Op), s.OpPos, id.Typ, locals[id.Slot], rhs)
		}
		return
	}
	buf, off, typ := ev.resolvePlace(s.Target, locals)
	rhs := ev.evalExpr(s.Value, locals)
	if s.Op == TokEq {
		writeVal(buf, off, typ, rhs)
		return
	}
	res := evalBinaryOp(assignToBinaryOp(s.Op), s.OpPos, typ, readVal(buf, off, typ), rhs)
	writeVal(buf, off, typ, res)
}

func assignToBinaryOp(op TokenKind) TokenKind {
	switch op {
	case TokPlusEq:
		return TokPlus
	case TokMinusEq:
		return TokMinus
	case TokStarEq:
		return TokStar
	case TokSlashEq:
		return TokSlash
	case TokPercentEq:
		return TokPercent
	case TokAmpEq:
		return TokAmp
	case TokPipeEq:
		return TokPipe
	case TokCaretEq:
		return TokCaret
	case TokShlEq:
		return TokShl
	case TokShrEq:
		return TokShr
	default:
		panic(fmt.Sprintf("unexpected assign op: %d", op))
	}
}

func (ev *evaluator) resolvePlace(e Expr, locals []Value) ([]byte, int64, *Type) {
	switch x := e.(type) {
	case *ParenExpr:
		return ev.resolvePlace(x.Inner, locals)
	case *IdentExpr:
		if x.IsGlobal {
			return ev.globals[x.Slot].b, 0, x.Typ
		}
		return locals[x.Slot].b, 0, x.Typ
	case *FieldExpr:
		buf, off, bt := ev.resolvePlace(x.Base, locals)
		f := bt.Fields[x.FieldIdx]
		return buf, off + f.Offset, f.Type
	case *IndexExpr:
		buf, off, bt := ev.resolvePlace(x.Base, locals)
		idx := ev.evalIndex(x.Index, bt.Len, x.LBracket, locals)
		return buf, off + idx*bt.Elem.Size, bt.Elem
	default:
		panic(fmt.Sprintf("unexpected Expr in resolvePlace: %T", e))
	}
}

func (ev *evaluator) checkPlaceIndices(e Expr, locals []Value) {
	switch x := e.(type) {
	case *ParenExpr:
		ev.checkPlaceIndices(x.Inner, locals)
	case *IdentExpr:
	case *FieldExpr:
		ev.checkPlaceIndices(x.Base, locals)
	case *IndexExpr:
		ev.checkPlaceIndices(x.Base, locals)
		ev.evalIndex(x.Index, x.Base.GetType().Len, x.LBracket, locals)
	default:
		panic(fmt.Sprintf("unexpected Expr in checkPlaceIndices: %T", e))
	}
}

func (ev *evaluator) evalIndex(idxExpr Expr, length int64, lbr Pos, locals []Value) int64 {
	iv := ev.evalExpr(idxExpr, locals)
	if idxExpr.GetType().IsSigned() {
		idx := int64(iv.u)
		if idx < 0 || idx >= length {
			stopf("R0201", lbr, "index out of bounds")
		}
		return idx
	}
	if iv.u >= uint64(length) {
		stopf("R0201", lbr, "index out of bounds")
	}
	return int64(iv.u)
}

func (ev *evaluator) evalExpr(e Expr, locals []Value) Value {
	switch x := e.(type) {
	case *IntLitExpr:
		return evalIntLit(x)
	case *FloatLitExpr:
		return evalFloatLit(x)
	case *BoolLitExpr:
		return boolVal(x.Val)
	case *IdentExpr:
		if x.IsGlobal {
			return cloneVal(x.Typ, ev.globals[x.Slot])
		}
		return cloneVal(x.Typ, locals[x.Slot])
	case *ParenExpr:
		return ev.evalExpr(x.Inner, locals)
	case *UnaryExpr:
		return evalUnaryOp(x.Op, x.OpPos, x.Typ, ev.evalExpr(x.Operand, locals))
	case *BinaryExpr:
		if x.Op == TokAnd || x.Op == TokOr {
			lv := ev.evalExpr(x.Left, locals)
			if (x.Op == TokAnd && lv.u == 0) || (x.Op == TokOr && lv.u != 0) {
				return lv
			}
			return ev.evalExpr(x.Right, locals)
		}
		lv := ev.evalExpr(x.Left, locals)
		rv := ev.evalExpr(x.Right, locals)
		return evalBinaryOp(x.Op, x.OpPos, x.Left.GetType(), lv, rv)
	case *FieldExpr:
		if x.IsLen {
			if isPlace(x.Base) {
				ev.checkPlaceIndices(x.Base, locals)
			} else {
				ev.evalExpr(x.Base, locals)
			}
			return Value{u: uint64(x.Base.GetType().Len)}
		}
		if isPlace(x.Base) {
			buf, off, bt := ev.resolvePlace(x.Base, locals)
			f := bt.Fields[x.FieldIdx]
			return readVal(buf, off+f.Offset, f.Type)
		}
		bv := ev.evalExpr(x.Base, locals)
		f := x.Base.GetType().Fields[x.FieldIdx]
		return readVal(bv.b, f.Offset, f.Type)
	case *IndexExpr:
		if isPlace(x.Base) {
			buf, off, bt := ev.resolvePlace(x.Base, locals)
			idx := ev.evalIndex(x.Index, bt.Len, x.LBracket, locals)
			return readVal(buf, off+idx*bt.Elem.Size, bt.Elem)
		}
		bv := ev.evalExpr(x.Base, locals)
		bt := x.Base.GetType()
		idx := ev.evalIndex(x.Index, bt.Len, x.LBracket, locals)
		return readVal(bv.b, idx*bt.Elem.Size, bt.Elem)
	case *CallExpr:
		return ev.evalCall(x, locals)
	case *StructLitExpr:
		buf := make([]byte, x.Typ.Size)
		for i, fi := range x.Fields {
			f := x.Typ.Fields[i]
			writeVal(buf, f.Offset, f.Type, ev.evalExpr(fi.Value, locals))
		}
		return Value{b: buf}
	case *ArrayLitExpr:
		buf := make([]byte, x.Typ.Size)
		elemSz := x.Typ.Elem.Size
		for i, el := range x.Elems {
			writeVal(buf, int64(i)*elemSz, x.Typ.Elem, ev.evalExpr(el, locals))
		}
		return Value{b: buf}
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

func (ev *evaluator) evalCall(call *CallExpr, locals []Value) Value {
	switch call.Kind {
	case CallConv:
		return evalConv(call.Args[0].GetType(), call.ConvType, ev.evalExpr(call.Args[0], locals), call.NamePos)
	case CallPrint:
		v := ev.evalExpr(call.Args[0], locals)
		if ev.writeLine != nil {
			if err := ev.writeLine([]byte(formatPrint(call.Args[0].GetType(), v) + "\n")); err != nil {
				panic(&StopError{IsWriteErr: true})
			}
		}
		return Value{}
	case CallAssert:
		if ev.evalExpr(call.Args[0], locals).u == 0 {
			stopf("R0301", call.NamePos, "assertion failed")
		}
		return Value{}
	case CallSelect:
		cv := ev.evalExpr(call.Args[0], locals)
		av := ev.evalExpr(call.Args[1], locals)
		bv := ev.evalExpr(call.Args[2], locals)
		if cv.u != 0 {
			return av
		}
		return bv
	case CallCopy:
		buf, off, typ := ev.resolvePlace(call.Args[0], locals)
		return readVal(buf, off, typ)
	case CallZeroed:
		return zeroVal(call.Typ)
	case CallFilled:
		v := ev.evalExpr(call.Args[0], locals)
		buf := make([]byte, call.Typ.Size)
		if call.Typ.Len > 0 {
			elemSz := call.Typ.Elem.Size
			writeVal(buf, 0, call.Typ.Elem, v)
			total := call.Typ.Len * elemSz
			for filled := elemSz; filled < total; {
				n := min(filled, total-filled)
				copy(buf[filled:filled+n], buf[:n])
				filled += n
			}
		}
		return Value{b: buf}
	case CallClockNs:
		if ev.virtualClock {
			val := ev.clockCalls * 1000
			ev.clockCalls++
			return Value{u: val}
		}
		return Value{u: uint64(time.Since(ev.startTime).Nanoseconds())}
	case CallWrappingAdd:
		return truncateInt(call.Typ, ev.evalExpr(call.Args[0], locals).u+ev.evalExpr(call.Args[1], locals).u)
	case CallWrappingSub:
		return truncateInt(call.Typ, ev.evalExpr(call.Args[0], locals).u-ev.evalExpr(call.Args[1], locals).u)
	case CallWrappingMul:
		return truncateInt(call.Typ, ev.evalExpr(call.Args[0], locals).u*ev.evalExpr(call.Args[1], locals).u)
	case CallWrappingNeg:
		return truncateInt(call.Typ, -ev.evalExpr(call.Args[0], locals).u)
	case CallWrappingShl:
		av := ev.evalExpr(call.Args[0], locals)
		nv := ev.evalExpr(call.Args[1], locals)
		if nv.u >= uint64(call.Typ.BitWidth()) {
			stopf("R0103", call.NamePos, "shift amount out of range")
		}
		return truncateInt(call.Typ, av.u<<nv.u)
	case CallUser:
		var args []Value
		if len(call.Args) > 0 {
			args = make([]Value, len(call.Args))
			for i, arg := range call.Args {
				args[i] = ev.evalExpr(arg, locals)
			}
		}
		if ev.stackUsed+call.Fn.FrameCost > StackBudget {
			stopf("R0401", call.NamePos, "stack budget exceeded")
		}
		ev.stackUsed += call.Fn.FrameCost
		res := ev.callFunc(call.Fn, args)
		ev.stackUsed -= call.Fn.FrameCost
		return res
	default:
		panic(fmt.Sprintf("unexpected CallKind: %d", call.Kind))
	}
}

func evalIntLit(e *IntLitExpr) Value {
	clean := strings.ReplaceAll(e.Text, "_", "")
	base := 10
	if strings.HasPrefix(clean, "0x") {
		base, clean = 16, clean[2:]
	} else if strings.HasPrefix(clean, "0b") {
		base, clean = 2, clean[2:]
	}
	u, err := strconv.ParseUint(clean, base, 64)
	if err != nil {
		panic(fmt.Sprintf("bad int literal %q: %v", e.Text, err))
	}
	if e.Neg {
		if u == 1<<63 {
			return Value{u: 1 << 63}
		}
		return Value{u: uint64(-int64(u))}
	}
	return Value{u: u}
}

func evalFloatLit(e *FloatLitExpr) Value {
	clean := strings.ReplaceAll(e.Text, "_", "")
	if e.Neg {
		clean = "-" + clean
	}
	switch e.Typ.Kind {
	case TyF32:
		f, err := strconv.ParseFloat(clean, 32)
		if err != nil {
			panic(fmt.Sprintf("bad f32 literal %q: %v", e.Text, err))
		}
		return Value{u: uint64(math.Float32bits(float32(f)))}
	case TyF64:
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			panic(fmt.Sprintf("bad f64 literal %q: %v", e.Text, err))
		}
		return Value{u: math.Float64bits(f)}
	default:
		panic(fmt.Sprintf("unexpected float literal type kind: %d", e.Typ.Kind))
	}
}

func truncateInt(typ *Type, u uint64) Value {
	switch typ.Kind {
	case TyI8:
		return Value{u: uint64(int64(int8(u)))}
	case TyI16:
		return Value{u: uint64(int64(int16(u)))}
	case TyI32:
		return Value{u: uint64(int64(int32(u)))}
	case TyI64, TyU64:
		return Value{u: u}
	case TyU8:
		return Value{u: u & 0xFF}
	case TyU16:
		return Value{u: u & 0xFFFF}
	case TyU32:
		return Value{u: u & 0xFFFFFFFF}
	default:
		panic(fmt.Sprintf("unexpected integer type kind: %d", typ.Kind))
	}
}

func evalUnaryOp(op TokenKind, pos Pos, typ *Type, v Value) Value {
	switch op {
	case TokNot:
		return boolVal(v.u == 0)
	case TokTilde:
		return truncateInt(typ, ^v.u)
	case TokMinus:
		switch typ.Kind {
		case TyF32:
			return Value{u: uint64(math.Float32bits(-math.Float32frombits(uint32(v.u))))}
		case TyF64:
			return Value{u: math.Float64bits(-math.Float64frombits(v.u))}
		case TyI8, TyI16, TyI32, TyI64:
			x := int64(v.u)
			if x == typ.MinSigned() {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(-x)}
		default:
			panic(fmt.Sprintf("unexpected unary minus type kind: %d", typ.Kind))
		}
	default:
		panic(fmt.Sprintf("unexpected unary op: %d", op))
	}
}

func evalFloatBin[T float32 | float64](op TokenKind, a, b T, toBits func(T) uint64) Value {
	switch op {
	case TokPlus:
		return Value{u: toBits(a + b)}
	case TokMinus:
		return Value{u: toBits(a - b)}
	case TokStar:
		return Value{u: toBits(a * b)}
	case TokSlash:
		return Value{u: toBits(a / b)}
	case TokEqEq:
		return boolVal(a == b)
	case TokNotEq:
		return boolVal(a != b)
	case TokLt:
		return boolVal(a < b)
	case TokLtEq:
		return boolVal(a <= b)
	case TokGt:
		return boolVal(a > b)
	case TokGtEq:
		return boolVal(a >= b)
	default:
		panic(fmt.Sprintf("unexpected float binary op: %d", op))
	}
}

func evalBinaryOp(op TokenKind, pos Pos, typ *Type, lv, rv Value) Value {
	switch {
	case typ.Kind == TyBool:
		switch op {
		case TokEqEq:
			return boolVal(lv.u == rv.u)
		case TokNotEq:
			return boolVal(lv.u != rv.u)
		default:
			panic(fmt.Sprintf("unexpected bool binary op: %d", op))
		}
	case typ.Kind == TyF32:
		return evalFloatBin(op, math.Float32frombits(uint32(lv.u)), math.Float32frombits(uint32(rv.u)),
			func(f float32) uint64 { return uint64(math.Float32bits(f)) })
	case typ.Kind == TyF64:
		return evalFloatBin(op, math.Float64frombits(lv.u), math.Float64frombits(rv.u), math.Float64bits)
	case typ.IsSigned():
		a, b := int64(lv.u), int64(rv.u)
		minV, maxV := typ.MinSigned(), typ.MaxSigned()
		switch op {
		case TokPlus:
			if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) || a+b < minV || a+b > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(a + b)}
		case TokMinus:
			if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) || a-b < minV || a-b > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(a - b)}
		case TokStar:
			if a == 0 || b == 0 {
				return Value{u: 0}
			}
			if (a == math.MinInt64 && b == -1) || (b == math.MinInt64 && a == -1) {
				stopf("R0101", pos, "integer overflow")
			}
			res := a * b
			if res/a != b || res < minV || res > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: uint64(res)}
		case TokSlash, TokPercent:
			if b == 0 {
				stopf("R0102", pos, "division by zero")
			}
			if a == minV && b == -1 {
				stopf("R0101", pos, "integer overflow")
			}
			if op == TokSlash {
				return Value{u: uint64(a / b)}
			}
			return Value{u: uint64(a % b)}
		case TokAmp:
			return truncateInt(typ, lv.u&rv.u)
		case TokPipe:
			return truncateInt(typ, lv.u|rv.u)
		case TokCaret:
			return truncateInt(typ, lv.u^rv.u)
		case TokShl:
			if rv.u >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			res := int64(truncateInt(typ, lv.u<<rv.u).u)
			if res>>rv.u != a {
				stopf("R0101", pos, "shift overflow")
			}
			return Value{u: uint64(res)}
		case TokShr:
			if rv.u >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			return Value{u: uint64(a >> rv.u)}
		case TokEqEq:
			return boolVal(a == b)
		case TokNotEq:
			return boolVal(a != b)
		case TokLt:
			return boolVal(a < b)
		case TokLtEq:
			return boolVal(a <= b)
		case TokGt:
			return boolVal(a > b)
		case TokGtEq:
			return boolVal(a >= b)
		default:
			panic(fmt.Sprintf("unexpected signed binary op: %d", op))
		}
	case typ.IsUnsigned():
		a, b, maxV := lv.u, rv.u, typ.MaxUnsigned()
		switch op {
		case TokPlus:
			res, carry := bits.Add64(a, b, 0)
			if carry != 0 || res > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: res}
		case TokMinus:
			if a < b {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: a - b}
		case TokStar:
			hi, lo := bits.Mul64(a, b)
			if hi != 0 || lo > maxV {
				stopf("R0101", pos, "integer overflow")
			}
			return Value{u: lo}
		case TokSlash, TokPercent:
			if b == 0 {
				stopf("R0102", pos, "division by zero")
			}
			if op == TokSlash {
				return Value{u: a / b}
			}
			return Value{u: a % b}
		case TokAmp:
			return Value{u: a & b}
		case TokPipe:
			return Value{u: a | b}
		case TokCaret:
			return Value{u: a ^ b}
		case TokShl:
			if b >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			res := (a << b) & maxV
			if res>>b != a {
				stopf("R0101", pos, "shift overflow")
			}
			return Value{u: res}
		case TokShr:
			if b >= uint64(typ.BitWidth()) {
				stopf("R0103", pos, "shift amount out of range")
			}
			return Value{u: a >> b}
		case TokEqEq:
			return boolVal(a == b)
		case TokNotEq:
			return boolVal(a != b)
		case TokLt:
			return boolVal(a < b)
		case TokLtEq:
			return boolVal(a <= b)
		case TokGt:
			return boolVal(a > b)
		case TokGtEq:
			return boolVal(a >= b)
		default:
			panic(fmt.Sprintf("unexpected unsigned binary op: %d", op))
		}
	default:
		panic(fmt.Sprintf("unexpected binary op type kind: %d", typ.Kind))
	}
}

func boolVal(b bool) Value {
	if b {
		return Value{u: 1}
	}
	return Value{u: 0}
}

func evalConv(from, to *Type, v Value, pos Pos) Value {
	if from.IsInt() && to.IsInt() {
		if from.IsSigned() && to.IsSigned() {
			x := int64(v.u)
			if x < to.MinSigned() || x > to.MaxSigned() {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: uint64(x)}
		}
		if from.IsSigned() && to.IsUnsigned() {
			x := int64(v.u)
			if x < 0 || uint64(x) > to.MaxUnsigned() {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: uint64(x)}
		}
		if from.IsUnsigned() && to.IsSigned() {
			if v.u > uint64(to.MaxSigned()) {
				stopf("R0104", pos, "conversion out of range")
			}
			return Value{u: v.u}
		}
		if v.u > to.MaxUnsigned() {
			stopf("R0104", pos, "conversion out of range")
		}
		return Value{u: v.u}
	}
	if from.IsInt() && to.IsFloat() {
		if from.IsSigned() {
			if to.Kind == TyF32 {
				return Value{u: uint64(math.Float32bits(float32(int64(v.u))))}
			}
			return Value{u: math.Float64bits(float64(int64(v.u)))}
		}
		if to.Kind == TyF32 {
			return Value{u: uint64(math.Float32bits(float32(v.u)))}
		}
		return Value{u: math.Float64bits(float64(v.u))}
	}
	if from.IsFloat() && to.IsInt() {
		var f float64
		if from.Kind == TyF32 {
			f = float64(math.Float32frombits(uint32(v.u)))
		} else {
			f = math.Float64frombits(v.u)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			stopf("R0104", pos, "float conversion out of range")
		}
		t := math.Trunc(f)
		switch to.Kind {
		case TyI8, TyI16, TyI32:
			if t < float64(to.MinSigned()) || t > float64(to.MaxSigned()) {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(int64(t))}
		case TyI64:
			if t < -9223372036854775808.0 || t >= 9223372036854775808.0 {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(int64(t))}
		case TyU8, TyU16, TyU32:
			if t < 0 || t > float64(to.MaxUnsigned()) {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(t)}
		case TyU64:
			if t < 0 || t >= 18446744073709551616.0 {
				stopf("R0104", pos, "float conversion out of range")
			}
			return Value{u: uint64(t)}
		default:
			panic(fmt.Sprintf("unexpected integer target kind: %d", to.Kind))
		}
	}
	if from.Kind == TyF64 && to.Kind == TyF32 {
		return Value{u: uint64(math.Float32bits(float32(math.Float64frombits(v.u))))}
	}
	if from.Kind == TyF32 && to.Kind == TyF64 {
		return Value{u: math.Float64bits(float64(math.Float32frombits(uint32(v.u))))}
	}
	panic(fmt.Sprintf("unexpected conversion %d -> %d", from.Kind, to.Kind))
}

func formatPrint(typ *Type, v Value) string {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		return strconv.FormatInt(int64(v.u), 10)
	case TyU8, TyU16, TyU32, TyU64:
		return strconv.FormatUint(v.u, 10)
	case TyBool:
		if v.u != 0 {
			return "true"
		}
		return "false"
	case TyF32:
		return formatFloat(float64(math.Float32frombits(uint32(v.u))), 9)
	case TyF64:
		return formatFloat(math.Float64frombits(v.u), 17)
	default:
		panic(fmt.Sprintf("unexpected print type kind: %d", typ.Kind))
	}
}

func formatFloat(f float64, prec int) string {
	if math.IsNaN(f) {
		return "nan"
	}
	if math.IsInf(f, 1) {
		return "inf"
	}
	if math.IsInf(f, -1) {
		return "-inf"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	return strconv.FormatFloat(f, 'g', prec, 64)
}
