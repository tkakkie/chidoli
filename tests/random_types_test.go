package tests

import (
	"fmt"
	"strings"
	"testing"
)

// Type rules shared by the random program generators (random_gen_test.go and
// random_views_test.go): one Go type for a generated type, how two of them
// compare (5.8), how one is written in Chidoli, and whether using a place of
// it as a value needs `copy` (9.1, 9.3, 9.6). A kind that a rule does not
// handle panics with its name instead of producing a wrong program.

type genKind int

const (
	gkPrim genKind = iota
	gkArray
	gkStruct
	gkSlice
	gkList
	gkStr
	gkArena
	gkUnion
	gkOption
	gkResult
	gkVec
	gkSoaArray
	gkSoaSlice
)

var genKindNames = [...]string{
	"prim", "array", "struct", "slice", "list", "str", "Arena",
	"union", "Option", "Result", "vec", "soa_array", "soa_slice",
}

func (k genKind) String() string {
	if k >= 0 && int(k) < len(genKindNames) {
		return genKindNames[k]
	}
	return fmt.Sprintf("genKind(%d)", int(k))
}

// unhandledKind stops the generator on a kind that a rule does not handle.
func unhandledKind(rule string, k genKind) {
	panic(fmt.Sprintf("random generator: %s does not handle type kind %v", rule, k))
}

type (
	genType struct {
		kind              genKind
		prim              primInfo
		elem, errTyp      *genType
		arrLen, structIdx int
		unionIdx          int
		vecLen            int
		arrLenStr         string
	}
	genField struct {
		name string
		typ  genType
	}
	genStruct struct {
		name   string
		fields []genField
	}
	genCase struct {
		name       string
		hasPayload bool
		payload    genType
	}
	genUnion struct {
		name  string
		cases []genCase
	}
)

func (t genType) isValue() bool {
	return t.kind == gkPrim || t.kind == gkArray || t.kind == gkStruct || t.kind == gkVec || t.kind == gkSoaArray || t.isTagged()
}
func (t genType) isTagged() bool {
	return t.kind == gkUnion || t.kind == gkOption || t.kind == gkResult
}
func (t genType) isView() bool {
	return t.kind == gkSlice || t.kind == gkList || t.kind == gkStr || t.kind == gkSoaSlice
}
func (t genType) isVec() bool       { return t.kind == gkVec }
func (t genType) isBool() bool      { return t.kind == gkPrim && t.prim.name == "bool" }
func (t genType) isFloat() bool     { return t.kind == gkPrim && t.prim.isFloat }
func (t genType) isInt() bool       { return t.kind == gkPrim && !t.prim.isFloat && t.prim.name != "bool" }
func (t genType) isSignedInt() bool { return t.isInt() && t.prim.signed }
func (t genType) isNumeric() bool   { return t.isInt() || t.isFloat() }

// equal reports whether t and o are the same type (5.8).
func (t genType) equal(o genType) bool {
	for _, k := range []genKind{t.kind, o.kind} {
		if k < gkPrim || k > gkSoaSlice {
			unhandledKind("equal", k)
		}
	}
	if t.kind != o.kind {
		return false
	}
	switch t.kind {
	case gkPrim:
		return t.prim.name == o.prim.name
	case gkArray, gkSoaArray:
		return t.arrLen == o.arrLen && t.elem.equal(*o.elem)
	case gkStruct:
		return t.structIdx == o.structIdx
	case gkSlice, gkList, gkOption, gkSoaSlice:
		return t.elem.equal(*o.elem)
	case gkStr, gkArena:
		return true
	case gkUnion:
		return t.unionIdx == o.unionIdx
	case gkResult:
		return t.elem.equal(*o.elem) && t.errTyp.equal(*o.errTyp)
	case gkVec:
		return t.vecLen == o.vecLen
	}
	unhandledKind("equal", t.kind)
	return false
}

// name writes t in Chidoli syntax.
func (t genType) name(structs []genStruct, unions ...genUnion) string {
	switch t.kind {
	case gkPrim:
		return t.prim.name
	case gkArray:
		return fmt.Sprintf("[%s]%s", t.arrLenStr, t.elem.name(structs, unions...))
	case gkStruct:
		return structs[t.structIdx].name
	case gkSlice:
		return "[]" + t.elem.name(structs, unions...)
	case gkList:
		return "List[" + t.elem.name(structs, unions...) + "]"
	case gkStr:
		return "str"
	case gkArena:
		return "Arena"
	case gkUnion:
		return unions[t.unionIdx].name
	case gkOption:
		return "Option[" + t.elem.name(structs, unions...) + "]"
	case gkResult:
		return fmt.Sprintf("Result[%s, %s]", t.elem.name(structs, unions...), t.errTyp.name(structs, unions...))
	case gkVec:
		return fmt.Sprintf("Vec%d", t.vecLen)
	case gkSoaArray:
		return fmt.Sprintf("soa [%s]%s", t.arrLenStr, t.elem.name(structs, unions...))
	case gkSoaSlice:
		return "soa []" + t.elem.name(structs, unions...)
	}
	unhandledKind("name", t.kind)
	return ""
}

// explicitCopy reports whether t is an explicit-copy type (5.7, 21.1): an array,
// a column array, a struct with a field of an explicit-copy type, or a union,
// Option or Result with any payload of an explicit-copy type. Views and Arena
// are not (they are never copied, 9.6, 21.4).
func (t genType) explicitCopy(structs []genStruct, unions ...genUnion) bool {
	switch t.kind {
	case gkPrim, gkVec, gkSlice, gkList, gkStr, gkArena, gkSoaSlice:
		return false
	case gkArray, gkSoaArray:
		return true
	case gkStruct:
		for _, f := range structs[t.structIdx].fields {
			if f.typ.explicitCopy(structs, unions...) {
				return true
			}
		}
		return false
	case gkUnion:
		for _, c := range unions[t.unionIdx].cases {
			if c.hasPayload && c.payload.explicitCopy(structs, unions...) {
				return true
			}
		}
		return false
	case gkOption:
		return t.elem.explicitCopy(structs, unions...)
	case gkResult:
		return t.elem.explicitCopy(structs, unions...) || t.errTyp.explicitCopy(structs, unions...)
	}
	unhandledKind("explicitCopy", t.kind)
	return false
}

// placeAsValue writes the place code, of type t, used as a value: wrapped in
// `copy` for an explicit-copy type (9.3), as it is otherwise (9.1). A view or
// Arena place is never used as a value (E6003, 9.6), so asking is a
// generator bug.
func (t genType) placeAsValue(code string, structs []genStruct, unions ...genUnion) string {
	if !t.isValue() {
		unhandledKind("placeAsValue", t.kind)
	}
	if t.explicitCopy(structs, unions...) {
		return "copy(" + code + ")"
	}
	return code
}

func alignUp(n, align int64) int64 {
	return (n + align - 1) / align * align
}

// poolArenaStep advances an arena's used byte count by one alloc_pool(mut a, capN)
// of elements of size elemSize, following 20.4.
func poolArenaStep(used, elemSize, capN int64) int64 {
	s := alignUp(used, 8)
	r := alignUp(s+capN*12, 8)
	return r + capN*elemSize
}

var vecFieldNames = [4]string{"x", "y", "z", "w"}

// elemFields returns the fields of a struct or vector element type for soa (21.1, 21.2).
func elemFields(elem genType, structs []genStruct) []genField {
	switch elem.kind {
	case gkStruct:
		return structs[elem.structIdx].fields
	case gkVec:
		f32 := genType{kind: gkPrim, prim: floatPrims[0]}
		fs := make([]genField, elem.vecLen)
		for i := range fs {
			fs[i] = genField{name: vecFieldNames[i], typ: f32}
		}
		return fs
	default:
		unhandledKind("elemFields", elem.kind)
		return nil
	}
}

// soaArrayLayout returns the size and alignment of soa [n]elem (21.2).
func soaArrayLayout(n int64, elem genType, structs []genStruct, unions []genUnion) (size, align int64) {
	fields := elemFields(elem, structs)
	if n == 0 {
		return int64(len(fields)), 1
	}
	var off int64
	align = 1
	for _, f := range fields {
		fs, fa := f.typ.layout(structs, unions...)
		if fa > align {
			align = fa
		}
		off = alignUp(off, fa) + n*fs
	}
	return alignUp(off, align), align
}

// soaArenaStep advances an arena's used byte count by one alloc_zeroed or
// alloc_filled of a column slice soa []elem of n elements (21.6).
func soaArenaStep(used, n int64, elem genType, structs []genStruct, unions ...genUnion) int64 {
	if n == 0 {
		return used
	}
	_, ea := elem.layout(structs, unions...)
	sz, _ := soaArrayLayout(n, elem, structs, unions)
	return alignUp(used, ea) + sz
}

func unionLayout(payloads []genType, structs []genStruct, unions []genUnion) (size, align int64) {
	if len(payloads) == 0 {
		return 4, 4
	}
	var maxSize, maxAlign int64
	for _, p := range payloads {
		ps, pa := p.layout(structs, unions...)
		if ps > maxSize {
			maxSize = ps
		}
		if pa > maxAlign {
			maxAlign = pa
		}
	}
	align = maxAlign
	if align < 4 {
		align = 4
	}
	off := alignUp(4, maxAlign)
	return alignUp(off+maxSize, align), align
}

// layout returns the size and alignment of t in bytes, following 5.5 and 5.11.
func (t genType) layout(structs []genStruct, unions ...genUnion) (size, align int64) {
	switch t.kind {
	case gkPrim:
		switch t.prim.name {
		case "i8", "u8", "bool":
			return 1, 1
		case "i16", "u16":
			return 2, 2
		case "i32", "u32", "f32":
			return 4, 4
		case "i64", "u64", "f64":
			return 8, 8
		}
		panic(fmt.Sprintf("random generator: layout does not handle prim %q", t.prim.name))
	case gkArray:
		if t.arrLen == 0 {
			return 1, 1
		}
		es, ea := t.elem.layout(structs, unions...)
		return int64(t.arrLen) * es, ea
	case gkStruct:
		var off int64
		align = 1
		for _, f := range structs[t.structIdx].fields {
			fs, fa := f.typ.layout(structs, unions...)
			if fa > align {
				align = fa
			}
			off = alignUp(off, fa) + fs
		}
		return alignUp(off, align), align
	case gkUnion:
		var payloads []genType
		for _, c := range unions[t.unionIdx].cases {
			if c.hasPayload {
				payloads = append(payloads, c.payload)
			}
		}
		return unionLayout(payloads, structs, unions)
	case gkOption:
		return unionLayout([]genType{*t.elem}, structs, unions)
	case gkResult:
		return unionLayout([]genType{*t.elem, *t.errTyp}, structs, unions)
	case gkSlice, gkStr, gkSoaSlice:
		return 16, 8
	case gkList:
		return 24, 8
	case gkVec:
		return int64(t.vecLen) * 4, 4
	case gkSoaArray:
		return soaArrayLayout(int64(t.arrLen), *t.elem, structs, unions)
	}
	unhandledKind("layout", t.kind)
	return 0, 0
}

// TestRandomTypeRules checks the shared type rules on hand-made types: names
// and sameness (5.8), explicit-copy types (5.7) and `copy` on places (9.3,
// 9.6), and that an unknown kind panics with its name.
func TestRandomTypeRules(t *testing.T) {
	i32 := genType{kind: gkPrim, prim: intPrims[2]}
	arr := genType{kind: gkArray, elem: &i32, arrLen: 2, arrLenStr: "g_len"}
	structs := []genStruct{
		{name: "P", fields: []genField{{"x", i32}}},
		{name: "Q", fields: []genField{{"a", arr}, {"p", genType{kind: gkStruct}}}},
	}
	p, q := genType{kind: gkStruct, structIdx: 0}, genType{kind: gkStruct, structIdx: 1}
	unions := []genUnion{
		{name: "U0", cases: []genCase{{name: "A", hasPayload: true, payload: i32}, {name: "B"}}},
		{name: "U1", cases: []genCase{{name: "A", hasPayload: true, payload: q}, {name: "B"}}},
	}
	u0, u1 := genType{kind: gkUnion, unionIdx: 0}, genType{kind: gkUnion, unionIdx: 1}
	optP, optQ := genType{kind: gkOption, elem: &p}, genType{kind: gkOption, elem: &q}
	resP, resQ := genType{kind: gkResult, elem: &i32, errTyp: &u0}, genType{kind: gkResult, elem: &i32, errTyp: &u1}
	sl, ls := genType{kind: gkSlice, elem: &q}, genType{kind: gkList, elem: &i32}
	str, arena := genType{kind: gkStr}, genType{kind: gkArena}
	v2, v3, v4 := genType{kind: gkVec, vecLen: 2}, genType{kind: gkVec, vecLen: 3}, genType{kind: gkVec, vecLen: 4}
	soaArr := genType{kind: gkSoaArray, elem: &p, arrLen: 3, arrLenStr: "3"}
	soaArr0 := genType{kind: gkSoaArray, elem: &q, arrLen: 0, arrLenStr: "0"}
	soaSl := genType{kind: gkSoaSlice, elem: &p}

	for _, c := range []struct {
		typ        genType
		name, used string
	}{
		{i32, "i32", "v"},
		{arr, "[g_len]i32", "copy(v)"},
		{p, "P", "v"},
		{q, "Q", "copy(v)"},
		{u0, "U0", "v"},
		{u1, "U1", "copy(v)"},
		{optP, "Option[P]", "v"},
		{optQ, "Option[Q]", "copy(v)"},
		{resP, "Result[i32, U0]", "v"},
		{resQ, "Result[i32, U1]", "copy(v)"},
		{v2, "Vec2", "v"},
		{v3, "Vec3", "v"},
		{v4, "Vec4", "v"},
		{soaArr, "soa [3]P", "copy(v)"},
		{soaArr0, "soa [0]Q", "copy(v)"},
		{sl, "[]Q", ""},
		{soaSl, "soa []P", ""},
		{ls, "List[i32]", ""},
		{str, "str", ""},
		{arena, "Arena", ""},
	} {
		if got := c.typ.name(structs, unions...); got != c.name {
			t.Errorf("name: got %q, want %q", got, c.name)
		}
		if !c.typ.equal(c.typ) {
			t.Errorf("5.8: %s is not the same as itself", c.name)
		}
		if c.typ.explicitCopy(structs, unions...) != (c.used == "copy(v)") {
			t.Errorf("5.7: explicitCopy(%s) = %v", c.name, !(c.used == "copy(v)"))
		}
		if c.used != "" {
			if got := c.typ.placeAsValue("v", structs, unions...); got != c.used {
				t.Errorf("9.3: place of %s used as %q, want %q", c.name, got, c.used)
			}
		} else {
			expectKindPanic(t, "placeAsValue", c.typ.kind.String(), func() { c.typ.placeAsValue("v", structs, unions...) })
		}
	}

	// 5.8: an array's length is its value, not its spelling (g_len == 2 here).
	i64 := genType{kind: gkPrim, prim: intPrims[3]}
	arr2 := genType{kind: gkArray, elem: &i32, arrLen: 2, arrLenStr: "2"}
	if !arr.equal(arr2) || !arr2.equal(arr) {
		t.Errorf("5.8: [g_len]i32 and [2]i32 with g_len == 2 do not compare as the same")
	}
	// 5.8: two lists built separately with the same element type are the same.
	if ls2 := (genType{kind: gkList, elem: &genType{kind: gkPrim, prim: intPrims[2]}}); !ls.equal(ls2) {
		t.Errorf("5.8: two List[i32] do not compare as the same")
	}
	// 5.7, 9.3: an array nested in the second field still makes an explicit-copy type.
	nested := append(structs, genStruct{name: "R", fields: []genField{{"n", i32}, {"q", q}}})
	r := genType{kind: gkStruct, structIdx: 2}
	if got := r.placeAsValue("v", nested); got != "copy(v)" {
		t.Errorf("9.3: place of R (second field Q has an array) used as %q, want %q", got, "copy(v)")
	}

	arr3 := arr
	arr3.arrLen, arr3.arrLenStr = 3, "3"
	plainP3 := genType{kind: gkArray, elem: &p, arrLen: 3, arrLenStr: "3"}
	slP := genType{kind: gkSlice, elem: &p}
	for _, d := range [][2]genType{{i32, genType{kind: gkPrim, prim: intPrims[3]}}, {arr, arr3}, {p, q}, {u0, u1}, {optP, optQ}, {resP, resQ}, {sl, slP}, {ls, sl}, {str, arena},
		{arr2, genType{kind: gkArray, elem: &i64, arrLen: 2, arrLenStr: "2"}},
		{ls, genType{kind: gkList, elem: &i64}},
		{v2, v3}, {v3, v4}, {soaArr, plainP3}, {soaSl, slP}, {soaArr, soaArr0}} {
		if d[0].equal(d[1]) {
			t.Errorf("5.8: %s and %s compare as the same", d[0].name(structs, unions...), d[1].name(structs, unions...))
		}
	}

	bad := genType{kind: gkSoaSlice + 1}
	expectKindPanic(t, "name", "genKind(13)", func() { bad.name(structs, unions...) })
	expectKindPanic(t, "equal", "genKind(13)", func() { bad.equal(bad) })
	expectKindPanic(t, "equal", "genKind(13)", func() { bad.equal(i32) })
	expectKindPanic(t, "equal", "genKind(13)", func() { i32.equal(bad) })
	expectKindPanic(t, "explicitCopy", "genKind(13)", func() { bad.explicitCopy(structs, unions...) })
	expectKindPanic(t, "layout", "genKind(13)", func() { bad.layout(structs, unions...) })
	expectKindPanic(t, "layout", "Arena", func() { arena.layout(structs, unions...) })

	// 5.5, 5.11, 21.2, 22.2: sizes and alignments.
	u8 := genType{kind: gkPrim, prim: intPrims[4]}
	u16 := genType{kind: gkPrim, prim: intPrims[5]}
	f32 := genType{kind: gkPrim, prim: floatPrims[0]}
	f64 := genType{kind: gkPrim, prim: floatPrims[1]}
	arr0 := genType{kind: gkArray, elem: &i64, arrLen: 0, arrLenStr: "0"}
	u16Arr2 := genType{kind: gkArray, elem: &u16, arrLen: 2, arrLenStr: "2"}
	padStructs := []genStruct{
		{name: "Pad", fields: []genField{{"a", u8}, {"b", i64}, {"c", u8}}},
		{name: "Tile", fields: []genField{{"kind", u8}, {"height", f32}, {"links", u16Arr2}}},
		{name: "TailPad", fields: []genField{{"a", i64}, {"b", u8}}},
		{name: "Mix", fields: []genField{{"a", u8}, {"b", v3}, {"c", i64}}},
	}
	tile := genType{kind: gkStruct, structIdx: 1}
	tailPad := genType{kind: gkStruct, structIdx: 2}
	mix := genType{kind: gkStruct, structIdx: 3}
	soaTile3 := genType{kind: gkSoaArray, elem: &tile, arrLen: 3, arrLenStr: "3"}
	soaTile0 := genType{kind: gkSoaArray, elem: &tile, arrLen: 0, arrLenStr: "0"}
	soaTailPad3 := genType{kind: gkSoaArray, elem: &tailPad, arrLen: 3, arrLenStr: "3"}
	soaMix2 := genType{kind: gkSoaArray, elem: &mix, arrLen: 2, arrLenStr: "2"}
	soaMix3 := genType{kind: gkSoaArray, elem: &mix, arrLen: 3, arrLenStr: "3"}
	emptyUnion := []genUnion{{name: "E", cases: []genCase{{name: "A"}, {name: "B"}}}}
	for _, tc := range []struct {
		typ       genType
		st        []genStruct
		un        []genUnion
		wantSize  int64
		wantAlign int64
	}{
		{u8, nil, nil, 1, 1},
		{i32, nil, nil, 4, 4},
		{i64, nil, nil, 8, 8},
		{v2, nil, nil, 8, 4},
		{v3, nil, nil, 12, 4},
		{v4, nil, nil, 16, 4},
		{arr0, nil, nil, 1, 1},
		{arr2, nil, nil, 8, 4},
		{genType{kind: gkStruct, structIdx: 0}, padStructs, nil, 24, 8},
		{soaTile3, padStructs, nil, 28, 4},
		{soaTile0, padStructs, nil, 3, 1},
		{soaTailPad3, padStructs, nil, 32, 8},
		{soaMix2, padStructs, nil, 48, 8},
		{soaMix3, padStructs, nil, 64, 8},
		{soaSl, structs, unions, 16, 8},
		{genType{kind: gkOption, elem: &u8}, nil, nil, 8, 4},
		{genType{kind: gkOption, elem: &f64}, nil, nil, 16, 8},
		{genType{kind: gkUnion, unionIdx: 0}, nil, emptyUnion, 4, 4},
		{genType{kind: gkResult, elem: &f64, errTyp: &u8}, nil, nil, 16, 8},
		{sl, structs, unions, 16, 8},
		{str, structs, unions, 16, 8},
		{ls, structs, unions, 24, 8},
	} {
		gotS, gotA := tc.typ.layout(tc.st, tc.un...)
		if gotS != tc.wantSize || gotA != tc.wantAlign {
			t.Errorf("5.5/5.11/21.2/22.2: layout(%s) = (%d, %d), want (%d, %d)",
				tc.typ.name(tc.st, tc.un...), gotS, gotA, tc.wantSize, tc.wantAlign)
		}
	}
	// 21.6: column slice arena usage (exact size, alignment rounding, and 0 takes no byte).
	if got := soaArenaStep(0, 3, tile, padStructs); got != 28 {
		t.Errorf("21.6: soaArenaStep(0, 3, Tile) = %d, want 28", got)
	}
	if got := soaArenaStep(5, 3, tile, padStructs); got != 36 {
		t.Errorf("21.6: soaArenaStep(5, 3, Tile) = %d, want 36", got)
	}
	if got := soaArenaStep(5, 0, tile, padStructs); got != 5 {
		t.Errorf("21.6: soaArenaStep(5, 0, Tile) = %d, want 5", got)
	}
	// 20.4: pool arena usage.
	if got := poolArenaStep(0, 8, 4); got != 80 {
		t.Errorf("20.4: poolArenaStep(0, 8, 4) = %d, want 80", got)
	}
	if got := poolArenaStep(poolArenaStep(0, 1, 3), 8, 2); got != 88 {
		// first: s=0, r=alignUp(36,8)=40, used=43; second: s=48, r=alignUp(72,8)=72, used=88
		t.Errorf("20.4: sequential poolArenaStep = %d, want 88", got)
	}
}

func expectKindPanic(t *testing.T, rule, kind string, f func()) {
	t.Helper()
	defer func() {
		msg, _ := recover().(string)
		if !strings.Contains(msg, rule) || !strings.Contains(msg, kind) {
			t.Errorf("%s on kind %s: want a panic naming both, got %q", rule, kind, msg)
		}
	}()
	f()
}
