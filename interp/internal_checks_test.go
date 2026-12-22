package interp

import (
	"strings"
	"testing"
)

func expectInternal(t *testing.T, name, wantSubstr string, f func()) {
	t.Helper()
	stop := catchStop(f)
	if stop == nil {
		t.Errorf("%s: no stop, want internal error containing %q", name, wantSubstr)
		return
	}
	if !stop.IsInternal {
		t.Errorf("%s: stop %+v is not internal", name, stop)
		return
	}
	if !strings.Contains(stop.Msg, wantSubstr) {
		t.Errorf("%s: msg %q does not contain %q", name, stop.Msg, wantSubstr)
	}
}

func runVMCode(ev *evaluator, code []instr) {
	ev.pushFrame(nil, code)
	ev.exec()
}

func makeValidPoolAndStruct() (*Type, *poolObj, *Type, *poolStructObj) {
	poolTyp := NewPoolType(TypeI64)
	pool := &poolObj{mem: &memObj{buf: make([]byte, 8)}, elemSize: 8}
	psTyp := &Type{Kind: TyStruct, Name: "PS", IsPoolStruct: true}
	ps := &poolStructObj{mem: &memObj{buf: make([]byte, 8)}, pools: []*poolObj{pool}}
	return poolTyp, pool, psTyp, ps
}

// Point 1: opLoadIdent must reject loading a pool struct or pool rows whole.
func TestLoadIdentRejectsPoolStructAndPoolRows(t *testing.T) {
	t.Parallel()
	_, pool, psTyp, ps := makeValidPoolAndStruct()
	rowsTyp := NewPoolRowsType(TypeI64)

	cases := []struct {
		name string
		typ  *Type
		ref  any
	}{
		{"pool_struct", psTyp, ps},
		{"pool_rows", rowsTyp, pool},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ev := &evaluator{}
			ev.globals = []localSlot{{ref: tc.ref}}
			expectInternal(t, tc.name, "cannot load value of type kind", func() {
				runVMCode(ev, []instr{
					{op: opLoadIdent, arg: 0, flag: true, typ: tc.typ},
					{op: opReturnVoid},
				})
			})
		})
	}
}

// Point 2: opCheckPlaceIndexBase and opCheckValIndexBase must accept only
// indexable kinds (slice, list, str, and pool rows for places) and reject
// arenas, pools, pool structs, etc.
func TestCheckIndexBaseRejectsNonIndexable(t *testing.T) {
	t.Parallel()
	poolTyp, pool, psTyp, ps := makeValidPoolAndStruct()
	rowsTyp := NewPoolRowsType(TypeI64)
	ar := &arenaObj{}
	ar.mem = &memObj{arena: ar}

	placeCases := []struct {
		name string
		typ  *Type
		ref  any
	}{
		{"arena", TypeArena, ar},
		{"pool", poolTyp, pool},
		{"pool_struct", psTyp, ps},
		{"scalar", TypeI64, nil},
	}
	for _, tc := range placeCases {
		t.Run("place_"+tc.name, func(t *testing.T) {
			t.Parallel()
			ev := &evaluator{}
			ev.pushPlace(placeRef{ref: tc.ref, typ: tc.typ})
			expectInternal(t, "opCheckPlaceIndexBase/"+tc.name, "cannot index type kind", func() {
				runVMCode(ev, []instr{
					{op: opCheckPlaceIndexBase},
					{op: opReturnVoid},
				})
			})
		})
	}

	valCases := []struct {
		name string
		typ  *Type
		ref  any
	}{
		{"arena", TypeArena, ar},
		{"pool", poolTyp, pool},
		{"pool_rows", rowsTyp, pool},
		{"pool_struct", psTyp, ps},
		{"scalar", TypeI64, nil},
	}
	for _, tc := range valCases {
		t.Run("val_"+tc.name, func(t *testing.T) {
			t.Parallel()
			ev := &evaluator{}
			ev.pushOp(Value{ref: tc.ref})
			expectInternal(t, "opCheckValIndexBase/"+tc.name, "cannot index type kind", func() {
				runVMCode(ev, []instr{
					{op: opCheckValIndexBase, typ: tc.typ},
					{op: opReturnVoid},
				})
			})
		})
	}
}

// Point 3: makeBorrow must reject when p.typ.Kind differs from pt.Kind in the
// list, pool, str, arena, and pool struct cases.
func TestMakeBorrowRejectsKindMismatch(t *testing.T) {
	t.Parallel()
	poolTyp, pool, psTyp, ps := makeValidPoolAndStruct()
	listTyp := NewListType(TypeU8)
	lh := &listHeader{mem: &memObj{buf: make([]byte, 8)}, elemSize: 1}
	sv := &strView{mem: &memObj{buf: []byte("hi")}, length: 2}
	ar := &arenaObj{}
	ar.mem = &memObj{arena: ar}
	plainStruct := ComputeStructLayout("S", []StructField{{Name: "x", Type: TypeI64}})

	cases := []struct {
		name     string
		place    placeRef
		paramTyp *Type
	}{
		{"list_from_str", placeRef{ref: lh, typ: TypeStr}, listTyp},
		{"pool_from_arena", placeRef{ref: pool, typ: TypeArena}, poolTyp},
		{"str_from_list", placeRef{ref: sv, typ: listTyp}, TypeStr},
		{"arena_from_pool", placeRef{ref: ar, typ: poolTyp}, TypeArena},
		{"pool_struct_from_plain_struct", placeRef{ref: ps, typ: plainStruct}, psTyp},
		{"pool_struct_from_arena", placeRef{ref: ps, typ: TypeArena}, psTyp},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ev := &evaluator{}
			expectInternal(t, tc.name, "cannot borrow type kind", func() {
				ev.makeBorrow(tc.place, tc.paramTyp, false)
			})
		})
	}
}

// Point 4: opReadPlace and opAssign must raise an internal error for non-byte
// storage (storeRef) places instead of dereferencing nil p.mem.
func TestReadPlaceAndAssignRejectStoreRef(t *testing.T) {
	t.Parallel()
	poolTyp, pool, psTyp, ps := makeValidPoolAndStruct()
	sliceTyp := NewSliceType(TypeU8)
	listTyp := NewListType(TypeU8)
	sv := &sliceView{mem: &memObj{buf: make([]byte, 4)}, elemSize: 1, length: 4}
	lh := &listHeader{mem: &memObj{buf: make([]byte, 4)}, elemSize: 1}
	str := &strView{mem: &memObj{buf: []byte("ab")}, length: 2}
	ar := &arenaObj{}
	ar.mem = &memObj{arena: ar}

	cases := []struct {
		name string
		typ  *Type
		ref  any
	}{
		{"slice", sliceTyp, sv},
		{"list", listTyp, lh},
		{"str", TypeStr, str},
		{"arena", TypeArena, ar},
		{"pool", poolTyp, pool},
		{"pool_struct", psTyp, ps},
	}
	for _, tc := range cases {
		t.Run("read_"+tc.name, func(t *testing.T) {
			t.Parallel()
			ev := &evaluator{}
			ev.pushPlace(placeRef{ref: tc.ref, typ: tc.typ})
			expectInternal(t, "opReadPlace/"+tc.name, "cannot read place of type kind", func() {
				runVMCode(ev, []instr{
					{op: opReadPlace},
					{op: opReturnVoid},
				})
			})
		})
		t.Run("assign_"+tc.name, func(t *testing.T) {
			t.Parallel()
			ev := &evaluator{}
			ev.pushPlace(placeRef{ref: tc.ref, typ: tc.typ})
			ev.pushOp(Value{})
			expectInternal(t, "opAssign/"+tc.name, "cannot assign to place of type kind", func() {
				runVMCode(ev, []instr{
					{op: opAssign, tok: TokEq},
					{op: opReturnVoid},
				})
			})
		})
	}
}

// Point 1: makeBorrow must reject a place whose type does not equal the
// parameter type for every byte-stored parameter, including plain structs.
func TestMakeBorrowRejectsByteTypeMismatch(t *testing.T) {
	t.Parallel()

	t.Run("program_scalar_as_mut_array", func(t *testing.T) {
		t.Parallel()
		src := `fn put(a: mut [2]i64) {
    a[1] = 99
}

fn main() {
    var x: i64 = 1
    var y: i64 = 2
    put(mut x)
    print(y)
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "cannot borrow") {
			t.Fatalf("stop = %+v, want internal error containing %q", stop, "cannot borrow")
		}
	})

	t.Run("direct_makeBorrow", func(t *testing.T) {
		t.Parallel()
		arr2 := NewArrayType(TypeI64, 2)
		arr3 := NewArrayType(TypeI64, 3)
		s1 := ComputeStructLayout("S1", []StructField{{Name: "a", Type: TypeI64}})
		s2 := ComputeStructLayout("S2", []StructField{{Name: "a", Type: TypeI64}})
		d1 := NewDistinctType("D1", TypeI64)
		mem := &memObj{buf: make([]byte, 32)}

		cases := []struct {
			name     string
			place    placeRef
			paramTyp *Type
			isMut    bool
		}{
			{"i64_as_arr2_mut", placeRef{mem: mem, off: 0, typ: TypeI64}, arr2, true},
			{"i64_as_arr2_ref", placeRef{mem: mem, off: 0, typ: TypeI64}, arr2, false},
			{"arr2_as_arr3", placeRef{mem: mem, off: 0, typ: arr2}, arr3, true},
			{"i64_as_i32", placeRef{mem: mem, off: 0, typ: TypeI64}, TypeI32, true},
			{"i64_as_distinct", placeRef{mem: mem, off: 0, typ: TypeI64}, d1, false},
			{"i64_as_plain_struct", placeRef{mem: mem, off: 0, typ: TypeI64}, s1, true},
			{"plain_struct_mismatch", placeRef{mem: mem, off: 0, typ: s1}, s2, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				ev := &evaluator{}
				expectInternal(t, tc.name, "cannot borrow", func() {
					ev.makeBorrow(tc.place, tc.paramTyp, tc.isMut)
				})
			})
		}
	})
}

// Point 2: any use of a scalar word that was never declared, assignment
// included, must raise "access through uninitialized view or place".
func TestUndeclaredScalarRejected(t *testing.T) {
	t.Parallel()

	newScalarFrame := func() *FnDecl {
		return &FnDecl{Name: "f", NumScalars: 2}
	}

	t.Run("assign_before_decl", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		fn := newScalarFrame()
		expectInternal(t, "assign_before_decl", "access through uninitialized view or place", func() {
			ev.pushFrame(fn, []instr{
				{op: opPlaceIdent, arg: 1, isScalar: true, typ: TypeI64},
				{op: opPushConst, val: Value{u: 42}},
				{op: opAssign, tok: TokEq},
				{op: opReturnVoid},
			})
			ev.exec()
		})
	})

	t.Run("check_place_arena_before_decl", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		fn := newScalarFrame()
		expectInternal(t, "check_place_arena_before_decl", "access through uninitialized view or place", func() {
			ev.pushFrame(fn, []instr{
				{op: opPlaceIdent, arg: 1, isScalar: true, typ: TypeI64},
				{op: opCheckPlaceArena},
				{op: opReturnVoid},
			})
			ev.exec()
		})
	})

	t.Run("load_before_decl", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		fn := newScalarFrame()
		expectInternal(t, "load_before_decl", "access through uninitialized view or place", func() {
			ev.pushFrame(fn, []instr{
				{op: opLoadIdent, arg: 1, isScalar: true, typ: TypeI64},
				{op: opReturnVoid},
			})
			ev.exec()
		})
	})

	t.Run("read_place_before_decl", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		fn := newScalarFrame()
		expectInternal(t, "read_place_before_decl", "access through uninitialized view or place", func() {
			ev.pushFrame(fn, []instr{
				{op: opPlaceIdent, arg: 1, isScalar: true, typ: TypeI64},
				{op: opReadPlace},
				{op: opReturnVoid},
			})
			ev.exec()
		})
	})

	t.Run("borrow_before_decl", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		fn := newScalarFrame()
		expectInternal(t, "borrow_before_decl", "access through uninitialized view or place", func() {
			ev.pushFrame(fn, []instr{
				{op: opPlaceIdent, arg: 1, isScalar: true, typ: TypeI64},
				{op: opPushArgBorrow, typ: TypeI64, flag: true, name: "g"},
				{op: opReturnVoid},
			})
			ev.exec()
		})
	})
}

// Point 5: checkBytePlace with a closed arena, through opReadPlace and
// makeBorrow.
func TestCheckBytePlaceClosedArena(t *testing.T) {
	t.Parallel()
	ar := &arenaObj{closed: true}
	mem := &memObj{arena: ar, buf: make([]byte, 16)}

	t.Run("opReadPlace", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		ev.pushPlace(placeRef{mem: mem, off: 0, typ: TypeI64})
		expectInternal(t, "opReadPlace/closed_arena", "access through closed arena", func() {
			runVMCode(ev, []instr{
				{op: opReadPlace},
				{op: opReturnVoid},
			})
		})
	})

	t.Run("makeBorrow_scalar", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		p := placeRef{mem: mem, off: 0, typ: TypeI64}
		expectInternal(t, "makeBorrow/closed_arena", "access through closed arena", func() {
			ev.makeBorrow(p, TypeI64, true)
		})
	})

	t.Run("makeBorrow_array_as_slice", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		arrTyp := NewArrayType(TypeI64, 2)
		p := placeRef{mem: mem, off: 0, typ: arrTyp}
		expectInternal(t, "makeBorrow/array_slice/closed_arena", "access through closed arena", func() {
			ev.makeBorrow(p, NewSliceType(TypeI64), false)
		})
	})
}

// Point 5: opPlaceField on a pool struct and opPlacePoolRows with a nil ref.
func TestPlaceFieldAndPoolRowsNilRef(t *testing.T) {
	t.Parallel()

	t.Run("opPlaceField_pool_struct_nil_ref", func(t *testing.T) {
		t.Parallel()
		psTyp := ComputeStructLayout("PS", []StructField{
			{Name: "p", Type: NewPoolType(TypeI64)},
			{Name: "n", Type: TypeI64},
		})
		ev := &evaluator{}
		ev.pushPlace(placeRef{typ: psTyp, ref: nil})
		expectInternal(t, "opPlaceField/nil_pool_struct", "access through uninitialized pool struct", func() {
			runVMCode(ev, []instr{
				{op: opPlaceField, arg: 0},
				{op: opReturnVoid},
			})
		})
	})

	t.Run("opPlacePoolRows_nil_ref", func(t *testing.T) {
		t.Parallel()
		poolTyp := NewPoolType(TypeI64)
		rowsTyp := NewPoolRowsType(TypeI64)
		ev := &evaluator{}
		ev.pushPlace(placeRef{typ: poolTyp, ref: nil})
		expectInternal(t, "opPlacePoolRows/nil_pool", "access through uninitialized pool", func() {
			runVMCode(ev, []instr{
				{op: opPlacePoolRows, typ: rowsTyp},
				{op: opReturnVoid},
			})
		})
	})

	t.Run("opPlaceField_pool_struct_checks_only_accessed_pool", func(t *testing.T) {
		t.Parallel()
		openPool := &poolObj{mem: &memObj{buf: make([]byte, 16), arena: &arenaObj{closed: false}}}
		closedPool := &poolObj{mem: &memObj{buf: make([]byte, 16), arena: &arenaObj{closed: true}}}
		psTyp := ComputeStructLayout("PS", []StructField{
			{Name: "a", Type: NewPoolType(TypeI64)},
			{Name: "b", Type: NewPoolType(TypeI64)},
			{Name: "n", Type: TypeI64},
		})
		ps := &poolStructObj{
			mem:   &memObj{buf: make([]byte, psTyp.Size)},
			pools: []*poolObj{openPool, closedPool, nil},
		}

		// Accessing the open pool field or the non-pool field succeeds.
		for _, fieldIdx := range []int{0, 2} {
			ev := &evaluator{}
			ev.pushPlace(placeRef{typ: psTyp, ref: ps})
			runVMCode(ev, []instr{
				{op: opPlaceField, arg: fieldIdx},
				{op: opReturnVoid},
			})
		}

		// Accessing the closed pool field fails with closed arena.
		ev := &evaluator{}
		ev.pushPlace(placeRef{typ: psTyp, ref: ps})
		expectInternal(t, "opPlaceField/closed_pool", "access through closed arena", func() {
			runVMCode(ev, []instr{
				{op: opPlaceField, arg: 1},
				{op: opReturnVoid},
			})
		})
	})
}

func TestMakeBorrowRejectsRefTypeMismatch(t *testing.T) {
	t.Parallel()

	programs := []struct {
		name string
		src  string
	}{
		{
			name: "program_array_i64_as_mut_slice_u8",
			src: `fn put(a: mut []u8) {
    a[1] = 99
}

fn main() {
    var x: [2]i64 = [1, 2]
    put(mut x)
    print(x[0])
}
`,
		},
		{
			name: "program_slice_i64_as_mut_slice_u8",
			src: `fn put(a: mut []u8) {
    a[1] = 99
}

fn main() {
    arena a(64) {
        var x: []i64 = alloc_zeroed(mut a, 2)
        put(mut x)
        print(x[0])
    }
}
`,
		},
		{
			name: "program_list_i64_as_mut_list_u8",
			src: `fn put(a: mut List[u8]) {
    append(mut a, 99)
}

fn main() {
    arena a(64) {
        var x: List[i64] = alloc_list(mut a, 4)
        append(mut x, 1)
        put(mut x)
        print(x[0])
    }
}
`,
		},
		{
			name: "program_pool_struct_u8_as_pool_struct_i64",
			src: `struct Small {
    p: Pool[u8]
}

struct Big {
    p: Pool[i64]
}

fn put(s: mut Big) {
    let h = insert(mut s.p, 99)
    print(s.p.rows.len)
}

fn main() {
    arena a(256) {
        var s: Small = Small{p: alloc_pool(mut a, 4)}
        put(mut s)
    }
}
`,
		},
	}

	for _, tc := range programs {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "cannot borrow") {
				t.Fatalf("stop = %+v, want internal error containing %q", stop, "cannot borrow")
			}
		})
	}

	t.Run("direct_makeBorrow", func(t *testing.T) {
		t.Parallel()
		mem := &memObj{buf: make([]byte, 32)}
		arrI64 := NewArrayType(TypeI64, 2)
		sliceU8 := NewSliceType(TypeU8)
		sliceI64 := NewSliceType(TypeI64)
		listU8 := NewListType(TypeU8)
		listI64 := NewListType(TypeI64)
		poolU8 := NewPoolType(TypeU8)
		poolI64 := NewPoolType(TypeI64)
		rowsI64 := NewPoolRowsType(TypeI64)
		psU8 := ComputeStructLayout("PSU8", []StructField{{Name: "p", Type: poolU8}})
		psI64 := ComputeStructLayout("PSI64", []StructField{{Name: "p", Type: poolI64}})
		plainStruct := ComputeStructLayout("Plain", []StructField{{Name: "x", Type: TypeI64}})

		svI64 := &sliceView{mem: mem, elemSize: 8, length: 2}
		svU8 := &sliceView{mem: mem, elemSize: 1, length: 2}
		lhI64 := &listHeader{mem: mem, elemSize: 8, length: 2, capacity: 2}
		lhU8 := &listHeader{mem: mem, elemSize: 1, length: 2, capacity: 2}
		pU8 := &poolObj{mem: mem, elemSize: 1, length: 1}
		pI64 := &poolObj{mem: mem, elemSize: 8, length: 1}
		psU8Obj := &poolStructObj{mem: mem, pools: []*poolObj{pU8}}
		strObj := &strView{mem: &memObj{buf: []byte("hi")}, length: 2}
		ar := &arenaObj{}
		ar.mem = &memObj{arena: ar}

		cases := []struct {
			name     string
			place    placeRef
			paramTyp *Type
			isMut    bool
		}{
			{"array_i64_as_slice_u8", placeRef{mem: mem, off: 0, typ: arrI64}, sliceU8, true},
			{"slice_i64_as_slice_u8", placeRef{ref: svI64, typ: sliceI64}, sliceU8, true},
			{"list_i64_as_slice_u8", placeRef{ref: lhI64, typ: listI64}, sliceU8, true},
			{"pool_rows_i64_as_slice_u8", placeRef{ref: pI64, typ: rowsI64}, sliceU8, true},
			{"pool_u8_as_slice_u8", placeRef{ref: pU8, typ: poolU8}, sliceU8, false},
			{"i64_as_slice_u8", placeRef{mem: mem, off: 0, typ: TypeI64}, sliceU8, false},
			{"list_i64_as_list_u8", placeRef{ref: lhI64, typ: listI64}, listU8, true},
			{"str_as_list_u8", placeRef{ref: strObj, typ: TypeStr}, listU8, false},
			{"pool_i64_as_pool_u8", placeRef{ref: pI64, typ: poolI64}, poolU8, true},
			{"arena_as_pool_u8", placeRef{ref: ar, typ: TypeArena}, poolU8, false},
			{"list_u8_as_str", placeRef{ref: lhU8, typ: listU8}, TypeStr, false},
			{"slice_u8_as_str", placeRef{ref: svU8, typ: sliceU8}, TypeStr, false},
			{"pool_u8_as_arena", placeRef{ref: pU8, typ: poolU8}, TypeArena, true},
			{"pool_struct_u8_as_pool_struct_i64", placeRef{ref: psU8Obj, typ: psU8}, psI64, true},
			{"plain_struct_as_pool_struct_i64", placeRef{mem: mem, off: 0, typ: plainStruct}, psI64, false},
			{"arena_as_pool_struct_i64", placeRef{ref: ar, typ: TypeArena}, psI64, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				ev := &evaluator{}
				expectInternal(t, tc.name, "cannot borrow", func() {
					ev.makeBorrow(tc.place, tc.paramTyp, tc.isMut)
				})
			})
		}
	})
}

// 6.20: a valid program with every kind of place for a slice parameter
// (array, nested array element, slice, list, pool rows).
func TestMakeBorrowValidSlicePlaces(t *testing.T) {
	t.Parallel()
	src := `fn sum(a: ref []i64) -> i64 {
    var total: i64 = 0
    for i in 0..a.len {
        total += a[i]
    }
    return total
}

fn bump(a: mut []i64) {
    for i in 0..a.len {
        a[i] += 10
    }
}

fn main() {
    var arr: [2]i64 = [1, 2]
    bump(mut arr)
    print(sum(arr))

    var nested: [2][2]i64 = [[3, 4], [5, 6]]
    bump(mut nested[1])
    print(sum(nested[1]))

    arena a(256) {
        var sl: []i64 = alloc_filled(mut a, 2, 7)
        bump(mut sl)
        print(sum(sl))

        var ls: List[i64] = alloc_list(mut a, 4)
        append(mut ls, 8)
        append(mut ls, 9)
        bump(mut ls)
        print(sum(ls))

        var p: Pool[i64] = alloc_pool(mut a, 4)
        let h1 = insert(mut p, 10)
        let h2 = insert(mut p, 11)
        bump(mut p.rows)
        print(sum(p.rows))
    }
}
`
	out, stop, _ := runCollect(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "23\n31\n34\n37\n41\n"
	if out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
}
