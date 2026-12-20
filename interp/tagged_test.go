package interp

import (
	"fmt"
	"strings"
	"testing"
)

// catchStop runs f and returns the *StopError it panics with, or nil.
func catchStop(f func()) (stop *StopError) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*StopError)
			if !ok {
				panic(r)
			}
			stop = se
		}
	}()
	f()
	return nil
}

// mustPanic fails unless f panics.
func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: no panic", name)
		}
	}()
	f()
}

func TestBuiltinTable(t *testing.T) {
	t.Parallel()
	for k := CallPrint; k <= CallSaturatingMul; k++ {
		if k == CallConv || k == CallUser {
			continue
		}
		info, ok := builtinTable[k]
		if !ok {
			t.Errorf("CallKind %d has no entry", k)
			continue
		}
		if builtinByName[info.name] != k {
			t.Errorf("%s: name maps to %d, want %d", info.name, builtinByName[info.name], k)
		}
	}
	if len(builtinByName) != len(builtinTable) {
		t.Errorf("%d names for %d built-ins", len(builtinByName), len(builtinTable))
	}

	cp := mustCheck(t, `fn main() {
    arena a(64) {
        var l: List[u8] = alloc_list(mut a, 4)
        append(mut l, 1)
        let s = copy_string(mut a, l)
        print(s)
        print(1)
        let arr: [2]i32 = [1, 2]
        let c = copy(arr)
        print(is_utf8([104, 105]))
        clear(mut l)
    }
}
`)
	body := cp.Main.Body.Stmts[0].(*ArenaStmt).Body.Stmts
	callOf := func(st Stmt) *CallExpr {
		switch s := st.(type) {
		case *LetDecl:
			return s.Init.(*CallExpr)
		case *CallStmt:
			return s.Call
		default:
			t.Fatalf("unexpected statement %T", st)
			return nil
		}
	}
	isUTF8 := callOf(body[7]).Args[0].(*CallExpr)
	cases := []struct {
		call  *CallExpr
		modes []argMode
	}{
		{callOf(body[0]), []argMode{argMut, argValue}},
		{callOf(body[1]), []argMode{argMut, argValue}},
		{callOf(body[2]), []argMode{argMut, argRef}},
		{callOf(body[3]), []argMode{argRef}},
		{callOf(body[4]), []argMode{argValue}},
		{callOf(body[6]), []argMode{argPlaceRead}},
		{isUTF8, []argMode{argRef}},
		{callOf(body[8]), []argMode{argMut}},
	}
	for _, tc := range cases {
		for i, want := range tc.modes {
			if got := callArgMode(tc.call, i); got != want {
				t.Errorf("%s argument %d: mode %d, want %d", tc.call.Name, i, got, want)
			}
			p := builtinArg(tc.call, i)
			if (p.mode == argMut || p.mode == argRef) && p.typ == nil {
				t.Errorf("%s argument %d: borrowed without a type", tc.call.Name, i)
			}
		}
	}
	if p := builtinArg(callOf(body[2]), 1); p.typ.Kind != TySlice || p.typ.Elem != TypeU8 {
		t.Errorf("copy_string takes its bytes as %v, want ref []u8", p.typ)
	}
	if p := builtinArg(callOf(body[1]), 0); p.typ.Kind != TyList {
		t.Errorf("append takes its list as %v, want its own type", p.typ)
	}
}

func TestTaggedLayout(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name              string
		typ               *Type
		size, align, poff int64
	}{
		{"Option[u8]", NewOptionType(TypeU8), 8, 4, 4},
		{"Option[f64]", NewOptionType(TypeF64), 16, 8, 8},
		{"Result[u8, i64]", NewResultType(TypeU8, TypeI64), 16, 8, 8},
		{"Result[i64, bool]", NewResultType(TypeI64, TypeBool), 16, 8, 8},
		{"no payload", NewUnionType("U", []UnionCase{{Name: "A"}, {Name: "B"}, {Name: "C"}}), 4, 4, 4},
		{"[0]i64 payload", NewUnionType("U", []UnionCase{{Name: "A", Payload: NewArrayType(TypeI64, 0)}}), 8, 4, 4},
		{"[3]u8 and u16", NewUnionType("U", []UnionCase{{Name: "A", Payload: NewArrayType(TypeU8, 3)}, {Name: "B", Payload: TypeU16}}), 8, 4, 4},
		{"Option[Option[u8]]", NewOptionType(NewOptionType(TypeU8)), 12, 4, 4},
		{"distinct f32", NewDistinctType("Meters", TypeF32), 4, 4, 0},
	}
	for _, tc := range cases {
		if tc.typ.Size != tc.size || tc.typ.Align != tc.align || tc.typ.PayloadOff != tc.poff {
			t.Errorf("%s: size %d align %d payload at %d, want %d, %d, %d",
				tc.name, tc.typ.Size, tc.typ.Align, tc.typ.PayloadOff, tc.size, tc.align, tc.poff)
		}
	}

	cp := mustCheck(t, `struct Pair {
    a: u8
    b: Shape
}

union Shape {
    Circle(f32)
    Box(Size)
    Nothing
}

struct Size {
    w: i16
    h: i16
    d: i16
}

type Flag = distinct bool

fn main() {}
`)
	shape := cp.Program.Unions[0].Resolved
	if shape.Size != 12 || shape.Align != 4 || shape.PayloadOff != 4 || shape.Cases[1].Payload.Size != 6 {
		t.Errorf("Shape: size %d align %d payload at %d, want 12, 4, 4", shape.Size, shape.Align, shape.PayloadOff)
	}
	pair := cp.Program.Structs[0].Resolved
	if pair.Size != 16 || pair.Fields[1].Offset != 4 {
		t.Errorf("Pair: size %d, b at %d, want 16 and 4", pair.Size, pair.Fields[1].Offset)
	}
	flag := cp.Program.Distincts[0].Resolved
	if flag.Size != 1 || flag.Prim() != TypeBool || flag.storage() != storeScalar {
		t.Errorf("Flag: size %d, base %v", flag.Size, flag.Prim())
	}
}

// TestStorageIsNotTheType checks that how a value is held follows from its
// type only through storage(): distinct types are held as their base type,
// unions, Option and Result as bytes.
func TestStorageIsNotTheType(t *testing.T) {
	t.Parallel()
	cases := []struct {
		typ  *Type
		want storage
	}{
		{TypeI8, storeScalar},
		{TypeF64, storeScalar},
		{TypeBool, storeScalar},
		{NewDistinctType("Count", TypeU8), storeScalar},
		{NewArrayType(TypeI32, 2), storeBytes},
		{ComputeStructLayout("P", []StructField{{Name: "x", Type: TypeI32}}), storeBytes},
		{NewOptionType(TypeI64), storeBytes},
		{NewResultType(TypeI64, TypeBool), storeBytes},
		{NewUnionType("U", []UnionCase{{Name: "A"}}), storeBytes},
		{NewSliceType(TypeU8), storeRef},
		{NewListType(TypeU8), storeRef},
		{TypeStr, storeRef},
		{TypeArena, storeRef},
	}
	for _, tc := range cases {
		if got := tc.typ.storage(); got != tc.want {
			t.Errorf("kind %d: storage %d, want %d", tc.typ.Kind, got, tc.want)
		}
	}

	// A signed distinct type is sign-extended like its base type.
	small := NewDistinctType("Small", TypeI8)
	buf := make([]byte, 1)
	writeVal(buf, 0, small, Value{u: uint64(0xFFFFFFFFFFFFFFFE)})
	if v := readVal(buf, 0, small); int64(v.u) != -2 {
		t.Errorf("Small(-2) reads back as %d", int64(v.u))
	}
	// A union value round-trips through memory with its payload.
	opt := NewOptionType(TypeI16)
	mem := make([]byte, opt.Size+3)
	writeVal(mem, 3, opt, makeCase(opt, 1, Value{u: uint64(0xFFFFFFFFFFFF8000)}))
	got := readVal(mem, 3, opt).bytes()
	if caseTag(opt, got) != 1 || int64(payloadOf(opt, 1, got).u) != -32768 {
		t.Errorf("Some(-32768) reads back as %v", got)
	}
	if z := zeroVal(opt).bytes(); len(z) != int(opt.Size) || caseTag(opt, z) != 0 {
		t.Errorf("zero Option is %v, want None", z)
	}
}

func TestUnexpectedKindFailsLoudly(t *testing.T) {
	t.Parallel()
	bad := &Type{Kind: TypeKind(99), Size: 4, Align: 4}
	buf := make([]byte, 16)
	ev := &evaluator{}
	mustPanic(t, "storage", func() { bad.storage() })
	mustPanic(t, "IsSigned", func() { bad.IsSigned() })
	mustPanic(t, "IsFloat", func() { bad.IsFloat() })
	mustPanic(t, "IsView", func() { bad.IsView() })
	mustPanic(t, "IsTagged", func() { bad.IsTagged() })
	mustPanic(t, "readVal", func() { readVal(buf, 0, bad) })
	mustPanic(t, "writeVal", func() { writeVal(buf, 0, bad, Value{}) })
	mustPanic(t, "zeroVal", func() { zeroVal(bad) })
	mustPanic(t, "newValueSlot", func() { ev.newValueSlot(bad, Value{}) })
	mustPanic(t, "newUninitSlot", func() { ev.newUninitSlot(bad) })
	mustPanic(t, "distinct of bad", func() { NewDistinctType("D", bad).storage() })

	// Kinds that are known but have no bytes are not stored as none.
	mustPanic(t, "readVal str", func() { readVal(buf, 0, TypeStr) })
	mustPanic(t, "writeVal arena", func() { writeVal(buf, 0, TypeArena, Value{}) })
	mustPanic(t, "zeroVal slice", func() { zeroVal(NewSliceType(TypeU8)) })
	// A value of the wrong size is never stored as a composite.
	mustPanic(t, "writeVal short", func() { writeVal(buf, 0, NewOptionType(TypeI64), Value{ref: make([]byte, 8)}) })
	mustPanic(t, "writeVal scalar as bytes", func() { writeVal(buf, 0, NewArrayType(TypeU8, 2), Value{u: 1}) })
	// A call of a kind that is not a built-in is not lowered, even without
	// arguments.
	mustPanic(t, "lowerCall unknown kind", func() {
		lowerExpr(&CallExpr{Name: "nothing", Kind: CallKind(250)})
	})
}

func TestTaggedFrameCosts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		fn   string
		want int64
	}{
		{
			name: "match_subject_and_payload",
			// Shape: 8 bytes. 256 + s(8) + ret(4) + subject s(8) + r(4)
			// + return r(4) + return 0.0(4)
			src: `union Shape {
    Circle(f32)
    Nothing
}

fn f(s: Shape) -> f32 {
    match s {
        Shape.Circle(r) {
            return r
        }
        Shape.Nothing {}
    }
    return 0.0
}

fn main() {}
`,
			fn:   "f",
			want: 256 + 8 + 4 + 8 + 4 + 4 + 4,
		},
		{
			name: "arm_without_payload_name",
			// 256 + let s(8) + Shape.Nothing(8) + subject s(8)
			src: `union Shape {
    Circle(f32)
    Nothing
}

fn main() {
    let s = Shape.Nothing
    match s {
        Shape.Circle(r) {}
        Shape.Nothing {}
    }
}
`,
			fn:   "main",
			want: 256 + 8 + 8 + 8 + 4,
		},
		{
			name: "option_result_ok_or_checked",
			// a: Option[u8] 8 + Some(1) 8 + 1 (1)
			// b: Result[u8, i64] 16 + ok_or 16 + a 8 + 2 (8)
			// c: Option[i64] 16 + checked_add 16 + 3 (8) + 4 (8)
			// d: i64 8 + saturating_mul 8 + 5 (8) + 6 (8)
			// e: Option[u8] 8 + None 8
			src: `fn main() {
    let a: Option[u8] = Some(1)
    let b = ok_or(a, 2)
    let c = checked_add(3, 4)
    let d = saturating_mul(5, 6)
    let e: Option[u8] = None
}
`,
			fn:   "main",
			want: 256 + (8 + 8 + 1) + (16 + 16 + 8 + 8) + (16 + 16 + 8 + 8) + (8 + 8 + 8 + 8) + (8 + 8),
		},
		{
			name: "distinct_values_and_conversions",
			// d 4 + 1.5 (4); e 4 + d * 2.0 (4) + d (4) + 2.0 (4);
			// print(f32(e)): f32(e) 4 + e 4; m 4 + Meters(0.5) 4 + 0.5 (4)
			src: `type Meters = distinct f32

fn main() {
    let d: Meters = 1.5
    let e = d * 2.0
    print(f32(e))
    let m = Meters(0.5)
}
`,
			fn:   "main",
			want: 256 + 8 + 16 + 8 + 12,
		},
		{
			name: "union_with_array_payload",
			// Big: 104. 256 + n 8 + b 104 + subject 104 + d 100 + n > 0 (17)
			// + n - 1 (24) + Big.Empty 104
			src:  recursionSrc(1),
			fn:   "down",
			want: 717,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cp := mustCheck(t, tc.src)
			found := false
			for _, fn := range cp.Program.Funcs {
				if fn.Name != tc.fn {
					continue
				}
				found = true
				if fn.FrameCost != tc.want {
					t.Fatalf("cost(%s) = %d, want %d", tc.fn, fn.FrameCost, tc.want)
				}
			}
			if !found {
				t.Fatalf("function %s not found", tc.fn)
			}
		})
	}
}

func recursionSrc(n int) string {
	return fmt.Sprintf(`union Big {
    Data([100]u8)
    Empty
}

fn down(n: i64, b: Big) {
    match copy(b) {
        Big.Data(d) {}
        Big.Empty {}
    }
    if n > 0 {
        down(n - 1, Big.Empty)
    }
}

fn main() {
    down(%d, Big.Empty)
}
`, n)
}

// TestTaggedStackBudget checks where R0401 stops (11.3) with the costs of
// unions, payloads and match: cost(main) = 256 + 8 + 104 = 368 and
// cost(down) = 717, so 368 + 93596 × 717 = 67,108,700 fits in 64 MiB and one
// more call does not.
func TestTaggedStackBudget(t *testing.T) {
	t.Parallel()
	if _, stop, _ := runCollect(t, recursionSrc(93595)); stop != nil {
		t.Fatalf("93596 calls: stop %+v, want none", stop)
	}
	_, stop, _ := runCollect(t, recursionSrc(93596))
	if stop == nil || stop.Code != "R0401" || stop.Pos != (Pos{Line: 12, Col: 9}) {
		t.Fatalf("93597 calls: stop %+v, want R0401 at 12:9", stop)
	}
}

func TestTaggedWatch(t *testing.T) {
	t.Parallel()
	rejected := []struct {
		name, src, wantMsg string
	}{
		{
			name: "match_on_uninitialized_union",
			src: `union Shape {
    Circle(f32)
    Nothing
}

fn main() {
    var s: Shape
    match s {
        Shape.Circle(r) {
            print(r)
        }
        Shape.Nothing {}
    }
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "uninitialized_option_passed",
			src: `fn show(o: Option[i64]) {}

fn main() {
    let o: Option[i64]
    show(o)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "uninitialized_result_borrowed",
			src: `fn show(o: ref Result[i64, bool]) {}

fn main() {
    var r: Result[i64, bool]
    show(r)
}
`,
			wantMsg: "read of uninitialized memory",
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, tc.wantMsg) {
				t.Fatalf("stop = %+v, want internal %q", stop, tc.wantMsg)
			}
		})
	}

	out, stop, _ := runCollect(t, `fn main() {
    let o: Option[i64]
    o = Some(3)
    match o {
        Some(v) {
            print(v)
        }
        None {}
    }
}
`)
	if stop != nil || out != "3\n" {
		t.Fatalf("assigned before match: out %q, stop %+v", out, stop)
	}

	opt := NewOptionType(TypeI64)
	none := makeCase(opt, 0, Value{}).bytes()
	if s := catchStop(func() { payloadOf(opt, 1, none) }); s == nil || !s.IsInternal ||
		!strings.Contains(s.Msg, "payload of case Some of a value of case None") {
		t.Fatalf("payload of another case: %+v", s)
	}
	if s := catchStop(func() { payloadOf(opt, 0, none) }); s == nil || !s.IsInternal {
		t.Fatalf("payload of a case without one: %+v", s)
	}
	bad := make([]byte, opt.Size)
	bad[0] = 2
	if s := catchStop(func() { caseTag(opt, bad) }); s == nil || !s.IsInternal || !strings.Contains(s.Msg, "invalid tag 2") {
		t.Fatalf("invalid tag: %+v", s)
	}
}

// TestTagBytes checks the four bytes of the tag of values built by the
// program against the order of the cases (5.5): 0 for the first case
// declared, then 1 and so on; None before Some, Ok before Err. The
// interpreter keeps its memory in little-endian order.
func TestTagBytes(t *testing.T) {
	t.Parallel()
	cp := mustCheck(t, `union Pick {
    First
    Second(u8)
    Third
}

fn main() {
    let a = Pick.First
    let b = Pick.Second(7)
    let c = Pick.Third
    let d: Option[u8] = None
    let e: Option[u8] = Some(5)
    let f: Result[u8, i64] = Ok(1)
    let g: Result[u8, i64] = Err(9)
}
`)
	want := [][4]byte{{0, 0, 0, 0}, {1, 0, 0, 0}, {2, 0, 0, 0}, {0, 0, 0, 0}, {1, 0, 0, 0}, {0, 0, 0, 0}, {1, 0, 0, 0}}
	stmts := cp.Main.Body.Stmts
	if len(stmts) != len(want) {
		t.Fatalf("%d statements, want %d", len(stmts), len(want))
	}
	for i, st := range stmts {
		ld := st.(*LetDecl)
		ev := &evaluator{}
		v, stop := ev.evalConstExpr(ld.Init)
		if stop != nil {
			t.Fatalf("%s: stop %+v", ld.Name, stop)
		}
		b := v.bytes()
		if len(b) < 4 || [4]byte(b[:4]) != want[i] {
			t.Errorf("%s: tag bytes %v, want %v", ld.Name, b, want[i])
		}
	}
}

// TestTaggedPendingMutRead checks that a place of a union, Option or Result
// lent as mut is not read again while the call's arguments are evaluated,
// as for the other types.
func TestTaggedPendingMutRead(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, src string }{
		{
			name: "union",
			src: `union Shape {
    Circle(f32)
    Nothing
}

fn take(a: mut Shape, b: Shape) {
    a = b
}

fn main() {
    var s = Shape.Circle(1.0)
    take(mut s, copy(s))
}
`,
		},
		{
			name: "option",
			src: `fn take(a: mut Option[i64], b: Option[i64]) {
    a = b
}

fn main() {
    var o: Option[i64] = Some(1)
    take(mut o, copy(o))
}
`,
		},
		{
			name: "result_field_of_struct",
			src: `struct Box {
    r: Result[i64, bool]
}

fn take(a: mut Result[i64, bool], b: Box) {
    a = b.r
}

fn main() {
    var x = Box{r: Ok(1)}
    take(mut x.r, copy(x))
}
`,
		},
	}
	const wantMsg = "read of place with pending mut borrow"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != wantMsg {
				t.Fatalf("stop = %+v, want internal %q", stop, wantMsg)
			}
		})
	}
}

// TestUserUnionPredeclaredCaseNames checks that a user union with cases named
// Some, None, Ok and Err is typed as that union and never checked as Option or
// Result when its union type is expected (5.13).
func TestUserUnionPredeclaredCaseNames(t *testing.T) {
	t.Parallel()
	src := `union Outcome {
    Some(i32)
    None
    Ok(i32)
    Err
}

fn show(o: Outcome) {
    match o {
        Outcome.Some(v) {
            print(v)
        }
        Outcome.None {
            print(0)
        }
        Outcome.Ok(v) {
            print(v + 100)
        }
        Outcome.Err {
            print(-1)
        }
    }
}

fn make_some() -> Outcome {
    return Outcome.Some(9)
}

fn make_err() -> Outcome {
    return Outcome.Err
}

fn main() {
    show(Outcome.Some(5))
    show(Outcome.None)
    show(Outcome.Ok(7))
    show(Outcome.Err)
    let a: Outcome = Outcome.Some(2)
    let b: Outcome = Outcome.None
    let c: Outcome = Outcome.Ok(3)
    let d: Outcome = Outcome.Err
    show(a)
    show(b)
    show(c)
    show(d)
    show(make_some())
    show(make_err())
}
`
	out, stop, _ := runCollect(t, src)
	want := "5\n0\n107\n-1\n2\n0\n103\n-1\n9\n-1\n"
	if stop != nil || out != want {
		t.Fatalf("out = %q, stop = %+v; want %q, nil", out, stop, want)
	}
}
