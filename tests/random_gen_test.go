package tests

import (
	"fmt"
	"slices"
	"strings"
)

type splitMix64 struct{ state uint64 }

func newRNG(seed uint64, index int) *splitMix64 {
	s := seed*0x9e3779b97f4a7c15 ^ uint64(index+1)*0xbf58476d1ce4e5b9
	if s == 0 {
		s = 0x94d049bb133111eb
	}
	r := &splitMix64{state: s}
	r.next()
	return r
}

func (r *splitMix64) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *splitMix64) intn(n int) int         { return int(r.next() % uint64(n)) }
func (r *splitMix64) chance(num, d int) bool { return r.intn(d) < num }

type primInfo struct {
	name            string
	bits            int
	signed, isFloat bool
	minLit, maxLit  string
	safe, edge      []string
}

var (
	intPrims = []primInfo{
		{"i8", 8, true, false, "-128", "127", []string{"0", "1", "-1", "2", "-3", "7"}, []string{"-128", "127", "0", "1", "-1"}},
		{"i16", 16, true, false, "-32768", "32767", []string{"0", "1", "-1", "2", "-7", "13"}, []string{"-32768", "32767", "0", "1", "-1"}},
		{"i32", 32, true, false, "-2147483648", "2147483647", []string{"0", "1", "-1", "2", "-9", "42"}, []string{"-2147483648", "2147483647", "0", "1", "-1"}},
		{"i64", 64, true, false, "-9223372036854775808", "9223372036854775807", []string{"0", "1", "-1", "2", "-11", "100"}, []string{"-9223372036854775808", "9223372036854775807", "0", "1", "-1"}},
		{"u8", 8, false, false, "0", "255", []string{"0", "1", "2", "3", "5", "7"}, []string{"0", "1", "255", "128"}},
		{"u16", 16, false, false, "0", "65535", []string{"0", "1", "2", "4", "9", "15"}, []string{"0", "1", "65535", "32768"}},
		{"u32", 32, false, false, "0", "4294967295", []string{"0", "1", "2", "5", "11", "31"}, []string{"0", "1", "4294967295", "2147483648"}},
		{"u64", 64, false, false, "0", "18446744073709551615", []string{"0", "1", "2", "7", "17", "63"}, []string{"0", "1", "18446744073709551615", "9223372036854775808"}},
	}
	floatPrims = []primInfo{
		{"f32", 32, true, true, "-3.4e38", "3.4e38",
			[]string{"0.0", "-0.0", "1.0", "-1.0", "0.5", "-2.5", "1.0e-40"},
			[]string{"0.0", "-0.0", "1.0", "-1.0", "3.4e38", "-3.4e38", "1.0e-40", "(0.0 / 0.0)", "(1.0 / 0.0)", "(-1.0 / 0.0)"}},
		{"f64", 64, true, true, "-1.7e308", "1.7e308",
			[]string{"0.0", "-0.0", "1.0", "-1.0", "0.25", "-3.5", "1.0e-310"},
			[]string{"0.0", "-0.0", "1.0", "-1.0", "1.7e308", "-1.7e308", "1.0e-310", "(0.0 / 0.0)", "(1.0 / 0.0)", "(-1.0 / 0.0)"}},
	}
	boolPrim = primInfo{name: "bool", bits: 1, safe: []string{"true", "false"}, edge: []string{"true", "false"}}
	cmpOps   = []string{"==", "!=", "<", "<=", ">", ">="}
)

type covKind int

const (
	covUnionDecl covKind = iota
	covUnionPayload
	covUnionEmpty
	covOptionSome
	covOptionNone
	covResultOk
	covResultErr
	covResultOkOr
	covMatchUnion
	covMatchOption
	covMatchResult
	covMatchArmUsed
	covMatchArmIgnored
	covTryOption
	covTryResult
	covDeferFn
	covDeferBlock
	covDeferLoop
	covDeferMulti
	covDeferLateArg
	covDeferUserFn
	covFailAssert
	covRecFinite
	covRecOverflow
	covPoolScalar
	covPoolStructElem
	covPoolInsert
	covPoolGet
	covPoolSet
	covPoolRemove
	covPoolStale
	covPoolHandleLocal
	covPoolHandleArray
	covPoolHandleAt
	covPoolRowsIter
	covPoolRowsSlice
	covPoolStructDecl
	covPoolStructInit
	covPoolStructParen
	covPoolStopFull
	covPoolStopHandleAt
	covPoolStopRowsOOB
	covPoolStopNegCap
	covPoolStopNoFit
	covSoaStopNoFit
	covSoaStopBounds
	covSoaExactArena
	covSoaUnalignedExact
	covSoaUnalignedNoFit
	covCount
)

var covNames = [covCount]string{
	"union decl", "union payload value", "union empty value",
	"Option Some", "Option None", "Result Ok", "Result Err", "Result ok_or",
	"match union", "match Option", "match Result",
	"match arm payload used", "match arm payload ignored",
	"? on Option", "? on Result",
	"defer in function", "defer in nested block", "defer in loop",
	"multiple defers in one block", "defer with mutated arg", "defer user fn call",
	"failing assert", "deep finite recursion", "deep overflowing recursion",
	"pool of scalar", "pool of struct", "pool insert", "pool get", "pool set", "pool remove",
	"pool stale handle", "handle in local", "handle in array", "pool handle_at",
	"pool rows iteration", "pool rows as slice arg",
	"pool struct decl", "pool struct init", "pool struct paren init",
	"pool stop R0506 full", "pool stop R0201 handle_at", "pool stop R0201 rows",
	"pool stop R0501 alloc_pool", "pool stop R0503 alloc_pool",
	"soa stop R0503 alloc",
	"soa stop R0201 bounds",
	"soa exact arena",
	"soa unaligned prefix exact arena",
	"soa unaligned prefix no-fit arena",
}

// genCoverage records constructs emitted by the structured generator so tests
// can check generator coverage directly rather than by scanning program text.
type genCoverage [covCount]int

type genStats struct {
	cov          genCoverage
	recFinWant   int64
	wantStopLine int
	wantStopCol  int
	structs      []genStruct
	unions       []genUnion
	gLen         int
}

func (c *genCoverage) add(o genCoverage) {
	for i := range c {
		c[i] += o[i]
	}
}

var byteLitPool = []string{
	"'0'", "'A'", "'z'", "' '", `'"'`, `'\''`, `'\\'`, `'\n'`, `'\t'`, `'('`, `'['`, `']'`, `'~'`,
}

func versionHasByteLiterals(version string) bool {
	return version >= "v0.1.0"
}

// pickPrimLit picks a safe or edge literal for primitive type p.
func pickPrimLit(r *splitMix64, p primInfo, edge bool) string {
	return pickPrimLitFor(r, p, edge, false)
}

func pickPrimLitFor(r *splitMix64, p primInfo, edge, byteLits bool) string {
	if byteLits && p.name == "u8" && r.chance(1, 3) {
		return byteLitPool[r.intn(len(byteLitPool))]
	}
	if edge {
		return p.edge[r.intn(len(p.edge))]
	}
	return p.safe[r.intn(len(p.safe))]
}

// generateRandomProgram returns a deterministic, valid, terminating Chidoli
// program for the given seed and index. Half of the programs exercise v0.0.2
// constructs (strings, borrows, arenas, slices, lists); the rest keep the
// v0.0.1 full-construct skeleton and randomly structured programs.
func generateRandomProgram(seed uint64, index int) string {
	src, _ := generateRandomProgramWithStats(seed, index)
	return src
}

func generateRandomProgramForVersion(seed uint64, index int, version string) string {
	src, _ := generateRandomProgramWithStatsForVersion(seed, index, version)
	return src
}

func generateRandomProgramWithStats(seed uint64, index int) (string, genStats) {
	return generateRandomProgramWithStatsForVersion(seed, index, currentVersion())
}

func generateRandomProgramWithStatsForVersion(seed uint64, index int, version string) (string, genStats) {
	r := newRNG(seed, index)
	byteLits := versionHasByteLiterals(version)
	if index%2 == 1 {
		return generateViewsProgram(r), genStats{}
	}
	if index%8 == 0 {
		return generateSkeletonProgramForVersion(r, byteLits), genStats{}
	}
	return generateStructuredProgramWithStatsForVersion(r, byteLits)
}

func emitHazardSnippet(buf *strings.Builder, r *splitMix64, pInt, aInt primInfo, arrName, ind, vn string, hazard int) {
	wf := func(f string, args ...any) { fmt.Fprintf(buf, f, args...) }
	switch hazard {
	case 1: // R0101 overflow
		wf("%svar %s: %s = %s\n", ind, vn, pInt.name, pInt.maxLit)
		switch r.intn(5) {
		case 0:
			wf("%s%s += 1\n", ind, vn)
		case 1:
			wf("%s%s = %s\n%sprint(%s - 1)\n", ind, vn, pInt.minLit, ind, vn)
		case 2:
			if pInt.signed {
				wf("%s%s = %s\n%sprint(-%s)\n", ind, vn, pInt.minLit, ind, vn)
			} else {
				wf("%s%s *= 2\n", ind, vn)
			}
		case 3:
			if pInt.signed {
				wf("%s%s = %s\n%slet %s_m: %s = -1\n%sprint(%s %s %s_m)\n",
					ind, vn, pInt.minLit, ind, vn, pInt.name, ind, vn, []string{"/", "%"}[r.intn(2)], vn)
			} else {
				wf("%s%s <<= 1\n", ind, vn)
			}
		default:
			wf("%sprint(%s << 1)\n", ind, vn)
		}
	case 2: // R0102 div/rem by 0
		wf("%slet %s: %s = 0\n%sprint(1 %s %s)\n", ind, vn, pInt.name, ind, []string{"/", "%"}[r.intn(2)], vn)
	case 3: // R0103 bad shift
		ops := []string{"%sprint(%s << %d)\n", "%sprint(%s >> %d)\n", "%sprint(wrapping_shl(%s, %d))\n"}
		wf("%slet %s: %s = 1\n"+ops[r.intn(3)], ind, vn, pInt.name, ind, vn, pInt.bits+r.intn(4))
	case 4: // R0104 bad conversion
		switch r.intn(4) {
		case 0:
			wf("%slet %s: f64 = 0.0 / 0.0\n%sprint(%s(%s))\n", ind, vn, ind, pInt.name, vn)
		case 1:
			wf("%slet %s: f32 = -1.0 / 0.0\n%sprint(%s(%s))\n", ind, vn, ind, aInt.name, vn)
		case 2:
			wf("%slet %s: f64 = 128.0\n%sprint(i8(%s))\n", ind, vn, ind, vn)
		default:
			wf("%slet %s: i64 = -5\n%sprint(u8(%s))\n", ind, vn, ind, vn)
		}
	case 5: // R0201 bounds
		if arrName == "" {
			wf("%slet %s: [2]i32 = [1, 2]\n", ind, vn)
			arrName = vn
		}
		switch r.intn(3) {
		case 0:
			wf("%slet %s_i: i64 = %s.len\n%sprint(%s[%s_i])\n", ind, vn, arrName, ind, arrName, vn)
		case 1:
			wf("%slet %s_i: i64 = -1\n%sprint(%s[%s_i])\n", ind, vn, ind, arrName, vn)
		default:
			wf("%slet %s_i: u64 = 18446744073709551615\n%sprint(%s[%s_i])\n", ind, vn, ind, arrName, vn)
		}
	}
}

// --- Kind 1: fixed skeleton covering every v0.0.1 construct ---

type progGen struct {
	rng                                *splitMix64
	buf                                strings.Builder
	hazard, gLen                       int
	pInt, aInt, eInt, sTyp, pFlt, aFlt primInfo
	byteLits                           bool
}

func generateSkeletonProgram(r *splitMix64) string {
	return generateSkeletonProgramForVersion(r, versionHasByteLiterals(currentVersion()))
}

func generateSkeletonProgramForVersion(r *splitMix64, byteLits bool) string {
	pIdx := r.intn(len(intPrims))
	aIdx := (pIdx + 1 + r.intn(len(intPrims)-1)) % len(intPrims)
	fIdx := r.intn(2)
	g := &progGen{
		rng: r, gLen: 2 + r.intn(2),
		pInt: intPrims[pIdx], aInt: intPrims[aIdx], eInt: intPrims[r.intn(len(intPrims))],
		sTyp: intPrims[4+r.intn(4)], pFlt: floatPrims[fIdx], aFlt: floatPrims[1-fIdx],
		byteLits: byteLits,
	}
	if r.chance(27, 100) {
		g.hazard = 1 + r.intn(5)
	}
	g.emit()
	return g.buf.String()
}

func (g *progGen) wf(format string, args ...any) { fmt.Fprintf(&g.buf, format, args...) }

func (g *progGen) randIntExpr(p primInfo, v string, depth int) string {
	if depth <= 0 {
		if g.rng.chance(2, 3) {
			return v
		}
		return pickPrimLitFor(g.rng, p, g.rng.chance(1, 2), g.byteLits)
	}
	a, b := g.randIntExpr(p, v, depth-1), g.randIntExpr(p, v, depth-1)
	switch g.rng.intn(8) {
	case 0:
		return fmt.Sprintf("wrapping_add(%s, %s)", a, b)
	case 1:
		return fmt.Sprintf("wrapping_sub(%s, %s)", a, b)
	case 2:
		return fmt.Sprintf("wrapping_mul(%s, %s)", a, b)
	case 3:
		return fmt.Sprintf("wrapping_neg(%s)", a)
	case 4:
		return fmt.Sprintf("wrapping_shl(%s, %d)", a, g.rng.intn(p.bits))
	case 5:
		return fmt.Sprintf("(%s %s %s)", a, []string{"&", "|", "^"}[g.rng.intn(3)], b)
	case 6:
		return fmt.Sprintf("(~%s >> %d)", a, g.rng.intn(p.bits))
	default:
		return fmt.Sprintf("select(%s %s %s, %s, %s)", v, cmpOps[g.rng.intn(6)], pickPrimLitFor(g.rng, p, false, g.byteLits), a, b)
	}
}

func (g *progGen) randFloatExpr(p primInfo, v string, depth int) string {
	if depth <= 0 {
		if g.rng.chance(1, 2) {
			return v
		}
		return pickPrimLit(g.rng, p, true)
	}
	a, b := g.randFloatExpr(p, v, depth-1), g.randFloatExpr(p, v, depth-1)
	switch g.rng.intn(5) {
	case 0:
		if strings.HasPrefix(a, "-") {
			return fmt.Sprintf("(- %s)", a)
		}
		return fmt.Sprintf("(-%s)", a)
	case 1:
		return fmt.Sprintf("(%s + %s * %s)", a, b, pickPrimLit(g.rng, p, false))
	case 2:
		return fmt.Sprintf("(%s - %s / %s)", a, b, pickPrimLit(g.rng, p, true))
	case 3:
		return fmt.Sprintf("select(%s %s %s, %s, %s)", v, cmpOps[g.rng.intn(6)], pickPrimLit(g.rng, p, true), a, b)
	default:
		return fmt.Sprintf("(%s * %s)", a, b)
	}
}

func (g *progGen) emit() {
	gNumExpr := fmt.Sprintf("%s(g_base) + 1", g.pInt.name)
	if g.pInt.name == "i64" {
		gNumExpr = "g_base * 2 + 1"
	}
	g.wf(`struct Pair {
    a: %s
    b: %s
    ok: bool
}

struct Box {
    items: [g_len]%s
    tag: %s
}

let g_len: i64 = g_base + 1
let g_base: i64 = %d
let g_num: %s = %s
let g_flt: %s = %s
let g_arr: [g_len]%s = filled(%s)
let g_arr_c: [g_len]%s = copy(g_arr)
let g_pair: Pair = Pair{a: g_num, b: g_flt, ok: g_len > 1}

fn f0(p: Pair, k: %s) -> %s {
    let w: %s = %s
    if p.ok and p.a >= 0 {
        return wrapping_add(w, 1)
    } else if not p.ok or k != k {
        return wrapping_sub(w, 1)
    } else {
        return w
    }
}

fn f1(bx: Box, n: %s) -> Box {
    var out: Box = copy(bx)
    print(f0(g_pair, n))
    for idx in 0..out.items.len {
        out.items[idx] = wrapping_add(out.items[idx], %s)
    }
    return copy(out)
}

fn f2(x: %s, y: %s) {
    print(x)
    if y == 0 {
        return
    }
    print(y)
}

`,
		g.pInt.name, g.pFlt.name, g.eInt.name, g.aInt.name,
		g.gLen-1, g.pInt.name, gNumExpr, g.pFlt.name, pickPrimLit(g.rng, g.pFlt, true),
		g.eInt.name, pickPrimLitFor(g.rng, g.eInt, false, g.byteLits), g.eInt.name,
		g.aInt.name, g.pInt.name, g.pInt.name, g.randIntExpr(g.pInt, "p.a", 2),
		g.aInt.name, pickPrimLitFor(g.rng, g.eInt, false, g.byteLits), g.aFlt.name, g.sTyp.name)

	if g.byteLits {
		g.wf("let g_byte = %s\n\n", byteLitPool[g.rng.intn(len(byteLitPool))])
	}

	flag := pickPrimLit(g.rng, boolPrim, false)
	elems := make([]string, g.gLen)
	for i := range elems {
		elems[i] = pickPrimLitFor(g.rng, g.eInt, g.rng.chance(1, 2), g.byteLits)
	}
	matInit := "zeroed()"
	if g.rng.chance(1, 2) {
		matInit = fmt.Sprintf("filled(filled(%s))", pickPrimLitFor(g.rng, g.eInt, false, g.byteLits))
	}
	arithLine := "print(s1 + s2 * 2 + s1 / s2 + s1 % s2)"
	if g.pInt.signed {
		arithLine = "print(-s1 + s2 * 2 - s1 / s2 + s1 % s2)"
	}

	g.wf(`fn main() {
    var a: %s = %s
    var b: %s = %s
    var u: %s = %s
    var f: %s = %s
    var f2v: %s = %s
    var flg: bool = %s
    var pr: Pair = Pair{a: a, b: f, ok: flg}
    var arr: [g_len]%s = [%s]
    var bx: Box = Box{items: copy(g_arr_c), tag: b}
    var mat: [2][g_len]%s = %s
    let dl: i64
    if clock_ns() >= 0 and arr.len == g_len {
        dl = mat.len + mat[0].len
    } else {
        dl = 1
    }
    print(dl)
    print(a)
    print(b)
    print(u)
    print(f)
    print(f2v)
    print(flg)
    let r1: %s = %s
    let r2: %s = %s
    print(r1)
    print(r2)
    print(~a & %s | a ^ %s)
    print(f == r2 or f != f and f < r2 or f <= r2 and f > r2 or f >= r2)
    let sc1 = false and (a / 0 == 0)
    let sc2 = true or (arr[99] == 0)
    print(not flg and (sc1 or sc2))
    let s1: %s = a & 7
    let s2: %s = (a & 3) + 1
    %s
    let sh: %s = u & %d
    print(a >> sh)
    print((a & 3) << (sh & 1))
    print(wrapping_shl(a, sh))
`,
		g.pInt.name, pickPrimLitFor(g.rng, g.pInt, g.rng.chance(3, 5), g.byteLits),
		g.aInt.name, pickPrimLitFor(g.rng, g.aInt, g.rng.chance(3, 5), g.byteLits),
		g.sTyp.name, pickPrimLitFor(g.rng, g.sTyp, g.rng.chance(2, 5), g.byteLits),
		g.pFlt.name, pickPrimLit(g.rng, g.pFlt, true),
		g.aFlt.name, pickPrimLit(g.rng, g.aFlt, true),
		flag, g.eInt.name, strings.Join(elems, ", "), g.eInt.name, matInit,
		g.pInt.name, g.randIntExpr(g.pInt, "a", 2),
		g.pFlt.name, g.randFloatExpr(g.pFlt, "f", 2),
		pickPrimLitFor(g.rng, g.pInt, false, g.byteLits), pickPrimLitFor(g.rng, g.pInt, false, g.byteLits),
		g.pInt.name, g.pInt.name, arithLine, g.sTyp.name, g.pInt.bits-1)

	if g.hazard >= 1 && g.hazard <= 3 {
		emitHazardSnippet(&g.buf, g.rng, g.pInt, g.aInt, "arr", "    ", "hz", g.hazard)
	}

	sfLit := []string{"-0.5", "3.75", "0.9", "-0.9"}[g.rng.intn(4)]
	g.wf(`    print(%s(a))
    print(%s(u))
    print(%s(f))
    print(%s(f2v))
    let sm: %s = a & 15
    print(%s(sm))
    let sf: %s = %s
    print(%s(sf))
`,
		g.pFlt.name, g.aFlt.name, g.aFlt.name, g.pFlt.name,
		g.pInt.name, g.aInt.name, g.pFlt.name, sfLit, g.pInt.name)

	if g.hazard >= 4 {
		emitHazardSnippet(&g.buf, g.rng, g.pInt, g.aInt, "arr", "    ", "hz", g.hazard)
	}

	g.wf(`    a = a & 15
    a += 3
    a -= 1
    a *= 2
    a /= 2
    a %%= 5
    a &= 7
    a |= 2
    a ^= 1
    a <<= 1
    a >>= 1
    pr.a = a
    pr.b += 1.25
    arr[0] = %s & 7
    arr[1] = wrapping_add(arr[0], 1)
    mat[0][1] = arr[1]
    mat[1][0] = arr[0]
    bx.items[0] = arr[0]
    let sa: [g_len]%s = select(pr.ok, copy(arr), copy(g_arr))
    print(sa[0])
    print(pr.a)
    print(pr.b)
    for i1 in 0..arr.len {
        if i1 == 0 {
            continue
        }
        arr[i1] = wrapping_add(arr[i1], 1)
        if i1 >= 2 {
            break
        }
    }
    var c1: i64 = 0
    for c1 < 4 {
        c1 += 1
        if c1 == 2 {
            continue
        }
        print(c1)
        if c1 == 3 {
            break
        }
    }
    var c2: u8 = 0
    for {
        c2 += 1
        if c2 == 1 {
            continue
        }
        print(c2)
        if c2 >= 2 {
            break
        }
    }
    bx = f1(copy(bx), b)
    f2(f2v, u)
    assert(bx.items.len == g_len)
    print(bx.items[0])
    print(mat[1][0])
`, pickPrimLitFor(g.rng, g.eInt, false, g.byteLits), g.eInt.name)
	if g.byteLits {
		idxLit := []string{`'\t'`, `'\n'`}[g.rng.intn(2)]
		g.wf("    let btbl: [11]u8 = filled(g_byte)\n    print(btbl[%s])\n", idxLit)
	}
	g.wf("    print(clock_ns())\n}\n")
}

// --- Kind 2: randomly structured programs ---

const (
	precOr = iota + 1
	precAnd
	precNot
	precCmp
	precBitOr
	precBitXor
	precBitAnd
	precShift
	precAdd
	precMul
	precUnary
	precAtom
)

type (
	rVar struct {
		name    string
		typ     genType
		mutable bool
	}
	rFunc struct {
		name   string
		params []rVar
		hasRet bool
		retTyp genType
	}
	rExpr struct {
		code  string
		prec  int
		typed bool
	}
	placeCand struct {
		code string
		typ  genType
	}
)

type structGen struct {
	rng                    *splitMix64
	buf                    strings.Builder
	structs                []genStruct
	unions                 []genUnion
	globals                []rVar
	funcs                  []rFunc
	gLen, hazard, varSeq   int
	curFn                  int
	hasTagged              bool
	hasRecFin              bool
	hasPools               bool
	hasSoa                 bool
	soaStructIdx           int
	poolHazard             int
	poolScalarType         genType
	poolStructElemType     genType
	recFinShape            int
	recOvfShape            int
	failAssertInFn         bool
	hazDone, inLoop, inHdr bool
	cov                    genCoverage
	recFinWant             int64
	wantStopLine           int
	wantStopCol            int
	printHelpers           strings.Builder
	printHelperSeen        map[string][]string
	byteLits               bool
}

func generateStructuredProgram(r *splitMix64) string {
	src, _ := generateStructuredProgramWithStats(r)
	return src
}

func generateStructuredProgramWithStats(r *splitMix64) (string, genStats) {
	return generateStructuredProgramWithStatsForVersion(r, versionHasByteLiterals(currentVersion()))
}

func generateStructuredProgramWithStatsForVersion(r *splitMix64, byteLits bool) (string, genStats) {
	g := &structGen{rng: r, gLen: 2 + r.intn(2), soaStructIdx: -1, byteLits: byteLits}
	roll := r.intn(100)
	switch {
	case roll < 14:
		g.hazard = 1 + r.intn(5)
	case roll < 20:
		g.hazard = 6 // failing assert (R0301)
		g.failAssertInFn = r.chance(1, 2)
	case roll < 26:
		g.hazard = 7 // deep overflowing recursion (R0401)
	case roll < 42:
		g.hazard = 8 // pool runtime stop (R0506, R0201, R0501, R0503)
		g.poolHazard = r.intn(5)
	case roll < 48:
		g.hazard = 9 // column bounds check stop (R0201)
	}
	g.hasRecFin = g.hazard != 7 && r.chance(1, 3)
	g.hasTagged = r.chance(3, 4)
	g.hasPools = g.hazard == 8 || r.chance(3, 5)
	g.hasSoa = g.hazard == 9 || r.chance(3, 5)
	g.buildDecls()
	g.emitTopLevel()
	return g.buf.String(), genStats{
		cov:          g.cov,
		recFinWant:   g.recFinWant,
		wantStopLine: g.wantStopLine,
		wantStopCol:  g.wantStopCol,
		structs:      g.structs,
		unions:       g.unions,
		gLen:         g.gLen,
	}
}

func (g *structGen) wf(f string, args ...any) { fmt.Fprintf(&g.buf, f, args...) }

// recordStopLine records the 1-based line and column of tok in line (rule 11.2)
// and appends line to g.buf.
func (g *structGen) recordStopLine(line, tok string) {
	col := strings.Index(line, tok)
	if col < 0 {
		panic(fmt.Sprintf("stop token %q not found in %q", tok, line))
	}
	g.wantStopLine = 1 + strings.Count(g.buf.String(), "\n")
	g.wantStopCol = col + 1
	g.buf.WriteString(line)
}

// recordStopFirstTok records the 1-based line and column of tok on the first
// line emitted by fn (rule 11.2).
func (g *structGen) recordStopFirstTok(tok string, fn func()) {
	lineNo := 1 + strings.Count(g.buf.String(), "\n")
	start := g.buf.Len()
	fn()
	emitted := g.buf.String()[start:]
	if nl := strings.IndexByte(emitted, '\n'); nl >= 0 {
		emitted = emitted[:nl]
	}
	col := strings.Index(emitted, tok)
	if col < 0 {
		panic(fmt.Sprintf("stop token %q not found in %q", tok, emitted))
	}
	g.wantStopLine = lineNo
	g.wantStopCol = col + 1
}

func (g *structGen) freshVar() string { g.varSeq++; return fmt.Sprintf("v%d", g.varSeq) }
func (g *structGen) typeName(t genType) string {
	return t.name(g.structs, g.unions...)
}
func (g *structGen) randIntType() genType {
	return genType{kind: gkPrim, prim: intPrims[g.rng.intn(8)]}
}
func (g *structGen) randUnsignedType() genType {
	return genType{kind: gkPrim, prim: intPrims[4+g.rng.intn(4)]}
}

func (g *structGen) randPrimType() genType {
	p := g.rng.intn(11)
	if p < 8 {
		return genType{kind: gkPrim, prim: intPrims[p]}
	}
	if p < 10 {
		return genType{kind: gkPrim, prim: floatPrims[p-8]}
	}
	return genType{kind: gkPrim, prim: boolPrim}
}

func (g *structGen) randVecType() genType {
	return genType{kind: gkVec, vecLen: 2 + g.rng.intn(3)}
}

func (g *structGen) randType(maxStruct, arrDepth int) genType {
	c := g.rng.intn(12)
	if c < 5 || (maxStruct == 0 && arrDepth == 0 && c >= 7) {
		return g.randPrimType()
	}
	if c < 7 {
		return g.randVecType()
	}
	if c < 9 && maxStruct > 0 {
		return genType{kind: gkStruct, structIdx: g.rng.intn(maxStruct)}
	}
	if arrDepth > 0 {
		if g.rng.chance(1, 3) {
			elem := g.randVecType()
			if maxStruct > 0 && g.rng.chance(1, 2) {
				elem = genType{kind: gkStruct, structIdx: g.rng.intn(maxStruct)}
			}
			n := 1 + g.rng.intn(3)
			nStr := fmt.Sprintf("%d", n)
			if n == g.gLen && g.rng.chance(1, 2) {
				nStr = "g_len"
			}
			return genType{kind: gkSoaArray, elem: &elem, arrLen: n, arrLenStr: nStr}
		}
		elem := g.randType(maxStruct, arrDepth-1)
		n := 1 + g.rng.intn(3)
		nStr := fmt.Sprintf("%d", n)
		if n == g.gLen && g.rng.chance(1, 2) {
			nStr = "g_len"
		}
		return genType{kind: gkArray, elem: &elem, arrLen: n, arrLenStr: nStr}
	}
	return g.randPrimType()
}

// randTaggedPayloadType picks a payload type for Option or Result.
// Column arrays are replaced by a primitive type because a column array has no
// literal (21.5), so Option[soa [N]T] and Result[soa [N]T, E] stay uncovered by
// the random generator.
func (g *structGen) randTaggedPayloadType() genType {
	t := g.randType(len(g.structs), 1)
	if t.kind == gkSoaArray {
		return g.randPrimType()
	}
	return t
}

func (g *structGen) randTaggedType() genType {
	switch g.rng.intn(3) {
	case 0:
		if len(g.unions) > 0 {
			return genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
		}
		fallthrough
	case 1:
		elem := g.randTaggedPayloadType()
		if len(g.unions) > 0 && g.rng.chance(1, 4) {
			elem = genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
		}
		return genType{kind: gkOption, elem: &elem}
	default:
		okT := g.randTaggedPayloadType()
		errT := g.randType(len(g.structs), 0)
		if len(g.unions) > 0 && g.rng.chance(2, 3) {
			errT = genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
		}
		return genType{kind: gkResult, elem: &okT, errTyp: &errT}
	}
}

func (g *structGen) randValueType(maxStruct, arrDepth int) genType {
	if g.hasTagged && g.rng.chance(7, 20) {
		return g.randTaggedType()
	}
	return g.randType(maxStruct, arrDepth)
}

func (g *structGen) buildDecls() {
	for i := 0; i < 1+g.rng.intn(3); i++ {
		fields := make([]genField, 1+g.rng.intn(3))
		for j := range fields {
			fields[j] = genField{fmt.Sprintf("f%d", j), g.randType(i, 1)}
		}
		g.structs = append(g.structs, genStruct{fmt.Sprintf("S%d", i), fields})
	}
	if g.hasTagged {
		for i := 0; i < 1+g.rng.intn(2); i++ {
			// Rules 5.13, 12.11: include unions without any payload cases.
			if g.rng.chance(1, 3) {
				nEmpty := 2 + g.rng.intn(2)
				cases := make([]genCase, 0, nEmpty)
				for j := 0; j < nEmpty; j++ {
					cases = append(cases, genCase{name: fmt.Sprintf("C%d", j)})
				}
				g.unions = append(g.unions, genUnion{name: fmt.Sprintf("U%d", i), cases: cases})
				continue
			}
			nPay := 1 + g.rng.intn(2)
			emptyFirst := g.rng.chance(1, 2)
			cases := make([]genCase, 0, nPay+1)
			addEmpty := func() {
				cases = append(cases, genCase{name: fmt.Sprintf("C%d", len(cases))})
			}
			if emptyFirst {
				addEmpty()
			}
			for j := 0; j < nPay; j++ {
				pt := g.randType(len(g.structs), 1)
				if i > 0 && g.rng.chance(1, 4) {
					pt = genType{kind: gkUnion, unionIdx: g.rng.intn(i)}
				}
				cases = append(cases, genCase{name: fmt.Sprintf("C%d", len(cases)), hasPayload: true, payload: pt})
			}
			if !emptyFirst {
				addEmpty()
			}
			g.unions = append(g.unions, genUnion{name: fmt.Sprintf("U%d", i), cases: cases})
		}
	}
	if g.hasPools {
		g.poolScalarType = g.randPrimType()
		g.poolStructElemType = genType{kind: gkStruct, structIdx: g.rng.intn(len(g.structs))}
	}
	if g.hasSoa {
		baseStructs := len(g.structs)
		nFields := 1 + g.rng.intn(9)
		if g.rng.chance(1, 8) {
			nFields = 17 + g.rng.intn(8)
		}
		allowArr := g.rng.chance(1, 2)
		var noArrStructs []int
		for i := 0; i < baseStructs; i++ {
			if !(genType{kind: gkStruct, structIdx: i}).explicitCopy(g.structs) {
				noArrStructs = append(noArrStructs, i)
			}
		}
		fields := make([]genField, nFields)
		hasArr := false
		for j := 0; j < nFields; j++ {
			var ft genType
			switch g.rng.intn(5) {
			case 0, 1:
				ft = g.randPrimType()
			case 2:
				ft = g.randVecType()
			case 3:
				if allowArr {
					ft = genType{kind: gkStruct, structIdx: g.rng.intn(baseStructs)}
				} else if len(noArrStructs) > 0 {
					ft = genType{kind: gkStruct, structIdx: noArrStructs[g.rng.intn(len(noArrStructs))]}
				} else {
					ft = g.randPrimType()
				}
			default:
				if allowArr {
					elem := g.randPrimType()
					if g.rng.chance(1, 3) {
						elem = g.randVecType()
					}
					n := 1 + g.rng.intn(3)
					nStr := fmt.Sprintf("%d", n)
					if n == g.gLen && g.rng.chance(1, 2) {
						nStr = "g_len"
					}
					ft = genType{kind: gkArray, elem: &elem, arrLen: n, arrLenStr: nStr}
					hasArr = true
				} else {
					ft = g.randPrimType()
				}
			}
			fields[j] = genField{fmt.Sprintf("f%d", j), ft}
		}
		if allowArr && !hasArr && nFields >= 2 {
			elem := g.randPrimType()
			fields[nFields-1].typ = genType{kind: gkArray, elem: &elem, arrLen: 2, arrLenStr: "2"}
		}
		g.soaStructIdx = len(g.structs)
		g.structs = append(g.structs, genStruct{"SoaElem", fields})
	}
	i64t := genType{kind: gkPrim, prim: intPrims[3]}
	g.globals = []rVar{{name: "g_len", typ: i64t}, {name: "g_base", typ: i64t}}
	for i := 0; i < 1+g.rng.intn(3); i++ {
		g.globals = append(g.globals, rVar{name: fmt.Sprintf("g%d", i), typ: g.randValueType(len(g.structs), 1)})
	}
	nFn := 1 + g.rng.intn(5)
	var sharedErr genType
	if g.hasTagged {
		nFn = 5
		if g.rng.chance(2, 3) {
			sharedErr = genType{kind: gkUnion, unionIdx: 0}
		} else {
			sharedErr = g.randType(len(g.structs), 0)
		}
	}
	for i := 0; i < nFn; i++ {
		params := make([]rVar, g.rng.intn(4))
		for j := range params {
			params[j] = rVar{name: fmt.Sprintf("p%d", j), typ: g.randValueType(len(g.structs), 1)}
		}
		fn := rFunc{name: fmt.Sprintf("fn%d", i), params: params}
		switch {
		case g.hasTagged && (i == 0 || i == 1):
			elem := g.randTaggedPayloadType()
			if g.rng.chance(1, 4) {
				elem = genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
			}
			fn.hasRet, fn.retTyp = true, genType{kind: gkOption, elem: &elem}
		case g.hasTagged && (i == 2 || i == 3):
			okT, errT := g.randTaggedPayloadType(), sharedErr
			fn.hasRet, fn.retTyp = true, genType{kind: gkResult, elem: &okT, errTyp: &errT}
		case g.hasTagged && i == 4:
			// Leave fn4 without a result type so defer and call statements can call it.
		case !g.hasTagged && i == 0 && g.rng.chance(1, 2):
			// Leave fn0 without a result type half the time.
		case g.rng.chance(3, 4):
			fn.hasRet, fn.retTyp = true, g.randValueType(len(g.structs), 1)
		}
		g.funcs = append(g.funcs, fn)
	}
}

func (g *structGen) constExpr(t genType) string {
	switch t.kind {
	case gkPrim:
		return pickPrimLitFor(g.rng, t.prim, false, g.byteLits)
	case gkVec:
		if g.rng.chance(1, 3) {
			return "zeroed()"
		}
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: %s", vecFieldNames[i], pickPrimLit(g.rng, floatPrims[0], false))
		}
		return fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(parts, ", "))
	case gkArray, gkSoaArray:
		if g.rng.chance(1, 2) {
			return "zeroed()"
		}
		return fmt.Sprintf("filled(%s)", g.constExpr(*t.elem))
	case gkStruct:
		if g.rng.chance(1, 3) {
			return "zeroed()"
		}
		st := g.structs[t.structIdx]
		parts := make([]string, len(st.fields))
		for i, f := range st.fields {
			parts[i] = fmt.Sprintf("%s: %s", f.name, g.constExpr(f.typ))
		}
		return fmt.Sprintf("%s{%s}", st.name, strings.Join(parts, ", "))
	case gkUnion:
		if g.rng.chance(1, 4) {
			return "zeroed()"
		}
		u := g.unions[t.unionIdx]
		c := u.cases[g.rng.intn(len(u.cases))]
		if c.hasPayload {
			g.cov[covUnionPayload]++
			return fmt.Sprintf("%s.%s(%s)", u.name, c.name, g.constExpr(c.payload))
		}
		g.cov[covUnionEmpty]++
		return fmt.Sprintf("%s.%s", u.name, c.name)
	case gkOption:
		if g.rng.chance(1, 2) {
			g.cov[covOptionNone]++
			return "None"
		}
		g.cov[covOptionSome]++
		return fmt.Sprintf("Some(%s)", g.constExpr(*t.elem))
	case gkResult:
		if g.rng.chance(1, 2) {
			g.cov[covResultOk]++
			return fmt.Sprintf("Ok(%s)", g.constExpr(*t.elem))
		}
		g.cov[covResultErr]++
		return fmt.Sprintf("Err(%s)", g.constExpr(*t.errTyp))
	}
	unhandledKind("constExpr", t.kind)
	return ""
}

func (g *structGen) emitTopLevel() {
	for _, st := range g.structs {
		g.wf("struct %s {\n", st.name)
		for _, f := range st.fields {
			g.wf("    %s: %s\n", f.name, g.typeName(f.typ))
		}
		g.wf("}\n\n")
	}
	if g.hasPools {
		g.emitPoolStructDecl()
	}
	for _, u := range g.unions {
		g.cov[covUnionDecl]++
		g.wf("union %s {\n", u.name)
		for _, c := range u.cases {
			if c.hasPayload {
				g.wf("    %s(%s)\n", c.name, g.typeName(c.payload))
			} else {
				g.wf("    %s\n", c.name)
			}
		}
		g.wf("}\n\n")
	}
	g.wf("let g_len: i64 = g_base + 1\nlet g_base: i64 = %d\n", g.gLen-1)
	for _, gv := range g.globals[2:] {
		g.wf("let %s: %s = %s\n", gv.name, g.typeName(gv.typ), g.constExpr(gv.typ))
	}
	if g.byteLits && g.rng.chance(1, 3) {
		g.wf("let g_byte = %s\n", byteLitPool[g.rng.intn(len(byteLitPool))])
	}
	g.wf("\n")
	for i, fn := range g.funcs {
		g.curFn, g.varSeq, g.inLoop = i, 0, false
		ps := make([]string, len(fn.params))
		for j, p := range fn.params {
			ps[j] = fmt.Sprintf("%s: %s", p.name, g.typeName(p.typ))
		}
		ret := ""
		if fn.hasRet {
			ret = " -> " + g.typeName(fn.retTyp)
		}
		g.wf("fn %s(%s)%s {\n", fn.name, strings.Join(ps, ", "), ret)
		scope := append(append([]rVar{}, g.globals...), fn.params...)
		if g.hasTagged && fn.hasRet && (fn.retTyp.kind == gkOption || fn.retTyp.kind == gkResult) && i > 0 {
			if g.rng.chance(1, 2) {
				g.wf("    defer print(%s)\n", g.genExpr(scope, g.randPrimType(), 1, false).code)
				g.cov[covDeferFn]++
			}
			scope = g.emitTryStmt(scope, "    ", fn.retTyp)
		}
		scope = g.emitBlockStmts(scope, 1, 2+g.rng.intn(4), fn.hasRet, fn.retTyp)
		if fn.hasRet {
			g.wf("    return %s\n", g.genExpr(scope, fn.retTyp, 2, true).code)
		}
		g.wf("}\n\n")
	}
	if g.hazard == 6 && g.failAssertInFn {
		g.emitFailAssertFn()
	}
	if g.hasRecFin {
		g.emitRecFinFns()
	}
	if g.hazard == 7 {
		g.emitRecOvfFns()
	}
	helpersStart := g.buf.Len()
	if g.hasPools {
		g.emitPoolHelpers()
	}
	g.emitVecHelper()
	g.emitLanesHelper()
	if g.hasSoa {
		g.emitSoaHelpers()
	}
	g.curFn, g.varSeq, g.inLoop = len(g.funcs), 0, false
	g.wf("fn main() {\n")
	scope := append([]rVar{}, g.globals...)
	for i := 0; i < 3+g.rng.intn(2); i++ {
		t := g.randValueType(len(g.structs), 1)
		if i == 0 {
			t = g.randIntType()
		} else if i == 1 && g.hasTagged {
			t = genType{kind: gkUnion, unionIdx: 0}
		} else if i == 2 {
			t = g.randVecType()
		}
		vn := g.freshVar()
		g.wf("    var %s: %s = %s\n", vn, g.typeName(t), g.genExpr(scope, t, 1, true).code)
		scope = append(scope, rVar{vn, t, true})
	}
	nStmts := 4 + g.rng.intn(5)
	scope = g.emitBlockStmts(scope, 1, nStmts/2, false, genType{})
	g.emitVecMain(scope)
	g.emitLanesMain()
	if g.hasRecFin {
		g.emitRecFinCall()
	}
	if g.hasPools && g.hazard != 8 {
		g.emitPoolMain(scope)
	}
	if g.hasSoa && g.hazard != 9 {
		g.emitSoaMain(scope)
	}
	if g.byteLits && g.rng.chance(1, 3) {
		vn := g.freshVar()
		fillLit := byteLitPool[g.rng.intn(len(byteLitPool))]
		idxLit := []string{`'\t'`, `'\n'`}[g.rng.intn(2)]
		g.wf("    let %s: [11]u8 = filled(%s)\n    print(%s[%s])\n", vn, fillLit, vn, idxLit)
	}
	if g.hazard != 0 && !g.hazDone {
		g.hazDone = true
		switch {
		case g.hazard >= 1 && g.hazard <= 5:
			pInt, aInt := g.randIntType().prim, g.randIntType().prim
			emitHazardSnippet(&g.buf, g.rng, pInt, aInt, "", "    ", g.freshVar(), g.hazard)
		case g.hazard == 6:
			g.emitFailAssertMain(scope)
		case g.hazard == 7:
			g.emitRecOvfCall()
		case g.hazard == 8:
			g.emitPoolHazardMain(scope)
		case g.hazard == 9:
			g.emitSoaHazardMain(scope)
		}
	}
	scope = g.emitBlockStmts(scope, 1, nStmts-nStmts/2, false, genType{})
	if g.hasTagged {
		g.emitMatchStmt(scope, g.funcs[1].retTyp, g.genCall(scope, 1, 1).code, "    ", 1, false, genType{})
		resIdx := 2 + g.rng.intn(2)
		g.emitMatchStmt(scope, g.funcs[resIdx].retTyp, g.genCall(scope, resIdx, 1).code, "    ", 1, false, genType{})
		uT := genType{kind: gkUnion, unionIdx: 0}
		g.emitMatchStmt(scope, uT, g.genExpr(scope, uT, 1, false).code, "    ", 1, false, genType{})
	}
	for i, printed := len(scope)-1, 0; i >= len(g.globals) && printed < 3; i-- {
		if scope[i].typ.kind == gkPrim {
			g.wf("    print(%s)\n", scope[i].name)
			printed++
		}
	}
	g.wf("    print(clock_ns())\n}\n")
	if g.printHelpers.Len() > 0 {
		h := g.printHelpers.String()
		all := g.buf.String()
		if g.wantStopLine > strings.Count(all[:helpersStart], "\n") {
			g.wantStopLine += strings.Count(h, "\n")
		}
		g.buf.Reset()
		g.buf.WriteString(all[:helpersStart])
		g.buf.WriteString(h)
		g.buf.WriteString(all[helpersStart:])
	}
}

func wrapPrec(e rExpr, minPrec int) string {
	if e.prec < minPrec {
		return "(" + e.code + ")"
	}
	return e.code
}

// primLitExpr picks a literal for primitive type p as an rExpr, wrapping
// non-default primitive types in a conversion when requireTyped is true.
func primLitExpr(r *splitMix64, p primInfo, edge, requireTyped bool) rExpr {
	return primLitExprFor(r, p, edge, requireTyped, false)
}

func primLitExprFor(r *splitMix64, p primInfo, edge, requireTyped, byteLits bool) rExpr {
	lit := pickPrimLitFor(r, p, false, byteLits)
	if edge {
		lit = pickPrimLitFor(r, p, true, byteLits)
	}
	if strings.HasPrefix(lit, "'") {
		// Rule 31.2: a byte literal already has type u8; u8('a') is E4014.
		return rExpr{lit, precAtom, true}
	}
	isDefault := p.name == "bool" || p.name == "i64" || p.name == "f64"
	if requireTyped && !isDefault {
		if p.name == "f32" {
			if strings.HasPrefix(lit, "(") {
				return rExpr{"f32" + lit, precAtom, true}
			}
			return rExpr{fmt.Sprintf("f32(%s)", lit), precAtom, true}
		}
		inner := pickPrimLitFor(r, p, false, byteLits)
		if strings.HasPrefix(inner, "'") {
			return rExpr{inner, precAtom, true}
		}
		return rExpr{fmt.Sprintf("%s(%s)", p.name, inner), precAtom, true}
	}
	prec := precAtom
	if strings.HasPrefix(lit, "-") && !strings.HasPrefix(lit, "(") {
		prec = precUnary
	}
	return rExpr{lit, prec, isDefault}
}

func (g *structGen) collectPlaces(scope []rVar, mutableOnly bool, target *genType, maxDepth int) []placeCand {
	var out []placeCand
	var walk func(prefix string, t genType, depth int)
	walk = func(prefix string, t genType, depth int) {
		if target == nil || t.equal(*target) {
			out = append(out, placeCand{prefix, t})
		}
		if depth <= 0 {
			return
		}
		if t.kind == gkStruct {
			for _, f := range g.structs[t.structIdx].fields {
				walk(prefix+"."+f.name, f.typ, depth-1)
			}
		} else if t.kind == gkVec {
			f32 := genType{kind: gkPrim, prim: floatPrims[0]}
			for i := 0; i < t.vecLen; i++ {
				walk(prefix+"."+vecFieldNames[i], f32, depth-1)
			}
		} else if (t.kind == gkArray || t.kind == gkSoaArray) && t.arrLen > 0 {
			walk(fmt.Sprintf("%s[%s]", prefix, g.safeIndexExpr(scope, t.arrLen)), *t.elem, depth-1)
		}
	}
	for _, v := range scope {
		if !mutableOnly || v.mutable {
			walk(v.name, v.typ, maxDepth)
		}
	}
	return out
}

func (g *structGen) safeIndexExpr(scope []rVar, arrLen int) string {
	if arrLen == 1 || g.rng.chance(1, 2) {
		return fmt.Sprintf("%d", g.rng.intn(arrLen))
	}
	var intVars []rVar
	for _, v := range scope {
		if v.typ.isInt() {
			intVars = append(intVars, v)
		}
	}
	if len(intVars) == 0 {
		return fmt.Sprintf("%d", g.rng.intn(arrLen))
	}
	v := intVars[g.rng.intn(len(intVars))]
	if v.typ.isSignedInt() {
		return fmt.Sprintf("select(%s >= 0 and %s < %d, %s, %d)", v.name, v.name, arrLen, v.name, g.rng.intn(arrLen))
	}
	return fmt.Sprintf("select(%s < %d, %s, %d)", v.name, arrLen, v.name, g.rng.intn(arrLen))
}

func (g *structGen) matchingFuncs(t genType) []int {
	var ids []int
	for i := 0; i < g.curFn; i++ {
		if g.funcs[i].hasRet && g.funcs[i].retTyp.equal(t) {
			ids = append(ids, i)
		}
	}
	return ids
}

func (g *structGen) genCall(scope []rVar, fnIdx, depth int) rExpr {
	fn := g.funcs[fnIdx]
	args := make([]string, len(fn.params))
	for i, p := range fn.params {
		args[i] = g.genExpr(scope, p.typ, depth, true).code
	}
	return rExpr{fmt.Sprintf("%s(%s)", fn.name, strings.Join(args, ", ")), precAtom, true}
}

func (g *structGen) genPair(scope []rVar, t genType, depth int, hasExp bool) (rExpr, rExpr) {
	a, b := g.genExpr(scope, t, depth, hasExp), g.genExpr(scope, t, depth, hasExp)
	if !hasExp && !a.typed && !b.typed && t.kind == gkPrim {
		a = primLitExprFor(g.rng, t.prim, false, true, g.byteLits)
	}
	return a, b
}

func (g *structGen) genTyped(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	a := g.genExpr(scope, t, depth, hasExp)
	if !hasExp && !a.typed && t.kind == gkPrim {
		return primLitExprFor(g.rng, t.prim, false, true, g.byteLits)
	}
	return a
}

func (g *structGen) genExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	if depth <= 0 {
		return g.genLeaf(scope, t, hasExp)
	}
	if fns := g.matchingFuncs(t); len(fns) > 0 && g.rng.chance(1, 6) {
		return g.genCall(scope, fns[g.rng.intn(len(fns))], depth-1)
	}
	if g.curFn > 0 && g.rng.chance(1, 8) {
		for i := 0; i < g.curFn; i++ {
			fn := g.funcs[i]
			if !fn.hasRet {
				continue
			}
			if fn.retTyp.kind == gkStruct {
				for _, f := range g.structs[fn.retTyp.structIdx].fields {
					if f.typ.equal(t) {
						return rExpr{g.genCall(scope, i, depth-1).code + "." + f.name, precAtom, true}
					}
				}
			} else if fn.retTyp.kind == gkArray && fn.retTyp.elem.equal(t) {
				return rExpr{fmt.Sprintf("%s[%s]", g.genCall(scope, i, depth-1).code, g.safeIndexExpr(scope, fn.retTyp.arrLen)), precAtom, true}
			}
		}
	}
	if (hasExp || t.kind != gkSoaArray) && g.rng.chance(1, 7) {
		c := g.genExpr(scope, genType{kind: gkPrim, prim: boolPrim}, depth-1, true)
		a, b := g.genPair(scope, t, depth-1, hasExp)
		return rExpr{fmt.Sprintf("select(%s, %s, %s)", c.code, a.code, b.code), precAtom, true}
	}
	switch t.kind {
	case gkPrim:
	case gkVec:
		return g.genVecExpr(scope, t, depth, hasExp)
	case gkArray, gkStruct, gkSoaArray:
		if hasExp && g.rng.chance(1, 3) {
			if (t.kind == gkArray || t.kind == gkSoaArray) && g.rng.chance(1, 2) {
				return rExpr{fmt.Sprintf("filled(%s)", g.genExpr(scope, *t.elem, depth-1, true).code), precAtom, true}
			}
			return rExpr{"zeroed()", precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkUnion:
		if hasExp && g.rng.chance(1, 4) {
			return rExpr{"zeroed()", precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkOption:
		if hasExp && g.rng.chance(1, 5) {
			return rExpr{"zeroed()", precAtom, true}
		}
		if hasExp && g.rng.chance(1, 3) {
			g.cov[covOptionNone]++
			return rExpr{"None", precAtom, true}
		}
		if g.rng.chance(1, 2) {
			g.cov[covOptionSome]++
			return rExpr{fmt.Sprintf("Some(%s)", g.genTyped(scope, *t.elem, depth-1, hasExp).code), precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkResult:
		if hasExp && g.rng.chance(1, 6) {
			return rExpr{"zeroed()", precAtom, true}
		}
		if g.rng.chance(1, 3) {
			optE := g.genTyped(scope, genType{kind: gkOption, elem: t.elem}, depth-1, hasExp).code
			errE := g.genTyped(scope, *t.errTyp, depth-1, hasExp).code
			g.cov[covResultOkOr]++
			return rExpr{fmt.Sprintf("ok_or(%s, %s)", optE, errE), precAtom, true}
		}
		if hasExp {
			if g.rng.chance(1, 2) {
				g.cov[covResultOk]++
				return rExpr{fmt.Sprintf("Ok(%s)", g.genExpr(scope, *t.elem, depth-1, true).code), precAtom, true}
			}
			g.cov[covResultErr]++
			return rExpr{fmt.Sprintf("Err(%s)", g.genExpr(scope, *t.errTyp, depth-1, true).code), precAtom, true}
		}
		return g.genLeaf(scope, t, false)
	default:
		unhandledKind("genExpr", t.kind)
	}
	if t.isBool() {
		return g.genBoolExpr(scope, depth)
	}
	if t.isFloat() {
		return g.genFloatExpr(scope, t, depth, hasExp)
	}
	return g.genIntExpr(scope, t, depth, hasExp)
}

func (g *structGen) genLeaf(scope []rVar, t genType, hasExp bool) rExpr {
	if places := g.collectPlaces(scope, false, &t, 2); len(places) > 0 && g.rng.chance(2, 3) {
		p := places[g.rng.intn(len(places))]
		return rExpr{t.placeAsValue(p.code, g.structs, g.unions...), precAtom, true}
	}
	switch t.kind {
	case gkPrim:
		if t.prim.name == "i64" && g.rng.chance(1, 5) {
			for _, v := range scope {
				if v.typ.kind == gkArray {
					return rExpr{v.name + ".len", precAtom, true}
				}
			}
			return rExpr{"clock_ns()", precAtom, true}
		}
		return primLitExprFor(g.rng, t.prim, g.rng.chance(1, 3), !hasExp, g.byteLits)
	case gkVec:
		if hasExp && g.rng.chance(1, 4) {
			return rExpr{"zeroed()", precAtom, true}
		}
		f32 := genType{kind: gkPrim, prim: floatPrims[0]}
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: %s", vecFieldNames[i], g.genLeaf(scope, f32, true).code)
		}
		lit := fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(parts, ", "))
		if g.inHdr {
			lit = "(" + lit + ")"
		}
		return rExpr{lit, precAtom, true}
	case gkSoaArray:
		if g.rng.chance(1, 2) {
			return rExpr{"zeroed()", precAtom, true}
		}
		return rExpr{fmt.Sprintf("filled(%s)", g.genLeaf(scope, *t.elem, true).code), precAtom, true}
	case gkArray:
		if hasExp && g.rng.chance(1, 2) {
			if g.rng.chance(1, 2) {
				return rExpr{"zeroed()", precAtom, true}
			}
			return rExpr{fmt.Sprintf("filled(%s)", g.genLeaf(scope, *t.elem, true).code), precAtom, true}
		}
		els := make([]string, t.arrLen)
		for i := range els {
			els[i] = g.genLeaf(scope, *t.elem, hasExp || i > 0).code
		}
		return rExpr{"[" + strings.Join(els, ", ") + "]", precAtom, true}
	case gkStruct:
		if hasExp && g.rng.chance(1, 3) {
			return rExpr{"zeroed()", precAtom, true}
		}
		st := g.structs[t.structIdx]
		parts := make([]string, len(st.fields))
		for i, f := range st.fields {
			parts[i] = fmt.Sprintf("%s: %s", f.name, g.genLeaf(scope, f.typ, true).code)
		}
		lit := fmt.Sprintf("%s{%s}", st.name, strings.Join(parts, ", "))
		if g.inHdr {
			lit = "(" + lit + ")"
		}
		return rExpr{lit, precAtom, true}
	case gkUnion:
		u := g.unions[t.unionIdx]
		c := u.cases[g.rng.intn(len(u.cases))]
		if c.hasPayload {
			g.cov[covUnionPayload]++
			return rExpr{fmt.Sprintf("%s.%s(%s)", u.name, c.name, g.genLeaf(scope, c.payload, true).code), precAtom, true}
		}
		g.cov[covUnionEmpty]++
		return rExpr{fmt.Sprintf("%s.%s", u.name, c.name), precAtom, true}
	case gkOption:
		if hasExp && g.rng.chance(1, 2) {
			g.cov[covOptionNone]++
			return rExpr{"None", precAtom, true}
		}
		g.cov[covOptionSome]++
		return rExpr{fmt.Sprintf("Some(%s)", g.genLeaf(scope, *t.elem, hasExp).code), precAtom, true}
	case gkResult:
		if hasExp {
			if g.rng.chance(1, 2) {
				g.cov[covResultOk]++
				return rExpr{fmt.Sprintf("Ok(%s)", g.genLeaf(scope, *t.elem, true).code), precAtom, true}
			}
			g.cov[covResultErr]++
			return rExpr{fmt.Sprintf("Err(%s)", g.genLeaf(scope, *t.errTyp, true).code), precAtom, true}
		}
		g.cov[covOptionSome]++
		g.cov[covResultOkOr]++
		return rExpr{fmt.Sprintf("ok_or(Some(%s), %s)", g.genLeaf(scope, *t.elem, false).code, g.genLeaf(scope, *t.errTyp, false).code), precAtom, true}
	}
	unhandledKind("genLeaf", t.kind)
	return rExpr{}
}

func (g *structGen) genIntExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	switch g.rng.intn(9) {
	case 0, 1:
		ops := []struct {
			op   string
			prec int
		}{{"|", precBitOr}, {"^", precBitXor}, {"&", precBitAnd}}
		ch := ops[g.rng.intn(3)]
		a, b := g.genPair(scope, t, depth-1, hasExp)
		res := rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, ch.prec), ch.op, wrapPrec(b, ch.prec+1)), ch.prec, a.typed || b.typed}
		if g.rng.chance(1, 5) {
			return rExpr{"(" + res.code + ")", precAtom, res.typed}
		}
		return res
	case 2:
		a, b := g.genPair(scope, t, depth-1, hasExp)
		am, bm := fmt.Sprintf("(%s & 7)", wrapPrec(a, precBitAnd)), fmt.Sprintf("(%s & 3)", wrapPrec(b, precBitAnd))
		switch g.rng.intn(5) {
		case 0:
			return rExpr{fmt.Sprintf("%s + %s * 2", am, bm), precAdd, a.typed || b.typed}
		case 1:
			if t.isSignedInt() {
				return rExpr{fmt.Sprintf("%s - %s", am, bm), precAdd, a.typed || b.typed}
			}
			return rExpr{fmt.Sprintf("(%s + 4) - %s", am, bm), precAdd, a.typed || b.typed}
		case 2:
			return rExpr{fmt.Sprintf("%s * %s", am, bm), precMul, a.typed || b.typed}
		case 3:
			return rExpr{fmt.Sprintf("%s / (%s + 1)", am, bm), precMul, a.typed || b.typed}
		default:
			return rExpr{fmt.Sprintf("%s %% (%s + 1)", am, bm), precMul, a.typed || b.typed}
		}
	case 3:
		a := g.genTyped(scope, t, depth-1, hasExp)
		u := g.genExpr(scope, g.randUnsignedType(), depth-1, false)
		switch g.rng.intn(3) {
		case 0:
			return rExpr{fmt.Sprintf("%s >> (%s & %d)", wrapPrec(a, precShift), wrapPrec(u, precBitAnd), t.prim.bits-1), precShift, true}
		case 1:
			return rExpr{fmt.Sprintf("(%s & 3) << (%s & 1)", wrapPrec(a, precBitAnd), wrapPrec(u, precBitAnd)), precShift, true}
		default:
			return rExpr{fmt.Sprintf("wrapping_shl(%s, %s & %d)", a.code, wrapPrec(u, precBitAnd), t.prim.bits-1), precAtom, true}
		}
	case 4, 5:
		switch g.rng.intn(4) {
		case 0:
			a, b := g.genPair(scope, t, depth-1, hasExp)
			return rExpr{fmt.Sprintf("wrapping_add(%s, %s)", a.code, b.code), precAtom, true}
		case 1:
			a, b := g.genPair(scope, t, depth-1, hasExp)
			return rExpr{fmt.Sprintf("wrapping_sub(%s, %s)", a.code, b.code), precAtom, true}
		case 2:
			a, b := g.genPair(scope, t, depth-1, hasExp)
			return rExpr{fmt.Sprintf("wrapping_mul(%s, %s)", a.code, b.code), precAtom, true}
		default:
			return rExpr{fmt.Sprintf("wrapping_neg(%s)", g.genTyped(scope, t, depth-1, hasExp).code), precAtom, true}
		}
	case 6:
		a := g.genTyped(scope, t, depth-1, hasExp)
		if t.isSignedInt() && g.rng.chance(1, 2) {
			return rExpr{fmt.Sprintf("-(%s & 15)", wrapPrec(a, precBitAnd)), precUnary, a.typed}
		}
		return rExpr{"~" + wrapPrec(a, precAtom), precUnary, a.typed}
	case 7:
		if g.rng.chance(1, 3) {
			fe := g.genExpr(scope, genType{kind: gkPrim, prim: floatPrims[g.rng.intn(2)]}, depth-1, false)
			fw := wrapPrec(fe, precCmp+1)
			return rExpr{fmt.Sprintf("%s(select(%s >= 0.0 and %s < 10.0, %s, 1.5))", t.prim.name, fw, fw, fe.code), precAtom, true}
		}
		st := g.randIntType()
		for st.equal(t) {
			st = g.randIntType()
		}
		return rExpr{fmt.Sprintf("%s(%s & 7)", t.prim.name, wrapPrec(g.genExpr(scope, st, depth-1, false), precBitAnd)), precAtom, true}
	}
	return g.genLeaf(scope, t, hasExp)
}

func (g *structGen) genFloatExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	switch g.rng.intn(7) {
	case 0, 1:
		ops := []struct {
			op   string
			prec int
		}{{"+", precAdd}, {"-", precAdd}, {"*", precMul}, {"/", precMul}}
		ch := ops[g.rng.intn(4)]
		a, b := g.genPair(scope, t, depth-1, hasExp)
		res := rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, ch.prec), ch.op, wrapPrec(b, ch.prec+1)), ch.prec, a.typed || b.typed}
		if g.rng.chance(1, 5) {
			return rExpr{"(" + res.code + ")", precAtom, res.typed}
		}
		return res
	case 2:
		a := g.genTyped(scope, t, depth-1, hasExp)
		return rExpr{"-" + wrapPrec(a, precAtom), precUnary, a.typed}
	case 3:
		st := g.randIntType()
		if g.rng.chance(1, 2) {
			st = genType{kind: gkPrim, prim: floatPrims[1]}
			if t.prim.name == "f64" {
				st = genType{kind: gkPrim, prim: floatPrims[0]}
			}
		}
		return rExpr{fmt.Sprintf("%s(%s)", t.prim.name, g.genExpr(scope, st, depth-1, false).code), precAtom, true}
	case 4:
		x := g.genTyped(scope, t, depth-1, hasExp)
		return rExpr{fmt.Sprintf("sqrt(%s)", x.code), precAtom, x.typed}
	case 5:
		if t.prim.name == "f32" {
			vt := g.randVecType()
			a := g.genVecExpr(scope, vt, depth-1, false)
			b := g.genVecExpr(scope, vt, depth-1, false)
			return rExpr{fmt.Sprintf("dot(%s, %s)", a.code, b.code), precAtom, true}
		}
	}
	return g.genLeaf(scope, t, hasExp)
}

func (g *structGen) randSwizzle(srcLen, dstLen int) string {
	b := make([]byte, dstLen)
	for i := range b {
		b[i] = vecFieldNames[g.rng.intn(srcLen)][0]
	}
	// Frequently ensure at least one repeated letter (22.6).
	if dstLen >= 2 && g.rng.chance(2, 3) {
		b[1] = b[0]
	}
	return string(b)
}

func (g *structGen) genVecExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	if depth <= 0 {
		return g.genLeaf(scope, t, hasExp)
	}
	f32 := genType{kind: gkPrim, prim: floatPrims[0]}
	switch g.rng.intn(8) {
	case 0:
		op := []string{"+", "-"}[g.rng.intn(2)]
		a := g.genVecExpr(scope, t, depth-1, false)
		b := g.genVecExpr(scope, t, depth-1, false)
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, precAdd), op, wrapPrec(b, precAdd+1)), precAdd, true}
	case 1:
		a := g.genVecExpr(scope, t, depth-1, false)
		return rExpr{"-" + wrapPrec(a, precAtom), precUnary, true}
	case 2:
		a := g.genVecExpr(scope, t, depth-1, false)
		s := g.genFloatExpr(scope, f32, depth-1, true)
		op := []string{"*", "/"}[g.rng.intn(2)]
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, precMul), op, wrapPrec(s, precMul+1)), precMul, true}
	case 3:
		s := g.genTyped(scope, f32, depth-1, false)
		a := g.genVecExpr(scope, t, depth-1, false)
		return rExpr{fmt.Sprintf("%s * %s", wrapPrec(s, precMul), wrapPrec(a, precMul+1)), precMul, true}
	case 4, 5:
		srcT := g.randVecType()
		v := g.genVecExpr(scope, srcT, depth-1, false)
		sw := g.randSwizzle(srcT.vecLen, t.vecLen)
		return rExpr{fmt.Sprintf("%s.%s", wrapPrec(v, precAtom), sw), precAtom, true}
	case 6:
		if t.vecLen == 3 {
			a := g.genVecExpr(scope, t, depth-1, false)
			b := g.genVecExpr(scope, t, depth-1, false)
			return rExpr{fmt.Sprintf("cross(%s, %s)", a.code, b.code), precAtom, true}
		}
	}
	return g.genLeaf(scope, t, hasExp)
}

func (g *structGen) genBoolExpr(scope []rVar, depth int) rExpr {
	bt := genType{kind: gkPrim, prim: boolPrim}
	switch g.rng.intn(6) {
	case 0, 1:
		op, prec := "and", precAnd
		if g.rng.chance(1, 2) {
			op, prec = "or", precOr
		}
		a, b := g.genExpr(scope, bt, depth-1, true), g.genExpr(scope, bt, depth-1, true)
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, prec), op, wrapPrec(b, prec+1)), prec, true}
	case 2:
		return rExpr{"not " + wrapPrec(g.genExpr(scope, bt, depth-1, true), precNot), precNot, true}
	case 3, 4:
		ct := g.randPrimType()
		op := cmpOps[g.rng.intn(len(cmpOps))]
		if ct.isBool() {
			op = cmpOps[g.rng.intn(2)]
		}
		a, b := g.genExpr(scope, ct, depth-1, false), g.genExpr(scope, ct, depth-1, false)
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, precCmp+1), op, wrapPrec(b, precCmp+1)), precCmp, true}
	}
	return g.genLeaf(scope, bt, true)
}

func (g *structGen) genHeaderCond(scope []rVar, depth int) string {
	g.inHdr = true
	c := g.genExpr(scope, genType{kind: gkPrim, prim: boolPrim}, depth, true).code
	g.inHdr = false
	return c
}

func (g *structGen) emitBlockStmts(scope []rVar, depth, count int, hasRet bool, retTyp genType) []rVar {
	ind := strings.Repeat("    ", depth)
	choices := 11
	if g.hasTagged {
		choices = 13
	}
	defersInBlock := 0
	multiCounted := false
	for i := 0; i < count; i++ {
		pick := g.rng.intn(choices)
		if depth >= 3 && (pick >= 5 && pick <= 8 || pick == 11) {
			pick = g.rng.intn(5)
		}
		switch pick {
		case 0:
			t, vn := g.randValueType(len(g.structs), 1), g.freshVar()
			if g.rng.chance(1, 5) && !g.inLoop && depth <= 2 {
				g.wf("%slet %s: %s\n%sif %s {\n%s    %s = %s\n%s} else {\n%s    %s = %s\n%s}\n",
					ind, vn, g.typeName(t), ind, g.genHeaderCond(scope, 1),
					ind, vn, g.genExpr(scope, t, 1, true).code, ind, ind, vn, g.genExpr(scope, t, 1, true).code, ind)
				scope = append(scope, rVar{name: vn, typ: t})
			} else {
				mut := g.rng.chance(3, 5)
				kw := "let"
				if mut {
					kw = "var"
				}
				g.wf("%s%s %s: %s = %s\n", ind, kw, vn, g.typeName(t), g.genExpr(scope, t, 2, true).code)
				scope = append(scope, rVar{vn, t, mut})
			}
		case 1, 2:
			places := g.collectPlaces(scope, true, nil, 2)
			if len(places) == 0 {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
				continue
			}
			p := places[g.rng.intn(len(places))]
			if (p.typ.isNumeric() || p.typ.isVec()) && g.rng.chance(1, 2) {
				g.emitCompoundAssign(scope, p, ind)
			} else {
				g.wf("%s%s = %s\n", ind, p.code, g.genExpr(scope, p.typ, 2, true).code)
			}
		case 3:
			g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 2, false).code)
		case 4:
			var voids []int
			for j := 0; j < g.curFn; j++ {
				if !g.funcs[j].hasRet {
					voids = append(voids, j)
				}
			}
			if len(voids) > 0 && g.rng.chance(2, 3) {
				g.wf("%s%s\n", ind, g.genCall(scope, voids[g.rng.intn(len(voids))], 1).code)
			} else {
				g.wf("%sassert(clock_ns() >= 0)\n", ind)
			}
		case 5:
			g.wf("%sif %s {\n", ind, g.genHeaderCond(scope, 2))
			g.emitBlockStmts(scope, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			if g.rng.chance(1, 2) {
				g.wf("%s} else if %s {\n", ind, g.genHeaderCond(scope, 1))
				g.emitBlockStmts(scope, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			}
			if g.rng.chance(2, 3) {
				g.wf("%s} else {\n", ind)
				g.emitBlockStmts(scope, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			}
			g.wf("%s}\n", ind)
		case 6:
			lv, lt := g.freshVar(), g.randIntType()
			lo := g.rng.intn(2)
			hi := lo + 1 + g.rng.intn(3)
			if lt.prim.name == "i64" {
				g.wf("%sfor %s in %d..%d {\n", ind, lv, lo, hi)
			} else {
				g.wf("%sfor %s in %s(%d)..%d {\n", ind, lv, lt.prim.name, lo, hi)
			}
			prev := g.inLoop
			g.inLoop = true
			g.emitBlockStmts(append(append([]rVar{}, scope...), rVar{name: lv, typ: lt}), depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			g.inLoop = prev
			g.wf("%s}\n", ind)
		case 7:
			cnt, lim := g.freshVar(), 1+g.rng.intn(3)
			g.wf("%svar %s: i64 = 0\n", ind, cnt)
			prev := g.inLoop
			g.inLoop = true
			ls := append(append([]rVar{}, scope...), rVar{name: cnt, typ: genType{kind: gkPrim, prim: intPrims[3]}})
			if g.rng.chance(1, 2) {
				g.wf("%sfor %s < %d {\n%s    %s += 1\n", ind, cnt, lim, ind, cnt)
			} else {
				g.wf("%sfor {\n%s    %s += 1\n%s    if %s > %d {\n%s        break\n%s    }\n", ind, ind, cnt, ind, cnt, lim, ind, ind)
			}
			g.emitBlockStmts(ls, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			g.inLoop = prev
			g.wf("%s}\n", ind)
		case 8:
			if g.inLoop {
				kw := []string{"continue", "break"}[g.rng.intn(2)]
				g.wf("%sif %s {\n%s    %s\n%s}\n", ind, g.genHeaderCond(scope, 1), ind, kw, ind)
			} else {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
			}
		case 9:
			if hasRet || g.curFn < len(g.funcs) {
				c := g.genHeaderCond(scope, 1)
				if hasRet {
					g.wf("%sif %s {\n%s    return %s\n%s}\n", ind, c, ind, g.genExpr(scope, retTyp, 1, true).code, ind)
				} else {
					g.wf("%sif %s {\n%s    return\n%s}\n", ind, c, ind, ind)
				}
			} else {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
			}
		case 10:
			g.emitDeferStmt(scope, ind, depth, &defersInBlock, &multiCounted)
		case 11:
			var tagged []placeCand
			for _, p := range g.collectPlaces(scope, false, nil, 1) {
				if p.typ.isTagged() {
					tagged = append(tagged, p)
				}
			}
			if len(tagged) > 0 && g.rng.chance(2, 3) {
				p := tagged[g.rng.intn(len(tagged))]
				g.emitMatchStmt(scope, p.typ, p.typ.placeAsValue(p.code, g.structs, g.unions...), ind, depth, hasRet, retTyp)
			} else {
				t := g.randTaggedType()
				g.emitMatchStmt(scope, t, g.genExpr(scope, t, 1, false).code, ind, depth, hasRet, retTyp)
			}
		case 12:
			if hasRet && (retTyp.kind == gkOption || retTyp.kind == gkResult) {
				scope = g.emitTryStmt(scope, ind, retTyp)
			} else {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
			}
		}
	}
	return scope
}

func (g *structGen) taggedArms(t genType) []genCase {
	switch t.kind {
	case gkUnion:
		u := g.unions[t.unionIdx]
		arms := make([]genCase, len(u.cases))
		for i, c := range u.cases {
			arms[i] = genCase{name: u.name + "." + c.name, hasPayload: c.hasPayload, payload: c.payload}
		}
		return arms
	case gkOption:
		return []genCase{{name: "Some", hasPayload: true, payload: *t.elem}, {name: "None"}}
	case gkResult:
		return []genCase{{name: "Ok", hasPayload: true, payload: *t.elem}, {name: "Err", hasPayload: true, payload: *t.errTyp}}
	default:
		unhandledKind("taggedArms", t.kind)
		return nil
	}
}

func (g *structGen) emitUseValue(expr string, t genType, ind string) {
	switch t.kind {
	case gkPrim:
		g.wf("%sprint(%s)\n", ind, expr)
	case gkVec:
		for i := 0; i < t.vecLen; i++ {
			g.wf("%sprint(%s.%s)\n", ind, expr, vecFieldNames[i])
		}
	case gkArray, gkSoaArray:
		if t.arrLen == 0 {
			g.wf("%sprint(%s.len)\n", ind, expr)
		} else {
			g.emitUseValue(expr+"[0]", *t.elem, ind)
		}
	case gkStruct:
		f := g.structs[t.structIdx].fields[0]
		g.emitUseValue(expr+"."+f.name, f.typ, ind)
	case gkUnion, gkOption, gkResult:
		g.wf("%smatch %s {\n", ind, t.placeAsValue(expr, g.structs, g.unions...))
		armInd, bodyInd := ind+"    ", ind+"        "
		for idx, arm := range g.taggedArms(t) {
			if !arm.hasPayload {
				g.wf("%s%s {\n%sprint(%d)\n%s}\n", armInd, arm.name, bodyInd, idx, armInd)
				continue
			}
			vn := g.freshVar()
			g.wf("%s%s(%s) {\n%sprint(%d)\n", armInd, arm.name, vn, bodyInd, idx)
			g.emitUseValue(vn, arm.payload, bodyInd)
			g.wf("%s}\n", armInd)
		}
		g.wf("%s}\n", ind)
	default:
		unhandledKind("emitUseValue", t.kind)
	}
}

func (g *structGen) emitMatchStmt(scope []rVar, target genType, scrutinee, ind string, depth int, hasRet bool, retTyp genType) {
	switch target.kind {
	case gkUnion:
		g.cov[covMatchUnion]++
	case gkOption:
		g.cov[covMatchOption]++
	case gkResult:
		g.cov[covMatchResult]++
	default:
		unhandledKind("emitMatchStmt", target.kind)
	}
	arms := g.taggedArms(target)
	if g.rng.chance(1, 2) {
		for l, r := 0, len(arms)-1; l < r; l, r = l+1, r-1 {
			arms[l], arms[r] = arms[r], arms[l]
		}
	}
	g.wf("%smatch %s {\n", ind, scrutinee)
	armInd, bodyInd := ind+"    ", ind+"        "
	for idx, arm := range arms {
		if !arm.hasPayload {
			if g.rng.chance(1, 3) {
				g.wf("%s%s {}\n", armInd, arm.name)
			} else {
				g.wf("%s%s {\n%sprint(%d)\n%s}\n", armInd, arm.name, bodyInd, idx, armInd)
			}
			continue
		}
		pv := g.freshVar()
		if g.rng.chance(3, 5) {
			g.cov[covMatchArmUsed]++
			g.wf("%s%s(%s) {\n", armInd, arm.name, pv)
			g.emitUseValue(pv, arm.payload, bodyInd)
			if depth < 2 && g.rng.chance(1, 2) {
				g.emitBlockStmts(append(append([]rVar{}, scope...), rVar{name: pv, typ: arm.payload}), depth+2, 1, hasRet, retTyp)
			}
			g.wf("%s}\n", armInd)
		} else {
			g.cov[covMatchArmIgnored]++
			if g.rng.chance(1, 3) {
				g.wf("%s%s(%s) {}\n", armInd, arm.name, pv)
			} else {
				g.wf("%s%s(%s) {\n%sprint(%d)\n%s}\n", armInd, arm.name, pv, bodyInd, idx+10, armInd)
			}
		}
	}
	g.wf("%s}\n", ind)
}

func (g *structGen) emitTryStmt(scope []rVar, ind string, retTyp genType) []rVar {
	var optFns, resFns []int
	for i := 0; i < g.curFn; i++ {
		if fn := g.funcs[i]; fn.hasRet {
			if fn.retTyp.kind == gkOption {
				optFns = append(optFns, i)
			} else if retTyp.kind == gkResult && fn.retTyp.kind == gkResult && fn.retTyp.errTyp.equal(*retTyp.errTyp) {
				resFns = append(resFns, i)
			}
		}
	}
	vn := g.freshVar()
	var expr string
	var okT genType
	switch retTyp.kind {
	case gkOption:
		var optPlaces []placeCand
		for _, p := range g.collectPlaces(scope, false, nil, 1) {
			if p.typ.kind == gkOption {
				optPlaces = append(optPlaces, p)
			}
		}
		switch {
		case len(optFns) > 0 && (len(optPlaces) == 0 || g.rng.chance(2, 3)):
			fi := optFns[g.rng.intn(len(optFns))]
			expr, okT = g.genCall(scope, fi, 1).code, *g.funcs[fi].retTyp.elem
		case len(optPlaces) > 0:
			p := optPlaces[g.rng.intn(len(optPlaces))]
			expr, okT = p.typ.placeAsValue(p.code, g.structs, g.unions...), *p.typ.elem
		default:
			okT = g.randTaggedPayloadType()
			g.cov[covOptionSome]++
			expr = fmt.Sprintf("Some(%s)", g.genTyped(scope, okT, 1, false).code)
		}
		g.cov[covTryOption]++
	case gkResult:
		errT := *retTyp.errTyp
		switch {
		case len(resFns) > 0 && (len(optFns) == 0 || g.rng.chance(1, 2)):
			fi := resFns[g.rng.intn(len(resFns))]
			expr, okT = g.genCall(scope, fi, 1).code, *g.funcs[fi].retTyp.elem
		case len(optFns) > 0:
			fi := optFns[g.rng.intn(len(optFns))]
			g.cov[covResultOkOr]++
			expr, okT = fmt.Sprintf("ok_or(%s, %s)", g.genCall(scope, fi, 1).code, g.genTyped(scope, errT, 1, false).code), *g.funcs[fi].retTyp.elem
		default:
			okT = g.randTaggedPayloadType()
			g.cov[covOptionSome]++
			g.cov[covResultOkOr]++
			expr = fmt.Sprintf("ok_or(Some(%s), %s)", g.genTyped(scope, okT, 1, false).code, g.genTyped(scope, errT, 1, false).code)
		}
		g.cov[covTryResult]++
	default:
		unhandledKind("emitTryStmt", retTyp.kind)
		return scope
	}
	g.wf("%slet %s: %s = %s?\n", ind, vn, g.typeName(okT), expr)
	g.emitUseValue(vn, okT, ind)
	return append(scope, rVar{name: vn, typ: okT})
}

func (g *structGen) emitCompoundAssign(scope []rVar, p placeCand, ind string) {
	if p.typ.isVec() {
		f32 := genType{kind: gkPrim, prim: floatPrims[0]}
		switch g.rng.intn(4) {
		case 0:
			g.wf("%s%s += %s\n", ind, p.code, g.genVecExpr(scope, p.typ, 1, true).code)
		case 1:
			g.wf("%s%s -= %s\n", ind, p.code, g.genVecExpr(scope, p.typ, 1, true).code)
		case 2:
			g.wf("%s%s *= %s\n", ind, p.code, g.genFloatExpr(scope, f32, 1, true).code)
		default:
			g.wf("%s%s /= %s\n", ind, p.code, g.genFloatExpr(scope, f32, 1, true).code)
		}
		return
	}
	if p.typ.isFloat() {
		g.wf("%s%s %s %s\n", ind, p.code, []string{"+=", "-=", "*=", "/="}[g.rng.intn(4)], g.genExpr(scope, p.typ, 1, true).code)
		return
	}
	switch g.rng.intn(7) {
	case 0:
		g.wf("%s%s %s %s\n", ind, p.code, []string{"&=", "|=", "^="}[g.rng.intn(3)], g.genExpr(scope, p.typ, 1, true).code)
	case 1:
		g.wf("%s%s >>= %d\n", ind, p.code, g.rng.intn(p.typ.prim.bits))
	case 2:
		g.wf("%s%s &= 7\n%s%s += %d\n", ind, p.code, ind, p.code, 1+g.rng.intn(5))
	case 3:
		g.wf("%s%s &= 7\n%s%s *= 2\n", ind, p.code, ind, p.code)
	case 4:
		g.wf("%s%s &= 7\n%s%s += 4\n%s%s -= %d\n", ind, p.code, ind, p.code, ind, p.code, 1+g.rng.intn(3))
	case 5:
		g.wf("%s%s &= 7\n%s%s <<= 1\n", ind, p.code, ind, p.code)
	default:
		g.wf("%s%s %s %d\n", ind, p.code, []string{"/=", "%="}[g.rng.intn(2)], 1+g.rng.intn(4))
	}
}

func (g *structGen) recordDefer(depth int, defersInBlock *int, multiCounted *bool) {
	switch {
	case g.inLoop:
		g.cov[covDeferLoop]++
	case depth == 1:
		g.cov[covDeferFn]++
	default:
		g.cov[covDeferBlock]++
	}
	*defersInBlock++
	if *defersInBlock >= 2 && !*multiCounted {
		*multiCounted = true
		g.cov[covDeferMulti]++
	}
}

func (g *structGen) emitOneDeferCall(scope []rVar, ind string) {
	var voids []int
	for j := 0; j < g.curFn; j++ {
		if !g.funcs[j].hasRet {
			voids = append(voids, j)
		}
	}
	if len(voids) > 0 && g.rng.chance(1, 2) {
		g.wf("%sdefer %s\n", ind, g.genCall(scope, voids[g.rng.intn(len(voids))], 1).code)
		g.cov[covDeferUserFn]++
		return
	}
	if g.rng.chance(1, 5) {
		g.wf("%sdefer assert(clock_ns() >= 0)\n", ind)
		return
	}
	g.wf("%sdefer print(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
}

func (g *structGen) emitDeferStmt(scope []rVar, ind string, depth int, defersInBlock *int, multiCounted *bool) {
	var mutPrims []rVar
	for _, v := range scope {
		if v.mutable && v.typ.kind == gkPrim {
			mutPrims = append(mutPrims, v)
		}
	}
	if len(mutPrims) > 0 && g.rng.chance(1, 2) {
		mv := mutPrims[g.rng.intn(len(mutPrims))]
		g.wf("%sdefer print(%s)\n", ind, mv.name)
		g.recordDefer(depth, defersInBlock, multiCounted)
		switch {
		case mv.typ.isInt():
			g.wf("%s%s = wrapping_add(%s, 1)\n", ind, mv.name, mv.name)
		case mv.typ.isBool():
			g.wf("%s%s = not %s\n", ind, mv.name, mv.name)
		default:
			g.wf("%s%s += 1.5\n", ind, mv.name)
		}
		g.cov[covDeferLateArg]++
	} else {
		g.emitOneDeferCall(scope, ind)
		g.recordDefer(depth, defersInBlock, multiCounted)
	}
	if g.rng.chance(1, 2) {
		g.emitOneDeferCall(scope, ind)
		g.recordDefer(depth, defersInBlock, multiCounted)
	}
}

func (g *structGen) emitFailAssertFn() {
	g.wf(`fn fail_assert(x: i64) {
    defer print(88888)
    print(x)
    assert(x < 0)
    print(77777)
}

`)
	g.cov[covDeferFn]++
}

func (g *structGen) emitFailAssertMain(scope []rVar) {
	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	g.wf("    print(%d)\n", 100+g.rng.intn(900))
	g.cov[covFailAssert]++
	if g.failAssertInFn {
		g.wf("    fail_assert(%d)\n", 1+g.rng.intn(10))
		return
	}
	var intVars []rVar
	for _, v := range scope {
		if v.typ.isInt() {
			intVars = append(intVars, v)
		}
	}
	switch g.rng.intn(4) {
	case 0:
		g.wf("    assert(false)\n")
	case 1:
		g.wf("    assert(clock_ns() < 0)\n")
	case 2:
		if len(intVars) > 0 {
			v := intVars[g.rng.intn(len(intVars))]
			g.wf("    assert((%s & 7) > 7)\n", v.name)
			return
		}
		g.wf("    assert(false)\n")
	default:
		if len(intVars) > 0 {
			v := intVars[g.rng.intn(len(intVars))]
			g.wf("    assert(%s != %s)\n", v.name, v.name)
			return
		}
		g.wf("    assert(clock_ns() < 0)\n")
	}
}

func (g *structGen) emitRecFinFns() {
	g.recFinShape = g.rng.intn(3)
	switch g.recFinShape {
	case 0:
		g.wf(`fn rec_fin(n: i64, acc: i64) -> i64 {
    if n <= 0 {
        return acc
    }
    let step: i64 = wrapping_add(acc, n & 7)
    return rec_fin(n - 1, step)
}

`)
	case 1:
		g.wf(`fn rec_fin(n: i64) -> i64 {
    let pad: [256]i64 = zeroed()
    if n <= 0 {
        return pad[0]
    }
    return wrapping_add(rec_fin(n - 1), pad[0] + 1)
}

`)
	default:
		g.wf(`fn rec_fin_a(n: i64, acc: i64) -> i64 {
    if n <= 0 {
        return acc
    }
    return rec_fin_b(n - 1, wrapping_add(acc, 1))
}

fn rec_fin_b(n: i64, acc: i64) -> i64 {
    if n <= 0 {
        return acc
    }
    return rec_fin_a(n - 1, wrapping_add(acc, 2))
}

`)
	}
}

// recFinMarker is the line that a program prints right before the result of its
// finite recursion.
const recFinMarker = "rec_fin_result"

func (g *structGen) emitRecFinCall() {
	g.wf("    print(\"%s\")\n", recFinMarker)
	var want int64
	switch g.recFinShape {
	case 0:
		depth := 500 + g.rng.intn(1500)
		for k := int64(depth); k > 0; k-- {
			want += k & 7
		}
		g.wf("    print(rec_fin(%d, 0))\n", depth)
	case 1:
		depth := 200 + g.rng.intn(400)
		want = int64(depth)
		g.wf("    print(rec_fin(%d))\n", depth)
	default:
		depth := 400 + g.rng.intn(800)
		want = int64((depth+1)/2 + (depth/2)*2)
		g.wf("    print(rec_fin_a(%d, 0))\n", depth)
	}
	g.recFinWant = want
	g.cov[covRecFinite]++
}

func (g *structGen) emitRecOvfFns() {
	g.recOvfShape = g.rng.intn(3)
	padLens := []int{1024, 2048, 4096}
	padLen := padLens[g.rng.intn(len(padLens))]
	switch g.recOvfShape {
	case 0:
		g.wf(`fn rec_ovf(n: i64) {
    let pad: [%d]i64 = zeroed()
    print(n + pad[0])
    rec_ovf(n + 1)
}

`, padLen)
	case 1:
		g.wf(`fn rec_ovf(n: i64) -> i64 {
    let pad: [%d]i64 = zeroed()
    print(n + pad[0])
    if n <= 0 {
        return 0
    }
    return wrapping_add(rec_ovf(n - 1), 1)
}

`, padLen)
	default:
		padLen2 := padLens[g.rng.intn(len(padLens))]
		g.wf(`fn rec_ovf_a(n: i64) {
    let pad: [%d]i64 = zeroed()
    let tag: i32 = i32(n & 7)
    print(n + pad[0] + i64(tag))
    rec_ovf_b(n + 1)
}

fn rec_ovf_b(n: i64) {
    let pad: [%d]i64 = zeroed()
    print(n + pad[0])
    rec_ovf_a(n + 1)
}

`, padLen, padLen2)
	}
}

func (g *structGen) emitRecOvfCall() {
	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	g.cov[covRecOverflow]++
	switch g.recOvfShape {
	case 0:
		g.wf("    rec_ovf(0)\n")
	case 1:
		g.wf("    print(rec_ovf(10000))\n")
	default:
		g.wf("    rec_ovf_a(0)\n")
	}
}

func (g *structGen) emitPoolStructDecl() {
	g.cov[covPoolStructDecl]++
	g.wf(`struct PWorld {
    items: Pool[%s]
    nums: Pool[%s]
    tag: i64
    active: bool
}

`, g.typeName(g.poolStructElemType), g.typeName(g.poolScalarType))
}

func (g *structGen) emitPoolHelpers() {
	sT := g.typeName(g.poolScalarType)
	stT := g.typeName(g.poolStructElemType)
	valExpr := g.poolStructElemType.placeAsValue("v", g.structs, g.unions...)
	g.wf(`fn pool_read_s(rows: ref []%s) -> i64 {
    var total: i64 = rows.len
    for i in 0..rows.len {
        print(rows[i])
        total += 1
    }
    return total
}

fn pool_touch_st(rows: mut []%s, v: %s) {
    if rows.len > 0 {
        rows[0] = %s
    }
}

fn pool_read_st(rows: ref []%s) -> i64 {
`, sT, stT, stT, valExpr, stT)
	g.emitPrintAll("rows", g.poolStructElemType, false, "    ")
	g.wf(`    return rows.len
}

fn pworld_step(w: mut PWorld, v: %s) {
    w.tag += 1
    if w.nums.rows.len < 3 {
        let h = insert(mut w.nums, v)
        match get(w.nums, h) {
            Some(x) {
                print(x)
            }
            None {}
        }
    }
    for i in 0..w.nums.rows.len {
        let h = handle_at(w.nums, i)
        match set(mut w.nums, h, v) {
            Some(prev) {
                print(prev)
            }
            None {}
        }
    }
}

fn pworld_peek(w: ref PWorld) {
    print(w.tag)
    print(w.items.rows.len)
    print(pool_read_s(w.nums.rows))
}

`, sT)
}

func (g *structGen) distinctLitPair(t genType) (string, string) {
	switch t.kind {
	case gkPrim:
		switch {
		case t.prim.name == "bool":
			return "false", "true"
		case t.prim.isFloat:
			return "1.0", "2.0"
		default:
			return "1", "2"
		}
	case gkVec:
		var fa, fb []string
		for i := 0; i < t.vecLen; i++ {
			fa = append(fa, fmt.Sprintf("%s: %d.0", vecFieldNames[i], i+1))
			fb = append(fb, fmt.Sprintf("%s: %d.0", vecFieldNames[i], i+5))
		}
		return fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(fa, ", ")),
			fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(fb, ", "))
	case gkArray, gkSoaArray:
		a, b := g.distinctLitPair(*t.elem)
		return fmt.Sprintf("filled(%s)", a), fmt.Sprintf("filled(%s)", b)
	case gkStruct:
		s := g.structs[t.structIdx]
		var fa, fb []string
		for _, f := range s.fields {
			a, b := g.distinctLitPair(f.typ)
			fa = append(fa, fmt.Sprintf("%s: %s", f.name, a))
			fb = append(fb, fmt.Sprintf("%s: %s", f.name, b))
		}
		return fmt.Sprintf("%s{%s}", s.name, strings.Join(fa, ", ")),
			fmt.Sprintf("%s{%s}", s.name, strings.Join(fb, ", "))
	default:
		unhandledKind("distinctLitPair", t.kind)
		return "", ""
	}
}

func (g *structGen) emitPoolMatchOpt(expr string, elemT genType, ind string) {
	pv := g.freshVar()
	g.cov[covMatchOption]++
	g.cov[covMatchArmUsed]++
	g.wf("%smatch %s {\n%s    Some(%s) {\n%s        print(\"some\")\n", ind, expr, ind, pv, ind)
	g.emitUseValue(pv, elemT, ind+"        ")
	g.wf("%s    }\n%s    None {\n%s        print(\"none\")\n%s    }\n%s}\n", ind, ind, ind, ind, ind)
}

const (
	poolArenaMargin = 256
	arenaBudgetMax  = 1 << 30 // 1 GiB (11.6)
)

type poolAllocReq struct {
	elem genType
	capN int
}

func (g *structGen) poolArenaCap(reqs ...poolAllocReq) int64 {
	var used int64
	for _, req := range reqs {
		sz, _ := req.elem.layout(g.structs, g.unions...)
		used = poolArenaStep(used, sz, int64(req.capN))
	}
	capBytes := used + poolArenaMargin
	if capBytes > arenaBudgetMax {
		panic(fmt.Sprintf("pool arena capacity %d exceeds 1 GiB limit (11.6)", capBytes))
	}
	return capBytes
}

func (g *structGen) emitPoolMain(scope []rVar) {
	ar := g.freshVar()
	sT := g.poolScalarType
	stT := g.poolStructElemType
	sName := g.typeName(sT)
	stName := g.typeName(stT)
	ind := "        "

	capS := 3 + g.rng.intn(3)
	capSt := 3 + g.rng.intn(3)
	capW := 4 + g.rng.intn(2)
	arCap := g.poolArenaCap(
		poolAllocReq{sT, capS},
		poolAllocReq{stT, capSt},
		poolAllocReq{stT, capW},
		poolAllocReq{sT, capW},
	)
	g.wf("    arena %s(%d) {\n", ar, arCap)

	// 1. Standalone scalar pool
	sv0, sv1 := g.distinctLitPair(sT)
	stv0, stv1 := g.distinctLitPair(stT)
	ps := g.freshVar()
	g.cov[covPoolScalar]++
	g.wf("%svar %s: Pool[%s] = alloc_pool(mut %s, %d)\n", ind, ps, sName, ar, capS)

	h0, h1 := g.freshVar(), g.freshVar()
	g.wf("%slet %s = insert(mut %s, %s)\n", ind, h0, ps, g.genExpr(scope, sT, 1, true).code)
	g.wf("%slet %s = insert(mut %s, %s)\n", ind, h1, ps, g.genExpr(scope, sT, 1, true).code)
	g.cov[covPoolInsert] += 2
	g.cov[covPoolHandleLocal] += 2

	hs := g.freshVar()
	g.wf("%svar %s: [3]Handle[%s] = zeroed()\n", ind, hs, sName)
	g.wf("%s%s[0] = %s\n%s%s[1] = %s\n", ind, hs, h0, ind, hs, h1)
	g.cov[covPoolHandleArray]++

	ha := g.freshVar()
	g.wf("%slet %s = handle_at(%s, 0)\n", ind, ha, ps)
	g.wf("%sprint(%s == %s[0])\n%sprint(%s[0] != %s[2])\n", ind, ha, hs, ind, hs, hs)
	g.cov[covPoolHandleAt]++

	// get live handle and stale zeroed handle
	g.cov[covPoolGet] += 2
	g.cov[covPoolStale]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", ps, hs), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[2])", ps, hs), sT, ind)

	// set live handle
	g.cov[covPoolSet]++
	nv := g.distinctExpr(ps+".rows[1]", sT, scope, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("set(mut %s, %s[1], %s)", ps, hs, nv), sT, ind)

	// iterate over rows (20.1), including parenthesized forms and slice arg
	li := g.freshVar()
	g.cov[covPoolRowsIter]++
	g.wf("%sfor %s in 0..%s.rows.len {\n", ind, li, ps)
	g.wf("%s    print(%s.rows[%s])\n", ind, ps, li)
	row := fmt.Sprintf("%s.rows[%s]", ps, li)
	nr := g.distinctExpr(row, sT, scope, ind+"    ")
	g.wf("%s    %s = %s\n", ind, row, nr)
	g.wf("%s}\n", ind)
	g.wf("%sif (%s.rows).len > 0 {\n%s    print((%s.rows)[0])\n%s}\n", ind, ps, ind, ps, ind)
	g.cov[covPoolRowsSlice]++
	if g.rng.chance(1, 2) {
		g.wf("%sprint(pool_read_s((%s.rows)))\n", ind, ps)
	} else {
		g.wf("%sprint(pool_read_s(%s.rows))\n", ind, ps)
	}

	// Give rows distinct values before removing row 0, then verify moved row
	// value, handle_at(ps, 0), and get(ps, old moved handle) right after removal.
	g.wf("%s%s.rows[0] = select(%s.rows[0] == %s, %s, %s)\n", ind, ps, ps, sv0, sv1, sv0)
	if sT.isBool() {
		g.wf("%s%s.rows[1] = not %s.rows[0]\n", ind, ps, ps)
	} else {
		// A value that is neither that of row 0 nor the old one of row 1.
		sv2 := "3"
		if sT.prim.isFloat {
			sv2 = "3.0"
		}
		free := func(v string) string {
			return fmt.Sprintf("%s.rows[0] != %s and %s.rows[1] != %s", ps, v, ps, v)
		}
		g.wf("%s%s.rows[1] = select(%s, %s, select(%s, %s, %s))\n", ind, ps, free(sv0), sv0, free(sv1), sv1, sv2)
	}
	g.cov[covPoolRemove]++
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s, %s[0])", ps, hs), sT, ind)
	g.wf("%sprint(%s.rows.len)\n%sprint(handle_at(%s, 0) == %s[1])\n%sprint(%s.rows[0])\n", ind, ps, ind, ps, hs, ind, ps)
	g.cov[covPoolHandleAt]++
	g.cov[covPoolGet]++
	// The old bytes of the moved row still hold its value, so only a new value
	// shows that the handle finds the row's new place.
	g.wf("%s%s.rows[0] = select(%s.rows[0] == %s, %s, %s)\n", ind, ps, ps, sv0, sv1, sv0)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[1])", ps, hs), sT, ind)
	g.cov[covPoolGet]++
	g.cov[covPoolSet]++
	g.cov[covPoolRemove]++
	g.cov[covPoolStale]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", ps, hs), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("set(mut %s, %s[0], %s)", ps, hs, g.genExpr(scope, sT, 1, true).code), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s, %s[0])", ps, hs), sT, ind)

	h2 := g.freshVar()
	g.wf("%slet %s = insert(mut %s, %s)\n", ind, h2, ps, g.genExpr(scope, sT, 1, true).code)
	g.wf("%sprint(%s != %s[0])\n", ind, h2, hs)
	g.wf("%sprint(pool_read_s(%s.rows))\n", ind, ps)
	g.cov[covPoolInsert]++
	g.cov[covPoolHandleLocal]++
	g.cov[covPoolRowsSlice]++
	g.cov[covPoolGet] += 2
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s)", ps, h2), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", ps, hs), sT, ind)

	// 2. Standalone struct pool
	pst := g.freshVar()
	g.cov[covPoolStructElem]++
	g.wf("%svar %s: Pool[%s] = alloc_pool(mut %s, %d)\n", ind, pst, stName, ar, capSt)

	hst := g.freshVar()
	g.wf("%svar %s: [2]Handle[%s] = zeroed()\n", ind, hst, stName)
	g.wf("%s%s[0] = insert(mut %s, %s)\n", ind, hst, pst, g.genExpr(scope, stT, 1, true).code)
	g.wf("%s%s[1] = insert(mut %s, %s)\n", ind, hst, pst, stv1)
	g.cov[covPoolHandleArray]++
	g.cov[covPoolInsert] += 2

	g.cov[covPoolGet]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", pst, hst), stT, ind)
	g.cov[covPoolSet]++
	g.emitPoolMatchOpt(fmt.Sprintf("set(mut %s, %s[1], %s)", pst, hst, stv0), stT, ind)

	g.cov[covPoolRowsIter]++
	g.emitPrintAll(pst+".rows", stT, false, ind)
	g.cov[covPoolRowsSlice] += 2
	g.wf("%spool_touch_st(mut %s.rows, %s)\n", ind, pst, stv1)
	g.wf("%sprint(pool_read_st(%s.rows))\n", ind, pst)

	// Two distinct rows, so that remove shows which one it takes.
	g.wf("%s%s.rows[0] = %s\n%s%s.rows[1] = %s\n", ind, pst, stv0, ind, pst, stv1)
	g.cov[covPoolRemove]++
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s, %s[0])", pst, hst), stT, ind)
	g.cov[covPoolHandleAt]++
	g.wf("%sprint(handle_at(%s, 0) == %s[1])\n", ind, pst, hst)
	g.emitPrintAll(pst+".rows", stT, false, ind)
	g.cov[covPoolGet]++
	g.wf("%s%s.rows[0] = %s\n", ind, pst, stv0)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[1])", pst, hst), stT, ind)

	// 3. Pool struct PWorld (5.9, 20.2)
	pw := g.freshVar()
	tagInit := g.rng.intn(10)
	if g.rng.chance(1, 2) {
		g.cov[covPoolStructParen]++
		g.wf("%svar %s = (PWorld{items: alloc_pool(mut %s, %d), nums: alloc_pool(mut %s, %d), tag: %d, active: true})\n",
			ind, pw, ar, capW, ar, capW, tagInit)
	} else {
		g.cov[covPoolStructInit]++
		g.wf("%svar %s: PWorld = PWorld{items: alloc_pool(mut %s, %d), nums: alloc_pool(mut %s, %d), tag: %d, active: false}\n",
			ind, pw, ar, capW, ar, capW, tagInit)
	}
	wh0, wh1 := g.freshVar(), g.freshVar()
	g.wf("%slet %s = insert(mut %s.items, %s)\n", ind, wh0, pw, g.genExpr(scope, stT, 1, true).code)
	g.wf("%slet %s = insert(mut %s.nums, %s)\n", ind, wh1, pw, g.genExpr(scope, sT, 1, true).code)
	g.cov[covPoolInsert] += 2
	g.cov[covPoolHandleLocal] += 2

	// Cross-pool stale handle (wrong pool id): h0 and wh1 are both the first
	// insertion of their pools before any removal, so slot and generation match.
	g.cov[covPoolGet] += 2
	g.cov[covPoolStale]++
	g.cov[covMatchOption]++
	g.cov[covMatchArmIgnored]++
	cpv := g.freshVar()
	g.wf("%smatch get(%s.nums, %s) {\n%s    Some(%s) {\n%s        print(\"cross_some\")\n%s    }\n%s    None {\n%s        print(\"cross_none\")\n%s    }\n%s}\n",
		ind, pw, h0, ind, cpv, ind, ind, ind, ind, ind, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s.items, %s)", pw, wh0), stT, ind)

	pv := g.distinctExpr(pw+".nums.rows[0]", sT, scope, ind)
	g.wf("%spworld_step(mut %s, %s)\n", ind, pw, pv)
	g.wf("%spworld_peek(%s)\n", ind, pw)
	g.wf("%spool_touch_st(mut %s.items.rows, %s)\n", ind, pw, stv1)
	g.wf("%sprint(pool_read_st(%s.items.rows))\n", ind, pw)
	g.cov[covPoolRowsSlice] += 2

	li3 := g.freshVar()
	g.cov[covPoolRowsIter]++
	g.wf("%sfor %s in 0..%s.items.rows.len {\n", ind, li3, pw)
	lh := g.freshVar()
	g.wf("%s    let %s = handle_at(%s.items, %s)\n", ind, lh, pw, li3)
	g.cov[covPoolHandleAt]++
	g.cov[covPoolGet]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s.items, %s)", pw, lh), stT, ind+"    ")
	g.wf("%s}\n", ind)

	g.cov[covPoolRemove]++
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s.nums, %s)", pw, wh1), sT, ind)
	g.cov[covPoolGet]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s.nums, %s)", pw, wh1), sT, ind)

	g.wf("    }\n")
}

func (g *structGen) emitPoolHazardMain(scope []rVar) {
	ar := g.freshVar()
	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	switch g.poolHazard {
	case 0: // R0506: insert into a full pool
		g.cov[covPoolStopFull]++
		capN := g.rng.intn(3)
		if g.rng.chance(1, 2) {
			arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, capN})
			g.wf("    arena %s(%d) {\n", ar, arCap)
			p := g.freshVar()
			g.cov[covPoolScalar]++
			g.wf("        var %s: Pool[%s] = alloc_pool(mut %s, %d)\n", p, g.typeName(g.poolScalarType), ar, capN)
			for i := 0; i < capN; i++ {
				h := g.freshVar()
				g.wf("        let %s = insert(mut %s, %s)\n", h, p, g.genExpr(scope, g.poolScalarType, 1, true).code)
				g.cov[covPoolInsert]++
				g.cov[covPoolHandleLocal]++
			}
			hOver := g.freshVar()
			g.recordStopLine(fmt.Sprintf("        let %s = insert(mut %s, %s)\n", hOver, p, g.genExpr(scope, g.poolScalarType, 1, true).code), "insert")
			g.wf("        print(%s == %s)\n", hOver, hOver)
		} else {
			arCap := g.poolArenaCap(
				poolAllocReq{g.poolStructElemType, capN},
				poolAllocReq{g.poolScalarType, 2},
			)
			g.wf("    arena %s(%d) {\n", ar, arCap)
			pw := g.freshVar()
			g.cov[covPoolStructInit]++
			g.cov[covPoolStructElem]++
			g.cov[covPoolScalar]++
			g.wf("        var %s: PWorld = PWorld{items: alloc_pool(mut %s, %d), nums: alloc_pool(mut %s, 2), tag: 0, active: true}\n", pw, ar, capN, ar)
			for i := 0; i < capN; i++ {
				h := g.freshVar()
				g.wf("        let %s = insert(mut %s.items, %s)\n", h, pw, g.genExpr(scope, g.poolStructElemType, 1, true).code)
				g.cov[covPoolInsert]++
				g.cov[covPoolHandleLocal]++
			}
			hOver := g.freshVar()
			g.recordStopLine(fmt.Sprintf("        let %s = insert(mut %s.items, %s)\n", hOver, pw, g.genExpr(scope, g.poolStructElemType, 1, true).code), "insert")
			g.wf("        print(%s == %s)\n", hOver, hOver)
		}
		g.wf("    }\n")
	case 1: // R0201: handle_at out of range
		g.cov[covPoolStopHandleAt]++
		arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, 4})
		g.wf("    arena %s(%d) {\n", ar, arCap)
		p := g.freshVar()
		g.cov[covPoolScalar]++
		g.wf("        var %s: Pool[%s] = alloc_pool(mut %s, 4)\n", p, g.typeName(g.poolScalarType), ar)
		nIns := g.rng.intn(3)
		for i := 0; i < nIns; i++ {
			h := g.freshVar()
			g.wf("        let %s = insert(mut %s, %s)\n", h, p, g.genExpr(scope, g.poolScalarType, 1, true).code)
			g.cov[covPoolInsert]++
			g.cov[covPoolHandleLocal]++
		}
		badIdx := fmt.Sprintf("%s.rows.len", p)
		if g.rng.chance(1, 2) {
			badIdx = "-1"
		}
		hb := g.freshVar()
		g.cov[covPoolHandleAt]++
		g.recordStopLine(fmt.Sprintf("        let %s = handle_at(%s, %s)\n", hb, p, badIdx), "handle_at")
		g.wf("        print(%s == %s)\n", hb, hb)
		g.wf("    }\n")
	case 2: // R0201: p.rows[i] out of range
		g.cov[covPoolStopRowsOOB]++
		arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, 4})
		g.wf("    arena %s(%d) {\n", ar, arCap)
		p := g.freshVar()
		g.cov[covPoolScalar]++
		g.wf("        var %s: Pool[%s] = alloc_pool(mut %s, 4)\n", p, g.typeName(g.poolScalarType), ar)
		if g.rng.chance(1, 2) {
			h := g.freshVar()
			g.wf("        let %s = insert(mut %s, %s)\n", h, p, g.genExpr(scope, g.poolScalarType, 1, true).code)
			g.cov[covPoolInsert]++
			g.cov[covPoolHandleLocal]++
		}
		badIdx := fmt.Sprintf("%s.rows.len", p)
		if g.rng.chance(1, 2) {
			badIdx = "-1"
		}
		g.recordStopLine(fmt.Sprintf("        print(%s.rows[%s])\n", p, badIdx), "[")
		g.wf("    }\n")
	case 3: // R0501: alloc_pool with negative capacity
		g.cov[covPoolStopNegCap]++
		arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, 4})
		g.wf("    arena %s(%d) {\n", ar, arCap)
		p := g.freshVar()
		neg := -(1 + g.rng.intn(5))
		g.cov[covPoolScalar]++
		g.recordStopLine(fmt.Sprintf("        var %s: Pool[%s] = alloc_pool(mut %s, %d)\n", p, g.typeName(g.poolScalarType), ar, neg), "alloc_pool")
		g.wf("        print(%s.rows.len)\n", p)
		g.wf("    }\n")
	case 4: // R0503: alloc_pool does not fit in arena
		g.cov[covPoolStopNoFit]++
		if g.rng.chance(1, 2) {
			g.wf("    arena %s(79) {\n", ar)
			p := g.freshVar()
			g.cov[covPoolScalar]++
			g.recordStopLine(fmt.Sprintf("        var %s: Pool[i64] = alloc_pool(mut %s, 4)\n", p, ar), "alloc_pool")
			g.wf("        print(%s.rows.len)\n", p)
			g.wf("    }\n")
		} else {
			g.wf("    arena %s(40) {\n", ar)
			p := g.freshVar()
			g.cov[covPoolStructElem]++
			g.recordStopLine(fmt.Sprintf("        var %s: Pool[%s] = alloc_pool(mut %s, 4)\n", p, g.typeName(g.poolStructElemType), ar), "alloc_pool")
			g.wf("        print(%s.rows.len)\n", p)
			g.wf("    }\n")
		}
	}
}

func (g *structGen) collectPrintItems(expr string, t genType, ind string, out *[]string) {
	saved := g.buf
	g.buf = strings.Builder{}
	g.emitPrintFieldsRaw(expr, t, ind, out)
	g.buf = saved
}

func (g *structGen) emitPrintFieldsRaw(expr string, t genType, ind string, out *[]string) {
	switch t.kind {
	case gkPrim:
		*out = append(*out, fmt.Sprintf("%sprint(%s)\n", ind, expr))
	case gkVec:
		for i := 0; i < t.vecLen; i++ {
			*out = append(*out, fmt.Sprintf("%sprint(%s.%s)\n", ind, expr, vecFieldNames[i]))
		}
	case gkStruct:
		for _, f := range g.structs[t.structIdx].fields {
			g.emitPrintFieldsRaw(expr+"."+f.name, f.typ, ind, out)
		}
	case gkArray, gkSoaArray:
		if t.arrLen == 0 {
			*out = append(*out, fmt.Sprintf("%sprint(%s.len)\n", ind, expr))
			return
		}
		g.emitPrintFieldsRaw(expr+"[0]", *t.elem, ind, out)
		if t.arrLen > 1 {
			g.emitPrintFieldsRaw(fmt.Sprintf("%s[%d]", expr, t.arrLen-1), *t.elem, ind, out)
		}
	case gkUnion, gkOption, gkResult:
		g.buf.Reset()
		g.emitUseValue(expr, t, ind)
		*out = append(*out, g.buf.String())
	default:
		unhandledKind("emitPrintFields", t.kind)
	}
}

// maxPrintBlockSize is the largest number of leaves that one helper function prints.
const maxPrintBlockSize = 64

// printHelperMin is the number of leaves from which a value is printed by helper
// functions, so that values printed one after the other stay within the bound.
const printHelperMin = maxPrintBlockSize/4 + 1

// emitPrintVia prints the leaves of the value inline: in place if there are few,
// else through helper functions of at most maxPrintBlockSize leaves each, one set
// for each key. Long bodies take Clang with a sanitizer minutes (#957).
func (g *structGen) emitPrintVia(key, params, helperExpr, args, inline string, t genType, ind string) {
	var items []string
	savedSeq := g.varSeq
	g.collectPrintItems(inline, t, ind, &items)
	if len(items) < printHelperMin {
		for _, s := range items {
			g.buf.WriteString(s)
		}
		return
	}
	g.varSeq = savedSeq
	if g.printHelperSeen == nil {
		g.printHelperSeen = make(map[string][]string)
	}
	fns, ok := g.printHelperSeen[key]
	if !ok {
		items = nil
		g.collectPrintItems(helperExpr, t, "    ", &items)
		for chunk := range slices.Chunk(items, maxPrintBlockSize) {
			name := fmt.Sprintf("pr_%d_%d", len(g.printHelperSeen), len(fns))
			fns = append(fns, name)
			fmt.Fprintf(&g.printHelpers, "fn %s(%s) {\n%s}\n\n", name, params, strings.Join(chunk, ""))
		}
		g.printHelperSeen[key] = fns
	}
	for _, fn := range fns {
		g.wf("%s%s(%s)\n", ind, fn, args)
	}
}

func (g *structGen) emitPrintFields(expr string, t genType, ind string) {
	tName := g.typeName(t)
	g.emitPrintVia("val_"+tName, "x: ref "+tName, "x", expr, expr, t, ind)
}

func (g *structGen) emitPrintSoaElem(seq, idxExpr string, elemT genType, ind string) {
	tName := g.typeName(elemT)
	g.emitPrintVia("soaat_"+tName, "xs: ref soa []"+tName+", i: i64", "xs[i]", seq+", "+idxExpr, fmt.Sprintf("%s[%s]", seq, idxExpr), elemT, ind)
}

func (g *structGen) emitMutFieldBody(name string, t genType, ind string) {
	switch t.kind {
	case gkPrim:
		switch {
		case t.isBool():
			g.wf("%s%s = not %s\n", ind, name, name)
		case t.isFloat():
			g.wf("%s%s += 1.25\n", ind, name)
		default:
			g.wf("%s%s = wrapping_add(%s, 1)\n", ind, name, name)
		}
	case gkVec:
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: 0.5", vecFieldNames[i])
		}
		g.wf("%s%s %s Vec%d{%s}\n", ind, name, []string{"+=", "-="}[g.rng.intn(2)], t.vecLen, strings.Join(parts, ", "))
	case gkArray, gkSoaArray:
		if t.arrLen > 0 {
			g.emitMutFieldBody(name+"[0]", *t.elem, ind)
		}
	case gkStruct:
		f0 := g.structs[t.structIdx].fields[0]
		g.emitMutFieldBody(name+"."+f0.name, f0.typ, ind)
	case gkUnion, gkOption, gkResult:
		g.wf("%s%s = zeroed()\n", ind, name)
	default:
		unhandledKind("emitMutFieldBody", t.kind)
	}
}

func (g *structGen) canSeedByIndex(t genType) bool {
	switch t.kind {
	case gkPrim, gkVec:
		return true
	case gkArray, gkSoaArray:
		return t.arrLen > 0 && g.canSeedByIndex(*t.elem)
	case gkStruct:
		fs := g.structs[t.structIdx].fields
		return len(fs) > 0 && g.canSeedByIndex(fs[0].typ)
	case gkUnion, gkOption, gkResult:
		return false
	default:
		unhandledKind("canSeedByIndex", t.kind)
		return false
	}
}

func (g *structGen) emitIndexMutField(name string, t genType, idxVar, baseVar, ind string) {
	switch t.kind {
	case gkPrim:
		switch {
		case t.isBool():
			g.wf("%sif ((%s + %s) & 1) == 1 {\n%s    %s = not %s\n%s}\n", ind, idxVar, baseVar, ind, name, name, ind)
		case t.isFloat():
			g.wf("%s%s += %s(%s + %s) + 0.25\n", ind, name, t.prim.name, idxVar, baseVar)
		case t.prim.name == "i64":
			g.wf("%s%s = wrapping_add(%s, %s + %s)\n", ind, name, name, idxVar, baseVar)
		default:
			g.wf("%s%s = wrapping_add(%s, %s(%s + %s))\n", ind, name, name, t.prim.name, idxVar, baseVar)
		}
	case gkVec:
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: f32(%s + %s) + %.1f", vecFieldNames[i], idxVar, baseVar, float64(i)+0.5)
		}
		g.wf("%s%s += Vec%d{%s}\n", ind, name, t.vecLen, strings.Join(parts, ", "))
	case gkArray, gkSoaArray:
		if t.arrLen > 0 {
			g.emitIndexMutField(name+"[0]", *t.elem, idxVar, baseVar, ind)
		}
	case gkStruct:
		f0 := g.structs[t.structIdx].fields[0]
		g.emitIndexMutField(name+"."+f0.name, f0.typ, idxVar, baseVar, ind)
	case gkUnion, gkOption, gkResult:
		g.wf("%s%s = zeroed()\n", ind, name)
	default:
		unhandledKind("emitIndexMutField", t.kind)
	}
}

// emitPrintAll prints every element of seq as emitPrintFields does, which shows
// the first and the last element of an array inside it.
func (g *structGen) emitPrintAll(seq string, elemT genType, isSoa bool, ind string) {
	li := g.freshVar()
	g.wf("%sfor %s in 0..%s.len {\n", ind, li, seq)
	if isSoa {
		// Loops that read columns directly stay in the programs for wide elements too.
		var items []string
		savedSeq := g.varSeq
		g.collectPrintItems(fmt.Sprintf("%s[%s]", seq, li), elemT, ind+"    ", &items)
		g.varSeq = savedSeq
		if n := len(items); n >= printHelperMin {
			g.buf.WriteString(items[0] + items[n/2] + items[n-1])
		}
		// An element of columns cannot be lent as a whole.
		g.emitPrintSoaElem(seq, li, elemT, ind+"    ")
	} else {
		g.emitPrintFields(fmt.Sprintf("%s[%s]", seq, li), elemT, ind+"    ")
	}
	g.wf("%s}\n", ind)
}

// distinctExpr returns a random value for place. If t is primitive, it differs
// from the value that place holds, unless both are NaN, and is a variable,
// whose declaration is written here: a call that borrows place cannot also read
// it (E5009). A value of another type can be equal to that of place, so a write
// of it is not always visible in the output.
func (g *structGen) distinctExpr(place string, t genType, scope []rVar, ind string) string {
	e := g.genExpr(scope, t, 1, true).code
	if t.kind != gkPrim {
		return e
	}
	a, b := g.distinctLitPair(t)
	v, w := g.freshVar(), g.freshVar()
	g.wf("%slet %s: %s = %s\n", ind, v, g.typeName(t), e)
	g.wf("%slet %s: %s = select(%s == %s, select(%s == %s, %s, %s), %s)\n", ind, w, g.typeName(t), place, v, v, a, b, a, v)
	return w
}

func (g *structGen) randMidIdx(n int) int {
	if n >= 3 {
		return 1 + g.rng.intn(n-2)
	}
	return g.rng.intn(n)
}

func (g *structGen) emitVecHelper() {
	v2T := genType{kind: gkVec, vecLen: 2}
	v3T := genType{kind: gkVec, vecLen: 3}
	v4T := genType{kind: gkVec, vecLen: 4}
	g.wf("fn vec_ops_check(va_in: Vec2, vb_in: Vec3, vc_in: Vec4, s: f32, f32_in: f32, f64_in: f64) {\n")
	g.wf("    var va: Vec2 = va_in\n")
	g.wf("    var vb: Vec3 = vb_in\n")
	g.wf("    var vc: Vec4 = vc_in\n")
	g.wf("    va += Vec2{x: 1.5, y: -0.5}\n")
	g.wf("    va -= va.xx\n")
	g.wf("    vb *= s\n")
	g.wf("    vc /= 2.0\n")
	g.wf("    let v3r: Vec3 = s * vb + (-vb) / 4.0\n")
	g.wf("    let sw2: Vec2 = vb.%s\n", g.randSwizzle(3, 2))
	g.wf("    let sw3: Vec3 = va.%s\n", g.randSwizzle(2, 3))
	g.wf("    let sw4: Vec4 = vc.%s\n", g.randSwizzle(4, 4))
	g.wf("    let cr: Vec3 = cross(vb, sw3)\n")
	g.wf("    print(dot(va, sw2))\n")
	g.wf("    print(dot(vb, cr))\n")
	g.wf("    print(dot(vc, sw4))\n")
	g.wf("    let r32: f32 = sqrt(f32_in)\n")
	g.wf("    let r64: f64 = sqrt(f64_in)\n")
	g.wf("    print(r32)\n    print(r64)\n")
	g.emitPrintFields("va", v2T, "    ")
	g.emitPrintFields("v3r", v3T, "    ")
	g.emitPrintFields("cr", v3T, "    ")
	g.emitPrintFields("sw4", v4T, "    ")
	g.wf("}\n\n")
}

func (g *structGen) emitVecMain(scope []rVar) {
	v2T := genType{kind: gkVec, vecLen: 2}
	v3T := genType{kind: gkVec, vecLen: 3}
	v4T := genType{kind: gkVec, vecLen: 4}
	f32T := genType{kind: gkPrim, prim: floatPrims[0]}
	f64T := genType{kind: gkPrim, prim: floatPrims[1]}

	va, vb, vc := g.freshVar(), g.freshVar(), g.freshVar()
	s, a32, a64 := g.freshVar(), g.freshVar(), g.freshVar()
	g.wf("    let %s: Vec2 = %s\n", va, g.genVecExpr(scope, v2T, 1, true).code)
	g.wf("    let %s: Vec3 = %s\n", vb, g.genVecExpr(scope, v3T, 1, true).code)
	g.wf("    let %s: Vec4 = %s\n", vc, g.genVecExpr(scope, v4T, 1, true).code)
	g.wf("    let %s: f32 = %s\n", s, g.genFloatExpr(scope, f32T, 1, true).code)
	g.wf("    let %s: f32 = %s\n", a32, g.genFloatExpr(scope, f32T, 1, true).code)
	g.wf("    let %s: f64 = %s\n", a64, g.genFloatExpr(scope, f64T, 1, true).code)
	g.wf("    vec_ops_check(%s, %s, %s, %s, %s, %s)\n", va, vb, vc, s, a32, a64)
}

func (g *structGen) emitSoaHelpers() {
	st := g.structs[g.soaStructIdx]
	elemT := genType{kind: gkStruct, structIdx: g.soaStructIdx}
	eName := st.name
	f0 := st.fields[0]

	g.wf("fn soa_seed(cols: mut soa []%s, base: i64) {\n", eName)
	g.wf("    for i in 0..cols.len {\n")
	nf := len(st.fields)
	firstIdx := -1
	for j := 0; j < nf; j++ {
		if g.canSeedByIndex(st.fields[j].typ) {
			firstIdx = j
			break
		}
	}
	if firstIdx < 0 {
		firstIdx = 0
	}
	lastIdx := -1
	for j := nf - 1; j >= 0; j-- {
		if g.canSeedByIndex(st.fields[j].typ) {
			lastIdx = j
			break
		}
	}
	if lastIdx < 0 {
		lastIdx = nf - 1
	}
	g.emitIndexMutField("cols[i]."+st.fields[firstIdx].name, st.fields[firstIdx].typ, "i", "base", "        ")
	if lastIdx-firstIdx > 1 {
		var midSeedable []int
		for j := firstIdx + 1; j < lastIdx; j++ {
			if g.canSeedByIndex(st.fields[j].typ) {
				midSeedable = append(midSeedable, j)
			}
		}
		var midIdx int
		if len(midSeedable) > 0 {
			midIdx = midSeedable[g.rng.intn(len(midSeedable))]
		} else {
			midIdx = firstIdx + 1 + g.rng.intn(lastIdx-firstIdx-1)
		}
		g.emitIndexMutField("cols[i]."+st.fields[midIdx].name, st.fields[midIdx].typ, "i", "base", "        ")
	}
	if lastIdx != firstIdx {
		g.emitIndexMutField("cols[i]."+st.fields[lastIdx].name, st.fields[lastIdx].typ, "i", "base", "        ")
	}
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("@noalloc\n")
	g.wf("fn soa_sum_len(cols: ref soa []%s) -> i64 {\n", eName)
	g.wf("    var total: i64 = cols.len\n")
	g.wf("    for i in 0..cols.len {\n")
	g.wf("        total += 1\n")
	g.emitPrintFields("cols[i]."+f0.name, f0.typ, "        ")
	g.wf("    }\n")
	g.wf("    return total\n")
	g.wf("}\n\n")

	g.wf("fn soa_step(cols: mut soa []%s, init: %s) {\n", eName, eName)
	g.wf("    for i in 0..cols.len {\n")
	g.emitMutFieldBody("cols[i]."+f0.name, f0.typ, "        ")
	g.wf("    }\n")
	g.wf("    if cols.len > 0 {\n")
	g.wf("        cols[0] = %s\n", elemT.placeAsValue("init", g.structs, g.unions...))
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("fn soa_mut_f0(x: mut %s) {\n", g.typeName(f0.typ))
	g.emitMutFieldBody("x", f0.typ, "    ")
	g.wf("}\n\n")

	if len(st.fields) >= 2 {
		f1 := st.fields[1]
		g.wf("fn soa_borrow_pair(a: mut %s, b: ref %s) {\n", g.typeName(f0.typ), g.typeName(f1.typ))
		g.emitMutFieldBody("a", f0.typ, "    ")
		g.emitPrintFields("b", f1.typ, "    ")
		g.wf("}\n\n")
	}

	g.wf("fn soa_copy_between(dst: mut soa []%s, src: ref soa []%s) {\n", eName, eName)
	g.wf("    if dst.len > 0 and src.len > 0 {\n")
	g.wf("        dst[0] = %s\n", elemT.placeAsValue("src[src.len - 1]", g.structs, g.unions...))
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("@noalloc\n")
	g.wf("fn soa_col_touch(xs: mut []%s) {\n", g.typeName(f0.typ))
	g.wf("    for i in 0..xs.len {\n")
	g.emitMutFieldBody("xs[i]", f0.typ, "        ")
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("@noalloc\n")
	g.wf("fn soa_col_read(xs: ref []%s) -> i64 {\n", g.typeName(f0.typ))
	g.wf("    for i in 0..xs.len {\n")
	g.emitPrintFields("xs[i]", f0.typ, "        ")
	g.wf("    }\n")
	g.wf("    return xs.len\n")
	g.wf("}\n\n")
}

// emitLanesHelper emits a @noalloc helper exercising f32x4, f32x8, boolx4,
// boolx8, load4/8, store4/8, mask ops, any_of/all_of/count_of, and select (28, 29),
// drawing operators, positions, values and lane indices from g.rng.
func (g *structGen) emitLanesHelper() {
	arithOps := []string{"+", "-", "*", "/"}
	cmpOps := []string{"==", "!=", "<", "<=", ">", ">="}
	assignOps := []string{"+=", "-=", "*=", "/="}
	maskOps := []string{"&", "|"}
	maskAssignOps := []string{"&=", "|="}
	consts := []string{"0.25", "0.5", "1.5", "2.0"}
	op1 := arithOps[g.rng.intn(len(arithOps))]
	op2 := arithOps[g.rng.intn(3)]
	aOp := assignOps[g.rng.intn(len(assignOps))]
	aVal := consts[g.rng.intn(len(consts))]
	cmp1 := cmpOps[g.rng.intn(len(cmpOps))]
	cmp2 := cmpOps[g.rng.intn(len(cmpOps))]
	cmp3 := cmpOps[g.rng.intn(len(cmpOps))]
	mOp1 := maskOps[g.rng.intn(len(maskOps))]
	mOp2 := maskOps[g.rng.intn(len(maskOps))]
	maOp := maskAssignOps[g.rng.intn(len(maskAssignOps))]
	maVal := "false"
	if g.rng.chance(1, 2) {
		maVal = "true"
	}
	op8a := arithOps[g.rng.intn(3)]
	op8b := arithOps[g.rng.intn(3)]
	off4 := g.rng.intn(5)
	idx4 := g.rng.intn(4)
	idx8 := g.rng.intn(8)

	g.wf("@noalloc\n")
	g.wf("fn lanes_step(xs: mut []f32, ys: ref []f32, scale: f32) -> i64 {\n")
	g.wf("    let a4: f32x4 = load4(xs, %d)\n", off4)
	g.wf("    let b4: f32x4 = load4(ys, %d)\n", off4)
	g.wf("    let s4: f32x4 = filled(scale)\n")
	g.wf("    let z4: f32x4 = zeroed()\n")
	g.wf("    var r4: f32x4 = (a4 %s s4) %s b4\n", op1, op2)
	g.wf("    r4 %s filled(%s)\n", aOp, aVal)
	g.wf("    let m4: boolx4 = r4 %s b4\n", cmp1)
	g.wf("    let n4: boolx4 = (a4 %s z4) %s ~m4\n", cmp2, mOp1)
	g.wf("    let c4: f32x4 = select(m4 %s n4, sqrt(select(r4 > z4, r4, -r4)), b4)\n", mOp2)
	g.wf("    store4(mut xs, %d, c4)\n", off4)
	g.wf("    let a8: f32x8 = load8(xs, 0)\n")
	g.wf("    let b8: f32x8 = load8(ys, 0)\n")
	g.wf("    var m8: boolx8 = a8 %s b8\n", cmp3)
	g.wf("    m8 %s filled(%s)\n", maOp, maVal)
	g.wf("    let c8: f32x8 = select(m8, a8 %s b8, a8 %s b8)\n", op8a, op8b)
	g.wf("    store8(mut xs, 0, c8)\n")
	g.wf("    print(any_of(m4))\n")
	g.wf("    print(all_of(m8))\n")
	g.wf("    print(c4[%d])\n", idx4)
	g.wf("    print(m8[%d])\n", idx8)
	g.wf("    return count_of(m4) + count_of(m8)\n")
	g.wf("}\n\n")
}

func (g *structGen) emitLanesMain() {
	inits := []string{"-1.5", "0.5", "1.25", "2.0", "3.5"}
	biases := []string{"1.5", "2.5", "3.5"}
	steps := []string{"0.25", "0.5", "0.75"}
	scales := []string{"-1.5", "0.75", "1.25", "2.0"}
	initX := inits[g.rng.intn(len(inits))]
	initY := inits[g.rng.intn(len(inits))]
	bias := biases[g.rng.intn(len(biases))]
	stepY := steps[g.rng.intn(len(steps))]
	scale := scales[g.rng.intn(len(scales))]

	lv := g.freshVar()
	g.wf("    var %s: soa [8]Vec2 = filled(Vec2{x: %s, y: %s})\n", lv, initX, initY)
	g.wf("    for i in 0..%s.len {\n", lv)
	g.wf("        %s[i].x = f32(i) - %s\n", lv, bias)
	g.wf("        %s[i].y = f32(i) * %s + 1.0\n", lv, stepY)
	g.wf("    }\n")
	g.wf("    print(lanes_step(mut %s.x, %s.y, %s))\n", lv, lv, scale)
	g.wf("    for i in 0..%s.len {\n", lv)
	g.wf("        print(%s[i].x)\n", lv)
	g.wf("    }\n")
}

func (g *structGen) emitSoaMain(scope []rVar) {
	st := g.structs[g.soaStructIdx]
	elemT := genType{kind: gkStruct, structIdx: g.soaStructIdx}
	eName := st.name
	f0 := st.fields[0]
	nArr := 1 + g.rng.intn(17)
	caLast, caMid := nArr-1, g.randMidIdx(nArr)

	// Column array soa [N]SoaElem and zero-length soa [0]SoaElem (21.1, 21.5).
	ca := g.freshVar()
	if g.rng.chance(1, 2) {
		g.wf("    var %s: soa [%d]%s = zeroed()\n", ca, nArr, eName)
	} else {
		g.wf("    var %s: soa [%d]%s = filled(%s)\n", ca, nArr, eName, g.genExpr(scope, elemT, 1, true).code)
	}
	g.wf("    soa_seed(mut %s, 1)\n", ca)
	cz0 := g.freshVar()
	g.wf("    var %s: soa [0]%s = zeroed()\n", cz0, eName)
	g.wf("    print(%s.len)\n", cz0)
	g.wf("    print(soa_sum_len(%s))\n", cz0)
	g.wf("    soa_step(mut %s, %s)\n", cz0, g.genExpr(scope, elemT, 1, true).code)

	// Optional column array of vectors (21.1).
	if g.rng.chance(1, 2) {
		nVec := 1 + g.rng.intn(17)
		cv := g.freshVar()
		g.wf("    var %s: soa [%d]Vec3 = filled(Vec3{x: 1.0, y: 2.0, z: 3.0})\n", cv, nVec)
		g.wf("    for i in 0..%s.len {\n", cv)
		g.wf("        %s[i].y += f32(i) + 0.5\n", cv)
		g.wf("    }\n")
		g.emitPrintAll(cv, genType{kind: gkVec, vecLen: 3}, true, "    ")
	}

	// Field reads, writes, compound assignments and borrows on column array (21.3, 21.4).
	nv0 := g.distinctExpr(ca+"[0]."+f0.name, f0.typ, scope, "    ")
	g.wf("    %s[0].%s = %s\n", ca, f0.name, nv0)
	g.emitMutFieldBody(fmt.Sprintf("%s[%d].%s", ca, caLast, f0.name), f0.typ, "    ")
	g.wf("    soa_mut_f0(mut %s[%d].%s)\n", ca, caMid, f0.name)
	if len(st.fields) >= 2 {
		f1 := st.fields[1]
		nv1 := g.distinctExpr(fmt.Sprintf("%s[%d].%s", ca, caLast, f1.name), f1.typ, scope, "    ")
		g.wf("    %s[%d].%s = %s\n", ca, caLast, f1.name, nv1)
		g.wf("    soa_borrow_pair(mut %s[0].%s, %s[0].%s)\n", ca, f0.name, ca, f1.name)
		g.wf("    soa_borrow_pair(mut %s[%d].%s, %s[%d].%s)\n", ca, caMid, f0.name, ca, caLast, f1.name)
	}
	g.wf("    soa_col_touch(mut %s.%s)\n", ca, f0.name)
	g.wf("    print(soa_col_read(%s.%s))\n", ca, f0.name)
	g.emitPrintAll(ca, elemT, true, "    ")

	// Whole element read, write, and self-copy (21.3, 9.3).
	w0 := g.freshVar()
	g.wf("    let %s: %s = %s\n", w0, eName, elemT.placeAsValue(fmt.Sprintf("%s[%d]", ca, caMid), g.structs, g.unions...))
	g.emitMutFieldBody(fmt.Sprintf("%s[%d].%s", ca, caMid, f0.name), f0.typ, "    ")
	g.emitPrintFields(fmt.Sprintf("%s[%d].%s", ca, caMid, f0.name), f0.typ, "    ")
	g.emitPrintFields(w0, elemT, "    ")
	g.wf("    %s[%d] = %s\n", ca, caLast, elemT.placeAsValue(w0, g.structs, g.unions...))
	g.wf("    %s[0] = %s\n", ca, elemT.placeAsValue(ca+"[0]", g.structs, g.unions...))
	g.emitPrintAll(ca, elemT, true, "    ")

	// Column slices in an arena: alloc_zeroed, alloc_filled, length 0, and copies between two columns (21.5, 21.6).
	nSl0 := 1 + g.rng.intn(17)
	nSl1 := 1 + g.rng.intn(17)
	cs0Last, cs0Mid := nSl0-1, g.randMidIdx(nSl0)
	cs1Last, cs1Mid := nSl1-1, g.randMidIdx(nSl1)
	_, elemAlign := elemT.layout(g.structs, g.unions...)
	var padLen int64
	if g.rng.chance(1, 2) {
		padLen = int64(1 + g.rng.intn(7))
	}
	used := soaArenaStep(padLen, int64(nSl0), elemT, g.structs, g.unions...)
	used = soaArenaStep(used, int64(nSl1), elemT, g.structs, g.unions...)
	arCap := used
	if g.rng.chance(1, 3) {
		arCap = used + 256
	} else {
		g.cov[covSoaExactArena]++
		if alignUp(padLen, elemAlign) > padLen {
			g.cov[covSoaUnalignedExact]++
		}
	}
	ar := g.freshVar()
	cs0, cs1, csz := g.freshVar(), g.freshVar(), g.freshVar()
	g.wf("    arena %s(%d) {\n", ar, arCap)
	if padLen > 0 {
		pad := g.freshVar()
		g.wf("        let %s: []u8 = alloc_zeroed(mut %s, %d)\n", pad, ar, padLen)
		g.wf("        print(%s.len)\n", pad)
	}
	g.wf("        var %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs0, eName, ar, nSl0)
	g.wf("        var %s: soa []%s = alloc_filled(mut %s, %d, %s)\n", cs1, eName, ar, nSl1, g.genExpr(scope, elemT, 1, true).code)
	if g.rng.chance(1, 2) {
		g.wf("        let %s: soa []%s = alloc_zeroed(mut %s, 0)\n", csz, eName, ar)
	} else {
		g.wf("        let %s: soa []%s = alloc_filled(mut %s, 0, %s)\n", csz, eName, ar, g.genExpr(scope, elemT, 1, true).code)
	}
	g.wf("        print(%s.len)\n", csz)
	// Observe filled cs1 before mutating it, then seed distinct values per index.
	g.emitPrintSoaElem(cs1, "0", elemT, "        ")
	if cs1Last != 0 {
		g.emitPrintSoaElem(cs1, fmt.Sprintf("%d", cs1Last), elemT, "        ")
	}
	g.wf("        soa_seed(mut %s, 10)\n", cs0)
	g.wf("        soa_seed(mut %s, 20)\n", cs1)
	g.emitMutFieldBody(fmt.Sprintf("%s[%d].%s", cs0, cs0Last, f0.name), f0.typ, "        ")
	g.wf("        soa_mut_f0(mut %s[%d].%s)\n", cs1, cs1Mid, f0.name)
	if len(st.fields) >= 2 {
		f1 := st.fields[1]
		g.wf("        soa_borrow_pair(mut %s[0].%s, %s[%d].%s)\n", cs0, f0.name, cs0, cs0Last, f1.name)
	}

	// Element copies between two columns (21.3); print every element before later overwrites.
	g.wf("        %s[%d] = %s\n", cs0, cs0Mid, elemT.placeAsValue(fmt.Sprintf("%s[%d]", ca, caLast), g.structs, g.unions...))
	g.wf("        %s[0] = %s\n", ca, elemT.placeAsValue(fmt.Sprintf("%s[%d]", cs1, cs1Mid), g.structs, g.unions...))
	g.wf("        %s[%d] = %s\n", cs1, cs1Last, elemT.placeAsValue(cs0+"[0]", g.structs, g.unions...))
	g.emitPrintAll(cs0, elemT, true, "        ")
	g.emitPrintAll(ca, elemT, true, "        ")
	g.emitPrintAll(cs1, elemT, true, "        ")

	g.wf("        soa_step(mut %s, %s)\n", ca, g.genExpr(scope, elemT, 1, true).code)
	g.wf("        soa_copy_between(mut %s, %s)\n", cs0, ca)
	g.wf("        soa_step(mut %s, %s)\n", cs1, g.genExpr(scope, elemT, 1, true).code)
	g.wf("        soa_col_touch(mut %s.%s)\n", cs0, f0.name)
	g.wf("        print(soa_col_read(%s.%s))\n", cs0, f0.name)
	g.wf("        print(soa_sum_len(%s))\n", cs0)
	g.wf("        print(soa_sum_len(%s))\n", cs1)
	g.emitPrintAll(ca, elemT, true, "        ")
	g.emitPrintAll(cs0, elemT, true, "        ")
	g.emitPrintAll(cs1, elemT, true, "        ")
	g.wf("    }\n")
}

func (g *structGen) emitSoaHazardMain(scope []rVar) {
	st := g.structs[g.soaStructIdx]
	elemT := genType{kind: gkStruct, structIdx: g.soaStructIdx}
	eName := st.name
	f0 := st.fields[0]

	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	switch g.rng.intn(8) { // half of them the last case, which has the rarest shapes
	case 0: // soa [N]T out-of-bounds read
		g.cov[covSoaStopBounds]++
		n := 1 + g.rng.intn(17)
		ca := g.freshVar()
		g.wf("    var %s: soa [%d]%s = zeroed()\n", ca, n, eName)
		idx := []string{ca + ".len", "-1"}[g.rng.intn(2)]
		g.recordStopFirstTok("[", func() {
			g.emitPrintFields(fmt.Sprintf("%s[%s].%s", ca, idx, f0.name), f0.typ, "    ")
		})
	case 1: // soa [N]T out-of-bounds whole-element store
		g.cov[covSoaStopBounds]++
		n := 1 + g.rng.intn(17)
		ca := g.freshVar()
		g.wf("    var %s: soa [%d]%s = zeroed()\n", ca, n, eName)
		idx := []string{fmt.Sprintf("%d", n), "-1"}[g.rng.intn(2)]
		g.recordStopLine(fmt.Sprintf("    %s[%s] = %s\n", ca, idx, g.genExpr(scope, elemT, 1, true).code), "[")
	case 2: // soa [0]T out-of-bounds read
		g.cov[covSoaStopBounds]++
		cz := g.freshVar()
		g.wf("    var %s: soa [0]%s = zeroed()\n", cz, eName)
		g.recordStopFirstTok("[", func() {
			g.emitPrintFields(cz+"[0]."+f0.name, f0.typ, "    ")
		})
	case 3: // soa []T out-of-bounds read or store
		g.cov[covSoaStopBounds]++
		n := 1 + g.rng.intn(17)
		_, elemAlign := elemT.layout(g.structs, g.unions...)
		var padLen int64
		if g.rng.chance(1, 2) {
			padLen = int64(1 + g.rng.intn(7))
		}
		used := soaArenaStep(padLen, int64(n), elemT, g.structs, g.unions...)
		arCap := used
		if g.rng.chance(1, 3) {
			arCap = used + 256
		} else {
			g.cov[covSoaExactArena]++
			if alignUp(padLen, elemAlign) > padLen {
				g.cov[covSoaUnalignedExact]++
			}
		}
		ar := g.freshVar()
		cs := g.freshVar()
		g.wf("    arena %s(%d) {\n", ar, arCap)
		if padLen > 0 {
			pad := g.freshVar()
			g.wf("        let %s: []u8 = alloc_zeroed(mut %s, %d)\n", pad, ar, padLen)
			g.wf("        print(%s.len)\n", pad)
		}
		g.wf("        var %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs, eName, ar, n)
		idx := []string{cs + ".len", "-1"}[g.rng.intn(2)]
		if g.rng.chance(1, 2) {
			g.recordStopLine(fmt.Sprintf("        %s[%s] = %s\n", cs, idx, g.genExpr(scope, elemT, 1, true).code), "[")
		} else {
			g.recordStopFirstTok("[", func() {
				g.emitPrintFields(fmt.Sprintf("%s[%s].%s", cs, idx, f0.name), f0.typ, "        ")
			})
		}
		g.wf("    }\n")
	default: // soa []T arena capacity used - 1 must stop with R0503 (21.6)
		g.cov[covSoaStopNoFit]++
		n1 := 1 + g.rng.intn(17)
		_, elemAlign := elemT.layout(g.structs, g.unions...)
		var padLen int64
		if g.rng.chance(1, 2) {
			padLen = int64(1 + g.rng.intn(7))
			if alignUp(padLen, elemAlign) > padLen {
				g.cov[covSoaUnalignedNoFit]++
			}
		}
		used := soaArenaStep(padLen, int64(n1), elemT, g.structs, g.unions...)
		twoSlices := g.rng.chance(1, 2)
		var n2 int
		if twoSlices {
			n2 = 1 + g.rng.intn(17)
			used = soaArenaStep(used, int64(n2), elemT, g.structs, g.unions...)
		}
		ar := g.freshVar()
		g.wf("    arena %s(%d) {\n", ar, used-1)
		if padLen > 0 {
			pad := g.freshVar()
			g.wf("        let %s: []u8 = alloc_zeroed(mut %s, %d)\n", pad, ar, padLen)
			g.wf("        print(%s.len)\n", pad)
		}
		if twoSlices {
			cs1, cs2 := g.freshVar(), g.freshVar()
			g.wf("        let %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs1, eName, ar, n1)
			g.wf("        print(%s.len)\n", cs1)
			if g.rng.chance(1, 2) {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs2, eName, ar, n2), "alloc_zeroed")
			} else {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_filled(mut %s, %d, %s)\n", cs2, eName, ar, n2, g.genExpr(scope, elemT, 1, true).code), "alloc_filled")
			}
			g.wf("        print(%s.len)\n", cs2)
		} else {
			cs := g.freshVar()
			if g.rng.chance(1, 2) {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs, eName, ar, n1), "alloc_zeroed")
			} else {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_filled(mut %s, %d, %s)\n", cs, eName, ar, n1, g.genExpr(scope, elemT, 1, true).code), "alloc_filled")
			}
			g.wf("        print(%s.len)\n", cs)
		}
		g.wf("    }\n")
	}
}
