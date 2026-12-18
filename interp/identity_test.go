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

// TestBorrowIdentities checks that the borrow checks tell views and arenas
// apart by their own identity: the same view or arena borrowed twice is a
// conflict, two different ones never are. The views are empty and share
// their memory and offset, so no bytes overlap and only the identity can
// decide.
func TestBorrowIdentities(t *testing.T) {
	slice := NewSliceType(TypeU8)
	mem := &memObj{}
	ev := &evaluator{}
	borrowView := func() (*sliceView, borrowRec) {
		// As alloc_zeroed(mut a, 0) makes it.
		sv := &sliceView{mem: mem, elemSize: 1}
		_, rec := ev.makeBorrow(placeRef{ref: sv, typ: slice}, slice, true)
		if rec.view != sv || rec.start != rec.end {
			t.Fatalf("borrow of an empty slice: key %v, span %d..%d, want the view %p and no bytes", rec.view, rec.start, rec.end, sv)
		}
		return sv, rec
	}
	borrowArena := func(ar *arenaObj) borrowRec {
		_, rec := ev.makeBorrow(placeRef{ref: ar, typ: TypeArena}, TypeArena, true)
		if rec.arena != ar {
			t.Fatalf("borrow of an arena: key %p, want %p", rec.arena, ar)
		}
		return rec
	}
	newArena := func() *arenaObj {
		ar := &arenaObj{}
		ar.mem = &memObj{arena: ar}
		return ar
	}

	_, firstView := borrowView()
	firstArena := newArena()
	ev.mutBorrows.add(firstView, &ev.indexSteps)
	ev.mutBorrows.add(borrowArena(firstArena), &ev.indexSteps)
	if !conflictsIn(ev, firstView) {
		t.Errorf("the same view borrowed twice is not a conflict")
	}
	if !conflictsIn(ev, borrowArena(firstArena)) {
		t.Errorf("the same arena borrowed twice is not a conflict")
	}
	for i := range 4 {
		if _, rec := borrowView(); conflictsIn(ev, rec) {
			t.Errorf("view %d conflicts with another view of the same memory", i)
		}
		if conflictsIn(ev, borrowArena(newArena())) {
			t.Errorf("arena %d conflicts with another arena", i)
		}
	}
}
