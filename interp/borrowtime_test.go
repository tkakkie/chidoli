package interp

import (
	"testing"
	"time"
)

// TestPendingMutBorrowsNoQuadraticWork guards issue 231 point 2 through the
// two entry points every index of pending borrows passes through,
// pushPendingBorrow and popBorrows, so it holds for any structure: 500,000
// disjoint mut spans in one memory are added in ascending and in descending
// order, then all end at once, as for the arguments of one call. A sorted
// list that moves the records behind an insertion or removal moves about
// 1.25e11 of them: the code before issue 231 took 38 s here. The tree takes
// about 0.2 s. The bound leaves a wide margin on either side for shared CI
// runners.
func TestPendingMutBorrowsNoQuadraticWork(t *testing.T) {
	const n = 500_000
	const limit = 10 * time.Second
	for _, descending := range []bool{false, true} {
		ev := &evaluator{}
		mem := &memObj{id: 1}
		begin := time.Now()
		check := func(stage string) {
			if took := time.Since(begin); took > limit {
				t.Fatalf("descending=%v: %s %d mut borrows took %v, want <= %v", descending, stage, n, took, limit)
			}
		}
		for i := int64(0); i < n; i++ {
			at := i
			if descending {
				at = n - 1 - i
			}
			ev.pushPendingBorrow(borrowRec{isMut: true, mem: mem, start: at * 8, end: at*8 + 8}, "take")
			if i%4096 == 0 {
				check("adding")
			}
		}
		ev.popBorrows(n) // as when the call starts
		check("adding and ending")
		if ev.mutBorrows.count != 0 || len(ev.pendingBorrows) != 0 {
			t.Fatalf("descending=%v: %d borrows still pending", descending, ev.mutBorrows.count)
		}
	}
}
