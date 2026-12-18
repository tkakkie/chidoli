package interp

import (
	"fmt"
	"strings"
	"testing"
)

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

// Pending borrows are indexed by span (issue 231), so the watcher's work grows
// as n log n, not n squared. The counts include no time: comparisons of
// pending spans in overlap queries, and tree nodes visited when borrows are
// added and removed (a structure that moves records must count each moved
// record there).
func TestPendingBorrowIndexScales(t *testing.T) {
	t.Parallel()

	t.Run("ref_spans_in_one_arena_with_mut_borrow_at_each_level", func(t *testing.T) {
		t.Parallel()
		// At each level a ref borrow of a new allocation stays pending during
		// the recursion (rule 8.7 accepts it: s and a are different places),
		// and the mut borrow of s[0] is compared with all of them.
		const depth = 25000
		src := fmt.Sprintf(`fn touch(x: mut i64) -> i64 {
    x += 1
    return x
}

fn combine(x: ref []i64, y: i64) -> i64 {
    return x[0] + y
}

fn descend(a: mut Arena, depth: i64) -> i64 {
    if depth == 0 {
        return 0
    }
    var s: []i64 = alloc_filled(mut a, 1, 1)
    let n = touch(mut s[0])
    return combine(s, descend(mut a, depth - 1)) + n
}

fn main() {
    arena a(%d) {
        print(descend(mut a, %d))
    }
}
`, depth*8, depth)
		out, stop, checks := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if want := fmt.Sprintf("%d\n", 4*depth); out != want {
			t.Fatalf("got %q, want %q", out, want)
		}
		// A linear search compares about depth*depth/2 = 312,500,000 spans;
		// the tree about 260,000.
		const maxChecks = 3_000_000
		if checks > maxChecks {
			t.Fatalf("borrow comparisons = %d, want <= %d", checks, maxChecks)
		}
	})

	for _, reverse := range []bool{false, true} {
		name := "many_mut_args_in_allocation_order"
		want := "1\n"
		if reverse {
			name = "many_mut_args_in_reverse_order"
			want = "0\n"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const n = 20000
			cp := mustCheck(t, manyMutArgsSrc(n, reverse))
			var out strings.Builder
			stop, st := runWithAllStats(cp, RunOptions{
				VirtualClock: true,
				WriteLine: func(b []byte) error {
					out.Write(b)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out.String() != want {
				t.Fatalf("got %q, want %q", out.String(), want)
			}
			// A sorted list moves about n*n/2 = 200,000,000 records; the tree
			// visits about 425,000 nodes.
			const maxSteps = 5_000_000
			if st.indexSteps > maxSteps {
				t.Fatalf("index steps = %d, want <= %d", st.indexSteps, maxSteps)
			}
			if st.borrowChecks > maxSteps {
				t.Fatalf("borrow comparisons = %d, want <= %d", st.borrowChecks, maxSteps)
			}
		})
	}
}

// manyMutArgsSrc passes n slices of one arena as mut arguments of one call,
// in the order of their allocation or in reverse, then prints the first
// element of the first slice.
func manyMutArgsSrc(n int, reverse bool) string {
	var b strings.Builder
	b.WriteString("fn take(\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "    s%d: mut []i64,\n", i)
	}
	b.WriteString(") {\n    s0[0] += 1\n}\n\nfn main() {\n")
	fmt.Fprintf(&b, "    arena a(%d) {\n", n*8)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "        var s%d: []i64 = alloc_zeroed(mut a, 1)\n", i)
	}
	b.WriteString("        take(\n")
	for i := 0; i < n; i++ {
		j := i
		if reverse {
			j = n - 1 - i
		}
		fmt.Fprintf(&b, "            mut s%d,\n", j)
	}
	b.WriteString("        )\n        print(s0[0])\n    }\n}\n")
	return b.String()
}

// An empty string has an identity like slices and lists (issue 231), so
// borrowing it twice in one call conflicts although it holds no bytes. Rule
// 8.7 rejects these programs (E5009); the interpreter's check.go does not.
func TestEmptyViewBorrowConflicts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "empty_str_mut_and_ref",
			src: `fn pair(s: mut str, t: ref str) {
    print(s.len + t.len)
}

fn main() {
    var s: str = ""
    pair(mut s, s)
}
`,
		},
		{
			name: "empty_str_ref_and_mut",
			src: `fn pair(t: ref str, s: mut str) {
    print(s.len + t.len)
}

fn main() {
    var s: str = ""
    pair(s, mut s)
}
`,
		},
		{
			name: "empty_str_mut_twice",
			src: `fn pair(s: mut str, t: mut str) {
    print(s.len + t.len)
}

fn main() {
    var s: str = ""
    pair(mut s, mut s)
}
`,
		},
		{
			name: "empty_slice_mut_and_ref",
			src: `fn pair(s: mut []i64, t: ref []i64) {
    print(s.len + t.len)
}

fn main() {
    arena a(16) {
        var s: []i64 = alloc_zeroed(mut a, 0)
        pair(mut s, s)
    }
}
`,
		},
		{
			name: "empty_list_mut_and_ref",
			src: `fn pair(s: mut List[i64], t: ref List[i64]) {
    print(s.len + t.len)
}

fn main() {
    arena a(16) {
        var xs: List[i64] = alloc_list(mut a, 0)
        pair(mut xs, xs)
    }
}
`,
		},
	}
	const wantMsg = "conflicting borrows in call to pair"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != wantMsg {
				t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, wantMsg)
			}
		})
	}
}
