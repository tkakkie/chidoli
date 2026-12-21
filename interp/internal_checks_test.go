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
