package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// Two-module random program generator for v0.0.6 sections 23 (modules),
// 24 (generic functions and types) and 25 (maps). Each program is a directory
// of two files, main.chi and <mod>.chi, deterministic from seed and index.

type (
	modProgram struct {
		modName, modFile, modSrc, mainSrc string
		stats                             modGenStats
	}
	modGenStats struct {
		typeArgSigs                                                []string
		depth2Args, depth3Args                                     int
		mapMovesRow, mapFullToRoom, largeMapFull                   bool
		mapRowWrite                                                bool
		nestedCallOut, builtStructOut, unionPayloadOut, arrElemOut bool
		diffArrElems                                               bool
		sameNameGen, cCollisionGen, sameNameLists                  bool
		stopKind                                                   int
		stopWantCode, stopWantFile                                 string
	}
	mKind int
	mType struct {
		kind            mKind
		prim            primInfo
		declIdx, arrLen int
		elem, errTyp    *mType
		typeArgs        []mType
		tpName          string
	}
	mDistinctDecl struct {
		name  string
		inMod bool
		base  primInfo
	}
	mField struct {
		name string
		typ  mType
	}
	mStructDecl struct {
		name       string
		inMod      bool
		typeParams []string
		fields     []mField
	}
	mCase struct {
		name       string
		hasPayload bool
		payload    mType
	}
	mUnionDecl struct {
		name       string
		inMod      bool
		typeParams []string
		cases      []mCase
	}
	mVar struct {
		v string
		t mType
	}
	mParam struct {
		name string
		kind int // 0=val, 1=ref, 2=mut, 3=ref[]T, 4=ref Box[T], 5=Option[T], 6=GenUnion[T]
		typ  mType
	}
	mFuncDecl struct {
		name       string
		inMod      bool
		typeParams []string
		params     []mParam
		hasRet     bool
		retTyp     mType
		body       []string
	}
	mapKeyInfo struct {
		typ           mType
		base          primInfo
		distinct, mod bool
	}
	mapModel struct {
		cap                                    int
		rows                                   []int
		pos                                    map[int]int
		hitFull, roomAgain, movedRow, wroteRow bool
	}
	builtMap struct {
		constDecls, stmts, keys []string
		arenaBytes, poolBytes   int64
		name                    string
		ki                      mapKeyInfo
		valTyp                  mType
		model                   *mapModel
	}
	modGen struct {
		rng                           *splitMix64
		modName                       string
		index, kLim, stopKind, seq    int
		samePairIsUnion               bool
		samePairMain                  int
		distincts                     []mDistinctDecl
		structs, genStructs           []mStructDecl
		unions, genUnions             []mUnionDecl
		genFuncs                      []mFuncDecl
		showMain, showMod, mapHelpers map[string]string
		showMainD, showModD, mapHelpD []string
		stats                         modGenStats
	}
)

const (
	mkPrim mKind = iota
	mkDistinct
	mkHandle
	mkStruct
	mkUnion
	mkArray
	mkOption
	mkResult
	mkGenStruct
	mkGenUnion
	mkTypeParam
)

var (
	modNamePool  = []string{"a", "m", "kit", "a_b", "mod_x"}
	modFloatSafe = []string{"0.0", "-0.0", "1.5", "-2.25", "3.75", "-0.5", "12.5"}
	tpABC        = []string{"A", "B", "C"}
)

func stopKindForIndex(index int) int {
	return map[int]int{2: 5, 4: 1, 5: 5, 7: 2, 10: 3, 12: 4, 18: 6}[index%19]
}

func generateRandomModuleProgram(seed uint64, index int) modProgram {
	r := newRNG(seed^0x5a7e3c91a3b1c7d9, index)
	g := &modGen{
		rng: r, modName: modNamePool[r.intn(len(modNamePool))], index: index, kLim: 2 + r.intn(3),
		stopKind: stopKindForIndex(index), samePairMain: -1,
		showMain: map[string]string{}, showMod: map[string]string{}, mapHelpers: map[string]string{},
	}
	g.stats.stopKind = g.stopKind
	g.buildDecls()
	modSrc := g.emitModule()
	mainSrc := g.emitMain()
	return modProgram{g.modName, g.modName + ".chi", modSrc, mainSrc, g.stats}
}

func (g *modGen) fresh(p string) string { g.seq++; return fmt.Sprintf("%s%d", p, g.seq) }
func mPtr(t mType) *mType               { return &t }
func (g *modGen) qual(inMod, fromMain bool, n string) string {
	if fromMain && inMod {
		return g.modName + "." + n
	}
	return n
}

func (t mType) depth() int {
	switch t.kind {
	case mkArray, mkOption:
		return 1 + t.elem.depth()
	case mkResult:
		return 1 + max(t.elem.depth(), t.errTyp.depth())
	case mkGenStruct, mkGenUnion:
		mx := 0
		for _, a := range t.typeArgs {
			mx = max(mx, a.depth())
		}
		return 1 + mx
	}
	return 0
}

func (t mType) subst(params []string, args []mType) mType {
	switch t.kind {
	case mkTypeParam:
		for i, p := range params {
			if p == t.tpName {
				return args[i]
			}
		}
	case mkArray:
		return mType{kind: mkArray, arrLen: t.arrLen, elem: mPtr(t.elem.subst(params, args))}
	case mkOption:
		return mType{kind: mkOption, elem: mPtr(t.elem.subst(params, args))}
	case mkResult:
		return mType{kind: mkResult, elem: mPtr(t.elem.subst(params, args)), errTyp: mPtr(t.errTyp.subst(params, args))}
	case mkGenStruct, mkGenUnion:
		na := make([]mType, len(t.typeArgs))
		for i, a := range t.typeArgs {
			na[i] = a.subst(params, args)
		}
		return mType{kind: t.kind, declIdx: t.declIdx, typeArgs: na}
	}
	return t
}

func (g *modGen) structDecl(t mType) mStructDecl {
	if t.kind == mkStruct {
		return g.structs[t.declIdx]
	}
	return g.genStructs[t.declIdx]
}
func (g *modGen) unionDecl(t mType) mUnionDecl {
	if t.kind == mkUnion {
		return g.unions[t.declIdx]
	}
	return g.genUnions[t.declIdx]
}

func (t mType) name(g *modGen, fromMain bool) string {
	switch t.kind {
	case mkPrim:
		return t.prim.name
	case mkDistinct:
		d := g.distincts[t.declIdx]
		return g.qual(d.inMod, fromMain, d.name)
	case mkHandle:
		return "Handle[" + t.elem.name(g, fromMain) + "]"
	case mkStruct:
		s := g.structs[t.declIdx]
		return g.qual(s.inMod, fromMain, s.name)
	case mkUnion:
		u := g.unions[t.declIdx]
		return g.qual(u.inMod, fromMain, u.name)
	case mkArray:
		return fmt.Sprintf("[%d]%s", t.arrLen, t.elem.name(g, fromMain))
	case mkOption:
		return "Option[" + t.elem.name(g, fromMain) + "]"
	case mkResult:
		return fmt.Sprintf("Result[%s, %s]", t.elem.name(g, fromMain), t.errTyp.name(g, fromMain))
	case mkGenStruct, mkGenUnion:
		inMod, n := false, ""
		if t.kind == mkGenStruct {
			inMod, n = g.genStructs[t.declIdx].inMod, g.genStructs[t.declIdx].name
		} else {
			inMod, n = g.genUnions[t.declIdx].inMod, g.genUnions[t.declIdx].name
		}
		parts := make([]string, len(t.typeArgs))
		for i, a := range t.typeArgs {
			parts[i] = a.name(g, fromMain)
		}
		return fmt.Sprintf("%s[%s]", g.qual(inMod, fromMain, n), strings.Join(parts, ", "))
	default:
		return t.tpName
	}
}

func (t mType) explicitCopy(g *modGen) bool {
	switch t.kind {
	case mkArray, mkTypeParam:
		return true
	case mkOption:
		return t.elem.explicitCopy(g)
	case mkResult:
		return t.elem.explicitCopy(g) || t.errTyp.explicitCopy(g)
	case mkStruct, mkGenStruct:
		s := g.structDecl(t)
		for _, f := range s.fields {
			if f.typ.subst(s.typeParams, t.typeArgs).explicitCopy(g) {
				return true
			}
		}
	case mkUnion, mkGenUnion:
		u := g.unionDecl(t)
		for _, c := range u.cases {
			if c.hasPayload && c.payload.subst(u.typeParams, t.typeArgs).explicitCopy(g) {
				return true
			}
		}
	}
	return false
}

func (t mType) place(g *modGen, expr string) string {
	if t.explicitCopy(g) {
		return "copy(" + expr + ")"
	}
	return expr
}

func (t mType) layout(g *modGen) (size, align int64) {
	switch t.kind {
	case mkPrim:
		sz := int64(max(1, t.prim.bits/8))
		return sz, sz
	case mkDistinct:
		return (mType{kind: mkPrim, prim: g.distincts[t.declIdx].base}).layout(g)
	case mkHandle:
		return 12, 4 // rule 5.5
	case mkArray:
		es, ea := t.elem.layout(g)
		return int64(t.arrLen) * es, ea
	case mkStruct, mkGenStruct:
		s, off := g.structDecl(t), int64(0)
		align = 1
		for _, f := range s.fields {
			fs, fa := f.typ.subst(s.typeParams, t.typeArgs).layout(g)
			align, off = max(align, fa), alignUp(off, fa)+fs
		}
		return alignUp(off, align), align
	case mkUnion, mkGenUnion:
		u := g.unionDecl(t)
		var ms, ma int64
		for _, c := range u.cases {
			if c.hasPayload {
				ps, pa := c.payload.subst(u.typeParams, t.typeArgs).layout(g)
				ms, ma = max(ms, ps), max(ma, pa)
			}
		}
		if ma == 0 {
			return 4, 4
		}
		return mTagLayout(ms, ma)
	case mkOption:
		return mTagLayout(t.elem.layout(g))
	case mkResult:
		s1, a1 := t.elem.layout(g)
		s2, a2 := t.errTyp.layout(g)
		return mTagLayout(max(s1, s2), max(a1, a2))
	}
	return 8, 8
}

func mTagLayout(ms, ma int64) (int64, int64) {
	a := max(ma, 4)
	return alignUp(alignUp(4, ma)+ms, a), a
}

func mapArenaStep(used, capN, ks, ka, vs, va int64) int64 {
	var b int64
	if capN > 0 {
		for b = 1; b < 2*capN; b *= 2 {
		}
	}
	return alignUp(alignUp(alignUp(used, 4)+4*b, ka)+capN*ks, va) + capN*vs
}

func (g *modGen) randPrim() primInfo {
	if c := g.rng.intn(11); c < 8 {
		return intPrims[c]
	} else if c < 10 {
		return floatPrims[c-8]
	}
	return boolPrim
}

func (g *modGen) randBaseType(fromMain bool) mType {
	idx := 0
	if fromMain && g.rng.chance(1, 2) {
		idx = 1
	}
	switch g.rng.intn(6) {
	case 0, 1, 2:
		return mType{kind: mkPrim, prim: g.randPrim()}
	case 3:
		return mType{kind: mkDistinct, declIdx: idx}
	case 4:
		return mType{kind: mkStruct, declIdx: idx}
	default:
		return mType{kind: mkUnion, declIdx: idx}
	}
}

func (g *modGen) visibleGen(inMod, only1 bool) (gs, gu []int) {
	for i, s := range g.genStructs {
		if (!inMod || s.inMod) && (!only1 || len(s.typeParams) == 1) {
			gs = append(gs, i)
		}
	}
	for i, u := range g.genUnions {
		if (!inMod || u.inMod) && (!only1 || len(u.typeParams) == 1) {
			gu = append(gu, i)
		}
	}
	return gs, gu
}

func (g *modGen) wrapOneLevel(primary, secondary []mType, fromMain bool) mType {
	r := g.rng
	pick := func(ps []mType) mType { return ps[r.intn(len(ps))] }
	gS, gU := g.visibleGen(!fromMain, false)
	mkArgs := func(n int) []mType {
		a := make([]mType, n)
		a[0] = pick(primary)
		for i := 1; i < n; i++ {
			a[i] = pick(secondary)
		}
		return a
	}
	switch r.intn(7) {
	case 0:
		return mType{kind: mkArray, arrLen: 1 + r.intn(2), elem: mPtr(pick(primary))}
	case 1:
		return mType{kind: mkOption, elem: mPtr(pick(primary))}
	case 2:
		return mType{kind: mkResult, elem: mPtr(pick(primary)), errTyp: mPtr(pick(secondary))}
	case 3, 4:
		idx := gS[r.intn(len(gS))]
		return mType{kind: mkGenStruct, declIdx: idx, typeArgs: mkArgs(len(g.genStructs[idx].typeParams))}
	default:
		idx := gU[r.intn(len(gU))]
		return mType{kind: mkGenUnion, declIdx: idx, typeArgs: mkArgs(len(g.genUnions[idx].typeParams))}
	}
}

func (g *modGen) buildPalette(fromMain bool, maxDepth int) []mType {
	d0a, d0b := g.randBaseType(fromMain), g.randBaseType(fromMain)
	d0s := []mType{d0a, d0b}
	d1 := g.wrapOneLevel(d0s, d0s, fromMain)
	pal := []mType{d0a, d0b, d1}
	if maxDepth >= 2 {
		d2 := g.wrapOneLevel([]mType{d1}, d0s, fromMain)
		pal = append(pal, d2)
		if maxDepth >= 3 {
			pal = append(pal, g.wrapOneLevel([]mType{d2}, d0s, fromMain))
		}
	}
	return pal
}

func (g *modGen) primLit(p primInfo) string {
	if p.name == "bool" {
		return p.safe[g.rng.intn(2)]
	}
	if p.isFloat {
		return modFloatSafe[g.rng.intn(len(modFloatSafe))]
	}
	if g.rng.chance(1, 4) {
		return p.edge[g.rng.intn(len(p.edge))]
	}
	return p.safe[g.rng.intn(len(p.safe))]
}

func (g *modGen) emitValue(t mType, fromMain bool) string {
	switch t.kind {
	case mkPrim:
		return g.primLit(t.prim)
	case mkDistinct:
		d := g.distincts[t.declIdx]
		return fmt.Sprintf("%s(%s)", g.qual(d.inMod, fromMain, d.name), g.primLit(d.base))
	case mkStruct, mkGenStruct:
		s := g.structDecl(t)
		parts := make([]string, len(s.fields))
		for i, f := range s.fields {
			parts[i] = fmt.Sprintf("%s: %s", f.name, g.emitValue(f.typ.subst(s.typeParams, t.typeArgs), fromMain))
		}
		return fmt.Sprintf("%s{%s}", g.qual(s.inMod, fromMain, s.name), strings.Join(parts, ", "))
	case mkUnion, mkGenUnion:
		u := g.unionDecl(t)
		c := u.cases[g.rng.intn(len(u.cases))]
		uName := g.qual(u.inMod, fromMain, u.name)
		if !c.hasPayload {
			return uName + "." + c.name
		}
		return fmt.Sprintf("%s.%s(%s)", uName, c.name, g.emitValue(c.payload.subst(u.typeParams, t.typeArgs), fromMain))
	case mkArray:
		parts := make([]string, t.arrLen)
		for i := range parts {
			parts[i] = g.emitValue(*t.elem, fromMain)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case mkOption:
		if g.rng.chance(1, 3) {
			return "None"
		}
		return "Some(" + g.emitValue(*t.elem, fromMain) + ")"
	case mkResult:
		if g.rng.chance(1, 2) {
			return "Ok(" + g.emitValue(*t.elem, fromMain) + ")"
		}
		return "Err(" + g.emitValue(*t.errTyp, fromMain) + ")"
	}
	panic("unhandled mType in emitValue")
}

func (g *modGen) emitPrintCall(t mType, expr string, fromMain bool) string {
	switch t.kind {
	case mkPrim:
		return fmt.Sprintf("print(%s)", expr)
	case mkDistinct:
		return fmt.Sprintf("print(%s(%s))", g.distincts[t.declIdx].base.name, expr)
	default:
		key := t.name(g, fromMain)
		m, decls, pref := g.showMod, &g.showModD, "mshow_"
		if fromMain {
			m, decls, pref = g.showMain, &g.showMainD, "show_"
		}
		fn, ok := m[key]
		if !ok {
			fn = fmt.Sprintf("%s%d", pref, len(m))
			m[key] = fn
			*decls = append(*decls, fmt.Sprintf("fn %s(x: ref %s) {\n%s\n}", fn, key, strings.Join(g.emitPrintBody(t, "x", fromMain), "\n")))
		}
		return fmt.Sprintf("%s(%s)", fn, expr)
	}
}

func (g *modGen) emitPrintBody(t mType, expr string, fromMain bool) []string {
	switch t.kind {
	case mkStruct, mkGenStruct:
		s := g.structDecl(t)
		out := make([]string, len(s.fields))
		for i, f := range s.fields {
			out[i] = "    " + g.emitPrintCall(f.typ.subst(s.typeParams, t.typeArgs), expr+"."+f.name, fromMain)
		}
		return out
	case mkArray:
		ix := g.fresh("ix")
		return []string{fmt.Sprintf("    for %s in 0..%d {", ix, t.arrLen), "        " + g.emitPrintCall(*t.elem, fmt.Sprintf("%s[%s]", expr, ix), fromMain), "    }"}
	case mkOption:
		v := g.fresh("ov")
		return []string{fmt.Sprintf("    match %s {", t.place(g, expr)), fmt.Sprintf("        Some(%s) {", v), "            print(1)", "            " + g.emitPrintCall(*t.elem, v, fromMain), "        }", "        None {", "            print(0)", "        }", "    }"}
	case mkResult:
		v, e := g.fresh("okv"), g.fresh("erv")
		return []string{fmt.Sprintf("    match %s {", t.place(g, expr)), fmt.Sprintf("        Ok(%s) {", v), "            print(1)", "            " + g.emitPrintCall(*t.elem, v, fromMain), "        }", fmt.Sprintf("        Err(%s) {", e), "            print(2)", "            " + g.emitPrintCall(*t.errTyp, e, fromMain), "        }", "    }"}
	case mkUnion, mkGenUnion:
		u := g.unionDecl(t)
		out, uName := []string{fmt.Sprintf("    match %s {", t.place(g, expr))}, g.qual(u.inMod, fromMain, u.name)
		for ci, c := range u.cases {
			if !c.hasPayload {
				out = append(out, fmt.Sprintf("        %s.%s {", uName, c.name), fmt.Sprintf("            print(%d)", ci), "        }")
			} else {
				v := g.fresh("uv")
				out = append(out, fmt.Sprintf("        %s.%s(%s) {", uName, c.name, v), fmt.Sprintf("            print(%d)", ci),
					"            "+g.emitPrintCall(c.payload.subst(u.typeParams, t.typeArgs), v, fromMain), "        }")
			}
		}
		return append(out, "    }")
	}
	panic("unhandled mType in emitPrintBody")
}

func (g *modGen) buildDecls() {
	r := g.rng
	g.distincts = []mDistinctDecl{{"ModKey", true, intPrims[r.intn(8)]}, {"MainKey", false, intPrims[r.intn(8)]}}
	p1, p2, p3, p4 := g.randPrim(), g.randPrim(), g.randPrim(), g.randPrim()
	g.structs = []mStructDecl{
		{"ModRec", true, nil, []mField{{"a", mType{kind: mkPrim, prim: p1}}, {"b", mType{kind: mkPrim, prim: p2}}}},
		{"MainRec", false, nil, []mField{{"k", mType{kind: mkPrim, prim: p3}}, {"w", mType{kind: mkPrim, prim: p4}}}},
	}
	g.unions = []mUnionDecl{
		{"ModTag", true, nil, []mCase{{name: "Empty"}, {"Num", true, mType{kind: mkPrim, prim: p1}}, {"Rec", true, mType{kind: mkStruct, declIdx: 0}}}},
		{"MainTag", false, nil, []mCase{{name: "Nil"}, {"Val", true, mType{kind: mkPrim, prim: p3}}, {"Item", true, mType{kind: mkStruct, declIdx: 1}}}},
	}
	// 3..5 random generic structs/unions across both files.
	for i, nGen := 0, 3+r.intn(3); i < nGen; i++ {
		inMod, isUnion, nTP := r.chance(1, 2), r.chance(1, 2), 1+r.intn(3)
		if i < 3 {
			inMod, nTP = i < 2, 1
			if i < 2 {
				isUnion = i == 1
			}
		}
		tps := []string{"T"}
		if nTP > 1 {
			tps = append([]string(nil), tpABC[:nTP]...)
		}
		if isUnion {
			name := fmt.Sprintf("Choice%d", len(g.genUnions))
			if !inMod {
				name = fmt.Sprintf("LChoice%d", len(g.genUnions))
				if i == 2 && r.chance(1, 2) {
					name, g.stats.sameNameGen = g.genUnions[0].name, true
					g.samePairIsUnion, g.samePairMain = true, len(g.genUnions)
				}
			}
			var cases []mCase
			if r.chance(2, 3) {
				cases = append(cases, mCase{name: "Empty"})
			}
			for ti, tp := range tps {
				cases = append(cases, mCase{fmt.Sprintf("C%d", ti), true, g.wrapTP(tp, tps, inMod)})
			}
			if len(cases) < 2 {
				cases = append(cases, mCase{"Tag", true, mType{kind: mkPrim, prim: intPrims[2]}})
			}
			g.genUnions = append(g.genUnions, mUnionDecl{name, inMod, tps, cases})
		} else {
			name := fmt.Sprintf("Box%d", len(g.genStructs))
			if !inMod {
				name = fmt.Sprintf("LBox%d", len(g.genStructs))
				if i == 2 && r.chance(1, 2) {
					name, g.stats.sameNameGen = g.genStructs[0].name, true
					g.samePairIsUnion, g.samePairMain = false, len(g.genStructs)
				}
			}
			fields := make([]mField, len(tps))
			for ti, tp := range tps {
				fields[ti] = mField{fmt.Sprintf("f%d", ti), g.wrapTP(tp, tps, inMod)}
			}
			if len(fields) < 3 && r.chance(2, 3) {
				fields = append(fields, mField{"tag", mType{kind: mkPrim, prim: g.randPrim()}})
			}
			g.genStructs = append(g.genStructs, mStructDecl{name, inMod, tps, fields})
		}
	}
	// 3..8 random generic functions across both files.
	for i, nFn := 0, 3+r.intn(6); i < nFn; i++ {
		inMod := i < 2 || (i > 2 && r.chance(1, 2))
		name := fmt.Sprintf("gf_%d", i)
		if !inMod {
			name = fmt.Sprintf("lgf_%d", i)
			if i == 2 {
				if nm := r.intn(5); nm < 2 {
					name, g.stats.sameNameGen = g.genFuncs[0].name, true
				} else if nm < 4 {
					name, g.stats.cCollisionGen = g.modName+"_"+g.genFuncs[0].name, true
				}
			}
		}
		g.addRandomGenFunc(inMod, name)
	}
}

func (g *modGen) wrapTP(tp string, tps []string, inMod bool) mType {
	r, base := g.rng, mType{kind: mkTypeParam, tpName: tp}
	prevS, prevU := g.visibleGen(inMod, false)
	mkArgs := func(n int) []mType {
		a := make([]mType, n)
		a[0] = base
		for k := 1; k < n; k++ {
			a[k] = mType{kind: mkTypeParam, tpName: tps[r.intn(len(tps))]}
		}
		return a
	}
	switch r.intn(7) {
	case 2:
		return mType{kind: mkArray, arrLen: 2 + r.intn(2), elem: mPtr(base)}
	case 3:
		return mType{kind: mkOption, elem: mPtr(base)}
	case 4:
		other := mType{kind: mkPrim, prim: g.randPrim()}
		if len(tps) > 1 && r.chance(1, 2) {
			other = mType{kind: mkTypeParam, tpName: tps[r.intn(len(tps))]}
		}
		return mType{kind: mkResult, elem: mPtr(base), errTyp: mPtr(other)}
	case 5:
		if len(prevS) > 0 {
			si := prevS[r.intn(len(prevS))]
			return mType{kind: mkGenStruct, declIdx: si, typeArgs: mkArgs(len(g.genStructs[si].typeParams))}
		}
	case 6:
		if len(prevU) > 0 {
			ui := prevU[r.intn(len(prevU))]
			return mType{kind: mkGenUnion, declIdx: ui, typeArgs: mkArgs(len(g.genUnions[ui].typeParams))}
		}
	}
	return base
}

const (
	psParam = iota
	psOther
	psNestedCall
	psBuiltStruct
	psUnionPayload
	psArrElem
)

type tpPlace struct {
	expr, tp string
	mut      bool
	src      int
	valID    int // non-zero origin ID; unequal non-zero IDs mean different origins (not necessarily different values)
}

func (g *modGen) extractToTP(t mType, expr, tp, outVar, ind string, fromMain bool) ([]string, bool) {
	arm := func(head string, inner []string, ok bool) []string {
		if !ok {
			return []string{ind + "    " + head + " {}"}
		}
		return append(append([]string{ind + "    " + head + " {"}, inner...), ind+"    }")
	}
	switch t.kind {
	case mkTypeParam:
		if t.tpName == tp {
			return []string{fmt.Sprintf("%s%s = copy(%s)", ind, outVar, expr)}, true
		}
	case mkArray:
		return g.extractToTP(*t.elem, fmt.Sprintf("%s[%d]", expr, g.rng.intn(t.arrLen)), tp, outVar, ind, fromMain)
	case mkOption:
		iv := g.fresh("iv")
		if inner, ok := g.extractToTP(*t.elem, iv, tp, outVar, ind+"        ", fromMain); ok {
			return append(append([]string{fmt.Sprintf("%smatch copy(%s) {", ind, expr)}, arm("Some("+iv+")", inner, true)...), ind+"    None {}", ind+"}"), true
		}
	case mkResult:
		iv, ev := g.fresh("iv"), g.fresh("ev")
		okL, ok1 := g.extractToTP(*t.elem, iv, tp, outVar, ind+"        ", fromMain)
		erL, ok2 := g.extractToTP(*t.errTyp, ev, tp, outVar, ind+"        ", fromMain)
		if ok1 || ok2 {
			lines := append([]string{fmt.Sprintf("%smatch copy(%s) {", ind, expr)}, arm("Ok("+iv+")", okL, ok1)...)
			return append(append(lines, arm("Err("+ev+")", erL, ok2)...), ind+"}"), true
		}
	case mkGenStruct:
		s := g.genStructs[t.declIdx]
		for _, f := range s.fields {
			if inner, ok := g.extractToTP(f.typ.subst(s.typeParams, t.typeArgs), expr+"."+f.name, tp, outVar, ind, fromMain); ok {
				return inner, true
			}
		}
	case mkGenUnion:
		u := g.genUnions[t.declIdx]
		uName, lines, anyOK := g.qual(u.inMod, fromMain, u.name), []string{fmt.Sprintf("%smatch copy(%s) {", ind, expr)}, false
		for _, c := range u.cases {
			if !c.hasPayload {
				lines = append(lines, fmt.Sprintf("%s    %s.%s {}", ind, uName, c.name))
				continue
			}
			bv := g.fresh("uv")
			inner, ok := g.extractToTP(c.payload.subst(u.typeParams, t.typeArgs), bv, tp, outVar, ind+"        ", fromMain)
			anyOK = anyOK || ok
			lines = append(lines, arm(fmt.Sprintf("%s.%s(%s)", uName, c.name, bv), inner, ok)...)
		}
		if anyOK {
			return append(lines, ind+"}"), true
		}
	}
	return nil, false
}

func (g *modGen) addRandomGenFunc(inMod bool, fnName string) {
	r, fromMain := g.rng, !inMod
	tps := []string{"T"}
	if r.chance(1, 2) {
		tps = []string{"A", "B"}
	}
	visGS1, visGU1 := g.visibleGen(inMod, true)
	var params []mParam
	var places, mutPlaces []tpPlace
	var sliceParam, sliceTP, matchParam string
	var matchTyp mType
	nextValID := 1
	newValID := func() int { id := nextValID; nextValID++; return id }
	addParam := func(name string, kind int, typ mType, placeExpr, tp string) {
		params = append(params, mParam{name, kind, typ})
		if placeExpr != "" {
			pl := tpPlace{placeExpr, tp, kind == 2, psParam, newValID()}
			places = append(places, pl)
			if pl.mut {
				mutPlaces = append(mutPlaces, pl)
			}
		}
	}
	for pi, tp := range tps {
		tpT, pName := mType{kind: mkTypeParam, tpName: tp}, fmt.Sprintf("p%d", pi)
		addFB := func() { addParam(fmt.Sprintf("fb%d", pi), 1, tpT, fmt.Sprintf("fb%d", pi), tp) }
		switch roll := r.intn(9); {
		case roll <= 2:
			addParam(pName, r.intn(2), tpT, pName, tp)
		case roll == 3:
			addParam(pName, 2, tpT, pName, tp)
		case roll == 4:
			addParam(pName, 3, tpT, "", tp)
			addFB()
			if sliceParam == "" {
				sliceParam, sliceTP = pName, tp
			}
		case roll == 5 && len(visGS1) > 0:
			si := visGS1[r.intn(len(visGS1))]
			if g.genStructs[si].fields[0].typ.kind == mkTypeParam {
				addParam(pName, 4, mType{kind: mkGenStruct, declIdx: si, typeArgs: []mType{tpT}}, pName+".f0", tp)
			} else {
				addParam(pName, 4, mType{kind: mkGenStruct, declIdx: si, typeArgs: []mType{tpT}}, "", tp)
				addFB()
			}
		case roll == 6:
			optT := mType{kind: mkOption, elem: mPtr(tpT)}
			addParam(pName, 5, optT, "", tp)
			addFB()
			if matchParam == "" {
				matchParam, matchTyp = pName, optT
			}
		case roll >= 7 && len(visGU1) > 0:
			ut := mType{kind: mkGenUnion, declIdx: visGU1[r.intn(len(visGU1))], typeArgs: []mType{tpT}}
			addParam(pName, 6, ut, "", tp)
			addFB()
			if matchParam == "" {
				matchParam, matchTyp = pName, ut
			}
		default:
			addParam(pName, 1, tpT, pName, tp)
		}
	}
	if len(params) < 3 && r.chance(3, 4) {
		addParam("extra", 1+r.intn(2), mType{kind: mkTypeParam, tpName: tps[0]}, "extra", tps[0])
	}

	findTwoPlaces := func(tp string) (tpPlace, tpPlace, bool) {
		var cands []tpPlace
		seen := map[string]bool{}
		for _, pl := range places {
			if pl.tp == tp && !seen[pl.expr] {
				seen[pl.expr], cands = true, append(cands, pl)
			}
		}
		a := cands[r.intn(len(cands))]
		var diffCands []tpPlace
		if a.valID != 0 {
			for _, c := range cands {
				if c.valID != 0 && c.valID != a.valID {
					diffCands = append(diffCands, c)
				}
			}
		}
		if len(diffCands) > 0 {
			return a, diffCands[r.intn(len(diffCands))], true
		}
		if len(cands) < 2 {
			return a, a, false
		}
		b := cands[(r.intn(len(cands)-1)+1)%len(cands)]
		for b.expr == a.expr {
			b = cands[r.intn(len(cands))]
		}
		return a, b, false
	}
	findPlace := func(tp string) tpPlace { a, _, _ := findTwoPlaces(tp); return a }
	pickPreferred := func(tp, exclude string, excludeValID int, usedSrc map[int]bool) (tpPlace, bool) {
		var tiers [4][]tpPlace
		for _, pl := range places {
			if pl.tp == tp && pl.expr != exclude {
				if excludeValID != 0 && pl.valID != 0 && pl.valID != excludeValID {
					if pl.src >= psNestedCall && !usedSrc[pl.src] {
						tiers[0] = append(tiers[0], pl)
					} else {
						tiers[1] = append(tiers[1], pl)
					}
					continue
				}
				ti := 3
				if pl.src >= psNestedCall {
					ti = map[bool]int{true: 2, false: 3}[!usedSrc[pl.src]]
				}
				tiers[ti] = append(tiers[ti], pl)
			}
		}
		for _, t := range tiers {
			if len(t) > 0 {
				return t[r.intn(len(t))], true
			}
		}
		return tpPlace{}, false
	}

	hasRet, retTP := true, tps[r.intn(len(tps))]
	retChoices := []int{0, 0, 0, 0, 0, 1, 2, 3}
	if len(visGS1) > 0 {
		retChoices = append(retChoices, 4)
	}
	if len(mutPlaces) > 0 {
		retChoices = append(retChoices, 5)
	}
	retT := mType{kind: mkTypeParam, tpName: retTP}
	var retTyp mType
	switch retChoices[r.intn(len(retChoices))] {
	case 0:
		retTyp = retT
	case 1:
		retTyp = mType{kind: mkOption, elem: mPtr(retT)}
	case 2:
		retTyp = mType{kind: mkArray, arrLen: 2, elem: mPtr(retT)}
	case 3:
		errT := mType{kind: mkPrim, prim: intPrims[2]}
		if len(tps) == 2 {
			errT = mType{kind: mkTypeParam, tpName: "B"}
		}
		retTyp = mType{kind: mkResult, elem: mPtr(mType{kind: mkTypeParam, tpName: tps[0]}), errTyp: mPtr(errT)}
	case 4:
		retTyp = mType{kind: mkGenStruct, declIdx: visGS1[r.intn(len(visGS1))], typeArgs: []mType{retT}}
	default:
		hasRet = false
	}

	// Body statements: copy, slice/array read, match, built generic struct, nested generic call.
	tp0, cn := tps[r.intn(len(tps))], g.fresh("cp")
	cpSrc := findPlace(tp0)
	stmtBlocks := [][]string{{fmt.Sprintf("let %s = copy(%s)", cn, cpSrc.expr)}}
	places = append(places, tpPlace{cn, tp0, false, psOther, cpSrc.valID})

	if sliceParam != "" {
		v, idx := g.fresh("el"), r.intn(3)
		stmtBlocks = append(stmtBlocks, []string{
			fmt.Sprintf("var %s: %s = copy(%s)", v, sliceTP, findPlace(sliceTP).expr),
			fmt.Sprintf("if %s.len > %d {", sliceParam, idx), fmt.Sprintf("    %s = copy(%s[%d])", v, sliceParam, idx), "}",
		})
		places = append(places, tpPlace{v, sliceTP, false, psOther, 0})
	} else if r.chance(1, 2) {
		tp, an, vn := tps[r.intn(len(tps))], g.fresh("ar"), g.fresh("el")
		s0, s1, diff := findTwoPlaces(tp)
		g.stats.diffArrElems = g.stats.diffArrElems || diff
		elemIdx := r.intn(2)
		stmtBlocks = append(stmtBlocks, []string{
			fmt.Sprintf("let %s: [2]%s = [copy(%s), copy(%s)]", an, tp, s0.expr, s1.expr),
			fmt.Sprintf("let %s = copy(%s[%d])", vn, an, elemIdx),
		})
		elemValID := s0.valID
		if elemIdx == 1 {
			elemValID = s1.valID
		}
		places = append(places, tpPlace{vn, tp, false, psArrElem, elemValID})
	}
	if matchParam != "" {
		tp, src, outV := "", psUnionPayload, g.fresh("uo")
		if matchTyp.kind == mkOption {
			tp, src = matchTyp.elem.tpName, psOther
		} else {
			tp = matchTyp.typeArgs[0].tpName
		}
		if lines, ok := g.extractToTP(matchTyp, matchParam, tp, outV, "", fromMain); ok {
			stmtBlocks = append(stmtBlocks, append([]string{fmt.Sprintf("var %s: %s = copy(%s)", outV, tp, findPlace(tp).expr)}, lines...))
			places = append(places, tpPlace{outV, tp, false, src, 0})
		}
	}
	if len(visGS1) > 0 && r.chance(2, 3) {
		si, tp, gbn := visGS1[r.intn(len(visGS1))], tps[r.intn(len(tps))], g.fresh("gb")
		bt := mType{kind: mkGenStruct, declIdx: si, typeArgs: []mType{{kind: mkTypeParam, tpName: tp}}}
		gbSrc := findPlace(tp)
		blk := []string{fmt.Sprintf("let %s: %s = %s", gbn, bt.name(g, fromMain), g.buildGenStructExpr(si, bt.typeArgs, map[string]string{tp: gbSrc.expr}, fromMain))}
		if g.genStructs[si].fields[0].typ.kind == mkTypeParam {
			places = append(places, tpPlace{gbn + ".f0", tp, false, psBuiltStruct, gbSrc.valID})
		} else {
			gbo := g.fresh("go")
			if ex, ok := g.extractToTP(bt, gbn, tp, gbo, "", fromMain); ok {
				blk = append(append(blk, fmt.Sprintf("var %s: %s = copy(%s)", gbo, tp, findPlace(tp).expr)), ex...)
				places = append(places, tpPlace{gbo, tp, false, psBuiltStruct, gbSrc.valID})
			}
		}
		stmtBlocks = append(stmtBlocks, blk)
	}
	if r.chance(3, 4) {
		findPlaceExpr := func(tp string) string { return findPlace(tp).expr }
		findTwoExpr := func(tp string) (string, string, bool) { a, b, d := findTwoPlaces(tp); return a.expr, b.expr, d }
		if callLines, outPls := g.tryCallEarlierGenFunc(inMod, tps, findPlaceExpr, findTwoExpr, visGS1); len(callLines) > 0 {
			stmtBlocks = append(stmtBlocks, callLines)
			places = append(places, outPls...)
		}
	}

	g.shuffleSafeBlocks(stmtBlocks)
	body := flattenBlocks(stmtBlocks)

	usedSrc := map[int]bool{}
	markOut := func(src int) {
		if src < psNestedCall {
			return
		}
		usedSrc[src] = true
		g.stats.nestedCallOut = g.stats.nestedCallOut || src == psNestedCall
		g.stats.builtStructOut = g.stats.builtStructOut || src == psBuiltStruct
		g.stats.unionPayloadOut = g.stats.unionPayloadOut || src == psUnionPayload
		g.stats.arrElemOut = g.stats.arrElemOut || src == psArrElem
	}
	for _, mp := range mutPlaces {
		if pl, ok := pickPreferred(mp.tp, mp.expr, 0, usedSrc); ok {
			body = append(body, fmt.Sprintf("%s = copy(%s)", mp.expr, pl.expr))
			markOut(pl.src)
			for i := range places {
				if places[i].expr == mp.expr {
					places[i].valID = pl.valID
				}
			}
		}
	}
	var retLine string
	if hasRet {
		pickRet := func(tp string) tpPlace { pl, _ := pickPreferred(tp, "", 0, usedSrc); markOut(pl.src); return pl }
		switch retTyp.kind {
		case mkTypeParam:
			retLine = fmt.Sprintf("return copy(%s)", pickRet(retTP).expr)
		case mkOption:
			retLine = fmt.Sprintf("return Some(copy(%s))", pickRet(retTP).expr)
		case mkArray:
			pl1 := pickRet(retTP)
			pl2, ok := pickPreferred(retTP, pl1.expr, pl1.valID, usedSrc)
			if ok {
				if pl1.valID != 0 && pl2.valID != 0 && pl1.valID != pl2.valID {
					g.stats.diffArrElems = true
				}
				markOut(pl2.src)
			} else {
				pl2 = pl1
			}
			retLine = fmt.Sprintf("return [copy(%s), copy(%s)]", pl1.expr, pl2.expr)
		case mkResult:
			if len(tps) == 2 && r.chance(1, 2) {
				retLine = fmt.Sprintf("return Err(copy(%s))", pickRet("B").expr)
			} else {
				retLine = fmt.Sprintf("return Ok(copy(%s))", pickRet(tps[0]).expr)
			}
		case mkGenStruct:
			retLine = "return " + g.buildGenStructExpr(retTyp.declIdx, retTyp.typeArgs, map[string]string{retTP: pickRet(retTP).expr}, fromMain)
		}
	}
	for _, pl := range places {
		if pl.src >= psNestedCall && !usedSrc[pl.src] && len(params) < 6 {
			mo := fmt.Sprintf("mo%d", len(params))
			params = append(params, mParam{mo, 2, mType{kind: mkTypeParam, tpName: pl.tp}})
			body = append(body, fmt.Sprintf("%s = copy(%s)", mo, pl.expr))
			markOut(pl.src)
		}
	}
	if hasRet {
		body = append(body, retLine)
	}
	g.genFuncs = append(g.genFuncs, mFuncDecl{fnName, inMod, tps, params, hasRet, retTyp, body})
}

func (g *modGen) shuffleSafeBlocks(blocks [][]string) {
	defs := func(blk []string) []string {
		var vs []string
		for _, l := range blk {
			tr := strings.TrimSpace(l)
			for _, kw := range []string{"let ", "var "} {
				if strings.HasPrefix(tr, kw) {
					if e := strings.IndexAny(tr[len(kw):], " :="); e > 0 {
						vs = append(vs, tr[len(kw):len(kw)+e])
					}
				}
			}
		}
		return vs
	}
	uses := func(blk, vs []string) bool {
		j := strings.Join(blk, "\n")
		for _, v := range vs {
			if strings.Contains(j, v) {
				return true
			}
		}
		return false
	}
	for pass := 0; pass < len(blocks)*2 && len(blocks) >= 2; pass++ {
		i := g.rng.intn(len(blocks) - 1)
		if !uses(blocks[i+1], defs(blocks[i])) && !uses(blocks[i], defs(blocks[i+1])) {
			blocks[i], blocks[i+1] = blocks[i+1], blocks[i]
		}
	}
}

func (g *modGen) buildGenStructExpr(si int, typeArgs []mType, tpExprs map[string]string, fromMain bool) string {
	s := g.genStructs[si]
	parts := make([]string, len(s.fields))
	for i, f := range s.fields {
		parts[i] = fmt.Sprintf("%s: %s", f.name, g.exprForGenType(f.typ.subst(s.typeParams, typeArgs), tpExprs, fromMain))
	}
	return fmt.Sprintf("%s{%s}", g.qual(s.inMod, fromMain, s.name), strings.Join(parts, ", "))
}

func (g *modGen) exprForGenType(t mType, tpExprs map[string]string, fromMain bool) string {
	switch t.kind {
	case mkTypeParam:
		return fmt.Sprintf("copy(%s)", tpExprs[t.tpName])
	case mkPrim, mkDistinct, mkStruct, mkUnion:
		return g.emitValue(t, fromMain)
	case mkArray:
		return fmt.Sprintf("filled(%s)", g.exprForGenType(*t.elem, tpExprs, fromMain))
	case mkOption:
		return fmt.Sprintf("Some(%s)", g.exprForGenType(*t.elem, tpExprs, fromMain))
	case mkResult:
		return fmt.Sprintf("Ok(%s)", g.exprForGenType(*t.elem, tpExprs, fromMain))
	case mkGenStruct:
		return g.buildGenStructExpr(t.declIdx, t.typeArgs, tpExprs, fromMain)
	case mkGenUnion:
		u := g.genUnions[t.declIdx]
		uName := g.qual(u.inMod, fromMain, u.name)
		for _, c := range u.cases {
			if c.hasPayload {
				return fmt.Sprintf("%s.%s(%s)", uName, c.name, g.exprForGenType(c.payload.subst(u.typeParams, t.typeArgs), tpExprs, fromMain))
			}
		}
		return uName + "." + u.cases[0].name
	}
	panic("unhandled mType in exprForGenType")
}

func (g *modGen) tryCallEarlierGenFunc(inMod bool, tps []string, findPlace func(string) string, findTwo func(string) (string, string, bool), visGS1 []int) ([]string, []tpPlace) {
	fromMain := !inMod
	var cands []int
	for i, fn := range g.genFuncs {
		if inMod && !fn.inMod {
			continue
		}
		ok := len(fn.typeParams) <= len(tps)+1
		for _, p := range fn.params {
			if p.kind > 2 {
				ok = false
			}
		}
		if ok {
			cands = append(cands, i)
		}
	}
	if len(cands) == 0 {
		return nil, nil
	}
	fn := g.genFuncs[cands[g.rng.intn(len(cands))]]
	fnName := g.qual(fn.inMod, fromMain, fn.name)

	var lines, args []string
	tpVar, tpTyp := map[string]string{}, map[string]mType{}
	fnTypeArgs := make([]mType, len(fn.typeParams))
	for ti, ftp := range fn.typeParams {
		srcTP := tps[(ti+1)%len(tps)]
		src, v := findPlace(srcTP), g.fresh("ca")
		switch mode := g.rng.intn(3); {
		case mode == 0:
			s0, s1, diff := findTwo(srcTP)
			if diff {
				g.stats.diffArrElems = true
			}
			lines = append(lines, fmt.Sprintf("var %s: [2]%s = [copy(%s), copy(%s)]", v, srcTP, s0, s1))
			tpTyp[ftp] = mType{kind: mkArray, arrLen: 2, elem: mPtr(mType{kind: mkTypeParam, tpName: srcTP})}
		case mode == 1 && len(visGS1) > 0:
			si := visGS1[g.rng.intn(len(visGS1))]
			bt := mType{kind: mkGenStruct, declIdx: si, typeArgs: []mType{{kind: mkTypeParam, tpName: srcTP}}}
			lines = append(lines, fmt.Sprintf("var %s: %s = %s", v, bt.name(g, fromMain), g.buildGenStructExpr(si, bt.typeArgs, map[string]string{srcTP: src}, fromMain)))
			tpTyp[ftp] = bt
		default:
			lines = append(lines, fmt.Sprintf("var %s: %s = copy(%s)", v, srcTP, src))
			tpTyp[ftp] = mType{kind: mkTypeParam, tpName: srcTP}
		}
		tpVar[ftp] = v
		fnTypeArgs[ti] = tpTyp[ftp]
	}
	var mutArgs []mVar
	for _, p := range fn.params {
		ftp, argV := p.typ.tpName, g.fresh("cg")
		lines = append(lines, fmt.Sprintf("var %s: %s = copy(%s)", argV, tpTyp[ftp].name(g, fromMain), tpVar[ftp]))
		args = append(args, []string{fmt.Sprintf("copy(%s)", argV), argV, "mut " + argV}[p.kind])
		if p.kind == 2 {
			mutArgs = append(mutArgs, mVar{argV, tpTyp[ftp]})
		}
	}
	var outPlaces []tpPlace
	addExtracted := func(t mType, expr string) {
		if t.kind == mkTypeParam {
			outPlaces = append(outPlaces, tpPlace{expr, t.tpName, false, psNestedCall, 0})
			return
		}
		for _, targetTP := range tps {
			ov := g.fresh("co")
			if ex, ok := g.extractToTP(t, expr, targetTP, ov, "", fromMain); ok {
				lines = append(lines, fmt.Sprintf("var %s: %s = copy(%s)", ov, targetTP, findPlace(targetTP)))
				lines = append(lines, ex...)
				outPlaces = append(outPlaces, tpPlace{ov, targetTP, false, psNestedCall, 0})
				return
			}
		}
	}
	if fn.hasRet {
		cr := g.fresh("cr")
		lines = append(lines, fmt.Sprintf("let %s = %s(%s)", cr, fnName, strings.Join(args, ", ")))
		addExtracted(fn.retTyp.subst(fn.typeParams, fnTypeArgs), cr)
	} else {
		lines = append(lines, fmt.Sprintf("%s(%s)", fnName, strings.Join(args, ", ")))
	}
	for _, ma := range mutArgs {
		addExtracted(ma.t, ma.v)
	}
	return lines, outPlaces
}

func (g *modGen) formatTypeDecl(isStruct bool, idx int, isGen, pub, fromMain bool) string {
	pref, tpStr := "", ""
	if pub {
		pref = "pub "
	}
	var b strings.Builder
	if isStruct {
		var s mStructDecl
		if isGen {
			s = g.genStructs[idx]
			tpStr = "[" + strings.Join(s.typeParams, ", ") + "]"
		} else {
			s = g.structs[idx]
		}
		fmt.Fprintf(&b, "%sstruct %s%s {\n", pref, s.name, tpStr)
		for _, f := range s.fields {
			fmt.Fprintf(&b, "    %s: %s\n", f.name, f.typ.name(g, fromMain))
		}
	} else {
		var u mUnionDecl
		if isGen {
			u = g.genUnions[idx]
			tpStr = "[" + strings.Join(u.typeParams, ", ") + "]"
		} else {
			u = g.unions[idx]
		}
		fmt.Fprintf(&b, "%sunion %s%s {\n", pref, u.name, tpStr)
		for _, c := range u.cases {
			if !c.hasPayload {
				fmt.Fprintf(&b, "    %s\n", c.name)
			} else {
				fmt.Fprintf(&b, "    %s(%s)\n", c.name, c.payload.name(g, fromMain))
			}
		}
	}
	return b.String() + "}"
}

func (g *modGen) formatFuncDecl(fn mFuncDecl, pub, fromMain bool) string {
	pref, ret := "", ""
	if pub {
		pref = "pub "
	}
	if fn.hasRet {
		ret = " -> " + fn.retTyp.name(g, fromMain)
	}
	modes := []string{"", "ref ", "mut ", "ref []", "ref ", "", ""}
	ps := make([]string, len(fn.params))
	for i, p := range fn.params {
		ps[i] = p.name + ": " + modes[p.kind] + p.typ.name(g, fromMain)
	}
	return fmt.Sprintf("%sfn %s[%s](%s)%s {\n    %s\n}",
		pref, fn.name, strings.Join(fn.typeParams, ", "), strings.Join(ps, ", "), ret, strings.Join(fn.body, "\n    "))
}

func (g *modGen) emitGenFuncCall(fn mFuncDecl, typeArgs []mType, fromMain bool) []string {
	fnName, parts := g.qual(fn.inMod, fromMain, fn.name), make([]string, len(typeArgs))
	for i, ta := range typeArgs {
		parts[i] = ta.name(g, true)
		if d := ta.depth(); d == 2 {
			g.stats.depth2Args++
		} else if d >= 3 {
			g.stats.depth3Args++
		}
	}
	g.stats.typeArgSigs = append(g.stats.typeArgSigs, fmt.Sprintf("%s[%s]", fn.name, strings.Join(parts, ",")))

	var lines, callArgs []string
	var muts []mVar
	for _, p := range fn.params {
		ct, vn := p.typ.subst(fn.typeParams, typeArgs), g.fresh("ga")
		kw, arg := "let", vn
		if p.kind == 3 {
			ct = mType{kind: mkArray, arrLen: 3, elem: mPtr(ct)}
		} else if p.kind == 2 {
			kw, arg = "var", "mut "+vn
			muts = append(muts, mVar{vn, ct})
		} else if p.kind != 1 && p.kind != 4 {
			arg = ct.place(g, vn)
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s = %s", kw, vn, ct.name(g, fromMain), g.emitValue(ct, fromMain)))
		callArgs = append(callArgs, arg)
	}
	if fn.hasRet {
		rv := g.fresh("gr")
		lines = append(lines, fmt.Sprintf("let %s = %s(%s)", rv, fnName, strings.Join(callArgs, ", ")),
			g.emitPrintCall(fn.retTyp.subst(fn.typeParams, typeArgs), rv, fromMain))
	} else {
		lines = append(lines, fmt.Sprintf("%s(%s)", fnName, strings.Join(callArgs, ", ")))
	}
	for _, mp := range muts {
		lines = append(lines, g.emitPrintCall(mp.t, mp.v, fromMain))
	}
	return lines
}

func flattenBlocks(blocks [][]string) []string {
	var out []string
	for _, blk := range blocks {
		out = append(out, blk...)
	}
	return out
}

func (g *modGen) shuffleBlocks(blocks [][]string) []string {
	for i := len(blocks) - 1; i > 0; i-- {
		j := g.rng.intn(i + 1)
		blocks[i], blocks[j] = blocks[j], blocks[i]
	}
	return flattenBlocks(blocks)
}

func (g *modGen) appendGenTypeDecls(decls []string, inMod bool) []string {
	for i, s := range g.genStructs {
		if s.inMod == inMod {
			decls = append(decls, g.formatTypeDecl(true, i, true, inMod, !inMod))
		}
	}
	for i, u := range g.genUnions {
		if u.inMod == inMod {
			decls = append(decls, g.formatTypeDecl(false, i, true, inMod, !inMod))
		}
	}
	return decls
}

func (g *modGen) emitModule() string {
	r := g.rng
	decls := g.appendGenTypeDecls([]string{
		fmt.Sprintf("pub let k_lim: i64 = %d\npub let c: i64 = %d\nlet priv_k: i64 = %d", g.kLim, 10+r.intn(40), 3+r.intn(15)),
		fmt.Sprintf("pub type ModKey = distinct %s", g.distincts[0].base.name),
		"type PrivId = distinct i32",
		"struct PrivBox {\n    x: i32\n    y: i64\n}",
		"union PrivState {\n    Off\n    On(i32)\n}",
		g.formatTypeDecl(true, 0, false, true, false),
		g.formatTypeDecl(false, 0, false, true, false),
	}, true)
	decls = append(decls,
		fmt.Sprintf("fn priv_op(n: i64) -> i64 {\n    let pb = PrivBox{x: i32(PrivId(i32(n + priv_k))), y: n + %d}\n    match PrivState.On(pb.x) {\n        PrivState.Off {\n            return pb.y\n        }\n        PrivState.On(v) {\n            return i64(v) + pb.y\n        }\n    }\n}", 2+r.intn(11)),
		fmt.Sprintf("pub fn b(n: i64) -> i64 {\n    return priv_op(n) + c + %d\n}", 1+r.intn(9)),
		"pub fn mod_div(x: i64, y: i64) -> i64 {\n    return x / y\n}",
		"pub fn slice_at[T](xs: ref []T, i: i64) -> T {\n    return copy(xs[i])\n}",
	)
	decls = append(decls, g.mapHelperDecls(true, "mod", "ModKey")...)
	for _, fn := range g.genFuncs {
		if fn.inMod {
			decls = append(decls, g.formatFuncDecl(fn, true, false))
		}
	}

	modPal := g.buildPalette(false, 1)
	var runBlocks [][]string
	for fi, fn := range g.genFuncs {
		if !fn.inMod {
			continue
		}
		args := make([]mType, len(fn.typeParams))
		for i := range args {
			args[i] = modPal[(fi+i)%2]
		}
		if fi == 0 {
			args[0] = modPal[2]
		}
		runBlocks = append(runBlocks, g.emitGenFuncCall(fn, args, false))
	}
	runLines := g.shuffleBlocks(runBlocks)
	decls = append(append(decls, g.showModD...), fmt.Sprintf("pub fn run_mod() {\n    %s\n}", strings.Join(runLines, "\n    ")))
	return strings.Join(decls, "\n\n") + "\n"
}

func (g *modGen) mapHelperDecls(pub bool, suf, kName string) []string {
	pref := ""
	if pub {
		pref = "pub "
	}
	return []string{
		fmt.Sprintf("%sfn map_get_%s[V](mp: ref Map[%s, V], k: %s, def: V) -> V {\n    match get(mp, k) {\n        Some(v) {\n            return copy(v)\n        }\n        None {\n            return copy(def)\n        }\n    }\n}", pref, suf, kName, kName),
		fmt.Sprintf("%sfn map_put_%s[V](mp: mut Map[%s, V], k: %s, v: V) -> Option[V] {\n    return put(mut mp, k, copy(v))\n}", pref, suf, kName, kName),
	}
}

func (g *modGen) ensureMainMapHelpers(ki mapKeyInfo) (string, string) {
	if ki.distinct && ki.mod {
		return g.modName + ".map_get_mod", g.modName + ".map_put_mod"
	}
	kName := ki.typ.name(g, true)
	if suf, ok := g.mapHelpers[kName]; ok {
		return "map_get_" + suf, "map_put_" + suf
	}
	suf := fmt.Sprintf("k%d", len(g.mapHelpers))
	g.mapHelpers[kName] = suf
	g.mapHelpD = append(g.mapHelpD, g.mapHelperDecls(false, suf, kName)...)
	if ki.typ.kind == mkHandle {
		g.mapHelpD = append(g.mapHelpD,
			"fn handle_idx(ks: ref []Handle[i32], k: Handle[i32]) -> i64 {\n    for i in 0..ks.len {\n        if ks[i] == k {\n            return i\n        }\n    }\n    return -1\n}",
		)
	}
	return "map_get_" + suf, "map_put_" + suf
}

func (g *modGen) randIntLit(p primInfo) string {
	v := g.rng.next()
	if !p.signed {
		if p.bits < 64 {
			v &= (uint64(1) << p.bits) - 1
		}
		return strconv.FormatUint(v, 10)
	}
	sh := 64 - p.bits
	return strconv.FormatInt((int64(v)<<sh)>>sh, 10)
}

func (g *modGen) buildRandomMap(mi int, forceSmallCap bool, palette []mType) builtMap {
	r := g.rng
	var ki mapKeyInfo
	// Rule 25.1: Map[K, V] allows integer, bool, Handle[T], and distinct integer/bool keys.
	switch keyRoll := r.intn(10); {
	case keyRoll < 4 && (mi == 0 || keyRoll < 3):
		p := intPrims[r.intn(len(intPrims))]
		ki = mapKeyInfo{mType{kind: mkPrim, prim: p}, p, false, false}
	case keyRoll < 6:
		di := r.intn(2)
		d := g.distincts[di]
		ki = mapKeyInfo{mType{kind: mkDistinct, declIdx: di}, d.base, true, d.inMod}
	case keyRoll < 8:
		ki = mapKeyInfo{mType{kind: mkHandle, elem: mPtr(mType{kind: mkPrim, prim: intPrims[2]})}, intPrims[2], false, false}
	default:
		ki = mapKeyInfo{mType{kind: mkPrim, prim: boolPrim}, boolPrim, false, false}
	}
	isBoolKey := ki.typ.kind == mkPrim && ki.base.name == "bool"
	isHandleKey := ki.typ.kind == mkHandle

	valPool := palette
	if mi > 0 {
		valPool = palette[:3]
	}
	valTyp := valPool[r.intn(len(valPool))]
	capN := 9 + r.intn(24)
	if forceSmallCap || r.chance(1, 2) {
		capN = 1 + r.intn(8)
	}
	if isBoolKey {
		if forceSmallCap {
			capN = 1
		} else {
			capN = 1 + r.intn(2)
		}
	}
	// Rule 25.4: capacity 0 maps on secondary maps (mi > 0).
	if mi > 0 && r.chance(1, 3) {
		capN = 0
	}

	var keys []string
	var keysDecl string
	var poolBytes int64
	kName := ki.typ.name(g, true)
	switch {
	case isBoolKey:
		keys = []string{"false", "true"}
		keysDecl = fmt.Sprintf("let m%d_keys: [2]bool = [false, true]", mi)
	case isHandleKey:
		nKeys := max(6, capN+2+r.intn(4))
		nReused := 2
		nLive := nKeys - nReused
		poolName := fmt.Sprintf("m%d_pool", mi)
		poolBytes = poolArenaStep(0, 4, int64(nLive))
		keys = make([]string, nKeys)
		for i := 0; i < nKeys; i++ {
			keys[i] = fmt.Sprintf("m%d_keys[%d]", mi, i)
		}
		// Rules 5.17, 10.10, 25.6: remove and re-insert some slots so two keys
		// share a pool and slot and differ only in generation.
		keysDecl = fmt.Sprintf(
			"var %s: Pool[i32] = alloc_pool(mut ar, %d)\nvar m%d_keys: [%d]Handle[i32] = zeroed()\nfor mk%d in 0..%d {\n    m%d_keys[mk%d] = insert(mut %s, i32(mk%d))\n}\nfor mr%d in 0..%d {\n    let m%d_rm = remove(mut %s, m%d_keys[mr%d])\n    m%d_keys[%d + mr%d] = insert(mut %s, i32(%d + mr%d))\n}",
			poolName, nLive, mi, nKeys,
			mi, nLive, mi, mi, poolName, mi,
			mi, nReused, mi, poolName, mi, mi, mi, nLive, mi, poolName, nLive, mi,
		)
	default:
		nKeys := max(6, capN+2+r.intn(4))
		raw := []string{ki.base.minLit, ki.base.maxLit, "0", "1"}
		if ki.base.signed {
			raw = append(raw, "-1")
		}
		seen := map[string]bool{}
		keys = make([]string, 0, nKeys)
		addKey := func(s string) {
			if !seen[s] {
				seen[s], keys = true, append(keys, s)
			}
		}
		for _, s := range raw {
			addKey(s)
		}
		for len(keys) < nKeys {
			addKey(g.randIntLit(ki.base))
		}
		if ki.distinct {
			for i, s := range keys {
				keys[i] = fmt.Sprintf("%s(%s)", kName, s)
			}
		}
		keysDecl = fmt.Sprintf("let m%d_keys: [%d]%s = [%s]", mi, len(keys), kName, strings.Join(keys, ", "))
	}
	nOps := min(150, max(20+r.intn(131), capN*3+15))
	if capN == 0 {
		nOps = 10 + r.intn(11)
	}

	// Model the map by rule 25 (row order + swap-remove); never trigger R0508 here.
	mm := &mapModel{cap: capN, pos: map[int]int{}}
	opStrs, argStrs := make([]string, nOps), make([]string, nOps)
	opTable := []int{0, 0, 0, 0, 0, 1, 1, 1, 2, 2, 2, 2, 3, 4, 5, 6, 7}
	cap0Ops := []int{1, 1, 2, 4, 5, 6, 6}
	for step := 0; step < nOps; step++ {
		var op, arg int
		if capN == 0 {
			op = cap0Ops[r.intn(len(cap0Ops))]
		} else {
			op = opTable[r.intn(len(opTable))]
			if len(mm.rows) == 0 {
				op = []int{0, 0, 0, 1, 7}[r.intn(5)]
			} else if capN > 8 && !mm.hitFull && step < nOps*2/3 && (op == 2 || op == 4) {
				op = 0
			}
		}
		switch op {
		case 0, 7:
			arg = r.intn(len(keys))
			if len(mm.rows) >= mm.cap {
				arg = mm.rows[r.intn(len(mm.rows))]
			}
			if _, ok := mm.pos[arg]; !ok {
				mm.pos[arg], mm.rows = len(mm.rows), append(mm.rows, arg)
				mm.hitFull = mm.hitFull || len(mm.rows) == mm.cap
			}
		case 1, 6:
			arg = r.intn(len(keys))
		case 2:
			arg = r.intn(len(keys))
			if len(mm.rows) >= 2 && r.chance(2, 3) {
				arg = mm.rows[r.intn(len(mm.rows)-1)]
			} else if len(mm.rows) > 0 && r.chance(1, 2) {
				arg = mm.rows[r.intn(len(mm.rows))]
			}
			if row, ok := mm.pos[arg]; ok {
				last := len(mm.rows) - 1
				if row < last {
					mm.movedRow, mm.rows[row], mm.pos[mm.rows[last]] = true, mm.rows[last], row
				}
				mm.rows = mm.rows[:last]
				delete(mm.pos, arg)
				mm.roomAgain = mm.roomAgain || (mm.hitFull && len(mm.rows) < mm.cap)
			}
		case 3:
			arg, mm.wroteRow = r.intn(len(mm.rows)), true
		case 4:
			mm.rows, mm.pos, mm.roomAgain = mm.rows[:0], map[int]int{}, mm.roomAgain || mm.hitFull
		}
		opStrs[step], argStrs[step] = strconv.Itoa(op), strconv.Itoa(arg)
	}
	g.stats.mapMovesRow = g.stats.mapMovesRow || mm.movedRow
	g.stats.mapFullToRoom = g.stats.mapFullToRoom || mm.roomAgain
	g.stats.largeMapFull = g.stats.largeMapFull || (capN > 8 && mm.hitFull)
	g.stats.mapRowWrite = g.stats.mapRowWrite || mm.wroteRow

	opsName, argName := fmt.Sprintf("m%d_ops", mi), fmt.Sprintf("m%d_arg", mi)
	constDecls := []string{
		fmt.Sprintf("let %s: [%d]u8 = [%s]", opsName, nOps, strings.Join(opStrs, ", ")),
		fmt.Sprintf("let %s: [%d]i64 = [%s]", argName, nOps, strings.Join(argStrs, ", ")),
	}
	const valPoolN = 4
	vLits := make([]string, valPoolN)
	for i := range vLits {
		vLits[i] = g.emitValue(valTyp, true)
	}
	mpName, vName := fmt.Sprintf("mp%d", mi), valTyp.name(g, true)
	getFn, putFn := g.ensureMainMapHelpers(ki)
	optValT := mType{kind: mkOption, elem: mPtr(valTyp)}
	keyPrint := func(expr string) string {
		if ki.distinct {
			return fmt.Sprintf("print(%s(%s))", ki.base.name, expr)
		}
		if isHandleKey {
			return fmt.Sprintf("print(handle_idx(m%d_keys, %s))", mi, expr)
		}
		return fmt.Sprintf("print(%s)", expr)
	}
	valAt := func(idx string) string { return valTyp.place(g, fmt.Sprintf("m%d_vals[%s]", mi, idx)) }

	loopBody := keysDecl + "\n" + fmt.Sprintf(
		"let m%d_vals: [%d]%s = [%s]\nvar %s: Map[%s, %s] = alloc_map(mut ar, %d)\n"+
			"for st%d in 0..%d {\n    let op = %s[st%d]\n    let ak = %s[st%d]\n"+
			"    if op == 0 {\n        %s\n    } else if op == 1 {\n        %s\n    } else if op == 2 {\n        %s\n"+
			"    } else if op == 3 {\n        %s.values[ak] = %s\n    } else if op == 4 {\n        clear(mut %s)\n        print(%s.keys.len)\n"+
			"    } else if op == 5 {\n        for ri in 0..%s.keys.len {\n            %s\n        }\n"+
			"    } else if op == 6 {\n        let gv = %s(%s, m%d_keys[ak], %s)\n        %s\n    } else {\n        %s\n    }\n}\n"+
			"print(%s.keys.len)\nfor ef%d in 0..%s.keys.len {\n    %s\n    %s\n}",
		mi, valPoolN, vName, strings.Join(vLits, ", "),
		mpName, kName, vName, capN,
		mi, nOps, opsName, mi, argName, mi,
		g.emitPrintCall(optValT, fmt.Sprintf("put(mut %s, m%d_keys[ak], %s)", mpName, mi, valAt(fmt.Sprintf("st%d %% %d", mi, valPoolN))), true),
		g.emitPrintCall(optValT, fmt.Sprintf("get(%s, m%d_keys[ak])", mpName, mi), true),
		g.emitPrintCall(optValT, fmt.Sprintf("remove(mut %s, m%d_keys[ak])", mpName, mi), true),
		mpName, valAt(fmt.Sprintf("(st%d + 1) %% %d", mi, valPoolN)),
		mpName, mpName, mpName, keyPrint(fmt.Sprintf("%s.keys[ri]", mpName)),
		getFn, mpName, mi, valAt("0"), g.emitPrintCall(valTyp, "gv", true),
		g.emitPrintCall(optValT, fmt.Sprintf("%s(mut %s, m%d_keys[ak], %s)", putFn, mpName, mi, valAt(fmt.Sprintf("st%d %% %d", mi, valPoolN))), true),
		mpName, mi, mpName, keyPrint(fmt.Sprintf("%s.keys[ef%d]", mpName, mi)),
		g.emitPrintCall(valTyp, fmt.Sprintf("%s.values[ef%d]", mpName, mi), true),
	)
	ks, ka := ki.typ.layout(g)
	vs, va := valTyp.layout(g)
	if capN == 0 {
		// Rule 25.4: capacity 0 takes no entry bytes; this arena has the exact rounded size.
		cap0Bytes := mapArenaStep(1, 0, ks, ka, vs, va)
		loopBody += fmt.Sprintf(
			"\narena m%d_cap0_ar(%d) {\n    let m%d_pad: []u8 = alloc_zeroed(mut m%d_cap0_ar, 1)\n    var m%d_z: Map[%s, %s] = alloc_map(mut m%d_cap0_ar, 0)\n    print(m%d_pad.len)\n    print(m%d_z.keys.len)\n}",
			mi, cap0Bytes, mi, mi, mi, kName, vName, mi, mi, mi,
		)
	}
	stmts := strings.Split(loopBody, "\n")
	return builtMap{constDecls, stmts, keys, mapArenaStep(0, int64(capN), ks, ka, vs, va), poolBytes, mpName, ki, valTyp, mm}
}

func (g *modGen) emitMain() string {
	r, mn := g.rng, g.modName
	palette := g.buildPalette(true, 3)

	topLets := []string{fmt.Sprintf("let %s_c: i64 = %d", mn, 50+r.intn(40)), fmt.Sprintf("let priv_k: i64 = %d", 20+r.intn(15))}
	maps := make([]builtMap, 1+r.intn(3))
	var arenaNeed int64
	for mi := range maps {
		maps[mi] = g.buildRandomMap(mi, mi == 0 && g.stopKind == 1, palette)
		topLets = append(topLets, maps[mi].constDecls...)
		arenaNeed = alignUp(arenaNeed, 8) + maps[mi].poolBytes + maps[mi].arenaBytes
	}

	decls := g.appendGenTypeDecls([]string{
		"import " + mn, strings.Join(topLets, "\n"),
		fmt.Sprintf("type MainKey = distinct %s", g.distincts[1].base.name),
		"type PrivId = distinct i64",
		"struct PrivBox {\n    x: i64\n    y: u8\n}",
		"union PrivState {\n    Off\n    On(u16)\n}",
		g.formatTypeDecl(true, 1, false, false, true),
		g.formatTypeDecl(false, 1, false, false, true),
	}, false)
	decls = append(decls,
		fmt.Sprintf("fn priv_op(n: i64) -> i64 {\n    let pb = PrivBox{x: i64(PrivId(n + priv_k)), y: u8((n + %d) & 127)}\n    match PrivState.On(u16(pb.y)) {\n        PrivState.Off {\n            return pb.x\n        }\n        PrivState.On(v) {\n            return pb.x + i64(v)\n        }\n    }\n}", 10+r.intn(15)),
		fmt.Sprintf("fn %s_b(n: i64) -> i64 {\n    return priv_op(n) + %s_c + %d\n}", mn, mn, 30+r.intn(20)),
	)
	for _, fn := range g.genFuncs {
		if !fn.inMod {
			decls = append(decls, g.formatFuncDecl(fn, false, true))
		}
	}

	n0 := 2 + r.intn(7)
	blocks := [][]string{{
		fmt.Sprintf("print(%s.b(%d))", mn, n0), fmt.Sprintf("print(%s_b(%d))", mn, n0),
		fmt.Sprintf("print(%s.c)", mn), fmt.Sprintf("print(%s_c)", mn), fmt.Sprintf("print(priv_op(%d))", n0+1),
		fmt.Sprintf("let lim_arr: [%s.k_lim]i32 = filled(%d)", mn, 5+r.intn(9)),
		"print(lim_arr.len)", "print(lim_arr[0])", fmt.Sprintf("%s.run_mod()", mn),
	}}
	for fi, fn := range g.genFuncs {
		for ci := 0; ci < 2; ci++ {
			args := make([]mType, len(fn.typeParams))
			for ti := range args {
				args[ti] = palette[(fi+ci+ti)%2]
			}
			if ci == 0 && fi < 3 {
				args[0] = palette[[]int{3, 4, 2}[fi]]
			}
			blocks = append(blocks, g.emitGenFuncCall(fn, args, true))
		}
	}

	gs0T := mType{kind: mkGenStruct, declIdx: 0, typeArgs: []mType{palette[0]}}
	gs0Name := gs0T.name(g, true)
	gs0Size, gs0Align := gs0T.layout(g)
	arenaNeed = alignUp(arenaNeed, gs0Align) + 3*gs0Size
	poolT := gs0T
	if r.chance(1, 2) {
		poolT = mType{kind: mkGenUnion, declIdx: 0, typeArgs: []mType{palette[0]}}
	}
	pSize, _ := poolT.layout(g)
	arenaNeed = poolArenaStep(arenaNeed, pSize, 4)

	soaInit := fmt.Sprintf("var g_soa: soa [3]%s = zeroed()", gs0Name)
	if r.chance(1, 2) {
		arenaNeed = alignUp(arenaNeed, gs0Align) + 3*gs0Size + 64
		soaInit = fmt.Sprintf("var g_soa: soa []%s = alloc_filled(mut ar, 3, %s)", gs0Name, g.emitValue(gs0T, true))
	}
	blocks = append(blocks, []string{
		fmt.Sprintf("let g_arr: [2]%s = [%s, %s]", gs0Name, g.emitValue(gs0T, true), g.emitValue(gs0T, true)),
		fmt.Sprintf("let ga_el = %s.slice_at(g_arr, 1)", mn), g.emitPrintCall(gs0T, "ga_el", true),
		fmt.Sprintf("var g_sl: []%s = alloc_filled(mut ar, 3, %s)", gs0Name, g.emitValue(gs0T, true)),
		fmt.Sprintf("g_sl[1] = %s", g.emitValue(gs0T, true)),
		fmt.Sprintf("let gs_el = %s.slice_at(g_sl, 1)", mn), g.emitPrintCall(gs0T, "gs_el", true),
		fmt.Sprintf("var g_pool: Pool[%s] = alloc_pool(mut ar, 4)", poolT.name(g, true)),
		fmt.Sprintf("let ph1 = insert(mut g_pool, %s)", g.emitValue(poolT, true)),
		fmt.Sprintf("let ph2 = insert(mut g_pool, %s)", g.emitValue(poolT, true)),
		g.emitPrintCall(mType{kind: mkOption, elem: mPtr(poolT)}, "remove(mut g_pool, ph1)", true),
		"for pi in 0..g_pool.rows.len {", "    " + g.emitPrintCall(poolT, "g_pool.rows[pi]", true), "}",
		"print(handle_at(g_pool, 0) == ph2)",
		soaInit, fmt.Sprintf("g_soa[1] = %s", g.emitValue(gs0T, true)),
		"for si in 0..g_soa.len {", fmt.Sprintf("    let se = %s", gs0T.place(g, "g_soa[si]")), "    " + g.emitPrintCall(gs0T, "se", true), "}",
	})
	for mi := range maps {
		blocks = append(blocks, maps[mi].stmts)
	}
	m0 := maps[0]
	exK, exV := m0.ki.typ.name(g, true), m0.valTyp.name(g, true)
	optV0 := mType{kind: mkOption, elem: mPtr(m0.valTyp)}
	exactBlk := []string{}
	exactKeyExpr := m0.keys[0]
	if m0.ki.typ.kind == mkHandle {
		arenaNeed = poolArenaStep(arenaNeed, 4, 1)
		exactBlk = append(exactBlk,
			"var em_pool: Pool[i32] = alloc_pool(mut ar, 1)",
			"let em_k = insert(mut em_pool, 0)",
		)
		exactKeyExpr = "em_k"
	}
	exactBlk = append(exactBlk,
		fmt.Sprintf("arena exact_ar(%d) {", m0.arenaBytes),
		fmt.Sprintf("    var em: Map[%s, %s] = alloc_map(mut exact_ar, %d)", exK, exV, m0.model.cap),
		"    "+g.emitPrintCall(optV0, fmt.Sprintf("put(mut em, %s, %s)", exactKeyExpr, g.emitValue(m0.valTyp, true)), true),
		"    print(em.keys.len)",
		"}",
	)
	blocks = append(blocks, exactBlk)
	if g.samePairMain >= 0 {
		kind := mkGenStruct
		if g.samePairIsUnion {
			kind = mkGenUnion
		}
		var lsBlk []string
		for _, lc := range []struct {
			n   string
			idx int
		}{{"ls_mod", 0}, {"ls_main", g.samePairMain}} {
			lt := mType{kind: kind, declIdx: lc.idx, typeArgs: []mType{palette[0]}}
			sz, al := lt.layout(g)
			arenaNeed = alignUp(arenaNeed, al) + 2*sz
			lsBlk = append(lsBlk,
				fmt.Sprintf("var %s: List[%s] = alloc_list(mut ar, 2)", lc.n, lt.name(g, true)),
				fmt.Sprintf("append(mut %s, %s)", lc.n, g.emitValue(lt, true)),
				fmt.Sprintf("append(mut %s, %s)", lc.n, g.emitValue(lt, true)),
				fmt.Sprintf("print(%s.len)", lc.n), g.emitPrintCall(lt, lc.n+"[1]", true),
			)
		}
		blocks, g.stats.sameNameLists = append(blocks, lsBlk), true
	}
	var stopStmts []string
	stopCodes := []string{"", "R0508", "R0508", "R0201", "R0201", "R0503", "R0102"}
	stopFiles := []string{"", "main.chi", mn + ".chi", "main.chi", mn + ".chi", "main.chi", mn + ".chi"}
	g.stats.stopWantCode, g.stats.stopWantFile = stopCodes[g.stopKind], stopFiles[g.stopKind]
	switch g.stopKind {
	case 1:
		var absent []int
		for ki := range m0.keys {
			if _, ok := m0.model.pos[ki]; !ok {
				absent = append(absent, ki)
			}
		}
		for i := 0; i <= m0.model.cap-len(m0.model.rows); i++ {
			stopStmts = append(stopStmts, g.emitPrintCall(optV0, fmt.Sprintf("put(mut %s, m0_keys[%d], %s)", m0.name, absent[i], m0.valTyp.place(g, "m0_vals[0]")), true))
		}
	case 2:
		arenaNeed = alignUp(arenaNeed, 8) + 128
		optI32 := mType{kind: mkOption, elem: mPtr(mType{kind: mkPrim, prim: intPrims[2]})}
		mk1, mk2 := fmt.Sprintf("%s.ModKey(%s)", mn, g.distincts[0].base.minLit), fmt.Sprintf("%s.ModKey(%s)", mn, g.distincts[0].base.maxLit)
		stopStmts = []string{fmt.Sprintf("var mp_stop: Map[%s.ModKey, i32] = alloc_map(mut ar, 1)", mn),
			g.emitPrintCall(optI32, fmt.Sprintf("%s.map_put_mod(mut mp_stop, %s, 1)", mn, mk1), true),
			g.emitPrintCall(optI32, fmt.Sprintf("%s.map_put_mod(mut mp_stop, %s, 2)", mn, mk2), true)}
	case 3:
		kp := fmt.Sprintf("print(%s.keys[oob_i])", m0.name)
		if m0.ki.distinct {
			kp = fmt.Sprintf("print(%s(%s.keys[oob_i]))", m0.ki.base.name, m0.name)
		} else if m0.ki.typ.kind == mkHandle {
			kp = fmt.Sprintf("print(handle_idx(m0_keys, %s.keys[oob_i]))", m0.name)
		}
		stopStmts = []string{fmt.Sprintf("let oob_i = %s.keys.len", m0.name), kp}
	case 4:
		stopStmts = []string{fmt.Sprintf("let bad_el = %s.slice_at(g_arr, g_arr.len)", mn), g.emitPrintCall(gs0T, "bad_el", true)}
	case 5:
		switch (g.index / 19) % 3 {
		case 0:
			g.stats.stopWantCode = "R0501"
			stopStmts = []string{"var bad_mp: Map[i32, i32] = alloc_map(mut ar, -1)", "print(bad_mp.keys.len)"}
		case 1:
			stopStmts = []string{"arena tiny(16) {", "    var bad_mp: Map[i64, i64] = alloc_map(mut tiny, 8)", "    print(bad_mp.keys.len)", "}"}
		default:
			stopStmts = []string{fmt.Sprintf("arena exact_bad(%d) {", m0.arenaBytes-1),
				fmt.Sprintf("    var bad_mp: Map[%s, %s] = alloc_map(mut exact_bad, %d)", exK, exV, m0.model.cap), "    print(bad_mp.keys.len)", "}"}
		}
	case 6:
		stopStmts = []string{fmt.Sprintf("print(%s.mod_div(10, 0))", mn)}
	}

	bodyLines := append(g.shuffleBlocks(blocks), stopStmts...)
	mainFn := fmt.Sprintf("fn main() {\n    arena ar(%d) {\n        %s\n    }\n}", alignUp(arenaNeed+4096, 64), strings.Join(bodyLines, "\n        "))
	return strings.Join(append(append(append(decls, g.mapHelpD...), g.showMainD...), mainFn), "\n\n") + "\n"
}

func TestRandomModulesDeterminism(t *testing.T) {
	t.Parallel()
	for i := 0; i < 16; i++ {
		p1, p2 := generateRandomModuleProgram(7, i), generateRandomModuleProgram(7, i)
		if p1.modName != p2.modName || p1.modSrc != p2.modSrc || p1.mainSrc != p2.mainSrc {
			t.Fatalf("non-deterministic module program for seed=7 index=%d", i)
		}
	}
	p0, p1, p2 := generateRandomModuleProgram(1, 0), generateRandomModuleProgram(1, 1), generateRandomModuleProgram(2, 0)
	if (p0.mainSrc == p1.mainSrc && p0.modSrc == p1.modSrc) || (p0.mainSrc == p2.mainSrc && p0.modSrc == p2.modSrc) {
		t.Fatal("expected distinct module programs for different indices/seeds")
	}
}

func TestRandomModulesGeneratorProperties(t *testing.T) {
	const sampleN = 100
	reMatch := func(pat string) func(modProgram) bool {
		re := regexp.MustCompile(pat)
		return func(p modProgram) bool { return re.MatchString(p.mainSrc) }
	}
	reGenArr, reGenSlice, reGenPool := regexp.MustCompile(`\[[0-9]+\][a-z_]+\.Box[0-9]+\[`), regexp.MustCompile(`\[\][a-z_]+\.Box[0-9]+\[`), regexp.MustCompile(`Pool\[([a-z_]+\.)?(Box|Choice|LBox|LChoice)[0-9]+\[`)
	checks := []struct {
		name  string
		min   int
		match func(modProgram) bool
	}{
		{"mod_generic_called_from_both_files", sampleN, func(p modProgram) bool {
			return strings.Contains(p.modSrc, "gf_0(") && strings.Contains(p.mainSrc, p.modName+".gf_0(")
		}},
		{"generic_in_array_slice_pool", sampleN, func(p modProgram) bool {
			return reGenArr.MatchString(p.mainSrc) && reGenSlice.MatchString(p.mainSrc) && reGenPool.MatchString(p.mainSrc)
		}},
		{"generic_soa_array", 15, reMatch(`soa \[3\][a-z_]+\.Box[0-9]+\[`)},
		{"generic_soa_slice", 15, reMatch(`soa \[\][a-z_]+\.Box[0-9]+\[`)},
		{"nested_call_flows_out", 60, func(p modProgram) bool { return p.stats.nestedCallOut }},
		{"built_struct_flows_out", 60, func(p modProgram) bool { return p.stats.builtStructOut }},
		{"union_payload_flows_out", 60, func(p modProgram) bool { return p.stats.unionPayloadOut }},
		{"local_array_elem_flows_out", 60, func(p modProgram) bool { return p.stats.arrElemOut }},
		{"diff_array_elems", 60, func(p modProgram) bool { return p.stats.diffArrElems }},
		{"same_name_generic_decl", 50, func(p modProgram) bool { return p.stats.sameNameGen }},
		{"c_collision_generic_fn", 25, func(p modProgram) bool { return p.stats.cCollisionGen }},
		{"same_name_lists", 30, func(p modProgram) bool { return p.stats.sameNameLists }},
		{"map_int_key", 50, reMatch(`Map\[(i8|i16|i32|i64|u8|u16|u32|u64), `)},
		{"map_distinct_key", 30, reMatch(`Map\[([a-z_]+\.ModKey|MainKey), `)},
		// Rules 25.1, 25.4: bool keys, handle keys, and capacity-0 maps.
		{"map_bool_key", 25, reMatch(`Map\[bool, `)},
		{"map_handle_key", 25, reMatch(`Map\[Handle\[i32\], `)},
		{"map_cap_zero", 20, reMatch(`alloc_map\(mut [a-z0-9_]+, 0\)`)},
		{"map_row_write", 80, func(p modProgram) bool { return p.stats.mapRowWrite }},
		{"map_remove_moves_row", 60, func(p modProgram) bool { return p.stats.mapMovesRow }},
		{"map_full_and_room_again", 30, func(p modProgram) bool { return p.stats.mapFullToRoom }},
		{"large_map_hit_full", 15, func(p modProgram) bool { return p.stats.largeMapFull }},
		{"type_args_depth_2", sampleN, func(p modProgram) bool { return p.stats.depth2Args > 0 }},
		{"type_args_depth_3", sampleN, func(p modProgram) bool { return p.stats.depth3Args > 0 }},
	}

	// Default run (indices 0, 4, 8, 12, 16) must have >= 2 stops including a map stop.
	var defStops, defMapStops int
	for _, idx := range []int{0, 4, 8, 12, 16} {
		if sk := stopKindForIndex(idx); sk != 0 {
			defStops++
			if sk == 1 || sk == 2 || sk == 3 || sk == 5 {
				defMapStops++
			}
		}
	}
	if defStops < 2 || defMapStops < 1 {
		t.Errorf("default run stops=%d mapStops=%d (want >=2, >=1)", defStops, defMapStops)
	}

	counts, progs, typeArgSets := make([]int, len(checks)), make([]modProgram, sampleN), map[string]bool{}
	var maxLines, totLines int
	var first50Kinds [7]int
	var first50K5R0501, first50K5Tiny, first50K5ExactBad int
	for i := 0; i < sampleN; i++ {
		idx := i * 4
		progs[i] = generateRandomModuleProgram(1, idx)
		typeArgSets[strings.Join(progs[i].stats.typeArgSigs, ";")] = true
		nLines := strings.Count(progs[i].mainSrc, "\n") + strings.Count(progs[i].modSrc, "\n")
		totLines += nLines
		maxLines = max(maxLines, nLines)
		for j, c := range checks {
			if c.match(progs[i]) {
				counts[j]++
			}
		}
		if i < 50 {
			p := progs[i]
			first50Kinds[p.stats.stopKind]++
			if strings.Contains(p.mainSrc, "alloc_map(mut ar, -1)") {
				first50K5R0501++
			}
			if strings.Contains(p.mainSrc, "arena tiny(16)") {
				first50K5Tiny++
			}
			if strings.Contains(p.mainSrc, "arena exact_bad(") {
				first50K5ExactBad++
			}
		}
	}
	for k := 1; k <= 6; k++ {
		if first50Kinds[k] == 0 {
			t.Errorf("stop kind %d never generated in first 50 programs (indices 0..196)", k)
		}
	}
	if first50K5R0501 < 1 || first50K5Tiny < 1 || first50K5ExactBad < 2 {
		t.Errorf("stop kind 5 in first 50 programs: R0501=%d tiny=%d exact_bad=%d (want >=1, >=1, >=2)",
			first50K5R0501, first50K5Tiny, first50K5ExactBad)
	}
	var summary []string
	for j, c := range checks {
		summary = append(summary, fmt.Sprintf("%s=%d", c.name, counts[j]))
		if counts[j] < c.min {
			t.Errorf("feature %s appeared %d/%d times (want >= %d)", c.name, counts[j], sampleN, c.min)
		}
	}
	if len(typeArgSets) < 90 {
		t.Errorf("distinct type-argument sets over %d programs = %d (want >= 90)", sampleN, len(typeArgSets))
	}
	t.Logf("module generator over %d programs: distinctTypeArgSets=%d, avgLines=%.1f, maxLines=%d, first50K5=(R0501=%d,tiny=%d,exact_bad=%d), %s",
		sampleN, len(typeArgSets), float64(totLines)/float64(sampleN), maxLines,
		first50K5R0501, first50K5Tiny, first50K5ExactBad, strings.Join(summary, ", "))
	if testing.Short() {
		return
	}
	requireImplDir(t, "compiler", "../compiler/cmd/chidoli")
	requireImplDir(t, "interpreter", "../interp/cmd/interp")
	compBin, interpBin := buildImpl(t, "../compiler/cmd/chidoli", "chidoli"), buildImpl(t, "../interp/cmd/interp", "interp")
	compRunner, interpRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout}, testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}

	var kindHits [7]atomic.Int64
	var k5R0501, k5Tiny, k5ExactBad atomic.Int64
	t.Run("check_fmt_and_stops", func(t *testing.T) {
		for i := 0; i < sampleN; i++ {
			i, idx := i, i*4
			t.Run(strconv.Itoa(idx), func(t *testing.T) {
				t.Parallel()
				p, dir := progs[i], t.TempDir()
				for fn, src := range map[string]string{"main.chi": p.mainSrc, p.modFile: p.modSrc} {
					if err := os.WriteFile(filepath.Join(dir, fn), []byte(src), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if cr := compRunner.execCmd(dir, compBin, "check", "main.chi"); compRunner.checkExecOK(cr, 0, "check", nil) != nil || cr.stderr != "" {
					t.Fatalf("compiler check failed seed=1 index=%d: stderr=%q", idx, cr.stderr)
				}
				for _, fn := range []string{"main.chi", p.modFile} {
					if err := checkCleanSuccess(compRunner, compRunner.execCmd(dir, compBin, "fmt", "--check", fn), "fmt --check "+fn); err != nil {
						t.Fatalf("non-canonical layout (%s, seed=1 index=%d): %v", fn, idx, err)
					}
				}
				res := interpRunner.execCmd(dir, interpBin, "main.chi", "--virtual-clock")
				code, err := validateRandomRunFiles("interp", res, "main.chi", p.modFile)
				if err != nil {
					t.Fatalf("seed=1 index=%d: %v", idx, err)
				}
				if code != p.stats.stopWantCode {
					t.Fatalf("seed=1 index=%d: stop kind %d got code=%q (%q), want %q", idx, p.stats.stopKind, code, firstLine(res.stderr), p.stats.stopWantCode)
				}
				if p.stats.stopKind != 0 {
					if line := firstLine(res.stderr); !strings.Contains(line, " "+p.stats.stopWantFile+":") {
						t.Fatalf("seed=1 index=%d: stop kind %d got %q, want file %q", idx, p.stats.stopKind, line, p.stats.stopWantFile)
					}
					kindHits[p.stats.stopKind].Add(1)
					if p.stats.stopKind == 5 {
						if code == "R0501" {
							k5R0501.Add(1)
						} else if code == "R0503" {
							if strings.Contains(p.mainSrc, "arena tiny(16)") {
								k5Tiny.Add(1)
							} else if strings.Contains(p.mainSrc, "arena exact_bad(") {
								k5ExactBad.Add(1)
							}
						}
					}
				}
			})
		}
	})
	var kSummary []string
	for k := 1; k <= 6; k++ {
		n := kindHits[k].Load()
		kSummary = append(kSummary, fmt.Sprintf("k%d=%d", k, n))
		if n == 0 {
			t.Errorf("stop kind %d never reached in %d programs", k, sampleN)
		}
	}
	if k5R0501.Load() == 0 || k5Tiny.Load() == 0 || k5ExactBad.Load() == 0 {
		t.Errorf("stop kind 5 missing subcase: R0501=%d tiny=%d exact_bad=%d", k5R0501.Load(), k5Tiny.Load(), k5ExactBad.Load())
	}
	t.Logf("module generator stops over %d programs: %s (k5: R0501=%d tiny=%d exact_bad=%d)",
		sampleN, strings.Join(kSummary, " "), k5R0501.Load(), k5Tiny.Load(), k5ExactBad.Load())
}
