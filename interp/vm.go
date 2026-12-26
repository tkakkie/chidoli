package interp

import (
	"encoding/binary"
	"fmt"
	"time"
)

func (ev *evaluator) pushOp(v Value) {
	ev.operands = append(ev.operands, v)
}

func (ev *evaluator) popOp() Value {
	last := len(ev.operands) - 1
	v := ev.operands[last]
	ev.operands[last] = Value{}
	ev.operands = ev.operands[:last]
	return v
}

func (ev *evaluator) pushPlace(p placeRef) {
	ev.places = append(ev.places, p)
}

func (ev *evaluator) popPlace() placeRef {
	last := len(ev.places) - 1
	p := ev.places[last]
	ev.places[last] = placeRef{}
	ev.places = ev.places[:last]
	return p
}

func (ev *evaluator) pushArg(s localSlot) {
	ev.callArgs = append(ev.callArgs, s)
}

func (ev *evaluator) popArg() localSlot {
	last := len(ev.callArgs) - 1
	s := ev.callArgs[last]
	ev.callArgs[last] = localSlot{}
	ev.callArgs = ev.callArgs[:last]
	return s
}

func (ev *evaluator) pushFrame(fn *FnDecl, code []instr) {
	var scalars, bytesMem *memObj
	var locals []localSlot
	if fn != nil {
		if fn.NumScalars > 0 {
			scalars = newScalarMem(fn.NumScalars)
			if fn.NumScalarParams > 0 {
				argStart := len(ev.operands) - fn.NumScalarParams
				idx := 0
				for i, p := range fn.Params {
					if (p.Mode == ModeNone || p.Mode == ModeMove) && fn.ParamTypes[i].storage() == storeScalar {
						scalars.setScalar(idx, fn.ParamTypes[i], ev.operands[argStart+idx])
						idx++
					}
				}
				clear(ev.operands[argStart:])
				ev.operands = ev.operands[:argStart]
			}
		}
		if len(fn.ByteSlotOffs) > 0 {
			bytesMem = newBytesMem(fn.FrameBytes, fn.ByteSlotOffs)
		}
		if fn.NumSlots > 0 {
			// One block for each call: a shared, growing one would be copied and
			// briefly held twice.
			locals = make([]localSlot, fn.NumSlots)
			if fn.NumSlotParams > 0 {
				argStart := len(ev.callArgs) - fn.NumSlotParams
				copy(locals, ev.callArgs[argStart:])
				clear(ev.callArgs[argStart:])
				ev.callArgs = ev.callArgs[:argStart]
			}
		}
	}
	ev.frames = append(ev.frames, frame{
		fn:         fn,
		code:       code,
		pc:         0,
		scalars:    scalars,
		bytes:      bytesMem,
		locals:     locals,
		opBase:     len(ev.operands),
		placeBase:  len(ev.places),
		argBase:    len(ev.callArgs),
		borrowBase: len(ev.pendingBorrows),
		item:       noItem,
	})
}

// closeLastArena ends the arena that was opened last.
func (ev *evaluator) closeLastArena() {
	last := len(ev.openArenas) - 1
	ar := ev.openArenas[last]
	ev.openArenas[last] = nil
	ev.openArenas = ev.openArenas[:last]
	ar.closed = true
	for _, wp := range ar.pools {
		if p := wp.Value(); p != nil {
			p.slots = nil
			p.rowToSlot = nil
			p.freeStack = nil
		}
	}
	ar.pools = nil
	for _, wm := range ar.maps {
		if m := wm.Value(); m != nil {
			m.indexScalar = nil
			m.indexHandle = nil
		}
	}
	ar.maps = nil
	if ar.mem != nil && ar.mem.buf != nil {
		buf := ar.mem.buf
		ar.mem.buf = nil
		ev.freeArenaMem(buf)
	}
	ev.arenaBudgetUsed -= ar.capacity
}

// enterItem notes that ins, the opDefer or opOpenArena that runs, is now the
// first thing to do on leaving.
func (fr *frame) enterItem(ins instr) {
	if fr.item != ins.arg2 {
		internalf("block entered before another was left")
	}
	fr.item = fr.pc - 1
}

// leaveBlocks leaves blocks of the function from the inside out until item is
// the next thing to do on leaving: it runs each registered call, the last one
// first, and ends each arena (7.12). The order is in the code: each opDefer and
// opOpenArena names the one before it. A registered call is code of the
// function itself, after its opDefer: opEndDefer goes back to the opLeave.
func (ev *evaluator) leaveBlocks(fr *frame, item int) {
	// What a statement borrowed has ended before its block is left, so a
	// registered call is watched for its own borrows only.
	if len(ev.pendingBorrows) != fr.borrowBase {
		internalf("block left with pending borrows")
	}
	for fr.item != item {
		if fr.item == noItem {
			internalf("block left twice")
		}
		pc := fr.item
		ins := &fr.code[pc]
		fr.item = ins.arg2
		switch ins.op {
		case opDefer:
			fr.resumePC = fr.pc - 1
			fr.pc = pc + 1
			return
		case opOpenArena:
			ev.closeLastArena()
		default:
			panic(fmt.Sprintf("unexpected opKind to leave: %d", ins.op))
		}
	}
}

// truncate cuts s to n elements and clears the rest.
func truncate[T any](s []T, n int) []T {
	clear(s[n:])
	return s[:n]
}

// dropTemporaries forgets what the statements of a function have evaluated so
// far but not used yet.
func (ev *evaluator) dropTemporaries(fr *frame) {
	ev.operands = truncate(ev.operands, fr.opBase)
	ev.places = truncate(ev.places, fr.placeBase)
	ev.callArgs = truncate(ev.callArgs, fr.argBase)
	ev.popBorrows(len(ev.pendingBorrows) - fr.borrowBase)
}

func (ev *evaluator) unwindFrame(fr *frame) {
	if fr.item != noItem {
		internalf("function left before its blocks")
	}
	ev.dropTemporaries(fr)
	if fr.fn != nil {
		ev.stackUsed -= fr.fn.FrameCost
	}
	ev.frames[len(ev.frames)-1] = frame{}
	ev.frames = ev.frames[:len(ev.frames)-1]
}

func checkIndex(iv Value, signed bool, length int64, lbr Pos) int64 {
	if signed {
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

func checkLaneRange(iv Value, signed bool, length, n int64, pos Pos) int64 {
	var idx uint64
	if signed {
		s := int64(iv.u)
		if s < 0 {
			stopf("R0201", pos, "index out of bounds")
		}
		idx = uint64(s)
	} else {
		idx = iv.u
	}
	if length < n || idx > uint64(length-n) {
		stopf("R0201", pos, "index out of bounds")
	}
	return int64(idx)
}

func (ev *evaluator) identPlace(fr *frame, ins instr) placeRef {
	if ins.flag {
		s := ev.globals[ins.arg]
		return placeRef{mem: s.mem, off: s.off, typ: ins.typ, ref: s.ref, whole: true}
	}
	if ins.isScalar {
		return placeRef{mem: fr.scalars, off: int64(ins.arg) * 8, typ: ins.typ, whole: true}
	}
	if ins.isBytes {
		return placeRef{mem: fr.bytes, off: fr.bytes.slotOffs[ins.arg], typ: ins.typ, whole: true}
	}
	s := fr.locals[ins.arg]
	return placeRef{mem: s.mem, off: s.off, typ: ins.typ, ref: s.ref, whole: true, readOnly: s.readOnly}
}

func (ev *evaluator) exec() {
	for len(ev.frames) > 0 {
		fr := &ev.frames[len(ev.frames)-1]
		ins := fr.code[fr.pc]
		fr.pc++

		switch ins.op {
		case opPushConst:
			ev.pushOp(ins.val)

		case opPushString:
			ev.pushOp(Value{ref: &strView{mem: &memObj{buf: ins.extra.bytes}, off: 0, length: int64(len(ins.extra.bytes))}})

		case opLoadIdent:
			if ins.typ.isRowsView() || ins.typ.Kind == TySoaColumn || (ins.typ.Kind == TyStruct && ins.typ.IsPoolStruct) {
				internalf("cannot load value of type kind %d", ins.typ.Kind)
			}
			if ins.typ.IsResourceType() {
				internalf("use of resource without move")
			}
			p := ev.identPlace(fr, ins)
			ev.checkPlace(p, "access to", true)
			if ins.typ.storage() == storeRef {
				ev.pushOp(Value{ref: p.ref})
			} else {
				ev.pushOp(readVal(p.mem.buf, p.off, ins.typ))
			}

		case opMoveIdent:
			p := ev.identPlace(fr, ins)
			ev.checkPlace(p, "move of", true)
			if ev.mutBorrows.count > 0 || ev.refBorrows.count > 0 {
				ev.checkBorrowConflict(p.borrowRec(true), "move")
			}
			ev.pushOp(readVal(p.mem.buf, p.off, ins.typ))
			p.mem.markMoved(p.off)

		case opStoreNewLocal:
			v := ev.popOp()
			if ins.typ.storage() == storeScalar {
				fr.scalars.setScalar(ins.arg, ins.typ, v)
			} else if ins.isBytes {
				fr.bytes.setBytes(ins.arg, ins.typ, v)
			} else {
				fr.locals[ins.arg] = ev.newValueSlot(ins.typ, v)
			}

		case opInitUninitLocal:
			if ins.typ.storage() == storeScalar {
				fr.scalars.setScalarUninit(ins.arg)
			} else if ins.isBytes {
				fr.bytes.setBytesUninit(ins.arg)
			} else {
				fr.locals[ins.arg] = ev.newUninitSlot(ins.typ)
			}

		case opPopN:
			newLen := len(ev.operands) - ins.arg
			clear(ev.operands[newLen:])
			ev.operands = ev.operands[:newLen]

		case opUnary:
			v := ev.popOp()
			ev.pushOp(evalUnaryOp(ins.tok, ins.extra.pos, ins.typ, v))

		case opBinary:
			rv := ev.popOp()
			lv := ev.popOp()
			ev.pushOp(evalBinaryOp(ins.tok, ins.extra.pos, ins.typ, ins.extra.typ2, lv, rv))

		case opConv:
			v := ev.popOp()
			ev.pushOp(evalConv(ins.typ, ins.extra.typ2, v, ins.extra.pos))

		case opJump:
			fr.pc = ins.arg

		case opJumpIfFalse:
			if ev.popOp().u == 0 {
				fr.pc = ins.arg
			}

		case opJumpIfFalseKeep:
			if ev.operands[len(ev.operands)-1].u == 0 {
				fr.pc = ins.arg
			} else {
				ev.popOp()
			}

		case opJumpIfTrueKeep:
			if ev.operands[len(ev.operands)-1].u != 0 {
				fr.pc = ins.arg
			} else {
				ev.popOp()
			}

		case opForRangeCheck:
			n := len(ev.operands)
			cur := ev.operands[n-2]
			end := ev.operands[n-1]
			var done bool
			if ins.typ.IsSigned() {
				done = int64(cur.u) >= int64(end.u)
			} else {
				done = cur.u >= end.u
			}
			if done {
				fr.pc = ins.arg
			} else {
				fr.scalars.setScalar(ins.arg2, ins.typ, cur)
			}

		case opForRangeNext:
			ev.operands[len(ev.operands)-2].u++
			fr.pc = ins.arg

		case opOpenArena:
			capVal := int64(ev.popOp().u)
			if capVal < 0 {
				stopf("R0501", ins.extra.pos, "negative arena capacity")
			}
			if capVal > ArenaBudget-ev.arenaBudgetUsed {
				stopf("R0502", ins.extra.pos, "arena budget exceeded")
			}
			var buf []byte
			if capVal > 0 {
				var err error
				buf, err = ev.allocArenaMem(capVal)
				if err != nil {
					panic(&StopError{IsMemErr: true})
				}
			}
			ev.arenaBudgetUsed += capVal
			ar := &arenaObj{capacity: capVal}
			ar.mem = &memObj{arena: ar, buf: buf}
			fr.locals[ins.arg] = localSlot{ref: ar}
			ev.openArenas = append(ev.openArenas, ar)
			fr.enterItem(ins)

		case opDefer:
			// The code of the call follows; it runs only on leaving.
			fr.enterItem(ins)
			fr.pc = ins.arg

		case opEndDefer:
			fr.pc = fr.resumePC

		case opLeave:
			ev.leaveBlocks(fr, ins.arg)

		case opPlaceIdent:
			ev.pushPlace(ev.identPlace(fr, ins))

		case opPlaceField:
			p := &ev.places[len(ev.places)-1]
			f := p.typ.Fields[ins.arg]
			if p.soaLen > 0 {
				p.off = p.off + p.typ.SoaColOffset(p.soaLen, ins.arg) + p.soaIndex*f.Type.Size
				p.typ = f.Type
				p.ref = nil
				p.whole = false
				p.soaLen = 0
				p.soaIndex = 0
			} else if p.typ.IsPoolStruct {
				ps, _ := p.ref.(*poolStructObj)
				if ps == nil {
					internalf("access through uninitialized pool struct")
				}
				if f.Type.Kind == TyPool {
					pool := ps.pools[ins.arg]
					checkPool(pool)
					p.mem = nil
					p.off = 0
					p.ref = pool
				} else {
					p.mem = ps.mem
					p.off = f.Offset
					p.ref = nil
				}
				p.typ = f.Type
				p.whole = false
			} else {
				p.off += f.Offset
				p.typ = f.Type
				p.ref = nil
				p.whole = false
			}

		case opPlacePoolRows:
			p := &ev.places[len(ev.places)-1]
			checkRef(TyPool, p.ref)
			pool := p.ref.(*poolObj)
			p.typ = ins.typ
			p.mem = nil
			p.off = 0
			p.ref = pool
			p.whole = false

		case opPlaceMapKeys:
			p := &ev.places[len(ev.places)-1]
			checkRef(TyMap, p.ref)
			m := p.ref.(*mapObj)
			p.typ = ins.typ
			p.mem = nil
			p.off = 0
			p.ref = m
			p.whole = false
			p.readOnly = true

		case opPlaceMapValues:
			p := &ev.places[len(ev.places)-1]
			checkRef(TyMap, p.ref)
			m := p.ref.(*mapObj)
			p.typ = ins.typ
			p.mem = nil
			p.off = 0
			p.ref = m
			p.whole = false

		case opPlaceSoaCol:
			p := &ev.places[len(ev.places)-1]
			switch p.typ.Kind {
			case TySoaArray:
				n := p.typ.Len
				p.off = p.off + p.typ.Elem.SoaColOffset(n, ins.arg)
				p.typ = ins.typ
				p.ref = nil
				p.whole = false
				p.soaLen = n
				p.soaIndex = int64(ins.arg)
			case TySoaSlice:
				checkRef(TySoaSlice, p.ref)
				sv := p.ref.(*soaSliceView)
				colOff := sv.off
				if sv.length > 0 {
					colOff += sv.elemType.SoaColOffset(sv.length, ins.arg)
				}
				p.mem = sv.mem
				p.off = colOff
				p.typ = ins.typ
				p.ref = sv
				p.whole = false
				p.soaLen = sv.length
				p.soaIndex = int64(ins.arg)
			default:
				internalf("cannot take column of type kind %d", p.typ.Kind)
			}

		case opCheckPlaceIndexBase:
			p := ev.places[len(ev.places)-1]
			if p.typ.isIndexable() && p.typ.storage() == storeRef {
				checkRef(p.typ.Kind, p.ref)
			} else {
				internalf("cannot index type kind %d", p.typ.Kind)
			}

		case opPlaceIndex:
			iv := ev.popOp()
			base := ev.popPlace()
			switch base.typ.Kind {
			case TyArray:
				base.bound.check("access to")
				idx := checkIndex(iv, ins.flag, base.typ.Len, ins.extra.pos)
				ev.pushPlace(placeRef{mem: base.mem, off: base.off + idx*base.typ.Elem.Size, typ: base.typ.Elem, bound: base.bound, readOnly: base.readOnly})
			case TySlice:
				sv := base.ref.(*sliceView)
				idx := checkIndex(iv, ins.flag, sv.length, ins.extra.pos)
				ev.pushPlace(placeRef{mem: sv.mem, off: sv.off + idx*sv.elemType.Size, typ: base.typ.Elem, readOnly: base.readOnly || sv.readOnly})
			case TySoaArray:
				// Only a byte of a str is ever read-only, so these places have no mark to pass on.
				base.bound.check("access to")
				idx := checkIndex(iv, ins.flag, base.typ.Len, ins.extra.pos)
				ev.pushPlace(placeRef{mem: base.mem, off: base.off, typ: base.typ.Elem, bound: base.bound, soaLen: base.typ.Len, soaIndex: idx})
			case TySoaSlice:
				sv := base.ref.(*soaSliceView)
				idx := checkIndex(iv, ins.flag, sv.length, ins.extra.pos)
				ev.pushPlace(placeRef{mem: sv.mem, off: sv.off, typ: base.typ.Elem, soaLen: sv.length, soaIndex: idx})
			case TyList:
				lh := base.ref.(*listHeader)
				idx := checkIndex(iv, ins.flag, lh.length, ins.extra.pos)
				ev.pushPlace(placeRef{mem: lh.mem, off: lh.off + idx*lh.elemType.Size, typ: base.typ.Elem, bound: placeBound{owner: lh, index: idx}})
			case TyPoolRows:
				pool := base.ref.(*poolObj)
				idx := checkIndex(iv, ins.flag, pool.length, ins.extra.pos)
				ev.pushPlace(placeRef{mem: pool.mem, off: pool.rowOff(idx), typ: base.typ.Elem, bound: placeBound{owner: pool, index: idx}})
			case TyMapKeys:
				m := base.ref.(*mapObj)
				idx := checkIndex(iv, ins.flag, m.length, ins.extra.pos)
				ev.pushPlace(placeRef{mem: m.mem, off: m.keyOff(idx), typ: m.keyType, bound: placeBound{owner: m, index: idx, version: m.version}, readOnly: true})
			case TyMapValues:
				m := base.ref.(*mapObj)
				idx := checkIndex(iv, ins.flag, m.length, ins.extra.pos)
				ev.pushPlace(placeRef{mem: m.mem, off: m.valOff(idx), typ: m.valType, bound: placeBound{owner: m, index: idx, version: m.version}, readOnly: base.readOnly})
			case TyStr:
				sv := base.ref.(*strView)
				idx := checkIndex(iv, ins.flag, sv.length, ins.extra.pos)
				ev.pushPlace(placeRef{mem: sv.mem, off: sv.off + idx, typ: TypeU8, readOnly: true})
			default:
				internalf("cannot index type kind %d", base.typ.Kind)
			}

		case opCheckPlaceArena:
			p := ev.places[len(ev.places)-1]
			checkPlaceMem(p.mem, p.off)

		case opReadPlace:
			p := ev.popPlace()
			if p.typ.storage() == storeRef {
				internalf("cannot read place of type kind %d", p.typ.Kind)
			}
			ev.checkPlace(p, "access to", true)
			if p.soaLen > 0 {
				ev.pushOp(readSoaElem(p.mem.buf, p.off, p.typ, p.soaLen, p.soaIndex))
			} else {
				ev.pushOp(readVal(p.mem.buf, p.off, p.typ))
			}

		case opAssign:
			rhs := ev.popOp()
			p := ev.popPlace()
			if p.typ.storage() == storeRef {
				internalf("cannot assign to place of type kind %d", p.typ.Kind)
			}
			if p.typ.IsResourceType() {
				internalf("cannot assign to resource")
			}
			if p.readOnly {
				internalf("cannot assign to read-only place")
			}
			ev.checkPlace(p, "assignment to", ins.tok != TokEq)
			if ins.tok == TokEq {
				p.mem.markInit(p.off, p.whole)
				if p.soaLen > 0 {
					writeSoaElem(p.mem.buf, p.off, p.typ, p.soaLen, p.soaIndex, rhs)
				} else {
					writeVal(p.mem.buf, p.off, p.typ, rhs)
				}
			} else if p.soaLen > 0 {
				old := readSoaElem(p.mem.buf, p.off, p.typ, p.soaLen, p.soaIndex)
				res := evalBinaryOp(ins.tok, ins.extra.pos, p.typ, ins.extra.typ2, old, rhs)
				writeSoaElem(p.mem.buf, p.off, p.typ, p.soaLen, p.soaIndex, res)
			} else {
				res := evalBinaryOp(ins.tok, ins.extra.pos, p.typ, ins.extra.typ2, readVal(p.mem.buf, p.off, p.typ), rhs)
				writeVal(p.mem.buf, p.off, p.typ, res)
			}

		case opPlaceLen:
			p := ev.popPlace()
			switch p.typ.Kind {
			case TyArray, TySoaArray:
				if p.mem != nil {
					ev.checkPlace(p, "access to", false)
				}
				ev.pushOp(Value{u: uint64(p.typ.Len)})
			case TySlice:
				ev.checkPlace(p, "access to", false)
				ev.pushOp(Value{u: uint64(p.ref.(*sliceView).length)})
			case TySoaSlice:
				ev.checkPlace(p, "access to", false)
				ev.pushOp(Value{u: uint64(p.ref.(*soaSliceView).length)})
			case TyList:
				ev.checkPlace(p, "access to", false)
				ev.pushOp(Value{u: uint64(p.ref.(*listHeader).length)})
			case TyStr:
				ev.checkPlace(p, "access to", false)
				ev.pushOp(Value{u: uint64(p.ref.(*strView).length)})
			case TyPoolRows:
				ev.checkPlace(p, "access to", false)
				ev.pushOp(Value{u: uint64(p.ref.(*poolObj).length)})
			case TyMapKeys, TyMapValues:
				ev.checkPlace(p, "access to", false)
				ev.pushOp(Value{u: uint64(p.ref.(*mapObj).length)})
			default:
				internalf("unexpected .len receiver type kind %d", p.typ.Kind)
			}

		case opValLen:
			bv := ev.popOp()
			switch ins.typ.Kind {
			case TyArray, TySoaArray:
				ev.pushOp(Value{u: uint64(ins.typ.Len)})
			case TySlice:
				checkRef(TySlice, bv.ref)
				ev.pushOp(Value{u: uint64(bv.ref.(*sliceView).length)})
			case TySoaSlice:
				checkRef(TySoaSlice, bv.ref)
				ev.pushOp(Value{u: uint64(bv.ref.(*soaSliceView).length)})
			case TyList:
				checkRef(TyList, bv.ref)
				ev.pushOp(Value{u: uint64(bv.ref.(*listHeader).length)})
			case TyStr:
				checkRef(TyStr, bv.ref)
				ev.pushOp(Value{u: uint64(bv.ref.(*strView).length)})
			default:
				internalf("unexpected .len receiver type kind %d", ins.typ.Kind)
			}

		case opValField:
			bv := ev.popOp()
			f := ins.typ.Fields[ins.arg]
			ev.pushOp(readVal(bv.bytes(), f.Offset, f.Type))

		case opSwizzle:
			src := ev.popOp().bytes()
			n := ins.arg2
			dst := make([]byte, n*4)
			packed := ins.arg
			for i := range n {
				idx := (packed >> (i * 2)) & 3
				copy(dst[i*4:i*4+4], src[idx*4:idx*4+4])
			}
			ev.pushOp(Value{ref: dst})

		case opCheckValIndexBase:
			if ins.typ.isIndexable() && ins.typ.storage() == storeRef && !ins.typ.isRowsView() {
				checkRef(ins.typ.Kind, ev.operands[len(ev.operands)-1].ref)
			} else {
				internalf("cannot index type kind %d", ins.typ.Kind)
			}

		case opValIndex:
			iv := ev.popOp()
			bv := ev.popOp()
			switch ins.typ.Kind {
			case TyArray:
				idx := checkIndex(iv, ins.flag, ins.typ.Len, ins.extra.pos)
				ev.pushOp(readVal(bv.bytes(), idx*ins.typ.Elem.Size, ins.typ.Elem))
			case TySlice:
				sv := bv.ref.(*sliceView)
				idx := checkIndex(iv, ins.flag, sv.length, ins.extra.pos)
				checkArena(sv.mem)
				ev.pushOp(readVal(sv.mem.buf, sv.off+idx*sv.elemType.Size, ins.typ.Elem))
			case TySoaArray:
				idx := checkIndex(iv, ins.flag, ins.typ.Len, ins.extra.pos)
				ev.pushOp(readSoaElem(bv.bytes(), 0, ins.typ.Elem, ins.typ.Len, idx))
			case TySoaSlice:
				sv := bv.ref.(*soaSliceView)
				idx := checkIndex(iv, ins.flag, sv.length, ins.extra.pos)
				checkArena(sv.mem)
				ev.pushOp(readSoaElem(sv.mem.buf, sv.off, sv.elemType, sv.length, idx))
			case TyList:
				lh := bv.ref.(*listHeader)
				idx := checkIndex(iv, ins.flag, lh.length, ins.extra.pos)
				checkArena(lh.mem)
				ev.pushOp(readVal(lh.mem.buf, lh.off+idx*lh.elemType.Size, ins.typ.Elem))
			case TyStr:
				sv := bv.ref.(*strView)
				idx := checkIndex(iv, ins.flag, sv.length, ins.extra.pos)
				checkArena(sv.mem)
				ev.pushOp(Value{u: uint64(sv.mem.buf[sv.off+idx])})
			case TyF32x4, TyF32x8:
				idx := checkIndex(iv, ins.flag, ins.typ.Len, ins.extra.pos)
				ev.pushOp(Value{u: uint64(binary.LittleEndian.Uint32(bv.bytes()[idx*4:]))})
			case TyBoolx4, TyBoolx8:
				idx := checkIndex(iv, ins.flag, ins.typ.Len, ins.extra.pos)
				ev.pushOp(boolVal(binary.LittleEndian.Uint32(bv.bytes()[idx*4:]) != 0))
			default:
				internalf("cannot index type kind %d", ins.typ.Kind)
			}

		case opNewComposite:
			if ins.typ.IsPoolStruct {
				ev.pushOp(Value{ref: &poolStructObj{
					typ:   ins.typ,
					mem:   &memObj{buf: make([]byte, ins.typ.Size)},
					pools: make([]*poolObj, len(ins.typ.Fields)),
				}})
			} else {
				ev.pushOp(Value{ref: make([]byte, ins.typ.Size)})
			}

		case opStorePart:
			v := ev.popOp()
			dst := ev.operands[len(ev.operands)-1]
			if ps, ok := dst.ref.(*poolStructObj); ok {
				if ins.typ.Kind == TyPool {
					checkRefType(ins.typ, v.ref)
					ps.pools[ins.arg2] = v.ref.(*poolObj)
				} else {
					writeVal(ps.mem.buf, int64(ins.arg), ins.typ, v)
				}
			} else {
				writeVal(dst.bytes(), int64(ins.arg), ins.typ, v)
			}

		case opPushArgVal:
			ev.pushArg(ev.newValueSlot(ins.typ, ev.popOp()))

		case opPushArgRefVal:
			v := ev.popOp()
			if ins.typ.Kind == TySlice && ins.extra.typ2.Kind == TyArray {
				ev.pushArg(makeTempSlice(ins.typ, ins.extra.typ2, v))
			} else {
				ev.pushArg(ev.newValueSlot(ins.typ, v))
			}

		case opPushArgBorrow:
			p := ev.popPlace()
			if !p.readOnly && p.typ.Kind == TyStruct && p.typ.IsPoolStruct && ins.typ.Kind == TyStruct && p.typ.Equal(ins.typ) {
				ps, _ := p.ref.(*poolStructObj)
				if ps == nil {
					internalf("access through uninitialized pool struct")
				}
				checkRefType(ins.typ, p.ref)
				rec := poolStructBorrowRec(ps, ins.flag)
				ev.pushPoolStructBorrow(rec, ins.extra.name)
				ev.pushArg(localSlot{ref: ps})
			} else {
				slot, rec := ev.makeBorrow(p, ins.typ, ins.flag)
				ev.pushPendingBorrow(rec, ins.extra.name)
				ev.pushArg(slot)
			}

		case opPushArgRefSlice:
			v := ev.popOp()
			switch ins.extra.typ2.Kind {
			case TyArray:
				ev.pushArg(makeTempSlice(ins.typ, ins.extra.typ2, v))
			case TySlice:
				checkRef(TySlice, v.ref)
				checkRefType(ins.typ, v.ref)
				sv := v.ref.(*sliceView)
				ev.pushArg(localSlot{ref: sv, readOnly: sv.readOnly})
			default:
				internalf("expected slice or array literal argument")
			}

		case opCallUser, opCallExtern:
			if ins.arg > 0 {
				ev.popBorrows(ins.arg)
			}
			if ins.op == opCallUser {
				if ev.stackUsed+ins.extra.fn.FrameCost > StackBudget {
					stopf("R0401", ins.extra.pos, "stack budget exceeded")
				}
				ev.stackUsed += ins.extra.fn.FrameCost
				ev.pushFrame(ins.extra.fn, ins.extra.fn.code)
				break
			}
			if ev.replay == nil {
				panic(&StopError{IsExtern: true, Pos: ins.extra.pos, Msg: fmt.Sprintf("call of the external function %s (%s)", ins.extra.ext.Name, ins.extra.ext.CName)})
			}
			nVals, nSlots := 0, 0
			for _, p := range ins.extra.ext.Params {
				if p.Mode == ModeNone || p.Mode == ModeMove {
					nVals++
				} else {
					nSlots++
				}
			}
			valBase := len(ev.operands) - nVals
			slotBase := len(ev.callArgs) - nSlots
			res := ev.replay.call(ins.extra.pos, ins.extra.ext, ev.operands[valBase:], ev.callArgs[slotBase:])
			ev.operands = truncate(ev.operands, valBase)
			ev.callArgs = truncate(ev.callArgs, slotBase)
			if ins.extra.ext.ReturnType != nil {
				ev.pushOp(res)
			}

		case opQuestion:
			// Some or Ok gives its payload and jumps on. None or Err makes the
			// value that the function returns, of its own result type, and drops
			// the rest of the statement; the code that returns it follows (7.11).
			b := ev.popOp().bytes()
			goesOn, leaves := questionCases(ins.typ)
			if caseTag(ins.typ, b) == goesOn {
				ev.pushOp(payloadOf(ins.typ, goesOn, b))
				fr.pc = ins.arg
				break
			}
			var v Value
			if ins.typ.Cases[leaves].Payload != nil {
				v = payloadOf(ins.typ, leaves, b)
			}
			ev.dropTemporaries(fr)
			ev.pushOp(makeCase(ins.extra.typ2, leaves, v))

		case opReturnVal:
			retVal := ev.popOp()
			if fr.fn != nil && fr.fn.ReturnType != nil && fr.fn.ReturnType.storage() == storeRef {
				checkRefType(fr.fn.ReturnType, retVal.ref)
			}
			ev.unwindFrame(fr)
			ev.pushOp(retVal)

		case opReturnVoid:
			ev.unwindFrame(fr)

		case opBuiltin:
			ev.execBuiltin(ins)

		case opMakeCase:
			var v Value
			if ins.typ.Cases[ins.arg].Payload != nil {
				v = ev.popOp()
			}
			ev.pushOp(makeCase(ins.typ, ins.arg, v))

		case opMatch:
			b := ev.popOp().bytes()
			tag := caseTag(ins.typ, b)
			t := ins.extra.arms[tag]
			if t.pc < 0 {
				internalf("match has no arm for case %s", ins.typ.Cases[tag].Name)
			}
			if t.slot >= 0 {
				// The payload name is a new local with a copy of the payload.
				pt := ins.typ.Cases[tag].Payload
				pv := payloadOf(ins.typ, tag, b)
				if pt.storage() == storeScalar {
					fr.scalars.setScalar(t.slot, pt, pv)
				} else if t.isBytes {
					fr.bytes.setBytes(t.slot, pt, pv)
				} else {
					fr.locals[t.slot] = ev.newValueSlot(pt, pv)
				}
			}
			fr.pc = t.pc

		default:
			panic(fmt.Sprintf("unexpected opKind: %d", ins.op))
		}
	}
}

func (ev *evaluator) popBorrows(n int) {
	if n <= 0 {
		return
	}
	newLen := len(ev.pendingBorrows) - n
	for i := len(ev.pendingBorrows) - 1; i >= newLen; i-- {
		rec := ev.pendingBorrows[i]
		if rec.isMut {
			ev.mutBorrows.remove(rec, &ev.indexSteps)
		} else {
			ev.refBorrows.remove(rec, &ev.indexSteps)
		}
		ev.pendingBorrows[i] = borrowRec{}
	}
	ev.pendingBorrows = ev.pendingBorrows[:newLen]
}

// execBuiltin runs a built-in lowered by lowerBuiltin: ins.typ is the type of
// the call, ins.extra.typ2 that of its first argument, and ins.arg the number of
// pending borrows of its arguments, which end before it runs.
func (ev *evaluator) execBuiltin(ins instr) {
	if ins.arg > 0 {
		ev.popBorrows(ins.arg)
	}
	switch ins.extra.callKind {
	case CallPrint:
		if ins.extra.typ2.Kind == TyStr {
			ref := ev.popArg().ref
			checkRef(TyStr, ref)
			sv := ref.(*strView)
			if ev.writeLine != nil {
				need := int(sv.length) + 1
				if cap(ev.printBuf) < need {
					ev.printBuf = make([]byte, need)
				} else {
					ev.printBuf = ev.printBuf[:need]
				}
				copy(ev.printBuf, sv.mem.buf[sv.off:sv.off+sv.length])
				ev.printBuf[sv.length] = '\n'
				if err := ev.writeLine(ev.printBuf); err != nil {
					panic(&StopError{IsWriteErr: true})
				}
			}
			return
		}
		v := ev.popOp()
		if ev.writeLine != nil {
			if err := ev.writeLine([]byte(formatPrint(ins.extra.typ2, v) + "\n")); err != nil {
				panic(&StopError{IsWriteErr: true})
			}
		}

	case CallAssert:
		if ev.popOp().u == 0 {
			stopf("R0301", ins.extra.pos, "assertion failed")
		}

	case CallSelect:
		bv := ev.popOp()
		av := ev.popOp()
		cv := ev.popOp()
		if ins.extra.typ2.IsMask() {
			mb, ab, bb := cv.bytes(), av.bytes(), bv.bytes()
			dst := make([]byte, len(ab))
			for off := 0; off < len(ab); off += 4 {
				if binary.LittleEndian.Uint32(mb[off:]) != 0 {
					copy(dst[off:off+4], ab[off:off+4])
				} else {
					copy(dst[off:off+4], bb[off:off+4])
				}
			}
			ev.pushOp(Value{ref: dst})
		} else if cv.u != 0 {
			ev.pushOp(av)
		} else {
			ev.pushOp(bv)
		}

	case CallCopy:
		// The place was read whole as the argument: that is the copy.

	case CallZeroed:
		ev.pushOp(zeroVal(ins.typ))

	case CallFilled:
		v := ev.popOp()
		buf := make([]byte, ins.typ.Size)
		if ins.typ.Kind == TySoaArray {
			fillSoaColumns(buf, ins.typ.Elem, ins.typ.Len, v)
		} else if ins.typ.IsMask() {
			if v.u != 0 {
				binary.LittleEndian.PutUint32(buf[0:4], 0xffffffff)
				repeatBytes(buf, 4)
			}
		} else if ins.typ.Len > 0 {
			writeVal(buf, 0, ins.typ.Elem, v)
			repeatBytes(buf[:ins.typ.Len*ins.typ.Elem.Size], ins.typ.Elem.Size)
		}
		ev.pushOp(Value{ref: buf})

	case CallClockNs:
		if ev.replay != nil {
			ev.pushOp(ev.replay.clockNs(ins.extra.pos))
		} else if ev.virtualClock {
			val := ev.clockCalls * 1000
			ev.clockCalls++
			ev.pushOp(Value{u: val})
		} else {
			ev.pushOp(Value{u: uint64(time.Since(ev.startTime).Nanoseconds())})
		}

	case CallWrappingAdd:
		bv := ev.popOp()
		av := ev.popOp()
		ev.pushOp(truncateInt(ins.typ, av.u+bv.u))

	case CallWrappingSub:
		bv := ev.popOp()
		av := ev.popOp()
		ev.pushOp(truncateInt(ins.typ, av.u-bv.u))

	case CallWrappingMul:
		bv := ev.popOp()
		av := ev.popOp()
		ev.pushOp(truncateInt(ins.typ, av.u*bv.u))

	case CallWrappingNeg:
		av := ev.popOp()
		ev.pushOp(truncateInt(ins.typ, -av.u))

	case CallWrappingShl:
		nv := ev.popOp()
		av := ev.popOp()
		if nv.u >= uint64(ins.typ.BitWidth()) {
			stopf("R0103", ins.extra.pos, "shift amount out of range")
		}
		ev.pushOp(truncateInt(ins.typ, av.u<<nv.u))

	case CallCheckedAdd, CallCheckedSub, CallCheckedMul, CallCheckedDiv, CallCheckedRem:
		bv := ev.popOp()
		av := ev.popOp()
		ev.pushOp(checkedArith(arithOp(ins.extra.callKind), ins.typ, av, bv))

	case CallSaturatingAdd, CallSaturatingSub, CallSaturatingMul:
		bv := ev.popOp()
		av := ev.popOp()
		ev.pushOp(saturatingArith(arithOp(ins.extra.callKind), ins.typ, av, bv))

	case CallOkOr:
		// ok_or(o, e): Ok(v) if o is Some(v), otherwise Err(e) (5.14).
		ev2 := ev.popOp()
		ov := ev.popOp()
		ob := ov.bytes()
		if caseTag(ins.extra.typ2, ob) == 1 {
			ev.pushOp(makeCase(ins.typ, 0, payloadOf(ins.extra.typ2, 1, ob)))
		} else {
			ev.pushOp(makeCase(ins.typ, 1, ev2))
		}

	case CallAllocZeroed:
		n := int64(ev.popOp().u)
		slot := ev.popArg()
		elem := ins.typ.Elem
		if ins.typ.Kind == TySoaSlice {
			mem, start, total := ev.allocSoaArena(slot.ref.(*arenaObj), n, elem, ins.extra.pos)
			if total > 0 {
				clear(mem.buf[start : start+total])
			}
			ev.pushOp(Value{ref: &soaSliceView{mem: mem, off: start, elemType: elem, length: n, totalSize: total}})
			return
		}
		mem, start := ev.allocArena(slot.ref.(*arenaObj), n, elem.Size, elem.Align, ins.extra.pos)
		if total := n * elem.Size; total > 0 {
			clear(mem.buf[start : start+total])
		}
		ev.pushOp(Value{ref: &sliceView{mem: mem, off: start, elemType: elem, length: n}})

	case CallAllocFilled:
		v := ev.popOp()
		n := int64(ev.popOp().u)
		slot := ev.popArg()
		elem := ins.typ.Elem
		if ins.typ.Kind == TySoaSlice {
			mem, start, total := ev.allocSoaArena(slot.ref.(*arenaObj), n, elem, ins.extra.pos)
			if total > 0 {
				clear(mem.buf[start : start+total])
				fillSoaColumns(mem.buf[start:start+total], elem, n, v)
			}
			ev.pushOp(Value{ref: &soaSliceView{mem: mem, off: start, elemType: elem, length: n, totalSize: total}})
			return
		}
		mem, start := ev.allocArena(slot.ref.(*arenaObj), n, elem.Size, elem.Align, ins.extra.pos)
		if n > 0 {
			dst := mem.buf[start : start+n*elem.Size]
			writeVal(dst, 0, elem, v)
			repeatBytes(dst, elem.Size)
		}
		ev.pushOp(Value{ref: &sliceView{mem: mem, off: start, elemType: elem, length: n}})

	case CallAllocList:
		n := int64(ev.popOp().u)
		slot := ev.popArg()
		elem := ins.typ.Elem
		mem, start := ev.allocArena(slot.ref.(*arenaObj), n, elem.Size, elem.Align, ins.extra.pos)
		ev.pushOp(Value{ref: &listHeader{mem: mem, off: start, elemType: elem, length: 0, capacity: n}})

	case CallAppend:
		v := ev.popOp()
		slot := ev.popArg()
		lh := slot.ref.(*listHeader)
		checkArena(lh.mem)
		if lh.length >= lh.capacity {
			stopf("R0504", ins.extra.pos, "append to full list")
		}
		writeVal(lh.mem.buf, lh.off+lh.length*lh.elemType.Size, ins.extra.typ2.Elem, v)
		lh.length++

	case CallClear:
		if ins.extra.typ2.Kind == TyMap {
			ev.popArg().ref.(*mapObj).clear()
			return
		}
		ev.popArg().ref.(*listHeader).length = 0

	case CallCopyString:
		slot1 := ev.popArg()
		slot0 := ev.popArg()
		sv := slot1.ref.(*sliceView)
		checkArena(sv.mem)
		bytes := sv.mem.buf[sv.off : sv.off+sv.length]
		if !isValidUTF8(bytes) {
			stopf("R0505", ins.extra.pos, "invalid UTF-8")
		}
		mem, start := ev.allocArena(slot0.ref.(*arenaObj), sv.length, 1, 1, ins.extra.pos)
		if sv.length > 0 {
			copy(mem.buf[start:start+sv.length], bytes)
		}
		ev.pushOp(Value{ref: &strView{mem: mem, off: start, length: sv.length}})

	case CallIsUTF8:
		sv := ev.popArg().ref.(*sliceView)
		checkArena(sv.mem)
		bytes := sv.mem.buf[sv.off : sv.off+sv.length]
		ev.pushOp(boolVal(isValidUTF8(bytes)))

	case CallAllocPool:
		n := int64(ev.popOp().u)
		slot := ev.popArg()
		pool := ev.allocPool(slot.ref.(*arenaObj), n, ins.typ.Elem, ins.extra.pos)
		ev.pushOp(Value{ref: pool})

	case CallInsert:
		v := ev.popOp()
		pool := ev.popArg().ref.(*poolObj)
		ev.pushOp(pool.insert(v, ins.extra.pos))

	case CallGet:
		kv := ev.popOp()
		if ins.extra.typ2.Kind == TyMap {
			m := ev.popArg().ref.(*mapObj)
			ev.pushOp(m.get(kv, ins.typ))
			return
		}
		pool := ev.popArg().ref.(*poolObj)
		checkPool(pool)
		row, _, ok := pool.lookupHandle(kv)
		if !ok {
			ev.pushOp(makeCase(ins.typ, 0, Value{}))
			return
		}
		val := pool.readRow(row)
		ev.pushOp(makeCase(ins.typ, 1, val))

	case CallSet:
		v := ev.popOp()
		hv := ev.popOp()
		pool := ev.popArg().ref.(*poolObj)
		checkPool(pool)
		row, _, ok := pool.lookupHandle(hv)
		if !ok {
			ev.pushOp(makeCase(ins.typ, 0, Value{}))
			return
		}
		old := pool.readRow(row)
		pool.writeRow(row, v)
		ev.pushOp(makeCase(ins.typ, 1, old))

	case CallRemove:
		kv := ev.popOp()
		if ins.extra.typ2.Kind == TyMap {
			m := ev.popArg().ref.(*mapObj)
			ev.pushOp(m.remove(kv, ins.typ))
			return
		}
		pool := ev.popArg().ref.(*poolObj)
		ev.pushOp(pool.remove(kv, ins.typ))

	case CallHandleAt:
		iv := ev.popOp()
		pool := ev.popArg().ref.(*poolObj)
		checkPool(pool)
		idx := checkIndex(iv, ins.flag, pool.length, ins.extra.pos)
		sIdx := pool.rowToSlot[idx]
		ev.pushOp(makeHandle(pool.id, sIdx, pool.slots[sIdx].gen))

	case CallDot:
		bv := ev.popOp()
		av := ev.popOp()
		ev.pushOp(evalDot(ins.extra.typ2, av, bv))

	case CallCross:
		bv := ev.popOp()
		av := ev.popOp()
		ev.pushOp(evalCross(av, bv))

	case CallSqrt:
		v := ev.popOp()
		ev.pushOp(evalSqrt(ins.typ, v))

	case CallAllocMap:
		n := int64(ev.popOp().u)
		slot := ev.popArg()
		m := ev.allocMap(slot.ref.(*arenaObj), n, ins.typ.Key, ins.typ.Elem, ins.extra.pos)
		ev.pushOp(Value{ref: m})

	case CallPut:
		v := ev.popOp()
		k := ev.popOp()
		m := ev.popArg().ref.(*mapObj)
		ev.pushOp(m.put(k, v, ins.typ, ins.extra.pos))

	case CallLoad4, CallLoad8:
		iv := ev.popOp()
		sv := ev.popArg().ref.(*sliceView)
		checkArena(sv.mem)
		n := ins.typ.Len
		idx := checkLaneRange(iv, ins.flag, sv.length, n, ins.extra.pos)
		dst := make([]byte, n*4)
		start := sv.off + idx*4
		copy(dst, sv.mem.buf[start:start+n*4])
		ev.pushOp(Value{ref: dst})

	case CallStore4, CallStore8:
		v := ev.popOp()
		iv := ev.popOp()
		slot := ev.popArg()
		sv := slot.ref.(*sliceView)
		checkArena(sv.mem)
		if slot.readOnly || sv.readOnly {
			internalf("cannot store into read-only slice")
		}
		var n int64 = 4
		if ins.extra.callKind == CallStore8 {
			n = 8
		}
		idx := checkLaneRange(iv, ins.flag, sv.length, n, ins.extra.pos)
		start := sv.off + idx*4
		copy(sv.mem.buf[start:start+n*4], v.bytes())

	case CallAnyOf:
		mb := ev.popOp().bytes()
		anyTrue := false
		for off := 0; off < len(mb); off += 4 {
			if binary.LittleEndian.Uint32(mb[off:]) != 0 {
				anyTrue = true
				break
			}
		}
		ev.pushOp(boolVal(anyTrue))

	case CallAllOf:
		mb := ev.popOp().bytes()
		allTrue := true
		for off := 0; off < len(mb); off += 4 {
			if binary.LittleEndian.Uint32(mb[off:]) == 0 {
				allTrue = false
				break
			}
		}
		ev.pushOp(boolVal(allTrue))

	case CallCountOf:
		mb := ev.popOp().bytes()
		var count uint64
		for off := 0; off < len(mb); off += 4 {
			if binary.LittleEndian.Uint32(mb[off:]) != 0 {
				count++
			}
		}
		ev.pushOp(Value{u: count})

	default:
		panic(fmt.Sprintf("unexpected CallKind: %d", ins.extra.callKind))
	}
}

// arithOp is the operator of a checked_ or saturating_ function.
func arithOp(k CallKind) TokenKind {
	switch k {
	case CallCheckedAdd, CallSaturatingAdd:
		return TokPlus
	case CallCheckedSub, CallSaturatingSub:
		return TokMinus
	case CallCheckedMul, CallSaturatingMul:
		return TokStar
	case CallCheckedDiv:
		return TokSlash
	case CallCheckedRem:
		return TokPercent
	default:
		panic(fmt.Sprintf("unexpected arithmetic CallKind: %d", k))
	}
}
