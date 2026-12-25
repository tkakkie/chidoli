package interp

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func runCheckedCollect(cp *CheckedProgram) (string, *StopError, uint64) {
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

func runCollect(t *testing.T, src string) (string, *StopError, uint64) {
	t.Helper()
	return runCheckedCollect(mustCheck(t, src))
}

func TestUninitWatch(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "var_scalar_print",
			src: `fn main() {
    var x: i64
    print(x)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "let_scalar_print",
			src: `fn main() {
    let x: i64
    print(x)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "var_scalar_compound_assign",
			src: `fn main() {
    var x: i64
    x += 1
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "partial_init_struct_all_fields",
			src: `struct P {
    x: i64
    y: i64
}

fn main() {
    var p: P
    p.x = 1
    p.y = 2
    print(p.x + p.y)
}
`,
			wantMsg: "partial initialization of uninitialized variable",
		},
		{
			name: "partial_init_array_elem",
			src: `fn main() {
    var a: [4]i32
    a[0] = 10
}
`,
			wantMsg: "partial initialization of uninitialized variable",
		},
		{
			name: "partial_init_single_elem_array",
			src: `fn main() {
    var a: [1]i64
    a[0] = 10
}
`,
			wantMsg: "partial initialization of uninitialized variable",
		},
		{
			name: "partial_init_single_field_struct",
			src: `struct Box {
    x: i64
}

fn main() {
    var b: Box
    b.x = 10
}
`,
			wantMsg: "partial initialization of uninitialized variable",
		},
		{
			name: "uninit_struct_field_read",
			src: `struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    print(p.y)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "uninit_struct_whole_read",
			src: `struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    let q = p
    print(q.x)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "uninit_struct_field_compound_assign",
			src: `struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    p.y += 2.0
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "uninit_array_elem_read",
			src: `fn main() {
    var a: [4]i32
    print(a[1])
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "uninit_array_copy",
			src: `fn main() {
    var a: [4]i32
    let b = copy(a)
    print(b[0])
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "uninit_array_elem_compound_assign",
			src: `fn main() {
    var a: [4]i32
    a[0] += 1
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "pass_uninit_scalar_as_ref",
			src: `fn ignore_ref(x: ref i64) -> i64 {
    return 1
}

fn main() {
    var x: i64
    print(ignore_ref(x))
}
`,
			wantMsg: "read of uninitialized memory",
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
			wantMsg: "read of uninitialized memory",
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
			wantMsg: "read of uninitialized memory",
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
			wantMsg: "read of uninitialized memory",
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
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "pass_uninit_struct_as_ref",
			src: `struct Point {
    x: f32
    y: f32
}

fn ignore_ref(p: ref Point) -> f32 {
    return 1.0
}

fn main() {
    var p: Point
    print(ignore_ref(p))
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "pass_uninit_struct_as_mut",
			src: `struct Point {
    x: f32
    y: f32
}

fn zero_x(p: mut Point) {
    p.x = 0.0
}

fn main() {
    var p: Point
    zero_x(mut p)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "pass_uninit_field_as_ref",
			src: `struct Point {
    x: f32
    y: f32
}

fn ignore_ref(v: ref f32) -> f32 {
    return 1.0
}

fn main() {
    var p: Point
    print(ignore_ref(p.y))
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "pass_uninit_field_as_mut",
			src: `struct Point {
    x: f32
    y: f32
}

fn write_val(v: mut f32) {
    v = 2.0
}

fn main() {
    var p: Point
    write_val(mut p.y)
}
`,
			wantMsg: "read of uninitialized memory",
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
			wantMsg: "read of uninitialized memory",
		},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != tc.wantMsg {
				t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, tc.wantMsg)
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
			name: "whole_init_single_elem_array",
			src: `fn main() {
    var a: [1]i64
    a = [10]
    print(a[0])
}
`,
			want: "10\n",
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
		name    string
		src     string
		wantMsg string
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
			wantMsg: "assignment to list element 0 past length 0",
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
			wantMsg: "assignment to list element 0 past length 0",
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
			wantMsg: "assignment to list element 1 past length 1",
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
			wantMsg: "assignment to list element 0 past length 0",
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
			wantMsg: "assignment to list element 0 past length 0",
		},
		{
			name: "nested_index_clears_list",
			src: `fn reset(l: mut List[[2]i64]) -> i64 {
    clear(mut l)
    return 0
}

fn bomb() -> i64 {
    assert(false)
    return 5
}

fn main() {
    arena a(128) {
        var xs: List[[2]i64] = alloc_list(mut a, 4)
        append(mut xs, [1, 2])
        xs[0][reset(mut xs)] = bomb()
    }
}
`,
			wantMsg: "access to list element 0 past length 0",
		},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != tc.wantMsg {
				t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, tc.wantMsg)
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
		{
			name: "empty_list_slice_param_mut_len_read",
			src: `fn add(s: mut []i64, n: i64) -> i64 {
    return s.len + n
}

fn outer(s: mut []i64) -> i64 {
    return add(mut s, s.len)
}

fn main() {
    arena a(64) {
        var l: List[i64] = alloc_list(mut a, 4)
        print(outer(mut l))
    }
}
`,
		},
		{
			name: "empty_list_slice_param_mut_value_load",
			src: `fn take(s: mut []i64, t: []i64) -> i64 {
    return s.len + t.len
}

fn outer(s: mut []i64) -> i64 {
    return take(mut s, s)
}

fn main() {
    arena a(64) {
        var l: List[i64] = alloc_list(mut a, 4)
        print(outer(mut l))
    }
}
`,
		},
		{
			name: "slice_mut_value_load",
			src: `fn take(s: mut []i64, t: []i64) {
    s[0] += t[0]
}

fn main() {
    arena a(64) {
        var s: []i64 = alloc_filled(mut a, 2, 5)
        take(mut s, s)
    }
}
`,
		},
		{
			name: "list_mut_value_load",
			src: `fn take(l: mut List[i64], m: List[i64]) {
    l[0] += m[0]
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 1)
        take(mut xs, xs)
    }
}
`,
		},
		{
			name: "str_mut_value_load",
			src: `fn take(s: mut str, t: str) {
    print(s)
    print(t)
}

fn main() {
    var s: str = "hi"
    take(mut s, s)
}
`,
		},
		{
			name: "str_mut_len_read",
			src: `fn take(s: mut str, n: i64) {
    print(n)
}

fn main() {
    var s: str = "hi"
    take(mut s, s.len)
}
`,
		},
		{
			name: "arena_mut_value_load",
			src: `fn take(a: mut Arena, b: Arena) {
    let s: []i64 = alloc_zeroed(mut a, 1)
    print(s.len)
}

fn main() {
    arena a(64) {
        take(mut a, a)
    }
}
`,
		},
		{
			name: "assign_global_with_pending_mut_borrow",
			src: `let g: i64 = 1

fn write_g() -> i64 {
    g = 2
    return 0
}

fn take(a: mut i64, b: i64) {
    a += b
}

fn main() {
    take(mut g, write_g())
}
`,
		},
		{
			name: "descending_mut_borrows_still_catch_earlier_span",
			src: `struct Triple {
    x: i64
    y: i64
    z: i64
}

fn f(a: mut i64, b: mut i64, n: i64) {
    a += b + n
}

fn main() {
    var p = Triple{x: 1, y: 2, z: 3}
    f(mut p.z, mut p.x, p.z)
}
`,
		},
		// Rule 8.7 rejects these (E5009, s.len uses the place s); the
		// watcher catches them although the view holds no bytes.
		{
			name: "empty_str_literal_mut_len_read",
			src: `fn take(s: mut str, n: i64) {
    print(n)
}

fn main() {
    var s: str = ""
    take(mut s, s.len)
}
`,
		},
		{
			name: "empty_copied_str_mut_len_read",
			src: `fn take(s: mut str, n: i64) {
    print(n)
}

fn main() {
    arena a(16) {
        let none: []u8 = alloc_zeroed(mut a, 0)
        var s: str = copy_string(mut a, none)
        take(mut s, s.len)
    }
}
`,
		},
		{
			name: "empty_str_param_mut_len_read",
			src: `fn take(s: mut str, n: i64) {
    print(n)
}

fn pass(s: mut str) {
    take(mut s, s.len)
}

fn main() {
    var s: str = ""
    pass(mut s)
}
`,
		},
		{
			name: "empty_slice_mut_len_read",
			src: `fn take(s: mut []i64, n: i64) {
    print(n)
}

fn main() {
    arena a(16) {
        var s: []i64 = alloc_zeroed(mut a, 0)
        take(mut s, s.len)
    }
}
`,
		},
		{
			name: "empty_list_mut_len_read",
			src: `fn take(l: mut List[i64], n: i64) {
    print(n)
}

fn main() {
    arena a(16) {
        var xs: List[i64] = alloc_list(mut a, 0)
        take(mut xs, xs.len)
    }
}
`,
		},
		{
			name: "empty_list_as_slice_mut_len_read",
			src: `fn take(s: mut []i64, n: i64) {
    print(n)
}

fn main() {
    arena a(16) {
        var xs: List[i64] = alloc_list(mut a, 0)
        take(mut xs, xs.len)
    }
}
`,
		},
	}

	const wantReadConflict = "read of place with pending mut borrow"
	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != wantReadConflict {
				t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, wantReadConflict)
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
    let a = bump(mut x)
    print(sum(a, x))
}
`,
			want: "22\n",
		},
		{
			// Rule 8.7: two empty strings are different places, and a
			// length bound with let first is not a use of the string.
			name: "empty_strings_mut_and_ref",
			src: `fn pair(s: mut str, t: ref str) {
    print(s.len + t.len)
}

fn take(s: mut str, n: i64) {
    print(n)
}

fn main() {
    arena a(16) {
        let none: []u8 = alloc_zeroed(mut a, 0)
        var s: str = copy_string(mut a, none)
        var t: str = ""
        let u: str = ""
        pair(mut s, t)
        pair(mut t, u)
        let n = s.len
        take(mut s, n)
    }
}
`,
			want: "0\n0\n0\n",
		},
		{
			name: "empty_slice_and_list_bound_first",
			src: `fn take(s: mut []i64, n: i64) {
    print(n)
}

fn main() {
    arena a(16) {
        var s: []i64 = alloc_zeroed(mut a, 0)
        var t: []i64 = alloc_zeroed(mut a, 0)
        var xs: List[i64] = alloc_list(mut a, 0)
        let n = s.len + xs.len
        take(mut s, t.len)
        take(mut xs, n)
    }
}
`,
			want: "0\n0\n",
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

	t.Run("arena_pending_mut_reads_binary_search", func(t *testing.T) {
		t.Parallel()
		src := `fn hold(elem: mut i64, res: i64) -> i64 {
    elem += 1
    return res
}

fn descend(a: mut Arena, other: ref []i64, depth: i64) -> i64 {
    if depth == 0 {
        var sum: i64 = 0
        for i in 0..20000 {
            sum += other[0]
        }
        return sum
    }
    var s: []i64 = alloc_filled(mut a, 1, 1)
    return hold(mut s[0], descend(mut a, other, depth - 1))
}

fn main() {
    arena a(8192) {
        let other: []i64 = alloc_filled(mut a, 1, 3)
        print(descend(mut a, other, 400))
    }
}
`
		out, stop, checks := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out != "60000\n" {
			t.Fatalf("got %q, want \"60000\\n\"", out)
		}
		// Linear scan over 400 pending mut spans for 20,000 reads does ~8,000,000
		// comparisons; binary search does ~200,000.
		const maxChecks = 400_000
		if checks > maxChecks {
			t.Fatalf("borrowChecks = %d, want <= %d", checks, maxChecks)
		}
	})

	t.Run("overlapping_ref_borrows_still_conflict_with_mut", func(t *testing.T) {
		t.Parallel()
		okSrc := `struct Pair {
    x: i64
    y: i64
}

fn take3(p: ref Pair, x: ref i64, m: mut i64) {
    m += p.x + x
}

fn main() {
    var p = Pair{x: 1, y: 2}
    var m: i64 = 10
    take3(p, p.x, mut m)
    print(m)
}
`
		out, stop, _ := runCollect(t, okSrc)
		if stop != nil {
			t.Fatalf("unexpected stop for overlapping refs with separate mut: %+v", stop)
		}
		if out != "12\n" {
			t.Fatalf("got %q, want \"12\\n\"", out)
		}

		badSrc := `struct Pair {
    x: i64
    y: i64
}

fn take3(p: ref Pair, x: ref i64, m: mut i64) {
    m += p.x + x
}

fn main() {
    var p = Pair{x: 1, y: 2}
    take3(p, p.x, mut p.y)
}
`
		_, stop, _ = runCollect(t, badSrc)
		const wantMsg = "conflicting borrows in call to take3"
		if stop == nil || !stop.IsInternal || stop.Msg != wantMsg {
			t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, wantMsg)
		}
	})
}

func TestLongChainsNoStackOverflow(t *testing.T) {
	t.Parallel()

	runWithin126 := func(t *testing.T, src string, want string) {
		t.Helper()
		const (
			maxBytes  = 4 << 20
			maxTokens = 1_000_000
		)
		if len(src) > maxBytes {
			t.Fatalf("source size = %d bytes, exceeds 12.6 limit %d", len(src), maxBytes)
		}
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		tokCount := 0
		for _, tok := range toks {
			if tok.Kind != TokNL && tok.Kind != TokEOF {
				tokCount++
			}
		}
		t.Logf("tokens=%d bytes=%d", tokCount, len(src))
		if tokCount > maxTokens {
			t.Fatalf("token count = %d, exceeds 12.6 limit %d", tokCount, maxTokens)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		cp, err := Check(prog)
		if err != nil {
			t.Fatalf("Check: %v", err)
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
		if out.String() != want {
			t.Fatalf("got %q, want %q", out.String(), want)
		}
	}

	// Rule 12.5, 12.6: global constant with 499,990 additions.
	t.Run("global_const_499990_additions", func(t *testing.T) {
		t.Parallel()
		const terms = 499_990
		var b strings.Builder
		b.Grow(terms*4 + 64)
		b.WriteString("let n = 0")
		for i := 0; i < terms; i++ {
			b.WriteString(" + 1")
		}
		b.WriteString("\nfn main() {\n    print(n)\n}\n")
		runWithin126(t, b.String(), "499990\n")
	})

	// Rule 12.5, 12.6: function-body expression with 499,990 additions over a variable.
	t.Run("fn_var_499990_additions", func(t *testing.T) {
		t.Parallel()
		const terms = 499_990
		var b strings.Builder
		b.Grow(terms*4 + 64)
		b.WriteString("fn main() {\n    let x = 0\n    print(x")
		for i := 0; i < terms; i++ {
			b.WriteString(" + 1")
		}
		b.WriteString(")\n}\n")
		runWithin126(t, b.String(), "499990\n")
	})

	// Rule 12.5, 12.6: chain of 400,000 `and` over a bool variable with short-circuiting.
	t.Run("bool_and_400000_short_circuit", func(t *testing.T) {
		t.Parallel()
		const ops = 400_000
		var b strings.Builder
		b.Grow(ops*6 + 256)
		b.WriteString("fn side() -> bool {\n    print(999)\n    return true\n}\n\n")
		b.WriteString("fn eval(b: bool) -> bool {\n    return b")
		for i := 0; i < ops-1; i++ {
			b.WriteString(" and b")
		}
		b.WriteString(" and side()\n}\n\n")
		b.WriteString("fn main() {\n    print(eval(false))\n    print(eval(true))\n}\n")
		runWithin126(t, b.String(), "false\n999\ntrue\n")
	})

	// Rule 12.5, 12.6: chain of 199,990 `else if` clauses where the last else runs.
	t.Run("else_if_199990_last_else", func(t *testing.T) {
		t.Parallel()
		const clauses = 199_990
		var b strings.Builder
		b.Grow(clauses*17 + 128)
		b.WriteString("fn main() {\n    if false {}")
		for i := 0; i < clauses; i++ {
			b.WriteString(" else if false {}")
		}
		b.WriteString(" else {\n        print(1)\n    }\n}\n")
		runWithin126(t, b.String(), "1\n")
	})

	// Rule 3.10, 12.5, 12.6: chain of 199,990 `else if` clauses where a middle clause runs.
	t.Run("else_if_199990_middle", func(t *testing.T) {
		t.Parallel()
		const clauses = 199_990
		const mid = clauses / 2
		var b strings.Builder
		b.Grow(clauses*17 + 128)
		b.WriteString("fn main() {\n    if false {}")
		for i := 0; i < clauses; i++ {
			if i == mid {
				b.WriteString(" else if true {\n        print(2)\n    }")
			} else {
				b.WriteString(" else if false {}")
			}
		}
		b.WriteString(" else {\n        print(1)\n    }\n}\n")
		runWithin126(t, b.String(), "2\n")
	})

	// Rule 6.10, 12.5, 12.6: chains of forward-referenced global constants,
	// each near the 1,000,000-token / 4 MiB limits, guarding collectDeps for
	// each expression form under 256 unary `not` operators.
	t.Run("global_const_forward_not_chain", func(t *testing.T) {
		t.Parallel()
		nots := strings.Repeat("not ", 256)
		cases := []struct {
			name string
			n    int
			line func(b *strings.Builder, i int)
		}{
			{
				name: "direct",
				n:    3846,
				line: func(b *strings.Builder, i int) {
					fmt.Fprintf(b, "let g%d = %sg%d\n", i, nots, i+1)
				},
			},
			{
				name: "binary_left",
				n:    3816,
				line: func(b *strings.Builder, i int) {
					fmt.Fprintf(b, "let g%d = %sg%d and true\n", i, nots, i+1)
				},
			},
			{
				name: "binary_right",
				n:    3816,
				line: func(b *strings.Builder, i int) {
					fmt.Fprintf(b, "let g%d = true and %sg%d\n", i, nots, i+1)
				},
			},
			{
				name: "paren",
				n:    3816,
				line: func(b *strings.Builder, i int) {
					fmt.Fprintf(b, "let g%d = %s(g%d)\n", i, nots, i+1)
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var b strings.Builder
				b.Grow(tc.n*1060 + 64)
				for i := 0; i < tc.n; i++ {
					tc.line(&b, i)
				}
				fmt.Fprintf(&b, "let g%d = true\n\nfn main() {\n    print(g0)\n}\n", tc.n)
				runWithin126(t, b.String(), "true\n")
			})
		}
	})

	// Rule 12.5, 12.6, 22.6: chain of 220,001 `.yx` swizzles before `.x` on a Vec2,
	// once from a variable and once from a function result.
	t.Run("swizzle_220001_var", func(t *testing.T) {
		t.Parallel()
		const reps = 220_001
		var b strings.Builder
		b.Grow(reps*3 + 128)
		b.WriteString("fn main() {\n    let v = Vec2{x: 1.0, y: 2.0}\n    print(v")
		for range reps {
			b.WriteString(".yx")
		}
		b.WriteString(".x)\n}\n")
		runWithin126(t, b.String(), "2\n")
	})

	t.Run("swizzle_220001_call_result", func(t *testing.T) {
		t.Parallel()
		const reps = 220_001
		var b strings.Builder
		b.Grow(reps*3 + 160)
		b.WriteString("fn make() -> Vec2 {\n    return Vec2{x: 1.0, y: 2.0}\n}\n\nfn main() {\n    print(make()")
		for range reps {
			b.WriteString(".yx")
		}
		b.WriteString(".x)\n}\n")
		runWithin126(t, b.String(), "2\n")
	})

	// Rule 5.7, 6.9, 6.10, 9.3, 12.5, 12.6: chain of Option[[n]i64] global constants whose
	// declared array lengths depend on a long chain of integer constants with
	// 256 unary `~` operators each, near the 1,000,000-token limit.
	t.Run("global_const_option_array_len_unary_chain", func(t *testing.T) {
		t.Parallel()
		const (
			arrCount = 500
			intCount = 3810
		)
		tildes := strings.Repeat("~", 256)
		var b strings.Builder
		b.Grow(arrCount*48 + intCount*(len(tildes)+24) + 256)
		for i := 0; i < arrCount; i++ {
			fmt.Fprintf(&b, "let a%d: Option[[n%d]i64] = copy(a%d)\n", i, i, i+1)
		}
		fmt.Fprintf(&b, "let a%d: Option[[n0]i64] = Some([1])\n", arrCount)
		for i := 0; i < intCount; i++ {
			fmt.Fprintf(&b, "let n%d = %sn%d\n", i, tildes, i+1)
		}
		fmt.Fprintf(&b, "let n%d = 1\n\nfn main() {\n    match copy(a0) {\n        Some(xs) {\n            print(xs[0])\n        }\n        None {\n            print(0)\n        }\n    }\n}\n", intCount)
		runWithin126(t, b.String(), "1\n")
	})

	// Rule 6.12, 6.13, 12.5, 12.6: 250 nested calls to a function returning
	// [1][1]...[1]u8 (1,000 levels), each followed by 1,000 [0] indexes.
	t.Run("nested_call_result_index_250x1000", func(t *testing.T) {
		t.Parallel()
		const (
			calls = 250
			depth = 1000
		)
		var b strings.Builder
		b.Grow(depth*3 + calls*(5+depth*3+1) + 128)
		b.WriteString("fn make(v: u8) -> ")
		for range depth {
			b.WriteString("[1]")
		}
		b.WriteString("u8 {\n    return zeroed()\n}\n\nfn main() {\n    print(")
		for range calls {
			b.WriteString("make(")
		}
		b.WriteString("0")
		for range calls {
			b.WriteString(")")
			for range depth {
				b.WriteString("[0]")
			}
		}
		b.WriteString(")\n}\n")
		runWithin126(t, b.String(), "0\n")
	})

	// Rule 6.11, 6.13, 12.5, 12.6: 250 nested calls to a function returning
	// a 1,000-level single-field struct chain, each followed by 1,000 .x accesses.
	t.Run("nested_call_result_field_250x1000", func(t *testing.T) {
		t.Parallel()
		const (
			calls = 250
			depth = 1000
		)
		var b strings.Builder
		b.Grow(depth*32 + calls*(5+depth*2+1) + 128)
		b.WriteString("struct S0 {\n    x: u8\n}\n\n")
		for i := 1; i < depth; i++ {
			fmt.Fprintf(&b, "struct S%d {\n    x: S%d\n}\n\n", i, i-1)
		}
		fmt.Fprintf(&b, "fn make(v: u8) -> S%d {\n    return zeroed()\n}\n\nfn main() {\n    print(", depth-1)
		for range calls {
			b.WriteString("make(")
		}
		b.WriteString("0")
		for range calls {
			b.WriteString(")")
			for range depth {
				b.WriteString(".x")
			}
		}
		b.WriteString(")\n}\n")
		runWithin126(t, b.String(), "0\n")
	})
}

func TestNonPlacePostfixChainOrderAndStop(t *testing.T) {
	t.Parallel()

	// Rules 6.12, 6.13, 6.17, 11.1, 11.2: left-to-right evaluation order,
	// bounds checking before later indexes run, and exact R0201 `[` position
	// on a mixed field/index/swizzle chain over a call result.
	header := `struct Inner {
    b: [2]i64
    v: Vec2
}

struct Outer {
    a: [2]Inner
}

fn f() -> Outer {
    print(1)
    return Outer{
        a: [
            Inner{b: [10, 42], v: Vec2{x: 3.0, y: 9.0}},
            Inner{b: [20, 30], v: Vec2{x: 5.0, y: 7.0}},
        ],
    }
}
`

	t.Run("in_range_order_and_result", func(t *testing.T) {
		t.Parallel()
		src := header + `
fn g() -> i64 {
    print(2)
    return 0
}

fn h() -> i64 {
    print(3)
    return 1
}

fn main() {
    print(f().a[g()].b[h()])
    print(f().a[g()].v.yx.x)
}
`
		out, stop, _ := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		want := "1\n2\n3\n42\n1\n2\n9\n"
		if out != want {
			t.Fatalf("got %q, want %q", out, want)
		}
	})

	t.Run("first_index_out_of_range_stops_before_second", func(t *testing.T) {
		t.Parallel()
		src := header + `
fn g() -> i64 {
    print(2)
    return 5
}

fn h() -> i64 {
    print(3)
    return 0
}

fn main() {
    print(f().a[g()].b[h()])
}
`
		out, stop, _ := runCollect(t, src)
		if out != "1\n2\n" {
			t.Fatalf("got output %q, want %q", out, "1\n2\n")
		}
		if stop == nil || stop.Code != "R0201" {
			t.Fatalf("got stop=%+v, want R0201", stop)
		}
		// Line 31: `    print(f().a[g()].b[h()])` -> first `[` is at col 16.
		if stop.Pos.Line != 31 || stop.Pos.Col != 16 {
			t.Fatalf("got stop pos %d:%d, want 31:16", stop.Pos.Line, stop.Pos.Col)
		}
	})

	t.Run("second_index_out_of_range_reports_second_bracket", func(t *testing.T) {
		t.Parallel()
		src := header + `
fn g() -> i64 {
    print(2)
    return 0
}

fn h() -> i64 {
    print(3)
    return 5
}

fn main() {
    print(f().a[g()].b[h()])
}
`
		out, stop, _ := runCollect(t, src)
		if out != "1\n2\n3\n" {
			t.Fatalf("got output %q, want %q", out, "1\n2\n3\n")
		}
		if stop == nil || stop.Code != "R0201" {
			t.Fatalf("got stop=%+v, want R0201", stop)
		}
		// Line 31: `    print(f().a[g()].b[h()])` -> second `[` is at col 23.
		if stop.Pos.Line != 31 || stop.Pos.Col != 23 {
			t.Fatalf("got stop pos %d:%d, want 31:23", stop.Pos.Line, stop.Pos.Col)
		}
	})
}

// TestPostfixWalksKeepContext checks two things that the loops over chains
// must keep: parentheses alone pass the expected type on (5.14, 6.16), and an
// index in a generic body is copied for each use (24.5).
func TestPostfixWalksKeepContext(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, src, want string }{
		{"parentheses_keep_expected_type", `fn main() {
    let a: u8 = (200)
    let b: Option[u8] = (None)
    let c: f32 = ((1.5))
    let d: u64 = (18446744073709551615)
    let e: [2]u8 = ([1, 2])
    print(a)
    print(c)
    print(d)
    print(e[1])
    match b {
        Some(x) {
            print(x)
        }
        None {
            print(0)
        }
    }
}
`, "200\n1.5\n18446744073709551615\n2\n0\n"},
		{"index_of_generic_body_per_use", `struct Pair[T] {
    first: T
    second: i64
}

fn second[T](p: Pair[T]) -> i64 {
    return p.second
}

fn at[T](xs: ref [3]i64, v: T) -> i64 {
    return xs[second(Pair{first: copy(v), second: 1})] + make(copy(v))[second(Pair{first: copy(v), second: 2})]
}

fn make[T](v: T) -> [3]i64 {
    return [10, 20, 30]
}

fn main() {
    let xs = [1, 2, 3]
    print(at(xs, true))
    print(at(xs, 5))
    print(at(xs, [1, 2, 3, 4]))
}
`, "32\n32\n32\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if stop != nil || out != tc.want {
				t.Errorf("got output %q and stop %+v, want %q and no stop", out, stop, tc.want)
			}
		})
	}
}

// TestPostfixChainForms checks order, results and stop positions of chains with
// parentheses, swizzles of places, .len, indexes that hold chains, and generic
// bodies (6.11 to 6.13, 6.17, 11.2).
func TestPostfixChainForms(t *testing.T) {
	t.Parallel()
	const header = `struct Inner {
    b: [2]i64
    v: Vec2
}

struct Outer {
    a: [2]Inner
}

fn f() -> Outer {
    print(1)
    return Outer{
        a: [
            Inner{b: [1, 42], v: Vec2{x: 3.0, y: 9.0}},
            Inner{b: [20, 30], v: Vec2{x: 5.0, y: 7.0}},
        ],
    }
}

fn say(n: i64) -> i64 {
    print(n + 100)
    return n
}

`
	for _, tc := range []struct {
		name, src, want string
		stop            Pos
	}{
		{"values_places_and_nested_indexes", `fn main() {
    print(((f().a)[say(0)]).b[say(1)])
    let v = Vec2{x: 3.0, y: 9.0}
    print((v).yx.x)
    let o = f()
    print((o.a[1].v).yx.x)
    print(f().a[say(1)].b.len)
    print(f().a[f().a[0].b[0]].b[1])
}
`, "1\n100\n101\n42\n9\n1\n7\n1\n101\n2\n1\n1\n30\n", Pos{}},
		{"generic_body", `fn pick[T](xs: ref [2]Pair[T], i: i64) -> T {
    return copy((xs[i].inner).values[say(i)])
}

struct Pair[T] {
    inner: Values[T]
}

struct Values[T] {
    values: [1]T
}

fn main() {
    let xs = [Pair{inner: Values{values: [7]}}, Pair{inner: Values{values: [8]}}]
    print(pick(xs, 0))
    let ys = [Pair{inner: Values{values: [true]}}, Pair{inner: Values{values: [false]}}]
    print(pick(ys, 1))
}
`, "100\n7\n101\n", Pos{Line: 26, Col: 37}},
		{"len_checks_the_index", `fn main() {
    print(f().a[say(2)].b.len)
}
`, "1\n102\n", Pos{Line: 26, Col: 16}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, header+tc.src)
			if out != tc.want {
				t.Errorf("got output %q, want %q", out, tc.want)
			}
			if (stop != nil) != (tc.stop != Pos{}) || stop != nil && (stop.Code != "R0201" || stop.Pos != tc.stop) {
				t.Errorf("got stop %+v, want R0201 at %+v, or none for the zero position", stop, tc.stop)
			}
		})
	}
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
		const wantFrameCost = 85260
		if cp.Main.FrameCost != wantFrameCost {
			t.Fatalf("main FrameCost = %d, want %d", cp.Main.FrameCost, wantFrameCost)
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

	t.Run("long_paren_chain", func(t *testing.T) {
		t.Parallel()
		const depth = 5000
		var e Expr = &IdentExpr{Name: "x"}
		for i := 0; i < depth; i++ {
			e = &ParenExpr{Inner: e}
		}
		prog := &Program{
			Funcs: []*FnDecl{
				{
					Name: "main",
					Body: &Block{
						Stmts: []Stmt{
							&LetDecl{Name: "x", Type: &NamedTypeExpr{Name: "i64"}, Init: &IntLitExpr{Text: "7"}},
							&LetDecl{Name: "y", Init: e},
							&CallStmt{Call: &CallExpr{Name: "print", Args: []Expr{&IdentExpr{Name: "y"}}}},
						},
					},
				},
			},
		}
		cp, stats, err := checkWithStats(prog)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		const maxVisits = 10 * depth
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
		if out.String() != "7\n" {
			t.Fatalf("got %q, want \"7\\n\"", out.String())
		}
	})

	t.Run("long_unary_minus_chain", func(t *testing.T) {
		t.Parallel()
		const depth = 5001
		var e Expr = &IdentExpr{Name: "x"}
		for i := 0; i < depth; i++ {
			e = &UnaryExpr{Op: TokMinus, Operand: e}
		}
		prog := &Program{
			Funcs: []*FnDecl{
				{
					Name: "main",
					Body: &Block{
						Stmts: []Stmt{
							&LetDecl{Name: "x", Type: &NamedTypeExpr{Name: "i64"}, Init: &IntLitExpr{Text: "7"}},
							&LetDecl{Name: "y", Init: e},
							&CallStmt{Call: &CallExpr{Name: "print", Args: []Expr{&IdentExpr{Name: "y"}}}},
						},
					},
				},
			},
		}
		cp, stats, err := checkWithStats(prog)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		const maxVisits = 10 * depth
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
		if out.String() != "-7\n" {
			t.Fatalf("got %q, want \"-7\\n\"", out.String())
		}
	})

	t.Run("long_paren_index_chain", func(t *testing.T) {
		t.Parallel()
		const depth = 5000
		var arrType TypeExpr = &NamedTypeExpr{Name: "i8"}
		for i := 0; i < depth; i++ {
			arrType = &ArrayTypeExpr{Len: &IntLitExpr{Text: "1"}, Elem: arrType}
		}
		var placeExpr Expr = &IdentExpr{Name: "a"}
		var nonPlaceExpr Expr = &CallExpr{Name: "make_a"}
		for i := 0; i < depth; i++ {
			placeExpr = &IndexExpr{Base: &ParenExpr{Inner: placeExpr}, Index: &IntLitExpr{Text: "0"}}
			nonPlaceExpr = &IndexExpr{Base: &ParenExpr{Inner: nonPlaceExpr}, Index: &IntLitExpr{Text: "0"}}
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
		// With ParenExpr.placeState memoized: 7*depth - 1 visits; without it: 10*depth - 2.
		const maxPlaceVisits = 8 * depth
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

	t.Run("long_field_chain", func(t *testing.T) {
		t.Parallel()
		const depth = 5000
		structs := make([]*StructDecl, depth)
		var prevType TypeExpr = &NamedTypeExpr{Name: "i8"}
		for i := 0; i < depth; i++ {
			name := fmt.Sprintf("S%d", i)
			structs[i] = &StructDecl{
				Name:   name,
				Fields: []FieldDecl{{Name: "f", Type: prevType}},
			}
			prevType = &NamedTypeExpr{Name: name}
		}
		var placeExpr Expr = &IdentExpr{Name: "s"}
		var nonPlaceExpr Expr = &CallExpr{Name: "make_s"}
		for i := 0; i < depth; i++ {
			placeExpr = &FieldExpr{Base: placeExpr, Field: "f"}
			nonPlaceExpr = &FieldExpr{Base: nonPlaceExpr, Field: "f"}
		}
		prog := &Program{
			Structs: structs,
			Funcs: []*FnDecl{
				{
					Name:    "make_s",
					RetType: prevType,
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
							&LetDecl{Name: "s", Type: prevType, Init: &CallExpr{Name: "zeroed"}},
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
