package interp

import (
	"bytes"
	"math"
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
