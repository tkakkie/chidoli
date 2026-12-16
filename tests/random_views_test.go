package tests

import (
	"fmt"
	"strings"
)

type vTypeKind int

const (
	vkPrim vTypeKind = iota
	vkArray
	vkStruct
	vkSlice
	vkList
	vkStr
	vkArena
)

type vParamMode int

const (
	pmVal vParamMode = iota
	pmRef
	pmMut
)

type (
	vType struct {
		kind              vTypeKind
		prim              primInfo
		elem              *vType
		arrLen, structIdx int
		arrLenStr         string
	}
	vField struct {
		name string
		typ  vType
	}
	vStruct struct {
		name   string
		fields []vField
	}
	vVar struct {
		name    string
		typ     vType
		mutable bool
		isParam bool
		mode    vParamMode
		listCap int // >= 0 if known static capacity, -1 otherwise
	}
	vParam struct {
		name string
		typ  vType
		mode vParamMode
	}
	vFunc struct {
		name   string
		params []vParam
		hasRet bool
		retTyp vType
	}
	pathStep struct {
		isIndex bool
		field   string
	}
	placePath struct {
		root  string
		steps []pathStep
	}
	vPlace struct {
		code    string
		typ     vType
		path    placePath
		mutable bool
	}
	stmtBorrows struct {
		mutPaths  []placePath
		usedPaths []placePath
	}
)

var (
	strLitPool = []struct {
		lit     string
		byteLen int
	}{
		{`""`, 0},
		{`"hi"`, 2},
		{`"line1\nline2"`, 11},
		{`"a\tb\\c\"d"`, 7},
		{`"±éλ"`, 6},
		{`"あ中€"`, 9},
		{`"😀𝄞"`, 8},
		{`"\u{0}\u{7F}\u{80}\u{7FF}"`, 6},
		{`"\u{800}\u{D7FF}\u{E000}\u{FFFF}"`, 12},
		{`"\u{10000}\u{1F600}\u{10FFFF}"`, 12},
		{`"mix\t±あ😀\n\\\""`, 16},
	}

	validUTF8Pool = [][]int{
		{},
		{72, 105},
		{0, 127},
		{194, 177},
		{223, 191},
		{224, 160, 128},
		{227, 129, 130},
		{237, 159, 191},
		{238, 128, 128},
		{240, 144, 128, 128},
		{240, 159, 152, 128},
		{244, 143, 191, 191},
		{65, 194, 177, 227, 129, 130, 240, 159, 152, 128},
	}

	invalidUTF8Pool = [][]int{
		{128},
		{255},
		{192, 128},
		{193, 191},
		{224, 159, 191},
		{237, 160, 128},
		{237, 191, 191},
		{240, 143, 191, 191},
		{244, 144, 128, 128},
		{194},
		{227, 129},
		{240, 159, 152},
		{65, 254, 66},
	}
)

func (t vType) isValue() bool     { return t.kind == vkPrim || t.kind == vkArray || t.kind == vkStruct }
func (t vType) isView() bool      { return t.kind == vkSlice || t.kind == vkList || t.kind == vkStr }
func (t vType) isBool() bool      { return t.kind == vkPrim && t.prim.name == "bool" }
func (t vType) isFloat() bool     { return t.kind == vkPrim && t.prim.isFloat }
func (t vType) isInt() bool       { return t.kind == vkPrim && !t.prim.isFloat && t.prim.name != "bool" }
func (t vType) isSignedInt() bool { return t.isInt() && t.prim.signed }
func (t vType) isNumeric() bool   { return t.isInt() || t.isFloat() }

func (t vType) equal(o vType) bool {
	if t.kind != o.kind {
		return false
	}
	switch t.kind {
	case vkPrim:
		return t.prim.name == o.prim.name
	case vkArray:
		return t.arrLen == o.arrLen && t.elem.equal(*o.elem)
	case vkStruct:
		return t.structIdx == o.structIdx
	case vkSlice, vkList:
		return t.elem.equal(*o.elem)
	default:
		return true
	}
}

func (t vType) name(structs []vStruct) string {
	switch t.kind {
	case vkPrim:
		return t.prim.name
	case vkArray:
		return fmt.Sprintf("[%s]%s", t.arrLenStr, t.elem.name(structs))
	case vkStruct:
		return structs[t.structIdx].name
	case vkSlice:
		return "[]" + t.elem.name(structs)
	case vkList:
		return "List[" + t.elem.name(structs) + "]"
	case vkStr:
		return "str"
	case vkArena:
		return "Arena"
	default:
		return "i64"
	}
}

func (t vType) explicitCopy(structs []vStruct) bool {
	if t.kind == vkArray {
		return true
	}
	if t.kind == vkStruct {
		for _, f := range structs[t.structIdx].fields {
			if f.typ.explicitCopy(structs) {
				return true
			}
		}
	}
	return false
}

func pathsOverlap(a, b placePath) bool {
	if a.root != b.root {
		return false
	}
	n := len(a.steps)
	if len(b.steps) < n {
		n = len(b.steps)
	}
	for i := 0; i < n; i++ {
		sa, sb := a.steps[i], b.steps[i]
		if sa.isIndex != sb.isIndex {
			return false
		}
		if !sa.isIndex && sa.field != sb.field {
			return false
		}
	}
	return true
}

func (a placePath) isPrefixOf(b placePath) bool {
	if a.root != b.root || len(a.steps) > len(b.steps) {
		return false
	}
	for i := range a.steps {
		sa, sb := a.steps[i], b.steps[i]
		if sa.isIndex != sb.isIndex {
			return false
		}
		if !sa.isIndex && sa.field != sb.field {
			return false
		}
	}
	return true
}

func (b *stmtBorrows) canDescendUse(p placePath) bool {
	for _, mp := range b.mutPaths {
		if mp.isPrefixOf(p) {
			return false
		}
	}
	return true
}

func (b *stmtBorrows) canDescendMut(p placePath) bool {
	for _, mp := range b.mutPaths {
		if mp.isPrefixOf(p) {
			return false
		}
	}
	for _, up := range b.usedPaths {
		if up.isPrefixOf(p) {
			return false
		}
	}
	return true
}

func (b *stmtBorrows) canUse(p placePath) bool {
	for _, mp := range b.mutPaths {
		if pathsOverlap(p, mp) {
			return false
		}
	}
	return true
}

func (b *stmtBorrows) canMut(p placePath) bool {
	for _, mp := range b.mutPaths {
		if pathsOverlap(p, mp) {
			return false
		}
	}
	for _, up := range b.usedPaths {
		if pathsOverlap(p, up) {
			return false
		}
	}
	return true
}

func (b *stmtBorrows) use(p placePath) {
	b.usedPaths = append(b.usedPaths, p)
}

func (b *stmtBorrows) borrowMut(p placePath) {
	b.mutPaths = append(b.mutPaths, p)
	b.usedPaths = append(b.usedPaths, p)
}

func (p placePath) withField(f string) placePath {
	steps := make([]pathStep, len(p.steps)+1)
	copy(steps, p.steps)
	steps[len(p.steps)] = pathStep{field: f}
	return placePath{root: p.root, steps: steps}
}

func (p placePath) withIndex() placePath {
	steps := make([]pathStep, len(p.steps)+1)
	copy(steps, p.steps)
	steps[len(p.steps)] = pathStep{isIndex: true}
	return placePath{root: p.root, steps: steps}
}

type viewsGen struct {
	rng                    *splitMix64
	buf                    strings.Builder
	structs                []vStruct
	globals                []vVar
	funcs                  []vFunc
	palette                []vType // shared value types for high call/forwarding density
	gLen, hazard, varSeq   int
	curFn                  int
	hazDone, inLoop, inHdr bool
	lockedLists            map[string]bool
	nonEmptySeqs           map[string]string // seq name -> guaranteed in-bounds index expr
	sb                     *stmtBorrows
}

// generateViewsProgram returns a deterministic, valid, terminating chidoli
// v0.0.2 program exercising strings, ref/mut borrows, arenas, slices, lists,
// and v0.0.2 built-ins and runtime stops.
func generateViewsProgram(r *splitMix64) string {
	g := &viewsGen{
		rng:          r,
		gLen:         2 + r.intn(2),
		lockedLists:  make(map[string]bool),
		nonEmptySeqs: make(map[string]string),
		sb:           &stmtBorrows{},
	}
	if r.chance(27, 100) {
		g.hazard = 1 + r.intn(6) // 1=R0201, 2=R0501, 3=R0502, 4=R0503, 5=R0504, 6=R0505
	}
	g.buildDecls()
	g.emitTopLevel()
	return g.buf.String()
}

func (g *viewsGen) wf(f string, args ...any) { fmt.Fprintf(&g.buf, f, args...) }
func (g *viewsGen) freshVar() string         { g.varSeq++; return fmt.Sprintf("v%d", g.varSeq) }
func (g *viewsGen) resetStmt()               { g.sb = &stmtBorrows{} }

func ptrType(t vType) *vType       { return &t }
func vPrim(p primInfo) vType       { return vType{kind: vkPrim, prim: p} }
func vSlice(e vType) vType         { return vType{kind: vkSlice, elem: &e} }
func vList(e vType) vType          { return vType{kind: vkList, elem: &e} }
func vStrType() vType              { return vType{kind: vkStr} }
func vArenaType() vType            { return vType{kind: vkArena} }
func vU8Type() vType               { return vPrim(intPrims[4]) }
func vI64Type() vType              { return vPrim(intPrims[3]) }
func vBoolType() vType             { return vPrim(boolPrim) }
func (g *viewsGen) randInt() vType { return vPrim(intPrims[g.rng.intn(len(intPrims))]) }
func (g *viewsGen) randPrim() vType {
	p := g.rng.intn(11)
	if p < 8 {
		return vPrim(intPrims[p])
	}
	if p < 10 {
		return vPrim(floatPrims[p-8])
	}
	return vBoolType()
}

func (g *viewsGen) randValueType(maxStruct, arrDepth int) vType {
	c := g.rng.intn(10)
	if c < 5 || (maxStruct == 0 && arrDepth == 0) {
		return g.randPrim()
	}
	if c < 8 && maxStruct > 0 {
		return vType{kind: vkStruct, structIdx: g.rng.intn(maxStruct)}
	}
	if arrDepth > 0 {
		elem := g.randValueType(maxStruct, arrDepth-1)
		n := 1 + g.rng.intn(3)
		nStr := fmt.Sprintf("%d", n)
		if n == g.gLen && g.rng.chance(1, 2) {
			nStr = "g_len"
		}
		return vType{kind: vkArray, elem: &elem, arrLen: n, arrLenStr: nStr}
	}
	return g.randPrim()
}

func (g *viewsGen) pickPalette() vType {
	return g.palette[g.rng.intn(len(g.palette))]
}

func (g *viewsGen) buildDecls() {
	featPrim := g.randInt()
	featPrim2 := g.randPrim()

	// Struct S0 has >= 2 fields (featPrim, featPrim2) so same-root different-field
	// borrows like fn0(mut s.f0, s.f1, ...) work directly.
	s0Fields := []vField{
		{"f0", featPrim},
		{"f1", featPrim2},
	}
	if g.rng.chance(1, 2) {
		s0Fields = append(s0Fields, vField{"f2", g.randPrim()})
	}
	g.structs = append(g.structs, vStruct{"S0", s0Fields})

	// Struct S1 contains an array field (explicit-copy struct) and an S0 or primitive field.
	arrElem := featPrim
	if g.rng.chance(1, 2) {
		arrElem = g.randPrim()
	}
	s1Arr := vType{kind: vkArray, elem: ptrType(arrElem), arrLen: 2, arrLenStr: "2"}
	g.structs = append(g.structs, vStruct{"S1", []vField{
		{"f0", s1Arr},
		{"f1", vType{kind: vkStruct, structIdx: 0}},
	}})

	if g.rng.chance(1, 2) {
		g.structs = append(g.structs, vStruct{"S2", []vField{
			{"f0", g.randValueType(2, 1)},
			{"f1", g.randPrim()},
		}})
	}

	featArr := vType{kind: vkArray, elem: ptrType(featPrim), arrLen: g.gLen, arrLenStr: "g_len"}
	g.palette = []vType{
		featPrim,
		{kind: vkStruct, structIdx: 0},
		featArr,
		{kind: vkStruct, structIdx: 1},
	}

	g.globals = []vVar{
		{name: "g_len", typ: vI64Type()},
		{name: "g_base", typ: vI64Type()},
	}
	for i := 0; i < 1+g.rng.intn(2); i++ {
		g.globals = append(g.globals, vVar{name: fmt.Sprintf("g%d", i), typ: g.pickPalette()})
	}

	// Build 4..5 helper functions with compatible signatures so later functions
	// forward their ref/mut parameters to earlier ones and main calls all of them.
	nFuncs := 4 + g.rng.intn(2)
	for i := 0; i < nFuncs; i++ {
		fn := vFunc{name: fmt.Sprintf("fn%d", i)}
		switch i {
		case 0:
			// Matches S0.f0 (mut) and S0.f1 (ref) + ref str
			fn.params = []vParam{
				{"p0", featPrim, pmMut},
				{"p1", featPrim2, pmRef},
				{"p2", vStrType(), pmRef},
			}
			fn.hasRet = true
			fn.retTyp = featPrim
		case 1:
			// Borrowed struct/array + slice borrows + value parameter
			p2Typ := g.palette[1+g.rng.intn(3)] // S0, [g_len]featPrim, or S1
			fn.params = []vParam{
				{"p0", vSlice(featPrim), pmMut},
				{"p1", vSlice(g.palette[1]), pmRef},
				{"p2", p2Typ, pmRef},
				{"p3", featPrim, pmVal},
			}
			fn.hasRet = true
			fn.retTyp = vI64Type()
		case 2:
			// Arena + List + byte slice
			fn.params = []vParam{
				{"p0", vArenaType(), pmMut},
				{"p1", vList(g.palette[1]), pmMut},
				{"p2", vSlice(vU8Type()), pmRef},
			}
			if g.rng.chance(1, 2) {
				fn.hasRet = true
				fn.retTyp = g.palette[0]
			}
		case 3:
			// Parameter-forwarding function: receives mut S0, mut []featPrim, ref str, mut Arena
			fn.params = []vParam{
				{"p0", vType{kind: vkStruct, structIdx: 0}, pmMut},
				{"p1", vSlice(featPrim), pmMut},
				{"p2", vStrType(), pmRef},
				{"p3", vArenaType(), pmMut},
			}
			if g.rng.chance(2, 3) {
				fn.hasRet = true
				fn.retTyp = g.palette[g.rng.intn(3)]
			}
		default:
			// Random mix from palette + List/Slice/Array mut/ref + value parameter
			t0 := g.pickPalette()
			fn.params = []vParam{
				{"p0", t0, pmMut},
				{"p1", vList(g.palette[1]), pmRef},
				{"p2", vSlice(g.palette[2]), pmRef},
				{"p3", featPrim, pmVal},
			}
			if g.rng.chance(1, 2) {
				fn.hasRet = true
				fn.retTyp = featPrim
			}
		}
		g.funcs = append(g.funcs, fn)
	}
}

func (g *viewsGen) constExpr(t vType) string {
	switch t.kind {
	case vkPrim:
		return t.prim.safe[g.rng.intn(len(t.prim.safe))]
	case vkArray:
		if g.rng.chance(1, 2) {
			return "zeroed()"
		}
		return fmt.Sprintf("filled(%s)", g.constExpr(*t.elem))
	default:
		if g.rng.chance(1, 3) {
			return "zeroed()"
		}
		st := g.structs[t.structIdx]
		parts := make([]string, len(st.fields))
		for i, f := range st.fields {
			parts[i] = fmt.Sprintf("%s: %s", f.name, g.constExpr(f.typ))
		}
		return fmt.Sprintf("%s{%s}", st.name, strings.Join(parts, ", "))
	}
}

func formatParam(p vParam, structs []vStruct) string {
	switch p.mode {
	case pmRef:
		return fmt.Sprintf("%s: ref %s", p.name, p.typ.name(structs))
	case pmMut:
		return fmt.Sprintf("%s: mut %s", p.name, p.typ.name(structs))
	default:
		return fmt.Sprintf("%s: %s", p.name, p.typ.name(structs))
	}
}

func (g *viewsGen) emitTopLevel() {
	for _, st := range g.structs {
		g.wf("struct %s {\n", st.name)
		for _, f := range st.fields {
			g.wf("    %s: %s\n", f.name, f.typ.name(g.structs))
		}
		g.wf("}\n\n")
	}
	g.wf("let g_len: i64 = g_base + 1\nlet g_base: i64 = %d\n", g.gLen-1)
	for _, gv := range g.globals[2:] {
		g.wf("let %s: %s = %s\n", gv.name, gv.typ.name(g.structs), g.constExpr(gv.typ))
	}
	g.wf("\n")

	for i, fn := range g.funcs {
		g.curFn, g.varSeq, g.inLoop = i, 0, false
		g.lockedLists = make(map[string]bool)
		g.nonEmptySeqs = make(map[string]string)
		ps := make([]string, len(fn.params))
		for j, p := range fn.params {
			ps[j] = formatParam(p, g.structs)
		}
		ret := ""
		if fn.hasRet {
			ret = " -> " + fn.retTyp.name(g.structs)
		}
		g.wf("fn %s(%s)%s {\n", fn.name, strings.Join(ps, ", "), ret)
		scope := append([]vVar{}, g.globals...)
		for _, p := range fn.params {
			scope = append(scope, vVar{
				name:    p.name,
				typ:     p.typ,
				mutable: p.mode == pmMut,
				isParam: true,
				mode:    p.mode,
				listCap: -1,
			})
		}
		scope = g.emitFnBody(scope, fn)
		if fn.hasRet {
			g.resetStmt()
			g.wf("    return %s\n", g.genValExpr(scope, fn.retTyp, 1, true).code)
		}
		g.wf("}\n\n")
	}

	g.curFn, g.varSeq, g.inLoop = len(g.funcs), 0, false
	g.lockedLists = make(map[string]bool)
	g.nonEmptySeqs = make(map[string]string)
	g.wf("fn main() {\n")
	g.emitMainBody()
	g.wf("}\n")
}

func (g *viewsGen) emitFnBody(scope []vVar, fn vFunc) []vVar {
	// In fn3, explicitly forward parameters to fn0 (including mut p0.f0, p0.f1, p2!).
	if g.curFn == 3 {
		vn := g.freshVar()
		g.wf("    let %s: %s = fn0(mut p0.f0, p0.f1, p2)\n", vn, g.funcs[0].retTyp.name(g.structs))
		scope = append(scope, vVar{name: vn, typ: g.funcs[0].retTyp, listCap: -1})
		g.wf("    if p1.len > 0 {\n")
		vn2 := g.freshVar()
		g.wf("        let %s: %s = fn0(mut p1[0], p0.f1, p2)\n", vn2, g.funcs[0].retTyp.name(g.structs))
		g.wf("        print(%s)\n", vn2)
		g.wf("    }\n")
	}

	// Exercise mut/ref params directly so every function does meaningful work.
	for _, p := range fn.params {
		switch {
		case p.mode == pmMut && p.typ.isValue():
			g.emitMutValueAction(scope, p.name, p.typ, "    ")
		case p.mode == pmMut && p.typ.kind == vkSlice:
			g.emitSliceMutLoop(scope, p.name, *p.typ.elem, "    ")
		case p.mode == pmMut && p.typ.kind == vkList:
			g.emitListParamAction(scope, p.name, *p.typ.elem, "    ")
		case p.mode == pmMut && p.typ.kind == vkArena:
			scope = g.emitArenaUse(scope, p.name, "    ")
		case p.mode == pmRef && p.typ.kind == vkStr:
			g.emitStrInspect(p.name, "    ")
		case p.mode == pmRef && (p.typ.kind == vkSlice || p.typ.kind == vkList):
			g.emitSeqRead(p.name, *p.typ.elem, "    ")
		}
	}

	// Open a local arena inside some helper functions, possibly exiting via return.
	if g.rng.chance(2, 3) {
		an := g.freshVar()
		capBytes := 256 + g.rng.intn(512)
		g.wf("    arena %s(%d) {\n", an, capBytes)
		aScope := append(append([]vVar{}, scope...), vVar{name: an, typ: vArenaType(), mutable: true, listCap: -1})
		aScope = g.emitArenaUse(aScope, an, "        ")
		// Early return from inside arena (7.9: return value evaluated before arena closes)
		if g.rng.chance(1, 2) {
			g.resetStmt()
			cond := g.genHeaderCond(aScope, 1)
			g.wf("        if %s {\n", cond)
			if fn.hasRet {
				g.resetStmt()
				g.wf("            return %s\n", g.genValExpr(aScope, fn.retTyp, 1, true).code)
			} else {
				g.wf("            return\n")
			}
			g.wf("        }\n")
		}
		g.wf("    }\n")
	}

	scope = g.emitBlockStmts(scope, 1, 2+g.rng.intn(2), fn.hasRet, fn.retTyp)
	return scope
}

func (g *viewsGen) emitMainBody() {
	scope := append([]vVar{}, g.globals...)

	// Declare value locals matching palette + a [3]u8 byte array.
	initTypes := []vType{
		g.palette[0], // featPrim
		g.palette[1], // S0
		g.palette[2], // [g_len]featPrim
		g.palette[3], // S1 (struct containing array)
		{kind: vkArray, elem: ptrType(vU8Type()), arrLen: 3, arrLenStr: "3"},
	}
	for i, t := range initTypes {
		vn := g.freshVar()
		g.resetStmt()
		mut := i < 4 || g.rng.chance(2, 3)
		kw := "let"
		if mut {
			kw = "var"
		}
		if i == 4 {
			bs := []string{"227, 129, 130", "65, 66, 67", "224, 160, 128"}[g.rng.intn(3)]
			g.wf("    %s %s: [3]u8 = [%s]\n", kw, vn, bs)
		} else {
			g.wf("    %s %s: %s = %s\n", kw, vn, t.name(g.structs), g.genValExpr(scope, t, 1, true).code)
		}
		scope = append(scope, vVar{name: vn, typ: t, mutable: mut, listCap: -1})
	}

	// String locals (escapes, 2-4 byte UTF-8, empty string)
	for i := 0; i < 2; i++ {
		sn := g.freshVar()
		var pick int
		if i == 0 {
			pick = g.rng.intn(len(strLitPool))
		} else {
			pick = []int{0, 2, 3, 4, 5, 6, 7, 8, 9, 10}[g.rng.intn(10)]
		}
		kw := "let"
		if g.rng.chance(1, 3) {
			kw = "var"
		}
		g.wf("    %s %s: str = %s\n", kw, sn, strLitPool[pick].lit)
		scope = append(scope, vVar{name: sn, typ: vStrType(), mutable: false, listCap: -1})
		g.emitStrInspect(sn, "    ")
	}

	// Main outer arena
	outerA := g.freshVar()
	g.wf("    arena %s(%d) {\n", outerA, 2048+g.rng.intn(2048))
	aScope := append(append([]vVar{}, scope...), vVar{name: outerA, typ: vArenaType(), mutable: true, listCap: -1})

	// Allocate slices of every kind of value type: prim, struct, array (from palette)
	for idx, et := range g.palette[:3] {
		sn := g.freshVar()
		mut := idx != 2 || g.rng.chance(2, 3)
		kw := "let"
		if mut {
			kw = "var"
		}
		n := 1 + g.rng.intn(3)
		if idx == 2 && g.rng.chance(1, 4) {
			n = 0 // test zero-length allocation
		}
		g.resetStmt()
		g.sb.borrowMut(placePath{root: outerA})
		if g.rng.chance(1, 2) {
			g.wf("        %s %s: []%s = alloc_zeroed(mut %s, %d)\n", kw, sn, et.name(g.structs), outerA, n)
		} else {
			vExpr := g.genValExpr(aScope, et, 1, true).code
			g.wf("        %s %s: []%s = alloc_filled(mut %s, %d, %s)\n", kw, sn, et.name(g.structs), outerA, n, vExpr)
		}
		aScope = append(aScope, vVar{name: sn, typ: vSlice(et), mutable: mut, listCap: -1})
		if mut {
			g.emitSliceMutLoop(aScope, sn, et, "        ")
		} else {
			g.emitSeqRead(sn, et, "        ")
		}
	}

	// Allocate List[u8] for copy_string / is_utf8
	byteList := g.freshVar()
	bCap := 4 + g.rng.intn(8)
	g.wf("        var %s: List[u8] = alloc_list(mut %s, %d)\n", byteList, outerA, bCap)
	aScope = append(aScope, vVar{name: byteList, typ: vList(vU8Type()), mutable: true, listCap: bCap})
	validBytes := validUTF8Pool[g.rng.intn(len(validUTF8Pool))]
	if len(validBytes) > bCap {
		validBytes = validBytes[:0]
	}
	for _, b := range validBytes {
		g.wf("        append(mut %s, %d)\n", byteList, b)
	}
	g.wf("        print(is_utf8(%s))\n", byteList)
	csVar := g.freshVar()
	g.wf("        let %s = copy_string(mut %s, %s)\n", csVar, outerA, byteList)
	aScope = append(aScope, vVar{name: csVar, typ: vStrType(), mutable: false, listCap: -1})
	// Mutate byteList after copy_string to verify copy_string copied the bytes
	g.wf("        if %s.len > 0 {\n            %s[0] = 255\n            print(is_utf8(%s))\n        }\n", byteList, byteList, byteList)
	g.emitStrInspect(csVar, "        ")

	// Also test is_utf8 on an invalid byte literal
	invBytes := invalidUTF8Pool[g.rng.intn(len(invalidUTF8Pool))]
	g.wf("        print(is_utf8(%s))\n", formatByteLit(invBytes))

	// Second list matching palette[1] (S0) for fn2/fn4 + clear + re-append
	listElem := g.palette[1]
	lstName := g.freshVar()
	lstCap := 2 + g.rng.intn(3)
	g.wf("        var %s: List[%s] = alloc_list(mut %s, %d)\n", lstName, listElem.name(g.structs), outerA, lstCap)
	aScope = append(aScope, vVar{name: lstName, typ: vList(listElem), mutable: true, listCap: lstCap})
	for k := 0; k < 2; k++ {
		g.resetStmt()
		g.sb.borrowMut(placePath{root: lstName})
		g.wf("        append(mut %s, %s)\n", lstName, g.genValExpr(aScope, listElem, 1, true).code)
	}
	if g.rng.chance(2, 3) {
		g.wf("        clear(mut %s)\n", lstName)
		g.resetStmt()
		g.sb.borrowMut(placePath{root: lstName})
		g.wf("        append(mut %s, %s)\n", lstName, g.genValExpr(aScope, listElem, 1, true).code)
	}
	g.emitSliceMutLoop(aScope, lstName, listElem, "        ")

	// Also a list of featPrim (for passing a List as mut []featPrim and ref []featPrim)
	primLst := g.freshVar()
	g.wf("        var %s: List[%s] = alloc_list(mut %s, 3)\n", primLst, g.palette[0].name(g.structs), outerA)
	aScope = append(aScope, vVar{name: primLst, typ: vList(g.palette[0]), mutable: true, listCap: 3})
	for k := 0; k < 2; k++ {
		g.resetStmt()
		g.sb.borrowMut(placePath{root: primLst})
		g.wf("        append(mut %s, %s)\n", primLst, g.genValExpr(aScope, g.palette[0], 0, true).code)
	}

	// Nested arena inside outer arena
	innerA := g.freshVar()
	g.wf("        arena %s(%d) {\n", innerA, 512+g.rng.intn(512))
	inScope := append(append([]vVar{}, aScope...), vVar{name: innerA, typ: vArenaType(), mutable: true, listCap: -1})
	inScope = g.emitArenaUse(inScope, innerA, "            ")
	inScope = g.emitBlockStmts(inScope, 3, 2+g.rng.intn(2), false, vType{})
	g.wf("        }\n")

	// Loop with arena left by break / continue
	g.emitLoopWithArena(aScope, "        ")

	// Emit general statements (calls with all argument forms, assignments, op=, etc.)
	aScope = g.emitBlockStmts(aScope, 2, 4+g.rng.intn(3), false, vType{})

	// Emit intentional v0.0.2 hazard if chosen (guaranteed after output above!)
	if g.hazard != 0 && !g.hazDone {
		g.hazDone = true
		g.emitViewsHazard(aScope, outerA, "        ")
	}

	g.wf("    }\n")

	// Final prints depending on what main did
	for _, v := range scope[len(g.globals):] {
		switch v.typ.kind {
		case vkPrim, vkStr:
			g.wf("    print(%s)\n", v.name)
		case vkStruct:
			st := g.structs[v.typ.structIdx]
			if st.fields[0].typ.kind == vkPrim {
				g.wf("    print(%s.%s)\n", v.name, st.fields[0].name)
			}
		case vkArray:
			if v.typ.arrLen > 0 && v.typ.elem.kind == vkPrim {
				g.wf("    print(%s[0])\n", v.name)
			}
		}
	}
	g.wf("    print(clock_ns())\n")
}

func formatByteLit(bs []int) string {
	parts := make([]string, len(bs))
	for i, b := range bs {
		parts[i] = fmt.Sprintf("%d", b)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (g *viewsGen) emitStrInspect(name, ind string) {
	g.wf("%sprint(%s)\n%sprint(%s.len)\n", ind, name, ind, name)
	g.wf("%sif %s.len > 0 {\n%s    print(%s[0])\n%s    print(%s[%s.len - 1])\n%s}\n",
		ind, name, ind, name, ind, name, name, ind)
}

func (g *viewsGen) emitSeqRead(name string, elem vType, ind string) {
	g.wf("%sprint(%s.len)\n", ind, name)
	if elem.kind == vkPrim {
		g.wf("%sif %s.len > 0 {\n%s    print(%s[0])\n%s}\n", ind, name, ind, name, ind)
	} else if elem.kind == vkStruct && g.structs[elem.structIdx].fields[0].typ.kind == vkPrim {
		f0 := g.structs[elem.structIdx].fields[0].name
		g.wf("%sif %s.len > 0 {\n%s    print(%s[0].%s)\n%s}\n", ind, name, ind, name, f0, ind)
	}
}

func (g *viewsGen) emitMutValueAction(scope []vVar, name string, t vType, ind string) {
	g.resetStmt()
	p := placePath{root: name}
	g.sb.use(p)
	switch t.kind {
	case vkPrim:
		if t.isNumeric() {
			g.emitCompoundAssign(scope, name, t, ind)
		} else {
			g.wf("%s%s = not %s\n", ind, name, name)
		}
	case vkStruct:
		st := g.structs[t.structIdx]
		f := st.fields[g.rng.intn(len(st.fields))]
		fp := name + "." + f.name
		if f.typ.isNumeric() && g.rng.chance(2, 3) {
			g.emitCompoundAssign(scope, fp, f.typ, ind)
		} else {
			g.wf("%s%s = %s\n", ind, fp, g.genValExpr(scope, f.typ, 1, true).code)
		}
	case vkArray:
		if t.arrLen > 0 {
			ep := fmt.Sprintf("%s[%d]", name, g.rng.intn(t.arrLen))
			if t.elem.isNumeric() && g.rng.chance(2, 3) {
				g.emitCompoundAssign(scope, ep, *t.elem, ind)
			} else {
				g.wf("%s%s = %s\n", ind, ep, g.genValExpr(scope, *t.elem, 1, true).code)
			}
		}
	}
}

func (g *viewsGen) emitSliceMutLoop(scope []vVar, name string, elem vType, ind string) {
	iv := g.freshVar()
	g.wf("%sfor %s in 0..%s.len {\n", ind, iv, name)
	lScope := append(append([]vVar{}, scope...), vVar{name: iv, typ: vI64Type(), listCap: -1})
	g.resetStmt()
	ep := fmt.Sprintf("%s[%s]", name, iv)
	g.sb.use(placePath{root: name, steps: []pathStep{{isIndex: true}}})
	if elem.isNumeric() && g.rng.chance(2, 3) {
		g.emitCompoundAssign(lScope, ep, elem, ind+"    ")
	} else if elem.kind == vkStruct && g.structs[elem.structIdx].fields[0].typ.isNumeric() && g.rng.chance(1, 2) {
		f0 := g.structs[elem.structIdx].fields[0]
		g.emitCompoundAssign(lScope, ep+"."+f0.name, f0.typ, ind+"    ")
	} else {
		g.wf("%s    %s = %s\n", ind, ep, g.genValExpr(lScope, elem, 1, true).code)
	}
	g.wf("%s}\n", ind)
}

func (g *viewsGen) emitListParamAction(scope []vVar, name string, elem vType, ind string) {
	g.wf("%sif %s.len > 0 {\n", ind, name)
	if g.rng.chance(1, 2) {
		// Safe clear + append: since len > 0, capacity >= 1.
		g.wf("%s    clear(mut %s)\n", ind, name)
		g.resetStmt()
		g.sb.borrowMut(placePath{root: name})
		g.wf("%s    append(mut %s, %s)\n", ind, name, g.genValExpr(scope, elem, 1, true).code)
	} else {
		g.emitSliceMutLoop(scope, name, elem, ind+"    ")
	}
	g.wf("%s}\n", ind)
}

func (g *viewsGen) emitArenaUse(scope []vVar, arenaName, ind string) []vVar {
	et := g.pickPalette()
	sn := g.freshVar()
	n := 1 + g.rng.intn(3)
	g.resetStmt()
	g.sb.borrowMut(placePath{root: arenaName})
	if g.rng.chance(1, 2) {
		g.wf("%svar %s: []%s = alloc_zeroed(mut %s, %d)\n", ind, sn, et.name(g.structs), arenaName, n)
	} else {
		g.wf("%svar %s: []%s = alloc_filled(mut %s, %d, %s)\n", ind, sn, et.name(g.structs), arenaName, n, g.genValExpr(scope, et, 1, true).code)
	}
	scope = append(scope, vVar{name: sn, typ: vSlice(et), mutable: true, listCap: -1})
	g.emitSliceMutLoop(scope, sn, et, ind)

	if g.rng.chance(1, 2) {
		cs := g.freshVar()
		vb := validUTF8Pool[g.rng.intn(len(validUTF8Pool))]
		g.wf("%slet %s = copy_string(mut %s, %s)\n", ind, cs, arenaName, formatByteLit(vb))
		scope = append(scope, vVar{name: cs, typ: vStrType(), mutable: false, listCap: -1})
		g.wf("%sprint(%s)\n", ind, cs)
	}
	return scope
}

func (g *viewsGen) emitLoopWithArena(scope []vVar, ind string) {
	iv := g.freshVar()
	lim := 2 + g.rng.intn(3)
	g.wf("%sfor %s in 0..%d {\n", ind, iv, lim)
	lScope := append(append([]vVar{}, scope...), vVar{name: iv, typ: vI64Type(), listCap: -1})
	an := g.freshVar()
	g.wf("%s    arena %s(%d) {\n", ind, an, 128+g.rng.intn(256))
	aScope := append(append([]vVar{}, lScope...), vVar{name: an, typ: vArenaType(), mutable: true, listCap: -1})
	et := g.randPrim()
	sn := g.freshVar()
	g.resetStmt()
	g.sb.borrowMut(placePath{root: an})
	g.wf("%s        var %s: []%s = alloc_filled(mut %s, 2, %s)\n", ind, sn, et.name(g.structs), an, g.genValExpr(aScope, et, 0, true).code)
	g.wf("%s        if %s == 0 {\n%s            continue\n%s        }\n", ind, iv, ind, ind)
	g.wf("%s        print(%s[0])\n", ind, sn)
	g.wf("%s        if %s >= %d {\n%s            break\n%s        }\n", ind, iv, lim-1, ind, ind)
	g.wf("%s    }\n%s}\n", ind, ind)
}

func (g *viewsGen) emitViewsHazard(scope []vVar, arenaName, ind string) {
	vn := g.freshVar()
	// Always print before stopping
	g.wf("%sprint(\"before_stop\")\n", ind)
	switch g.hazard {
	case 1: // R0201 out of bounds on slice, list, or str
		switch g.rng.intn(3) {
		case 0: // slice
			g.wf("%slet %s: []i32 = alloc_zeroed(mut %s, 2)\n", ind, vn, arenaName)
			switch g.rng.intn(3) {
			case 0:
				g.wf("%sprint(%s[%s.len])\n", ind, vn, vn)
			case 1:
				g.wf("%sprint(%s[-1])\n", ind, vn)
			default:
				g.wf("%slet %s_i: u64 = 18446744073709551615\n%sprint(%s[%s_i])\n", ind, vn, ind, vn, vn)
			}
		case 1: // list (index == len even when len < capacity!)
			g.wf("%svar %s: List[i32] = alloc_list(mut %s, 4)\n", ind, vn, arenaName)
			g.wf("%sappend(mut %s, 10)\n", ind, vn)
			idx := []string{vn + ".len", "-1", "2"}[g.rng.intn(3)]
			g.wf("%sprint(%s[%s])\n", ind, vn, idx)
		default: // str
			s := strLitPool[g.rng.intn(len(strLitPool))].lit
			g.wf("%slet %s: str = %s\n", ind, vn, s)
			idx := []string{vn + ".len", "-1"}[g.rng.intn(2)]
			g.wf("%sprint(%s[%s])\n", ind, vn, idx)
		}
	case 2: // R0501 negative capacity or count
		switch g.rng.intn(4) {
		case 0:
			g.wf("%slet %s_n: i64 = -1\n%sarena %s(%s_n) {\n%s    print(0)\n%s}\n", ind, vn, ind, vn, vn, ind, ind)
		case 1:
			g.wf("%slet %s_n: i64 = -2\n%slet %s: []i32 = alloc_zeroed(mut %s, %s_n)\n%sprint(%s.len)\n", ind, vn, ind, vn, arenaName, vn, ind, vn)
		case 2:
			g.wf("%slet %s_n: i64 = -1\n%slet %s: []i32 = alloc_filled(mut %s, %s_n, 7)\n%sprint(%s.len)\n", ind, vn, ind, vn, arenaName, vn, ind, vn)
		default:
			g.wf("%slet %s_n: i64 = -3\n%svar %s: List[i32] = alloc_list(mut %s, %s_n)\n%sprint(%s.len)\n", ind, vn, ind, vn, arenaName, vn, ind, vn)
		}
	case 3: // R0502 arena budget exceeded (> 1 GiB total open arenas)
		if g.rng.chance(1, 2) {
			g.wf("%sarena %s(1073741825) {\n%s    print(0)\n%s}\n", ind, vn, ind, ind)
		} else {
			// Outer arena is already open (>= 2048 bytes), so 1073741824 exceeds 1 GiB sum!
			g.wf("%sarena %s(1073741824) {\n%s    print(0)\n%s}\n", ind, vn, ind, ind)
		}
	case 4: // R0503 request does not fit in arena
		switch g.rng.intn(4) {
		case 0:
			// Tight alignment boundary (10.5: 3 bytes u8 + align to 8 + 8 bytes i64 = 16 > 15)
			g.wf("%sarena %s(15) {\n%s    let %s_a: []u8 = alloc_zeroed(mut %s, 3)\n%s    let %s_b: []i64 = alloc_filled(mut %s, 1, 7)\n%s    print(%s_a.len + %s_b[0])\n%s}\n",
				ind, vn, ind, vn, vn, ind, vn, vn, ind, vn, vn, ind)
		case 1:
			// Huge count overflow check (10.5)
			g.wf("%slet %s_big: i64 = 9223372036854775807\n%slet %s: []i32 = alloc_zeroed(mut %s, %s_big)\n%sprint(%s.len)\n",
				ind, vn, ind, vn, arenaName, vn, ind, vn)
		case 2:
			g.wf("%sarena %s(7) {\n%s    var %s_l: List[i32] = alloc_list(mut %s, 2)\n%s    print(%s_l.len)\n%s}\n",
				ind, vn, ind, vn, vn, ind, vn, ind)
		default:
			g.wf("%sarena %s(2) {\n%s    let %s_s = copy_string(mut %s, [65, 66, 67])\n%s    print(%s_s)\n%s}\n",
				ind, vn, ind, vn, vn, ind, vn, ind)
		}
	case 5: // R0504 append to a full list
		capN := g.rng.intn(2)
		g.wf("%svar %s: List[i32] = alloc_list(mut %s, %d)\n", ind, vn, arenaName, capN)
		for k := 0; k <= capN; k++ {
			g.wf("%sappend(mut %s, %d)\n", ind, vn, k)
		}
	case 6: // R0505 copy_string with invalid UTF-8
		inv := invalidUTF8Pool[g.rng.intn(len(invalidUTF8Pool))]
		g.wf("%slet %s = copy_string(mut %s, %s)\n%sprint(%s)\n", ind, vn, arenaName, formatByteLit(inv), ind, vn)
	}
}

func (g *viewsGen) collectPlaces(scope []vVar, mutOnly bool, target *vType, maxDepth int, forMutArg bool) []vPlace {
	var out []vPlace
	var walk func(code string, t vType, path placePath, mut bool, depth int)
	walk = func(code string, t vType, path placePath, mut bool, depth int) {
		allowed := g.sb.canUse(path)
		canDescend := g.sb.canDescendUse(path)
		if forMutArg {
			allowed = g.sb.canMut(path)
			canDescend = g.sb.canDescendMut(path)
		}
		if allowed && (target == nil || t.equal(*target)) && (!mutOnly || mut) {
			if !(mutOnly && !forMutArg && !t.isValue()) {
				out = append(out, vPlace{code: code, typ: t, path: path, mutable: mut})
			}
		}
		if depth <= 0 || !canDescend {
			return
		}
		switch t.kind {
		case vkStruct:
			for _, f := range g.structs[t.structIdx].fields {
				walk(code+"."+f.name, f.typ, path.withField(f.name), mut, depth-1)
			}
		case vkArray:
			if t.arrLen > 0 {
				ip := path.withIndex()
				idxDescend := g.sb.canDescendUse(ip)
				if forMutArg {
					idxDescend = g.sb.canDescendMut(ip)
				}
				if idxDescend {
					idx := g.rng.intn(t.arrLen)
					walk(fmt.Sprintf("%s[%d]", code, idx), *t.elem, ip, mut, depth-1)
				}
			}
		case vkSlice, vkList:
			if idxExpr, ok := g.nonEmptySeqs[code]; ok {
				ip := path.withIndex()
				idxDescend := g.sb.canDescendUse(ip)
				if forMutArg {
					idxDescend = g.sb.canDescendMut(ip)
				}
				// Ensure the index variable itself isn't borrowed as mut
				if idxDescend && (idxExpr == "0" || g.sb.canUse(placePath{root: idxExpr})) {
					walk(fmt.Sprintf("%s[%s]", code, idxExpr), *t.elem, ip, mut, depth-1)
				}
			}
		}
	}
	for _, v := range scope {
		if mutOnly && !v.mutable {
			continue
		}
		if forMutArg && g.lockedLists[v.name] && v.typ.kind == vkList {
			continue
		}
		walk(v.name, v.typ, placePath{root: v.name}, v.mutable, maxDepth)
	}
	return out
}

// collectSliceArgPlaces returns places valid for `ref []E` or `mut []E` (slices, arrays, lists).
func (g *viewsGen) collectSliceArgPlaces(scope []vVar, elem vType, mutOnly bool) []vPlace {
	var out []vPlace
	var walk func(code string, t vType, path placePath, mut bool, depth int)
	walk = func(code string, t vType, path placePath, mut bool, depth int) {
		allowed := g.sb.canUse(path)
		canDescend := g.sb.canDescendUse(path)
		if mutOnly {
			allowed = g.sb.canMut(path)
			canDescend = g.sb.canDescendMut(path)
		}
		isSeq := (t.kind == vkSlice && t.elem.equal(elem)) ||
			(t.kind == vkList && t.elem.equal(elem)) ||
			(t.kind == vkArray && t.elem.equal(elem))
		if allowed && isSeq && (!mutOnly || mut) {
			out = append(out, vPlace{code: code, typ: t, path: path, mutable: mut})
		}
		if depth <= 0 || !canDescend {
			return
		}
		switch t.kind {
		case vkStruct:
			for _, f := range g.structs[t.structIdx].fields {
				walk(code+"."+f.name, f.typ, path.withField(f.name), mut, depth-1)
			}
		case vkArray:
			if t.arrLen > 0 {
				ip := path.withIndex()
				idxDescend := g.sb.canDescendUse(ip)
				if mutOnly {
					idxDescend = g.sb.canDescendMut(ip)
				}
				if idxDescend {
					walk(fmt.Sprintf("%s[%d]", code, g.rng.intn(t.arrLen)), *t.elem, ip, mut, depth-1)
				}
			}
		case vkSlice, vkList:
			if idxExpr, ok := g.nonEmptySeqs[code]; ok {
				ip := path.withIndex()
				idxDescend := g.sb.canDescendUse(ip)
				if mutOnly {
					idxDescend = g.sb.canDescendMut(ip)
				}
				if idxDescend && (idxExpr == "0" || g.sb.canUse(placePath{root: idxExpr})) {
					walk(fmt.Sprintf("%s[%s]", code, idxExpr), *t.elem, ip, mut, depth-1)
				}
			}
		}
	}
	for _, v := range scope {
		if mutOnly && !v.mutable {
			continue
		}
		walk(v.name, v.typ, placePath{root: v.name}, v.mutable, 2)
	}
	return out
}

func (g *viewsGen) recordIndexIfVar(code string) {
	// If code contains `[vN]`, mark vN as used in stmtBorrows (8.7).
	if i := strings.IndexByte(code, '['); i >= 0 {
		if j := strings.IndexByte(code[i+1:], ']'); j > 0 {
			idx := code[i+1 : i+1+j]
			if len(idx) > 0 && idx[0] >= 'a' && idx[0] <= 'z' {
				g.sb.use(placePath{root: idx})
			}
		}
	}
}

// tryGenCall attempts to generate a call to funcs[fnIdx] obeying 8.7.
func (g *viewsGen) tryGenCall(scope []vVar, fnIdx, depth int) (rExpr, bool) {
	fn := g.funcs[fnIdx]
	args := make([]string, len(fn.params))
	reservedMut := make([]bool, len(fn.params))

	savedMut := len(g.sb.mutPaths)
	savedUsed := len(g.sb.usedPaths)
	rollback := func() {
		g.sb.mutPaths = g.sb.mutPaths[:savedMut]
		g.sb.usedPaths = g.sb.usedPaths[:savedUsed]
	}

	// Pass 1: reserve all mut arguments first (8.7).
	for i, p := range fn.params {
		if p.mode != pmMut {
			continue
		}
		var cands []vPlace
		if p.typ.kind == vkSlice {
			cands = g.collectSliceArgPlaces(scope, *p.typ.elem, true)
		} else {
			cands = g.collectPlaces(scope, true, &p.typ, 2, true)
		}
		if len(cands) == 0 {
			rollback()
			return rExpr{}, false
		}
		ch := cands[g.rng.intn(len(cands))]
		g.sb.borrowMut(ch.path)
		g.recordIndexIfVar(ch.code)
		args[i] = "mut " + ch.code
		reservedMut[i] = true
	}

	// Pass 2: generate all non-mut arguments.
	for i, p := range fn.params {
		if reservedMut[i] {
			continue
		}
		switch p.mode {
		case pmVal:
			args[i] = g.genValExpr(scope, p.typ, depth, true).code
		case pmRef:
			arg, ok := g.genRefArg(scope, p.typ, depth)
			if !ok {
				rollback()
				return rExpr{}, false
			}
			args[i] = arg
		}
	}

	return rExpr{fmt.Sprintf("%s(%s)", fn.name, strings.Join(args, ", ")), precAtom, true}, true
}

func (g *viewsGen) genRefArg(scope []vVar, t vType, depth int) (string, bool) {
	switch t.kind {
	case vkSlice:
		elem := *t.elem
		cands := g.collectSliceArgPlaces(scope, elem, false)
		pick := g.rng.intn(4)
		if pick < 2 && len(cands) > 0 {
			ch := cands[g.rng.intn(len(cands))]
			g.sb.use(ch.path)
			g.recordIndexIfVar(ch.code)
			return ch.code, true
		}
		if pick == 2 {
			n := g.rng.intn(3)
			els := make([]string, n)
			for i := range els {
				els[i] = g.genValExpr(scope, elem, 0, true).code
			}
			return "[" + strings.Join(els, ", ") + "]", true
		}
		arenas := g.collectPlaces(scope, true, ptrType(vArenaType()), 0, true)
		if len(arenas) > 0 {
			ar := arenas[g.rng.intn(len(arenas))]
			g.sb.borrowMut(ar.path)
			n := 1 + g.rng.intn(2)
			if g.rng.chance(1, 2) {
				return fmt.Sprintf("alloc_zeroed(mut %s, %d)", ar.code, n), true
			}
			return fmt.Sprintf("alloc_filled(mut %s, %d, %s)", ar.code, n, g.genValExpr(scope, elem, 0, true).code), true
		}
		if len(cands) > 0 {
			ch := cands[g.rng.intn(len(cands))]
			g.sb.use(ch.path)
			g.recordIndexIfVar(ch.code)
			return ch.code, true
		}
		return "[]", true

	case vkList:
		cands := g.collectPlaces(scope, false, &t, 0, false)
		if len(cands) == 0 {
			return "", false
		}
		ch := cands[g.rng.intn(len(cands))]
		g.sb.use(ch.path)
		return ch.code, true

	case vkStr:
		cands := g.collectPlaces(scope, false, &t, 0, false)
		switch g.rng.intn(3) {
		case 0:
			if len(cands) > 0 {
				ch := cands[g.rng.intn(len(cands))]
				g.sb.use(ch.path)
				return ch.code, true
			}
		case 1:
			arenas := g.collectPlaces(scope, true, ptrType(vArenaType()), 0, true)
			if len(arenas) > 0 {
				ar := arenas[g.rng.intn(len(arenas))]
				g.sb.borrowMut(ar.path)
				vb := validUTF8Pool[g.rng.intn(len(validUTF8Pool))]
				return fmt.Sprintf("copy_string(mut %s, %s)", ar.code, formatByteLit(vb)), true
			}
		}
		return strLitPool[g.rng.intn(len(strLitPool))].lit, true

	default:
		// Value type passed to ref T: place (no copy!), literal, or call result
		cands := g.collectPlaces(scope, false, &t, 2, false)
		if len(cands) > 0 && g.rng.chance(2, 3) {
			ch := cands[g.rng.intn(len(cands))]
			g.sb.use(ch.path)
			g.recordIndexIfVar(ch.code)
			return ch.code, true
		}
		return g.genValExpr(scope, t, depth, true).code, true
	}
}

func (g *viewsGen) primLit(p primInfo, edge, requireTyped bool) rExpr {
	lit := p.safe[g.rng.intn(len(p.safe))]
	if edge {
		lit = p.edge[g.rng.intn(len(p.edge))]
	}
	isDefault := p.name == "bool" || p.name == "i64" || p.name == "f64"
	if requireTyped && !isDefault {
		if p.name == "f32" {
			if strings.HasPrefix(lit, "(") {
				return rExpr{"f32" + lit, precAtom, true}
			}
			return rExpr{fmt.Sprintf("f32(%s)", lit), precAtom, true}
		}
		return rExpr{fmt.Sprintf("%s(%s)", p.name, p.safe[g.rng.intn(len(p.safe))]), precAtom, true}
	}
	prec := precAtom
	if strings.HasPrefix(lit, "-") && !strings.HasPrefix(lit, "(") {
		prec = precUnary
	}
	return rExpr{lit, prec, isDefault}
}

func (g *viewsGen) genValExpr(scope []vVar, t vType, depth int, hasExp bool) rExpr {
	if depth <= 0 {
		return g.genValLeaf(scope, t, hasExp)
	}
	if g.curFn > 0 && g.rng.chance(1, 4) {
		var ids []int
		for i := 0; i < g.curFn; i++ {
			if g.funcs[i].hasRet && g.funcs[i].retTyp.equal(t) {
				ids = append(ids, i)
			}
		}
		if len(ids) > 0 {
			if call, ok := g.tryGenCall(scope, ids[g.rng.intn(len(ids))], depth-1); ok {
				return call
			}
		}
	}
	if t.kind != vkPrim {
		if hasExp && g.rng.chance(1, 3) {
			if t.kind == vkArray && g.rng.chance(1, 2) {
				return rExpr{fmt.Sprintf("filled(%s)", g.genValExpr(scope, *t.elem, depth-1, true).code), precAtom, true}
			}
			return rExpr{"zeroed()", precAtom, true}
		}
		return g.genValLeaf(scope, t, hasExp)
	}
	if t.isBool() {
		return g.genBoolExpr(scope, depth)
	}
	if t.isFloat() {
		a, b := g.genValLeaf(scope, t, hasExp), g.genValLeaf(scope, t, hasExp)
		if !hasExp && !a.typed && !b.typed {
			a = g.primLit(t.prim, false, true)
		}
		op := []string{"+", "-", "*"}[g.rng.intn(3)]
		return rExpr{fmt.Sprintf("(%s %s %s)", a.code, op, b.code), precAtom, a.typed || b.typed}
	}
	a, b := g.genValLeaf(scope, t, hasExp), g.genValLeaf(scope, t, hasExp)
	if !hasExp && !a.typed && !b.typed {
		a = g.primLit(t.prim, false, true)
	}
	switch g.rng.intn(4) {
	case 0:
		return rExpr{fmt.Sprintf("wrapping_add(%s, %s)", a.code, b.code), precAtom, true}
	case 1:
		return rExpr{fmt.Sprintf("wrapping_sub(%s, %s)", a.code, b.code), precAtom, true}
	case 2:
		return rExpr{fmt.Sprintf("(%s ^ %s)", a.code, b.code), precAtom, a.typed || b.typed}
	default:
		c := g.genBoolExpr(scope, 0)
		return rExpr{fmt.Sprintf("select(%s, %s, %s)", c.code, a.code, b.code), precAtom, true}
	}
}

func (g *viewsGen) genBoolExpr(scope []vVar, depth int) rExpr {
	if g.rng.chance(1, 3) {
		cands := g.collectSliceArgPlaces(scope, vU8Type(), false)
		if len(cands) > 0 && g.rng.chance(1, 2) {
			ch := cands[g.rng.intn(len(cands))]
			g.sb.use(ch.path)
			g.recordIndexIfVar(ch.code)
			return rExpr{fmt.Sprintf("is_utf8(%s)", ch.code), precAtom, true}
		}
		if g.rng.chance(1, 2) {
			return rExpr{fmt.Sprintf("is_utf8(%s)", formatByteLit(validUTF8Pool[g.rng.intn(len(validUTF8Pool))])), precAtom, true}
		}
		return rExpr{fmt.Sprintf("is_utf8(%s)", formatByteLit(invalidUTF8Pool[g.rng.intn(len(invalidUTF8Pool))])), precAtom, true}
	}
	if depth > 0 && g.rng.chance(1, 2) {
		ct := g.randInt()
		a, b := g.genValLeaf(scope, ct, false), g.genValLeaf(scope, ct, false)
		if !a.typed && !b.typed {
			a = g.primLit(ct.prim, false, true)
		}
		return rExpr{fmt.Sprintf("(%s %s %s)", a.code, cmpOps[g.rng.intn(len(cmpOps))], b.code), precAtom, true}
	}
	return g.genValLeaf(scope, vBoolType(), true)
}

func (g *viewsGen) genValLeaf(scope []vVar, t vType, hasExp bool) rExpr {
	if places := g.collectPlaces(scope, false, &t, 2, false); len(places) > 0 && g.rng.chance(2, 3) {
		p := places[g.rng.intn(len(places))]
		g.sb.use(p.path)
		g.recordIndexIfVar(p.code)
		if t.explicitCopy(g.structs) {
			return rExpr{fmt.Sprintf("copy(%s)", p.code), precAtom, true}
		}
		return rExpr{p.code, precAtom, true}
	}
	switch t.kind {
	case vkPrim:
		if t.prim.name == "i64" && g.rng.chance(1, 3) {
			var lenCands []vVar
			for _, v := range scope {
				if (v.typ.kind == vkArray || v.typ.isView()) && g.sb.canUse(placePath{root: v.name}) {
					lenCands = append(lenCands, v)
				}
			}
			if len(lenCands) > 0 {
				v := lenCands[g.rng.intn(len(lenCands))]
				g.sb.use(placePath{root: v.name})
				return rExpr{v.name + ".len", precAtom, true}
			}
			return rExpr{"clock_ns()", precAtom, true}
		}
		if t.prim.name == "u8" && g.rng.chance(1, 3) {
			sl := strLitPool[1+g.rng.intn(len(strLitPool)-1)]
			return rExpr{fmt.Sprintf("%s[%d]", sl.lit, g.rng.intn(sl.byteLen)), precAtom, true}
		}
		return g.primLit(t.prim, g.rng.chance(1, 4), !hasExp)
	case vkArray:
		if hasExp && g.rng.chance(1, 2) {
			if g.rng.chance(1, 2) {
				return rExpr{"zeroed()", precAtom, true}
			}
			return rExpr{fmt.Sprintf("filled(%s)", g.genValLeaf(scope, *t.elem, true).code), precAtom, true}
		}
		els := make([]string, t.arrLen)
		for i := range els {
			els[i] = g.genValLeaf(scope, *t.elem, hasExp || i > 0).code
		}
		return rExpr{"[" + strings.Join(els, ", ") + "]", precAtom, true}
	default:
		if hasExp && g.rng.chance(1, 3) {
			return rExpr{"zeroed()", precAtom, true}
		}
		st := g.structs[t.structIdx]
		parts := make([]string, len(st.fields))
		for i, f := range st.fields {
			parts[i] = fmt.Sprintf("%s: %s", f.name, g.genValLeaf(scope, f.typ, true).code)
		}
		lit := fmt.Sprintf("%s{%s}", st.name, strings.Join(parts, ", "))
		if g.inHdr {
			lit = "(" + lit + ")"
		}
		return rExpr{lit, precAtom, true}
	}
}

func (g *viewsGen) genHeaderCond(scope []vVar, depth int) string {
	g.inHdr = true
	c := g.genBoolExpr(scope, depth).code
	g.inHdr = false
	return c
}

func (g *viewsGen) emitCompoundAssign(scope []vVar, lhs string, t vType, ind string) {
	if t.isFloat() {
		g.wf("%s%s %s %s\n", ind, lhs, []string{"+=", "-=", "*="}[g.rng.intn(3)], g.primLit(t.prim, false, false).code)
		return
	}
	switch g.rng.intn(5) {
	case 0:
		g.wf("%s%s %s %s\n", ind, lhs, []string{"&=", "|=", "^="}[g.rng.intn(3)], g.primLit(t.prim, false, false).code)
	case 1:
		g.wf("%s%s >>= %d\n", ind, lhs, g.rng.intn(t.prim.bits))
	case 2:
		g.wf("%s%s &= 7\n%s%s += %d\n", ind, lhs, ind, lhs, 1+g.rng.intn(5))
	case 3:
		g.wf("%s%s &= 7\n%s%s *= 2\n", ind, lhs, ind, lhs)
	default:
		g.wf("%s%s %s %d\n", ind, lhs, []string{"/=", "%="}[g.rng.intn(2)], 1+g.rng.intn(4))
	}
}

func (g *viewsGen) emitBlockStmts(scope []vVar, depth, count int, hasRet bool, retTyp vType) []vVar {
	ind := strings.Repeat("    ", depth)
	for i := 0; i < count; i++ {
		pick := g.rng.intn(8)
		if depth >= 3 && pick >= 5 {
			pick = g.rng.intn(5)
		}
		switch pick {
		case 0, 1:
			if g.curFn > 0 {
				fnIdx := g.rng.intn(g.curFn)
				fn := g.funcs[fnIdx]
				g.resetStmt()
				if call, ok := g.tryGenCall(scope, fnIdx, 1); ok {
					if fn.hasRet {
						vn := g.freshVar()
						g.wf("%slet %s: %s = %s\n", ind, vn, fn.retTyp.name(g.structs), call.code)
						scope = append(scope, vVar{name: vn, typ: fn.retTyp, listCap: -1})
					} else {
						g.wf("%s%s\n", ind, call.code)
					}
					continue
				}
			}
			g.resetStmt()
			g.wf("%sprint(%s)\n", ind, g.genValExpr(scope, g.randPrim(), 1, false).code)
		case 2:
			g.resetStmt()
			places := g.collectPlaces(scope, true, nil, 2, false)
			if len(places) > 0 {
				p := places[g.rng.intn(len(places))]
				g.sb.use(p.path)
				g.recordIndexIfVar(p.code)
				if p.typ.isNumeric() && g.rng.chance(1, 2) {
					g.emitCompoundAssign(scope, p.code, p.typ, ind)
				} else {
					g.wf("%s%s = %s\n", ind, p.code, g.genValExpr(scope, p.typ, 1, true).code)
				}
			} else {
				g.wf("%sprint(%s)\n", ind, g.genValExpr(scope, g.randPrim(), 1, false).code)
			}
		case 3:
			var lists []vVar
			for _, v := range scope {
				if v.typ.kind == vkList && v.mutable && v.listCap > 0 && !g.lockedLists[v.name] {
					lists = append(lists, v)
				}
			}
			if len(lists) > 0 && g.rng.chance(1, 2) {
				lv := lists[g.rng.intn(len(lists))]
				g.wf("%sif %s.len < %d {\n", ind, lv.name, lv.listCap)
				g.resetStmt()
				g.sb.borrowMut(placePath{root: lv.name})
				g.wf("%s    append(mut %s, %s)\n%s}\n", ind, lv.name, g.genValExpr(scope, *lv.typ.elem, 1, true).code, ind)
			} else {
				var seqs []vVar
				for _, v := range scope {
					if (v.typ.kind == vkSlice || v.typ.kind == vkList) && v.mutable {
						seqs = append(seqs, v)
					}
				}
				if len(seqs) > 0 {
					sv := seqs[g.rng.intn(len(seqs))]
					g.wf("%sif %s.len > 0 {\n", ind, sv.name)
					g.resetStmt()
					g.sb.use(placePath{root: sv.name, steps: []pathStep{{isIndex: true}}})
					if sv.typ.elem.isNumeric() && g.rng.chance(1, 2) {
						g.emitCompoundAssign(scope, sv.name+"[0]", *sv.typ.elem, ind+"    ")
					} else {
						g.wf("%s    %s[0] = %s\n", ind, sv.name, g.genValExpr(scope, *sv.typ.elem, 1, true).code)
					}
					g.wf("%s}\n", ind)
				} else {
					g.resetStmt()
					g.wf("%sprint(%s)\n", ind, g.genValExpr(scope, g.randPrim(), 1, false).code)
				}
			}
		case 4:
			g.resetStmt()
			if g.rng.chance(1, 3) {
				s, _ := g.genRefArg(scope, vStrType(), 0)
				g.wf("%sprint(%s)\n", ind, s)
			} else {
				g.wf("%sprint(%s)\n", ind, g.genValExpr(scope, g.randPrim(), 1, false).code)
			}
		case 5:
			g.resetStmt()
			g.wf("%sif %s {\n", ind, g.genHeaderCond(scope, 1))
			g.emitBlockStmts(scope, depth+1, 1, hasRet, retTyp)
			if g.rng.chance(1, 2) {
				g.wf("%s} else {\n", ind)
				g.emitBlockStmts(scope, depth+1, 1, hasRet, retTyp)
			}
			g.wf("%s}\n", ind)
		case 6:
			var seqs []vVar
			for _, v := range scope {
				if v.typ.kind == vkSlice || v.typ.kind == vkList {
					seqs = append(seqs, v)
				}
			}
			if len(seqs) > 0 {
				sv := seqs[g.rng.intn(len(seqs))]
				iv := g.freshVar()
				g.wf("%sfor %s in 0..%s.len {\n", ind, iv, sv.name)
				prevLocked := g.lockedLists[sv.name]
				prevNonEmpty, hadNonEmpty := g.nonEmptySeqs[sv.name]
				if sv.typ.kind == vkList {
					g.lockedLists[sv.name] = true
				}
				g.nonEmptySeqs[sv.name] = iv
				lScope := append(append([]vVar{}, scope...), vVar{name: iv, typ: vI64Type(), listCap: -1})
				g.emitBlockStmts(lScope, depth+1, 1, hasRet, retTyp)
				if sv.typ.kind == vkList && !prevLocked {
					delete(g.lockedLists, sv.name)
				}
				if hadNonEmpty {
					g.nonEmptySeqs[sv.name] = prevNonEmpty
				} else {
					delete(g.nonEmptySeqs, sv.name)
				}
				g.wf("%s}\n", ind)
			} else {
				g.resetStmt()
				g.wf("%sprint(%s)\n", ind, g.genValExpr(scope, g.randPrim(), 1, false).code)
			}
		default:
			vn := g.freshVar()
			g.resetStmt()
			if g.rng.chance(1, 4) {
				lit := strLitPool[g.rng.intn(len(strLitPool))].lit
				g.wf("%slet %s: str = %s\n", ind, vn, lit)
				scope = append(scope, vVar{name: vn, typ: vStrType(), listCap: -1})
			} else {
				t := g.pickPalette()
				mut := g.rng.chance(2, 3)
				kw := "let"
				if mut {
					kw = "var"
				}
				g.wf("%s%s %s: %s = %s\n", ind, kw, vn, t.name(g.structs), g.genValExpr(scope, t, 1, true).code)
				scope = append(scope, vVar{name: vn, typ: t, mutable: mut, listCap: -1})
			}
		}
	}
	return scope
}
