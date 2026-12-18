package interp

import "testing"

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
		mem := &memObj{id: 1}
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
