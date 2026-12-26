package interp

import (
	"strings"
	"testing"
)

// TestPendingMutBorrowsNoQuadraticWork guards issue 231 point 2 through the
// two entry points every index of pending borrows passes through,
// pushPendingBorrow and popBorrows: 100,000 disjoint mut spans in one memory
// are added in ascending and in descending order, then all end at once, as
// for the arguments of one call. The spans must be held in one balanced tree
// for that memory, whose height stays logarithmic, so no record is moved and
// no step walks the others; a sorted list that moves the records behind an
// insertion or removal (the code before issue 231) has no such tree and fails
// here. The test counts nothing in time, so it is deterministic.
func TestPendingMutBorrowsNoQuadraticWork(t *testing.T) {
	const n = 100_000
	const maxHeight = 25 // 1.44 log2(n+2) for an AVL tree
	for _, descending := range []bool{false, true} {
		ev := &evaluator{}
		mem := &memObj{}
		for i := int64(0); i < n; i++ {
			at := i
			if descending {
				at = n - 1 - i
			}
			ev.pushPendingBorrow(borrowRec{isMut: true, mem: mem, start: at * 8, end: at*8 + 8}, "take")
		}
		root := ev.mutBorrows.spans[mem]
		if root == nil || ev.mutBorrows.count != n {
			t.Fatalf("descending=%v: %d mut borrows pending in the index, want %d in one tree", descending, ev.mutBorrows.count, n)
		}
		if h := spanHeight(root); h > maxHeight {
			t.Fatalf("descending=%v: height %d after %d mut borrows, want <= %d", descending, h, n, maxHeight)
		}
		ev.popBorrows(n) // as when the call starts
		if ev.mutBorrows.count != 0 || len(ev.pendingBorrows) != 0 || ev.mutBorrows.spans[mem] != nil {
			t.Fatalf("descending=%v: %d borrows still pending", descending, ev.mutBorrows.count)
		}
	}
}

func makeTestPoolStruct(numPools int) (*poolStructObj, []*poolObj) {
	arenaMem := &memObj{buf: make([]byte, numPools*64)}
	pools := make([]*poolObj, numPools)
	for i := range numPools {
		pools[i] = &poolObj{
			id:       uint32(i + 1),
			mem:      arenaMem,
			rowsOff:  int64(i * 64),
			elemSize: 8,
			elemType: TypeI64,
			capacity: 8,
		}
	}
	ps := &poolStructObj{
		mem:   &memObj{buf: make([]byte, 8)},
		pools: pools,
	}
	return ps, pools
}

// TestPoolStructRepeatedBorrowSkipsReenteringSpans checks that borrowing the
// same pool struct many times in one call enters its spans only on the first
// borrow and removes them only on the last, leaving no zero count behind.
func TestPoolStructRepeatedBorrowSkipsReenteringSpans(t *testing.T) {
	t.Parallel()
	const numPools = 64
	const repeats = 100
	ps, _ := makeTestPoolStruct(numPools)
	rec := poolStructBorrowRec(ps, false)

	ev := &evaluator{}
	ev.pushPendingBorrow(rec, "take")
	stepsAfterFirst := ev.indexSteps
	if stepsAfterFirst == 0 {
		t.Fatalf("expected non-zero indexSteps on first borrow")
	}

	for range repeats {
		ev.pushPendingBorrow(rec, "take")
	}
	if ev.indexSteps != stepsAfterFirst {
		t.Fatalf("repeated borrows re-entered spans: indexSteps = %d, want %d", ev.indexSteps, stepsAfterFirst)
	}
	if got := ev.refBorrows.poolStructs[ps]; got != 1+repeats {
		t.Fatalf("poolStructs count = %d, want %d", got, 1+repeats)
	}

	ev.popBorrows(repeats)
	if ev.indexSteps != stepsAfterFirst {
		t.Fatalf("non-final removals touched spans: indexSteps = %d, want %d", ev.indexSteps, stepsAfterFirst)
	}
	if got := ev.refBorrows.poolStructs[ps]; got != 1 {
		t.Fatalf("poolStructs count after popping %d = %d, want 1", repeats, got)
	}

	ev.popBorrows(1)
	if ev.indexSteps <= stepsAfterFirst {
		t.Fatalf("final removal did not remove spans: indexSteps = %d, want > %d", ev.indexSteps, stepsAfterFirst)
	}
	if len(ev.refBorrows.poolStructs) != 0 {
		t.Fatalf("poolStructs entry left behind at zero: %v", ev.refBorrows.poolStructs)
	}
	if ev.refBorrows.count != 0 || len(ev.refBorrows.objs) != 0 || len(ev.refBorrows.spans) != 0 {
		t.Fatalf("borrowIndex not empty after final removal: count=%d objs=%d spans=%d",
			ev.refBorrows.count, len(ev.refBorrows.objs), len(ev.refBorrows.spans))
	}
}

// TestPoolStructRefCountConflictLifetime checks that conflicts with a whole
// pool struct borrow persist after one of two borrows ends, disappear after
// both end, and remain accurate when a single pool is borrowed beside the
// whole struct.
func TestPoolStructRefCountConflictLifetime(t *testing.T) {
	t.Parallel()
	ps, pools := makeTestPoolStruct(3)
	p0, p1, empty := pools[0], pools[1], pools[2]
	// A pool of capacity 0 holds no bytes, so only its identity conflicts.
	empty.capacity = 0

	wholeRef := poolStructBorrowRec(ps, false)
	wholeMut := poolStructBorrowRec(ps, true)
	p0Mut := poolBorrowRec(p0, true)
	p1Mut := poolBorrowRec(p1, true)
	emptyMut := poolBorrowRec(empty, true)
	emptyRowsMut := sliceBorrowRec(empty.rowsSlice(), true)
	row0Mut := borrowRec{isMut: true, mem: p0.mem, start: p0.rowOff(0), end: p0.rowOff(1)}
	fieldMut := borrowRec{isMut: true, mem: ps.mem, start: 0, end: 8}

	borrowConflicts := func(ev *evaluator, rec borrowRec) (conflict bool) {
		defer func() {
			if r := recover(); r != nil {
				if se, ok := r.(*StopError); ok && se.IsInternal && strings.Contains(se.Msg, "conflicting borrows") {
					conflict = true
					return
				}
				panic(r)
			}
		}()
		ev.pushPendingBorrow(rec, "take")
		ev.popBorrows(1)
		return false
	}

	checkAll := func(t *testing.T, ev *evaluator, want bool, label string) {
		t.Helper()
		for _, tc := range []struct {
			name string
			rec  borrowRec
		}{
			{"whole", wholeMut},
			{"pool0", p0Mut},
			{"row0", row0Mut},
			{"pool1", p1Mut},
			{"empty pool", emptyMut},
			{"rows of the empty pool", emptyRowsMut},
			{"field", fieldMut},
		} {
			if got := borrowConflicts(ev, tc.rec); got != want {
				t.Fatalf("%s (%s): conflicts = %v, want %v", label, tc.name, got, want)
			}
		}
	}

	ev := &evaluator{}
	ev.pushPendingBorrow(wholeRef, "take")
	ev.pushPendingBorrow(wholeRef, "take")
	checkAll(t, ev, true, "with two borrows")

	ev.popBorrows(1)
	checkAll(t, ev, true, "after one of two borrows ended")

	ev.popBorrows(1)
	checkAll(t, ev, false, "after both borrows ended")
	if len(ev.refBorrows.poolStructs) != 0 {
		t.Fatalf("poolStructs entry left behind at zero: %v", ev.refBorrows.poolStructs)
	}

	// Borrowing one pool beside the whole struct: ending the whole struct
	// borrow keeps the conflict on that pool and drops it on the other pool
	// and non-pool field.
	ev.pushPendingBorrow(poolBorrowRec(p0, false), "take")
	ev.pushPendingBorrow(wholeRef, "take")
	ev.popBorrows(1) // end whole struct borrow
	if !borrowConflicts(ev, wholeMut) || !borrowConflicts(ev, p0Mut) || !borrowConflicts(ev, row0Mut) {
		t.Fatalf("expected conflict on p0 and whole struct while p0 is still borrowed")
	}
	if borrowConflicts(ev, p1Mut) || borrowConflicts(ev, fieldMut) {
		t.Fatalf("unexpected conflict on p1 or non-pool field after whole struct borrow ended")
	}
	ev.popBorrows(1) // end p0 borrow
	checkAll(t, ev, false, "after p0 borrow also ended")

	// The other way round: only the empty pool is held.
	ev.pushPendingBorrow(poolBorrowRec(empty, false), "take")
	if !borrowConflicts(ev, wholeMut) {
		t.Fatalf("expected conflict on whole struct while its empty pool is borrowed")
	}
	ev.popBorrows(1)
	checkAll(t, ev, false, "after the borrow of the empty pool ended")
	if ev.refBorrows.count != 0 || len(ev.refBorrows.poolStructs) != 0 || len(ev.refBorrows.objs) != 0 || len(ev.refBorrows.spans) != 0 {
		t.Fatalf("refBorrows not empty after all borrows ended: count=%d poolStructs=%d objs=%d spans=%d",
			ev.refBorrows.count, len(ev.refBorrows.poolStructs), len(ev.refBorrows.objs), len(ev.refBorrows.spans))
	}
	if ev.mutBorrows.count != 0 || len(ev.mutBorrows.poolStructs) != 0 || len(ev.mutBorrows.objs) != 0 || len(ev.mutBorrows.spans) != 0 {
		t.Fatalf("mutBorrows not empty after all borrows ended: count=%d poolStructs=%d objs=%d spans=%d",
			ev.mutBorrows.count, len(ev.mutBorrows.poolStructs), len(ev.mutBorrows.objs), len(ev.mutBorrows.spans))
	}
}

// TestEmptySoaSliceBorrowIsConstant checks that borrowing a 0-length column
// slice records only its own key (not one key per field), and that borrowing
// columns of a 0-length slice records only the column key and the shared
// "some column" key, leaving nothing behind when popped.
func TestEmptySoaSliceBorrowIsConstant(t *testing.T) {
	t.Parallel()
	const numFields = 2000
	const repeats = 100
	sv := &soaSliceView{
		elemType: &Type{Kind: TyStruct, Fields: make([]StructField, numFields)},
		length:   0,
	}
	wholeRef := soaSliceBorrowRec(sv, false)
	wholeMut := soaSliceBorrowRec(sv, true)
	col0Mut := borrowRec{isMut: true, obj: soaColKey{sv: sv, field: 0}, soaEmptyCol: sv}
	colLastRef := borrowRec{isMut: false, obj: soaColKey{sv: sv, field: numFields - 1}, soaEmptyCol: sv}

	ev := &evaluator{}
	ev.pushPendingBorrow(wholeRef, "take")
	if len(ev.refBorrows.objs) != 1 || ev.refBorrows.objs[sv] != 1 {
		t.Fatalf("whole empty slice borrow recorded %d keys (objs[sv]=%d), want 1 key", len(ev.refBorrows.objs), ev.refBorrows.objs[sv])
	}
	if ev.indexSteps != 0 {
		t.Fatalf("whole empty slice borrow indexSteps = %d, want 0", ev.indexSteps)
	}

	for range repeats {
		ev.pushPendingBorrow(wholeRef, "take")
	}
	if len(ev.refBorrows.objs) != 1 || ev.refBorrows.objs[sv] != 1+repeats {
		t.Fatalf("repeated empty slice borrows recorded %d keys (objs[sv]=%d), want 1 key with count %d",
			len(ev.refBorrows.objs), ev.refBorrows.objs[sv], 1+repeats)
	}
	if ev.indexSteps != 0 {
		t.Fatalf("repeated empty slice borrows indexSteps = %d, want 0", ev.indexSteps)
	}

	ev.popBorrows(repeats)
	if len(ev.refBorrows.objs) != 1 || ev.refBorrows.objs[sv] != 1 {
		t.Fatalf("after popping %d: keys=%d objs[sv]=%d, want 1 and 1", repeats, len(ev.refBorrows.objs), ev.refBorrows.objs[sv])
	}

	ev.popBorrows(1)
	if ev.refBorrows.count != 0 || len(ev.refBorrows.objs) != 0 || len(ev.refBorrows.spans) != 0 {
		t.Fatalf("refBorrows not empty after final removal: count=%d objs=%d spans=%d",
			ev.refBorrows.count, len(ev.refBorrows.objs), len(ev.refBorrows.spans))
	}

	ev.pushPendingBorrow(col0Mut, "take")
	ev.pushPendingBorrow(colLastRef, "take")
	if len(ev.mutBorrows.objs) != 2 || len(ev.refBorrows.objs) != 2 {
		t.Fatalf("column borrows recorded mut=%d ref=%d keys, want 2 and 2", len(ev.mutBorrows.objs), len(ev.refBorrows.objs))
	}
	if !ev.mutBorrows.conflicts(wholeRef, &ev.borrowChecks) {
		t.Fatalf("expected whole ref to conflict with pending mut column")
	}
	if !ev.refBorrows.conflicts(wholeMut, &ev.borrowChecks) {
		t.Fatalf("expected whole mut to conflict with pending ref column")
	}
	ev.popBorrows(2)
	if ev.mutBorrows.count != 0 || len(ev.mutBorrows.objs) != 0 || len(ev.mutBorrows.spans) != 0 {
		t.Fatalf("mutBorrows not empty after column removals: count=%d objs=%d spans=%d",
			ev.mutBorrows.count, len(ev.mutBorrows.objs), len(ev.mutBorrows.spans))
	}
	if ev.refBorrows.count != 0 || len(ev.refBorrows.objs) != 0 || len(ev.refBorrows.spans) != 0 {
		t.Fatalf("refBorrows not empty after column removals: count=%d objs=%d spans=%d",
			ev.refBorrows.count, len(ev.refBorrows.objs), len(ev.refBorrows.spans))
	}
}

// TestEmptySoaColumnBorrowsShareKey checks that columns of one empty column
// slice count the key they share: when one of them ends, the whole slice still
// conflicts with the others. The slice has no element type, so a lookup that
// walked its fields would panic.
func TestEmptySoaColumnBorrowsShareKey(t *testing.T) {
	t.Parallel()
	for _, isMut := range []bool{false, true} {
		sv := &soaSliceView{}
		someColumn := soaColKey{sv: sv, field: -1}
		column := func(field int) borrowRec {
			return borrowRec{isMut: isMut, obj: soaColKey{sv: sv, field: field}, soaEmptyCol: sv}
		}
		ev := &evaluator{}
		idx := &ev.refBorrows
		if isMut {
			idx = &ev.mutBorrows
		}
		whole := soaSliceBorrowRec(sv, !isMut)

		ev.pushPendingBorrow(column(0), "take")
		ev.pushPendingBorrow(column(3), "take")
		if idx.objs[someColumn] != 2 {
			t.Fatalf("mut %v: shared key counts %d columns, want 2", isMut, idx.objs[someColumn])
		}
		if idx.conflicts(column(1), &ev.borrowChecks) {
			t.Fatalf("mut %v: a third column conflicts", isMut)
		}
		ev.popBorrows(1)
		if idx.objs[someColumn] != 1 || !idx.conflicts(whole, &ev.borrowChecks) {
			t.Fatalf("mut %v: the whole slice is free while a column is borrowed (shared key counts %d)",
				isMut, idx.objs[someColumn])
		}
		if idx.conflicts(column(3), &ev.borrowChecks) {
			t.Fatalf("mut %v: the column whose borrow ended still conflicts", isMut)
		}
		ev.popBorrows(1)
		if idx.count != 0 || len(idx.objs) != 0 || idx.conflicts(whole, &ev.borrowChecks) {
			t.Fatalf("mut %v: records left behind: count %d, %d keys", isMut, idx.count, len(idx.objs))
		}
	}
}

// TestPoolStructRefusedBorrowLeavesNothing checks that a refused borrow of a
// whole pool struct takes back what it recorded for the pools before the
// conflict, in the table it wrote to, and keeps the borrow that was pending.
func TestPoolStructRefusedBorrowLeavesNothing(t *testing.T) {
	t.Parallel()
	for _, isMut := range []bool{false, true} {
		ps, pools := makeTestPoolStruct(3)
		ev := &evaluator{}
		ev.pushPendingBorrow(poolBorrowRec(pools[1], true), "take")
		func() {
			defer func() {
				se, ok := recover().(*StopError)
				if !ok || !strings.Contains(se.Msg, "conflicting borrows") {
					t.Fatalf("mut %v: no conflict: %v", isMut, se)
				}
			}()
			ev.pushPendingBorrow(poolStructBorrowRec(ps, isMut), "take")
		}()
		if r := &ev.refBorrows; r.count != 0 || len(r.poolStructs) != 0 || len(r.objs) != 0 || len(r.spans) != 0 {
			t.Fatalf("mut %v: refBorrows keeps count %d, %d structs, %d objects, %d spans",
				isMut, r.count, len(r.poolStructs), len(r.objs), len(r.spans))
		}
		if m := &ev.mutBorrows; m.count != 1 || len(m.poolStructs) != 0 || len(m.objs) != 1 || m.objs[pools[1]] != 1 {
			t.Fatalf("mut %v: mutBorrows is not the pending borrow alone: count %d, %d structs, objects %v",
				isMut, m.count, len(m.poolStructs), m.objs)
		}
		ev.popBorrows(1)
		if m := &ev.mutBorrows; m.count != 0 || len(m.objs) != 0 || len(m.spans) != 0 {
			t.Fatalf("mut %v: mutBorrows not empty at the end", isMut)
		}
	}
}
