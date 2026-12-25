package tests

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Random programs for rule 15.7: they "run the same with the checks of 12.10
// left out and with all of them". The compiler leaves out the checks that
// 12.10 lets it leave out, the interpreter makes all of them, so a check that
// the compiler leaves out wrongly shows as a different stop, place or output
// in TestRandomDifferential. Every probe reaches one place of 12.10, either on
// the side where a check may be left out or just past it, where it must stay;
// most of the latter fail there (11.2), directly in main, in a function, in an
// inner loop or in a `defer` (7.12).
//
// Program i < len(checksStops) ends with the required case checksStops[i],
// which must stop in the context the case names; each group of these cases
// has one in every context that applies. The program begins with two quiet
// required cases, which go round all contexts over the run; random quiet
// probes go between. Later programs are random throughout.

// checkProbe is the generator's model of one probe: the item of 12.10 it
// reaches ("1", "1-view" for an index into no array, "2", "2-derived" for an
// index computed from the loop variable, "2-list", "2-other" for the variable
// of another loop, "3", "4"), a key naming its case, the group of a required
// case, its context and marker number, the stop codes at its place that 12.10
// lets the compiler leave out and those it must keep, and the stop it must
// make (11.2), "" for none.
type checkProbe struct {
	item, key, group, ctx, stop string
	seq                         int
	omitted, kept               []string
	out                         []string // predicted output lines before stopping (or full output when stop == "")
	stopExpr, stopTok           string   // unique expression and 11.2 token where stop occurs
	stopInFn                    bool     // whether the stopping statement is inside fn pf_<seq>
	stopLine, stopCol           int      // 1-based location of stopTok in the generated program (11.2, 13.2)
}

// code records that a check with stop code c is at the probe's place.
func (p *checkProbe) code(c string, leftOut bool) {
	if leftOut {
		p.omitted = append(p.omitted, c)
	} else {
		p.kept = append(p.kept, c)
	}
}

type probeCode struct {
	setup   []string // declarations in main, before the context
	params  []string // parameters of the function of the "fn" and "defer" contexts
	args    []string
	pre     []string // statements of the probe
	expr    string   // printed after pre, or "" when pre does everything
	noDefer bool
	opInPre bool // the checked operation is in pre, so the defer context defers a call
	probe   checkProbe
}

type checksGen struct {
	rng                 *splitMix64
	seq                 int
	globals, fns, mainB []string
	uses                map[string]bool
	probes              []checkProbe
}

// The forms of a number under rule 30.1: a literal (with folded sign, 6.3),
// one in parentheses, a global constant (including a distinct integer type,
// 5.15), and an initialized `let` local all have a known single-value range;
// a `var` local has only the range of its type.
type form int

const (
	fLit form = iota
	fParen
	fGlobal
	fLocal
	fDGlobal
	fVar
)

func knownForm(f form) bool { return f != fVar }

var (
	formNames  = []string{"lit", "paren", "global", "local", "dglobal", "var"}
	knownForms = []form{fLit, fParen, fGlobal}
	ctxNames   = []string{"main", "fn", "inner", "defer"}
	divOps     = []string{"/", "%", "/=", "%="}
	shiftOps   = []string{"<<", ">>", "<<=", ">>=", "wrapping_shl"}
	// helperFns are declared when a probe uses them.
	helperFns = map[string]string{
		"Dv":       "type Dv = distinct i32",
		"ColRow":   "struct ColRow {\n    a: u8\n    b: i64\n}",
		"make_row": "fn make_row(v: i64) -> ColRow {\n    print(\"eval_rhs\")\n    return ColRow{a: u8(v & 255), b: v}\n}",
		"wipe":     "fn wipe(x: mut List[i64]) {\n    clear(mut x)\n}",
		"shrink":   "fn shrink(x: mut List[i64]) -> bool {\n    clear(mut x)\n    return true\n}",
	}
)

type makeProbe func(g *checksGen) probeCode

// checkCase is a required case: its group, its context and how to make it.
type checkCase struct {
	group string
	ctx   int
	make  makeProbe
}

var checksStops, checksQuiet = buildCheckCases()

// buildCheckCases lists the required cases: those that must stop, just past
// each limit of 12.10 with each form, and quiet ones where 12.10 lets the
// check be left out. A group of stopping cases is repeated until it has one
// case in each context that applies to it.
func buildCheckCases() (stops []checkCase, quiet []makeProbe) {
	var groups []string
	byGroup := map[string][]makeProbe{}
	s := func(group string, m makeProbe) {
		if byGroup[group] == nil {
			groups = append(groups, group)
		}
		byGroup[group] = append(byGroup[group], m)
	}
	q := func(m makeProbe) { quiet = append(quiet, m) }
	for i, f := range knownForms {
		s("1/array", func(g *checksGen) probeCode { return g.probeConstIndex(3, 3, f, i == 1) })
		s("1/array", func(g *checksGen) probeCode { return g.probeConstIndex(2, -1, f, i == 2) })
		s("2/start<0", func(g *checksGen) probeCode { return g.probeLoop("a", 3, -1, f, eSelf, 3, fLit) })
		s("2/end>N", func(g *checksGen) probeCode { return g.probeLoop("a", 2, 0, fLit, eNumber, 3, f) })
		q(func(g *checksGen) probeCode { return g.probeConstIndex(4, 3, f, i == 0) })
		q(func(g *checksGen) probeCode { return g.probeLoop("a", 3, 0, f, eNumber, 3, f) })
	}
	s("1/array", func(g *checksGen) probeCode { return g.probeConstIndex(3, 4, fLit, false) })
	s("1/array", func(g *checksGen) probeCode { return g.probeConstIndex(3, 3, fLocal, false) })
	s("2/start<0", func(g *checksGen) probeCode { return g.probeLoop("a", 3, -1, fLocal, eSelf, 3, fLit) })
	s("2/end>N", func(g *checksGen) probeCode { return g.probeLoop("a", 3, 0, fLit, eNumber, 4, fLocal) })
	for _, kind := range []string{"s", "t", "l"} {
		s("1/view", func(g *checksGen) probeCode { return g.probeViewIndex(kind, 2, 2, fLit) })
		s("1/view", func(g *checksGen) probeCode { return g.probeViewIndex(kind, 3, 3, fGlobal) })
	}
	s("1/view", func(g *checksGen) probeCode { return g.probeViewIndex("t", 2, -1, fParen) })
	for _, kind := range []string{"a", "s", "t"} {
		s("2/other.len", func(g *checksGen) probeCode { return g.probeLoop(kind, 2, 0, fLit, eOther, 3, fLit) })
		s("2/start<0", func(g *checksGen) probeCode { return g.probeLoop(kind, 2, -1, fLit, eSelf, 2, fLit) })
		for _, off := range []int{1, -1} {
			s("2/derived", func(g *checksGen) probeCode { return g.probeDerived(kind, 3, off) })
		}
		q(func(g *checksGen) probeCode { return g.probeLoop(kind, 3, 0, fLit, eSelf, 3, fParen) })
		q(func(g *checksGen) probeCode { return g.probeLoop(kind, 3, 1, fGlobal, eSelf, 3, fLit) })
	}
	q(func(g *checksGen) probeCode { return g.probeLoop("a", 3, 0, fLit, eOther, 3, fLit) })
	s("2/end>N", func(g *checksGen) probeCode { return g.probeLoop("s", 2, 0, fLit, eSelfPlus1, 3, fLit) })
	s("2/end>N", func(g *checksGen) probeCode { return g.probeLoop("t", 2, 0, fGlobal, eSelfPlus1, 3, fLit) })
	s("2/end>N", func(g *checksGen) probeCode { return g.probeLoop("s", 2, 0, fLit, eNumber, 3, fLit) })
	for _, kind := range []string{"a", "s"} {
		s("2/other-loop", func(g *checksGen) probeCode { return g.probeOtherLoop(kind, 2, 3) })
		q(func(g *checksGen) probeCode { return g.probeOtherLoop(kind, 3, 3) })
	}
	for v := range listVariants {
		m := func(g *checksGen) probeCode { return g.probeList(v, 3, 1) }
		if v == listOther {
			q(m)
		} else {
			s("2-list", m)
		}
	}
	// Item 3: a known 0 and a known -1 into the minimum of every signed type,
	// with each operator; 0 into every unsigned type; locals and distinct ones.
	i32 := intPrims[2]
	for ti, pi := range intPrims {
		for oi, op := range divOps {
			f := knownForms[(ti+oi)%3]
			if pi.signed {
				s("3/-1", func(g *checksGen) probeCode { return g.probeDiv(pi, false, pi.minLit, -1, f, op) })
				s("3/0", func(g *checksGen) probeCode { return g.probeDiv(pi, false, pi.minLit, 0, knownForms[(ti+oi+1)%3], op) })
			} else if oi == ti%4 {
				s("3/0", func(g *checksGen) probeCode { return g.probeDiv(pi, false, "7", 0, f, op) })
			}
		}
		if pi.signed {
			q(func(g *checksGen) probeCode {
				return g.probeDiv(pi, false, pi.maxLit, -1, knownForms[ti%3], divOps[ti])
			})
			q(func(g *checksGen) probeCode {
				return g.probeDiv(pi, false, pi.minLit, -2, knownForms[(ti+1)%3], divOps[3-ti])
			})
		}
	}
	for _, c := range []struct {
		group    string
		distinct bool
		kv       int
		f        form
		op       string
	}{
		{"3/-1", true, -1, fLit, "%="}, {"3/0", true, 0, fParen, "/"},
		{"3/not-known", true, -1, fDGlobal, "/="}, {"3/not-known", true, 0, fDGlobal, "%"},
		{"3/not-known", false, -1, fLocal, "/"}, {"3/not-known", false, 0, fLocal, "%="},
	} {
		s(c.group, func(g *checksGen) probeCode { return g.probeDiv(i32, c.distinct, i32.minLit, c.kv, c.f, c.op) })
	}
	q(func(g *checksGen) probeCode { return g.probeDiv(i32, true, "7", -1, fLit, "/") })
	// Item 4: known amounts W and W + 1 for every type, W - 1 quiet.
	for ti, pi := range intPrims {
		s("4/W", func(g *checksGen) probeCode { return g.probeShift(pi, pi.bits, "1", shiftOps[ti%5], knownForms[ti%3]) })
		s("4/W+1", func(g *checksGen) probeCode {
			return g.probeShift(pi, pi.bits+1, "1", shiftOps[(ti+2)%5], knownForms[(ti+1)%3])
		})
		q(func(g *checksGen) probeCode {
			return g.probeShift(pi, pi.bits-1, "1", []string{">>", ">>=", "wrapping_shl"}[ti%3], knownForms[(ti+2)%3])
		})
	}
	s("4/kept", func(g *checksGen) probeCode { return g.probeShift(i32, 32, "1", "<<", fLocal) })
	s("4/kept", func(g *checksGen) probeCode { return g.probeShift(i32, 31, "1", "<<", fLit) })
	// Column arrays and column slices (21.1, 21.3, 12.10).
	s("1/soa-array", func(g *checksGen) probeCode { return g.probeColIndex(false, 3, 3, fLit, false) })
	s("1/soa-array", func(g *checksGen) probeCode { return g.probeColIndex(false, 2, -1, fGlobal, true) })
	s("1/soa-array", func(g *checksGen) probeCode { return g.probeColIndex(false, 0, 0, fLit, false) })
	s("1/soa-array", func(g *checksGen) probeCode { return g.probeColIndex(false, 3, 3, fLocal, true) })
	s("1/soa-slice", func(g *checksGen) probeCode { return g.probeColIndex(true, 2, 2, fLit, false) })
	s("1/soa-slice", func(g *checksGen) probeCode { return g.probeColIndex(true, 2, 2, fGlobal, true) })
	s("1/soa-slice", func(g *checksGen) probeCode { return g.probeColIndex(true, 0, 0, fLit, false) })
	s("1/soa-slice", func(g *checksGen) probeCode { return g.probeColIndex(true, 2, -1, fParen, true) })
	s("2/soa-loop", func(g *checksGen) probeCode { return g.probeColLoop(false, 2, 0, fLit, eNumber, 3, fLit) })
	s("2/soa-loop", func(g *checksGen) probeCode { return g.probeColLoop(false, 2, -1, fGlobal, eSelf, 2, fLit) })
	s("2/soa-loop", func(g *checksGen) probeCode { return g.probeColLoop(true, 2, 0, fLit, eSelfPlus1, 3, fLit) })
	s("2/soa-loop", func(g *checksGen) probeCode { return g.probeColLoop(true, 2, 0, fLit, eOther, 3, fLit) })
	q(func(g *checksGen) probeCode { return g.probeColIndex(false, 4, 3, fLit, true) })
	q(func(g *checksGen) probeCode { return g.probeColIndex(false, 3, 2, fGlobal, false) })
	q(func(g *checksGen) probeCode { return g.probeColIndex(true, 3, 2, fLit, false) })
	q(func(g *checksGen) probeCode { return g.probeColLoop(false, 3, 0, fLit, eSelf, 3, fLit) })
	q(func(g *checksGen) probeCode { return g.probeColLoop(true, 3, 0, fLit, eSelf, 3, fLit) })
	// Section 30.1, 30.2: ranges of +, -, *, unary -, conversions, select, and nested expressions,
	// just inside and just past both ends, plus a kept check that does not stop.
	s("30/range", func(g *checksGen) probeCode { return g.probeArithRange("+", 100, 28, "30/add/stop", true, false) })
	s("30/range", func(g *checksGen) probeCode { return g.probeArithRange("+", -100, -29, "30/add/lo/stop", true, false) })
	s("30/range", func(g *checksGen) probeCode { return g.probeArithRange("-", -100, 29, "30/sub/stop", true, false) })
	s("30/range", func(g *checksGen) probeCode { return g.probeArithRange("-", 100, -28, "30/sub/hi/stop", true, false) })
	s("30/range", func(g *checksGen) probeCode { return g.probeArithRange("*", 11, 12, "30/mul/stop", true, false) })
	s("30/range", func(g *checksGen) probeCode { return g.probeArithRange("*", -11, 12, "30/mul/lo/stop", true, false) })
	s("30/range", func(g *checksGen) probeCode { return g.probeUnaryNegRange(-128, "30/neg/stop", true) })
	s("30/range", func(g *checksGen) probeCode { return g.probeConvRange(256, "30/conv/hi/stop", true) })
	s("30/range", func(g *checksGen) probeCode { return g.probeConvRange(-1, "30/conv/lo/stop", true) })
	s("30/range", func(g *checksGen) probeCode { return g.probeSelectRange(0, 4, true, "30/select/stop", true) })
	s("30/range", func(g *checksGen) probeCode { return g.probeSelectRange(-1, 3, false, "30/select/lo/stop", true) })
	s("30/range", func(g *checksGen) probeCode { return g.probeNestedRange("30/nested/stop", true) })
	q(func(g *checksGen) probeCode { return g.probeArithRange("+", 100, 27, "30/add/omit", false, false) })
	q(func(g *checksGen) probeCode { return g.probeArithRange("+", -100, -28, "30/add/lo/omit", false, false) })
	q(func(g *checksGen) probeCode { return g.probeArithRange("+", 100, 28, "30/add/stay-quiet", false, true) })
	q(func(g *checksGen) probeCode { return g.probeArithRange("-", -100, 28, "30/sub/omit", false, false) })
	q(func(g *checksGen) probeCode { return g.probeArithRange("-", 100, -27, "30/sub/hi/omit", false, false) })
	q(func(g *checksGen) probeCode { return g.probeArithRange("*", 11, 11, "30/mul/omit", false, false) })
	q(func(g *checksGen) probeCode { return g.probeArithRange("*", -11, 11, "30/mul/lo/omit", false, false) })
	q(func(g *checksGen) probeCode { return g.probeUnaryNegRange(-127, "30/neg/omit", false) })
	q(func(g *checksGen) probeCode { return g.probeConvRange(255, "30/conv/omit", false) })
	q(func(g *checksGen) probeCode { return g.probeConvRange(0, "30/conv/lo/omit", false) })
	q(func(g *checksGen) probeCode { return g.probeSelectRange(0, 3, true, "30/select/omit", false) })
	q(func(g *checksGen) probeCode { return g.probeSelectRange(0, 3, false, "30/select/lo/omit", false) })
	q(func(g *checksGen) probeCode { return g.probeNestedRange("30/nested/omit", false) })
	// Section 21.9: two column slices with different lengths in one loop.
	s("21.9/two-soa", func(g *checksGen) probeCode { return g.probeColTwoSlices(2, 4, true, "21.9/two-soa/short-first/stop") })
	s("21.9/two-soa", func(g *checksGen) probeCode { return g.probeColTwoSlices(4, 2, false, "21.9/two-soa/long-first/stop") })
	q(func(g *checksGen) probeCode {
		return g.probeColTwoSlices(2, 4, false, "21.9/two-soa/short-first/quiet")
	})
	q(func(g *checksGen) probeCode { return g.probeColTwoSlices(4, 2, true, "21.9/two-soa/long-first/quiet") })
	for _, group := range groups {
		ms := byGroup[group]
		n := len(ctxNames)
		if ms[0](&checksGen{rng: newRNG(0, 0), uses: map[string]bool{}}).noDefer {
			n--
		}
		for j := 0; j < max(len(ms), n); j++ {
			stops = append(stops, checkCase{group, j % n, ms[j%len(ms)]})
		}
	}
	return stops, quiet
}

func generateChecksProgram(seed uint64, index int) string {
	src, _ := generateChecksModel(seed, index)
	return src
}

// generateChecksModel returns a program and its probes in order. Only the last
// probe may stop: generation ends at the first one that does.
func generateChecksModel(seed uint64, index int) (string, []checkProbe) {
	g := &checksGen{rng: newRNG(seed^0x12a0c4ec5, index), uses: map[string]bool{}}
	n := 3 + g.rng.intn(5)
	if index < len(checksStops) {
		for k := 2 * index; k < 2*index+2; k++ {
			g.seq++
			g.emitProbe(checksQuiet[k%len(checksQuiet)](g), k/len(checksQuiet))
		}
		for tries := 0; tries < 20 && len(g.probes) < n-1; tries++ {
			if p := g.randProbe(); p.probe.stop == "" {
				g.emitProbe(p, -1)
			}
		}
		c := checksStops[index]
		g.seq++
		p := c.make(g)
		p.probe.group = c.group
		g.emitProbe(p, c.ctx)
	}
	for len(g.probes) < n && (len(g.probes) == 0 || g.probes[len(g.probes)-1].stop == "") {
		g.emitProbe(g.randProbe(), -1)
	}
	var sections []string
	if g.uses["Dv"] {
		sections = append(sections, helperFns["Dv"])
	}
	if g.uses["ColRow"] {
		sections = append(sections, helperFns["ColRow"])
	}
	if len(g.globals) > 0 {
		sections = append(sections, strings.Join(g.globals, "\n"))
	}
	for _, h := range []string{"make_row", "wipe", "shrink"} {
		if g.uses[h] {
			g.fns = append(g.fns, helperFns[h])
		}
	}
	sections = append(sections, g.fns...)
	var mainBuf strings.Builder
	mainBuf.WriteString("fn main() {\n    print(\"begin\")\n    arena ar(4096) {\n")
	for _, l := range g.mainB {
		mainBuf.WriteString("        " + l + "\n")
	}
	mainBuf.WriteString("    }\n    print(\"end\")\n}")
	sections = append(sections, mainBuf.String())
	src := strings.Join(sections, "\n\n") + "\n"
	for i := range g.probes {
		g.probes[i].stopLine, g.probes[i].stopCol = locateCheckStop(src, g.probes[i])
	}
	return src, g.probes
}

// locateCheckStop finds the 1-based line and column of p.stopTok inside
// p.stopExpr within probe p's region of src (rule 11.2).
func locateCheckStop(src string, p checkProbe) (int, int) {
	anchor := fmt.Sprintf("print(\"p%d\")", p.seq)
	if p.stopInFn {
		anchor = fmt.Sprintf("fn pf_%d(", p.seq)
	}
	lines := strings.Split(src, "\n")
	started := false
	for i, line := range lines {
		if !started {
			if strings.Contains(line, anchor) {
				started = true
			}
			continue
		}
		exprIdx := strings.Index(line, p.stopExpr)
		if exprIdx < 0 {
			continue
		}
		tokOff := strings.Index(p.stopExpr, p.stopTok)
		if p.stopTok != "[" && p.stopTok != "wrapping_shl" {
			if sp := strings.Index(p.stopExpr, " "+p.stopTok+" "); sp >= 0 {
				tokOff = sp + 1
			}
		}
		if tokOff >= 0 {
			return i + 1, exprIdx + tokOff + 1
		}
	}
	return 0, 0
}

// name gives prefix_<probe number>: with the underscore no name can spell a
// predeclared one such as i8 (4.x, E3002).
func (g *checksGen) name(prefix string) string { return fmt.Sprintf("%s_%d", prefix, g.seq) }
func (g *checksGen) pick(xs ...string) string  { return xs[g.rng.intn(len(xs))] }

func (g *checksGen) randForm() form {
	return []form{fLit, fLit, fLit, fParen, fGlobal, fGlobal, fLocal, fVar}[g.rng.intn(8)]
}

// number writes v in form f; typ is the type of a global, localTyp that of a local.
func (g *checksGen) number(v int, typ, localTyp string, f form, pre *[]string) string {
	switch f {
	case fLit:
		return fmt.Sprint(v)
	case fParen:
		return fmt.Sprintf("(%d)", v)
	case fGlobal, fDGlobal:
		n := fmt.Sprintf("g_%d_%d", g.seq, len(g.globals))
		g.globals = append(g.globals, fmt.Sprintf("let %s: %s = %d", n, typ, v))
		return n
	case fVar:
		n := fmt.Sprintf("%s_%d", g.name("v"), len(*pre))
		*pre = append(*pre, fmt.Sprintf("var %s: %s = %d", n, localTyp, v))
		return n
	default:
		n := fmt.Sprintf("%s_%d", g.name("k"), len(*pre))
		*pre = append(*pre, fmt.Sprintf("let %s: %s = %d", n, localTyp, v))
		return n
	}
}

func elems(n int) string {
	s := make([]string, n)
	for i := range s {
		s[i] = fmt.Sprint(10 * (i + 1))
	}
	return "[" + strings.Join(s, ", ") + "]"
}

// relLabel names v relative to a length n.
func relLabel(v, n int) string {
	switch {
	case v < 0:
		return fmt.Sprint(v)
	case v >= n-1 && v <= n+1:
		return []string{"N-1", "N", "N+1"}[v-n+1]
	}
	return "in"
}

func (g *checksGen) randProbe() probeCode {
	g.seq++
	r := g.rng
	n := 1 + r.intn(4)
	switch r.intn(11) {
	case 0:
		n++
		return g.probeConstIndex(n, []int{r.intn(n), n - 1, 0, n, -1, n + 1}[r.intn(6)], g.randForm(), r.chance(1, 3))
	case 1, 2:
		mode := []int{eSelf, eSelf, eOther, eSelfPlus1, eNumber}[r.intn(5)]
		return g.probeLoop(g.pick("a", "a", "s", "t"), n, []int{0, 0, 1, -1}[r.intn(4)], g.randForm(),
			mode, max(1, n-1+r.intn(3)), g.randForm())
	case 3:
		return g.probeList(r.intn(len(listVariants)), n, r.intn(n))
	case 4:
		return g.probeOtherLoop(g.pick("a", "s"), n, max(1, n-1+r.intn(3)))
	case 5:
		pi, distinct := intPrims[r.intn(len(intPrims))], r.chance(1, 6)
		if distinct {
			pi = intPrims[2]
		}
		xs, ks := []string{pi.maxLit, "7", "0"}, []int{0, 1, 2, 3}
		if pi.signed {
			xs, ks = []string{pi.minLit, pi.minLit, pi.maxLit, "-7", "7"}, []int{0, 0, -1, -1, 1, -2, 2, 3}
		}
		f := g.randForm()
		if distinct && f == fGlobal {
			f = fDGlobal
		}
		return g.probeDiv(pi, distinct, g.pick(xs...), ks[r.intn(len(ks))], f, g.pick(divOps...))
	case 6:
		return g.probeViewIndex(g.pick("s", "t", "l"), n, []int{0, n - 1, n, -1}[r.intn(4)], g.randForm())
	case 7:
		return g.probeDerived(g.pick("a", "s", "t"), n, []int{1, -1}[r.intn(2)])
	case 8:
		isSlice := r.chance(1, 2)
		if r.chance(1, 5) {
			return g.probeColIndex(isSlice, 0, 0, g.randForm(), r.chance(1, 2))
		}
		return g.probeColIndex(isSlice, n, []int{0, n - 1, n, -1}[r.intn(4)], g.randForm(), r.chance(1, 2))
	case 9:
		mode := []int{eSelf, eSelf, eOther, eSelfPlus1, eNumber}[r.intn(5)]
		return g.probeColLoop(r.chance(1, 2), n, []int{0, 0, 1, -1}[r.intn(4)], g.randForm(),
			mode, max(1, n-1+r.intn(3)), g.randForm())
	default:
		pi := intPrims[r.intn(len(intPrims))]
		w := pi.bits
		xs := []string{"0", "1", pi.maxLit}
		if pi.signed {
			xs = append(xs, "-1", pi.minLit)
		}
		return g.probeShift(pi, []int{w - 1, w - 1, w, w, w + 1, 0, 1, w / 2}[r.intn(8)], g.pick(xs...), g.pick(shiftOps...), g.randForm())
	}
}

// boundsProbe models one index: R0201 left out if leftOut, and a stop if stops.
func boundsProbe(item, key string, leftOut, stops bool) checkProbe {
	p := checkProbe{item: item, key: key}
	p.code("R0201", leftOut)
	if stops {
		p.stop = "R0201"
	}
	return p
}

// seqElemStr returns the printed value of element idx in a sequence of kind and length n.
func seqElemStr(kind string, n, idx int) string {
	switch kind {
	case "a":
		return fmt.Sprint(10 * (idx + 1))
	case "t":
		return fmt.Sprint(int('a') + idx)
	case "s":
		return fmt.Sprint(5 + n + 7*idx)
	case "l":
		return fmt.Sprint(3*idx + 1)
	case "ca":
		return fmt.Sprint(10 + n + 7*idx)
	case "cs":
		return fmt.Sprint(20 + n + 7*idx)
	default:
		panic("seqElemStr: unknown kind " + kind)
	}
}

// colElemAStr returns the printed value of column a at element idx of a column array or slice.
func colElemAStr(kind string, idx int) string {
	switch kind {
	case "ca":
		return fmt.Sprint(1 + 2*idx)
	case "cs":
		return fmt.Sprint(2 + 3*idx)
	default:
		panic("colElemAStr: unknown kind " + kind)
	}
}

// probeConstIndex: 30.2 item 6, a[k] with an array of length n and k from 0 to
// n - 1, or just outside (-1, n, n + 1), or a local that is no known number.
func (g *checksGen) probeConstIndex(n, k int, f form, assign bool) probeCode {
	var p probeCode
	a := g.name("a")
	p.pre = append(p.pre, fmt.Sprintf("%s %s: [%d]%s = %s", map[bool]string{false: "let", true: "var"}[assign], a, n,
		g.pick("i64", "i32", "u8"), elems(n)))
	idx := g.number(k, g.indexType(k), "i64", f, &p.pre)
	if assign {
		p.pre = append(p.pre, fmt.Sprintf("%s[%s] = 7", a, idx))
		// The element stored, if it is one, so that a store left out or misplaced shows.
		p.expr, p.opInPre = a+"[0]", true
		if k >= 0 && k < n {
			p.expr = fmt.Sprintf("%s[%d]", a, k)
		}
	} else {
		p.expr = fmt.Sprintf("%s[%s]", a, idx)
	}
	p.probe = boundsProbe("1", fmt.Sprintf("1/%s/%s", relLabel(k, n), formNames[f]), knownForm(f) && k >= 0 && k < n, k < 0 || k >= n)
	p.probe.stopTok = "["
	if assign {
		p.probe.stopExpr = fmt.Sprintf("%s[%s] = 7", a, idx)
	} else {
		p.probe.stopExpr = p.expr
	}
	if p.probe.stop == "" {
		if assign {
			p.probe.out = []string{"7"}
		} else {
			p.probe.out = []string{seqElemStr("a", n, k)}
		}
	}
	return p
}

func (g *checksGen) indexType(k int) string {
	if k < 0 {
		return g.pick("i64", "i8")
	}
	return g.pick("i64", "i32", "u8")
}

// probeViewIndex: a known index into a slice, string or list (kind s, t, l),
// to which 30.2 item 6 does not apply: the check stays.
func (g *checksGen) probeViewIndex(kind string, n, k int, f form) probeCode {
	var p probeCode
	name := g.name("l")
	if kind == "l" {
		p.setup = append(p.setup, fmt.Sprintf("var %s: List[i64] = alloc_list(mut ar, %d)", name, n+1))
		for j := 0; j < n; j++ {
			p.setup = append(p.setup, fmt.Sprintf("append(mut %s, %d)", name, 3*j+1))
		}
		p.params, p.args = []string{name + ": mut List[i64]"}, []string{"mut " + name}
	} else {
		name = g.seqOf(kind, n, &p).name
	}
	p.expr = fmt.Sprintf("%s[%s]", name, g.number(k, g.indexType(k), "i64", f, &p.pre))
	p.probe = boundsProbe("1-view", fmt.Sprintf("1v/%s/%s/%s", kind, relLabel(k, n), formNames[f]), false, k < 0 || k >= n)
	p.probe.stopExpr, p.probe.stopTok = p.expr, "["
	if p.probe.stop == "" {
		p.probe.out = []string{seqElemStr(kind, n, k)}
	}
	return p
}

// colSeqOf makes a column array ("ca") or column slice ("cs") of length n
// whose elements depend on the index in both columns a and b.
func (g *checksGen) colSeqOf(isSlice bool, n int, mut bool, p *probeCode) seqVal {
	g.uses["ColRow"] = true
	kind := "ca"
	if isSlice {
		kind = "cs"
	}
	v := seqVal{name: fmt.Sprintf("%s_%d", g.name(kind), len(p.pre)+len(p.setup)), n: n}
	if !isSlice {
		if n == 0 {
			kw := "let"
			if mut {
				kw = "var"
			}
			p.pre = append(p.pre, fmt.Sprintf("%s %s: soa [0]ColRow = zeroed()", kw, v.name))
			return v
		}
		p.pre = append(p.pre, fmt.Sprintf("var %s: soa [%d]ColRow = filled(ColRow{a: 1, b: %d})", v.name, n, 10+n))
		for j := 0; j < n; j++ {
			p.pre = append(p.pre, fmt.Sprintf("%s[%d] = ColRow{a: %d, b: %d}", v.name, j, 1+2*j, 10+n+7*j))
		}
		return v
	}
	mode, argPref := "ref", ""
	if mut {
		mode, argPref = "mut", "mut "
	}
	if n == 0 {
		kw := "let"
		if mut {
			kw = "var"
		}
		p.setup = append(p.setup, fmt.Sprintf("%s %s: soa []ColRow = alloc_zeroed(mut ar, 0)", kw, v.name))
	} else {
		p.setup = append(p.setup, fmt.Sprintf("var %s: soa []ColRow = alloc_filled(mut ar, %d, ColRow{a: 1, b: %d})", v.name, n, 20+n))
		for j := 0; j < n; j++ {
			p.setup = append(p.setup, fmt.Sprintf("%s[%d] = ColRow{a: %d, b: %d}", v.name, j, 2+3*j, 20+n+7*j))
		}
	}
	p.params = append(p.params, fmt.Sprintf("%s: %s soa []ColRow", v.name, mode))
	p.args = append(p.args, argPref+v.name)
	return v
}

// probeColIndex: bounds check on a column array (30.2 item 6) or column slice
// (21.1, 21.3). When store is true, writes via make_row(77) so a stopping store
// is seen to stop before evaluating its right-hand side or writing; on a quiet
// store, prints both columns of the stored element and of one neighbour.
func (g *checksGen) probeColIndex(isSlice bool, n, k int, f form, store bool) probeCode {
	var p probeCode
	c := g.colSeqOf(isSlice, n, store, &p)
	idx := g.number(k, g.indexType(k), "i64", f, &p.pre)
	kind, item := "ca", "1-soa"
	if isSlice {
		kind, item = "cs", "1-soa-slice"
	}
	mode := "read"
	nb := -1
	if store {
		mode = "store"
		g.uses["make_row"] = true
		p.pre = append(p.pre, fmt.Sprintf("%s[%s] = make_row(77)", c.name, idx))
		p.opInPre = true
		if k >= 0 && k < n {
			p.pre = append(p.pre, fmt.Sprintf("print(%s[%d].a)", c.name, k))
			if n > 1 {
				nb = k - 1
				if nb < 0 {
					nb = k + 1
				}
				p.pre = append(p.pre, fmt.Sprintf("print(%s[%d].b)", c.name, k))
				p.pre = append(p.pre, fmt.Sprintf("print(%s[%d].a)", c.name, nb))
				p.expr = fmt.Sprintf("%s[%d].b", c.name, nb)
			} else {
				p.expr = fmt.Sprintf("%s[%d].b", c.name, k)
			}
		} else if n > 0 {
			p.expr = c.name + "[0].b"
		} else {
			p.expr = c.name + ".len"
		}
	} else {
		p.pre = append(p.pre, fmt.Sprintf("print(%s[%s].a)", c.name, idx))
		p.opInPre = true
		p.expr = fmt.Sprintf("%s[%s].b", c.name, idx)
	}
	leftOut := !isSlice && knownForm(f) && k >= 0 && k < n
	stops := k < 0 || k >= n
	p.probe = boundsProbe(item, fmt.Sprintf("%s/%s/%s/%s", item, mode, relLabel(k, n), formNames[f]), leftOut, stops)
	p.probe.stopTok = "["
	if store {
		p.probe.stopExpr = fmt.Sprintf("%s[%s] = make_row(77)", c.name, idx)
	} else {
		p.probe.stopExpr = fmt.Sprintf("print(%s[%s].a)", c.name, idx)
	}
	if !stops {
		if store {
			p.probe.out = []string{"eval_rhs", "77", "77"}
			if nb >= 0 {
				p.probe.out = append(p.probe.out, colElemAStr(kind, nb), seqElemStr(kind, n, nb))
			}
		} else {
			p.probe.out = []string{colElemAStr(kind, k), seqElemStr(kind, n, k)}
		}
	}
	return p
}

// probeColLoop: bounds check in a loop over a column array (30.2 item 6) or column slice (30.2 item 7, 21.1).
func (g *checksGen) probeColLoop(isSlice bool, n, kv int, kf form, mode, ev int, ef form) probeCode {
	var p probeCode
	c := g.colSeqOf(isSlice, n, false, &p)
	kind := "ca"
	if isSlice {
		kind = "cs"
	}
	k := g.number(kv, "i64", "i64", kf, &p.pre)
	var e, eLabel string
	eOK := false
	if mode == eSelfPlus1 && !isSlice {
		mode = eNumber
	}
	switch mode {
	case eSelf:
		e, ev, eOK, eLabel = c.name+".len", n, true, "len"
		if ef != fLit {
			e, ef = "("+e+")", fParen
		}
	case eOther:
		o := g.colSeqOf(isSlice, ev, false, &p)
		e, eOK, eLabel = o.name+".len", !isSlice && ev <= n, map[bool]string{false: "other<=", true: "other>"}[ev > n]
	case eSelfPlus1:
		e, ev, eLabel = fmt.Sprintf("(%s.len + 1)", c.name), n+1, "len+1"
	default:
		e, eLabel = g.number(ev, "i64", "i64", ef, &p.pre), relLabel(ev, n)
		eOK = knownForm(ef) && !isSlice && ev <= n
	}
	i := g.name("i")
	p.pre = append(p.pre, fmt.Sprintf("for %s in %s..%s {\n    print(%s[%s].a)\n    print(%s[%s].b)\n}", i, k, e, c.name, i, c.name, i))
	p.probe = boundsProbe("2-soa", fmt.Sprintf("2-soa/%s/k%d/%s/%s/%s", kind, kv, formNames[kf], eLabel, formNames[ef]),
		knownForm(kf) && kv >= 0 && eOK, kv < ev && (kv < 0 || ev > n))
	p.probe.stopExpr, p.probe.stopTok = fmt.Sprintf("print(%s[%s].a)", c.name, i), "["
	if p.probe.stop == "" {
		for idx := kv; idx < ev; idx++ {
			p.probe.out = append(p.probe.out, colElemAStr(kind, idx), seqElemStr(kind, n, idx))
		}
	} else if kv >= 0 {
		for idx := kv; idx < n; idx++ {
			p.probe.out = append(p.probe.out, colElemAStr(kind, idx), seqElemStr(kind, n, idx))
		}
	}
	return p
}

type seqVal struct {
	name string
	n    int
}

// seqOf makes an array ("a"), a slice ("s") or a string ("t") of length n.
func (g *checksGen) seqOf(kind string, n int, p *probeCode) seqVal {
	v := seqVal{name: fmt.Sprintf("%s_%d", g.name(kind), len(p.pre)+len(p.setup)), n: n}
	switch kind {
	case "a":
		p.pre = append(p.pre, fmt.Sprintf("let %s: [%d]i64 = %s", v.name, n, elems(n)))
	case "t":
		p.pre = append(p.pre, fmt.Sprintf("let %s: str = %q", v.name, "abcdefgh"[:n]))
	default:
		p.setup = append(p.setup, fmt.Sprintf("var %s: []i64 = alloc_zeroed(mut ar, %d)", v.name, n))
		for j := 0; j < n; j++ {
			p.setup = append(p.setup, fmt.Sprintf("%s[%d] = %d", v.name, j, 5+n+7*j))
		}
		p.params = append(p.params, v.name+": ref []i64")
		p.args = append(p.args, v.name)
	}
	return v
}

// The ends of probeLoop: a.len, the .len of another sequence of length ev,
// (a.len + 1), or the number ev.
const (
	eSelf = iota
	eOther
	eSelfPlus1
	eNumber
)

// probeLoop: 30.2 items 6 and 7, a[i] in `for i in k..e` over an array (e a known number
// or the .len of an array) or over a slice or string (e is a.len), with starts
// and ends on both sides of the rule. For eSelf, ef is fLit or fParen.
func (g *checksGen) probeLoop(kind string, n, kv int, kf form, mode, ev int, ef form) probeCode {
	var p probeCode
	a := g.seqOf(kind, n, &p)
	k := g.number(kv, "i64", "i64", kf, &p.pre)
	var e, eLabel string
	eOK := false
	if mode == eSelfPlus1 && kind == "a" {
		mode = eNumber
	}
	switch mode {
	case eSelf:
		e, ev, eOK, eLabel = a.name+".len", n, true, "len"
		if ef != fLit {
			e, ef = "("+e+")", fParen
		}
	case eOther:
		o := g.seqOf(kind, ev, &p)
		e, eOK, eLabel = o.name+".len", kind == "a" && ev <= n, map[bool]string{false: "other<=", true: "other>"}[ev > n]
	case eSelfPlus1:
		e, ev, eLabel = fmt.Sprintf("(%s.len + 1)", a.name), n+1, "len+1"
	default:
		e, eLabel = g.number(ev, "i64", "i64", ef, &p.pre), relLabel(ev, n)
		eOK = knownForm(ef) && kind == "a" && ev <= n
	}
	i := g.name("i")
	access := fmt.Sprintf("print(%s[%s])", a.name, i)
	if g.rng.chance(1, 3) {
		access = fmt.Sprintf("for %s in 0..1 {\n        %s\n    }", g.name("j"), access)
	}
	p.pre = append(p.pre, fmt.Sprintf("for %s in %s..%s {\n    %s\n}", i, k, e, access))
	p.probe = boundsProbe("2", fmt.Sprintf("2/%s/k%d/%s/%s/%s", kind, kv, formNames[kf], eLabel, formNames[ef]),
		knownForm(kf) && kv >= 0 && eOK, kv < ev && (kv < 0 || ev > n))
	p.probe.stopExpr, p.probe.stopTok = fmt.Sprintf("print(%s[%s])", a.name, i), "["
	if p.probe.stop == "" {
		for idx := kv; idx < ev; idx++ {
			p.probe.out = append(p.probe.out, seqElemStr(kind, n, idx))
		}
	} else if kv >= 0 {
		for idx := kv; idx < n; idx++ {
			p.probe.out = append(p.probe.out, seqElemStr(kind, n, idx))
		}
	}
	return p
}

// probeDerived: a[i + 1] or a[i - 1] in `for i in 0..a.len`; it stops at one
// end. For an array the range of the index goes one past that end (30.2 item
// 6); for the others the index is not the loop variable (item 7).
func (g *checksGen) probeDerived(kind string, n, off int) probeCode {
	var p probeCode
	a, i := g.seqOf(kind, n, &p), g.name("i")
	sign := map[bool]string{true: "+", false: "-"}[off > 0]
	p.pre = append(p.pre, fmt.Sprintf("for %s in 0..%s.len {\n    print(%s[%s %s 1])\n}", i, a.name, a.name, i, sign))
	p.probe = boundsProbe("2-derived", fmt.Sprintf("2d/%s/%s1", kind, sign), false, n > 0)
	p.probe.stopExpr, p.probe.stopTok = fmt.Sprintf("print(%s[%s %s 1])", a.name, i, sign), "["
	if p.probe.stop != "" {
		if off > 0 {
			for idx := 0; idx < n-1; idx++ {
				p.probe.out = append(p.probe.out, seqElemStr(kind, n, idx+1))
			}
		}
	}
	return p
}

const listOther = 0

var listVariants = []string{"other", "clear", "defer", "wipe", "inner", "shrink"}

// probeList: 30.2 item 7 for a list, whose check may be left out only if the body
// has no mut argument that is the list. Variant listOther changes another
// list; the others clear it directly, in a defer, through a function, in an
// inner loop when i == at, or in a call inside print (shrink, before l[i]).
// `mut l[j]` is left out: see inbox/questions/0012.
func (g *checksGen) probeList(variant, n, at int) probeCode {
	p := probeCode{noDefer: true}
	l, m, i := g.name("l"), g.name("m"), g.name("i")
	p.setup = append(p.setup, fmt.Sprintf("var %s: List[i64] = alloc_list(mut ar, %d)", l, n+2))
	for j := 0; j < n; j++ {
		p.setup = append(p.setup, fmt.Sprintf("append(mut %s, %d)", l, 3*j+1))
	}
	p.params, p.args = []string{l + ": mut List[i64]"}, []string{"mut " + l}
	clearAt := fmt.Sprintf("if %s == %d {\n        clear(mut %s)\n    }", i, at, l)
	var body string
	switch listVariants[variant] {
	case "other":
		p.setup = append(p.setup, fmt.Sprintf("var %s: List[i64] = alloc_list(mut ar, %d)", m, n))
		p.params, p.args = append(p.params, m+": mut List[i64]"), append(p.args, "mut "+m)
		body, at = fmt.Sprintf("append(mut %s, %s[%s])\n    print(%s.len)\n    print(%s[%s.len - 1])", m, l, i, m, m, m), n-1
	case "clear":
		body = fmt.Sprintf("print(%s[%s])\n    %s", l, i, clearAt)
	case "defer":
		body, at = fmt.Sprintf("defer clear(mut %s)\n    print(%s[%s])", l, l, i), 0
	case "wipe":
		g.uses["wipe"] = true
		body = fmt.Sprintf("print(%s[%s])\n    if %s == %d {\n        wipe(mut %s)\n    }", l, i, i, at, l)
	case "inner":
		body = fmt.Sprintf("print(%s[%s])\n    for %s in 0..1 {\n        %s\n    }", l, i, g.name("j"),
			strings.ReplaceAll(clearAt, "\n", "\n    "))
	default:
		g.uses["shrink"] = true
		body, at = fmt.Sprintf("print(shrink(mut %s))\n    print(%s[%s])", l, l, i), -1
	}
	p.pre = []string{fmt.Sprintf("for %s in 0..%s.len {\n    %s\n}", i, l, body)}
	p.probe = boundsProbe("2-list", "2-list/"+listVariants[variant], variant == listOther, variant != listOther && at+1 < n)
	p.probe.stopTok = "["
	if variant == listOther {
		p.probe.stopExpr = fmt.Sprintf("%s[%s]", l, i)
	} else {
		p.probe.stopExpr = fmt.Sprintf("print(%s[%s])", l, i)
	}
	if p.probe.stop == "" {
		for idx := 0; idx < n; idx++ {
			if variant == listOther {
				p.probe.out = append(p.probe.out, fmt.Sprint(idx+1), seqElemStr("l", n, idx))
			} else {
				p.probe.out = append(p.probe.out, seqElemStr("l", n, idx))
			}
		}
	} else {
		if at < 0 {
			p.probe.out = []string{"true"}
		} else {
			for idx := 0; idx <= at; idx++ {
				p.probe.out = append(p.probe.out, seqElemStr("l", n, idx))
			}
		}
	}
	return p
}

// probeOtherLoop: 30.2 items 6 and 7 with the loop variable of an inner loop over another
// sequence of length m; for arrays, the check may be left out only if m <= n.
func (g *checksGen) probeOtherLoop(kind string, n, m int) probeCode {
	var p probeCode
	a, b := g.seqOf(kind, n, &p), g.seqOf(kind, m, &p)
	i, j := g.name("i"), g.name("j")
	p.pre = append(p.pre, fmt.Sprintf("for %s in 0..%s.len {\n    print(%s[%s])\n    for %s in 0..%s.len {\n        print(%s[%s])\n    }\n}",
		i, a.name, a.name, i, j, b.name, a.name, j))
	p.probe = boundsProbe("2-other", fmt.Sprintf("2-other/%s/%v", kind, m > n), kind == "a" && m <= n, m > n)
	p.probe.stopExpr, p.probe.stopTok = fmt.Sprintf("print(%s[%s])", a.name, j), "["
	if p.probe.stop == "" {
		for idx := 0; idx < n; idx++ {
			p.probe.out = append(p.probe.out, seqElemStr(kind, n, idx))
			for jdx := 0; jdx < m; jdx++ {
				p.probe.out = append(p.probe.out, seqElemStr(kind, n, jdx))
			}
		}
	} else if n > 0 {
		p.probe.out = append(p.probe.out, seqElemStr(kind, n, 0))
		for jdx := 0; jdx < n; jdx++ {
			p.probe.out = append(p.probe.out, seqElemStr(kind, n, jdx))
		}
	}
	return p
}

// probeDiv: 30.2 items 2 and 3, x op k for op in /, %, /=, %=. With distinct, the type is
// Dv, whose base type is pi. R0102 may go if k is known and not 0, R0101 if
// k is known and not -1.
func (g *checksGen) probeDiv(pi primInfo, distinct bool, x string, kv int, f form, op string) probeCode {
	var p probeCode
	typ, wrap := pi.name, "%s"
	if distinct {
		g.uses["Dv"], typ, wrap = true, "Dv", "i32(%s)"
	}
	k := g.number(kv, typ, typ, f, &p.pre)
	v := g.name("x")
	if strings.HasSuffix(op, "=") {
		p.pre = append(p.pre, fmt.Sprintf("var %s: %s = %s", v, typ, x), fmt.Sprintf("%s %s %s", v, op, k))
		p.expr, p.opInPre = fmt.Sprintf(wrap, v), true
	} else {
		p.pre = append(p.pre, fmt.Sprintf("let %s: %s = %s", v, typ, x))
		p.expr = fmt.Sprintf(wrap, v+" "+op+" "+k)
	}
	xl := map[bool]string{false: "x", true: "min"}[pi.signed && x == pi.minLit]
	p.probe = checkProbe{item: "3", key: fmt.Sprintf("3/%s/%s/%d/%s/%s", typ, op, kv, xl, formNames[f])}
	known := knownForm(f)
	// Rule 30.1: left operand of op= is a place (range of its type); initialized `let` has [x, x].
	// Rule 30.2 item 3: R0101 left out if al > typeMin or -1 is not in [bl, bh].
	isAssign := strings.HasSuffix(op, "=")
	xMayBeMin := isAssign || (pi.signed && x == pi.minLit)
	if pi.signed {
		p.probe.code("R0101", !xMayBeMin || (known && kv != -1))
	}
	p.probe.code("R0102", known && kv != 0)
	p.probe.stopExpr, p.probe.stopTok = v+" "+op+" "+k, op
	if kv == 0 {
		p.probe.stop = "R0102"
	} else if kv == -1 && xl == "min" {
		p.probe.stop = "R0101"
	} else {
		xv, _ := new(big.Int).SetString(x, 10)
		bv := big.NewInt(int64(kv))
		var res *big.Int
		if strings.HasPrefix(op, "/") {
			res = new(big.Int).Quo(xv, bv)
		} else {
			res = new(big.Int).Rem(xv, bv)
		}
		p.probe.out = []string{res.String()}
	}
	return p
}

// probeShift: x op av; R0103 may go if av is known and below the bit width
// (30.2 item 4). R0101 of << goes by the ranges of both sides (item 1), which
// the model does not work out: it counts the check as kept.
func (g *checksGen) probeShift(pi primInfo, av int, x, op string, f form) probeCode {
	var p probeCode
	amt := g.number(av, g.pick("u32", "u8"), "u32", f, &p.pre)
	v := g.name("x")
	switch op {
	case "wrapping_shl":
		p.pre = append(p.pre, fmt.Sprintf("let %s: %s = %s", v, pi.name, x))
		p.expr = fmt.Sprintf("wrapping_shl(%s, %s)", v, amt)
	case "<<", ">>":
		p.pre = append(p.pre, fmt.Sprintf("let %s: %s = %s", v, pi.name, x))
		p.expr = v + " " + op + " " + amt
	default:
		p.pre = append(p.pre, fmt.Sprintf("var %s: %s = %s", v, pi.name, x), fmt.Sprintf("%s %s %s", v, op, amt))
		p.expr, p.opInPre = v, true
	}
	w := pi.bits
	aLabel := fmt.Sprint(av)
	if av >= w-1 {
		aLabel = []string{"W-1", "W", "W+1"}[av-w+1]
	}
	p.probe = checkProbe{item: "4", key: fmt.Sprintf("4/%s/%s/%s/%s", pi.name, op, aLabel, formNames[f])}
	shl := strings.HasPrefix(op, "<<")
	if shl {
		// Rule 30.2 item 1: R0101 of << left out if bh < bits, bl >= 0, and
		// al*2^bl, al*2^bh, ah*2^bl, ah*2^bh all lie in the type range.
		isAssign := strings.HasSuffix(op, "=")
		r0101Omit := false
		if knownForm(f) && av >= 0 && av < w {
			if isAssign {
				r0101Omit = !shiftOverflows(pi.minLit, av, pi) && !shiftOverflows(pi.maxLit, av, pi)
			} else {
				r0101Omit = !shiftOverflows(x, av, pi)
			}
		}
		p.probe.code("R0101", r0101Omit)
	}
	p.probe.code("R0103", knownForm(f) && av < w)
	if av >= w {
		p.probe.stop = "R0103"
	} else if shl && shiftOverflows(x, av, pi) {
		p.probe.stop = "R0101"
	} else {
		p.probe.out = []string{shiftResultStr(x, av, op, pi)}
	}
	p.probe.stopTok = op
	if op == "wrapping_shl" {
		p.probe.stopExpr = p.expr
	} else {
		p.probe.stopExpr = v + " " + op + " " + amt
	}
	return p
}

// probeArithRange: rules 30.1 and 30.2 item 1 for +, -, * on i8 just inside and
// just past [-128, 127]. When stayQuiet is true, the range exceeds i8 so R0101
// stays, while the runtime value stays in range. Part of the probes draw a
// real range via select.
func (g *checksGen) probeArithRange(op string, av, bv int, key string, stops, stayQuiet bool) probeCode {
	var p probeCode
	a, b := g.name("a"), g.name("b")
	useRange := stayQuiet || g.rng.chance(1, 2)
	runA := av
	if useRange {
		c := g.name("c")
		if av >= 0 {
			cond := "false"
			if stayQuiet {
				cond = "true"
				runA = av - 2
			}
			p.pre = append(p.pre,
				fmt.Sprintf("var %s: bool = %s", c, cond),
				fmt.Sprintf("let %s: i8 = select(%s, %d, %d)", a, c, av-2, av),
			)
		} else {
			cond := "true"
			if stayQuiet {
				cond = "false"
				runA = av + 2
			}
			p.pre = append(p.pre,
				fmt.Sprintf("var %s: bool = %s", c, cond),
				fmt.Sprintf("let %s: i8 = select(%s, %d, %d)", a, c, av, av+2),
			)
		}
	} else {
		p.pre = append(p.pre, fmt.Sprintf("let %s: i8 = %d", a, av))
	}
	p.pre = append(p.pre, fmt.Sprintf("let %s: i8 = %d", b, bv))
	p.expr = fmt.Sprintf("%s %s %s", a, op, b)
	p.probe = checkProbe{item: "30-range", key: key}
	p.probe.code("R0101", !stops && !stayQuiet)
	p.probe.stopExpr, p.probe.stopTok = p.expr, op
	if stops {
		p.probe.stop = "R0101"
	} else {
		var res int
		switch op {
		case "+":
			res = runA + bv
		case "-":
			res = runA - bv
		case "*":
			res = runA * bv
		}
		p.probe.out = []string{fmt.Sprint(res)}
	}
	return p
}

// probeUnaryNegRange: rules 30.1 and 30.2 item 1 for unary - on i8 (-127 vs -128).
// Part of the probes draw a real range via select.
func (g *checksGen) probeUnaryNegRange(av int, key string, stops bool) probeCode {
	var p probeCode
	a := g.name("a")
	if g.rng.chance(1, 2) {
		c := g.name("c")
		p.pre = append(p.pre,
			fmt.Sprintf("var %s: bool = true", c),
			fmt.Sprintf("let %s: i8 = select(%s, %d, 0)", a, c, av),
		)
	} else {
		p.pre = append(p.pre, fmt.Sprintf("let %s: i8 = %d", a, av))
	}
	p.expr = "-" + a
	p.probe = checkProbe{item: "30-range", key: key}
	p.probe.code("R0101", !stops)
	p.probe.stopExpr, p.probe.stopTok = p.expr, "-"
	if stops {
		p.probe.stop = "R0101"
	} else {
		p.probe.out = []string{fmt.Sprint(-av)}
	}
	return p
}

// probeConvRange: rules 30.1 and 30.2 item 5 for u8(x) on i32 (0 and 255 vs -1 and 256).
// Part of the probes draw a real range via select.
func (g *checksGen) probeConvRange(val int, key string, stops bool) probeCode {
	var p probeCode
	x := g.name("x")
	if g.rng.chance(1, 2) {
		c := g.name("c")
		if val >= 128 {
			p.pre = append(p.pre,
				fmt.Sprintf("var %s: bool = false", c),
				fmt.Sprintf("let %s: i32 = select(%s, 0, %d)", x, c, val),
			)
		} else {
			p.pre = append(p.pre,
				fmt.Sprintf("var %s: bool = true", c),
				fmt.Sprintf("let %s: i32 = select(%s, %d, 10)", x, c, val),
			)
		}
	} else {
		p.pre = append(p.pre, fmt.Sprintf("let %s: i32 = %d", x, val))
	}
	p.expr = fmt.Sprintf("u8(%s)", x)
	p.probe = checkProbe{item: "30-range", key: key}
	p.probe.code("R0104", !stops)
	p.probe.stopExpr, p.probe.stopTok = p.expr, "u8"
	if stops {
		p.probe.stop = "R0104"
	} else {
		p.probe.out = []string{fmt.Sprint(val)}
	}
	return p
}

// probeSelectRange: rules 30.1 and 30.2 item 6 for select(c, lo, hi) indexing [4]i32
// at both ends, with part of the probes using a real-range arm.
func (g *checksGen) probeSelectRange(lo, hi int, pickHi bool, key string, stops bool) probeCode {
	var p probeCode
	a, c, k := g.name("a"), g.name("c"), g.name("k")
	cond := "true"
	picked := lo
	if pickHi {
		cond = "false"
		picked = hi
	}
	loExpr, hiExpr := fmt.Sprint(lo), fmt.Sprint(hi)
	p.pre = append(p.pre,
		fmt.Sprintf("let %s: [4]i32 = [10, 20, 30, 40]", a),
		fmt.Sprintf("var %s: bool = %s", c, cond),
	)
	if g.rng.chance(1, 2) {
		v := g.name("v")
		p.pre = append(p.pre, fmt.Sprintf("var %s: i64 = 1", v))
		if pickHi {
			loExpr = fmt.Sprintf("%s & 1", v)
		} else {
			hiExpr = fmt.Sprintf("(%s & 1) + 2", v)
		}
	}
	p.pre = append(p.pre, fmt.Sprintf("let %s: i64 = select(%s, %s, %s)", k, c, loExpr, hiExpr))
	p.expr = fmt.Sprintf("%s[%s]", a, k)
	p.probe = boundsProbe("30-range", key, !stops, stops)
	p.probe.stopExpr, p.probe.stopTok = p.expr, "["
	if !stops {
		p.probe.out = []string{fmt.Sprint(10 * (picked + 1))}
	}
	return p
}

// probeNestedRange: rules 30.1 and 30.2 nesting loop variable, conversion, *, +,
// unary -, select and u8() just inside [0, 255] vs -1.
func (g *checksGen) probeNestedRange(key string, stops bool) probeCode {
	var p probeCode
	c, i, x := g.name("c"), g.name("i"), g.name("x")
	bias := 3
	if stops {
		bias = 2
	}
	p.pre = append(p.pre,
		fmt.Sprintf("var %s: bool = false", c),
		fmt.Sprintf("for %s in 0..4 {\n    let %s: i32 = select(%s, i32(%s) * 2 + 1, -i32(%s) + %d)\n    print(u8(%s))\n}", i, x, c, i, i, bias, x),
	)
	p.probe = checkProbe{item: "30-range", key: key}
	p.probe.code("R0104", !stops)
	p.probe.stopExpr, p.probe.stopTok = fmt.Sprintf("u8(%s)", x), "u8"
	if stops {
		p.probe.stop = "R0104"
		p.probe.out = []string{"2", "1", "0"}
	} else {
		p.probe.out = []string{"3", "2", "1", "0"}
	}
	return p
}

// probeColTwoSlices: rule 21.9, two column slices of different lengths (n1 != n2)
// indexed in one loop. When the loop end is the shorter slice's .len, the fast
// copy runs cleanly; when it is the longer slice's .len, the second copy stops
// with R0201 at the shorter slice's index.
func (g *checksGen) probeColTwoSlices(n1, n2 int, useSecondLen bool, key string) probeCode {
	var p probeCode
	c1 := g.colSeqOf(true, n1, false, &p)
	c2 := g.colSeqOf(true, n2, false, &p)
	endName, ev := c1.name+".len", n1
	if useSecondLen {
		endName, ev = c2.name+".len", n2
	}
	i := g.name("i")
	p.pre = append(p.pre, fmt.Sprintf("for %s in 0..%s {\n    print(%s[%s].a)\n    print(%s[%s].b)\n}", i, endName, c1.name, i, c2.name, i))
	stops := ev > n1 || ev > n2
	p.probe = boundsProbe("21.9", key, false, stops)
	p.probe.stopTok = "["
	if useSecondLen {
		p.probe.stopExpr = fmt.Sprintf("print(%s[%s].a)", c1.name, i)
	} else {
		p.probe.stopExpr = fmt.Sprintf("print(%s[%s].b)", c2.name, i)
	}
	if !stops {
		for idx := 0; idx < ev; idx++ {
			p.probe.out = append(p.probe.out, colElemAStr("cs", idx), seqElemStr("cs", n2, idx))
		}
	} else if n1 < n2 {
		for idx := 0; idx < n1; idx++ {
			p.probe.out = append(p.probe.out, colElemAStr("cs", idx), seqElemStr("cs", n2, idx))
		}
	} else {
		for idx := 0; idx < n2; idx++ {
			p.probe.out = append(p.probe.out, colElemAStr("cs", idx), seqElemStr("cs", n2, idx))
		}
		p.probe.out = append(p.probe.out, colElemAStr("cs", n2))
	}
	return p
}

func shiftResultStr(x string, n int, op string, pi primInfo) string {
	v, _ := new(big.Int).SetString(x, 10)
	switch {
	case strings.HasPrefix(op, "<<"):
		return new(big.Int).Lsh(v, uint(n)).String()
	case strings.HasPrefix(op, ">>"):
		return new(big.Int).Rsh(v, uint(n)).String()
	default: // wrapping_shl
		res := new(big.Int).Lsh(v, uint(n))
		one := big.NewInt(1)
		mask := new(big.Int).Sub(new(big.Int).Lsh(one, uint(pi.bits)), one)
		res.And(res, mask)
		if pi.signed && res.Bit(pi.bits-1) == 1 {
			res.Sub(res, new(big.Int).Lsh(one, uint(pi.bits)))
		}
		return res.String()
	}
}

func shiftOverflows(x string, n int, pi primInfo) bool {
	v, _ := new(big.Int).SetString(x, 10)
	lo, _ := new(big.Int).SetString(pi.minLit, 10)
	hi, _ := new(big.Int).SetString(pi.maxLit, 10)
	v.Lsh(v, uint(n))
	return v.Cmp(lo) < 0 || v.Cmp(hi) > 0
}

func indent(lines []string, ind string) []string {
	var out []string
	for _, l := range lines {
		for _, s := range strings.Split(l, "\n") {
			out = append(out, ind+s)
		}
	}
	return out
}

// emitProbe puts a probe in main, a function, an inner loop or a defer:
// ctxNames[ctx], or a random one if ctx < 0. A list loop has no defer context;
// a probe with a mut argument is deferred as `defer print(expr)`.
func (g *checksGen) emitProbe(p probeCode, ctx int) {
	n := len(ctxNames)
	if p.noDefer {
		n--
	}
	if ctx < 0 {
		ctx = g.rng.intn(n)
	}
	p.probe.ctx, p.probe.seq = ctxNames[ctx%n], g.seq
	g.mainB = append(g.mainB, fmt.Sprintf("print(\"p%d\")", g.seq))
	g.mainB = append(g.mainB, p.setup...)
	stmts := p.pre
	if p.expr != "" {
		stmts = append(stmts[:len(stmts):len(stmts)], "print("+p.expr+")")
	}
	o := g.name("o")
	switch p.probe.ctx {
	case "main":
		g.mainB = append(g.mainB, indent(stmts, "")...)
	case "inner":
		g.mainB = append(g.mainB, fmt.Sprintf("for %s in 0..1 {", o))
		g.mainB = append(g.mainB, indent(stmts, "    ")...)
		g.mainB = append(g.mainB, "}")
	case "fn":
		p.probe.stopInFn = true
		g.addFn(p, stmts)
		g.mainB = append(g.mainB, fmt.Sprintf("%s(%s)", g.name("pf"), strings.Join(p.args, ", ")))
	default:
		g.mainB = append(g.mainB, fmt.Sprintf("for %s in 0..1 {", o))
		mutArg := strings.Contains(strings.Join(p.args, ","), "mut ")
		if p.expr != "" && !p.opInPre && (mutArg || g.rng.chance(1, 2)) {
			// defer print(expr): arguments evaluate when the block is left (7.12),
			// so print("d<seq>") runs first whether or not expr stops.
			p.probe.out = append([]string{fmt.Sprintf("d%d", g.seq)}, p.probe.out...)
			g.mainB = append(g.mainB, indent(p.pre, "    ")...)
			g.mainB = append(g.mainB, "    defer print("+p.expr+")")
		} else {
			// defer pf(...): print("d<seq>") runs before pf(...) runs at block exit.
			p.probe.out = append([]string{fmt.Sprintf("d%d", g.seq)}, p.probe.out...)
			p.probe.stopInFn = true
			g.addFn(p, stmts)
			g.mainB = append(g.mainB, fmt.Sprintf("    defer %s(%s)", g.name("pf"), strings.Join(p.args, ", ")))
		}
		g.mainB = append(g.mainB, fmt.Sprintf("    print(\"d%d\")", g.seq), "}")
	}
	g.probes = append(g.probes, p.probe)
}

func (g *checksGen) addFn(p probeCode, stmts []string) {
	f := fmt.Sprintf("fn %s(%s) {\n%s\n}", g.name("pf"), strings.Join(p.params, ", "),
		strings.Join(indent(stmts, "    "), "\n"))
	g.fns = append(g.fns, f)
}

// checksProgramCount is the number of checks programs of a run of count
// indices: at least one for every required case.
func checksProgramCount(count int) int { return max(count, len(checksStops)) }

// checksRequiredKeys lists, apart from the generator's own list, the cases of
// 12.10 that the default run must reach: stops just past each limit with each
// form, and quiet cases where the check may be left out.
func checksRequiredKeys() (stops, quiet []string) {
	for _, f := range []string{"lit", "paren", "global"} {
		stops = append(stops, "1/N/"+f, "1/-1/"+f, "2/a/k-1/"+f+"/len/lit", "2/a/k0/lit/N+1/"+f)
		quiet = append(quiet, "1/N-1/"+f, "2/a/k0/"+f+"/N/"+f)
	}
	stops = append(stops, "1/N+1/lit", "1/N/local", "2/a/k-1/local/len/lit", "2/a/k0/lit/N+1/local",
		"2/s/k0/lit/len+1/lit", "2/t/k0/global/len+1/lit", "2/s/k0/lit/N+1/lit", "1v/t/-1/paren",
		"2-other/a/true", "2-other/s/true", "2-list/clear", "2-list/defer", "2-list/wipe", "2-list/inner", "2-list/shrink",
		"3/Dv//=/-1/min/dglobal", "3/Dv/%/0/min/dglobal", "3/Dv/%=/-1/min/lit", "3/Dv///0/min/paren",
		"3/i32///-1/min/local", "3/i32/%=/0/min/local", "4/i32/<</W/local", "4/i32/<</W-1/lit",
		"1-soa/read/N/lit", "1-soa/store/-1/global", "1-soa/store/N/local",
		"1-soa-slice/read/N/lit", "1-soa-slice/store/N/global", "1-soa-slice/store/-1/paren",
		"2-soa/ca/k0/lit/N+1/lit", "2-soa/ca/k-1/global/len/lit",
		"2-soa/cs/k0/lit/len+1/lit", "2-soa/cs/k0/lit/other>/lit",
		"30/add/stop", "30/add/lo/stop", "30/sub/stop", "30/sub/hi/stop",
		"30/mul/stop", "30/mul/lo/stop", "30/neg/stop",
		"30/conv/hi/stop", "30/conv/lo/stop", "30/select/stop", "30/select/lo/stop", "30/nested/stop",
		"21.9/two-soa/short-first/stop", "21.9/two-soa/long-first/stop")
	quiet = append(quiet, "2-other/a/false", "2-other/s/false", "2-list/other", "3/Dv///-1/x/lit",
		"1-soa/store/N-1/lit", "1-soa/read/N-1/global", "1-soa-slice/read/N-1/lit",
		"2-soa/ca/k0/lit/len/lit", "2-soa/cs/k0/lit/len/lit",
		"30/add/omit", "30/add/lo/omit", "30/add/stay-quiet", "30/sub/omit", "30/sub/hi/omit",
		"30/mul/omit", "30/mul/lo/omit", "30/neg/omit",
		"30/conv/omit", "30/conv/lo/omit", "30/select/omit", "30/select/lo/omit", "30/nested/omit",
		"21.9/two-soa/short-first/quiet", "21.9/two-soa/long-first/quiet")
	for _, kind := range []string{"a", "s", "t"} {
		stops = append(stops, "2/"+kind+"/k0/lit/other>/lit", "2/"+kind+"/k-1/lit/len/lit", "2d/"+kind+"/+1", "2d/"+kind+"/-1")
		quiet = append(quiet, "2/"+kind+"/k0/lit/len/paren", "2/"+kind+"/k1/global/len/lit")
	}
	for _, kind := range []string{"s", "t", "l"} {
		stops = append(stops, "1v/"+kind+"/N/lit", "1v/"+kind+"/N/global")
	}
	for ti, pi := range intPrims {
		for oi, op := range divOps {
			f := formNames[(ti+oi)%3]
			if pi.signed {
				stops = append(stops, fmt.Sprintf("3/%s/%s/-1/min/%s", pi.name, op, f),
					fmt.Sprintf("3/%s/%s/0/min/%s", pi.name, op, formNames[(ti+oi+1)%3]))
			} else if oi == ti%4 {
				stops = append(stops, fmt.Sprintf("3/%s/%s/0/x/%s", pi.name, op, f))
			}
		}
		stops = append(stops, fmt.Sprintf("4/%s/%s/W/%s", pi.name, shiftOps[ti%5], formNames[ti%3]),
			fmt.Sprintf("4/%s/%s/W+1/%s", pi.name, shiftOps[(ti+2)%5], formNames[(ti+1)%3]))
		quiet = append(quiet, fmt.Sprintf("4/%s/%s/W-1/%s", pi.name, []string{">>", ">>=", "wrapping_shl"}[ti%3], formNames[(ti+2)%3]))
		if pi.signed {
			quiet = append(quiet, fmt.Sprintf("3/%s/%s/-1/x/%s", pi.name, divOps[ti], formNames[ti%3]),
				fmt.Sprintf("3/%s/%s/-2/min/%s", pi.name, divOps[3-ti], formNames[(ti+1)%3]))
		}
	}
	return stops, quiet
}

// TestChecksGeneratorModel checks, over the programs of the default run (seed
// 1, defaultRandomCount indices), that they are deterministic and declare no
// predeclared name; that each stop is one the model keeps; that every
// required case of 12.10 is reached, each stop as the last probe of a
// program; that every group of required stops ends a program in every
// context that applies; that every item is reached on the side where a check
// may be left out in every context; and, with the interpreter (which makes
// every check), that each program stops as the model says, in its last probe.
func TestChecksGeneratorModel(t *testing.T) {
	if generateChecksProgram(7, 3) != generateChecksProgram(7, 3) {
		t.Fatal("non-deterministic checks program")
	}
	runN := checksProgramCount(defaultRandomCount)
	seen := map[string]bool{}
	srcs := make([]string, runN)
	allProbes := make([][]checkProbe, runN)
	lasts := make([]checkProbe, runN)
	for i := range srcs {
		var probes []checkProbe
		srcs[i], probes = generateChecksModel(1, i)
		allProbes[i] = probes
		if bad := predeclaredDecls(srcs[i]); len(bad) > 0 {
			t.Errorf("index %d declares predeclared names %v (E3002)", i, bad)
		}
		lasts[i] = probes[len(probes)-1]
		for _, p := range probes {
			if p.stop != "" && !slices.Contains(p.kept, p.stop) {
				t.Errorf("index %d: probe %s stops with %s, a check the model leaves out", i, p.key, p.stop)
			}
			if p.stop == "" {
				seen["quiet/"+p.key] = true
				if len(p.omitted) > 0 {
					seen["omit/"+p.item+"/"+p.ctx] = true
				}
			}
		}
		if l := lasts[i]; l.stop != "" {
			seen["stop/"+l.key] = true
			seen["stay/"+l.item+"/"+l.ctx] = true
			seen["group/"+l.group+"/"+l.ctx] = true
		}
	}
	stops, quiet := checksRequiredKeys()
	for _, k := range stops {
		if !seen["stop/"+k] {
			t.Errorf("default run: required case %s of 12.10 never stops a program", k)
		}
	}
	for _, k := range quiet {
		if !seen["quiet/"+k] {
			t.Errorf("default run: required quiet case %s of 12.10 never reached", k)
		}
	}
	allCtxs := []string{"main", "fn", "inner", "defer"}
	noDeferCtxs := []string{"main", "fn", "inner"}
	wantGroupCtxs := []struct {
		group string
		ctxs  []string
	}{
		{"1/array", allCtxs},
		{"1/view", allCtxs},
		{"2/start<0", allCtxs},
		{"2/end>N", allCtxs},
		{"2/other.len", allCtxs},
		{"2/derived", allCtxs},
		{"2/other-loop", allCtxs},
		{"2-list", noDeferCtxs},
		{"3/-1", allCtxs},
		{"3/0", allCtxs},
		{"3/not-known", allCtxs},
		{"4/W", allCtxs},
		{"4/W+1", allCtxs},
		{"4/kept", allCtxs},
		{"1/soa-array", allCtxs},
		{"1/soa-slice", allCtxs},
		{"2/soa-loop", allCtxs},
		{"30/range", allCtxs},
		{"21.9/two-soa", allCtxs},
	}
	for _, want := range wantGroupCtxs {
		for _, ctx := range want.ctxs {
			if !seen["group/"+want.group+"/"+ctx] {
				t.Errorf("default run: group %s never stops in context %s", want.group, ctx)
			}
		}
	}
	for _, item := range []string{"1", "1-view", "2", "2-derived", "2-list", "2-other", "3", "4"} {
		for ci, ctx := range ctxNames {
			if ci < 3 || item != "2-list" {
				if !seen["stay/"+item+"/"+ctx] {
					t.Errorf("default run: item %s never stops just past its limit in context %s", item, ctx)
				}
				if !strings.Contains(item, "-view") && !strings.Contains(item, "-derived") && !seen["omit/"+item+"/"+ctx] {
					t.Errorf("default run: item %s never reached where a check may be left out in context %s", item, ctx)
				}
			}
		}
	}
	if testing.Short() {
		return
	}
	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)
	compRunner := testRunner{kind: implCompiler, bin: buildImpl(t, compilerDir, "chidoli"), timeout: processTimeout}
	runner := testRunner{kind: implInterp, bin: buildImpl(t, interpDir, "interp"), timeout: processTimeout}
	for i := range srcs {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			dir, fn := t.TempDir(), fmt.Sprintf("chk_%d.chi", i)
			if err := os.WriteFile(filepath.Join(dir, fn), []byte(srcs[i]), 0o644); err != nil {
				t.Fatal(err)
			}
			fmtRes := compRunner.execCmd(dir, compRunner.bin, "fmt", "--check", fn)
			if err := checkCleanSuccess(compRunner, fmtRes, "fmt --check"); err != nil {
				t.Fatalf("index %d: non-canonical layout: %v\nprogram:\n%s", i, err, srcs[i])
			}
			// Rules 12.10, 30.1, 30.2: compare `chidoli check --checks` place by place
			// against the spec-derived model.
			wantChecks, err := predictChecks(srcs[i], fn)
			if err != nil {
				t.Fatalf("index %d: predictChecks: %v\nprogram:\n%s", i, err, srcs[i])
			}
			chkRes := compRunner.execCmd(dir, compRunner.bin, "check", "--checks", fn)
			if err := compRunner.checkExecOK(chkRes, 0, "check --checks", nil); err != nil {
				t.Fatalf("index %d: %v\nprogram:\n%s", i, err, srcs[i])
			}
			if chkRes.stderr != "" {
				t.Fatalf("index %d: check --checks stderr: %q\nprogram:\n%s", i, chkRes.stderr, srcs[i])
			}
			if err := compareChecksOutput(chkRes.stdout, wantChecks); err != nil {
				t.Fatalf("index %d: %v\nprogram:\n%s", i, err, srcs[i])
			}
			res := runner.execCmd(dir, runner.bin, fn, "--virtual-clock")
			code, err := validateRandomRun("interp", res, fn)
			if err != nil || code != lasts[i].stop {
				t.Fatalf("index %d: stop %q, model %q, err %v\nprogram:\n%s",
					i, code, lasts[i].stop, err, srcs[i])
			}
			// Check every quiet probe's predicted output between its markers,
			// and verify a stopping store probe stops before evaluating its RHS.
			lines := strings.Split(strings.TrimSuffix(res.stdout, "\n"), "\n")
			if len(lines) == 0 || lines[0] != "begin" {
				t.Fatalf("index %d: stdout does not start with begin: %q\nprogram:\n%s", i, res.stdout, srcs[i])
			}
			pos := 1
			for _, p := range allProbes[i] {
				wantMarker := fmt.Sprintf("p%d", p.seq)
				if pos >= len(lines) || lines[pos] != wantMarker {
					t.Fatalf("index %d: probe %s: expected marker %q at line %d, got lines %q\nprogram:\n%s",
						i, p.key, wantMarker, pos, lines, srcs[i])
				}
				pos++
				if p.stop != "" {
					// Rules 11.1, 11.2, 13.2: check exact stop code and position,
					// exact output before the stop, and that no output comes after it.
					if p.stopLine == 0 || p.stopCol == 0 {
						t.Fatalf("index %d: stopping probe %s has no located stop position (expr=%q tok=%q)\nprogram:\n%s",
							i, p.key, p.stopExpr, p.stopTok, srcs[i])
					}
					wantPrefix := fmt.Sprintf("stop[%s] %s:%d:%d:", p.stop, fn, p.stopLine, p.stopCol)
					if gotLine := firstLine(res.stderr); !strings.HasPrefix(gotLine, wantPrefix) {
						t.Fatalf("index %d: stopping probe %s (%s): stderr = %q, want prefix %q\nprogram:\n%s",
							i, p.key, p.ctx, gotLine, wantPrefix, srcs[i])
					}
					if !slices.Equal(lines[pos:], p.out) {
						t.Fatalf("index %d: stopping probe %s (%s): stdout after marker = %q, want %q (no output after stop)\nfull stdout:\n%s\nprogram:\n%s",
							i, p.key, p.ctx, lines[pos:], p.out, res.stdout, srcs[i])
					}
					break
				}
				if pos+len(p.out) > len(lines) || !slices.Equal(lines[pos:pos+len(p.out)], p.out) {
					end := min(len(lines), pos+len(p.out)+2)
					t.Fatalf("index %d: quiet probe %s (%s): got output %q, want %q\nfull stdout:\n%s\nprogram:\n%s",
						i, p.key, p.ctx, lines[pos:end], p.out, res.stdout, srcs[i])
				}
				pos += len(p.out)
			}
			if lasts[i].stop == "" {
				if pos != len(lines)-1 || lines[pos] != "end" {
					t.Fatalf("index %d: expected trailing \"end\" at line %d, got %q\nprogram:\n%s",
						i, pos, lines[pos:], srcs[i])
				}
			}
		})
	}
}

var (
	declNameRe = regexp.MustCompile(`\b(?:let|var|fn|for|arena|type)\s+([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z_][A-Za-z0-9_]*):\s`)
	// predeclaredNames are the predeclared names of rule 2.6.
	predeclaredNames = strings.Fields(`
		i8 i16 i32 i64 u8 u16 u32 u64 f32 f64 bool str Arena List
		Option Result Some None Ok Err ok_or Pool Handle Vec2 Vec3 Vec4
		print assert select copy zeroed filled clock_ns
		wrapping_add wrapping_sub wrapping_mul wrapping_neg wrapping_shl
		checked_add checked_sub checked_mul checked_div checked_rem
		saturating_add saturating_sub saturating_mul
		alloc_zeroed alloc_filled alloc_list append clear copy_string is_utf8
		alloc_pool insert get set remove handle_at
		Map alloc_map put
		dot cross sqrt
		f32x4 f32x8 boolx4 boolx8 load4 load8 store4 store8
		any_of all_of count_of
	`)
)

// TestPredeclaredNamesMatchSpec checks that predeclaredNames matches the
// predeclared names listed in rule 2.6 of the current spec version.
func TestPredeclaredNamesMatchSpec(t *testing.T) {
	t.Parallel()
	specPath := filepath.Join("..", "spec", currentVersion(), "02-source-text-and-tokens.md")
	data, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(data), "**2.6**")
	if !ok {
		t.Fatalf("rule 2.6 not found in %s", specPath)
	}
	_, after, ok = strings.Cut(after, "```text\n")
	if !ok {
		t.Fatal("code block not found in rule 2.6")
	}
	block, _, ok := strings.Cut(after, "\n```")
	if !ok {
		t.Fatal("closing fence not found in rule 2.6")
	}
	specNames := strings.Fields(block)
	if len(specNames) == 0 {
		t.Fatal("empty rule 2.6 list")
	}
	for _, name := range specNames {
		if !slices.Contains(predeclaredNames, name) {
			t.Errorf("predeclaredNames is missing %q from rule 2.6", name)
		}
	}
	for _, name := range predeclaredNames {
		if !slices.Contains(specNames, name) {
			t.Errorf("predeclaredNames has %q which is not in rule 2.6", name)
		}
	}
}

// predeclaredDecls returns the names that src declares and that are predeclared.
func predeclaredDecls(src string) []string {
	var bad []string
	for _, m := range declNameRe.FindAllStringSubmatch(src, -1) {
		if n := m[1] + m[2]; slices.Contains(predeclaredNames, n) {
			bad = append(bad, n)
		}
	}
	return bad
}

// TestChecksStoreProbe checks the required probe that stores 7 at index 3 of
// [10, 20, 30, 40] (rule 30.2 item 6): it prints that element, which is 7, or 40
// if the store is lost. An element that the store does not touch prints the same
// either way.
func TestChecksStoreProbe(t *testing.T) {
	t.Parallel()
	stores := 0
	for _, m := range checksQuiet {
		p := m(&checksGen{rng: newRNG(0, 0), uses: map[string]bool{}})
		if p.probe.item != "1" || len(p.pre) != 2 || !strings.HasSuffix(p.pre[1], "] = 7") {
			continue
		}
		stores++
		a, _, _ := strings.Cut(strings.TrimPrefix(p.pre[0], "var "), ":")
		if !strings.HasPrefix(p.pre[0], "var "+a+": [4]") || !strings.HasSuffix(p.pre[0], " = [10, 20, 30, 40]") ||
			p.pre[1] != a+"[3] = 7" || p.expr != a+"[3]" {
			t.Errorf("store probe %s: %q, then print(%s), want the store of 7 at index 3 of [10, 20, 30, 40], then print(%s[3])",
				p.probe.key, p.pre, p.expr, a)
		}
	}
	if stores != 1 {
		t.Errorf("found %d required store probes, want 1", stores)
	}
}
