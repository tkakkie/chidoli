package interp

import (
	"math/bits"
	"weak"
)

// appendWeak appends a weak pointer to p, first compacting away entries whose
// targets were already collected whenever s is at capacity. When compaction
// leaves the slice more than half full, it grows to twice the live length so
// appends stay amortized.
func appendWeak[T any](s []weak.Pointer[T], p *T) []weak.Pointer[T] {
	if len(s) == cap(s) && len(s) > 0 {
		n := 0
		for _, wp := range s {
			if wp.Value() != nil {
				s[n] = wp
				n++
			}
		}
		if n > cap(s)/2 {
			grown := make([]weak.Pointer[T], n, 2*n)
			copy(grown, s[:n])
			s = grown
		} else {
			clear(s[n:])
			s = s[:n]
		}
	}
	return append(s, weak.Make(p))
}

type arenaObj struct {
	capacity int64
	used     int64
	closed   bool
	mem      *memObj
	// Weak pointers let out-of-scope pools and maps be collected while the
	// arena is open, while still clearing tables of live ones on close.
	pools []weak.Pointer[poolObj]
	maps  []weak.Pointer[mapObj]
}

func checkArena(mem *memObj) {
	if mem == nil {
		internalf("access through uninitialized view or place")
	}
	if mem.arena != nil && mem.arena.closed {
		internalf("access through closed arena")
	}
}

func checkArenaObj(ar *arenaObj) {
	if ar == nil {
		internalf("access through uninitialized arena")
	}
	if ar.closed {
		internalf("access through closed arena")
	}
}

type arenaRange struct {
	align int64
	elem  int64
	extra uint64
}

// planArena checks the arena state, n >= 0 (R0501), and arena capacity (R0503),
// returning the starting offset of each range and the resulting ar.used without
// modifying ar.
func (ev *evaluator) planArena(ar *arenaObj, n int64, negMsg string, pos Pos, ranges ...arenaRange) (starts [3]int64, newUsed int64) {
	checkArenaObj(ar)
	if n < 0 {
		stopf("R0501", pos, negMsg)
	}
	cur := ar.used
	for i, r := range ranges {
		start := roundUp(cur, r.align)
		if start > ar.capacity {
			stopf("R0503", pos, "arena out of space")
		}
		avail := uint64(ar.capacity - start)
		hi, lo := bits.Mul64(uint64(n), uint64(r.elem))
		if hi != 0 || lo > avail || r.extra > avail-lo {
			stopf("R0503", pos, "arena out of space")
		}
		starts[i] = start
		cur = start + int64(lo+r.extra)
	}
	return starts, cur
}

// reserveArena reserves one or more aligned ranges in ar for n elements,
// checking the arena state, n >= 0 (R0501), and arena capacity (R0503), then
// advancing ar.used. It returns the starting offset of each range.
func (ev *evaluator) reserveArena(ar *arenaObj, n int64, negMsg string, pos Pos, ranges ...arenaRange) [3]int64 {
	starts, newUsed := ev.planArena(ar, n, negMsg, pos, ranges...)
	ar.used = newUsed
	return starts
}

func (ev *evaluator) allocArena(ar *arenaObj, n, elemSize, elemAlign int64, pos Pos) (*memObj, int64) {
	starts := ev.reserveArena(ar, n, "negative allocation count", pos,
		arenaRange{align: elemAlign, elem: elemSize},
	)
	return ar.mem, starts[0]
}

// allocSoaArena allocates a column slice of n elements of struct type elem
// per 21.6 and 10.5.
func (ev *evaluator) allocSoaArena(ar *arenaObj, n int64, elem *Type, pos Pos) (*memObj, int64, int64) {
	r := arenaRange{align: 1}
	if n > 0 {
		l := elem.getSoaLayout()
		pad := elem.soaPadFor(l, alignRem(n))
		var totalPad uint64
		if pad != nil {
			totalPad = uint64(pad[len(elem.Fields)])
		}
		r = arenaRange{
			align: elem.Align,
			elem:  l.sizePrefix[len(elem.Fields)],
			extra: totalPad,
		}
	}
	starts := ev.reserveArena(ar, n, "negative allocation count", pos, r)
	return ar.mem, starts[0], ar.used - starts[0]
}
