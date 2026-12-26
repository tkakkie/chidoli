package interp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	predeclaredOnce  sync.Once
	predeclaredNames map[string]bool
	predeclaredErr   error
	// Absolute, since a test may change the directory first.
	predeclaredPath, predeclaredPathErr = filepath.Abs("../spec/v0.1.0/02-source-text-and-tokens.md")
)

// loadPredeclaredNames parses the predeclared names block from section 2.6 of
// the current specification (spec/v0.1.0/02-source-text-and-tokens.md).
func loadPredeclaredNames(t testing.TB) map[string]bool {
	t.Helper()
	predeclaredOnce.Do(func() {
		if predeclaredPathErr != nil {
			predeclaredErr = predeclaredPathErr
			return
		}
		raw, err := os.ReadFile(predeclaredPath)
		if err != nil {
			predeclaredErr = fmt.Errorf("reading spec 2.6: %w", err)
			return
		}
		_, rest, ok := strings.Cut(string(raw), "**2.6**")
		if !ok {
			predeclaredErr = fmt.Errorf("section 2.6 not found in spec/v0.1.0/02-source-text-and-tokens.md")
			return
		}
		_, rest, ok = strings.Cut(rest, "```text\n")
		if !ok {
			predeclaredErr = fmt.Errorf("text block for section 2.6 not found")
			return
		}
		block, _, ok := strings.Cut(rest, "\n```")
		if !ok {
			predeclaredErr = fmt.Errorf("closing fence for section 2.6 not found")
			return
		}
		names := make(map[string]bool)
		for _, word := range strings.Fields(block) {
			names[word] = true
		}
		if len(names) == 0 {
			predeclaredErr = fmt.Errorf("section 2.6 predeclared names list is empty")
			return
		}
		predeclaredNames = names
	})
	if predeclaredErr != nil {
		t.Fatal(predeclaredErr)
	}
	return predeclaredNames
}

// checkNoPredeclaredDecls fails t if prog declares any predeclared name (2.6).
func checkNoPredeclaredDecls(t testing.TB, prog *Program) {
	t.Helper()
	names := loadPredeclaredNames(t)
	check := func(name string) {
		if name != "" && names[name] {
			t.Fatalf("declaration uses predeclared name %q (2.6)", name)
		}
	}
	checkAll := func(names []string) {
		for _, name := range names {
			check(name)
		}
	}
	var walkBlock func(b *Block)
	walkBlock = func(b *Block) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			switch st := s.(type) {
			case *LetDecl:
				check(st.Name)
			case *ForRangeStmt:
				check(st.VarName)
				walkBlock(st.Body)
			case *ForCondStmt:
				walkBlock(st.Body)
			case *ArenaStmt:
				check(st.Name)
				walkBlock(st.Body)
			case *IfStmt:
				walkBlock(st.Then)
				switch el := st.Else.(type) {
				case nil:
				case *Block:
					walkBlock(el)
				case *IfStmt:
					walkBlock(&Block{Stmts: []Stmt{el}})
				default:
					t.Fatalf("unexpected else statement kind %T in checkNoPredeclaredDecls", el)
				}
			case *MatchStmt:
				for _, arm := range st.Arms {
					check(arm.Binding)
					walkBlock(arm.Body)
				}
			case *Block:
				walkBlock(st)
			case *AssignStmt, *CallStmt, *BreakStmt, *ContinueStmt, *ReturnStmt, *DeferStmt:
			default:
				t.Fatalf("unexpected statement kind %T in checkNoPredeclaredDecls", st)
			}
		}
	}
	for _, s := range prog.Structs {
		checkAll(s.TypeParams)
		check(s.Name)
	}
	for _, u := range prog.Unions {
		checkAll(u.TypeParams)
		check(u.Name)
	}
	for _, d := range prog.Distincts {
		check(d.Name)
	}
	for _, i := range prog.Imports {
		check(i.Name)
	}
	for _, r := range prog.Resources {
		check(r.Name)
	}
	for _, g := range prog.Globals {
		check(g.Name)
	}
	for _, x := range prog.Externs {
		check(x.Name)
		for _, p := range x.Params {
			check(p.Name)
		}
	}
	for _, f := range prog.Funcs {
		checkAll(f.TypeParams)
		check(f.Name)
		for _, p := range f.Params {
			check(p.Name)
		}
		walkBlock(f.Body)
	}
}

func mustCheckAllowShadow(t testing.TB, src string) *CheckedProgram {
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

func mustCheck(t testing.TB, src string) *CheckedProgram {
	t.Helper()
	cp := mustCheckAllowShadow(t, src)
	checkNoPredeclaredDecls(t, cp.Program)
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
		// x and y share main's scalar block at disjoint offsets, so each
		// borrow checks one tree node (linear in recursion depth, ~4e5, far
		// below quadratic ~2e10).
		const maxChecks = 1_000_000
		if checks > maxChecks {
			t.Fatalf("borrow comparisons = %d, want <= %d", checks, maxChecks)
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
		// the tree about 260,000. Each of the depth mut borrows is compared
		// with at least one pending span, so fewer means they were not counted.
		const maxChecks = 3_000_000
		if checks < depth || checks > maxChecks {
			t.Fatalf("borrow comparisons = %d, want %d to %d", checks, depth, maxChecks)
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

// Conflicting borrows in one call (issue 231). An empty string has an
// identity like slices and lists, so borrowing it twice conflicts although it
// holds no bytes; a long ref span below shorter ones in the tree is still
// found. Rule 8.7 rejects these programs (E5009); the interpreter's check.go
// does not.
func TestBorrowConflictsInCall(t *testing.T) {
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
			// Rule 8.7 rejects it (mut big[3] overlaps big). The pending ref
			// spans are bytes 8 to 16 (big[1]) and, before them in the tree,
			// 0 to 32 (big): only the largest end of the left subtree shows
			// that bytes 24 to 32 (big[3]) are borrowed.
			name: "long_ref_span_in_left_subtree",
			src: `fn pair(x: ref i64, all: ref []i64, last: mut i64) {
    last += x + all[0]
}

fn main() {
    arena a(32) {
        var big: []i64 = alloc_zeroed(mut a, 4)
        pair(big[1], big, mut big[3])
    }
}
`,
		},
		{
			// The same deeper: big (bytes 0 to 64) is in the left subtree of
			// a left child, below the shorter spans of big[1] to big[6].
			name: "long_ref_span_deep_in_left_subtree",
			src: `fn pair(x1: ref i64, x2: ref i64, x3: ref i64, x4: ref i64, x5: ref i64, x6: ref i64, all: ref []i64, last: mut i64) {
    last += x1 + x2 + x3 + x4 + x5 + x6 + all[0]
}

fn main() {
    arena a(64) {
        var big: []i64 = alloc_zeroed(mut a, 8)
        pair(big[1], big[2], big[3], big[4], big[5], big[6], big, mut big[7])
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

func TestSpanTree(t *testing.T) {
	t.Parallel()

	t.Run("overlap_seen_only_in_left_subtree", func(t *testing.T) {
		t.Parallel()
		var steps, checks uint64
		root := spanInsert(nil, 8, 16, &steps)
		root = spanInsert(root, 0, 32, &steps)
		if root.start != 8 || root.left == nil || root.left.start != 0 {
			t.Fatalf("want root [8,16) with left child [0,32)")
		}
		if !spanOverlaps(root, 24, 28, &checks) {
			t.Fatalf("[24,28) does not overlap, want the overlap with [0,32)")
		}
		if spanOverlaps(root, 32, 40, &checks) {
			t.Fatalf("[32,40) overlaps, want none")
		}
	})

	t.Run("overlap_seen_only_in_left_subtree_of_left_child", func(t *testing.T) {
		t.Parallel()
		// Ascending, the seven spans make the tree [24,28) over [8,12) and
		// [40,44), with [0,100) to the left of [8,12): the largest end of
		// [8,12)'s subtree must include that of its own left child.
		var steps, checks uint64
		var root *spanNode
		root = spanInsert(root, 0, 100, &steps)
		for at := int64(8); at <= 48; at += 8 {
			root = spanInsert(root, at, at+4, &steps)
		}
		if root.start != 24 || root.left.start != 8 || root.left.left.start != 0 {
			t.Fatalf("want root [24,28), left [8,12), its left [0,100)")
		}
		if !spanOverlaps(root, 60, 64, &checks) {
			t.Fatalf("[60,64) does not overlap, want the overlap with [0,100)")
		}
		if spanOverlaps(root, 100, 104, &checks) {
			t.Fatalf("[100,104) overlaps, want none")
		}
	})

	t.Run("height_stays_logarithmic", func(t *testing.T) {
		t.Parallel()
		// An AVL tree of n nodes is at most 1.44 log2(n+2) high: 25 for
		// 100,000. A tree that degrades to a chain is 100,000 high.
		const n = 100_000
		const maxHeight = 25
		orders := map[string]func(i int64) int64{
			"ascending":   func(i int64) int64 { return i },
			"descending":  func(i int64) int64 { return n - 1 - i },
			"alternating": func(i int64) int64 { return select64(i%2 == 0, i/2, n-1-i/2) },
		}
		for name, at := range orders {
			var steps uint64
			var root *spanNode
			for i := int64(0); i < n; i++ {
				root = spanInsert(root, at(i)*8, at(i)*8+8, &steps)
			}
			if h := spanHeight(root); h > maxHeight {
				t.Fatalf("%s: height %d after adding %d spans, want <= %d", name, h, n, maxHeight)
			}
			for i := int64(0); i < n; i += 2 {
				root = spanRemove(root, at(i)*8, at(i)*8+8, &steps)
			}
			if h := spanHeight(root); h > maxHeight {
				t.Fatalf("%s: height %d after removing half, want <= %d", name, h, maxHeight)
			}
			if steps > 2*n*maxHeight {
				t.Fatalf("%s: %d steps, want <= %d", name, steps, 2*n*maxHeight)
			}
		}
	})
}

func select64(c bool, a, b int64) int64 {
	if c {
		return a
	}
	return b
}

// The same ref span held twice stays pending until both borrows end (8.7:
// several ref arguments may name the same place).
func TestDuplicateRefSpan(t *testing.T) {
	t.Parallel()
	ev := &evaluator{}
	mem := &memObj{}
	ref := borrowRec{mem: mem, start: 0, end: 8}
	mut := borrowRec{isMut: true, mem: mem, start: 4, end: 12}
	ev.pushPendingBorrow(ref, "f")
	ev.pushPendingBorrow(ref, "f")
	ev.popBorrows(1)
	var checks uint64
	if !ev.refBorrows.conflicts(mut, &checks) {
		t.Fatalf("one of two equal ref spans ended: the mut borrow does not conflict, want a conflict")
	}
	ev.popBorrows(1)
	if ev.refBorrows.conflicts(mut, &checks) {
		t.Fatalf("both equal ref spans ended: the mut borrow conflicts, want none")
	}
	if len(ev.refBorrows.spans) != 0 {
		t.Fatalf("%d memories still hold spans, want 0", len(ev.refBorrows.spans))
	}
}

// TestPoolStructRowBorrowConflicts checks that borrowing a whole pool struct
// conflicts with borrowing a row (or a field or slice of rows) of any of its
// pools when either borrow is mut, while disjoint and shared-ref borrows stay
// allowed (5.17, 8.7, 20.1).
func TestPoolStructRowBorrowConflicts(t *testing.T) {
	t.Parallel()

	conflicts := []struct {
		name string
		src  string
	}{
		{
			name: "mut_struct_then_ref_row",
			src: `struct World {
    p: Pool[i64]
}

fn show(w: mut World, h: Handle[i64], x: ref i64) {
    let old = remove(mut w.p, h)
    print(w.p.rows.len)
    print(x)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 42)
        show(mut w, h, w.p.rows[0])
    }
}
`,
		},
		{
			name: "ref_row_then_mut_struct",
			src: `struct World {
    p: Pool[i64]
}

fn show(x: ref i64, h: Handle[i64], w: mut World) {
    let old = remove(mut w.p, h)
    print(w.p.rows.len)
    print(x)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 42)
        show(w.p.rows[0], h, mut w)
    }
}
`,
		},
		{
			name: "mut_struct_then_ref_row_field",
			src: `struct Body {
    life: i64
    mass: i64
}

struct World {
    p: Pool[Body]
}

fn show(w: mut World, x: ref i64) {
    print(x)
}

fn main() {
    arena a(64) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, Body{life: 10, mass: 20})
        show(mut w, w.p.rows[0].mass)
    }
}
`,
		},
		{
			name: "ref_row_field_then_mut_struct",
			src: `struct Body {
    life: i64
    mass: i64
}

struct World {
    p: Pool[Body]
}

fn show(x: ref i64, w: mut World) {
    print(x)
}

fn main() {
    arena a(64) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, Body{life: 10, mass: 20})
        show(w.p.rows[0].mass, mut w)
    }
}
`,
		},
		{
			name: "mut_struct_then_ref_rows_slice",
			src: `struct World {
    p: Pool[i64]
}

fn show(w: mut World, xs: ref []i64) {
    print(xs.len)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 42)
        show(mut w, w.p.rows)
    }
}
`,
		},
		{
			name: "ref_rows_slice_then_mut_struct",
			src: `struct World {
    p: Pool[i64]
}

fn show(xs: ref []i64, w: mut World) {
    print(xs.len)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 42)
        show(w.p.rows, mut w)
    }
}
`,
		},
		{
			name: "ref_struct_then_mut_row",
			src: `struct World {
    p: Pool[i64]
}

fn show(w: ref World, x: mut i64) {
    x = 99
    print(w.p.rows[0])
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 42)
        show(w, mut w.p.rows[0])
    }
}
`,
		},
		{
			name: "mut_row_then_ref_struct",
			src: `struct World {
    p: Pool[i64]
}

fn show(x: mut i64, w: ref World) {
    x = 99
    print(w.p.rows[0])
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 42)
        show(mut w.p.rows[0], w)
    }
}
`,
		},
		{
			name: "mut_struct_and_empty_pool",
			src: `struct World {
    p: Pool[i64]
}

fn show(w: mut World, p: ref Pool[i64]) {
    print(p.rows.len)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 0)}
        show(mut w, w.p)
    }
}
`,
		},
		{
			name: "empty_pool_then_mut_struct",
			src: `struct World {
    p: Pool[i64]
}

fn show(p: ref Pool[i64], w: mut World) {
    print(p.rows.len)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 0)}
        show(w.p, mut w)
    }
}
`,
		},
		{
			name: "mut_struct_then_ref_second_pool_row",
			src: `struct World {
    score: i64
    p: Pool[i64]
    q: Pool[i64]
}

fn show(w: mut World, x: ref i64) {
    print(x)
}

fn main() {
    arena a(64) {
        var w = World{
            score: 1,
            p: alloc_pool(mut a, 1),
            q: alloc_pool(mut a, 1),
        }
        let h1 = insert(mut w.p, 10)
        let h2 = insert(mut w.q, 20)
        show(mut w, w.q.rows[0])
    }
}
`,
		},
		{
			name: "mut_struct_then_ref_first_pool_row",
			src: `struct World {
    score: i64
    p: Pool[i64]
    q: Pool[i64]
}

fn show(w: mut World, x: ref i64) {
    print(x)
}

fn main() {
    arena a(64) {
        var w = World{
            score: 1,
            p: alloc_pool(mut a, 1),
            q: alloc_pool(mut a, 1),
        }
        let h1 = insert(mut w.p, 10)
        let h2 = insert(mut w.q, 20)
        show(mut w, w.p.rows[0])
    }
}
`,
		},
		{
			name: "ref_second_pool_row_then_mut_struct",
			src: `struct World {
    score: i64
    p: Pool[i64]
    q: Pool[i64]
}

fn show(x: ref i64, w: mut World) {
    print(x)
}

fn main() {
    arena a(64) {
        var w = World{
            score: 1,
            p: alloc_pool(mut a, 1),
            q: alloc_pool(mut a, 1),
        }
        let h1 = insert(mut w.p, 10)
        let h2 = insert(mut w.q, 20)
        show(w.q.rows[0], mut w)
    }
}
`,
		},
	}

	const wantConflict = "conflicting borrows in call to show"
	for _, tc := range conflicts {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != wantConflict {
				t.Fatalf("stop = %+v, want internal %q", stop, wantConflict)
			}
		})
	}

	allowed := []struct {
		name    string
		src     string
		wantOut string
	}{
		{
			name: "two_ref_borrows",
			src: `struct World {
    p: Pool[i64]
}

fn show(w: ref World, x: ref i64) {
    print(w.p.rows.len)
    print(x)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 42)
        show(w, w.p.rows[0])
    }
}
`,
			wantOut: "1\n42\n",
		},
		{
			name: "rows_of_another_pool_struct",
			src: `struct World {
    p: Pool[i64]
}

fn show(w: mut World, x: ref i64) {
    print(w.p.rows[0])
    print(x)
}

fn main() {
    arena a(64) {
        var w1 = World{p: alloc_pool(mut a, 1)}
        var w2 = World{p: alloc_pool(mut a, 1)}
        let h1 = insert(mut w1.p, 10)
        let h2 = insert(mut w2.p, 20)
        show(mut w1, w2.p.rows[0])
    }
}
`,
			wantOut: "10\n20\n",
		},
		{
			name: "two_different_pools_of_one_struct",
			src: `struct World {
    p1: Pool[i64]
    p2: Pool[i64]
}

fn show(a: mut Pool[i64], b: ref i64) {
    print(a.rows[0])
    print(b)
}

fn main() {
    arena a(64) {
        var w = World{
            p1: alloc_pool(mut a, 1),
            p2: alloc_pool(mut a, 1),
        }
        let h1 = insert(mut w.p1, 11)
        let h2 = insert(mut w.p2, 22)
        show(mut w.p1, w.p2.rows[0])
    }
}
`,
			wantOut: "11\n22\n",
		},
		{
			name: "pool_and_ordinary_field_of_one_struct",
			src: `struct World {
    p: Pool[i64]
    score: i64
}

fn show(p: mut Pool[i64], score: mut i64) {
    score += p.rows[0]
    print(score)
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1), score: 5}
        let h = insert(mut w.p, 7)
        show(mut w.p, mut w.score)
    }
}
`,
			wantOut: "12\n",
		},
		{
			name: "row_mut_after_ref_struct_call",
			src: `struct World {
    p: Pool[i64]
}

fn look(w: ref World) -> i64 {
    return w.p.rows[0]
}

fn bump(x: mut i64) {
    x += 1
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 41)
        print(look(w))
        bump(mut w.p.rows[0])
        print(w.p.rows[0])
    }
}
`,
			wantOut: "41\n42\n",
		},
		{
			name: "row_mut_after_two_ref_struct_args",
			src: `struct World {
    p: Pool[i64]
}

fn inspect(w1: ref World, w2: ref World) {
    print(w1.p.rows[0] + w2.p.rows[0])
}

fn bump(x: mut i64) {
    x += 1
}

fn main() {
    arena a(24) {
        var w = World{p: alloc_pool(mut a, 1)}
        let h = insert(mut w.p, 10)
        inspect(w, w)
        bump(mut w.p.rows[0])
        print(w.p.rows[0])
    }
}
`,
			wantOut: "20\n11\n",
		},
	}

	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if stop != nil || out != tc.wantOut {
				t.Fatalf("out = %q, stop = %+v; want %q, nil", out, stop, tc.wantOut)
			}
		})
	}
}
