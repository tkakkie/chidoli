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
)

var genKindNames = [...]string{"prim", "array", "struct", "slice", "list", "str", "Arena"}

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
		elem              *genType
		arrLen, structIdx int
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
)

func (t genType) isValue() bool     { return t.kind == gkPrim || t.kind == gkArray || t.kind == gkStruct }
func (t genType) isView() bool      { return t.kind == gkSlice || t.kind == gkList || t.kind == gkStr }
func (t genType) isBool() bool      { return t.kind == gkPrim && t.prim.name == "bool" }
func (t genType) isFloat() bool     { return t.kind == gkPrim && t.prim.isFloat }
func (t genType) isInt() bool       { return t.kind == gkPrim && !t.prim.isFloat && t.prim.name != "bool" }
func (t genType) isSignedInt() bool { return t.isInt() && t.prim.signed }
func (t genType) isNumeric() bool   { return t.isInt() || t.isFloat() }

// equal reports whether t and o are the same type (5.8).
func (t genType) equal(o genType) bool {
	for _, k := range []genKind{t.kind, o.kind} {
		if k < gkPrim || k > gkArena {
			unhandledKind("equal", k)
		}
	}
	if t.kind != o.kind {
		return false
	}
	switch t.kind {
	case gkPrim:
		return t.prim.name == o.prim.name
	case gkArray:
		return t.arrLen == o.arrLen && t.elem.equal(*o.elem)
	case gkStruct:
		return t.structIdx == o.structIdx
	case gkSlice, gkList:
		return t.elem.equal(*o.elem)
	case gkStr, gkArena:
		return true
	}
	unhandledKind("equal", t.kind)
	return false
}

// name writes t in Chidoli syntax.
func (t genType) name(structs []genStruct) string {
	switch t.kind {
	case gkPrim:
		return t.prim.name
	case gkArray:
		return fmt.Sprintf("[%s]%s", t.arrLenStr, t.elem.name(structs))
	case gkStruct:
		return structs[t.structIdx].name
	case gkSlice:
		return "[]" + t.elem.name(structs)
	case gkList:
		return "List[" + t.elem.name(structs) + "]"
	case gkStr:
		return "str"
	case gkArena:
		return "Arena"
	}
	unhandledKind("name", t.kind)
	return ""
}

// explicitCopy reports whether t is an explicit-copy type (5.7): an array, or
// a struct with a field of an explicit-copy type. Views and Arena are not
// (they are never copied, 9.6).
func (t genType) explicitCopy(structs []genStruct) bool {
	switch t.kind {
	case gkPrim, gkSlice, gkList, gkStr, gkArena:
		return false
	case gkArray:
		return true
	case gkStruct:
		for _, f := range structs[t.structIdx].fields {
			if f.typ.explicitCopy(structs) {
				return true
			}
		}
		return false
	}
	unhandledKind("explicitCopy", t.kind)
	return false
}

// placeAsValue writes the place code, of type t, used as a value: wrapped in
// `copy` for an explicit-copy type (9.3), as it is otherwise (9.1). A view or
// Arena place is never used as a value (E6003, 9.6), so asking is a
// generator bug.
func (t genType) placeAsValue(code string, structs []genStruct) string {
	if !t.isValue() {
		unhandledKind("placeAsValue", t.kind)
	}
	if t.explicitCopy(structs) {
		return "copy(" + code + ")"
	}
	return code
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
	sl, ls := genType{kind: gkSlice, elem: &q}, genType{kind: gkList, elem: &i32}
	str, arena := genType{kind: gkStr}, genType{kind: gkArena}

	for _, c := range []struct {
		typ        genType
		name, used string
	}{
		{i32, "i32", "v"},
		{arr, "[g_len]i32", "copy(v)"},
		{p, "P", "v"},
		{q, "Q", "copy(v)"},
		{sl, "[]Q", ""},
		{ls, "List[i32]", ""},
		{str, "str", ""},
		{arena, "Arena", ""},
	} {
		if got := c.typ.name(structs); got != c.name {
			t.Errorf("name: got %q, want %q", got, c.name)
		}
		if !c.typ.equal(c.typ) {
			t.Errorf("5.8: %s is not the same as itself", c.name)
		}
		if c.typ.explicitCopy(structs) != (c.used == "copy(v)") {
			t.Errorf("5.7: explicitCopy(%s) = %v", c.name, !(c.used == "copy(v)"))
		}
		if c.used != "" {
			if got := c.typ.placeAsValue("v", structs); got != c.used {
				t.Errorf("9.3: place of %s used as %q, want %q", c.name, got, c.used)
			}
		} else {
			expectKindPanic(t, "placeAsValue", c.typ.kind.String(), func() { c.typ.placeAsValue("v", structs) })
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
	for _, d := range [][2]genType{{i32, genType{kind: gkPrim, prim: intPrims[3]}}, {arr, arr3}, {p, q}, {sl, genType{kind: gkSlice, elem: &p}}, {ls, sl}, {str, arena},
		{arr2, genType{kind: gkArray, elem: &i64, arrLen: 2, arrLenStr: "2"}},
		{ls, genType{kind: gkList, elem: &i64}}} {
		if d[0].equal(d[1]) {
			t.Errorf("5.8: %s and %s compare as the same", d[0].name(structs), d[1].name(structs))
		}
	}

	bad := genType{kind: gkArena + 1}
	expectKindPanic(t, "name", "genKind(7)", func() { bad.name(structs) })
	expectKindPanic(t, "equal", "genKind(7)", func() { bad.equal(bad) })
	expectKindPanic(t, "equal", "genKind(7)", func() { bad.equal(i32) })
	expectKindPanic(t, "equal", "genKind(7)", func() { i32.equal(bad) })
	expectKindPanic(t, "explicitCopy", "genKind(7)", func() { bad.explicitCopy(structs) })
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
