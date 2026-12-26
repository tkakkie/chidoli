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

func mustPanicMsg(t *testing.T, name, want string, f func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Errorf("%s: no panic", name)
			return
		}
		if got := fmt.Sprint(r); !strings.Contains(got, want) {
			t.Errorf("%s: panic %q, want substring %q", name, got, want)
		}
	}()
	f()
}

func TestBuiltinTable(t *testing.T) {
	t.Parallel()
	for k := CallPrint; k < callKindEnd; k++ {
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
	mustPanicMsg(t, "storage", "unexpected type kind: 99", func() { bad.storage() })
	mustPanicMsg(t, "IsSigned", "unexpected type kind: 99", func() { bad.IsSigned() })
	mustPanicMsg(t, "IsFloat", "unexpected type kind: 99", func() { bad.IsFloat() })
	mustPanicMsg(t, "IsView", "unexpected type kind: 99", func() { bad.IsView() })
	mustPanicMsg(t, "IsTagged", "unexpected type kind: 99", func() { bad.IsTagged() })
	mustPanicMsg(t, "readVal", "unexpected type kind: 99", func() { readVal(buf, 0, bad) })
	mustPanicMsg(t, "writeVal", "unexpected type kind: 99", func() { writeVal(buf, 0, bad, Value{}) })
	mustPanicMsg(t, "zeroVal", "unexpected type kind: 99", func() { zeroVal(bad) })
	// newValueSlot and newUninitSlot call typ.storage() before their own default branch.
	mustPanicMsg(t, "newValueSlot", "unexpected type kind: 99", func() { ev.newValueSlot(bad, Value{}) })
	mustPanicMsg(t, "newUninitSlot", "unexpected type kind: 99", func() { ev.newUninitSlot(bad) })
	mustPanicMsg(t, "distinct of bad", "unexpected type kind: 99", func() { NewDistinctType("D", bad).storage() })

	// Kinds that are known but have no bytes are not stored as none.
	mustPanicMsg(t, "readVal str", "read of type kind", func() { readVal(buf, 0, TypeStr) })
	mustPanicMsg(t, "writeVal arena", "write of type kind", func() { writeVal(buf, 0, TypeArena, Value{}) })
	mustPanicMsg(t, "zeroVal slice", "zero value of type kind", func() { zeroVal(NewSliceType(TypeU8)) })
	// A value of the wrong size is never stored as a composite.
	mustPanicMsg(t, "writeVal short", "value of 8 bytes stored as type kind", func() { writeVal(buf, 0, NewOptionType(TypeI64), Value{ref: make([]byte, 8)}) })
	mustPanicMsg(t, "writeVal scalar as bytes", "value of 0 bytes stored as type kind", func() { writeVal(buf, 0, NewArrayType(TypeU8, 2), Value{u: 1}) })
	// A call of a kind that is not a built-in is not lowered, even without
	// arguments.
	mustPanicMsg(t, "lowerCall unknown kind", "unexpected CallKind 250: nothing", func() {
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

// TestArithmeticBuiltinsAndBoundaries checks 6.5, 6.6, 10.1, 10.8 and 11.2:
// wrapping, checked and saturating built-ins, plus /, %, <<, >> and unsigned
// overflow at their limits across i8, i64, u8 and u64.
func TestArithmeticBuiltinsAndBoundaries(t *testing.T) {
	t.Parallel()

	const (
		i64Min    = "-9223372036854775808"
		i64MinP1  = "-9223372036854775807"
		i64Max    = "9223372036854775807"
		i64MaxM1  = "9223372036854775806"
		i64Half   = "4611686018427387904"  // 2^62
		i64NegHlf = "-4611686018427387904" // -2^62
		i64QtrM1  = "4611686018427387903"  // 2^62 - 1
		u64Max    = "18446744073709551615" // 2^64 - 1
		u64MaxM1  = "18446744073709551614" // 2^64 - 2
		u64High   = "9223372036854775808"  // 2^63
		u64HighM1 = "9223372036854775807"  // 2^63 - 1
		u64Third  = "6148914691236517205"  // (2^64 - 1) / 3
	)

	type kind int
	const (
		kBinVal kind = iota
		kUnaryVal
		kShiftVal
		kWrapShl
		kChecked
	)

	type row struct {
		kind     kind
		typ      string
		shiftTyp string
		op       string
		a, b     string
		want     string
		stopCode string
		stopCol  int
	}

	val := func(typ, op, a, b, want string) row {
		return row{kind: kBinVal, typ: typ, op: op, a: a, b: b, want: want}
	}
	binStop := func(typ, op, a, b, code string) row {
		return row{kind: kBinVal, typ: typ, op: op, a: a, b: b, stopCode: code, stopCol: 14}
	}
	unary := func(typ, op, a, want string) row {
		return row{kind: kUnaryVal, typ: typ, op: op, a: a, want: want}
	}
	chk := func(typ, op, a, b, want string) row {
		return row{kind: kChecked, typ: typ, op: op, a: a, b: b, want: want}
	}
	shVal := func(typ, sTyp, op, a, n, want string) row {
		return row{kind: kShiftVal, typ: typ, shiftTyp: sTyp, op: op, a: a, b: n, want: want}
	}
	shStop := func(typ, sTyp, op, a, n, code string) row {
		return row{kind: kShiftVal, typ: typ, shiftTyp: sTyp, op: op, a: a, b: n, stopCode: code, stopCol: 14}
	}
	wshlVal := func(typ, sTyp, a, n, want string) row {
		return row{kind: kWrapShl, typ: typ, shiftTyp: sTyp, op: "wrapping_shl", a: a, b: n, want: want}
	}
	wshlStop := func(typ, sTyp, a, n string) row {
		return row{kind: kWrapShl, typ: typ, shiftTyp: sTyp, op: "wrapping_shl", a: a, b: n, stopCode: "R0103", stopCol: 12}
	}

	rows := []row{
		// wrapping_add (10.1)
		val("i8", "wrapping_add", "127", "1", "-128"),
		val("i8", "wrapping_add", "127", "127", "-2"),
		val("i8", "wrapping_add", "-128", "-1", "127"),
		val("i8", "wrapping_add", "-128", "-128", "0"),
		val("i64", "wrapping_add", i64Max, "1", i64Min),
		val("i64", "wrapping_add", i64Max, i64Max, "-2"),
		val("i64", "wrapping_add", i64Min, "-1", i64Max),
		val("i64", "wrapping_add", i64Min, i64Min, "0"),
		val("u8", "wrapping_add", "200", "55", "255"),
		val("u8", "wrapping_add", "255", "1", "0"),
		val("u8", "wrapping_add", "255", "255", "254"),
		val("u64", "wrapping_add", u64MaxM1, "1", u64Max),
		val("u64", "wrapping_add", u64Max, "1", "0"),
		val("u64", "wrapping_add", u64Max, u64Max, u64MaxM1),

		// wrapping_sub (10.1)
		val("i8", "wrapping_sub", "-128", "1", "127"),
		val("i8", "wrapping_sub", "127", "-1", "-128"),
		val("i8", "wrapping_sub", "0", "-128", "-128"),
		val("i64", "wrapping_sub", i64Min, "1", i64Max),
		val("i64", "wrapping_sub", i64Max, "-1", i64Min),
		val("i64", "wrapping_sub", "0", i64Min, i64Min),
		val("u8", "wrapping_sub", "5", "5", "0"),
		val("u8", "wrapping_sub", "0", "1", "255"),
		val("u8", "wrapping_sub", "0", "255", "1"),
		val("u64", "wrapping_sub", u64Max, u64Max, "0"),
		val("u64", "wrapping_sub", "0", "1", u64Max),
		val("u64", "wrapping_sub", "0", u64Max, "1"),

		// wrapping_mul (10.1)
		val("i8", "wrapping_mul", "-128", "-1", "-128"),
		val("i8", "wrapping_mul", "127", "2", "-2"),
		val("i8", "wrapping_mul", "-128", "2", "0"),
		val("i8", "wrapping_mul", "64", "2", "-128"),
		val("i64", "wrapping_mul", i64Min, "-1", i64Min),
		val("i64", "wrapping_mul", i64Max, "2", "-2"),
		val("i64", "wrapping_mul", i64Min, "2", "0"),
		val("i64", "wrapping_mul", i64Half, "2", i64Min),
		val("u8", "wrapping_mul", "255", "2", "254"),
		val("u8", "wrapping_mul", "255", "255", "1"),
		val("u8", "wrapping_mul", "16", "16", "0"),
		val("u64", "wrapping_mul", u64Max, "2", u64MaxM1),
		val("u64", "wrapping_mul", u64Max, u64Max, "1"),
		val("u64", "wrapping_mul", u64High, "2", "0"),

		// wrapping_neg (10.1)
		unary("i8", "wrapping_neg", "0", "0"),
		unary("i8", "wrapping_neg", "127", "-127"),
		unary("i8", "wrapping_neg", "-128", "-128"),
		unary("i64", "wrapping_neg", "0", "0"),
		unary("i64", "wrapping_neg", i64Max, i64MinP1),
		unary("i64", "wrapping_neg", i64Min, i64Min),
		unary("u8", "wrapping_neg", "0", "0"),
		unary("u8", "wrapping_neg", "1", "255"),
		unary("u8", "wrapping_neg", "128", "128"),
		unary("u8", "wrapping_neg", "255", "1"),
		unary("u64", "wrapping_neg", "0", "0"),
		unary("u64", "wrapping_neg", "1", u64Max),
		unary("u64", "wrapping_neg", u64High, u64High),
		unary("u64", "wrapping_neg", u64Max, "1"),

		// wrapping_shl at 0, bit width - 1 and bit width (10.1, 11.2)
		wshlVal("i8", "u8", "1", "0", "1"),
		wshlVal("i8", "u8", "1", "7", "-128"),
		wshlVal("i8", "u8", "3", "7", "-128"),
		wshlVal("i8", "u8", "2", "7", "0"),
		wshlVal("i8", "u8", "-1", "7", "-128"),
		wshlStop("i8", "u8", "1", "8"),
		wshlStop("i8", "u8", "0", "8"),
		wshlVal("i64", "u64", "1", "0", "1"),
		wshlVal("i64", "u64", "1", "63", i64Min),
		wshlVal("i64", "u64", "3", "63", i64Min),
		wshlVal("i64", "u64", "2", "63", "0"),
		wshlVal("i64", "u64", "-1", "63", i64Min),
		wshlStop("i64", "u64", "1", "64"),
		wshlStop("i64", "u64", "0", "64"),
		wshlVal("u8", "u8", "1", "0", "1"),
		wshlVal("u8", "u8", "1", "7", "128"),
		wshlVal("u8", "u8", "3", "7", "128"),
		wshlVal("u8", "u8", "2", "7", "0"),
		wshlStop("u8", "u8", "1", "8"),
		wshlStop("u8", "u8", "0", "8"),
		wshlVal("u64", "u64", "1", "0", "1"),
		wshlVal("u64", "u64", "1", "63", u64High),
		wshlVal("u64", "u64", "3", "63", u64High),
		wshlVal("u64", "u64", "2", "63", "0"),
		wshlStop("u64", "u64", "1", "64"),
		wshlStop("u64", "u64", "0", "64"),
		wshlStop("i8", "u64", "1", "256"),
		wshlStop("i64", "u64", "1", u64High),
		wshlStop("u64", "u64", "1", u64Max),

		// checked_add (10.1, 10.8)
		chk("i8", "checked_add", "126", "1", "127"),
		chk("i8", "checked_add", "127", "1", "none"),
		chk("i8", "checked_add", "-127", "-1", "-128"),
		chk("i8", "checked_add", "-128", "-1", "none"),
		chk("i64", "checked_add", i64MaxM1, "1", i64Max),
		chk("i64", "checked_add", i64Max, "1", "none"),
		chk("i64", "checked_add", i64MinP1, "-1", i64Min),
		chk("i64", "checked_add", i64Min, "-1", "none"),
		chk("u8", "checked_add", "254", "1", "255"),
		chk("u8", "checked_add", "255", "1", "none"),
		chk("u64", "checked_add", u64MaxM1, "1", u64Max),
		chk("u64", "checked_add", u64Max, "1", "none"),

		// checked_sub (10.1, 10.8)
		chk("i8", "checked_sub", "-127", "1", "-128"),
		chk("i8", "checked_sub", "-128", "1", "none"),
		chk("i8", "checked_sub", "126", "-1", "127"),
		chk("i8", "checked_sub", "127", "-1", "none"),
		chk("i8", "checked_sub", "0", "-128", "none"),
		chk("i64", "checked_sub", i64MinP1, "1", i64Min),
		chk("i64", "checked_sub", i64Min, "1", "none"),
		chk("i64", "checked_sub", i64MaxM1, "-1", i64Max),
		chk("i64", "checked_sub", i64Max, "-1", "none"),
		chk("i64", "checked_sub", "0", i64Min, "none"),
		chk("u8", "checked_sub", "0", "0", "0"),
		chk("u8", "checked_sub", "0", "1", "none"),
		chk("u8", "checked_sub", "254", "255", "none"),
		chk("u64", "checked_sub", "0", "0", "0"),
		chk("u64", "checked_sub", "0", "1", "none"),
		chk("u64", "checked_sub", u64MaxM1, u64Max, "none"),

		// checked_mul (10.1, 10.8)
		chk("i8", "checked_mul", "-64", "2", "-128"),
		chk("i8", "checked_mul", "64", "2", "none"),
		chk("i8", "checked_mul", "-128", "1", "-128"),
		chk("i8", "checked_mul", "-128", "-1", "none"),
		chk("i8", "checked_mul", "-128", "0", "0"),
		chk("i64", "checked_mul", i64NegHlf, "2", i64Min),
		chk("i64", "checked_mul", i64Half, "2", "none"),
		chk("i64", "checked_mul", i64Min, "1", i64Min),
		chk("i64", "checked_mul", i64Min, "-1", "none"),
		chk("i64", "checked_mul", i64Min, "0", "0"),
		chk("u8", "checked_mul", "85", "3", "255"),
		chk("u8", "checked_mul", "128", "2", "none"),
		chk("u8", "checked_mul", "255", "2", "none"),
		chk("u64", "checked_mul", u64Third, "3", u64Max),
		chk("u64", "checked_mul", u64High, "2", "none"),
		chk("u64", "checked_mul", u64Max, "2", "none"),

		// checked_div: MIN / -1 and zero divisors (10.1, 10.8, 11.2)
		chk("i8", "checked_div", "-128", "-1", "none"),
		chk("i8", "checked_div", "-128", "1", "-128"),
		chk("i8", "checked_div", "-127", "-1", "127"),
		chk("i8", "checked_div", "-128", "0", "none"),
		chk("i8", "checked_div", "127", "0", "none"),
		chk("i8", "checked_div", "-7", "2", "-3"),
		chk("i64", "checked_div", i64Min, "-1", "none"),
		chk("i64", "checked_div", i64Min, "1", i64Min),
		chk("i64", "checked_div", i64MinP1, "-1", i64Max),
		chk("i64", "checked_div", i64Min, "0", "none"),
		chk("i64", "checked_div", i64Max, "0", "none"),
		chk("i64", "checked_div", "-7", "2", "-3"),
		chk("u8", "checked_div", "255", "0", "none"),
		chk("u8", "checked_div", "0", "0", "none"),
		chk("u8", "checked_div", "255", "1", "255"),
		chk("u8", "checked_div", "255", "2", "127"),
		chk("u64", "checked_div", u64Max, "0", "none"),
		chk("u64", "checked_div", "0", "0", "none"),
		chk("u64", "checked_div", u64Max, "1", u64Max),
		chk("u64", "checked_div", u64Max, "2", u64HighM1),

		// checked_rem: MIN % -1 and zero divisors (10.1, 10.8, 11.2)
		chk("i8", "checked_rem", "-128", "-1", "none"),
		chk("i8", "checked_rem", "-128", "1", "0"),
		chk("i8", "checked_rem", "-127", "-1", "0"),
		chk("i8", "checked_rem", "-127", "-2", "-1"),
		chk("i8", "checked_rem", "-128", "0", "none"),
		chk("i8", "checked_rem", "127", "0", "none"),
		chk("i64", "checked_rem", i64Min, "-1", "none"),
		chk("i64", "checked_rem", i64Min, "1", "0"),
		chk("i64", "checked_rem", i64MinP1, "-1", "0"),
		chk("i64", "checked_rem", i64MinP1, "-2", "-1"),
		chk("i64", "checked_rem", i64Min, "0", "none"),
		chk("i64", "checked_rem", i64Max, "0", "none"),
		chk("u8", "checked_rem", "255", "0", "none"),
		chk("u8", "checked_rem", "0", "0", "none"),
		chk("u8", "checked_rem", "255", "2", "1"),
		chk("u8", "checked_rem", "255", "255", "0"),
		chk("u64", "checked_rem", u64Max, "0", "none"),
		chk("u64", "checked_rem", "0", "0", "none"),
		chk("u64", "checked_rem", u64Max, "2", "1"),
		chk("u64", "checked_rem", u64Max, u64Max, "0"),

		// saturating_add: both directions (10.1, 10.8)
		val("i8", "saturating_add", "100", "20", "120"),
		val("i8", "saturating_add", "127", "1", "127"),
		val("i8", "saturating_add", "127", "127", "127"),
		val("i8", "saturating_add", "-128", "-1", "-128"),
		val("i8", "saturating_add", "-128", "-128", "-128"),
		val("i64", "saturating_add", i64MaxM1, "1", i64Max),
		val("i64", "saturating_add", i64Max, "1", i64Max),
		val("i64", "saturating_add", i64Max, i64Max, i64Max),
		val("i64", "saturating_add", i64Min, "-1", i64Min),
		val("i64", "saturating_add", i64Min, i64Min, i64Min),
		val("u8", "saturating_add", "254", "1", "255"),
		val("u8", "saturating_add", "255", "1", "255"),
		val("u8", "saturating_add", "255", "255", "255"),
		val("u64", "saturating_add", u64MaxM1, "1", u64Max),
		val("u64", "saturating_add", u64Max, "1", u64Max),
		val("u64", "saturating_add", u64Max, u64Max, u64Max),

		// saturating_sub: both directions (10.1, 10.8)
		val("i8", "saturating_sub", "-127", "1", "-128"),
		val("i8", "saturating_sub", "-128", "1", "-128"),
		val("i8", "saturating_sub", "127", "-1", "127"),
		val("i8", "saturating_sub", "0", "-128", "127"),
		val("i64", "saturating_sub", i64MinP1, "1", i64Min),
		val("i64", "saturating_sub", i64Min, "1", i64Min),
		val("i64", "saturating_sub", i64Max, "-1", i64Max),
		val("i64", "saturating_sub", "0", i64Min, i64Max),
		val("u8", "saturating_sub", "5", "5", "0"),
		val("u8", "saturating_sub", "0", "1", "0"),
		val("u8", "saturating_sub", "10", "255", "0"),
		val("u64", "saturating_sub", "5", "5", "0"),
		val("u64", "saturating_sub", "0", "1", "0"),
		val("u64", "saturating_sub", "10", u64Max, "0"),

		// saturating_mul: both directions (10.1, 10.8)
		val("i8", "saturating_mul", "-64", "2", "-128"),
		val("i8", "saturating_mul", "64", "2", "127"),
		val("i8", "saturating_mul", "-128", "-1", "127"),
		val("i8", "saturating_mul", "-128", "-128", "127"),
		val("i8", "saturating_mul", "-128", "2", "-128"),
		val("i8", "saturating_mul", "127", "-2", "-128"),
		val("i64", "saturating_mul", i64NegHlf, "2", i64Min),
		val("i64", "saturating_mul", i64Half, "2", i64Max),
		val("i64", "saturating_mul", i64Min, "-1", i64Max),
		val("i64", "saturating_mul", i64Min, i64Min, i64Max),
		val("i64", "saturating_mul", i64Min, "2", i64Min),
		val("i64", "saturating_mul", i64Max, "-2", i64Min),
		val("u8", "saturating_mul", "85", "3", "255"),
		val("u8", "saturating_mul", "128", "2", "255"),
		val("u8", "saturating_mul", "255", "255", "255"),
		val("u64", "saturating_mul", u64Third, "3", u64Max),
		val("u64", "saturating_mul", u64High, "2", u64Max),
		val("u64", "saturating_mul", u64Max, u64Max, u64Max),

		// /, % and unsigned +, -, * at their limits (6.5, 11.2)
		val("i8", "/", "-128", "1", "-128"),
		val("i8", "%", "-128", "1", "0"),
		val("i8", "/", "-127", "-1", "127"),
		val("i8", "%", "-127", "-1", "0"),
		val("i8", "/", "-127", "-2", "63"),
		val("i8", "%", "-127", "-2", "-1"),
		binStop("i8", "/", "-128", "-1", "R0101"),
		binStop("i8", "%", "-128", "-1", "R0101"),
		binStop("i8", "/", "-128", "0", "R0102"),
		binStop("i8", "%", "-128", "0", "R0102"),
		val("i64", "/", i64Min, "1", i64Min),
		val("i64", "%", i64Min, "1", "0"),
		val("i64", "/", i64MinP1, "-1", i64Max),
		val("i64", "%", i64MinP1, "-1", "0"),
		val("i64", "/", i64MinP1, "-2", i64QtrM1),
		val("i64", "%", i64MinP1, "-2", "-1"),
		binStop("i64", "/", i64Min, "-1", "R0101"),
		binStop("i64", "%", i64Min, "-1", "R0101"),
		binStop("i64", "/", i64Min, "0", "R0102"),
		binStop("i64", "%", i64Min, "0", "R0102"),
		val("u8", "/", "255", "1", "255"),
		val("u8", "%", "255", "1", "0"),
		val("u8", "/", "255", "2", "127"),
		val("u8", "%", "255", "2", "1"),
		binStop("u8", "/", "255", "0", "R0102"),
		binStop("u8", "%", "255", "0", "R0102"),
		binStop("u8", "+", "255", "1", "R0101"),
		binStop("u8", "-", "0", "1", "R0101"),
		binStop("u8", "*", "128", "2", "R0101"),
		val("u64", "/", u64Max, "1", u64Max),
		val("u64", "%", u64Max, "1", "0"),
		val("u64", "/", u64Max, "2", u64HighM1),
		val("u64", "%", u64Max, "2", "1"),
		binStop("u64", "/", u64Max, "0", "R0102"),
		binStop("u64", "%", u64Max, "0", "R0102"),
		binStop("u64", "+", u64Max, "1", "R0101"),
		binStop("u64", "-", "0", "1", "R0101"),
		binStop("u64", "*", u64High, "2", "R0101"),

		// << and >> at bit width - 1 and bit width (6.6, 11.2)
		shVal("i8", "u8", "<<", "0", "7", "0"),
		shVal("i8", "u8", "<<", "-1", "7", "-128"),
		shVal("i8", "u8", "<<", "1", "6", "64"),
		shStop("i8", "u8", "<<", "1", "7", "R0101"),
		shStop("i8", "u8", "<<", "-2", "7", "R0101"),
		shStop("i8", "u8", "<<", "0", "8", "R0103"),
		shStop("i8", "u8", "<<", "127", "8", "R0103"),
		shVal("i8", "u8", ">>", "-128", "7", "-1"),
		shVal("i8", "u8", ">>", "-1", "7", "-1"),
		shVal("i8", "u8", ">>", "127", "7", "0"),
		shStop("i8", "u8", ">>", "-128", "8", "R0103"),

		shVal("i64", "u64", "<<", "0", "63", "0"),
		shVal("i64", "u64", "<<", "-1", "63", i64Min),
		shVal("i64", "u64", "<<", "1", "62", i64Half),
		shStop("i64", "u64", "<<", "1", "63", "R0101"),
		shStop("i64", "u64", "<<", "-2", "63", "R0101"),
		shStop("i64", "u64", "<<", "0", "64", "R0103"),
		shStop("i64", "u64", "<<", i64Max, "64", "R0103"),
		shVal("i64", "u64", ">>", i64Min, "63", "-1"),
		shVal("i64", "u64", ">>", "-1", "63", "-1"),
		shVal("i64", "u64", ">>", i64Max, "63", "0"),
		shStop("i64", "u64", ">>", i64Min, "64", "R0103"),

		shVal("u8", "u8", "<<", "0", "7", "0"),
		shVal("u8", "u8", "<<", "1", "7", "128"),
		shStop("u8", "u8", "<<", "2", "7", "R0101"),
		shStop("u8", "u8", "<<", "0", "8", "R0103"),
		shStop("u8", "u8", "<<", "200", "8", "R0103"),
		shVal("u8", "u8", ">>", "255", "7", "1"),
		shVal("u8", "u8", ">>", "128", "7", "1"),
		shVal("u8", "u8", ">>", "127", "7", "0"),
		shStop("u8", "u8", ">>", "255", "8", "R0103"),

		shVal("u64", "u64", "<<", "0", "63", "0"),
		shVal("u64", "u64", "<<", "1", "63", u64High),
		shStop("u64", "u64", "<<", "2", "63", "R0101"),
		shStop("u64", "u64", "<<", "0", "64", "R0103"),
		shStop("u64", "u64", "<<", u64Max, "64", "R0103"),
		shVal("u64", "u64", ">>", u64Max, "63", "1"),
		shVal("u64", "u64", ">>", u64High, "63", "1"),
		shVal("u64", "u64", ">>", u64HighM1, "63", "0"),
		shStop("u64", "u64", ">>", u64Max, "64", "R0103"),

		// Amounts far above the bit width, which must not be narrowed or taken
		// as negative before the comparison (6.6)
		shStop("i8", "u64", "<<", "1", "256", "R0103"),
		shStop("i64", "u64", "<<", "1", u64High, "R0103"),
		shStop("u64", "u64", "<<", "1", u64Max, "R0103"),
		shStop("i8", "u64", ">>", "1", "256", "R0103"),
		shStop("i64", "u64", ">>", "1", u64High, "R0103"),
		shStop("u64", "u64", ">>", "1", u64Max, "R0103"),
	}

	// Table covering the exact limits of all eight integer types.
	type intLimit struct {
		typ    string
		signed bool
		bits   int
		min    string
		max    string
	}
	intLimits := []intLimit{
		{typ: "i8", signed: true, bits: 8, min: "-128", max: "127"},
		{typ: "i16", signed: true, bits: 16, min: "-32768", max: "32767"},
		{typ: "i32", signed: true, bits: 32, min: "-2147483648", max: "2147483647"},
		{typ: "i64", signed: true, bits: 64, min: i64Min, max: i64Max},
		{typ: "u8", signed: false, bits: 8, min: "0", max: "255"},
		{typ: "u16", signed: false, bits: 16, min: "0", max: "65535"},
		{typ: "u32", signed: false, bits: 32, min: "0", max: "4294967295"},
		{typ: "u64", signed: false, bits: 64, min: "0", max: u64Max},
	}
	for _, lim := range intLimits {
		bits := fmt.Sprintf("%d", lim.bits)
		bitsM1 := fmt.Sprintf("%d", lim.bits-1)
		rows = append(rows,
			chk(lim.typ, "checked_add", lim.max, "1", "none"),
			val(lim.typ, "saturating_add", lim.max, "1", lim.max),
			wshlStop(lim.typ, "u8", "1", bits),
		)
		if lim.signed {
			rows = append(rows,
				val(lim.typ, "wrapping_add", lim.max, "1", lim.min),
				val(lim.typ, "wrapping_sub", lim.min, "1", lim.max),
				unary(lim.typ, "wrapping_neg", lim.min, lim.min),
				chk(lim.typ, "checked_sub", lim.min, "1", "none"),
				chk(lim.typ, "checked_div", lim.min, "-1", "none"),
				val(lim.typ, "saturating_sub", lim.min, "1", lim.min),
				wshlVal(lim.typ, "u8", "1", bitsM1, lim.min),
			)
		} else {
			rows = append(rows,
				val(lim.typ, "wrapping_add", lim.max, "1", "0"),
				val(lim.typ, "wrapping_sub", "0", "1", lim.max),
				chk(lim.typ, "checked_sub", "0", "1", "none"),
				val(lim.typ, "saturating_sub", "0", "1", "0"),
			)
		}
	}

	for i, r := range rows {
		var src string
		switch r.kind {
		case kBinVal:
			expr := fmt.Sprintf("%s(a, b)", r.op)
			if len(r.op) == 1 {
				expr = fmt.Sprintf("a %s b", r.op)
			}
			src = fmt.Sprintf("fn run(a: %s, b: %s) -> %s {\n    return %s\n}\n\nfn main() {\n    print(run(%s, %s))\n}\n",
				r.typ, r.typ, r.typ, expr, r.a, r.b)
		case kUnaryVal:
			src = fmt.Sprintf("fn run(a: %s) -> %s {\n    return %s(a)\n}\n\nfn main() {\n    print(run(%s))\n}\n",
				r.typ, r.typ, r.op, r.a)
		case kShiftVal:
			src = fmt.Sprintf("fn run(a: %s, n: %s) -> %s {\n    return a %s n\n}\n\nfn main() {\n    print(run(%s, %s))\n}\n",
				r.typ, r.shiftTyp, r.typ, r.op, r.a, r.b)
		case kWrapShl:
			src = fmt.Sprintf("fn run(a: %s, n: %s) -> %s {\n    return wrapping_shl(a, n)\n}\n\nfn main() {\n    print(run(%s, %s))\n}\n",
				r.typ, r.shiftTyp, r.typ, r.a, r.b)
		case kChecked:
			src = fmt.Sprintf(`fn run(a: %s, b: %s) -> Option[%s] {
    return %s(a, b)
}

fn main() {
    match run(%s, %s) {
        Some(v) {
            print(v)
        }
        None {
            print("none")
        }
    }
}
`, r.typ, r.typ, r.typ, r.op, r.a, r.b)
		}

		out, stop, _ := runCollect(t, src)
		if r.stopCode != "" {
			wantPos := Pos{Line: 2, Col: r.stopCol}
			if stop == nil || stop.Code != r.stopCode || stop.Pos != wantPos || out != "" {
				t.Fatalf("row %d (%s %s %s, %s): out=%q stop=%+v, want empty out and %s at 2:%d",
					i, r.typ, r.op, r.a, r.b, out, stop, r.stopCode, r.stopCol)
			}
			continue
		}
		wantOut := r.want + "\n"
		if stop != nil || out != wantOut {
			t.Fatalf("row %d (%s %s %s, %s): out=%q stop=%+v, want %q and nil stop",
				i, r.typ, r.op, r.a, r.b, out, stop, wantOut)
		}
	}
}
