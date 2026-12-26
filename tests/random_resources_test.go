package tests

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Random tests for resources, moves, and external C functions (rules 7.12,
// 17.1, 18, 19, 26, 27). Each accepted program runs with --record and --link,
// its record call lines are compared with the model, and both compiler and
// interpreter replay that record; every second program also runs with plain
// run --link (and under CHIDOLI_SANITIZE=address, every program runs only as
// an AddressSanitizer binary built with --emit-c and the C helper).
// Structs and lists cannot hold resources (26.1), and external functions cannot
// return Result[R, E] (27.1), so Option[Box] and Result[Box, i64] are used
// where the rules allow. Forms of 26 left to conformance programs: cross-module
// pub resources (26.1, E4035), rejected placement/type/syntax/statement rules
// (E4020, E2010, E5008, E4034, E6004, E6005, E6006, E4022, E5003, E5016,
// E5017, E5009), and defer-order rejections (E5013 on defer ref before move).

const randResCSrc = `#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#define RR_CAP 64
struct Box { int64_t id; int64_t val; int64_t open; };
struct Vec2 { float x; float y; };
struct Pair { int64_t a; int32_t b; };
static struct Box rr_slots[RR_CAP];
static int64_t rr_open_now = 0;
static void rr_die(const char *w, const char *why) { fprintf(stderr, "rand_res.c: %s: %s\n", w, why); abort(); }
static int64_t rr_index(const struct Box *b, const char *w) {
    if (b == NULL) rr_die(w, "null pointer");
    for (int i = 0; i < RR_CAP; i++)
        if (b == &rr_slots[i]) { if (!rr_slots[i].open) rr_die(w, "already closed"); return i; }
    rr_die(w, "unknown pointer"); return -1;
}
struct Box *rr_open(int64_t id) {
    if (id < 0) return NULL;
    for (int i = 0; i < RR_CAP; i++)
        if (!rr_slots[i].open) { rr_slots[i] = (struct Box){id, id * 10, 1}; rr_open_now++; return &rr_slots[i]; }
    rr_die("rr_open", "table full"); return NULL;
}
int64_t rr_get(const struct Box *b) { return rr_slots[rr_index(b, "rr_get")].val; }
void rr_add(struct Box *b, int64_t d) { rr_slots[rr_index(b, "rr_add")].val += d; }
void rr_close(struct Box *b) { int64_t i = rr_index(b, "rr_close"); rr_slots[i].open = 0; rr_slots[i].val = 0; rr_open_now--; }
int64_t rr_open_count(void) { return rr_open_now; }
int64_t rr_num_mix(const int64_t *a, int64_t *b, int64_t c) { *b += *a + c; return *b; }
void rr_vec_step(const struct Vec2 *d, struct Vec2 *p, float s) { p->x += d->x * s; p->y += d->y * s; }
int64_t rr_slice_bump(const int64_t *s, int64_t sn, int64_t *d, int64_t dn, int64_t k) {
    int64_t sum = 0;
    for (int64_t i = 0; i < sn; i++) sum += s[i];
    for (int64_t i = 0; i < dn; i++) { d[i] += k; sum += d[i]; }
    return sum;
}
int64_t rr_pair_mix(const struct Pair *inp, struct Pair *out, const struct Box *b) {
    out->a += inp->a + rr_slots[rr_index(b, "rr_pair_mix")].val;
    out->b += inp->b;
    return out->a + (int64_t)out->b;
}
`

const randResDecls = `resource Box

struct Pair {
    a: i64
    b: i32
}

extern "rr_open" fn open_box(id: i64) -> Option[Box]

extern "rr_get" fn get_box(b: ref Box) -> i64

extern "rr_add" fn add_box(b: mut Box, d: i64)

extern "rr_close" fn close_box(b: move Box)

extern "rr_open_count" fn open_count() -> i64

extern "rr_num_mix" fn num_mix(a: ref i64, b: mut i64, c: i64) -> i64

extern "rr_vec_step" fn vec_step(dir: ref Vec2, pos: mut Vec2, scale: f32)

extern "rr_slice_bump" fn slice_bump(src: ref []i64, dst: mut []i64, k: i64) -> i64

extern "rr_pair_mix" fn pair_mix(inp: ref Pair, out: mut Pair, b: ref Box) -> i64`

type rrRNG struct{ s uint64 }

func newRRRNG(seed uint64, idx int) *rrRNG {
	x := seed*0x9e3779b97f4a7c15 ^ uint64(idx+1)*0xbf58476d1ce4e5b9
	if x == 0 {
		x = 0x94d049bb133111eb
	}
	return &rrRNG{s: x}
}

func (r *rrRNG) next() uint64 {
	x := r.s
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	r.s = x
	return x * 0x2545f4914f6cdd1d
}
func (r *rrRNG) intn(n int) int         { return int(r.next() % uint64(n)) }
func (r *rrRNG) coin() bool             { return r.next()&1 == 1 }
func (r *rrRNG) rng(lo, hi int64) int64 { return lo + int64(r.next()%uint64(hi-lo+1)) }

func rrShuffle[T any](r *rrRNG, s []T) {
	for i := len(s) - 1; i > 0; i-- {
		j := r.intn(i + 1)
		s[i], s[j] = s[j], s[i]
	}
}
func rrHex64(v int64) string {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(v))
	return hex.EncodeToString(b[:])
}
func rrHex32(u uint32) string {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], u)
	return hex.EncodeToString(b[:])
}
func rrHexF32(v float32) string  { return rrHex32(math.Float32bits(v)) }
func rrF32Word(v float32) string { return fmt.Sprintf("0x%08x", math.Float32bits(v)) }

type rrForm int

const (
	rrVarRes rrForm = iota
	rrMoveIntoFn
	rrMoveOutFn
	rrMultiBox
	rrMoveOpt
	rrMoveRes
	rrOpenFail
	rrIfGive
	rrIfKeep
	rrMatchGive
	rrMatchKeep
	rrDeferMove
	rrEarlyExitDefer
	rrLoopOpenClose
	rrExternNum
	rrExternVec
	rrExternSlice
	rrExternStruct
	rrStopWhileOpen
	rrMutDropClose
	rrMutDropIfArm
	rrMutDropMatchArm
	rrMutForMove
	rrMutDoubleMove
	rrMutUseAfter
	rrMutDropWord
	rrMutAfterDefer
	rrFormCount
)

var rrFormNames = [rrFormCount]string{
	"var_res", "move_into_fn", "move_out_fn", "multi_box", "move_opt",
	"move_res", "open_fail", "if_give", "if_keep", "match_give", "match_keep",
	"defer_move", "early_exit_defer", "loop_open_close", "extern_num",
	"extern_vec", "extern_slice", "extern_struct", "stop_while_open",
	"mut_drop_close", "mut_drop_if_arm", "mut_drop_match_arm", "mut_for_move",
	"mut_double_move", "mut_use_after", "mut_drop_word", "mut_after_defer",
}

var rrMutSpecs = [...]struct {
	kind rrForm
	step int
}{
	{rrMutDropClose, 0}, {rrMutDropIfArm, 5}, {rrMutDropMatchArm, 6}, {rrMutForMove, 9},
	{rrMutDoubleMove, 0}, {rrMutUseAfter, 0}, {rrMutDropWord, 0}, {rrMutAfterDefer, 7},
}

type rrOwnerState int

const (
	rrStateNone rrOwnerState = iota
	rrStateHas
	rrStateDeferred
)

type rrOwner struct {
	state      rrOwnerState
	resID, val int64
}
type rrMutation struct {
	kind            rrForm
	name, src, code string
	line, col       int
	needHelp        bool
}
type rrProgram struct {
	src, wantOut, stopCode string
	wantCalls              []string
	stopLine, stopCol      int
	counts                 [rrFormCount]int
	muts                   []rrMutation
}
type rrMutSite struct {
	kind                        rrForm
	name, indent, owner         string
	targetLn, anchorLn, colSpec int
}
type rrGen struct {
	idx                int
	wantMut            rrForm
	rng                *rrRNG
	lines, wantCalls   []string
	wantOut            strings.Builder
	owners             map[string]rrOwner
	nextResID, openNow int64
	passBias, conBias  int64
	nextVar            int
	counts             [rrFormCount]int
	mutSites           []rrMutSite
	stopCode           string
	stopLine, stopCol  int
}

func (g *rrGen) emit(s string) int     { g.lines = append(g.lines, s); return len(g.lines) }
func (g *rrGen) fresh(p string) string { g.nextVar++; return fmt.Sprintf("%s_%d", p, g.nextVar) }
func (g *rrGen) printInt(v int64)      { fmt.Fprintf(&g.wantOut, "%d\n", v) }
func (g *rrGen) recCall(s string)      { g.wantCalls = append(g.wantCalls, s) }
func (g *rrGen) emitBlock(f string, a ...any) int {
	g.lines = append(g.lines, strings.Split(fmt.Sprintf(f, a...), "\n")...)
	return len(g.lines)
}
func (g *rrGen) need(name string, want rrOwnerState) rrOwner {
	o := g.owners[name]
	if want == rrStateNone && o.state == rrStateNone || want != rrStateNone && o.state != want {
		panic("model: bad state on " + name)
	}
	return o
}
func (g *rrGen) openModel(name string, id int64) {
	g.nextResID++
	g.owners[name] = rrOwner{rrStateHas, g.nextResID, id * 10}
	g.openNow++
	g.recCall(fmt.Sprintf("call rr_open %d = #%d", id, g.nextResID))
}
func (g *rrGen) openFailModel(id int64) { g.recCall(fmt.Sprintf("call rr_open %d = none", id)) }
func (g *rrGen) moveModel(dst, src string) {
	o := g.need(src, rrStateHas)
	g.owners[src], g.owners[dst] = rrOwner{rrStateNone, o.resID, o.val}, rrOwner{rrStateHas, o.resID, o.val}
}
func (g *rrGen) deferModel(name string) {
	o := g.need(name, rrStateHas)
	o.state = rrStateDeferred
	g.owners[name] = o
}
func (g *rrGen) addModel(name string, delta int64) int64 {
	o := g.need(name, rrStateNone)
	o.val += delta
	g.owners[name] = o
	g.recCall(fmt.Sprintf("call rr_add #%d %d =", o.resID, delta))
	return o.val
}
func (g *rrGen) getModel(name string) int64 {
	o := g.need(name, rrStateNone)
	g.recCall(fmt.Sprintf("call rr_get #%d = %d", o.resID, o.val))
	return o.val
}
func (g *rrGen) closeModel(name string, want rrOwnerState) {
	o := g.need(name, want)
	o.state = rrStateNone
	g.owners[name] = o
	g.openNow--
	g.recCall(fmt.Sprintf("call rr_close #%d =", o.resID))
}
func (g *rrGen) printOpenCount() {
	g.recCall(fmt.Sprintf("call rr_open_count = %d", g.openNow))
	g.printInt(g.openNow)
}

// withOpenBox emits a match open_box(id) block, updates the model, and returns
// the 1-based line number of the closing '}' of the Some arm.
func (g *rrGen) withOpenBox(id int64, body func(h string)) int {
	h := g.fresh("h")
	g.openModel(h, id)
	g.emitBlock("    match open_box(%d) {\n        Some(%s) {", id, h)
	body(h)
	endLn := g.emit("        }")
	g.emitBlock("        None {}\n    }")
	return endLn
}

func (g *rrGen) emitHelpers() {
	g.passBias, g.conBias = g.rng.rng(1, 5), g.rng.rng(1, 5)
	g.emitBlock(`
fn pass_through(b: move Box, d: i64) -> Box {
    var own = move b
    add_box(mut own, d + %d)
    return move own
}

fn consume_box(b: move Box, d: i64) -> i64 {
    var own = move b
    defer close_box(move own)
    add_box(mut own, d + %d)
    return get_box(own)
}

fn merge_boxes(a: move Box, b: move Box) -> i64 {
    defer close_box(move a)
    let va = get_box(a)
    let vb = get_box(b)
    close_box(move b)
    return va * 100 + vb
}

fn wrap_opt(id: i64, d: i64) -> Option[Box] {
    var own = open_box(id)?
    add_box(mut own, d)
    return Some(move own)
}

fn wrap_res(id: i64, d: i64) -> Result[Box, i64] {
    let opt = open_box(id)
    var own = ok_or(move opt, -id)?
    add_box(mut own, d)
    return Ok(move own)
}

fn take_opt(opt: move Option[Box], keep: bool) -> Option[Box] {
    match move opt {
        Some(b) {
            if keep {
                return Some(move b)
            }
            close_box(move b)
            return None
        }
        None {
            return None
        }
    }
}

fn try_with_defer(id1: i64, id2: i64) -> Option[i64] {
    var a = open_box(id1)?
    defer print(open_count())
    defer close_box(move a)
    let b = open_box(id2)?
    let v = get_box(a) + get_box(b)
    close_box(move b)
    return Some(v)
}

fn ret_with_defer(id: i64, d: i64, early: bool) -> Option[i64] {
    var a = open_box(id)?
    defer print(open_count())
    defer close_box(move a)
    add_box(mut a, d)
    if early {
        return Some(get_box(a))
    }
    return Some(get_box(a) + 1)
}`, g.passBias, g.conBias)
}

func (g *rrGen) stepVarAndExternStruct() {
	id, d := g.rng.rng(1, 20), g.rng.rng(-5, 9)
	pa, pb, oa, ob := g.rng.rng(1, 15), g.rng.rng(1, 10), g.rng.rng(1, 15), g.rng.rng(1, 10)
	own, inp, out := g.fresh("b"), g.fresh("p"), g.fresh("q")
	g.counts[rrVarRes]++
	g.counts[rrExternStruct]++

	var closeLn int
	endLn := g.withOpenBox(id, func(h string) {
		g.moveModel(own, h)
		val := g.addModel(own, d)
		o := g.owners[own]
		inpHex := "x" + rrHex64(pa) + rrHex32(uint32(int32(pb)))
		outBefore := "x" + rrHex64(oa) + rrHex32(uint32(int32(ob)))
		oa2, ob2 := oa+pa+val, ob+pb
		outAfter := "x" + rrHex64(oa2) + rrHex32(uint32(int32(ob2)))
		g.recCall(fmt.Sprintf("call rr_pair_mix %s %s #%d = %d %s", inpHex, outBefore, o.resID, oa2+ob2, outAfter))
		g.printInt(oa2 + ob2)
		g.printInt(oa2)
		g.closeModel(own, rrStateHas)
		closeLn = g.emitBlock(
			"            var %s = move %s\n            add_box(mut %s, %d)\n"+
				"            let %s = Pair{a: %d, b: %d}\n            var %s = Pair{a: %d, b: %d}\n"+
				"            print(pair_mix(%s, mut %s, %s))\n            print(%s.a)\n"+
				"            close_box(move %s)",
			own, h, own, d, inp, pa, pb, out, oa, ob, inp, out, own, out, own)
	})
	g.mutSites = append(g.mutSites,
		rrMutSite{rrMutDropClose, "drop_close", "            ", own, closeLn, endLn, 9},
		rrMutSite{rrMutDoubleMove, "double_move", "            ", own, closeLn, 0, 0},
		rrMutSite{rrMutUseAfter, "use_after_move", "            ", own, closeLn, 0, 0},
		rrMutSite{rrMutDropWord, "drop_move_word", "            ", own, closeLn, 0, 0},
	)
}

func (g *rrGen) stepMoveIntoAndOutFn() {
	id, d1, d2, b2 := g.rng.rng(1, 20), g.rng.rng(1, 10), g.rng.rng(1, 10), g.fresh("b")
	g.counts[rrMoveIntoFn]++
	g.counts[rrMoveOutFn]++
	g.withOpenBox(id, func(h string) {
		g.addModel(h, d1+g.passBias)
		g.moveModel(b2, h)
		g.addModel(b2, d2+g.conBias)
		g.printInt(g.getModel(b2))
		g.closeModel(b2, rrStateHas)
		g.emitBlock("            let %s = pass_through(move %s, %d)\n            print(consume_box(move %s, %d))", b2, h, d1, b2, d2)
	})
}

func (g *rrGen) stepMultiBox() {
	base := g.rng.rng(1, 15)
	id1, id2, id3, id4 := base, base+1, base+2, base+3
	three, closeFirst, swapMerge := g.idx%2 == 1, g.rng.coin(), g.rng.coin()
	a, b, c, d := g.fresh("a"), g.fresh("b"), g.fresh("c"), g.fresh("d")
	ha, hb, hc, hd := g.fresh("h"), g.fresh("h"), g.fresh("h"), g.fresh("h")
	g.counts[rrMultiBox]++

	permUse := func(indent string, names []string) {
		ord := slices.Clone(names)
		rrShuffle(g.rng, ord)
		for _, nm := range ord {
			delta := g.rng.rng(1, 7)
			g.addModel(nm, delta)
			g.emitBlock("%sadd_box(mut %s, %d)", indent, nm, delta)
		}
	}
	reopenMerge := func(indent, closed, surv, extra string) {
		g.closeModel(closed, rrStateHas)
		g.emitBlock("%sclose_box(move %s)", indent, closed)
		g.openModel(hd, id4)
		g.moveModel(d, hd)
		g.emitBlock("%smatch open_box(%d) {\n%s    Some(%s) {\n%s        var %s = move %s", indent, id4, indent, hd, indent, d, hd)
		inner, names := indent+"        ", []string{surv, d}
		if extra != "" {
			names = append(names, extra)
		}
		permUse(inner, names)
		first, second := surv, d
		if swapMerge {
			first, second = d, surv
		}
		va, vb := g.getModel(first), g.getModel(second)
		g.closeModel(second, rrStateHas)
		g.closeModel(first, rrStateHas)
		g.printInt(va*100 + vb)
		g.emitBlock("%sprint(merge_boxes(move %s, move %s))\n%s    }\n%s    None {\n%s        close_box(move %s)\n%s    }\n%s}",
			inner, first, second, indent, indent, indent, surv, indent, indent)
	}

	g.openModel(ha, id1)
	g.moveModel(a, ha)
	g.openModel(hb, id2)
	g.moveModel(b, hb)
	g.emitBlock("    match open_box(%d) {\n        Some(%s) {\n            var %s = move %s\n            match open_box(%d) {\n                Some(%s) {\n                    var %s = move %s\n                    print(open_count())",
		id1, ha, a, ha, id2, hb, b, hb)
	g.printOpenCount()
	permUse("                    ", []string{a, b})
	closed, surv := a, b
	if !closeFirst {
		closed, surv = b, a
	}
	if three {
		g.openModel(hc, id3)
		g.moveModel(c, hc)
		g.deferModel(c)
		g.emitBlock("                    match open_box(%d) {\n                        Some(%s) {\n                            var %s = move %s\n                            defer close_box(move %s)\n                            print(open_count())",
			id3, hc, c, hc, c)
		g.printOpenCount()
		permUse("                            ", []string{a, b, c})
		reopenMerge("                            ", closed, surv, c)
		g.closeModel(c, rrStateDeferred)
		g.emitBlock("                        }\n                        None {\n                            close_box(move %s)\n                            close_box(move %s)\n                        }\n                    }", b, a)
	} else {
		reopenMerge("                    ", closed, surv, "")
	}
	g.emitBlock("                }\n                None {\n                    close_box(move %s)\n                }\n            }\n        }\n        None {}\n    }", a)
}

func (g *rrGen) stepMoveOptAndFail() {
	id, d, keep, neg := g.rng.rng(1, 20), g.rng.rng(1, 9), g.idx%2 == 0, -g.rng.rng(1, 5)
	opt, b, f := g.fresh("o"), g.fresh("b"), g.fresh("f")
	g.counts[rrMoveOpt]++
	g.counts[rrOpenFail]++
	g.openModel(b, id)
	g.addModel(b, d)
	if keep {
		g.printInt(g.getModel(b))
		g.closeModel(b, rrStateHas)
	} else {
		g.closeModel(b, rrStateHas)
		g.printInt(-1)
	}
	g.openFailModel(neg)
	g.printInt(0)
	g.emitBlock(
		"    let %s = wrap_opt(%d, %d)\n    match take_opt(move %s, %t) {\n"+
			"        Some(%s) {\n            print(get_box(%s))\n            close_box(move %s)\n        }\n"+
			"        None {\n            print(-1)\n        }\n    }\n"+
			"    match wrap_opt(%d, %d) {\n        Some(%s) {\n            close_box(move %s)\n        }\n"+
			"        None {\n            print(0)\n        }\n    }",
		opt, id, d, opt, keep, b, b, b, neg, d, f, f)
}

func (g *rrGen) stepMoveRes() {
	id, d, neg := g.rng.rng(1, 20), g.rng.rng(1, 9), -g.rng.rng(1, 5)
	res, b, e, f := g.fresh("r"), g.fresh("b"), g.fresh("e"), g.fresh("f")
	g.counts[rrMoveRes]++
	g.openModel(b, id)
	g.addModel(b, d)
	g.printInt(g.getModel(b))
	g.closeModel(b, rrStateHas)
	g.openFailModel(neg)
	g.printInt(-neg)
	g.emitBlock(
		"    let %s = wrap_res(%d, %d)\n    match move %s {\n"+
			"        Ok(%s) {\n            print(get_box(%s))\n            close_box(move %s)\n        }\n"+
			"        Err(%s) {\n            print(%s)\n        }\n    }\n"+
			"    match wrap_res(%d, %d) {\n        Ok(%s) {\n            close_box(move %s)\n        }\n"+
			"        Err(%s) {\n            print(%s)\n        }\n    }",
		res, id, d, res, b, b, b, e, e, neg, d, f, f, e, e)
}

func (g *rrGen) stepIfGiveOrKeep() {
	give := g.wantMut == rrMutDropIfArm || g.idx%4 == 0
	id, d1, d2 := g.rng.rng(1, 18), g.rng.rng(1, 8), g.rng.rng(1, 8)
	kv, h, own := g.fresh("k"), g.fresh("h"), g.fresh("b")
	for k := int64(0); k < 2; k++ {
		g.openModel(h, id+k)
		g.moveModel(own, h)
		g.addModel(own, map[bool]int64{true: d1, false: d2}[k == 0])
		g.printInt(g.getModel(own))
		g.closeModel(own, rrStateHas)
	}
	ifLn := g.emitBlock("    for %s in 0..2 {\n        match open_box(%d + %s) {\n            Some(%s) {\n                var %s = move %s\n                if %s == 0 {",
		kv, id, kv, h, own, h, kv)
	if give {
		g.counts[rrIfGive]++
		c1 := g.emitBlock("                    add_box(mut %s, %d)\n                    print(get_box(%s))\n                    close_box(move %s)", own, d1, own, own)
		g.emitBlock("                } else {\n                    add_box(mut %s, %d)\n                    print(get_box(%s))\n                    close_box(move %s)\n                }\n            }\n            None {}\n        }\n    }", own, d2, own, own)
		g.mutSites = append(g.mutSites, rrMutSite{rrMutDropIfArm, "drop_if_arm_close", "                    ", own, c1, ifLn, 17})
	} else {
		g.counts[rrIfKeep]++
		g.emitBlock("                    add_box(mut %s, %d)\n                } else {\n                    add_box(mut %s, %d)\n                }\n                print(get_box(%s))\n                close_box(move %s)\n            }\n            None {}\n        }\n    }", own, d1, own, d2, own, own)
	}
}

func (g *rrGen) stepMatchGiveOrKeep() {
	give, hasTag := g.wantMut == rrMutDropMatchArm, ((g.idx/8)+g.idx)%2 == 0
	id, kVal := g.rng.rng(1, 20), g.rng.rng(1, 9)
	own, tag, k, tagInit := g.fresh("b"), g.fresh("t"), g.fresh("k"), "None"
	if hasTag {
		tagInit = fmt.Sprintf("Some(%d)", kVal)
	}
	g.withOpenBox(id, func(h string) {
		g.moveModel(own, h)
		mLn := g.emitBlock("            var %s = move %s\n            let %s: Option[i64] = %s\n            match %s {", own, h, tag, tagInit, tag)
		if give {
			g.counts[rrMatchGive]++
			if hasTag {
				g.addModel(own, kVal)
			}
			g.printInt(g.getModel(own))
			g.closeModel(own, rrStateHas)
			c1 := g.emitBlock("                Some(%s) {\n                    add_box(mut %s, %s)\n                    print(get_box(%s))\n                    close_box(move %s)", k, own, k, own, own)
			g.emitBlock("                }\n                None {\n                    print(get_box(%s))\n                    close_box(move %s)\n                }\n            }", own, own)
			g.mutSites = append(g.mutSites, rrMutSite{rrMutDropMatchArm, "drop_match_arm_close", "                    ", own, c1, mLn, 13})
		} else {
			g.counts[rrMatchKeep]++
			g.addModel(own, map[bool]int64{true: kVal, false: 1}[hasTag])
			g.printInt(g.getModel(own))
			g.closeModel(own, rrStateHas)
			g.emitBlock("                Some(%s) {\n                    add_box(mut %s, %s)\n                }\n                None {\n                    add_box(mut %s, 1)\n                }\n            }\n            print(get_box(%s))\n            close_box(move %s)", k, own, k, own, own, own)
		}
	})
}

func (g *rrGen) stepDeferMove() {
	id, d, own := g.rng.rng(1, 20), g.rng.rng(1, 9), g.fresh("b")
	g.counts[rrDeferMove]++
	g.withOpenBox(id, func(h string) {
		g.moveModel(own, h)
		defLn := g.emitBlock("            var %s = move %s\n            defer print(open_count())\n            defer close_box(move %s)", own, h, own)
		g.deferModel(own)
		g.addModel(own, d)
		g.printInt(g.getModel(own))
		// LIFO defers: get_box, open_count (before close), close_box, open_count (after close).
		g.printInt(g.getModel(own))
		g.printOpenCount()
		g.closeModel(own, rrStateDeferred)
		g.printOpenCount()
		g.emitBlock("            defer print(open_count())\n            defer print(get_box(%s))\n            add_box(mut %s, %d)\n            print(get_box(%s))", own, own, d, own)
		g.mutSites = append(g.mutSites, rrMutSite{rrMutAfterDefer, "move_after_defer", "            ", own, defLn, 0, 0})
	})
}

func (g *rrGen) stepEarlyExitDefer() {
	id1, neg, id2, d := g.rng.rng(1, 15), -g.rng.rng(1, 5), g.rng.rng(1, 15), g.rng.rng(1, 9)
	v1, v2, t1, t2 := g.fresh("v"), g.fresh("v"), g.fresh("t"), g.fresh("t")
	g.counts[rrEarlyExitDefer]++

	g.openModel(t1, id1)
	g.deferModel(t1)
	g.openFailModel(neg)
	g.closeModel(t1, rrStateDeferred)
	g.printOpenCount()
	g.printInt(-1)
	g.openModel(t2, id2)
	g.deferModel(t2)
	g.addModel(t2, d)
	retVal := g.getModel(t2)
	g.closeModel(t2, rrStateDeferred)
	g.printOpenCount()
	g.printInt(retVal)

	g.emitBlock(
		"    match try_with_defer(%d, %d) {\n        Some(%s) {\n            print(%s)\n        }\n        None {\n            print(-1)\n        }\n    }\n"+
			"    match ret_with_defer(%d, %d, true) {\n        Some(%s) {\n            print(%s)\n        }\n        None {\n            print(-1)\n        }\n    }",
		id1, neg, v1, v1, id2, d, v2, v2)

	// The same two calls without the early exit: the registered calls still
	// run once, at the end.
	v3, v4, t3, t4, t5 := g.fresh("v"), g.fresh("v"), g.fresh("t"), g.fresh("t"), g.fresh("t")
	g.openModel(t3, id2)
	g.deferModel(t3)
	g.openModel(t4, id1)
	sum := g.getModel(t3)
	sum += g.getModel(t4)
	g.closeModel(t4, rrStateHas)
	g.closeModel(t3, rrStateDeferred)
	g.printOpenCount()
	g.printInt(sum)
	g.openModel(t5, id1)
	g.deferModel(t5)
	g.addModel(t5, d)
	late := g.getModel(t5) + 1
	g.closeModel(t5, rrStateDeferred)
	g.printOpenCount()
	g.printInt(late)
	g.emitBlock(
		"    match try_with_defer(%d, %d) {\n        Some(%s) {\n            print(%s)\n        }\n        None {\n            print(-1)\n        }\n    }\n"+
			"    match ret_with_defer(%d, %d, false) {\n        Some(%s) {\n            print(%s)\n        }\n        None {\n            print(-1)\n        }\n    }",
		id2, id1, v3, v3, id1, d, v4, v4)
}

func (g *rrGen) stepLoopOpenClose() {
	n := g.rng.rng(2, 4)
	stopAt, base := g.rng.rng(1, n), g.rng.rng(1, 10)
	iv, h, own := g.fresh("i"), g.fresh("h"), g.fresh("b")
	g.counts[rrLoopOpenClose]++
	g.emitBlock(
		"    for %s in 0..%d {\n        defer print(open_count())\n        match open_box(%s + %d) {\n            Some(%s) {\n"+
			"                var %s = move %s\n                add_box(mut %s, %s)\n                print(get_box(%s))\n"+
			"                if %s == 0 {\n                    close_box(move %s)\n                    continue\n                }\n"+
			"                defer close_box(move %s)\n                if %s == %d {\n                    break\n                }\n"+
			"            }\n            None {}\n        }\n    }",
		iv, n, iv, base, h, own, h, own, iv, own, iv, own, own, iv, stopAt)
	for i := int64(0); i < n; i++ {
		g.openModel(h, i+base)
		g.moveModel(own, h)
		g.addModel(own, i)
		g.printInt(g.getModel(own))
		if i == 0 {
			g.closeModel(own, rrStateHas)
			g.printOpenCount()
			continue
		}
		g.deferModel(own)
		g.closeModel(own, rrStateDeferred)
		g.printOpenCount()
		if i == stopAt {
			break
		}
	}

	jv, outer := g.fresh("j"), g.fresh("b")
	g.withOpenBox(base+20, func(oh string) {
		g.moveModel(outer, oh)
		for j := int64(0); j < 2; j++ {
			g.addModel(outer, j+1)
		}
		g.printInt(g.getModel(outer))
		g.closeModel(outer, rrStateHas)
		forLn := g.emitBlock("            var %s = move %s\n            for %s in 0..2 {", outer, oh, jv)
		bodyLn := g.emitBlock("                add_box(mut %s, %s + 1)", outer, jv)
		g.emitBlock("            }\n            print(get_box(%s))\n            close_box(move %s)", outer, outer)
		g.mutSites = append(g.mutSites, rrMutSite{rrMutForMove, "for_move_outer", "                ", outer, bodyLn, forLn, 13})
	})
}

func (g *rrGen) stepExternValues() {
	a, b, c := g.rng.rng(1, 20), g.rng.rng(1, 20), g.rng.rng(-5, 10)
	dx, dy, px, py, sc := g.rng.rng(1, 4), g.rng.rng(1, 4), g.rng.rng(1, 6), g.rng.rng(1, 6), g.rng.rng(1, 3)
	s0, s1, d0, d1, k := g.rng.rng(1, 10), g.rng.rng(1, 10), g.rng.rng(1, 10), g.rng.rng(1, 10), g.rng.rng(1, 5)
	va, vb, vd, vp, vs, vt := g.fresh("a"), g.fresh("b"), g.fresh("d"), g.fresh("v"), g.fresh("s"), g.fresh("t")
	g.counts[rrExternNum]++
	g.counts[rrExternVec]++
	g.counts[rrExternSlice]++

	g.emitBlock(
		"    let %s: i64 = %d\n    var %s: i64 = %d\n    print(num_mix(%s, mut %s, %d))\n    print(%s)\n"+
			"    let %s = Vec2{x: %d.0, y: %d.0}\n    var %s = Vec2{x: %d.0, y: %d.0}\n"+
			"    vec_step(%s, mut %s, %d.0)\n    print(%s.x)\n    print(%s.y)\n"+
			"    let %s: [2]i64 = [%d, %d]\n    var %s: [2]i64 = [%d, %d]\n"+
			"    print(slice_bump(%s, mut %s, %d))\n    print(%s[0])\n    print(%s[1])",
		va, a, vb, b, va, vb, c, vb,
		vd, dx, dy, vp, px, py, vd, vp, sc, vp, vp,
		vs, s0, s1, vt, d0, d1, vs, vt, k, vt, vt)
	bA, pxA, pyA, d0A, d1A := b+a+c, px+dx*sc, py+dy*sc, d0+k, d1+k
	sum := s0 + s1 + d0A + d1A
	g.recCall(fmt.Sprintf("call rr_num_mix x%s x%s %d = %d x%s", rrHex64(a), rrHex64(b), c, bA, rrHex64(bA)))
	g.recCall(fmt.Sprintf("call rr_vec_step x%s%s x%s%s %s = x%s%s",
		rrHexF32(float32(dx)), rrHexF32(float32(dy)), rrHexF32(float32(px)), rrHexF32(float32(py)),
		rrF32Word(float32(sc)), rrHexF32(float32(pxA)), rrHexF32(float32(pyA))))
	g.recCall(fmt.Sprintf("call rr_slice_bump x%s%s x%s%s %d = %d x%s%s",
		rrHex64(s0), rrHex64(s1), rrHex64(d0), rrHex64(d1), k, sum, rrHex64(d0A), rrHex64(d1A)))
	for _, v := range []int64{bA, bA, pxA, pyA, sum, d0A, d1A} {
		g.printInt(v)
	}
}

func (g *rrGen) stepStopWhileOpen() {
	id, tag, own, z := g.rng.rng(1, 15), g.rng.rng(100, 199), g.fresh("b"), g.fresh("z")
	g.counts[rrStopWhileOpen]++
	g.withOpenBox(id, func(h string) {
		g.moveModel(own, h)
		g.deferModel(own)
		g.printInt(g.getModel(own))
		// Neither defer close_box nor defer print may run on a stop (7.12, 26.5).
		ln := g.emitBlock(
			"            var %s = move %s\n            defer print(%d)\n            defer close_box(move %s)\n"+
				"            print(get_box(%s))\n            let %s: i64 = 0\n            print(1 / %s)",
			own, h, tag, own, own, z, z)
		g.stopCode, g.stopLine, g.stopCol = "R0102", ln, 21
	})
}

func (g *rrGen) buildMutation(m rrMutSite) rrMutation {
	ls := append([]string(nil), g.lines...)
	i := m.targetLn - 1
	join := func(s []string) string { return strings.Join(s, "\n") + "\n" }
	switch m.kind {
	case rrMutDropClose:
		return rrMutation{m.kind, m.name, join(append(ls[:i], ls[i+1:]...)), "E5014", m.anchorLn - 1, m.colSpec, true}
	case rrMutDropIfArm, rrMutDropMatchArm:
		return rrMutation{m.kind, m.name, join(append(ls[:i], ls[i+1:]...)), "E5015", m.anchorLn, m.colSpec, true}
	case rrMutForMove:
		ls[i] = m.indent + "close_box(move " + m.owner + ")"
		return rrMutation{m.kind, m.name, join(ls), "E5015", m.anchorLn, m.colSpec, true}
	case rrMutDoubleMove, rrMutAfterDefer:
		ins := m.indent + "close_box(move " + m.owner + ")"
		ls = append(ls[:i+1], append([]string{ins}, ls[i+1:]...)...)
		return rrMutation{m.kind, m.name, join(ls), "E5013", m.targetLn + 1, len(m.indent) + len("close_box(move ") + 1, false}
	case rrMutUseAfter:
		ins := m.indent + "print(get_box(" + m.owner + "))"
		ls = append(ls[:i+1], append([]string{ins}, ls[i+1:]...)...)
		return rrMutation{m.kind, m.name, join(ls), "E5013", m.targetLn + 1, len(m.indent) + len("print(get_box(") + 1, false}
	case rrMutDropWord:
		ls[i] = strings.Replace(ls[i], "close_box(move "+m.owner+")", "close_box("+m.owner+")", 1)
		return rrMutation{m.kind, m.name, join(ls), "E4021", m.targetLn, len(m.indent) + len("close_box(") + 1, true}
	default:
		panic("unknown mutation kind")
	}
}

func generateRandomResourceProgram(seed uint64, idx int) rrProgram {
	spec := rrMutSpecs[idx%len(rrMutSpecs)]
	g := &rrGen{idx: idx, wantMut: spec.kind, rng: newRRRNG(seed, idx), owners: map[string]rrOwner{}}
	g.emitBlock("%s", randResDecls)
	g.emitHelpers()
	g.emitBlock("\nfn main() {")

	steps := []func(){
		g.stepVarAndExternStruct, g.stepMoveIntoAndOutFn, g.stepMultiBox,
		g.stepMoveOptAndFail, g.stepMoveRes, g.stepIfGiveOrKeep,
		g.stepMatchGiveOrKeep, g.stepDeferMove, g.stepEarlyExitDefer,
		g.stepLoopOpenClose, g.stepExternValues,
	}
	chosen := []int{idx % len(steps)}
	if spec.step != chosen[0] {
		chosen = append(chosen, spec.step)
	}
	order := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	rrShuffle(g.rng, order)
	for _, k := range order {
		if !slices.Contains(chosen, k) && len(chosen) < 5 {
			chosen = append(chosen, k)
		}
	}
	rrShuffle(g.rng, chosen)
	for _, k := range chosen {
		steps[k]()
	}

	if idx%7 == 6 {
		g.stepStopWhileOpen()
	} else {
		if g.openNow != 0 {
			panic(fmt.Sprintf("model: openNow=%d at end of main", g.openNow))
		}
		g.emit("    print(open_count())")
		g.printOpenCount()
	}
	g.emit("}")
	var muts []rrMutation
	for _, site := range g.mutSites {
		if site.kind == spec.kind {
			m := g.buildMutation(site)
			g.counts[m.kind]++
			muts = append(muts, m)
			break
		}
	}
	if len(muts) == 0 {
		panic(fmt.Sprintf("generator: missing mutation site for %s (idx=%d)", rrFormNames[spec.kind], idx))
	}
	return rrProgram{
		src: strings.Join(g.lines, "\n") + "\n", wantOut: g.wantOut.String(),
		wantCalls: g.wantCalls, stopCode: g.stopCode, stopLine: g.stopLine, stopCol: g.stopCol,
		counts: g.counts, muts: muts,
	}
}

func rrWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runASanWithLink(r testRunner, dir, fn, linkPath string) (execResult, error) {
	cFile, binFile, asanExe := "main.c", "main.bin", "main.asan"
	if runtime.GOOS == "windows" {
		binFile, asanExe = binFile+".exe", asanExe+".exe"
	}
	if err := r.checkBuildOK(r.execCmd(dir, r.bin, "build", fn, "--link", linkPath, "--emit-c", cFile, "-o", binFile, "--virtual-clock"), "build --emit-c", fn); err != nil {
		return execResult{}, err
	}
	cc := r.cc
	if cc == "" {
		if cc = os.Getenv("CC"); cc == "" {
			cc = "clang"
		}
	}
	kind, err := r.detectCCKind(dir, cc)
	if err != nil {
		return execResult{}, err
	}
	ccFlags, err := asanCCFlags(kind, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return execResult{}, err
	}
	ccArgs := append(append([]string(nil), ccFlags...), cFile, linkPath, "-o", asanExe, "-pthread", "-lm")
	if err := r.checkBuildOK(r.execCmd(dir, cc, ccArgs...), "asan-compile", fn); err != nil {
		return execResult{}, err
	}
	return r.runCompiledExe(dir, filepath.Join(dir, asanExe)), nil
}

func checkRecordCalls(raw string, wantCalls []string) error {
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	if len(lines) < 2 {
		return fmt.Errorf("record has only %d lines", len(lines))
	}
	if got := lines[2:]; !slices.Equal(got, wantCalls) {
		return fmt.Errorf("record calls mismatch (want=%d, got=%d):\n%s",
			len(wantCalls), len(got), diffOutput(strings.Join(wantCalls, "\n")+"\n", strings.Join(got, "\n")+"\n"))
	}
	return nil
}

func runOneRandomResource(t *testing.T, r testRunner, recVer, linkPath string, seed uint64, idx int, p rrProgram) {
	t.Helper()
	dir := t.TempDir()
	const fn = "main.chi"
	rrWriteFile(t, filepath.Join(dir, fn), p.src)
	repro := fmt.Sprintf("CC=%q CHIDOLI_SANITIZE=%q CHIDOLI_RANDOM_SEED=%d CHIDOLI_RANDOM_ONLY=%d go test -v -run %q ./tests/",
		os.Getenv("CC"), os.Getenv("CHIDOLI_SANITIZE"), seed, idx, t.Name())
	check := func(what string, err error, src string) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed=%d idx=%d: %s: %v\nreproduce: %s\n%s", seed, idx, what, err, repro, src)
		}
	}
	hdr := testHeader{kind: expectRun, stdout: p.wantOut}
	if p.stopCode != "" {
		hdr = testHeader{kind: expectStop, stdout: p.wantOut, code: p.stopCode, line: p.stopLine, column: p.stopCol}
	}
	if r.sanitize == sanitizeAddress {
		res, err := runASanWithLink(r, dir, fn, linkPath)
		check("asan build", err, p.src)
		check("asan run", r.checkRuntime(res, fn, hdr), p.src)
		return
	}
	check("non-canonical layout (16)", r.checkExecOK(r.execCmd(dir, r.bin, "fmt", "--check", fn), 0, "fmt --check", nil), p.src)
	if got, err := os.ReadFile(filepath.Join(dir, fn)); err != nil || string(got) != p.src {
		check("fmt --check modified "+fn, fmt.Errorf("err=%v", err), "")
	}
	check("check", r.checkBuildOK(r.execCmd(dir, r.bin, "check", fn), "check", fn), p.src)
	if idx%2 == 0 {
		args := []string{"run"}
		if r.sanitize == sanitizeUBSan {
			args = append(args, "--sanitize")
		}
		check("plain run --link", r.checkRuntime(r.execCmd(dir, r.bin, append(args, fn, "--link", linkPath)...), fn, hdr), p.src)
	}
	check("record run", r.checkRuntime(r.recordRun(dir, fn, "--link", linkPath), fn, hdr), p.src)
	raw, err := os.ReadFile(filepath.Join(dir, recordName))
	check("read record", err, "")
	check("record form", checkRecordFormFor(recVer, string(raw), []byte(p.src)), p.src)
	check("record calls", checkRecordCalls(string(raw), p.wantCalls), p.src)
	for _, rp := range r.replayersFor(recVer) {
		check(rp.name+" replay", r.checkRuntime(r.replay(rp, dir, fn, recordName), fn, hdr), p.src)
	}
	for mi, m := range p.muts {
		badFn := fmt.Sprintf("bad_%d.chi", mi)
		rrWriteFile(t, filepath.Join(dir, badFn), m.src)
		badRes := r.execCmd(dir, r.bin, "check", badFn)
		check("mut "+m.name, r.checkExecOK(badRes, 1, "check "+m.name, nil), m.src)
		if badRes.stdout != "" {
			check("mut "+m.name, fmt.Errorf("non-empty stdout %q", badRes.stdout), m.src)
		}
		wantPrefix := fmt.Sprintf("error[%s] %s:%d:%d:", m.code, badFn, m.line, m.col)
		check("mut "+m.name, checkCompileErrorDiagnostic(badRes.stderr, wantPrefix, m.needHelp), m.src)
	}
}

func TestRandomResourcesGenerator(t *testing.T) {
	for seed := uint64(0); seed < 200; seed++ {
		var tot [rrFormCount]int
		for idx := 0; idx < defaultRandomCount; idx++ {
			p := generateRandomResourceProgram(seed, idx)
			if idx == 0 && generateRandomResourceProgram(seed, idx).src != p.src {
				t.Fatalf("non-deterministic generator for seed=%d idx=%d", seed, idx)
			}
			for f := rrForm(0); f < rrFormCount; f++ {
				tot[f] += p.counts[f]
			}
		}
		for f := rrForm(0); f < rrFormCount; f++ {
			if tot[f] < 1 {
				t.Fatalf("seed=%d: form %s appeared 0 times in %d programs", seed, rrFormNames[f], defaultRandomCount)
			}
		}
	}
}

func TestRandomResources(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping random resource tests in -short mode")
	}
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	// Each program runs several processes, so the count is capped at 20 for
	// runs up to 400 and scaled to count/20 above that (200 programs give 20,
	// 1000 give 50).
	cfg.count = max(min(cfg.count, defaultRandomCount), cfg.count/20)
	const compilerDir, interpDir = "../compiler/cmd/chidoli", "../interp/cmd/interp"
	requireImplDir(t, "compiler", compilerDir)
	runner := testRunner{kind: implCompiler, bin: buildImpl(t, compilerDir, "chidoli"), timeout: processTimeout, sanitize: cfg.sanitize}
	var recVer string
	if cfg.sanitize != sanitizeAddress {
		requireImplDir(t, "interpreter", interpDir)
		runner.interp, runner.interpRecords, recVer = buildImpl(t, interpDir, "interp"), buildInterpRecords(t), compilerVersion(t)
	}
	linkPath := filepath.Join(t.TempDir(), "rand_res.c")
	rrWriteFile(t, linkPath, randResCSrc)

	indices := []int{cfg.only}
	if !cfg.hasOnly {
		indices = make([]int, cfg.count)
		for i := range indices {
			indices[i] = i
		}
	}
	var tot [rrFormCount]int
	progs := make([]rrProgram, len(indices))
	for k, idx := range indices {
		progs[k] = generateRandomResourceProgram(cfg.seed, idx)
		if k == 0 && generateRandomResourceProgram(cfg.seed, idx).src != progs[k].src {
			t.Fatalf("non-deterministic generator for seed=%d idx=%d", cfg.seed, idx)
		}
		for f := rrForm(0); f < rrFormCount; f++ {
			tot[f] += progs[k].counts[f]
		}
	}
	t.Run("run", func(t *testing.T) {
		for k, idx := range indices {
			p := progs[k]
			t.Run(fmt.Sprintf("seed_%d/idx_%d", cfg.seed, idx), func(t *testing.T) {
				t.Parallel()
				runOneRandomResource(t, runner, recVer, linkPath, cfg.seed, idx, p)
			})
		}
	})
	parts := make([]string, rrFormCount)
	for f := rrForm(0); f < rrFormCount; f++ {
		parts[f] = fmt.Sprintf("%s=%d", rrFormNames[f], tot[f])
		if !cfg.hasOnly && cfg.count >= defaultRandomCount && tot[f] < 1 {
			t.Errorf("form %s appeared %d times, want >= 1", rrFormNames[f], tot[f])
		}
	}
	t.Logf("random resource counts (seed=%d, count=%d): %s", cfg.seed, len(indices), strings.Join(parts, ", "))
}
