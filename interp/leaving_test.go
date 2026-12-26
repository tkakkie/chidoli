package interp

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// waysOutSrc has several blocks around each way out, some with a defer, one an
// arena without one. way 0 is the end of the blocks.
const waysOutSrc = `fn leave(way: i64) -> Option[i64] {
    var n: i64 = 100
    defer print(n)
    for i in 0..2 {
        defer print(10 + i)
        arena a(1073741824) {
            if way >= 0 {
                defer print(20 + i)
                defer print(30 + i)
                match Some(way) {
                    Some(w) {
                        defer print(40 + w)
                        if w == 1 {
                            break
                        }
                        if w == 2 {
                            continue
                        }
                        if w == 3 {
                            return Some(n)
                        }
                        if w == 4 {
                            let none: Option[bool] = None
                            print(none?)
                        }
                        print(50)
                    }
                    None {}
                }
                print(60)
            }
        }
    }
    defer print(70)
    n = 200
    return Some(n + 1)
}

fn main() {
    match leave(WAY) {
        Some(n) {
            print(n)
        }
        None {
            print(0)
        }
    }
}
`

// TestWaysOut leaves several blocks at once by each way out (7.12). The arena
// takes the whole budget, so each iteration also needs the one before to have
// closed it (7.9, 11.6).
func TestWaysOut(t *testing.T) {
	t.Parallel()
	for way, want := range map[string]string{
		"0": "50\n40\n60\n30\n20\n10\n50\n40\n60\n31\n21\n11\n70\n200\n201\n",
		"1": "41\n30\n20\n10\n70\n200\n201\n",
		"2": "42\n30\n20\n10\n42\n31\n21\n11\n70\n200\n201\n",
		"3": "43\n30\n20\n10\n100\n100\n",
		"4": "44\n30\n20\n10\n100\n0\n",
	} {
		out, stop, _ := runCollect(t, strings.Replace(waysOutSrc, "WAY", way, 1))
		if stop != nil || out != want {
			t.Errorf("way %s: got %q, stop %+v, want %q", way, out, stop, want)
		}
	}
}

func TestLeavingBlocks(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, src, want string
		code            string
		pos             Pos
	}{
		{
			name: "defer_after_inner_loops",
			src: `fn work(stay: bool) -> i64 {
    defer print(1)
    for i in 0..3 {
        defer print(10 + i)
        if i == 1 {
            break
        }
    }
    for {
        defer print(20)
        arena a(8) {
            break
        }
    }
    defer print(2)
    if stay {
        return 3
    }
    defer print(4)
    return 5
}

fn main() {
    print(work(true))
    print(work(false))
}
`,
			want: "10\n11\n20\n2\n1\n3\n10\n11\n20\n4\n2\n1\n5\n",
		},
		{
			// The arena ends before the call registered in the block around it
			// runs, so the whole budget is free again.
			name: "arena_without_defer_in_block_with_one",
			src: `fn big(n: i64) {
    arena b(1073741824) {
        print(n)
    }
}

fn work(leave: bool) {
    defer big(1)
    arena a(1073741824) {
        if leave {
            return
        }
        print(2)
    }
    print(3)
}

fn main() {
    work(true)
    work(false)
}
`,
			want: "1\n2\n3\n1\n",
		},
		{
			// A call registered in the block of the arena runs before its end.
			name: "arena_open_during_its_registered_call",
			src: `fn big() {
    arena b(1) {}
}

fn main() {
    arena a(1073741824) {
        defer print(1)
        defer big()
        defer print(2)
    }
}
`,
			want: "2\n",
			code: "R0502",
			pos:  Pos{2, 5},
		},
		{
			// A registered call may leave blocks of its own function.
			name: "nested_functions_with_defers",
			src: `fn half(n: i64) -> Option[i64] {
    defer print(n)
    if n % 2 != 0 {
        return None
    }
    return Some(n / 2)
}

fn quarter(n: i64) -> Option[i64] {
    defer print(0 - n)
    return half(half(n)?)
}

fn show(n: i64) {
    defer print(n * 100)
    match quarter(n) {
        Some(q) {
            print(q)
        }
        None {
            print(0)
        }
    }
}

fn main() {
    defer show(8)
    defer show(3)
    show(6)
}
`,
			want: "6\n3\n-6\n0\n600\n3\n-3\n0\n300\n8\n4\n-8\n2\n800\n",
		},
		{
			// What leave has evaluated of its statements is dropped, and what
			// main has evaluated stays.
			name: "question_in_the_middle_of_statements",
			src: `struct Pair {
    a: i64
    b: i64
}

fn sum(a: i64, b: mut i64, c: i64) -> i64 {
    return a * 100 + b * 10 + c
}

fn leave(o: Option[i64], way: i64) -> Option[i64] {
    var n: i64 = 7
    defer print(sum(0, mut n, 0))
    var v: [2]i64 = zeroed()
    for i in 0..1 {
        if way == 0 {
            print(sum(1, mut n, o?))
        }
        if way == 1 {
            v[i] = o?
        }
        if way == 2 {
            let p = Pair{a: 1, b: 2 + o?}
            print(p.b)
        }
        if way == 3 {
            print([4, 5][o?])
        }
    }
    return Some(way)
}

fn or_nine(o: Option[i64]) -> i64 {
    match o {
        Some(n) {
            return n
        }
        None {
            return 9
        }
    }
}

fn main() {
    var k: i64 = 2
    for way in 0..4 {
        print(1000 + sum(1, mut k, or_nine(leave(None, way))))
    }
    print(1000 + sum(1, mut k, or_nine(leave(Some(1), 0))))
}
`,
			want: "70\n1129\n70\n1129\n70\n1129\n70\n1129\n171\n70\n1120\n",
		},
		{
			// Both the caller and the function that ? leaves have an assignment
			// target waiting; the caller's must be the one that is written.
			name: "question_with_waiting_targets",
			src: `fn leave(o: Option[i64]) -> Option[i64] {
    var a: [2]i64 = [1, 2]
    defer print(a[0])
    a[0] = o?
    return Some(a[0])
}

fn value(o: Option[i64]) -> i64 {
    match o {
        Some(n) {
            return n
        }
        None {
            return 9
        }
    }
}

fn main() {
    var a: [2]i64 = [3, 4]
    a[0] = value(leave(None))
    print(a[0])
    a[1] += value(leave(Some(5)))
    print(a[0])
    print(a[1])
}
`,
			want: "1\n9\n5\n9\n9\n",
		},
		{
			name: "result_error_keeps_its_value",
			src: `struct Why {
    at: [2]i64
}

fn read(n: i64) -> Result[bool, Why] {
    if n > 0 {
        return Err(Why{at: [n, n + 1]})
    }
    return Ok(true)
}

fn twice(n: i64) -> Result[i64, Why] {
    var m = n
    defer print(m)
    let first = read(0)?
    print(first)
    m = 5
    let second = read(n)?
    print(second)
    return Ok(m)
}

fn main() {
    match twice(3) {
        Ok(n) {
            print(n)
        }
        Err(e) {
            print(e.at[0] * 10 + e.at[1])
        }
    }
}
`,
			want: "true\n5\n34\n",
		},
		{
			name: "stop_in_registered_call_runs_no_other",
			src: `fn main() {
    defer print(1)
    for {
        defer print(2)
        defer assert(false)
        defer print(3)
        return
    }
}
`,
			want: "3\n",
			code: "R0301",
			pos:  Pos{5, 15},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if out != tc.want {
				t.Errorf("got %q, want %q", out, tc.want)
			}
			if tc.code == "" && stop != nil || tc.code != "" && (stop == nil || stop.Code != tc.code || stop.Pos != tc.pos) {
				t.Errorf("stop = %+v, want %q at %v", stop, tc.code, tc.pos)
			}
		})
	}
}

// TestLeavingFrameCosts checks cost(f) (11.3) with defer, `?` and calls of
// external functions: a defer adds its arguments once, `e?` the size of its
// type and of e, and an external function is like any call.
func TestLeavingFrameCosts(t *testing.T) {
	t.Parallel()
	const decls = `extern "abs" fn absolute(x: i32) -> i32

extern "srand" fn seed(x: u32)

fn take(a: ref [4]i64, b: mut i32) {}

`
	const mainFn = "\nfn main() {}\n"
	cases := []struct {
		name, src string
		want      int64
	}{
		{
			// n + 1: 8 + 8 + 8
			name: "defer_print",
			src:  "fn f(n: i64) {\n    defer print(n + 1)\n}\n",
			want: 256 + 8 + 24,
		},
		{
			// Two arguments with modes, 16 each; the index 0 of the place: 8
			name: "defer_borrows",
			src:  "fn f(a: ref [4]i64, b: mut [2]i32) {\n    defer take(a, mut b[0])\n}\n",
			want: 256 + 32 + 32 + 8,
		},
		{
			// let 1, o? 1, o 2 rounded up to 8; None 8
			name: "question_option",
			src:  "fn f(o: Option[bool]) -> Option[i32] {\n    let x = o?\n    return None\n}\n",
			want: 256 + 8 + 8 + (1 + 1 + 8) + 8,
		},
		{
			// r: 4 + 1, rounded up to 8; r? (parentheses add nothing) 1; return
			// Ok(1): 16 + 8
			name: "question_result_statement",
			src:  "fn f(r: Result[bool, u8]) -> Result[i64, u8] {\n    print((r?))\n    return Ok(1)\n}\n",
			want: 256 + 8 + 16 + (1 + 8) + (16 + 8),
		},
		{
			// let 4, the call 4, x 4; seed(7): no result, 4
			name: "external_calls",
			src:  "fn f(x: i32) {\n    let y = absolute(x)\n    seed(7)\n}\n",
			want: 256 + 4 + 12 + 4,
		},
	}
	for _, tc := range cases {
		cp := mustCheck(t, decls+tc.src+mainFn)
		var found *FnDecl
		for _, fn := range cp.Program.Funcs {
			if fn.Name == "f" {
				found = fn
				break
			}
		}
		if found == nil {
			t.Fatalf("%s: function f not found", tc.name)
		}
		if found.FrameCost != tc.want {
			t.Errorf("%s: cost(f) = %d, want %d", tc.name, found.FrameCost, tc.want)
		}
	}
}

// TestLeavingStackBudget checks where R0401 stops (11.3) at a registered call:
// used is still that of the whole chain of calls while it runs.
func TestLeavingStackBudget(t *testing.T) {
	t.Parallel()
	const src = `fn big() {
    let a: [LEN]u8 = zeroed()
    let b: [LEN]u8 = zeroed()
}

fn down(n: i64) -> Option[i64] {
    if n == 0 {
        defer big()
        return None
    }
    return Some(down(n - 1)?)
}

fn main() {
    match down(10) {
        Some(n) {}
        None {
            print(1)
        }
    }
}
`
	// down: n 8, result 16, n == 0: 17, None 16, Some 16, `?` 8, call 16,
	// n - 1: 24. main: call 16, 10: 8, n 8, 1: 8.
	const down, main = 256 + 8 + 16 + 17 + 16 + 16 + 8 + 16 + 24, 256 + 16 + 8 + 8 + 8
	const room = 64*1024*1024 - main - 11*down - 256
	for _, tc := range []struct {
		length int
		stops  bool
	}{
		// big costs 256 and twice the size of each array. Two arrays keep
		// each within the 16 MiB of 5.6, so that the program is accepted
		// (D23).
		{room / 4, false},
		{room/4 + 1, true},
	} {
		if tc.length > 16*1024*1024 {
			t.Fatalf("length %d: an array over 16 MiB is E4012 (5.6)", tc.length)
		}
		out, stop, _ := runCollect(t, strings.ReplaceAll(src, "LEN", strconv.Itoa(tc.length)))
		if tc.stops {
			if stop == nil || stop.Code != "R0401" || stop.Pos != (Pos{8, 15}) || out != "" {
				t.Errorf("length %d: output %q, stop %+v, want R0401 at 8:15", tc.length, out, stop)
			}
		} else if stop != nil || out != "1\n" {
			t.Errorf("length %d: output %q, stop %+v, want 1 and no stop", tc.length, out, stop)
		}
	}
}

// TestLeavingWatch checks that registered calls are watched as other calls
// are. A compiler must reject these programs; the interpreter notices what
// they would do.
func TestLeavingWatch(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, src, want, out string }{
		{
			name: "borrows_of_the_registered_call",
			src: `fn write_val(a: mut i64, b: i64) {
    a = b
}

fn main() {
    var n: i64 = 1
    defer write_val(mut n, n)
    print(n)
}
`,
			want: "read of place with pending mut borrow",
			out:  "1\n",
		},
		{
			name: "uninitialized",
			src: `fn main() {
    var n: i64
    defer print(n)
    print(1)
}
`,
			want: "read of uninitialized memory",
			out:  "1\n",
		},
		{
			name: "view_of_an_arena_that_has_ended",
			src: `fn main() {
    var s: []i64
    defer print(s[0])
    arena a(64) {
        s = alloc_zeroed(mut a, 4)
        defer print(s[1])
        return
    }
}
`,
			want: "access through closed arena",
			out:  "0\n",
		},
	}
	for _, tc := range cases {
		out, stop, _ := runCollect(t, tc.src)
		if stop == nil || !stop.IsInternal || stop.Msg != tc.want || out != tc.out {
			t.Errorf("%s: output %q, stop %+v, want %q and internal %q", tc.name, out, stop, tc.out, tc.want)
		}
	}

	// A function must not return before its blocks are left.
	cp := mustCheck(t, "fn main() {\n    defer print(1)\n}\n")
	for i := range cp.Main.code {
		if ins := &cp.Main.code[i]; ins.op == opLeave {
			*ins = instr{op: opJump, arg: i + 1}
		}
	}
	if stop := Run(cp, RunOptions{}); stop == nil || !stop.IsInternal || stop.Msg != "function left before its blocks" {
		t.Errorf("without opLeave: stop %+v, want an internal error", stop)
	}
}

// TestRegisteredCallsTakeNoMemory checks that a frame takes the same memory
// however many calls its function registers: their cost is 0 (11.3), so they
// must not use up the memory before R0401. It is not parallel, so nothing else
// allocates.
func TestRegisteredCallsTakeNoMemory(t *testing.T) {
	allocated := func(defers int) uint64 {
		cp := mustCheck(t, `fn nothing() {}

fn down(n: i64) {
`+strings.Repeat("    defer nothing()\n", defers)+`    assert(n > 0)
    down(n - 1)
}

fn main() {
    down(5000)
}
`)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		stop := Run(cp, RunOptions{})
		runtime.ReadMemStats(&after)
		if stop == nil || stop.Code != "R0301" {
			t.Fatalf("%d defers: stop %+v, want R0301", defers, stop)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	// One byte for each registered call would add more than half as much again.
	few, many := allocated(1), allocated(2048)
	if many > few+few/2 {
		t.Errorf("allocated %d bytes with 2048 registered calls in each frame, %d with 1", many, few)
	}
}

// TestLeavingCodeIsLinear checks that a function with n defers and n ways out
// has code linear in n.
func TestLeavingCodeIsLinear(t *testing.T) {
	t.Parallel()
	size := func(n int) int {
		step := "    defer print(1)\n    if way == 1 {\n        return None\n    }\n    print(o?)\n"
		cp := mustCheck(t, "fn f(way: i64, o: Option[i64]) -> Option[i64] {\n"+strings.Repeat(step, n)+
			"    return None\n}\n\nfn main() {}\n")
		return len(cp.Program.Funcs[0].code)
	}
	if a, b, c := size(100), size(200), size(300); c-b != b-a {
		t.Errorf("code sizes for 100, 200 and 300 steps: %d, %d and %d", a, b, c)
	}
}

// TestArenasGivenBackOnce counts how often the memory of each of two nested
// arenas is given back, with calls registered in both blocks.
func TestArenasGivenBackOnce(t *testing.T) {
	t.Parallel()
	const src = `fn check(at: i64, stop: i64) {
    print(at)
    assert(at != stop)
}

fn main() {
    arena a(8) {
        defer check(1, STOP)
        defer check(2, STOP)
        arena b(16) {
            defer check(3, STOP)
            defer check(4, STOP)
        }
    }
}
`
	for _, tc := range []struct {
		stop int
		want string
	}{
		// What is printed, and "f" with the size where an arena is given back.
		{0, "4 3 f16 2 1 f8"},
		{4, "4 f16 f8"},
		{3, "4 3 f16 f8"},
		{2, "4 3 f16 2 f8"},
		{1, "4 3 f16 2 1 f8"},
	} {
		var events []string
		stop := Run(mustCheck(t, strings.ReplaceAll(src, "STOP", strconv.Itoa(tc.stop))), RunOptions{
			WriteLine: func(b []byte) error {
				events = append(events, strings.TrimSpace(string(b)))
				return nil
			},
			AllocArena: func(size int64) ([]byte, error) { return make([]byte, size), nil },
			FreeArena:  func(b []byte) { events = append(events, fmt.Sprintf("f%d", len(b))) },
		})
		if (stop != nil) != (tc.stop != 0) || stop != nil && stop.Code != "R0301" {
			t.Errorf("stop at %d: stop = %+v", tc.stop, stop)
		}
		if got := strings.Join(events, " "); got != tc.want {
			t.Errorf("stop at %d: got %q, want %q", tc.stop, got, tc.want)
		}
	}
}
