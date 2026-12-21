package interp

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestScalarBlockUninitTracking(t *testing.T) {
	t.Parallel()

	t.Run("read_uninit_with_initialized_neighbors", func(t *testing.T) {
		t.Parallel()
		src := `fn main() {
    let a: i64 = 10
    var b: i64
    let c: i64 = 30
    print(a + c + b)
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "read of uninitialized memory") {
			t.Fatalf("stop = %+v, want internal read of uninitialized memory", stop)
		}
	})

	t.Run("assign_one_does_not_init_neighbor", func(t *testing.T) {
		t.Parallel()
		src := `fn main() {
    var a: i64
    var b: i64
    a = 42
    print(b)
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "read of uninitialized memory") {
			t.Fatalf("stop = %+v, want internal read of uninitialized memory", stop)
		}
	})

	t.Run("loop_redeclares_uninit_scalar", func(t *testing.T) {
		t.Parallel()
		src := `fn main() {
    var i: i64 = 0
    for i < 2 {
        var x: i64
        if i == 0 {
            x = 7
            print(x)
        } else {
            print(x)
        }
        i += 1
    }
}
`
		out, stop, _ := runCollect(t, src)
		if out != "7\n" {
			t.Fatalf("out = %q, want %q", out, "7\n")
		}
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "read of uninitialized memory") {
			t.Fatalf("stop = %+v, want internal read of uninitialized memory", stop)
		}
	})

	t.Run("uninit_beyond_64_scalars", func(t *testing.T) {
		t.Parallel()
		var b strings.Builder
		b.WriteString("fn main() {\n")
		for i := range 65 {
			fmt.Fprintf(&b, "    let s%d: i64 = %d\n", i, i)
		}
		b.WriteString("    var s65: i64\n")
		b.WriteString("    print(s64 + s65)\n")
		b.WriteString("}\n")
		_, stop, _ := runCollect(t, b.String())
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "read of uninitialized memory") {
			t.Fatalf("stop = %+v, want internal read of uninitialized memory", stop)
		}
	})
}

func TestScalarBlockBorrows(t *testing.T) {
	t.Parallel()

	t.Run("mut_two_different_scalars_no_conflict", func(t *testing.T) {
		t.Parallel()
		src := `fn swap_add(a: mut i64, b: mut i64) {
    let t = a
    a = b + 1
    b = t + 2
}

fn main() {
    var x: i64 = 10
    var y: i64 = 20
    swap_add(mut x, mut y)
    print(x)
    print(y)
}
`
		out, stop, _ := runCollect(t, src)
		if stop != nil || out != "21\n12\n" {
			t.Fatalf("out = %q, stop = %+v; want %q, nil", out, stop, "21\n12\n")
		}
	})

	t.Run("mut_same_scalar_conflicts", func(t *testing.T) {
		t.Parallel()
		src := `fn pair(a: mut i64, b: mut i64) {
    a += b
}

fn main() {
    var x: i64 = 10
    pair(mut x, mut x)
}
`
		_, stop, _ := runCollect(t, src)
		const wantMsg = "conflicting borrows in call to pair"
		if stop == nil || !stop.IsInternal || stop.Msg != wantMsg {
			t.Fatalf("stop = %+v, want internal %q", stop, wantMsg)
		}
	})

	t.Run("mut_and_ref_same_scalar_conflicts", func(t *testing.T) {
		t.Parallel()
		src := `fn pair(a: mut i64, b: ref i64) {
    a += b
}

fn main() {
    var x: i64 = 10
    pair(mut x, x)
}
`
		_, stop, _ := runCollect(t, src)
		const wantMsg = "conflicting borrows in call to pair"
		if stop == nil || !stop.IsInternal || stop.Msg != wantMsg {
			t.Fatalf("stop = %+v, want internal %q", stop, wantMsg)
		}
	})
}

func TestScalarMutAcrossFrameGrowth(t *testing.T) {
	t.Parallel()
	src := `fn descend(x: mut i64, depth: i64) {
    if depth == 0 {
        x += 100
        return
    }
    x += 1
    descend(mut x, depth - 1)
}

fn main() {
    var x: i64 = 5
    descend(mut x, 200)
    print(x)
}
`
	out, stop, _ := runCollect(t, src)
	if stop != nil || out != "305\n" {
		t.Fatalf("out = %q, stop = %+v; want %q, nil", out, stop, "305\n")
	}
}

func TestScalarSizesAdjacent(t *testing.T) {
	t.Parallel()
	src := `type Count = distinct u16

fn bump(b: mut i8, c: mut i16, d: mut i32, e: mut i64) {
    b += 1
    c -= 2
    d += 3
    e -= 4
}

fn main() {
    var a: bool = true
    var b: i8 = -12
    var u1: u8 = 250
    var c: i16 = -3000
    var u2: u16 = 60000
    var d: i32 = -100000
    var u4: u32 = 4000000000
    var f4: f32 = 1.5
    var e: i64 = -900000000000
    var u8: u64 = 18000000000000000000
    var f8: f64 = 2.25
    var k: Count = 777
    bump(mut b, mut c, mut d, mut e)
    print(a)
    print(b)
    print(u1)
    print(c)
    print(u2)
    print(d)
    print(u4)
    print(f4)
    print(e)
    print(u8)
    print(f8)
    print(u16(k))
}
`
	out, stop, _ := runCollect(t, src)
	want := "true\n-11\n250\n-3002\n60000\n-99997\n4000000000\n1.5\n-900000000004\n18000000000000000000\n2.25\n777\n"
	if stop != nil || out != want {
		t.Fatalf("out = %q, stop = %+v; want %q, nil", out, stop, want)
	}
}

// TestScalarRecursionMemoryPerCall checks that a recursive function with 10
// i64 locals allocates one scalar block per call rather than a localSlot and
// memObj per local. Not parallel because runtime.ReadMemStats is process-wide.
func TestScalarRecursionMemoryPerCall(t *testing.T) {
	const depth = 1000
	const reps = 10
	const totalCalls = depth * reps
	src := fmt.Sprintf(`fn rec(n: i64) -> i64 {
    let a: i64 = n
    let b: i64 = a + 1
    let c: i64 = b + 1
    let d: i64 = c + 1
    let e: i64 = d + 1
    let f: i64 = e + 1
    let g: i64 = f + 1
    let h: i64 = g + 1
    let i: i64 = h + 1
    let j: i64 = i + 1
    if n <= 0 {
        return j
    }
    return rec(n - 1) + (j - a)
}

fn main() {
    var sum: i64 = 0
    for k in 0..%d {
        sum += rec(%d)
    }
    print(sum)
}
`, reps, depth)
	cp := mustCheck(t, src)
	opts := RunOptions{
		VirtualClock: true,
		WriteLine:    func([]byte) error { return nil },
	}
	// Warm up once before measuring.
	if stop := Run(cp, opts); stop != nil {
		t.Fatalf("warmup stop: %+v", stop)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if stop := Run(cp, opts); stop != nil {
		t.Fatalf("measured run stop: %+v", stop)
	}
	runtime.ReadMemStats(&after)

	bytesPerCall := float64(after.TotalAlloc-before.TotalAlloc) / float64(totalCalls)
	// Before sharing one block per call, 11 scalar locals allocated ~1000+
	// bytes/call (11 localSlots + 11 memObjs + 11 byte buffers). With one
	// scalar block per call, it is ~200 bytes/call.
	const maxBytesPerCall = 450.0
	if bytesPerCall > maxBytesPerCall {
		t.Fatalf("allocated %.1f bytes/call over %d calls, want <= %.1f", bytesPerCall, totalCalls, maxBytesPerCall)
	}
}
