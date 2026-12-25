package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Random tests for resources, moves, and external C functions (rules 18, 19,
// 26, 27). Each accepted program runs once with --record and --link, then both
// compiler and interpreter replay that record; all three must match the model.
// Structs and lists cannot hold resources (26.1, 26.3), and external functions
// cannot return Result[R, E] (27.1), so Option[Box] and Result[Box, i64] are
// used where the rules allow.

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
static void rr_die(const char *w, const char *why) {
    fprintf(stderr, "rand_res.c: %s: %s\n", w, why); abort();
}
static int64_t rr_index(const struct Box *b, const char *w) {
    if (b == NULL) rr_die(w, "null pointer");
    for (int i = 0; i < RR_CAP; i++)
        if (b == &rr_slots[i]) {
            if (!rr_slots[i].open) rr_die(w, "already closed");
            return i;
        }
    rr_die(w, "unknown pointer"); return -1;
}
struct Box *rr_open(int64_t id) {
    if (id < 0) return NULL;
    for (int i = 0; i < RR_CAP; i++)
        if (!rr_slots[i].open) {
            rr_slots[i].id = id; rr_slots[i].val = id * 10; rr_slots[i].open = 1;
            rr_open_now++; return &rr_slots[i];
        }
    rr_die("rr_open", "table full"); return NULL;
}
int64_t rr_get(const struct Box *b) { return rr_slots[rr_index(b, "rr_get")].val; }
void rr_add(struct Box *b, int64_t d) { rr_slots[rr_index(b, "rr_add")].val += d; }
void rr_close(struct Box *b) {
    int64_t i = rr_index(b, "rr_close");
    rr_slots[i].open = 0; rr_slots[i].val = 0; rr_open_now--;
}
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

type rrForm int

const (
	rrVarRes rrForm = iota
	rrMoveIntoFn
	rrMoveOutFn
	rrMoveOpt
	rrMoveRes
	rrOpenFail
	rrIfGive
	rrIfKeep
	rrMatchGive
	rrMatchKeep
	rrDeferMove
	rrLoopOpenClose
	rrExternNum
	rrExternVec
	rrExternSlice
	rrExternStruct
	rrStopWhileOpen
	rrMutDropClose
	rrMutDropArm
	rrMutDoubleMove
	rrMutUseAfter
	rrMutDropWord
	rrMutAfterDefer
	rrFormCount
)

var rrFormNames = [rrFormCount]string{
	"var_res", "move_into_fn", "move_out_fn", "move_opt", "move_res",
	"open_fail", "if_give", "if_keep", "match_give", "match_keep",
	"defer_move", "loop_open_close", "extern_num", "extern_vec",
	"extern_slice", "extern_struct", "stop_while_open",
	"mut_drop_close", "mut_drop_arm", "mut_double_move",
	"mut_use_after", "mut_drop_word", "mut_after_defer",
}

type rrOwnerState int

const (
	rrStateNone rrOwnerState = iota
	rrStateHas
	rrStateDeferred
)

type rrOwner struct {
	state rrOwnerState
	val   int64
}
type rrMutation struct {
	kind            rrForm
	name, src, code string
	line, col       int
}
type rrProgram struct {
	src, wantOut, stopCode string
	stopLine, stopCol      int
	counts                 [rrFormCount]int
	muts                   []rrMutation
}
type rrMutSite struct {
	kind                rrForm
	name, indent, owner string
	targetLn, anchorLn  int
	anchorCol           int
}
type rrGen struct {
	rng               *rrRNG
	lines             []string
	wantOut           strings.Builder
	owners            map[string]rrOwner
	openNow           int64
	passBias, conBias int64
	nextVar           int
	counts            [rrFormCount]int
	mutSites          []rrMutSite
	stopCode          string
	stopLine, stopCol int
}

func (g *rrGen) emit(s string) int     { g.lines = append(g.lines, s); return len(g.lines) }
func (g *rrGen) fresh(p string) string { g.nextVar++; return fmt.Sprintf("%s_%d", p, g.nextVar) }
func (g *rrGen) printInt(v int64)      { fmt.Fprintf(&g.wantOut, "%d\n", v) }
func (g *rrGen) emitBlock(f string, a ...any) int {
	g.lines = append(g.lines, strings.Split(fmt.Sprintf(f, a...), "\n")...)
	return len(g.lines)
}
func (g *rrGen) openModel(name string, id int64) {
	g.owners[name] = rrOwner{rrStateHas, id * 10}
	g.openNow++
}
func (g *rrGen) useModel(name string, delta int64) int64 {
	o := g.owners[name]
	if o.state == rrStateNone {
		panic("model: use on moved " + name)
	}
	o.val += delta
	g.owners[name] = o
	return o.val
}
func (g *rrGen) setState(name string, want, next rrOwnerState, closeDelta int64) int64 {
	o := g.owners[name]
	if o.state != want {
		panic("model: bad state on " + name)
	}
	o.state = next
	g.owners[name] = o
	g.openNow += closeDelta
	return o.val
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

fn wrap_opt(id: i64, d: i64) -> Option[Box] {
    var own = open_box(id)?
    add_box(mut own, d)
    return Some(move own)
}

fn wrap_res(id: i64, d: i64) -> Result[Box, i64] {
    var own = ok_or(open_box(id), -id)?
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
		g.owners[own] = rrOwner{rrStateHas, g.setState(h, rrStateHas, rrStateNone, 0)}
		val := g.useModel(own, d)
		closeLn = g.emitBlock(
			"            var %s = move %s\n            add_box(mut %s, %d)\n"+
				"            let %s = Pair{a: %d, b: %d}\n            var %s = Pair{a: %d, b: %d}\n"+
				"            print(pair_mix(%s, mut %s, %s))\n            print(%s.a)\n"+
				"            close_box(move %s)",
			own, h, own, d, inp, pa, pb, out, oa, ob, inp, out, own, out, own)
		g.setState(own, rrStateHas, rrStateNone, -1)
		oa += pa + val
		ob += pb
		g.printInt(oa + ob)
		g.printInt(oa)
	})
	g.mutSites = append(g.mutSites,
		rrMutSite{rrMutDropClose, "drop_close", "            ", own, closeLn, endLn, 9},
		rrMutSite{rrMutDoubleMove, "double_move", "            ", own, closeLn, 0, 0},
		rrMutSite{rrMutUseAfter, "use_after_move", "            ", own, closeLn, 0, 0},
		rrMutSite{rrMutDropWord, "drop_move_word", "            ", own, closeLn, 0, 0},
	)
}

func (g *rrGen) stepMoveIntoAndOutFn() {
	id, d1, d2 := g.rng.rng(1, 20), g.rng.rng(1, 10), g.rng.rng(1, 10)
	b2 := g.fresh("b")
	g.counts[rrMoveIntoFn]++
	g.counts[rrMoveOutFn]++
	g.withOpenBox(id, func(h string) {
		g.owners[b2] = rrOwner{rrStateHas, g.setState(h, rrStateHas, rrStateNone, 0) + d1 + g.passBias}
		g.printInt(g.setState(b2, rrStateHas, rrStateNone, -1) + d2 + g.conBias)
		g.emitBlock("            let %s = pass_through(move %s, %d)\n            print(consume_box(move %s, %d))", b2, h, d1, b2, d2)
	})
}

func (g *rrGen) stepMoveOptAndFail() {
	id, d, keep, neg := g.rng.rng(1, 20), g.rng.rng(1, 9), g.rng.coin(), -g.rng.rng(1, 5)
	opt, b, f := g.fresh("o"), g.fresh("b"), g.fresh("f")
	g.counts[rrMoveOpt]++
	g.counts[rrOpenFail]++
	if keep {
		g.openModel(b, id)
		g.printInt(g.useModel(b, d))
		g.setState(b, rrStateHas, rrStateNone, -1)
	} else {
		g.printInt(-1)
	}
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
	g.printInt(g.useModel(b, d))
	g.setState(b, rrStateHas, rrStateNone, -1)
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
	give, cond := g.rng.coin(), g.rng.coin()
	id, d1, d2, own := g.rng.rng(1, 20), g.rng.rng(1, 8), g.rng.rng(1, 8), g.fresh("b")
	g.withOpenBox(id, func(h string) {
		g.owners[own] = rrOwner{rrStateHas, g.setState(h, rrStateHas, rrStateNone, 0)}
		g.printInt(g.useModel(own, map[bool]int64{true: d1, false: d2}[cond]))
		g.setState(own, rrStateHas, rrStateNone, -1)
		ifLn := g.emitBlock("            var %s = move %s\n            if %t {", own, h, cond)
		if give {
			g.counts[rrIfGive]++
			c1 := g.emitBlock("                add_box(mut %s, %d)\n                print(get_box(%s))\n                close_box(move %s)", own, d1, own, own)
			g.emitBlock("            } else {\n                add_box(mut %s, %d)\n                print(get_box(%s))\n                close_box(move %s)\n            }", own, d2, own, own)
			g.mutSites = append(g.mutSites, rrMutSite{rrMutDropArm, "drop_if_arm_close", "                ", own, c1, ifLn, 13})
		} else {
			g.counts[rrIfKeep]++
			g.emitBlock("                add_box(mut %s, %d)\n            } else {\n                add_box(mut %s, %d)\n            }\n            print(get_box(%s))\n            close_box(move %s)", own, d1, own, d2, own, own)
		}
	})
}

func (g *rrGen) stepMatchGiveOrKeep() {
	give, hasTag := g.rng.coin(), g.rng.coin()
	id, kVal := g.rng.rng(1, 20), g.rng.rng(1, 9)
	own, tag, k := g.fresh("b"), g.fresh("t"), g.fresh("k")
	tagInit := "None"
	if hasTag {
		tagInit = fmt.Sprintf("Some(%d)", kVal)
	}
	g.withOpenBox(id, func(h string) {
		g.owners[own] = rrOwner{rrStateHas, g.setState(h, rrStateHas, rrStateNone, 0)}
		mLn := g.emitBlock("            var %s = move %s\n            let %s: Option[i64] = %s\n            match %s {", own, h, tag, tagInit, tag)
		if give {
			g.counts[rrMatchGive]++
			g.printInt(g.useModel(own, map[bool]int64{true: kVal, false: 0}[hasTag]))
			g.setState(own, rrStateHas, rrStateNone, -1)
			c1 := g.emitBlock("                Some(%s) {\n                    add_box(mut %s, %s)\n                    print(get_box(%s))\n                    close_box(move %s)", k, own, k, own, own)
			g.emitBlock("                }\n                None {\n                    print(get_box(%s))\n                    close_box(move %s)\n                }\n            }", own, own)
			g.mutSites = append(g.mutSites, rrMutSite{rrMutDropArm, "drop_match_arm_close", "                    ", own, c1, mLn, 13})
		} else {
			g.counts[rrMatchKeep]++
			g.printInt(g.useModel(own, map[bool]int64{true: kVal, false: 1}[hasTag]))
			g.setState(own, rrStateHas, rrStateNone, -1)
			g.emitBlock("                Some(%s) {\n                    add_box(mut %s, %s)\n                }\n                None {\n                    add_box(mut %s, 1)\n                }\n            }\n            print(get_box(%s))\n            close_box(move %s)", k, own, k, own, own, own)
		}
	})
}

func (g *rrGen) stepDeferMove() {
	id, d, tag, own := g.rng.rng(1, 20), g.rng.rng(1, 9), g.rng.rng(100, 199), g.fresh("b")
	g.counts[rrDeferMove]++
	g.withOpenBox(id, func(h string) {
		g.owners[own] = rrOwner{rrStateHas, g.setState(h, rrStateHas, rrStateNone, 0)}
		defLn := g.emitBlock("            var %s = move %s\n            defer print(%d)\n            defer close_box(move %s)", own, h, tag, own)
		g.setState(own, rrStateHas, rrStateDeferred, 0)
		v := g.useModel(own, d)
		g.printInt(v)
		g.printInt(v)
		g.setState(own, rrStateDeferred, rrStateNone, -1)
		g.printInt(tag)
		g.emitBlock("            defer print(get_box(%s))\n            add_box(mut %s, %d)\n            print(get_box(%s))", own, own, d, own)
		g.mutSites = append(g.mutSites, rrMutSite{rrMutAfterDefer, "move_after_defer", "            ", own, defLn, 0, 0})
	})
}

func (g *rrGen) stepLoopOpenClose() {
	n := g.rng.rng(2, 4)
	stopAt, base := g.rng.rng(1, n), g.rng.rng(1, 10)
	iv, h, own := g.fresh("i"), g.fresh("h"), g.fresh("b")
	g.counts[rrLoopOpenClose]++
	g.emitBlock(
		"    for %s in 0..%d {\n        match open_box(%s + %d) {\n            Some(%s) {\n"+
			"                var %s = move %s\n                defer close_box(move %s)\n"+
			"                add_box(mut %s, %s)\n                print(get_box(%s))\n"+
			"                if %s == %d {\n                    break\n                }\n"+
			"            }\n            None {}\n        }\n    }",
		iv, n, iv, base, h, own, h, own, own, iv, own, iv, stopAt)
	for i := int64(0); i < n; i++ {
		g.printInt((i+base)*10 + i)
		if i == stopAt {
			break
		}
	}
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
	b += a + c
	d0 += k
	d1 += k
	for _, v := range []int64{b, b, px + dx*sc, py + dy*sc, s0 + s1 + d0 + d1, d0, d1} {
		g.printInt(v)
	}
}

func (g *rrGen) stepStopWhileOpen() {
	id, z := g.rng.rng(1, 15), g.fresh("z")
	g.counts[rrStopWhileOpen]++
	g.withOpenBox(id, func(h string) {
		g.printInt(g.useModel(h, 0))
		ln := g.emitBlock("            print(get_box(%s))\n            let %s: i64 = 0\n            print(1 / %s)", h, z, z)
		g.stopCode, g.stopLine, g.stopCol = "R0102", ln, 21
		g.emit("            close_box(move " + h + ")")
	})
}

func (g *rrGen) buildMutation(m rrMutSite) rrMutation {
	ls := append([]string(nil), g.lines...)
	i := m.targetLn - 1
	join := func(s []string) string { return strings.Join(s, "\n") + "\n" }
	switch m.kind {
	case rrMutDropClose:
		return rrMutation{m.kind, m.name, join(append(ls[:i], ls[i+1:]...)), "E5014", m.anchorLn - 1, m.anchorCol}
	case rrMutDropArm:
		return rrMutation{m.kind, m.name, join(append(ls[:i], ls[i+1:]...)), "E5015", m.anchorLn, m.anchorCol}
	case rrMutDoubleMove, rrMutAfterDefer:
		ins := m.indent + "close_box(move " + m.owner + ")"
		ls = append(ls[:i+1], append([]string{ins}, ls[i+1:]...)...)
		return rrMutation{m.kind, m.name, join(ls), "E5013", m.targetLn + 1, len(m.indent) + len("close_box(move ") + 1}
	case rrMutUseAfter:
		ins := m.indent + "print(get_box(" + m.owner + "))"
		ls = append(ls[:i+1], append([]string{ins}, ls[i+1:]...)...)
		return rrMutation{m.kind, m.name, join(ls), "E5013", m.targetLn + 1, len(m.indent) + len("print(get_box(") + 1}
	case rrMutDropWord:
		ls[i] = strings.Replace(ls[i], "close_box(move "+m.owner+")", "close_box("+m.owner+")", 1)
		return rrMutation{m.kind, m.name, join(ls), "E4021", m.targetLn, len(m.indent) + len("close_box(") + 1}
	default:
		panic("unknown mutation kind")
	}
}

func generateRandomResourceProgram(seed uint64, idx int) rrProgram {
	g := &rrGen{rng: newRRRNG(seed, idx), owners: map[string]rrOwner{}}
	g.emitBlock("%s", randResDecls)
	g.emitHelpers()
	g.emitBlock("\nfn main() {")

	steps := []func(){
		g.stepVarAndExternStruct, g.stepMoveIntoAndOutFn, g.stepMoveOptAndFail,
		g.stepMoveRes, g.stepIfGiveOrKeep, g.stepMatchGiveOrKeep,
		g.stepDeferMove, g.stepLoopOpenClose, g.stepExternValues,
	}
	order := []int{0, 1, 2, 3, 4, 5, 6, 7, 8}
	for i := len(order) - 1; i > 0; i-- {
		j := g.rng.intn(i + 1)
		order[i], order[j] = order[j], order[i]
	}
	must := idx % len(order)
	chosen := []int{must}
	for _, k := range order {
		if k != must && len(chosen) < 5 {
			chosen = append(chosen, k)
		}
	}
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
		g.printInt(0)
	}
	g.emit("}")

	var muts []rrMutation
	if n := len(g.mutSites); n > 0 {
		start := idx % n
		for k := 0; k < 2 && k < n; k++ {
			m := g.buildMutation(g.mutSites[(start+k)%n])
			g.counts[m.kind]++
			muts = append(muts, m)
		}
	}
	return rrProgram{
		src: strings.Join(g.lines, "\n") + "\n", wantOut: g.wantOut.String(),
		stopCode: g.stopCode, stopLine: g.stopLine, stopCol: g.stopCol,
		counts: g.counts, muts: muts,
	}
}

func checkRandResError(stderr, file string, m rrMutation) error {
	want := fmt.Sprintf("error[%s] %s:%d:%d:", m.code, file, m.line, m.col)
	lines, err := splitStderrLines(stderr)
	if err != nil {
		return err
	}
	for _, line := range lines {
		if strings.HasPrefix(line, want) {
			return checkMessage(line, want)
		}
	}
	return fmt.Errorf("missing %q in stderr:\n%s", want, stderr)
}

func rrWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runOneRandomResource(t *testing.T, r testRunner, recVer, linkPath string, seed uint64, idx int, p rrProgram) {
	t.Helper()
	dir := t.TempDir()
	const fn = "main.chi"
	rrWriteFile(t, filepath.Join(dir, fn), p.src)
	if err := r.checkExecOK(r.execCmd(dir, r.bin, "fmt", "--check", fn), 0, "fmt --check", nil); err != nil {
		t.Fatalf("seed=%d idx=%d: non-canonical layout (16): %v\n%s", seed, idx, err, p.src)
	}
	if got, err := os.ReadFile(filepath.Join(dir, fn)); err != nil || string(got) != p.src {
		t.Fatalf("seed=%d idx=%d: fmt --check modified %s", seed, idx, fn)
	}
	if err := r.checkBuildOK(r.execCmd(dir, r.bin, "check", fn), "check", fn); err != nil {
		t.Fatalf("seed=%d idx=%d: %v\n%s", seed, idx, err, p.src)
	}
	hdr := testHeader{kind: expectRun, stdout: p.wantOut}
	if p.stopCode != "" {
		hdr = testHeader{kind: expectStop, stdout: p.wantOut, code: p.stopCode, line: p.stopLine, column: p.stopCol}
	}
	if err := r.checkRuntime(r.recordRun(dir, fn, "--link", linkPath), fn, hdr); err != nil {
		t.Fatalf("seed=%d idx=%d: record run: %v\n%s", seed, idx, err, p.src)
	}
	raw, err := os.ReadFile(filepath.Join(dir, recordName))
	if err != nil {
		t.Fatalf("seed=%d idx=%d: read record: %v", seed, idx, err)
	}
	if err := checkRecordFormFor(recVer, string(raw), []byte(p.src)); err != nil {
		t.Fatalf("seed=%d idx=%d: record form: %v", seed, idx, err)
	}
	for _, rp := range r.replayersFor(recVer) {
		if err := r.checkRuntime(r.replay(rp, dir, fn, recordName), fn, hdr); err != nil {
			t.Fatalf("seed=%d idx=%d: %s replay: %v\n%s", seed, idx, rp.name, err, p.src)
		}
	}
	for mi, m := range p.muts {
		badFn := fmt.Sprintf("bad_%d.chi", mi)
		rrWriteFile(t, filepath.Join(dir, badFn), m.src)
		badRes := r.execCmd(dir, r.bin, "check", badFn)
		if err := r.checkExecOK(badRes, 1, "check "+m.name, nil); err != nil {
			t.Fatalf("seed=%d idx=%d mut=%s: %v\n%s", seed, idx, m.name, err, m.src)
		}
		if badRes.stdout != "" {
			t.Fatalf("seed=%d idx=%d mut=%s: non-empty stdout %q", seed, idx, m.name, badRes.stdout)
		}
		if err := checkRandResError(badRes.stderr, badFn, m); err != nil {
			t.Fatalf("seed=%d idx=%d mut=%s: %v\n%s", seed, idx, m.name, err, m.src)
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
	if cfg.sanitize == sanitizeAddress {
		t.Skip("CHIDOLI_SANITIZE=address compiles build C without --record/--replay")
	}
	// Each program takes seven or more processes, and the nightly suite has
	// nine minutes, so a long run makes one of twenty programs here.
	cfg.count = max(min(cfg.count, defaultRandomCount), cfg.count/20)
	const compilerDir, interpDir = "../compiler/cmd/chidoli", "../interp/cmd/interp"
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)
	runner := testRunner{
		kind: implCompiler, bin: buildImpl(t, compilerDir, "chidoli"),
		interp: buildImpl(t, interpDir, "interp"), timeout: processTimeout, sanitize: cfg.sanitize,
	}
	recVer, linkPath := compilerVersion(t), filepath.Join(t.TempDir(), "rand_res.c")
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
