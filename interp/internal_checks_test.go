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
	pool := &poolObj{mem: &memObj{buf: make([]byte, 8)}, elemSize: 8, elemType: TypeI64}
	psTyp := &Type{Kind: TyStruct, Name: "PS", IsPoolStruct: true}
	ps := &poolStructObj{typ: psTyp, mem: &memObj{buf: make([]byte, 8)}, pools: []*poolObj{pool}}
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
	lh := &listHeader{mem: &memObj{buf: make([]byte, 8)}, elemType: TypeU8}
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
	sv := &sliceView{mem: &memObj{buf: make([]byte, 4)}, elemType: TypeU8, length: 4}
	lh := &listHeader{mem: &memObj{buf: make([]byte, 4)}, elemType: TypeU8}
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
		src := `fn write_val(a: mut [2]i64) {
    a[1] = 99
}

fn main() {
    var x: i64 = 1
    var y: i64 = 2
    write_val(mut x)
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
				{op: opPushArgBorrow, typ: TypeI64, flag: true, extra: &instrExtra{name: "g"}},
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
			src: `fn write_val(a: mut []u8) {
    a[1] = 99
}

fn main() {
    var x: [2]i64 = [1, 2]
    write_val(mut x)
    print(x[0])
}
`,
		},
		{
			name: "program_slice_i64_as_mut_slice_u8",
			src: `fn write_val(a: mut []u8) {
    a[1] = 99
}

fn main() {
    arena a(64) {
        var x: []i64 = alloc_zeroed(mut a, 2)
        write_val(mut x)
        print(x[0])
    }
}
`,
		},
		{
			name: "program_slice_i8_as_mut_slice_u8",
			src: `fn write_val(a: mut []u8) {
    a[1] = 99
}

fn main() {
    arena a(64) {
        var x: []i8 = alloc_zeroed(mut a, 2)
        write_val(mut x)
        print(x[0])
    }
}
`,
		},
		{
			name: "program_array_i8_as_mut_slice_u8",
			src: `fn write_val(a: mut []u8) {
    a[1] = 99
}

fn main() {
    var x: [2]i8 = [1, 2]
    write_val(mut x)
    print(x[0])
}
`,
		},
		{
			name: "program_list_i64_as_mut_list_u8",
			src: `fn write_val(a: mut List[u8]) {
    append(mut a, 99)
}

fn main() {
    arena a(64) {
        var x: List[i64] = alloc_list(mut a, 4)
        append(mut x, 1)
        write_val(mut x)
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

fn write_val(s: mut Big) {
    let h = insert(mut s.p, 99)
    print(s.p.rows.len)
}

fn main() {
    arena a(256) {
        var s: Small = Small{p: alloc_pool(mut a, 4)}
        write_val(mut s)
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
		arrI8 := NewArrayType(TypeI8, 2)
		sliceU8 := NewSliceType(TypeU8)
		sliceI8 := NewSliceType(TypeI8)
		sliceI64 := NewSliceType(TypeI64)
		listU8 := NewListType(TypeU8)
		listI64 := NewListType(TypeI64)
		poolU8 := NewPoolType(TypeU8)
		poolI64 := NewPoolType(TypeI64)
		rowsI64 := NewPoolRowsType(TypeI64)
		psU8 := ComputeStructLayout("PSU8", []StructField{{Name: "p", Type: poolU8}})
		psI64 := ComputeStructLayout("PSI64", []StructField{{Name: "p", Type: poolI64}})
		plainStruct := ComputeStructLayout("Plain", []StructField{{Name: "x", Type: TypeI64}})
		sameA := ComputeStructLayout("SameA", []StructField{{Name: "x", Type: TypeI64}, {Name: "y", Type: TypeI64}})
		sameB := ComputeStructLayout("SameB", []StructField{{Name: "x", Type: TypeI64}, {Name: "y", Type: TypeI64}})
		soaA := NewSoaSliceType(sameA)
		soaB := NewSoaSliceType(sameB)

		svI64 := &sliceView{mem: mem, elemType: TypeI64, length: 2}
		svI8 := &sliceView{mem: mem, elemType: TypeI8, length: 2}
		svU8 := &sliceView{mem: mem, elemType: TypeU8, length: 2}
		svSoaA := &soaSliceView{mem: mem, elemType: sameA, length: 2}
		lhI64 := &listHeader{mem: mem, elemType: TypeI64, length: 2, capacity: 2}
		lhU8 := &listHeader{mem: mem, elemType: TypeU8, length: 2, capacity: 2}
		pU8 := &poolObj{mem: mem, elemSize: 1, elemType: TypeU8, length: 1}
		pI64 := &poolObj{mem: mem, elemSize: 8, elemType: TypeI64, length: 1}
		psU8Obj := &poolStructObj{typ: psU8, mem: mem, pools: []*poolObj{pU8}}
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
			{"array_i8_as_slice_u8", placeRef{mem: mem, off: 0, typ: arrI8}, sliceU8, true},
			{"slice_i64_as_slice_u8", placeRef{ref: svI64, typ: sliceI64}, sliceU8, true},
			{"slice_i8_as_slice_u8", placeRef{ref: svI8, typ: sliceI8}, sliceU8, true},
			{"soa_slice_same_layout_mismatch", placeRef{ref: svSoaA, typ: soaA}, soaB, true},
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

// 5.8, 9.6, 21.5: binding a value held by reference (slice, column slice, list,
// pool, pool struct) with a mismatched kind or element type must fail with an
// internal error before any access, for variables, parameters, results, fields
// of pool structs and globals.
func TestRefBindingTypeMismatch(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name    string
		src     string
		wantMsg string
	}{
		// Variable bindings without any subsequent access (must fail at binding).
		{
			name: "var_slice_mismatch",
			src: `fn main() {
    arena a(64) {
        var xs: []u8 = alloc_zeroed(mut a, 2)
        var ys: []i64 = xs
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		{
			name: "var_soa_slice_mismatch",
			src: `struct Small {
    x: u8
}

struct Wide {
    x: i64
    y: i64
}

fn main() {
    arena a(64) {
        var xs: soa []Small = alloc_zeroed(mut a, 2)
        var ys: soa []Wide = xs
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
		{
			name: "var_list_mismatch",
			src: `fn main() {
    arena a(64) {
        var xs: List[u8] = alloc_list(mut a, 4)
        var ys: List[i64] = xs
    }
}
`,
			wantMsg: "list element type mismatch",
		},
		{
			name: "var_pool_mismatch",
			src: `fn main() {
    arena a(128) {
        var xs: Pool[u8] = alloc_pool(mut a, 2)
        var ys: Pool[i64] = xs
    }
}
`,
			wantMsg: "pool element type mismatch",
		},
		{
			name: "var_pool_struct_mismatch",
			src: `struct SmallWorld {
    p: Pool[u8]
}

struct WideWorld {
    p: Pool[i64]
}

fn main() {
    arena a(128) {
        var w: WideWorld = SmallWorld{p: alloc_pool(mut a, 2)}
    }
}
`,
			wantMsg: "pool struct type mismatch",
		},
		// Parameter bindings (ref, mut and value).
		{
			name: "param_slice_mismatch",
			src: `fn take(ys: ref []i64) {
}

fn main() {
    arena a(64) {
        var xs: []u8 = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_slice_val_mismatch",
			src: `fn take(ys: []i64) {
}

fn main() {
    arena a(64) {
        var xs: []u8 = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		{
			name: "param_soa_slice_mismatch",
			src: `struct Small {
    x: u8
}

struct Wide {
    x: i64
    y: i64
}

fn take(ys: ref soa []Wide) {
}

fn main() {
    arena a(64) {
        var xs: soa []Small = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_soa_slice_val_mismatch",
			src: `struct Small {
    x: u8
}

struct Wide {
    x: i64
    y: i64
}

fn take(ys: soa []Wide) {
}

fn main() {
    arena a(64) {
        var xs: soa []Small = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
		{
			name: "param_list_mismatch",
			src: `fn take(ys: ref List[i64]) {
}

fn main() {
    arena a(64) {
        var xs: List[u8] = alloc_list(mut a, 4)
        take(xs)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_list_val_mismatch",
			src: `fn take(ys: List[i64]) {
}

fn main() {
    arena a(64) {
        var xs: List[u8] = alloc_list(mut a, 4)
        take(xs)
    }
}
`,
			wantMsg: "list element type mismatch",
		},
		{
			name: "param_pool_ref_mismatch",
			src: `fn take(p: ref Pool[i64]) {
}

fn main() {
    arena a(128) {
        var p: Pool[u8] = alloc_pool(mut a, 2)
        take(p)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_pool_mut_mismatch",
			src: `fn take(p: mut Pool[i64]) {
}

fn main() {
    arena a(128) {
        var p: Pool[u8] = alloc_pool(mut a, 2)
        take(mut p)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_pool_struct_ref_mismatch",
			src: `struct SmallWorld {
    p: Pool[u8]
}

struct WideWorld {
    p: Pool[i64]
}

fn take(w: ref WideWorld) {
}

fn main() {
    arena a(128) {
        var w: SmallWorld = SmallWorld{p: alloc_pool(mut a, 2)}
        take(w)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_pool_struct_mut_mismatch",
			src: `struct SmallWorld {
    p: Pool[u8]
}

struct WideWorld {
    p: Pool[i64]
}

fn take(w: mut WideWorld) {
}

fn main() {
    arena a(128) {
        var w: SmallWorld = SmallWorld{p: alloc_pool(mut a, 2)}
        take(mut w)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_pool_struct_ref_temp_mismatch",
			src: `struct SmallWorld {
    p: Pool[u8]
}

struct WideWorld {
    p: Pool[i64]
}

fn take(w: ref WideWorld) {
}

fn main() {
    arena a(128) {
        take(SmallWorld{p: alloc_pool(mut a, 2)})
    }
}
`,
			wantMsg: "pool struct type mismatch",
		},
		// Result bindings (must fail on return before any access by caller).
		{
			name: "result_slice_mismatch",
			src: `fn bad(a: mut Arena) -> []i64 {
    var xs: []u8 = alloc_zeroed(mut a, 2)
    return xs
}

fn main() {
    arena a(64) {
        bad(mut a)
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		{
			name: "result_soa_slice_mismatch",
			src: `struct Small {
    x: u8
}

struct Wide {
    x: i64
    y: i64
}

fn bad(a: mut Arena) -> soa []Wide {
    var xs: soa []Small = alloc_zeroed(mut a, 2)
    return xs
}

fn main() {
    arena a(64) {
        bad(mut a)
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
		{
			name: "result_list_mismatch",
			src: `fn bad(a: mut Arena) -> List[i64] {
    var xs: List[u8] = alloc_list(mut a, 4)
    return xs
}

fn main() {
    arena a(64) {
        bad(mut a)
    }
}
`,
			wantMsg: "list element type mismatch",
		},
		// Field of a pool struct.
		{
			name: "pool_struct_field_mismatch",
			src: `struct WideWorld {
    p: Pool[i64]
}

fn main() {
    arena a(128) {
        var p: Pool[u8] = alloc_pool(mut a, 2)
        var w: WideWorld = WideWorld{p: p}
    }
}
`,
			wantMsg: "pool element type mismatch",
		},
		// Same-size slice (5.8, 6.20): []u8 place against []i8 value.
		{
			name: "var_slice_u8_from_i8",
			src: `fn main() {
    arena a(64) {
        var xs: []i8 = alloc_zeroed(mut a, 2)
        var ys: []u8 = xs
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		{
			name: "param_slice_u8_from_i8",
			src: `fn take(ys: ref []u8) {
}

fn main() {
    arena a(64) {
        var xs: []i8 = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_slice_val_u8_from_i8",
			src: `fn take(ys: []u8) {
}

fn main() {
    arena a(64) {
        var xs: []i8 = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		{
			name: "result_slice_u8_from_i8",
			src: `fn bad(a: mut Arena) -> []u8 {
    var xs: []i8 = alloc_zeroed(mut a, 2)
    return xs
}

fn main() {
    arena a(64) {
        bad(mut a)
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		// Same-layout column slices (5.8, 21.1): two structs with equal layout
		// and different names.
		{
			name: "var_soa_slice_same_layout_mismatch",
			src: `struct PairA {
    x: i64
    y: i64
}

struct PairB {
    x: i64
    y: i64
}

fn main() {
    arena a(64) {
        var xs: soa []PairA = alloc_zeroed(mut a, 2)
        var ys: soa []PairB = xs
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
		{
			name: "param_soa_slice_same_layout_mismatch",
			src: `struct PairA {
    x: i64
    y: i64
}

struct PairB {
    x: i64
    y: i64
}

fn take(ys: ref soa []PairB) {
}

fn main() {
    arena a(64) {
        var xs: soa []PairA = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "param_soa_slice_val_same_layout_mismatch",
			src: `struct PairA {
    x: i64
    y: i64
}

struct PairB {
    x: i64
    y: i64
}

fn take(ys: soa []PairB) {
}

fn main() {
    arena a(64) {
        var xs: soa []PairA = alloc_zeroed(mut a, 2)
        take(xs)
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
		{
			name: "result_soa_slice_same_layout_mismatch",
			src: `struct PairA {
    x: i64
    y: i64
}

struct PairB {
    x: i64
    y: i64
}

fn bad(a: mut Arena) -> soa []PairB {
    var xs: soa []PairA = alloc_zeroed(mut a, 2)
    return xs
}

fn main() {
    arena a(64) {
        bad(mut a)
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, tc.wantMsg) {
				t.Fatalf("stop = %+v, want internal error containing %q", stop, tc.wantMsg)
			}
		})
	}

	// Global binding mismatch (direct evaluator check via setGlobal).
	t.Run("global_slice_mismatch", func(t *testing.T) {
		t.Parallel()
		ev := newConstEvaluator(1)
		sv := &sliceView{mem: &memObj{buf: make([]byte, 4)}, elemType: TypeU8, length: 4}
		expectInternal(t, "global_slice_mismatch", "slice element type mismatch", func() {
			ev.setGlobal(0, NewSliceType(TypeI64), Value{ref: sv})
		})
	})

	t.Run("global_slice_u8_from_i8", func(t *testing.T) {
		t.Parallel()
		ev := newConstEvaluator(1)
		sv := &sliceView{mem: &memObj{buf: make([]byte, 4)}, elemType: TypeI8, length: 4}
		expectInternal(t, "global_slice_u8_from_i8", "slice element type mismatch", func() {
			ev.setGlobal(0, NewSliceType(TypeU8), Value{ref: sv})
		})
	})
}

// 5.8, 6.20, 21.5: valid neighbors of TestRefBindingTypeMismatch, including
// both identical type pointers and structurally equal types written twice.
func TestRefBindingValidNeighbors(t *testing.T) {
	t.Parallel()
	src := `struct Small {
    x: u8
    y: [2]i64
}

struct World {
    p: Pool[[2]i64]
}

fn sum_slice(xs: ref []i64) -> i64 {
    return xs[0] + xs[1]
}

fn bump_pairs(xs: mut [][2]i64) {
    xs[0][1] += 5
}

fn sum_soa(xs: ref soa []Small) -> i64 {
    return i64(xs[0].x) + xs[0].y[1]
}

fn bump_list(xs: mut List[[2]i64]) {
    append(mut xs, [3, 4])
}

fn count_world(w: mut World) -> i64 {
    let h = insert(mut w.p, [10, 20])
    match get(w.p, h) {
        Some(v) {
            return v[0] + v[1]
        }
        None {
            return 0
        }
    }
}

fn main() {
    arena a(512) {
        var sl: []i64 = alloc_filled(mut a, 2, 4)
        print(sum_slice(sl))

        var pairs: [][2]i64 = alloc_zeroed(mut a, 1)
        pairs[0] = [1, 2]
        bump_pairs(mut pairs)
        print(pairs[0][1])

        var cols: soa []Small = alloc_filled(mut a, 1, Small{x: 3, y: [8, 9]})
        print(sum_soa(cols))

        var ls: List[[2]i64] = alloc_list(mut a, 2)
        bump_list(mut ls)
        print(ls[0][0] + ls[0][1])

        var w: World = World{p: alloc_pool(mut a, 2)}
        print(count_world(mut w))
    }
}
`
	out, stop, _ := runCollect(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "8\n7\n12\n7\n30\n"
	if out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
}

// 6.20, 21.5: a temporary array borrowed as a slice with another element type
// must end in an internal error instead of panicking in readVal or misreading.
func TestTempSliceTypeMismatch(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "temp_array_u8_as_ref_slice_i64",
			src: `fn small() -> [1]u8 {
    return [7]
}

fn take(xs: ref []i64) {
}

fn main() {
    take(small())
}
`,
			wantMsg: "cannot borrow temporary as slice",
		},
		{
			name: "temp_array_i64_to_is_utf8",
			src: `fn small() -> [1]i64 {
    return [65]
}

fn main() {
    is_utf8(small())
}
`,
			wantMsg: "cannot borrow temporary as slice",
		},
		{
			name: "temp_slice_i64_to_is_utf8",
			src: `fn make_slice(a: mut Arena) -> []i64 {
    return alloc_filled(mut a, 1, 65)
}

fn main() {
    arena a(64) {
        is_utf8(make_slice(mut a))
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		{
			name: "temp_soa_array_is_no_soa_slice",
			src: `struct Small {
    x: u8
}

fn small() -> soa [1]Small {
    return zeroed()
}

fn take(xs: ref soa []Small) {
}

fn main() {
    take(small())
}
`,
			wantMsg: "expected column slice",
		},
		{
			name: "temp_soa_slice_mismatch",
			src: `struct Small {
    x: u8
}

struct Wide {
    x: i64
    y: i64
}

fn make_small(a: mut Arena) -> soa []Small {
    return alloc_zeroed(mut a, 2)
}

fn take(xs: ref soa []Wide) {
}

fn main() {
    arena a(64) {
        take(make_small(mut a))
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
		{
			name: "temp_array_i8_as_ref_slice_u8",
			src: `fn small() -> [1]i8 {
    return [7]
}

fn take(xs: ref []u8) {
}

fn main() {
    take(small())
}
`,
			wantMsg: "cannot borrow temporary as slice",
		},
		{
			name: "temp_slice_i8_to_is_utf8",
			src: `fn make_slice(a: mut Arena) -> []i8 {
    return alloc_filled(mut a, 1, 65)
}

fn main() {
    arena a(64) {
        is_utf8(make_slice(mut a))
    }
}
`,
			wantMsg: "slice element type mismatch",
		},
		{
			name: "temp_soa_slice_same_layout_mismatch",
			src: `struct PairA {
    x: i64
    y: i64
}

struct PairB {
    x: i64
    y: i64
}

fn make_a(a: mut Arena) -> soa []PairA {
    return alloc_zeroed(mut a, 2)
}

fn take(xs: ref soa []PairB) {
}

fn main() {
    arena a(64) {
        take(make_a(mut a))
    }
}
`,
			wantMsg: "column slice element type mismatch",
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, tc.wantMsg) {
				t.Fatalf("stop = %+v, want internal error containing %q", stop, tc.wantMsg)
			}
		})
	}

	// Valid neighbors: array literal with matching element type (same type and
	// equal array type written twice), and is_utf8 on []u8 array literal.
	t.Run("valid_neighbors", func(t *testing.T) {
		t.Parallel()
		src := `fn sum_u8(xs: ref []u8) -> i64 {
    return i64(xs[0]) + i64(xs[1])
}

fn sum_pairs(xs: ref [][2]i64) -> i64 {
    return xs[0][0] + xs[1][1]
}

fn main() {
    print(sum_u8([3, 4]))
    print(sum_pairs([[1, 2], [3, 4]]))
    print(is_utf8([65, 66]))
}
`
		out, stop, _ := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out != "7\n5\ntrue\n" {
			t.Fatalf("stdout = %q, want %q", out, "7\n5\ntrue\n")
		}
	})
}

// 5.12, 6.20: a place derived from a str is read-only (assignment, compound
// assignment and mut borrow end in an internal error, directly or forwarded
// through ref parameters), and a str never becomes a slice.
func TestStrReadOnlyAndNotSlice(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name    string
		src     string
		wantMsg string
		// Clear the mut flag of each opPushArgBorrow so the check at the borrow
		// is skipped and the check at the assignment is tested.
		clearBorrowMut bool
	}{
		{
			name: "assign_literal_byte",
			src: `fn main() {
    var s = "a"
    s[0] = 255
}
`,
			wantMsg: "cannot assign to read-only place",
		},
		{
			name: "assign_copy_string_byte",
			src: `fn main() {
    arena a(64) {
        var s: str = copy_string(mut a, [97])
        s[0] = 98
    }
}
`,
			wantMsg: "cannot assign to read-only place",
		},
		{
			name: "compound_assign_str_byte",
			src: `fn main() {
    var s = "a"
    s[0] += 1
}
`,
			wantMsg: "cannot assign to read-only place",
		},
		{
			name: "mut_borrow_str_byte",
			src: `fn bump(b: mut u8) {
    b += 1
}

fn main() {
    var s = "a"
    bump(mut s[0])
}
`,
			wantMsg: "cannot borrow read-only place as mut",
		},
		{
			name: "mut_borrow_forwarded_once",
			src: `fn bump(b: mut u8) {
    b += 1
}

fn forward(b: ref u8) {
    bump(mut b)
}

fn main() {
    var s = "a"
    forward(s[0])
}
`,
			wantMsg: "cannot borrow read-only place as mut",
		},
		{
			name: "mut_borrow_forwarded_twice",
			src: `fn bump(b: mut u8) {
    b += 1
}

fn forward2(b: ref u8) {
    bump(mut b)
}

fn forward1(b: ref u8) {
    forward2(b)
}

fn main() {
    var s = "a"
    forward1(s[0])
}
`,
			wantMsg: "cannot borrow read-only place as mut",
		},
		{
			name: "assign_forwarded_once",
			src: `fn write(b: mut u8) {
    b = 98
}

fn main() {
    var s = "a"
    write(mut s[0])
}
`,
			wantMsg:        "cannot assign to read-only place",
			clearBorrowMut: true,
		},
		{
			name: "assign_forwarded_twice",
			src: `fn write2(b: mut u8) {
    b = 98
}

fn write1(b: ref u8) {
    write2(mut b)
}

fn main() {
    var s = "a"
    write1(s[0])
}
`,
			wantMsg:        "cannot assign to read-only place",
			clearBorrowMut: true,
		},
		{
			name: "compound_assign_forwarded_once",
			src: `fn inc(b: mut u8) {
    b += 1
}

fn main() {
    var s = "a"
    inc(mut s[0])
}
`,
			wantMsg:        "cannot assign to read-only place",
			clearBorrowMut: true,
		},
		{
			name: "compound_assign_forwarded_twice",
			src: `fn inc2(b: mut u8) {
    b += 1
}

fn inc1(b: ref u8) {
    inc2(mut b)
}

fn main() {
    var s = "a"
    inc1(s[0])
}
`,
			wantMsg:        "cannot assign to read-only place",
			clearBorrowMut: true,
		},
		{
			name: "str_literal_to_slice_var",
			src: `fn main() {
    var xs: []u8 = "a"
}
`,
			wantMsg: "expected slice",
		},
		{
			name: "str_var_to_slice_var",
			src: `fn main() {
    var s = "a"
    var xs: []u8 = s
}
`,
			wantMsg: "expected slice",
		},
		{
			name: "str_literal_to_ref_slice_param",
			src: `fn take(xs: ref []u8) {
}

fn main() {
    take("a")
}
`,
			wantMsg: "expected slice",
		},
		{
			name: "str_var_to_ref_slice_param",
			src: `fn take(xs: ref []u8) {
}

fn main() {
    var s = "a"
    take(s)
}
`,
			wantMsg: "cannot borrow type kind",
		},
		{
			name: "str_to_is_utf8",
			src: `fn main() {
    is_utf8("a")
}
`,
			wantMsg: "expected slice",
		},
		{
			name: "str_returned_as_slice",
			src: `fn bad() -> []u8 {
    return "a"
}

fn main() {
    bad()
}
`,
			wantMsg: "expected slice",
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cp := mustCheck(t, tc.src)
			var origStrings []string
			for _, fn := range cp.Program.Funcs {
				for i := range fn.code {
					if tc.clearBorrowMut && fn.code[i].op == opPushArgBorrow {
						fn.code[i].flag = false
					}
					if fn.code[i].op == opPushString {
						origStrings = append(origStrings, string(fn.code[i].extra.bytes))
					}
				}
			}
			_, stop, _ := runCheckedCollect(cp)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, tc.wantMsg) {
				t.Fatalf("stop = %+v, want internal error containing %q", stop, tc.wantMsg)
			}
			idx := 0
			for _, fn := range cp.Program.Funcs {
				for _, ins := range fn.code {
					if ins.op == opPushString {
						if got := string(ins.extra.bytes); got != origStrings[idx] {
							t.Fatalf("string literal mutated: got %q, want %q", got, origStrings[idx])
						}
						idx++
					}
				}
			}
		})
	}

	// Valid neighbors: reading str bytes, ref borrow of str and of str element
	// through one and two ref parameters.
	t.Run("valid_neighbors", func(t *testing.T) {
		t.Parallel()
		src := `fn read_byte(b: ref u8) -> u8 {
    return b
}

fn read_byte_twice(b: ref u8) -> u8 {
    return read_byte(b)
}

fn read_str(s: ref str) -> u8 {
    return s[0]
}

fn main() {
    let s = "ab"
    print(read_byte(s[1]))
    print(read_byte_twice(s[1]))
    print(read_str(s))
    print(read_str("z"))
}
`
		out, stop, _ := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out != "98\n98\n97\n122\n" {
			t.Fatalf("stdout = %q, want %q", out, "98\n98\n97\n122\n")
		}
	})
}

func TestMakeTempSliceInternalErrors(t *testing.T) {
	t.Parallel()

	sliceI64 := NewSliceType(TypeI64)
	arrI64x2 := NewArrayType(TypeI64, 2)
	arrI32x2 := NewArrayType(TypeI32, 2)

	t.Run("wrong_element_type", func(t *testing.T) {
		t.Parallel()
		expectInternal(t, "wrong_element_type", "cannot borrow temporary as slice", func() {
			makeTempSlice(sliceI64, arrI32x2, Value{ref: make([]byte, arrI32x2.Size)})
		})
	})

	t.Run("nil_arg_type", func(t *testing.T) {
		t.Parallel()
		expectInternal(t, "nil_arg_type", "cannot borrow temporary as slice", func() {
			makeTempSlice(sliceI64, nil, Value{ref: make([]byte, 8)})
		})
	})

	t.Run("non_array_arg_type", func(t *testing.T) {
		t.Parallel()
		expectInternal(t, "non_array_arg_type", "cannot borrow temporary as slice", func() {
			makeTempSlice(sliceI64, TypeI64, Value{u: 1})
		})
	})

	t.Run("wrong_size", func(t *testing.T) {
		t.Parallel()
		expectInternal(t, "wrong_size", "temporary array size mismatch", func() {
			makeTempSlice(sliceI64, arrI64x2, Value{ref: make([]byte, arrI64x2.Size-1)})
		})
	})

	t.Run("non_bytes_value", func(t *testing.T) {
		t.Parallel()
		expectInternal(t, "non_bytes_value", "temporary array size mismatch", func() {
			makeTempSlice(sliceI64, arrI64x2, Value{u: 42})
		})
	})

	t.Run("valid", func(t *testing.T) {
		t.Parallel()
		buf := make([]byte, arrI64x2.Size)
		slot := makeTempSlice(sliceI64, arrI64x2, Value{ref: buf})
		sv, ok := slot.ref.(*sliceView)
		if !ok || sv == nil {
			t.Fatalf("slot.ref = %T, want *sliceView", slot.ref)
		}
		if sv.length != arrI64x2.Len || !sameType(sv.elemType, sliceI64.Elem) || sv.off != 0 || len(sv.mem.buf) != len(buf) {
			t.Fatalf("unexpected sliceView: %+v", sv)
		}
	})
}
