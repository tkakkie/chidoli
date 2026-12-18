package interp

import "testing"

// conflictsIn reports whether ev.checkBorrowConflict finds rec in conflict
// with the borrows pending in ev.
func conflictsIn(ev *evaluator, rec borrowRec) (conflict bool) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*StopError)
			if !ok || !se.IsInternal {
				panic(r)
			}
			conflict = true
		}
	}()
	ev.checkBorrowConflict(rec, "f")
	return false
}

// TestBorrowIdentitiesNeverCollide checks that two different views, or two
// different arenas, are never taken for the same one by the borrow checks
// of the interpreter, however many have been made before: identities that
// came from a counter could wrap around and repeat.
func TestBorrowIdentitiesNeverCollide(t *testing.T) {
	arr := NewArrayType(TypeU8, 4)
	slice := NewSliceType(TypeU8)
	ev := &evaluator{}
	borrowArray := func() borrowRec {
		_, rec := ev.makeBorrow(placeRef{mem: &memObj{buf: make([]byte, 4)}, typ: arr}, slice, true)
		return rec
	}
	borrowArena := func(ar *arenaObj) borrowRec {
		_, rec := ev.makeBorrow(placeRef{ref: ar, typ: TypeArena}, TypeArena, true)
		return rec
	}

	firstView := borrowArray()
	firstArena := newTestArena(ev)
	ev.mutBorrows.add(firstView, &ev.indexSteps)
	ev.mutBorrows.add(borrowArena(firstArena), &ev.indexSteps)
	// The same view or arena again is a conflict.
	if !conflictsIn(ev, firstView) {
		t.Fatalf("the same view borrowed twice is not a conflict")
	}
	if !conflictsIn(ev, borrowArena(firstArena)) {
		t.Fatalf("the same arena borrowed twice is not a conflict")
	}

	nearIdentityLimit(ev)
	for i := 0; i < 4; i++ {
		if conflictsIn(ev, borrowArray()) {
			t.Fatalf("view %d made near the identity limit conflicts with an earlier one", i)
		}
		if conflictsIn(ev, borrowArena(newTestArena(ev))) {
			t.Fatalf("arena %d made near the identity limit conflicts with an earlier one", i)
		}
	}
}

func newTestArena(*evaluator) *arenaObj {
	ar := &arenaObj{}
	ar.mem = &memObj{arena: ar}
	return ar
}

// nearIdentityLimit stood for setting the counter the identities came from
// near its limit; views and arenas are now their own identities.
func nearIdentityLimit(*evaluator) {}
