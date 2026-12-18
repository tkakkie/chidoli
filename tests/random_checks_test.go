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
// the side where the check may be left out or just past it, where it must stay;
// most of the latter fail there (11.2), directly in main, in a function, in an
// inner loop or in a `defer` (7.12).
//
// Program i < len(checksStops) ends with the required case checksStops[i],
// which must stop, and begins with the quiet case checksQuiet[i % len], so the
// default run reaches all of them; random quiet probes go between. Later
// programs are random throughout.

// checkProbe is the generator's model of one probe: the item of the list of
// 12.10 it reaches ("1" to "4"; "2-list" and "2-other" for the list and
// other-loop cases of item 2), a key naming its case, whether 12.10 lets every
// check at that place be left out, the context, and the stop it must make
// (11.2), "" for none.
type checkProbe struct {
	item, key, ctx, stop string
	omit                 bool
}

type probeCode struct {
	setup   []string // declarations in main, before the context
	params  []string // parameters of the function of the "fn" and "defer" contexts
	args    []string
	pre     []string // statements of the probe
	expr    string   // printed after pre, or "" when pre does everything
	noDefer bool
	probe   checkProbe
}

type checksGen struct {
	rng                 *splitMix64
	seq                 int
	globals, fns, mainB []string
	usesDv, usesWipe    bool
	probes              []checkProbe
}

// The forms of a number: a literal (a negative one has a folded sign, 6.3),
// one in parentheses and a global constant are known numbers of 12.10; a local
// is not, nor a global constant of a distinct type (dglobal, 5.15).
type form int

const (
	fLit form = iota
	fParen
	fGlobal
	fLocal
	fDGlobal
)

var (
	formNames  = []string{"lit", "paren", "global", "local", "dglobal"}
	knownForms = []form{fLit, fParen, fGlobal}
	ctxNames   = []string{"main", "fn", "inner", "defer"}
	divOps     = []string{"/", "%", "/=", "%="}
	shiftOps   = []string{"<<", ">>", "<<=", ">>=", "wrapping_shl"}
)

type checkCase func(g *checksGen) probeCode

var checksStops, checksQuiet = buildCheckCases()

// buildCheckCases lists the required cases: those that must stop, just past
// each limit of 12.10 with each form, and quiet ones where 12.10 lets the
// check be left out.
func buildCheckCases() (stops, quiet []checkCase) {
	s := func(c checkCase) { stops = append(stops, c) }
	q := func(c checkCase) { quiet = append(quiet, c) }
	for i, f := range knownForms {
		s(func(g *checksGen) probeCode { return g.probeConstIndex(3, 3, f, i == 1) })
		s(func(g *checksGen) probeCode { return g.probeConstIndex(2, -1, f, i == 2) })
		s(func(g *checksGen) probeCode { return g.probeLoop("a", 3, -1, f, eSelf, 3, fLit) })
		s(func(g *checksGen) probeCode { return g.probeLoop("a", 2, 0, fLit, eNumber, 3, f) })
		q(func(g *checksGen) probeCode { return g.probeConstIndex(4, 3, f, i == 0) })
		q(func(g *checksGen) probeCode { return g.probeLoop("a", 3, 0, f, eNumber, 3, f) })
	}
	s(func(g *checksGen) probeCode { return g.probeConstIndex(3, 4, fLit, false) })
	s(func(g *checksGen) probeCode { return g.probeConstIndex(3, 3, fLocal, false) })
	s(func(g *checksGen) probeCode { return g.probeLoop("a", 3, -1, fLocal, eSelf, 3, fLit) })
	s(func(g *checksGen) probeCode { return g.probeLoop("a", 3, 0, fLit, eNumber, 4, fLocal) })
	for _, kind := range []string{"a", "s", "t"} {
		s(func(g *checksGen) probeCode { return g.probeLoop(kind, 2, 0, fLit, eOther, 3, fLit) })
		s(func(g *checksGen) probeCode { return g.probeLoop(kind, 2, -1, fLit, eSelf, 2, fLit) })
		q(func(g *checksGen) probeCode { return g.probeLoop(kind, 3, 0, fLit, eSelf, 3, fParen) })
		q(func(g *checksGen) probeCode { return g.probeLoop(kind, 3, 1, fGlobal, eSelf, 3, fLit) })
	}
	q(func(g *checksGen) probeCode { return g.probeLoop("a", 3, 0, fLit, eOther, 3, fLit) })
	s(func(g *checksGen) probeCode { return g.probeLoop("s", 2, 0, fLit, eSelfPlus1, 3, fLit) })
	s(func(g *checksGen) probeCode { return g.probeLoop("t", 2, 0, fGlobal, eSelfPlus1, 3, fLit) })
	s(func(g *checksGen) probeCode { return g.probeLoop("s", 2, 0, fLit, eNumber, 3, fLit) })
	for _, kind := range []string{"a", "s"} {
		s(func(g *checksGen) probeCode { return g.probeOtherLoop(kind, 2, 3) })
		q(func(g *checksGen) probeCode { return g.probeOtherLoop(kind, 3, 3) })
	}
	for v := 0; v < 5; v++ {
		c := func(g *checksGen) probeCode { return g.probeList(v, 3, 1) }
		if v == listOther {
			q(c)
		} else {
			s(c)
		}
	}
	// Item 3: a known 0 and a known -1 into the minimum of every signed type,
	// with each operator; 0 into every unsigned type; locals and distinct ones.
	for ti, pi := range intPrims {
		for oi, op := range divOps {
			f := knownForms[(ti+oi)%3]
			if pi.signed {
				s(func(g *checksGen) probeCode { return g.probeDiv(pi, false, pi.minLit, -1, f, op) })
				s(func(g *checksGen) probeCode { return g.probeDiv(pi, false, pi.minLit, 0, knownForms[(ti+oi+1)%3], op) })
			} else if oi == ti%4 {
				s(func(g *checksGen) probeCode { return g.probeDiv(pi, false, "7", 0, f, op) })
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
	i32 := intPrims[2]
	for _, c := range []struct {
		distinct bool
		kv       int
		f        form
		op       string
	}{{true, -1, fDGlobal, "/="}, {true, 0, fDGlobal, "%"}, {true, -1, fLit, "%="}, {true, 0, fParen, "/"}, {false, -1, fLocal, "/"}, {false, 0, fLocal, "%="}} {
		s(func(g *checksGen) probeCode { return g.probeDiv(i32, c.distinct, i32.minLit, c.kv, c.f, c.op) })
	}
	q(func(g *checksGen) probeCode { return g.probeDiv(i32, true, "7", -1, fLit, "/") })
	// Item 4: known amounts W and W + 1 for every type, W - 1 quiet.
	for ti, pi := range intPrims {
		s(func(g *checksGen) probeCode { return g.probeShift(pi, pi.bits, "1", shiftOps[ti%5], knownForms[ti%3]) })
		s(func(g *checksGen) probeCode {
			return g.probeShift(pi, pi.bits+1, "1", shiftOps[(ti+2)%5], knownForms[(ti+1)%3])
		})
		q(func(g *checksGen) probeCode {
			return g.probeShift(pi, pi.bits-1, "1", []string{">>", ">>=", "wrapping_shl"}[ti%3], knownForms[(ti+2)%3])
		})
	}
	s(func(g *checksGen) probeCode { return g.probeShift(i32, 32, "1", "<<", fLocal) })
	s(func(g *checksGen) probeCode { return g.probeShift(i32, 31, "1", "<<", fLit) })
	return stops, quiet
}

func generateChecksProgram(seed uint64, index int) string {
	src, _ := generateChecksModel(seed, index)
	return src
}

// generateChecksModel returns a program and its probes in order. Only the last
// probe may stop: generation ends at the first one that does.
func generateChecksModel(seed uint64, index int) (string, []checkProbe) {
	g := &checksGen{rng: newRNG(seed^0x12a0c4ec5, index)}
	n := 2 + g.rng.intn(5)
	if index < len(checksStops) {
		g.emit(checksQuiet[index%len(checksQuiet)], (index+1)%4)
		for tries := 0; tries < 20 && len(g.probes) < n-1; tries++ {
			if p := g.randProbe(); p.probe.stop == "" {
				g.emitProbe(p, -1)
			}
		}
		g.emit(checksStops[index], index%4)
	}
	for len(g.probes) < n && (len(g.probes) == 0 || g.probes[len(g.probes)-1].stop == "") {
		g.emitProbe(g.randProbe(), -1)
	}
	var b strings.Builder
	if g.usesDv {
		b.WriteString("type Dv = distinct i32\n\n")
	}
	for _, l := range g.globals {
		b.WriteString(l + "\n")
	}
	if g.usesWipe {
		g.fns = append(g.fns, "fn wipe(x: mut List[i64]) {\n    clear(mut x)\n}")
	}
	for _, f := range g.fns {
		b.WriteString("\n" + f + "\n")
	}
	b.WriteString("\nfn main() {\n    print(\"begin\")\n    arena ar(4096) {\n")
	for _, l := range g.mainB {
		b.WriteString("        " + l + "\n")
	}
	b.WriteString("    }\n    print(\"end\")\n}\n")
	return b.String(), g.probes
}

func (g *checksGen) emit(c checkCase, ctx int) {
	g.seq++
	g.emitProbe(c(g), ctx)
}

// name gives prefix_<probe number>: with the underscore no name can spell a
// predeclared one such as i8 (4.x, E3002).
func (g *checksGen) name(prefix string) string { return fmt.Sprintf("%s_%d", prefix, g.seq) }
func (g *checksGen) pick(xs ...string) string  { return xs[g.rng.intn(len(xs))] }

func (g *checksGen) randForm() form {
	return []form{fLit, fLit, fLit, fParen, fGlobal, fGlobal, fLocal, fLocal}[g.rng.intn(8)]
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
	switch r.intn(7) {
	case 0:
		n := 1 + r.intn(5)
		return g.probeConstIndex(n, []int{r.intn(n), n - 1, 0, n, -1, n + 1}[r.intn(6)], g.randForm(), r.chance(1, 3))
	case 1, 2:
		n := 1 + r.intn(4)
		mode := []int{eSelf, eSelf, eOther, eSelfPlus1, eNumber}[r.intn(5)]
		return g.probeLoop(g.pick("a", "a", "s", "t"), n, []int{0, 0, 1, -1}[r.intn(4)], g.randForm(),
			mode, max(1, n-1+r.intn(3)), g.randForm())
	case 3:
		n := 1 + r.intn(4)
		return g.probeList(r.intn(5), n, r.intn(n))
	case 4:
		n := 1 + r.intn(4)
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

// probeConstIndex: item 1, a[k] with an array of length n and k from 0 to
// n - 1, or just outside (-1, n, n + 1), or a local that is no known number.
func (g *checksGen) probeConstIndex(n, k int, f form, assign bool) probeCode {
	var p probeCode
	a := g.name("a")
	p.pre = append(p.pre, fmt.Sprintf("%s %s: [%d]%s = %s", map[bool]string{false: "let", true: "var"}[assign], a, n,
		g.pick("i64", "i32", "u8"), elems(n)))
	typ := g.pick("i64", "i32", "u8")
	if k < 0 {
		typ = g.pick("i64", "i8")
	}
	idx := g.number(k, typ, "i64", f, &p.pre)
	if assign {
		p.pre = append(p.pre, fmt.Sprintf("%s[%s] = 7", a, idx))
		p.expr = a + "[0]"
	} else {
		p.expr = fmt.Sprintf("%s[%s]", a, idx)
	}
	p.probe = checkProbe{item: "1", key: fmt.Sprintf("1/%s/%s", relLabel(k, n), formNames[f]), omit: f < fLocal && k >= 0 && k < n}
	if k < 0 || k >= n {
		p.probe.stop = "R0201"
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
		p.setup = append(p.setup, fmt.Sprintf("let %s: []i64 = alloc_filled(mut ar, %d, %d)", v.name, n, 5+n))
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

// probeLoop: item 2, a[i] in `for i in k..e` over an array (e a known number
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
		eOK = ef < fLocal && kind == "a" && ev <= n
	}
	i := g.name("i")
	access := fmt.Sprintf("print(%s[%s])", a.name, i)
	if g.rng.chance(1, 3) {
		access = fmt.Sprintf("for %s in 0..1 {\n        %s\n    }", g.name("j"), access)
	}
	p.pre = append(p.pre, fmt.Sprintf("for %s in %s..%s {\n    %s\n}", i, k, e, access))
	p.probe = checkProbe{item: "2", key: fmt.Sprintf("2/%s/k%d/%s/%s/%s", kind, kv, formNames[kf], eLabel, formNames[ef]),
		omit: kf < fLocal && kv >= 0 && eOK}
	if kv < ev && (kv < 0 || ev > n) {
		p.probe.stop = "R0201"
	}
	return p
}

const listOther = 0

// probeList: item 2 for a list, whose check may be left out only if the body
// has no mut argument that is the list. Variant listOther changes another
// list; the others clear it directly, in a defer, through a function or in an
// inner loop when i == at. `mut l[j]` is left out: see inbox/questions/0012.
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
	p.probe = checkProbe{item: "2-list", key: "2-list/" + []string{"other", "clear", "defer", "wipe", "inner"}[variant]}
	switch variant {
	case listOther:
		p.setup = append(p.setup, fmt.Sprintf("var %s: List[i64] = alloc_list(mut ar, %d)", m, n))
		p.params, p.args = append(p.params, m+": mut List[i64]"), append(p.args, "mut "+m)
		body = fmt.Sprintf("append(mut %s, %s[%s])\n    print(%s.len)", m, l, i, m)
		p.probe.omit = true
	case 1:
		body = fmt.Sprintf("print(%s[%s])\n    %s", l, i, clearAt)
	case 2:
		body = fmt.Sprintf("defer clear(mut %s)\n    print(%s[%s])", l, l, i)
		at = 0
	case 3:
		g.usesWipe = true
		body = fmt.Sprintf("print(%s[%s])\n    if %s == %d {\n        wipe(mut %s)\n    }", l, i, i, at, l)
	default:
		body = fmt.Sprintf("print(%s[%s])\n    for %s in 0..1 {\n        %s\n    }", l, i, g.name("j"),
			strings.ReplaceAll(clearAt, "\n", "\n    "))
	}
	p.pre = []string{fmt.Sprintf("for %s in 0..%s.len {\n    %s\n}", i, l, body)}
	if !p.probe.omit && at+1 < n {
		p.probe.stop = "R0201"
	}
	return p
}

// probeOtherLoop: item 2 with the loop variable of an inner loop over another
// sequence of length m; for arrays, the check may be left out only if m <= n.
func (g *checksGen) probeOtherLoop(kind string, n, m int) probeCode {
	var p probeCode
	a, b := g.seqOf(kind, n, &p), g.seqOf(kind, m, &p)
	i, j := g.name("i"), g.name("j")
	p.pre = append(p.pre, fmt.Sprintf("for %s in 0..%s.len {\n    print(%s[%s])\n    for %s in 0..%s.len {\n        print(%s[%s])\n    }\n}",
		i, a.name, a.name, i, j, b.name, a.name, j))
	p.probe = checkProbe{item: "2-other", key: fmt.Sprintf("2-other/%s/%v", kind, m > n), omit: kind == "a" && m <= n}
	if m > n {
		p.probe.stop = "R0201"
	}
	return p
}

// probeDiv: item 3, x op k for op in /, %, /=, %=. With distinct, the type is
// Dv, whose base type is pi.
func (g *checksGen) probeDiv(pi primInfo, distinct bool, x string, kv int, f form, op string) probeCode {
	var p probeCode
	typ, wrap := pi.name, "%s"
	if distinct {
		g.usesDv, typ, wrap = true, "Dv", "i32(%s)"
	}
	k := g.number(kv, typ, typ, f, &p.pre)
	v := g.name("x")
	if strings.HasSuffix(op, "=") {
		p.pre = append(p.pre, fmt.Sprintf("var %s: %s = %s", v, typ, x), fmt.Sprintf("%s %s %s", v, op, k))
		p.expr = fmt.Sprintf(wrap, v)
	} else {
		p.pre = append(p.pre, fmt.Sprintf("let %s: %s = %s", v, typ, x))
		p.expr = fmt.Sprintf(wrap, v+" "+op+" "+k)
	}
	xl := map[bool]string{false: "x", true: "min"}[pi.signed && x == pi.minLit]
	p.probe = checkProbe{item: "3", key: fmt.Sprintf("3/%s/%s/%d/%s/%s", typ, op, kv, xl, formNames[f]),
		omit: f < fLocal && kv != 0 && kv != -1}
	if kv == 0 {
		p.probe.stop = "R0102"
	} else if kv == -1 && xl == "min" {
		p.probe.stop = "R0101"
	}
	return p
}

// probeShift: item 4, x op av; R0101 of << stays in any case (6.6).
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
		p.expr = v
	}
	w := pi.bits
	aLabel := fmt.Sprint(av)
	if av >= w-1 {
		aLabel = []string{"W-1", "W", "W+1"}[av-w+1]
	}
	p.probe = checkProbe{item: "4", key: fmt.Sprintf("4/%s/%s/%s/%s", pi.name, op, aLabel, formNames[f]), omit: f < fLocal && av < w}
	if av >= w {
		p.probe.stop = "R0103"
	} else if strings.HasPrefix(op, "<<") && shiftOverflows(x, av, pi) {
		p.probe.stop = "R0101"
	}
	return p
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
// ctxNames[ctx], or a random one if ctx < 0. A list probe has no defer context.
func (g *checksGen) emitProbe(p probeCode, ctx int) {
	n := len(ctxNames)
	if p.noDefer {
		n--
	}
	if ctx < 0 {
		ctx = g.rng.intn(n)
	}
	p.probe.ctx = ctxNames[ctx%n]
	g.probes = append(g.probes, p.probe)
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
		g.addFn(p, stmts)
		g.mainB = append(g.mainB, fmt.Sprintf("%s(%s)", g.name("pf"), strings.Join(p.args, ", ")))
	default:
		g.mainB = append(g.mainB, fmt.Sprintf("for %s in 0..1 {", o))
		if p.expr != "" && g.rng.chance(1, 2) {
			g.mainB = append(g.mainB, indent(p.pre, "    ")...)
			g.mainB = append(g.mainB, "    defer print("+p.expr+")")
		} else {
			g.addFn(p, stmts)
			g.mainB = append(g.mainB, fmt.Sprintf("    defer %s(%s)", g.name("pf"), strings.Join(p.args, ", ")))
		}
		g.mainB = append(g.mainB, fmt.Sprintf("    print(\"d%d\")", g.seq), "}")
	}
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
		"2/s/k0/lit/len+1/lit", "2/t/k0/global/len+1/lit", "2/s/k0/lit/N+1/lit",
		"2-other/a/true", "2-other/s/true", "2-list/clear", "2-list/defer", "2-list/wipe", "2-list/inner",
		"3/Dv//=/-1/min/dglobal", "3/Dv/%/0/min/dglobal", "3/Dv/%=/-1/min/lit", "3/Dv///0/min/paren",
		"3/i32///-1/min/local", "3/i32/%=/0/min/local", "4/i32/<</W/local", "4/i32/<</W-1/lit")
	quiet = append(quiet, "2-other/a/false", "2-other/s/false", "2-list/other", "3/Dv///-1/x/lit")
	for _, kind := range []string{"a", "s", "t"} {
		stops = append(stops, "2/"+kind+"/k0/lit/other>/lit", "2/"+kind+"/k-1/lit/len/lit")
		quiet = append(quiet, "2/"+kind+"/k0/lit/len/paren", "2/"+kind+"/k1/global/len/lit")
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

// TestChecksGeneratorModel checks that the programs are deterministic; that
// the default run (seed 1, defaultRandomCount indices) reaches every required
// case of 12.10, each stop as the last probe of a program; that 200 programs
// reach every item on both sides in every context; and, with the interpreter
// (which makes every check), that each program stops as the model says.
func TestChecksGeneratorModel(t *testing.T) {
	if generateChecksProgram(7, 3) != generateChecksProgram(7, 3) {
		t.Fatal("non-deterministic checks program")
	}
	sampleN := max(200, checksProgramCount(defaultRandomCount))
	seen, stopKeys, quietKeys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	srcs := make([]string, sampleN)
	want := make([]string, sampleN)
	for i := range srcs {
		var probes []checkProbe
		srcs[i], probes = generateChecksModel(1, i)
		if bad := predeclaredDecls(srcs[i]); len(bad) > 0 {
			t.Errorf("index %d declares predeclared names %v (E3002)", i, bad)
		}
		last := probes[len(probes)-1]
		for _, p := range probes {
			seen[fmt.Sprintf("%s/%v/%s", p.item, p.omit, p.ctx)] = true
			seen[fmt.Sprintf("%s/%v/%s", p.item, p.omit, p.stop)] = true
			if i < checksProgramCount(defaultRandomCount) && p.stop == "" {
				quietKeys[p.key] = true
			}
		}
		if i < checksProgramCount(defaultRandomCount) && last.stop != "" {
			stopKeys[last.key] = true
		}
		want[i] = last.stop
	}
	stops, quiet := checksRequiredKeys()
	for _, k := range stops {
		if !stopKeys[k] {
			t.Errorf("default run: required case %s of 12.10 never stops a program", k)
		}
	}
	for _, k := range quiet {
		if !quietKeys[k] {
			t.Errorf("default run: required quiet case %s of 12.10 never reached", k)
		}
	}
	for _, item := range []string{"1", "2", "2-list", "2-other", "3", "4"} {
		ctxs := ctxNames
		if item == "2-list" {
			ctxs = ctxs[:3]
		}
		for _, ctx := range ctxs {
			for _, omit := range []bool{true, false} {
				if !seen[fmt.Sprintf("%s/%v/%s", item, omit, ctx)] {
					t.Errorf("item %s of 12.10, omit=%v, never in context %s", item, omit, ctx)
				}
			}
		}
	}
	if testing.Short() {
		return
	}
	interpDir := "../interp/cmd/interp"
	requireImplDir(t, "interpreter", interpDir)
	runner := testRunner{kind: implInterp, bin: buildImpl(t, interpDir, "interp"), timeout: processTimeout}
	for i := range srcs {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			dir, fn := t.TempDir(), fmt.Sprintf("chk_%d.chi", i)
			if err := os.WriteFile(filepath.Join(dir, fn), []byte(srcs[i]), 0o644); err != nil {
				t.Fatal(err)
			}
			code, err := validateRandomRun("interp", runner.execCmd(dir, runner.bin, fn, "--virtual-clock"), fn)
			if err != nil || code != want[i] {
				t.Fatalf("index %d: stop %q, model %q, err %v\nprogram:\n%s", i, code, want[i], err, srcs[i])
			}
		})
	}
}

var (
	declNameRe = regexp.MustCompile(`\b(?:let|var|fn|for|arena|type)\s+([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z_][A-Za-z0-9_]*):\s`)
	// predeclaredNames are the predeclared names of the quick reference.
	predeclaredNames = strings.Fields(`i8 i16 i32 i64 u8 u16 u32 u64 f32 f64 bool str List Option Result
		Arena true false None Some Ok Err print assert append clear copy select zeroed filled alloc_zeroed
		alloc_filled alloc_list copy_string is_utf8 clock_ns ok_or wrapping_add wrapping_sub wrapping_mul
		wrapping_neg wrapping_shl checked_add saturating_add`)
)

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
