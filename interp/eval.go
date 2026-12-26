package interp

import (
	"fmt"
	"time"
)

const (
	StackBudget int64 = 64 * 1024 * 1024
	ArenaBudget int64 = 1024 * 1024 * 1024

	// maxFrameByteLocal is the largest byte-stored local variable placed in
	// frame.bytes instead of allocating its own memObj and localSlot.
	maxFrameByteLocal int64 = 256
	// maxFrameBytes is the most bytes a single call frame reserves in
	// frame.bytes. Locals that would exceed it get their own memObj.
	maxFrameBytes int64 = 4096
)

func isFrameByteType(typ *Type) bool {
	return typ != nil && typ.storage() == storeBytes && typ.Size <= maxFrameByteLocal
}

type StopError struct {
	Code       string
	File       string
	Pos        Pos
	Msg        string
	IsWriteErr bool
	IsReadErr  bool // the copy of the record cannot be read (19.5)
	IsMemErr   bool
	IsExtern   bool // a call of an external function, which the interpreter cannot make (12.5)
	IsInternal bool
}

type RunOptions struct {
	VirtualClock bool
	Replay       *Record            // nil for a run without --replay (18)
	WriteLine    func([]byte) error // the bytes are valid only during the call
	AllocArena   func(size int64) ([]byte, error)
	FreeArena    func([]byte)
}

type frame struct {
	fn      *FnDecl
	code    []instr
	pc      int
	scalars *memObj
	bytes   *memObj
	locals  []localSlot
	// item is the innermost thing still to do when the function is left: the
	// index in code of an opDefer or opOpenArena, which names the one to do
	// after it, or noItem. So a frame needs no memory for each registered call.
	item int
	// resumePC is the opLeave that started the registered call that runs.
	resumePC   int
	opBase     int
	placeBase  int
	argBase    int
	borrowBase int
}

type evaluator struct {
	globals         []localSlot
	frames          []frame
	operands        []Value
	places          []placeRef
	callArgs        []localSlot
	openArenas      []*arenaObj
	virtualClock    bool
	replay          *Record
	clockCalls      uint64
	startTime       time.Time
	stackUsed       int64
	arenaBudgetUsed int64
	poolsMade       uint32
	initialSlotGen  uint32 // 0 means 1 (default); tests may set a higher starting generation
	pendingBorrows  []borrowRec
	mutBorrows      borrowIndex
	refBorrows      borrowIndex
	borrowChecks    uint64
	indexSteps      uint64 // tree nodes visited adding and removing borrows
	poolFieldVisits uint64 // pool struct fields visited checking and lending
	writeLine       func([]byte) error
	printBuf        []byte
	allocArenaMem   func(int64) ([]byte, error)
	freeArenaMem    func([]byte)
}

func stopf(code string, pos Pos, msg string) {
	panic(&StopError{Code: code, Pos: pos, Msg: msg})
}

func internalf(format string, args ...any) {
	panic(&StopError{IsInternal: true, Msg: fmt.Sprintf(format, args...)})
}

func Run(cp *CheckedProgram, opts RunOptions) *StopError {
	stop, _ := runWithStats(cp, opts)
	return stop
}

func runWithStats(cp *CheckedProgram, opts RunOptions) (*StopError, uint64) {
	stop, st := runWithAllStats(cp, opts)
	return stop, st.borrowChecks
}

// runStats counts the work of the run-time watcher of borrows: borrowChecks
// the pending borrows compared in overlap queries, indexSteps the work of
// adding and removing them.
type runStats struct {
	borrowChecks    uint64
	indexSteps      uint64
	poolFieldVisits uint64
}

func runWithAllStats(cp *CheckedProgram, opts RunOptions) (stop *StopError, st runStats) {
	return runWithPoolState(cp, opts, 0, 1)
}

func runWithPoolState(cp *CheckedProgram, opts RunOptions, startPoolsMade, startSlotGen uint32) (stop *StopError, st runStats) {
	allocFn, freeFn := opts.AllocArena, opts.FreeArena
	if allocFn == nil {
		allocFn, freeFn = osAllocArena, osFreeArena
	} else if freeFn == nil {
		// Memory from elsewhere must never reach osFreeArena.
		freeFn = func([]byte) {}
	}
	globals := cp.Globals
	if globals == nil && cp.Program != nil {
		globals = cp.Program.Globals
	}
	ev := &evaluator{
		globals:        make([]localSlot, len(globals)),
		virtualClock:   opts.VirtualClock,
		replay:         opts.Replay,
		startTime:      time.Now(),
		stackUsed:      cp.Main.FrameCost,
		poolsMade:      startPoolsMade,
		initialSlotGen: startSlotGen,
		writeLine:      opts.WriteLine,
		allocArenaMem:  allocFn,
		freeArenaMem:   freeFn,
	}
	defer func() {
		st = runStats{borrowChecks: ev.borrowChecks, indexSteps: ev.indexSteps, poolFieldVisits: ev.poolFieldVisits}
		// A stop runs no registered call (7.12); the memory goes back.
		for len(ev.openArenas) > 0 {
			ev.closeLastArena()
		}
		if r := recover(); r != nil {
			if se, ok := r.(*StopError); ok {
				if se.File == "" {
					if len(ev.frames) > 0 && ev.frames[len(ev.frames)-1].fn != nil {
						se.File = ev.frames[len(ev.frames)-1].fn.File
					} else if cp.Main != nil {
						se.File = cp.Main.File
					}
				}
				stop = se
				return
			}
			if ie, ok := r.(interpErr); ok {
				stop = &StopError{IsInternal: true, Msg: ie.err.Error()}
				return
			}
			panic(r)
		}
	}()
	for i, g := range globals {
		if g.ResolvedType != nil {
			ev.globals[i] = ev.newValueSlot(g.ResolvedType, cp.GlobalVals[i])
		}
	}
	ev.pushFrame(cp.Main, cp.Main.code)
	ev.exec()
	if ev.replay != nil {
		ev.replay.finish(cp.Main.Pos)
	}
	return nil, runStats{borrowChecks: ev.borrowChecks, indexSteps: ev.indexSteps, poolFieldVisits: ev.poolFieldVisits}
}

func newConstEvaluator(numGlobals int) *evaluator {
	return &evaluator{globals: make([]localSlot, numGlobals)}
}

func (ev *evaluator) setGlobal(slot int, typ *Type, v Value) {
	ev.globals[slot] = ev.newValueSlot(typ, v)
}

func (ev *evaluator) evalConstExpr(e Expr) (val Value, stop *StopError) {
	defer func() {
		if r := recover(); r != nil {
			if se, ok := r.(*StopError); ok {
				stop = se
				return
			}
			if ie, ok := r.(interpErr); ok {
				stop = &StopError{IsInternal: true, Msg: ie.err.Error()}
				return
			}
			panic(r)
		}
	}()
	ev.frames = ev.frames[:0]
	ev.operands = ev.operands[:0]
	ev.places = ev.places[:0]
	ev.callArgs = ev.callArgs[:0]
	ev.openArenas = ev.openArenas[:0]
	ev.popBorrows(len(ev.pendingBorrows))
	ev.pushFrame(nil, lowerExpr(e))
	ev.exec()
	return ev.popOp(), nil
}

var (
	sliceU8Type  = NewSliceType(TypeU8)
	sliceF32Type = NewSliceType(TypeF32)
)
