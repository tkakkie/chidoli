package interp

import "testing"

func mustCheck(t *testing.T, src string) *CheckedProgram {
	t.Helper()
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return cp
}

func TestPendingBorrowDeepRecursionLinearChecks(t *testing.T) {
	t.Parallel()

	t.Run("ref_recursion_stops_R0401_at_6_23", func(t *testing.T) {
		t.Parallel()
		src := `fn combine(x: ref i64, y: i64) -> i64 {
    return x + y
}

fn down(x: ref i64) -> i64 {
    return combine(x, down(x))
}

fn main() {
    let x = 1
    print(down(x))
}
`
		cp := mustCheck(t, src)
		stop, checks := runWithStats(cp, RunOptions{VirtualClock: true})
		if stop == nil || stop.Code != "R0401" {
			t.Fatalf("got stop=%+v, want R0401", stop)
		}
		if stop.Pos.Line != 6 || stop.Pos.Col != 23 {
			t.Fatalf("got pos %d:%d, want 6:23", stop.Pos.Line, stop.Pos.Col)
		}
		// With quadratic scanning this does ~2e10 comparisons; indexed does 0.
		if checks > 1000 {
			t.Fatalf("borrow comparisons = %d, want <= 1000", checks)
		}
	})

	t.Run("ref_recursion_with_unrelated_pending_mut_borrow", func(t *testing.T) {
		t.Parallel()
		src := `fn combine(x: ref i64, y: i64) -> i64 {
    return x + y
}

fn down(x: ref i64) -> i64 {
    return combine(x, down(x))
}

fn outer(other: mut i64, res: i64) -> i64 {
    other += res
    return other
}

fn main() {
    let x = 1
    var y = 2
    print(outer(mut y, down(x)))
}
`
		cp := mustCheck(t, src)
		stop, checks := runWithStats(cp, RunOptions{VirtualClock: true})
		if stop == nil || stop.Code != "R0401" {
			t.Fatalf("got stop=%+v, want R0401", stop)
		}
		if stop.Pos.Line != 6 || stop.Pos.Col != 23 {
			t.Fatalf("got pos %d:%d, want 6:23", stop.Pos.Line, stop.Pos.Col)
		}
		if checks > 1000 {
			t.Fatalf("borrow comparisons = %d, want <= 1000", checks)
		}
	})

	t.Run("ref_recursion_with_disjoint_field_pending_mut_borrow", func(t *testing.T) {
		t.Parallel()
		src := `struct Pair {
    x: i64
    y: i64
}

fn combine(x: ref i64, y: i64) -> i64 {
    return x + y
}

fn down(x: ref i64) -> i64 {
    return combine(x, down(x))
}

fn outer(other: mut i64, res: i64) -> i64 {
    other += res
    return other
}

fn main() {
    var p = Pair{x: 1, y: 2}
    print(outer(mut p.y, down(p.x)))
}
`
		cp := mustCheck(t, src)
		stop, checks := runWithStats(cp, RunOptions{VirtualClock: true})
		if stop == nil || stop.Code != "R0401" {
			t.Fatalf("got stop=%+v, want R0401", stop)
		}
		if stop.Pos.Line != 11 || stop.Pos.Col != 23 {
			t.Fatalf("got pos %d:%d, want 11:23", stop.Pos.Line, stop.Pos.Col)
		}
		// Linear in recursion depth (~2e5 frames), far below quadratic (~2e10).
		const maxChecks = 1_000_000
		if checks > maxChecks {
			t.Fatalf("borrow comparisons = %d, want <= %d", checks, maxChecks)
		}
	})

	t.Run("conflicting_pending_mut_borrow_still_detected", func(t *testing.T) {
		t.Parallel()
		// Static checks reject this program (E5009, rule 8.7); the
		// interpreter's check.go does not enforce E5009, so Run catches it
		// as an internal borrow conflict.
		src := `fn combine(x: ref i64, y: i64) -> i64 {
    return x + y
}

fn down(x: ref i64) -> i64 {
    return combine(x, down(x))
}

fn outer(a: mut i64, res: i64) -> i64 {
    a += res
    return a
}

fn main() {
    var x = 1
    print(outer(mut x, down(x)))
}
`
		cp := mustCheck(t, src)
		stop, _ := runWithStats(cp, RunOptions{VirtualClock: true})
		const wantMsg = "conflicting borrows in call to down"
		if stop == nil || !stop.IsInternal || stop.Msg != wantMsg {
			t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, wantMsg)
		}
	})
}
