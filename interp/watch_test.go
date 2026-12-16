package interp

import (
	"bytes"
	"strings"
	"testing"
)

func runCollect(t *testing.T, src string) (string, *StopError, uint64) {
	t.Helper()
	cp := mustCheck(t, src)
	var out bytes.Buffer
	stop, checks := runWithStats(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		},
	})
	return out.String(), stop, checks
}

func TestUninitWatch(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name string
		src  string
	}{
		{
			name: "var_scalar_print",
			src: `fn main() {
    var x: i64
    print(x)
}
`,
		},
		{
			name: "let_scalar_print",
			src: `fn main() {
    let x: i64
    print(x)
}
`,
		},
		{
			name: "var_scalar_compound_assign",
			src: `fn main() {
    var x: i64
    x += 1
}
`,
		},
		{
			name: "unassigned_struct_field_read",
			src: `struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    p.x = 1.0
    print(p.y)
}
`,
		},
		{
			name: "partially_assigned_struct_whole_read",
			src: `struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    p.x = 1.0
    let q = p
    print(q.x)
}
`,
		},
		{
			name: "unassigned_struct_field_compound_assign",
			src: `struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    p.x = 1.0
    p.y += 2.0
}
`,
		},
		{
			name: "unassigned_array_elem_read",
			src: `fn main() {
    var a: [4]i32
    a[0] = 10
    print(a[1])
}
`,
		},
		{
			name: "partially_assigned_array_copy",
			src: `fn main() {
    var a: [4]i32
    a[0] = 10
    let b = copy(a)
    print(b[0])
}
`,
		},
		{
			name: "unassigned_array_elem_compound_assign",
			src: `fn main() {
    var a: [4]i32
    a[0] += 1
}
`,
		},
		{
			name: "pass_uninit_scalar_as_ref",
			src: `fn read_ref(x: ref i64) -> i64 {
    return x
}

fn main() {
    var x: i64
    print(read_ref(x))
}
`,
		},
		{
			name: "pass_uninit_scalar_as_mut",
			src: `fn set_mut(x: mut i64) {
    x = 5
}

fn main() {
    var x: i64
    set_mut(mut x)
}
`,
		},
		{
			name: "pass_uninit_array_as_ref_slice",
			src: `fn first(xs: ref []i32) -> i64 {
    return xs.len
}

fn main() {
    var a: [4]i32
    print(first(a))
}
`,
		},
		{
			name: "pass_uninit_array_as_mut_slice",
			src: `fn touch(xs: mut []i32) {
    xs[0] = 1
}

fn main() {
    var a: [4]i32
    touch(mut a)
}
`,
		},
		{
			name: "pass_uninit_zero_len_array_as_ref_slice",
			src: `fn count(xs: ref []i32) -> i64 {
    return xs.len
}

fn main() {
    var a: [0]i32
    print(count(a))
}
`,
		},
		{
			name: "pass_partially_init_struct_as_ref",
			src: `struct Point {
    x: f32
    y: f32
}

fn get_x(p: ref Point) -> f32 {
    return p.x
}

fn main() {
    var p: Point
    p.x = 1.0
    print(get_x(p))
}
`,
		},
		{
			name: "pass_partially_init_struct_as_mut",
			src: `struct Point {
    x: f32
    y: f32
}

fn zero_x(p: mut Point) {
    p.x = 0.0
}

fn main() {
    var p: Point
    p.x = 1.0
    zero_x(mut p)
}
`,
		},
		{
			name: "pass_uninit_field_as_ref",
			src: `struct Point {
    x: f32
    y: f32
}

fn id(v: ref f32) -> f32 {
    return v
}

fn main() {
    var p: Point
    p.x = 1.0
    print(id(p.y))
}
`,
		},
		{
			name: "pass_uninit_field_as_mut",
			src: `struct Point {
    x: f32
    y: f32
}

fn set(v: mut f32) {
    v = 2.0
}

fn main() {
    var p: Point
    p.x = 1.0
    set(mut p.y)
}
`,
		},
		{
			name: "shared_through_mut_borrow_other_field_still_uninit",
			src: `struct Point {
    x: f32
    y: f32
}

fn bump(v: mut f32) {
    v += 1.0
}

fn main() {
    var p: Point
    p.x = 1.0
    bump(mut p.x)
    print(p.y)
}
`,
		},
		{
			name: "loop_local_restarts_uninit_each_iteration",
			src: `fn main() {
    for i in 0..2 {
        var x: i64
        if i == 0 {
            x = 1
        }
        print(x)
    }
}
`,
		},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal {
				t.Fatalf("got stop=%+v, want IsInternal=true", stop)
			}
		})
	}

	accepted := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "array_len_of_uninit_allowed_6_11",
			src: `fn main() {
    var a: [4]i32
    print(a.len)
}
`,
			want: "4\n",
		},
		{
			name: "nested_array_and_struct_field_len_of_uninit_allowed_6_11",
			src: `struct Bag {
    items: [5]i32
}

fn main() {
    var grid: [2][3]i32
    var b: Bag
    print(grid[0].len)
    print(b.items.len)
}
`,
			want: "3\n5\n",
		},
		{
			name: "let_assigned_before_read",
			src: `fn main() {
    let x: i64
    x = 7
    print(x)
}
`,
			want: "7\n",
		},
		{
			name: "whole_struct_then_field_compound_assign_and_borrow",
			src: `struct Point {
    x: f32
    y: f32
}

fn bump(v: mut f32) {
    v += 2.0
}

fn main() {
    var p: Point
    p = Point{x: 1.0, y: 3.0}
    p.x += 4.0
    bump(mut p.y)
    print(p.x)
    print(p.y)
}
`,
			want: "5\n5\n",
		},
		{
			name: "zero_len_array_assigned_then_borrowed",
			src: `fn count(xs: ref []i32) -> i64 {
    return xs.len
}

fn main() {
    var a: [0]i32
    a = []
    print(count(a))
}
`,
			want: "0\n",
		},
		{
			name: "large_array_fully_written_fast_path",
			src: `fn main() {
    var a: [65536]i32
    a = zeroed()
    a[65535] = 42
    print(a[0])
    print(a[65535])
}
`,
			want: "0\n42\n",
		},
		{
			name: "arena_alloc_zeroed_filled_and_list",
			src: `fn main() {
    arena a(128) {
        let s: []i32 = alloc_zeroed(mut a, 2)
        let f: []i32 = alloc_filled(mut a, 2, 9)
        var l: List[i32] = alloc_list(mut a, 2)
        append(mut l, 5)
        print(s[0] + f[1] + l[0])
    }
}
`,
			want: "14\n",
		},
	}

	for _, tc := range accepted {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != tc.want {
				t.Fatalf("got %q, want %q", out, tc.want)
			}
		})
	}
}

func TestListTargetShortenedWatch(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name string
		src  string
	}{
		{
			name: "assign_elem_rhs_clears_list",
			src: `fn reset(l: mut List[i64]) -> i64 {
    clear(mut l)
    return 42
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        xs[0] = reset(mut xs)
    }
}
`,
		},
		{
			name: "compound_assign_elem_rhs_clears_list",
			src: `fn reset(l: mut List[i64]) -> i64 {
    clear(mut l)
    return 42
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        xs[0] += reset(mut xs)
    }
}
`,
		},
		{
			name: "assign_elem_rhs_shortens_list",
			src: `fn shorten(l: mut List[i64]) -> i64 {
    clear(mut l)
    append(mut l, 99)
    return 42
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        append(mut xs, 2)
        xs[1] = shorten(mut xs)
    }
}
`,
		},
		{
			name: "assign_struct_field_of_list_elem_rhs_clears_list",
			src: `struct Point {
    x: i64
    y: i64
}

fn reset(l: mut List[Point]) -> i64 {
    clear(mut l)
    return 7
}

fn main() {
    arena a(128) {
        var xs: List[Point] = alloc_list(mut a, 4)
        append(mut xs, Point{x: 1, y: 2})
        xs[0].x = reset(mut xs)
    }
}
`,
		},
		{
			name: "assign_array_elem_of_list_elem_rhs_clears_list",
			src: `fn reset(l: mut List[[2]i64]) -> i64 {
    clear(mut l)
    return 7
}

fn main() {
    arena a(128) {
        var xs: List[[2]i64] = alloc_list(mut a, 4)
        append(mut xs, [1, 2])
        xs[0][1] = reset(mut xs)
    }
}
`,
		},
		{
			name: "nested_index_clears_list",
			src: `fn reset(l: mut List[[2]i64]) -> i64 {
    clear(mut l)
    return 0
}

fn main() {
    arena a(128) {
        var xs: List[[2]i64] = alloc_list(mut a, 4)
        append(mut xs, [1, 2])
        xs[0][reset(mut xs)] = 5
    }
}
`,
		},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal {
				t.Fatalf("got stop=%+v, want IsInternal=true", stop)
			}
		})
	}

	accepted := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "rhs_clears_different_list",
			src: `fn reset(l: mut List[i64]) -> i64 {
    clear(mut l)
    return 42
}

fn main() {
    arena a(128) {
        var xs: List[i64] = alloc_list(mut a, 4)
        var ys: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        append(mut ys, 2)
        xs[0] = reset(mut ys)
        print(xs[0])
        print(ys.len)
    }
}
`,
			want: "42\n0\n",
		},
		{
			name: "normal_list_element_assign_and_compound",
			src: `struct Point {
    x: i64
    y: i64
}

fn main() {
    arena a(128) {
        var xs: List[Point] = alloc_list(mut a, 4)
        append(mut xs, Point{x: 1, y: 2})
        xs[0].x = 10
        xs[0].y += 5
        print(xs[0].x)
        print(xs[0].y)
    }
}
`,
			want: "10\n7\n",
		},
	}

	for _, tc := range accepted {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != tc.want {
				t.Fatalf("got %q, want %q", out, tc.want)
			}
		})
	}
}

func TestPendingMutPlainReadWatch(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name string
		src  string
	}{
		{
			name: "plain_scalar_read",
			src: `fn add(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var x = 1
    add(mut x, x)
}
`,
		},
		{
			name: "plain_scalar_read_in_expr",
			src: `fn add(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var x = 1
    add(mut x, x + 2)
}
`,
		},
		{
			name: "plain_scalar_read_in_nested_call_arg",
			src: `fn id(v: i64) -> i64 {
    return v
}

fn add(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var x = 1
    add(mut x, id(x))
}
`,
		},
		{
			name: "same_struct_field_read",
			src: `struct Pair {
    x: i64
    y: i64
}

fn add(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var p = Pair{x: 1, y: 2}
    add(mut p.x, p.x)
}
`,
		},
		{
			name: "whole_struct_mut_field_read",
			src: `struct Pair {
    x: i64
    y: i64
}

fn add(p: mut Pair, b: i64) {
    p.x += b
}

fn main() {
    var p = Pair{x: 1, y: 2}
    add(mut p, p.x)
}
`,
		},
		{
			name: "field_mut_whole_struct_read",
			src: `struct Pair {
    x: i64
    y: i64
}

fn add(a: mut i64, p: Pair) {
    a += p.x
}

fn main() {
    var p = Pair{x: 1, y: 2}
    add(mut p.x, p)
}
`,
		},
		{
			name: "same_array_element_read",
			src: `fn add(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var a: [2]i64 = [1, 2]
    add(mut a[0], a[0])
}
`,
		},
		{
			name: "whole_array_mut_element_read",
			src: `fn add(a: mut []i64, b: i64) {
    a[0] += b
}

fn main() {
    var a: [2]i64 = [1, 2]
    add(mut a, a[0])
}
`,
		},
		{
			name: "whole_array_mut_copy_read",
			src: `fn add(a: mut [2]i64, b: [2]i64) {
    a[0] += b[0]
}

fn main() {
    var a: [2]i64 = [1, 2]
    add(mut a, copy(a))
}
`,
		},
		{
			name: "element_mut_copy_read",
			src: `fn add(a: mut i64, b: [2]i64) {
    a += b[0]
}

fn main() {
    var a: [2]i64 = [1, 2]
    add(mut a[0], copy(a))
}
`,
		},
		{
			name: "whole_array_mut_len_read",
			src: `fn add(a: mut []i64, n: i64) {
    a[0] += n
}

fn main() {
    var a: [2]i64 = [1, 2]
    add(mut a, a.len)
}
`,
		},
		{
			name: "list_mut_element_read",
			src: `fn add(l: mut List[i64], v: i64) {
    l[0] += v
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        add(mut xs, xs[0])
    }
}
`,
		},
		{
			name: "list_mut_len_read",
			src: `fn add(l: mut List[i64], n: i64) {
    l[0] += n
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        add(mut xs, xs.len)
    }
}
`,
		},
		{
			name: "append_mut_list_reads_own_element",
			src: `fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        append(mut xs, xs[0])
    }
}
`,
		},
		{
			name: "slice_mut_element_read",
			src: `fn add(s: mut []i64, v: i64) {
    s[0] += v
}

fn main() {
    arena a(64) {
        var s: []i64 = alloc_filled(mut a, 2, 5)
        add(mut s, s[0])
    }
}
`,
		},
		{
			name: "slice_mut_len_read",
			src: `fn add(s: mut []i64, n: i64) {
    s[0] += n
}

fn main() {
    arena a(64) {
        var s: []i64 = alloc_filled(mut a, 2, 5)
        add(mut s, s.len)
    }
}
`,
		},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal {
				t.Fatalf("got stop=%+v, want IsInternal=true", stop)
			}
		})
	}

	accepted := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "disjoint_struct_fields",
			src: `struct Pair {
    x: i64
    y: i64
}

fn add(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var p = Pair{x: 1, y: 2}
    add(mut p.x, p.y)
    print(p.x)
}
`,
			want: "3\n",
		},
		{
			name: "disjoint_struct_field_copy_and_len",
			src: `struct Bag {
    sum: i64
    items: [2]i64
}

fn apply(s: mut i64, a: [2]i64, n: i64) {
    s += a[0] + a[1] + n
}

fn main() {
    var b = Bag{sum: 10, items: [3, 4]}
    apply(mut b.sum, copy(b.items), b.items.len)
    print(b.sum)
}
`,
			want: "19\n",
		},
		{
			name: "disjoint_nested_mut_call",
			src: `struct Pair {
    x: i64
    y: i64
}

fn bump(v: mut i64) -> i64 {
    v += 5
    return v
}

fn add(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var p = Pair{x: 1, y: 2}
    add(mut p.x, bump(mut p.y))
    print(p.x)
    print(p.y)
}
`,
			want: "8\n7\n",
		},
		{
			name: "finished_nested_call_pops_borrow",
			src: `fn bump(v: mut i64) -> i64 {
    v += 1
    return v
}

fn sum(a: i64, b: i64) -> i64 {
    return a + b
}

fn main() {
    var x = 10
    print(sum(bump(mut x), x))
}
`,
			want: "22\n",
		},
	}

	for _, tc := range accepted {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != tc.want {
				t.Fatalf("got %q, want %q", out, tc.want)
			}
		})
	}

	t.Run("zero_borrow_checks_when_nothing_pending", func(t *testing.T) {
		t.Parallel()
		src := `fn main() {
    var a: [4]i64 = [1, 2, 3, 4]
    var sum: i64 = 0
    for i in 0..1000 {
        sum += a[i % 4]
    }
    print(sum)
}
`
		out, stop, checks := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out != "2500\n" {
			t.Fatalf("got %q, want \"2500\\n\"", out)
		}
		if checks != 0 {
			t.Fatalf("borrowChecks = %d, want 0 when no borrows are pending", checks)
		}
	})
}

func TestLongChainsLinearVisits(t *testing.T) {
	t.Parallel()

	t.Run("x_plus_100k_ones", func(t *testing.T) {
		t.Parallel()
		const terms = 100_000
		var b strings.Builder
		b.Grow(terms*4 + 128)
		b.WriteString("fn main() {\n    let x: i64 = 0\n    let y = x")
		for i := 0; i < terms; i++ {
			b.WriteString(" + 1")
		}
		b.WriteString("\n    print(y)\n}\n")

		toks, err := Lex([]byte(b.String()))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		cp, stats, err := checkWithStats(prog)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		// Quadratic traversal would do ~1e10 visits; memoized is <= 6*terms.
		const maxVisits = 10 * terms
		if stats.litVisits > maxVisits {
			t.Fatalf("litVisits = %d, want <= %d", stats.litVisits, maxVisits)
		}
		var out bytes.Buffer
		stop := Run(cp, RunOptions{
			VirtualClock: true,
			WriteLine: func(line []byte) error {
				out.Write(line)
				return nil
			},
		})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out.String() != "100000\n" {
			t.Fatalf("got %q, want \"100000\\n\"", out.String())
		}
	})

	t.Run("long_place_and_non_place_chains", func(t *testing.T) {
		t.Parallel()
		const depth = 5000
		// Build a directly constructed AST with a deep chain of [1]i8 indexing
		// on both a place (`a[0][0]...`) and a non-place (`make_a()[0][0]...`),
		// plus nested parentheses.
		var arrType TypeExpr = &NamedTypeExpr{Name: "i8"}
		for i := 0; i < depth; i++ {
			arrType = &ArrayTypeExpr{Len: &IntLitExpr{Text: "1"}, Elem: arrType}
		}
		var placeExpr Expr = &IdentExpr{Name: "a"}
		var nonPlaceExpr Expr = &CallExpr{Name: "make_a"}
		for i := 0; i < depth; i++ {
			placeExpr = &IndexExpr{Base: placeExpr, Index: &IntLitExpr{Text: "0"}}
			nonPlaceExpr = &IndexExpr{Base: nonPlaceExpr, Index: &IntLitExpr{Text: "0"}}
		}
		prog := &Program{
			Funcs: []*FnDecl{
				{
					Name:    "make_a",
					RetType: arrType,
					Body: &Block{
						Stmts: []Stmt{
							&ReturnStmt{Value: &CallExpr{Name: "zeroed"}},
						},
					},
				},
				{
					Name: "main",
					Body: &Block{
						Stmts: []Stmt{
							&LetDecl{Name: "a", Type: arrType, Init: &CallExpr{Name: "zeroed"}},
							&CallStmt{Call: &CallExpr{Name: "print", Args: []Expr{placeExpr}}},
							&CallStmt{Call: &CallExpr{Name: "print", Args: []Expr{nonPlaceExpr}}},
						},
					},
				},
			},
		}
		cp, stats, err := checkWithStats(prog)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		// Quadratic traversal would do ~5e7 visits; memoized is O(depth).
		const maxPlaceVisits = 20 * depth
		if stats.placeVisits > maxPlaceVisits {
			t.Fatalf("placeVisits = %d, want <= %d", stats.placeVisits, maxPlaceVisits)
		}
		var out bytes.Buffer
		stop := Run(cp, RunOptions{
			VirtualClock: true,
			WriteLine: func(line []byte) error {
				out.Write(line)
				return nil
			},
		})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out.String() != "0\n0\n" {
			t.Fatalf("got %q, want \"0\\n0\\n\"", out.String())
		}
	})
}
