package gen

import (
	"bytes"
	"fmt"
)

const lanesPreamble = `struct Dot {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

struct Gate {
    cx: f32
    cy: f32
    limit: f32
}

let dot_count: i64 = 32
let step_dt: f32 = 0.25

@noalloc
fn blend_col(dst: mut []f32, src: ref []f32, gain: f32) {
    let g: f32x8 = filled(gain)
    var i: i64 = 0
    for i <= dst.len - 8 {
        let a = load8(dst, i)
        let b = load8(src, i)
        let next = a + b * g
        store8(mut dst, i, next)
        i += 8
    }
}

@noalloc
fn clamp_col4(xs: mut []f32, lo: f32, hi: f32) -> i64 {
    let v_lo: f32x4 = filled(lo)
    let v_hi: f32x4 = filled(hi)
    var hits: i64 = 0
    var i: i64 = 0
    for i <= xs.len - 4 {
        let v = load4(xs, i)
        let low = v < v_lo
        let high = v > v_hi
        hits += count_of(low | high)
        let c = select(low, v_lo, select(high, v_hi, v))
        store4(mut xs, i, c)
        i += 4
    }
    return hits
}

@noalloc
fn sum_col(xs: ref []f32) -> f32 {
    var acc: f32x8 = zeroed()
    var i: i64 = 0
    for i <= xs.len - 8 {
        acc += load8(xs, i)
        i += 8
    }
    var sum: f32 = 0.0
    for k in 0..8 {
        sum += acc[k]
    }
    return sum
}
`

// Lanes returns a deterministic, valid v0.0.7 Chidoli program in canonical
// layout with exactly lines non-blank, non-comment lines (or the smallest
// possible number, about 90, if lines is less). It exercises lanes, masks,
// column arguments, loops over columns, and @noalloc in functions of ordinary
// size.
func Lanes(lines int) []byte {
	preLines := Measure([]byte(lanesPreamble)).Lines
	const minMainLines = 14
	const minWorkerLines = 22
	minLines := preLines + minWorkerLines + minMainLines
	if lines < minLines {
		lines = minLines
	}

	r := newRNG(uint64(lines)*0x9e3779b97f4a7c15 ^ 0x6a09e667f3bcc909)
	var b bytes.Buffer
	b.WriteString(lanesPreamble)
	rem := lines - preLines

	var roots, leafPool []string
	fnIdx := 0
	for rem > 50 {
		if len(roots) >= 16 && rem-24 >= 20 {
			take := min(len(roots), 20)
			cLines := max(take+7, 20)
			if rem-cLines >= 20 {
				name := fmt.Sprintf("lane_combine_%d", fnIdx)
				fnIdx++
				b.WriteByte('\n')
				emitLaneCombiner(&b, name, roots[:take], cLines, r)
				roots = append(roots[take:], name)
				rem -= cLines
				continue
			}
		}
		avail := rem - 24
		if avail < minWorkerLines {
			break
		}
		fnLines := pickFuncLines(avail, r)
		if fnLines < minWorkerLines {
			fnLines = minWorkerLines
		}
		name := fmt.Sprintf("lane_work_%d", fnIdx)
		fnIdx++
		b.WriteByte('\n')
		emitLaneWorker(&b, name, fnLines, leafPool, r)
		roots = append(roots, name)
		if len(leafPool) < 12 {
			leafPool = append(leafPool, name)
		}
		rem -= fnLines
	}

	b.WriteByte('\n')
	emitLaneMain(&b, roots, rem)
	return b.Bytes()
}

func emitLaneCombiner(b *bytes.Buffer, name string, callees []string, target int, r *rng) {
	b.WriteString("@noalloc\n")
	fmt.Fprintf(b, "fn %s(ps: mut soa []Dot, gate: ref Gate, seed: i64) -> i64 {\n", name)
	b.WriteString("    var acc: i64 = seed & 1023\n")
	rem := target - 5
	for i, fn := range callees {
		if rem <= 0 {
			break
		}
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %s(mut ps, gate, ((seed & 255) + %d) & 63))\n", fn, 1+r.intn(31)+i)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %d)\n", 1+r.intn(19))
	}
	b.WriteString("    return acc\n}\n")
}

func emitLaneWorker(b *bytes.Buffer, name string, target int, leafPool []string, r *rng) {
	b.WriteString("@noalloc\n")
	fmt.Fprintf(b, "fn %s(ps: mut soa []Dot, gate: ref Gate, seed: i64) -> i64 {\n", name)
	b.WriteString("    let dt: f32 = step_dt * f32((seed & 3) + 1)\n")
	b.WriteString("    var score: i64 = seed & 255\n")
	rem := target - 6
	for id := 1; rem > 0; id++ {
		rem -= emitLaneChunk(b, rem, id, leafPool, r)
	}
	b.WriteString("    return score\n}\n")
}

func emitLaneChunk(b *bytes.Buffer, rem, id int, leafPool []string, r *rng) int {
	k := 1 + r.intn(23)
	switch r.intn(7) {
	case 0:
		if rem >= 5 {
			fmt.Fprintf(b, "    for idx%d in 0..ps.len {\n", id)
			fmt.Fprintf(b, "        ps[idx%d].x += ps[idx%d].vx * dt\n", id, id)
			fmt.Fprintf(b, "        ps[idx%d].y += ps[idx%d].vy * dt\n", id, id)
			b.WriteString("    }\n")
			b.WriteString("    score = wrapping_add(score, ps.len)\n")
			return 5
		}
	case 1:
		if rem >= 18 {
			fmt.Fprintf(b, "    let gx%d: f32x8 = filled(gate.cx)\n", id)
			fmt.Fprintf(b, "    let gy%d: f32x8 = filled(gate.cy)\n", id)
			fmt.Fprintf(b, "    let lim%d: f32x8 = filled(gate.limit)\n", id)
			fmt.Fprintf(b, "    let z%d: f32x8 = zeroed()\n", id)
			fmt.Fprintf(b, "    let half%d: f32x8 = filled(0.5)\n", id)
			fmt.Fprintf(b, "    var j%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for j%d <= ps.len - 8 {\n", id)
			fmt.Fprintf(b, "        let x%d = load8(ps.x, j%d)\n", id, id)
			fmt.Fprintf(b, "        let y%d = load8(ps.y, j%d)\n", id, id)
			fmt.Fprintf(b, "        let d%d = sqrt((x%d - gx%d) * (x%d - gx%d) + (y%d - gy%d) * (y%d - gy%d))\n", id, id, id, id, id, id, id, id, id)
			fmt.Fprintf(b, "        let near%d = d%d < lim%d\n", id, id, id)
			fmt.Fprintf(b, "        let m%d = near%d & ~(x%d < z%d)\n", id, id, id, id)
			fmt.Fprintf(b, "        if any_of(m%d) {\n", id)
			fmt.Fprintf(b, "            score = wrapping_add(score, count_of(m%d))\n", id)
			b.WriteString("        }\n")
			fmt.Fprintf(b, "        store8(mut ps.x, j%d, select(m%d, x%d * half%d, x%d))\n", id, id, id, id, id)
			fmt.Fprintf(b, "        j%d += 8\n", id)
			b.WriteString("    }\n")
			return 18
		}
	case 2:
		if rem >= 14 {
			fmt.Fprintf(b, "    let lo%d: f32x4 = filled(-8.0)\n", id)
			fmt.Fprintf(b, "    let hi%d: f32x4 = filled(8.0)\n", id)
			fmt.Fprintf(b, "    var k%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for k%d <= ps.len - 4 {\n", id)
			fmt.Fprintf(b, "        let vx%d = load4(ps.vx, k%d)\n", id, id)
			fmt.Fprintf(b, "        let vy%d = load4(ps.vy, k%d)\n", id, id)
			fmt.Fprintf(b, "        var m%d: boolx4 = vx%d > hi%d\n", id, id, id)
			fmt.Fprintf(b, "        m%d |= vy%d < lo%d\n", id, id, id)
			fmt.Fprintf(b, "        if all_of(m%d) {\n", id)
			b.WriteString("            score = wrapping_add(score, 4)\n")
			b.WriteString("        }\n")
			fmt.Fprintf(b, "        store4(mut ps.vx, k%d, select(m%d, -vx%d, vx%d))\n", id, id, id, id)
			fmt.Fprintf(b, "        k%d += 4\n", id)
			b.WriteString("    }\n")
			return 14
		}
	case 3:
		if rem >= 5 {
			b.WriteString("    blend_col(mut ps.x, ps.vx, 0.25)\n")
			b.WriteString("    score = wrapping_add(score, clamp_col4(mut ps.y, -16.0, 16.0))\n")
			b.WriteString("    if sum_col(ps.x) > 0.0 {\n")
			b.WriteString("        score = wrapping_add(score, 1)\n")
			b.WriteString("    }\n")
			return 5
		}
	case 4:
		if rem >= 6 {
			fmt.Fprintf(b, "    for idx%d in 0..ps.len {\n", id)
			fmt.Fprintf(b, "        if ps[idx%d].x > gate.limit {\n", id)
			fmt.Fprintf(b, "            ps[idx%d].vx = -ps[idx%d].vx\n", id, id)
			b.WriteString("            score = wrapping_add(score, 1)\n")
			b.WriteString("        }\n")
			b.WriteString("    }\n")
			return 6
		}
	case 5:
		if rem >= 2 && len(leafPool) > 0 {
			callee := leafPool[r.intn(len(leafPool))]
			fmt.Fprintf(b, "    let c%d = %s(mut ps, gate, ((score & 255) + %d) & 63)\n", id, callee, k)
			fmt.Fprintf(b, "    score = wrapping_add(score, c%d & 255)\n", id)
			return 2
		}
	}
	// Case 6, or a chunk that does not fit into the lines that are left.
	fmt.Fprintf(b, "    score = wrapping_add(score, %d)\n", k)
	return 1
}

func emitLaneMain(b *bytes.Buffer, roots []string, target int) {
	b.WriteString("fn main() {\n")
	b.WriteString("    let gate = Gate{cx: 4.0, cy: 1.0, limit: 6.0}\n")
	b.WriteString("    arena storage(4096) {\n")
	b.WriteString("        var dots: soa []Dot = alloc_zeroed(mut storage, dot_count)\n")
	b.WriteString("        for i in 0..dots.len {\n")
	b.WriteString("            dots[i] = Dot{x: f32(i % 8) * 0.5, y: f32(i / 8) * 0.5, vx: 0.5, vy: 0.25}\n")
	b.WriteString("        }\n")
	b.WriteString("        var total: i64 = 0\n")
	rem := target - 12
	maxCalls := max(min(len(roots), rem), 0)
	for i := 0; i < maxCalls; i++ {
		fmt.Fprintf(b, "        total = wrapping_add(total, %s(mut dots, gate, %d))\n", roots[i], i+3)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "        total = wrapping_add(total, %d)\n", (i%17)+1)
	}
	b.WriteString("        print(total)\n")
	b.WriteString("        print(sum_col(dots.x))\n")
	b.WriteString("    }\n")
	b.WriteString("}\n")
}
