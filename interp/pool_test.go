package interp

import (
	"bytes"
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"
)

func runPoolProg(t *testing.T, src string, startPoolsMade, startSlotGen uint32) (string, *StopError) {
	t.Helper()
	cp := mustCheck(t, src)
	var out bytes.Buffer
	stop, _ := runWithPoolState(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		},
	}, startPoolsMade, startSlotGen)
	return out.String(), stop
}

func TestPoolR0507ExhaustedIDs(t *testing.T) {
	t.Parallel()

	// Starting at MaxUint32-1: first alloc_pool gets id 4,294,967,295 and
	// succeeds; second alloc_pool stops with R0507 at alloc_pool (10.10, 11.2).
	src := `fn main() {
    arena world(64) {
        let a: Pool[i64] = alloc_pool(mut world, 0)
        print(a.rows.len)
        let b: Pool[i64] = alloc_pool(mut world, 0)
        print(b.rows.len)
    }
}
`
	out, stop := runPoolProg(t, src, math.MaxUint32-1, 1)
	if stop == nil {
		t.Fatalf("expected R0507 stop, got nil (stdout=%q)", out)
	}
	if stop.Code != "R0507" || stop.Pos.Line != 5 || stop.Pos.Col != 28 {
		t.Fatalf("got stop %s at %d:%d, want R0507 at 5:28", stop.Code, stop.Pos.Line, stop.Pos.Col)
	}
	if out != "0\n" {
		t.Fatalf("got stdout %q, want %q", out, "0\n")
	}

	// Pool ids are never reused after an arena closes (10.10).
	srcAcrossArenas := `fn main() {
    arena first(64) {
        let a: Pool[i64] = alloc_pool(mut first, 0)
        print(a.rows.len)
    }
    arena second(64) {
        let b: Pool[i64] = alloc_pool(mut second, 0)
        print(b.rows.len)
    }
}
`
	out, stop = runPoolProg(t, srcAcrossArenas, math.MaxUint32-1, 1)
	if stop == nil || stop.Code != "R0507" || stop.Pos.Line != 7 || stop.Pos.Col != 28 {
		t.Fatalf("got stop %v, want R0507 at 7:28", stop)
	}
	if out != "0\n" {
		t.Fatalf("got stdout %q, want %q", out, "0\n")
	}
}

func TestPoolAllocCheckOrderBeforeR0507(t *testing.T) {
	t.Parallel()

	// 10.10: R0501 (negative capacity) is checked before R0507.
	srcNeg := `fn main() {
    arena world(64) {
        let p: Pool[i64] = alloc_pool(mut world, -1)
        print(p.rows.len)
    }
}
`
	_, stop := runPoolProg(t, srcNeg, math.MaxUint32, 1)
	if stop == nil || stop.Code != "R0501" || stop.Pos.Line != 3 || stop.Pos.Col != 28 {
		t.Fatalf("got stop %v, want R0501 at 3:28", stop)
	}

	// 10.10: R0503 (out of arena space) is checked before R0507.
	srcSmall := `fn main() {
    arena world(16) {
        let p: Pool[i64] = alloc_pool(mut world, 1)
        print(p.rows.len)
    }
}
`
	_, stop = runPoolProg(t, srcSmall, math.MaxUint32, 1)
	if stop == nil || stop.Code != "R0503" || stop.Pos.Line != 3 || stop.Pos.Col != 28 {
		t.Fatalf("got stop %v, want R0503 at 3:28", stop)
	}

	// 10.10, 11.2: with used=1 in arena(1), rounding slotStart to 8 exceeds
	// capacity, but negative n still stops with R0501 before R0503 and R0507.
	srcNegUnaligned := `fn main() {
    arena world(1) {
        let pad: []u8 = alloc_zeroed(mut world, 1)
        let p: Pool[i64] = alloc_pool(mut world, -1)
        print(pad.len + p.rows.len)
    }
}
`
	_, stop = runPoolProg(t, srcNegUnaligned, math.MaxUint32, 1)
	if stop == nil || stop.Code != "R0501" || stop.Pos.Line != 4 || stop.Pos.Col != 28 {
		t.Fatalf("got stop %v, want R0501 at 4:28", stop)
	}

	// 10.10: when R0507 fires, arena.used must not have advanced.
	ar := &arenaObj{capacity: 128, used: 7, mem: &memObj{buf: make([]byte, 128)}}
	ev := &evaluator{poolsMade: math.MaxUint32}
	var gotStop *StopError
	func() {
		defer func() {
			if r := recover(); r != nil {
				if se, ok := r.(*StopError); ok {
					gotStop = se
					return
				}
				panic(r)
			}
		}()
		ev.allocPool(ar, 2, TypeI64, Pos{Line: 1, Col: 1})
	}()
	if gotStop == nil || gotStop.Code != "R0507" {
		t.Fatalf("got stop %v, want R0507", gotStop)
	}
	if ar.used != 7 {
		t.Fatalf("ar.used advanced to %d on R0507, want 7", ar.used)
	}
}

func TestPoolRetiredSlotSingleCapacity(t *testing.T) {
	t.Parallel()

	// Start generation at MaxUint32-2 (4,294,967,293):
	// - 1st insert: gen 4,294,967,293; remove -> gen 4,294,967,294 (freed)
	// - 2nd insert: gen 4,294,967,294; set works; remove -> gen 4,294,967,295 (retired)
	// - stale get/set/remove return None; rows.len is 0
	// - 3rd insert stops with R0506 because the only slot is retired (10.10).
	src := `fn show(o: Option[i64]) {
    match o {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    arena world(64) {
        var p: Pool[i64] = alloc_pool(mut world, 1)
        let h1 = insert(mut p, 10)
        show(remove(mut p, h1))
        let h2 = insert(mut p, 20)
        assert(h1 != h2)
        assert(handle_at(p, 0) == h2)
        show(get(p, h1))
        show(set(mut p, h2, 30))
        show(remove(mut p, h2))
        show(get(p, h2))
        show(set(mut p, h2, 40))
        show(remove(mut p, h2))
        print(p.rows.len)
        let h3 = insert(mut p, 50)
        print(p.rows.len)
    }
}
`
	out, stop := runPoolProg(t, src, 0, math.MaxUint32-2)
	if stop == nil || stop.Code != "R0506" || stop.Pos.Line != 27 || stop.Pos.Col != 18 {
		t.Fatalf("got stop %v, want R0506 at 27:18 (stdout=%q)", stop, out)
	}
	wantOut := strings.Join([]string{"10", "-1", "20", "30", "-1", "-1", "-1", "0"}, "\n") + "\n"
	if out != wantOut {
		t.Fatalf("got stdout %q, want %q", out, wantOut)
	}
}

func TestPoolRetiredSlotSkippedForFreshSlot(t *testing.T) {
	t.Parallel()

	// Start generation at MaxUint32-1 (4,294,967,294) in a capacity-2 pool:
	// - 1st insert takes slot 0; remove retires slot 0 (gen becomes 4,294,967,295)
	// - 2nd insert must skip retired slot 0 and take fresh slot 1
	// - 3rd insert must stop with R0506 (slot 0 retired, slot 1 live).
	src := `fn main() {
    arena world(128) {
        var p: Pool[i64] = alloc_pool(mut world, 2)
        let h0 = insert(mut p, 100)
        match remove(mut p, h0) {
            Some(v) {
                print(v)
            }
            None {}
        }
        let h1 = insert(mut p, 200)
        assert(h1 != h0)
        assert(handle_at(p, 0) == h1)
        print(p.rows[0])
        let h2 = insert(mut p, 300)
        print(p.rows.len)
    }
}
`
	out, stop := runPoolProg(t, src, 0, math.MaxUint32-1)
	if stop == nil || stop.Code != "R0506" || stop.Pos.Line != 15 || stop.Pos.Col != 18 {
		t.Fatalf("got stop %v, want R0506 at 15:18 (stdout=%q)", stop, out)
	}
	if out != "100\n200\n" {
		t.Fatalf("got stdout %q, want %q", out, "100\n200\n")
	}
}

func TestPoolTypesLayoutAndFrameCost(t *testing.T) {
	t.Parallel()

	src := `struct Body {
    life: i64
    parent: Option[Handle[Body]]
}

struct World {
    flag: u8
    bodies: Pool[Body]
    score: i64
}

fn use_pool(w: mut World) -> i64 {
    let h = insert(mut w.bodies, Body{life: 1, parent: None})
    let n = w.bodies.rows.len
    return n + w.score
}

fn main() {}
`
	cp := mustCheck(t, src)
	var bodyTyp, worldTyp *Type
	for _, sd := range cp.Program.Structs {
		switch sd.Name {
		case "Body":
			bodyTyp = sd.Resolved
		case "World":
			worldTyp = sd.Resolved
		}
	}
	// Body: life (i64, off 0, size 8), parent (Option[Handle[Body]]: tag 4 + handle 12 = 16, align 4, off 8). Total 24, align 8.
	if bodyTyp.Size != 24 || bodyTyp.Align != 8 {
		t.Fatalf("Body layout = (%d, %d), want (24, 8)", bodyTyp.Size, bodyTyp.Align)
	}
	// World: flag (u8, off 0, size 1), bodies (Pool, off 8, size 40, align 8), score (i64, off 48, size 8). Total 56, align 8.
	if worldTyp.Size != 56 || worldTyp.Align != 8 || !worldTyp.IsPoolStruct {
		t.Fatalf("World layout = (%d, %d, isPoolStruct=%v), want (56, 8, true)", worldTyp.Size, worldTyp.Align, worldTyp.IsPoolStruct)
	}
	if worldTyp.Fields[1].Offset != 8 || worldTyp.Fields[2].Offset != 48 {
		t.Fatalf("World field offsets = (%d, %d, %d), want (0, 8, 48)",
			worldTyp.Fields[0].Offset, worldTyp.Fields[1].Offset, worldTyp.Fields[2].Offset)
	}
	var usePool *FnDecl
	for _, fn := range cp.Program.Funcs {
		if fn.Name == "use_pool" {
			usePool = fn
			break
		}
	}
	if usePool == nil {
		t.Fatalf("function use_pool not found")
	}
	// 11.3: 256 + param w(16) + ret i64(8) + let h(12) + let n(8)
	// + insert(12) + mut w.bodies(16) + Body{...}(24) + 1(8) + None(16)
	// + w.bodies.rows.len(8) + (n + w.score)(8) + n(8) + w.score(8) = 408.
	if usePool.FrameCost != 408 {
		t.Fatalf("cost(use_pool) = %d, want 408", usePool.FrameCost)
	}
}

func TestPoolFreeSlotLIFOOrder(t *testing.T) {
	t.Parallel()

	// Verify 10.10 directly through poolObj.insert/remove: insert takes the
	// most recently freed slot first (LIFO), then the lowest never-used slot.
	ar := &arenaObj{capacity: 256}
	ar.mem = &memObj{arena: ar, buf: make([]byte, 256)}
	ev := &evaluator{}
	p := ev.allocPool(ar, 4, TypeI64, Pos{Line: 1, Col: 1})
	optI64 := NewOptionType(TypeI64)
	pos := Pos{Line: 1, Col: 1}

	h0 := p.insert(Value{u: 10}, pos)
	h1 := p.insert(Value{u: 20}, pos)
	h2 := p.insert(Value{u: 30}, pos)
	_, s0, g0 := unpackHandle(h0)
	_, s1, g1 := unpackHandle(h1)
	_, s2, g2 := unpackHandle(h2)
	if s0 != 0 || g0 != 1 || s1 != 1 || g1 != 1 || s2 != 2 || g2 != 1 {
		t.Fatalf("initial slots = (%d,%d), (%d,%d), (%d,%d)", s0, g0, s1, g1, s2, g2)
	}
	p.remove(h0, optI64) // freeStack: [0]
	p.remove(h1, optI64) // freeStack: [0, 1]

	_, s3, g3 := unpackHandle(p.insert(Value{u: 40}, pos)) // slot 1, gen 2 (most recently freed)
	_, s4, g4 := unpackHandle(p.insert(Value{u: 50}, pos)) // slot 0, gen 2 (next most recently freed)
	_, s5, g5 := unpackHandle(p.insert(Value{u: 60}, pos)) // slot 3, gen 1 (lowest never used)
	if s3 != 1 || g3 != 2 || s4 != 0 || g4 != 2 || s5 != 3 || g5 != 1 {
		t.Fatalf("reused/fresh slots = (%d,%d), (%d,%d), (%d,%d); want (1,2), (0,2), (3,1)", s3, g3, s4, g4, s5, g5)
	}
}

func checkErr(t *testing.T, src string) string {
	t.Helper()
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = Check(prog)
	if err == nil {
		t.Fatalf("Check succeeded, want error")
	}
	return err.Error()
}

func TestPoolRowsUnknownExpectedTypeAndE4029(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		src      string
		wantCode string
		wantPos  string
	}{
		{
			name: "array_lit_non_array_expected",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: i32 = [bodies.rows]
    }
}
`,
			wantCode: "E4001",
			wantPos:  "8:22",
		},
		{
			name: "array_lit_wrong_length_expected",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: [2]i32 = [bodies.rows]
    }
}
`,
			wantCode: "E4018",
			wantPos:  "8:25",
		},
		{
			name: "assign_immutable_local",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: i64 = 1
        x = bodies.rows
    }
}
`,
			wantCode: "E5003",
			wantPos:  "9:9",
		},
		{
			name: "assign_immutable_global",
			src: `struct Body {
    life: i64
}

let g: i64 = 1

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        g = bodies.rows
    }
}
`,
			wantCode: "E5003",
			wantPos:  "10:9",
		},
		{
			name: "assign_whole_view",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        var s: []i64 = alloc_zeroed(mut storage, 1)
        s = bodies.rows
    }
}
`,
			wantCode: "E5003",
			wantPos:  "9:9",
		},
		{
			name: "return_in_void_fn",
			src: `struct Body {
    life: i64
}

fn show(bodies: ref Pool[Body]) {
    return bodies.rows
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        show(bodies)
    }
}
`,
			wantCode: "E4016",
			wantPos:  "6:5",
		},
		{
			name: "return_in_main",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        return bodies.rows
    }
}
`,
			wantCode: "E4016",
			wantPos:  "8:9",
		},
		{
			name: "struct_lit_wrong_field_name",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let b = Body{other: bodies.rows}
    }
}
`,
			wantCode: "E4008",
			wantPos:  "8:17",
		},
		{
			name: "some_wrong_expected_type",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: i32 = Some(bodies.rows)
    }
}
`,
			wantCode: "E4001",
			wantPos:  "8:22",
		},
		{
			name: "ok_no_expected_type",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x = Ok(bodies.rows)
    }
}
`,
			wantCode: "E4009",
			wantPos:  "8:17",
		},
		{
			name: "filled_wrong_expected_type",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: i32 = filled(bodies.rows)
    }
}
`,
			wantCode: "E4001",
			wantPos:  "8:22",
		},
		{
			name: "checked_add_wrong_expected_type",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: i32 = checked_add(bodies.rows, 1)
    }
}
`,
			wantCode: "E4001",
			wantPos:  "8:22",
		},
		{
			name: "ok_or_wrong_expected_type",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: i32 = ok_or(bodies.rows, 1)
    }
}
`,
			wantCode: "E4001",
			wantPos:  "8:22",
		},
		{
			name: "call_wrong_mut",
			src: `struct Body {
    life: i64
}

fn take(x: i64) {}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        take(mut bodies.rows)
    }
}
`,
			wantCode: "E4021",
			wantPos:  "10:14",
		},
		{
			name: "rows_assign_to_mutable_is_e4029",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        var x: i64 = 1
        x = bodies.rows
    }
}
`,
			wantCode: "E4029",
			wantPos:  "9:20",
		},
		{
			name: "rows_return_in_typed_fn_is_e4029",
			src: `struct Body {
    life: i64
}

fn show(bodies: ref Pool[Body]) -> i64 {
    return bodies.rows
}

fn main() {}
`,
			wantCode: "E4029",
			wantPos:  "6:19",
		},
		{
			name: "rows_in_untyped_array_lit_is_e4029",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x = [bodies.rows]
    }
}
`,
			wantCode: "E4029",
			wantPos:  "8:25",
		},
		{
			name: "rows_field_is_e4029",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        print(bodies.rows.cap)
    }
}
`,
			wantCode: "E4029",
			wantPos:  "8:22",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			msg := checkErr(t, tc.src)
			if !strings.Contains(msg, tc.wantCode) || !strings.Contains(msg, "at "+tc.wantPos) {
				t.Fatalf("got error %q, want %s at %s", msg, tc.wantCode, tc.wantPos)
			}
		})
	}
}

func TestSelectNonValueDiagnostics(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		src      string
		wantCode string
		wantPos  string
	}{
		{
			name: "pool_place_no_expected",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x = select(true, bodies, alloc_pool(mut storage, 4))
    }
}
`,
			wantCode: "E6003",
			wantPos:  "8:30",
		},
		{
			name: "paren_pool_place_no_expected",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x = select(true, (bodies), alloc_pool(mut storage, 4))
    }
}
`,
			wantCode: "E6003",
			wantPos:  "8:31",
		},
		{
			name: "pool_struct_place_no_expected",
			src: `struct Body {
    life: i64
}

struct World {
    bodies: Pool[Body]
}

fn main() {
    arena storage(256) {
        var w = World{bodies: alloc_pool(mut storage, 4)}
        let x = select(true, w, w)
    }
}
`,
			wantCode: "E6003",
			wantPos:  "12:30",
		},
		{
			name: "arena_place_no_expected",
			src: `fn main() {
    arena storage(256) {
        let x = select(true, storage, storage)
    }
}
`,
			wantCode: "E6003",
			wantPos:  "3:30",
		},
		{
			name: "str_lit_and_place_no_expected",
			src: `fn main() {
    let s = "b"
    let x = select(true, "a", s)
}
`,
			wantCode: "E6003",
			wantPos:  "3:31",
		},
		{
			name: "str_lits_no_expected",
			src: `fn main() {
    let x = select(true, "a", "b")
}
`,
			wantCode: "E4001",
			wantPos:  "2:26",
		},
		{
			name: "select_mismatched_pool_second",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let n: i64 = 1
        let x = select(true, n, bodies)
    }
}
`,
			wantCode: "E4001",
			wantPos:  "9:33",
		},
		{
			name: "select_expected_non_value",
			src: `struct Body {
    life: i64
}

fn main() {
    arena storage(256) {
        var bodies: Pool[Body] = alloc_pool(mut storage, 4)
        let x: Pool[Body] = select(true, bodies, bodies)
    }
}
`,
			wantCode: "E4001",
			wantPos:  "8:29",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			msg := checkErr(t, tc.src)
			if !strings.Contains(msg, tc.wantCode) || !strings.Contains(msg, "at "+tc.wantPos) {
				t.Fatalf("got error %q, want %s at %s", msg, tc.wantCode, tc.wantPos)
			}
		})
	}
}

func TestSelectMismatchedLiteralsRejected(t *testing.T) {
	t.Parallel()
	src := `fn main() {
    let x = select(true, 1, 2.0)
}
`
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = Check(prog)
	const wantErr = "unexpected float literal type kind"
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("Check error = %v, want substring %q", err, wantErr)
	}
}

func TestClosedArenaDropsPoolMemoryDuringRecursion(t *testing.T) {
	useStandardGC(t)
	const (
		depth     = 8
		poolCap   = 1048576
		fillCount = 262144
		arenaCap  = 16 * 1024 * 1024
	)
	src := fmt.Sprintf(`struct Holder {
    p: Pool[u8]
}

fn rec(n: i64) {
    if n == 0 {
        print(0)
        return
    }
    arena a(%d) {
        var h = Holder{p: alloc_pool(mut a, %d)}
        for i in 0..%d {
            let item = insert(mut h.p, u8(i & 255))
        }
    }
    rec(n - 1)
}

fn main() {
    rec(%d)
}
`, arenaCap, poolCap, fillCount, depth)

	cp := mustCheck(t, src)
	runtime.GC()
	runtime.GC()
	var before, atLeaf runtime.MemStats
	runtime.ReadMemStats(&before)

	var writes [][]byte
	stop := Run(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			writes = append(writes, append([]byte(nil), b...))
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&atLeaf)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if len(writes) != 1 || string(writes[0]) != "0\n" {
		t.Fatalf("got writes=%q, want [\"0\\n\"]", writes)
	}
	var delta uint64
	if atLeaf.HeapAlloc > before.HeapAlloc {
		delta = atLeaf.HeapAlloc - before.HeapAlloc
	}
	t.Logf("recursion HeapAlloc: before=%d atLeaf=%d delta=%d", before.HeapAlloc, atLeaf.HeapAlloc, delta)
	const maxRetained = 12 * 1024 * 1024
	if delta > maxRetained {
		t.Fatalf("closed arenas retained pool memory: HeapAlloc=%d (before=%d, delta=%d), want delta <= %d",
			atLeaf.HeapAlloc, before.HeapAlloc, delta, maxRetained)
	}
}

func TestPoolLargeCapLazySlots(t *testing.T) {
	useStandardGC(t)
	const (
		poolCap  = 1048576
		arenaCap = 16 * 1024 * 1024
	)
	src := fmt.Sprintf(`fn main() {
    arena a(%d) {
        var p: Pool[u8] = alloc_pool(mut a, %d)
        let h0 = insert(mut p, u8(11))
        let h1 = insert(mut p, u8(22))
        print(p.rows.len)
        match get(p, h0) {
            Some(v) {
                assert(v == u8(11))
            }
            None {
                assert(false)
            }
        }
        match get(p, h1) {
            Some(v) {
                assert(v == u8(22))
            }
            None {
                assert(false)
            }
        }
    }
}
`, arenaCap, poolCap)

	cp := mustCheck(t, src)
	runtime.GC()
	runtime.GC()
	var before, atPrint runtime.MemStats
	runtime.ReadMemStats(&before)

	var writes [][]byte
	stop := Run(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			writes = append(writes, append([]byte(nil), b...))
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&atPrint)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if len(writes) != 1 || string(writes[0]) != "2\n" {
		t.Fatalf("got writes=%q, want [\"2\\n\"]", writes)
	}
	var delta uint64
	if atPrint.HeapAlloc > before.HeapAlloc {
		delta = atPrint.HeapAlloc - before.HeapAlloc
	}
	totalDelta := atPrint.TotalAlloc - before.TotalAlloc
	const maxAlloc = 2 * 1024 * 1024
	if delta > maxAlloc || totalDelta > maxAlloc {
		t.Fatalf("large pool allocated for unused slots: HeapAlloc delta=%d, TotalAlloc delta=%d, want <= %d",
			delta, totalDelta, maxAlloc)
	}
}

func TestPoolSlotOrderAndGenerationsPastFirstUse(t *testing.T) {
	t.Parallel()

	ar := &arenaObj{capacity: 256}
	ar.mem = &memObj{arena: ar, buf: make([]byte, 256)}
	ev := &evaluator{}
	p := ev.allocPool(ar, 5, TypeI64, Pos{Line: 1, Col: 1})
	optI64 := NewOptionType(TypeI64)
	pos := Pos{Line: 1, Col: 1}

	insertWant := func(val uint64, wantSlot, wantGen uint32) Value {
		t.Helper()
		h := p.insert(Value{u: val}, pos)
		_, s, g := unpackHandle(h)
		if s != wantSlot || g != wantGen {
			t.Fatalf("insert(%d) = (slot=%d, gen=%d), want (%d, %d)", val, s, g, wantSlot, wantGen)
		}
		return h
	}

	// Interleave removals and insertions before all 5 slots have been used once.
	h0 := insertWant(10, 0, 1)
	h1 := insertWant(20, 1, 1)
	p.remove(h0, optI64) // free: [0], slot 0 gen=2
	h0b := insertWant(30, 0, 2)
	h2 := insertWant(40, 2, 1)
	p.remove(h2, optI64) // free: [2], slot 2 gen=2
	p.remove(h1, optI64) // free: [2, 1], slot 1 gen=2
	h1b := insertWant(50, 1, 2)
	h2b := insertWant(60, 2, 2)
	h3 := insertWant(70, 3, 1)
	h4 := insertWant(80, 4, 1) // all 5 slots have now been used at least once

	// Pool is now full; further insertions must stop with R0506.
	func() {
		defer func() {
			r := recover()
			se, ok := r.(*StopError)
			if !ok || se.Code != "R0506" {
				t.Fatalf("insert into full pool recovered %v, want R0506", r)
			}
		}()
		p.insert(Value{u: 999}, pos)
	}()

	// Continue removing and inserting past the first use of every slot.
	p.remove(h3, optI64)  // free: [3], slot 3 gen=2
	p.remove(h0b, optI64) // free: [3, 0], slot 0 gen=3
	p.remove(h4, optI64)  // free: [3, 0, 4], slot 4 gen=2
	h4b := insertWant(90, 4, 2)
	p.remove(h2b, optI64) // free: [3, 0, 2], slot 2 gen=3
	h2c := insertWant(100, 2, 3)
	h0c := insertWant(110, 0, 3)
	h3b := insertWant(120, 3, 2)

	// Stale handles must not resolve.
	for _, stale := range []Value{h0, h1, h2, h0b, h2b, h3, h4} {
		if _, _, ok := p.lookupHandle(stale); ok {
			t.Fatalf("stale handle unexpectedly resolved")
		}
	}

	// All 5 live handles must resolve to their stored values and consistent rowToSlot entries.
	wantLive := []struct {
		h   Value
		val uint64
	}{
		{h1b, 50},
		{h4b, 90},
		{h2c, 100},
		{h0c, 110},
		{h3b, 120},
	}
	if p.length != 5 {
		t.Fatalf("p.length = %d, want 5", p.length)
	}
	for _, tc := range wantLive {
		row, slot, ok := p.lookupHandle(tc.h)
		if !ok {
			t.Fatalf("live handle for %d did not resolve", tc.val)
		}
		if p.rowToSlot[row] != slot {
			t.Fatalf("rowToSlot[%d] = %d, want %d", row, p.rowToSlot[row], slot)
		}
		got := p.readRow(row).u
		if got != tc.val {
			t.Fatalf("row %d value = %d, want %d", row, got, tc.val)
		}
	}
}

func TestOpenArenaDropsOutOfScopePools(t *testing.T) {
	useStandardGC(t)
	// Rule 10.10 & 20: each Pool[u8] of capacity n reserves align8(n*12) bytes
	// for its slot table and n bytes for its rows, with the next pool starting
	// at an 8-byte boundary. For n = 1024, both n*12 (12288) and n (1024) are
	// multiples of 8, so each pool takes 13312 bytes in the arena.
	const maxRetained = 8 * 1024 * 1024

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "below_threshold",
			src: fmt.Sprintf(`fn main() {
    arena a(%d) {
        for i in 0..%d {
            var p: Pool[u8] = alloc_pool(mut a, 1)
            let h = insert(mut p, u8(i & 255))
        }
        print(1)
    }
}
`, 16*1024*1024, 400000),
		},
		{
			name: "above_threshold",
			src: fmt.Sprintf(`fn main() {
    arena a(%d) {
        for i in 0..%d {
            var p: Pool[u8] = alloc_pool(mut a, %d)
            for j in 0..%d {
                let h = insert(mut p, u8(j & 255))
            }
        }
        print(1)
    }
}
`, 2000*(1024*12+1024), 2000, 1024, 1024),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cp := mustCheck(t, tc.src)
			runtime.GC()
			runtime.GC()
			var before, atPrint runtime.MemStats
			runtime.ReadMemStats(&before)

			var writes [][]byte
			stop := Run(cp, RunOptions{
				VirtualClock: true,
				WriteLine: func(b []byte) error {
					writes = append(writes, append([]byte(nil), b...))
					runtime.GC()
					runtime.GC()
					runtime.ReadMemStats(&atPrint)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if len(writes) != 1 || string(writes[0]) != "1\n" {
				t.Fatalf("got writes=%q, want [\"1\\n\"]", writes)
			}
			var delta uint64
			if atPrint.HeapAlloc > before.HeapAlloc {
				delta = atPrint.HeapAlloc - before.HeapAlloc
			}
			t.Logf("open arena %s HeapAlloc: before=%d atPrint=%d delta=%d", tc.name, before.HeapAlloc, atPrint.HeapAlloc, delta)
			if delta > maxRetained {
				t.Fatalf("open arena retained out-of-scope pools (%s): HeapAlloc=%d (before=%d, delta=%d), want delta <= %d",
					tc.name, atPrint.HeapAlloc, before.HeapAlloc, delta, maxRetained)
			}
		})
	}
}
