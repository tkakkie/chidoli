// Package gen generates deterministic chidoli programs for benchmarks.
package gen

import (
	"bytes"
	"fmt"
	"strings"
)

// Stats describes the size of a generated chidoli program.
// Lines counts lines that are neither blank nor comments.
// Tokens is an approximate count of non-newline tokens per section 12.6.
type Stats struct {
	Lines  int
	Bytes  int
	Tokens int
}

type rng struct{ state uint64 }

func newRNG(seed uint64) *rng {
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	return &rng{state: seed}
}

func (r *rng) intn(n int) int {
	x := r.state
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	r.state = x
	return int(x % uint64(n))
}

const preamble = `struct Vec2 {
    x: f32
    y: f32
}

struct Cell {
    pos: Vec2
    mass: i64
    tag: i32
}

struct Acc {
    sum: i64
    energy: f32
}

let stride: i64 = 4
let scale_f: f32 = 0.25
`

const preambleLines = 15

const appendixASource = `struct Particle {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

let count: i64 = 1000

fn main() {
    var particles: [count]Particle = zeroed()
    for i in 0..particles.len {
        particles[i].vx = f32(i) * 0.5
        particles[i].vy = 1.0
    }

    let dt: f32 = 0.016
    let start = clock_ns()
    for step in 0..100 {
        for i in 0..particles.len {
            particles[i].x += particles[i].vx * dt
            particles[i].y += particles[i].vy * dt
        }
    }
    let elapsed = clock_ns() - start

    print(particles[999].x)
    assert(elapsed >= 0)
}
`

// AppendixA returns the Appendix A particle sample kept from v0.0.1 in
// canonical layout (stack arrays only; no slices, lists, arenas, or strings).
func AppendixA() []byte { return []byte(appendixASource) }

// Program returns a valid chidoli program in canonical layout with exactly
// lines non-blank, non-comment lines.
func Program(lines int) []byte {
	if lines < 4 {
		lines = 4
	}
	r := newRNG(uint64(lines)*0x517cc1b727220a95 ^ 0x243f6a8885a308d3)
	var b bytes.Buffer
	if lines < preambleLines+20 {
		emitMain(&b, nil, lines)
		return b.Bytes()
	}

	b.WriteString(preamble)
	rem := lines - preambleLines
	if rem < 44 {
		b.WriteByte('\n')
		emitMain(&b, nil, rem)
		return b.Bytes()
	}

	var roots, leafPool []string
	fnIdx := 0
	for rem > 50 {
		if len(roots) >= 16 && rem-24 >= 20 {
			take := min(len(roots), 20)
			cLines := max(take+6, 20)
			if rem-cLines >= 20 {
				name := fmt.Sprintf("combine_%d", fnIdx)
				fnIdx++
				b.WriteByte('\n')
				emitCombiner(&b, name, roots[:take], cLines, r)
				roots = append(roots[take:], name)
				rem -= cLines
				continue
			}
		}
		avail := rem - 24
		if avail < 20 {
			break
		}
		target := 22 + r.intn(25)
		if avail <= 50 {
			target = avail
		} else if avail < 70 {
			target = avail / 2
		} else if avail-target < 20 {
			target = avail - 20
		}
		name := fmt.Sprintf("work_%d", fnIdx)
		fnIdx++
		b.WriteByte('\n')
		emitWorker(&b, name, target, leafPool, r)
		roots = append(roots, name)
		if len(leafPool) < 12 {
			leafPool = append(leafPool, name)
		}
		rem -= target
	}

	b.WriteByte('\n')
	emitMain(&b, roots, rem)
	return b.Bytes()
}

// LongFunction returns a valid chidoli program in canonical layout whose
// largest function has exactly lines non-blank, non-comment lines.
func LongFunction(lines int) []byte {
	if lines < 8 {
		lines = 8
	}
	r := newRNG(uint64(lines)*0x9e3779b97f4a7c15 ^ 0x13198a2e03707344)
	var b bytes.Buffer
	b.WriteString(preamble)
	b.WriteByte('\n')
	emitWorker(&b, "long_work", lines, nil, r)
	b.WriteString("\nfn main() {\n    let res = long_work(17)\n    print(res)\n}\n")
	return b.Bytes()
}

// LateError returns Program(lines) with a single type error in its last
// function (main), preserving the exact non-blank line count.
func LateError(lines int) []byte {
	s := string(Program(lines))
	idx := strings.LastIndex(s, "    print(")
	if idx < 1 || s[idx-1] != '\n' {
		return []byte(s)
	}
	prevStart := strings.LastIndexByte(s[:idx-1], '\n') + 1
	return []byte(s[:prevStart] + "    let bad_val: i32 = true" + s[idx-1:])
}

func emitMain(b *bytes.Buffer, roots []string, target int) {
	b.WriteString("fn main() {\n    var total: i64 = 1\n")
	rem := target - 4
	maxCalls := max(min(len(roots), rem-1), 0)
	for i := 0; i < maxCalls; i++ {
		fmt.Fprintf(b, "    total = wrapping_add(total, %s(%d))\n", roots[i], i+3)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "    total = wrapping_add(total, %d)\n", (i%17)+1)
	}
	b.WriteString("    print(total)\n}\n")
}

func emitCombiner(b *bytes.Buffer, name string, callees []string, target int, r *rng) {
	fmt.Fprintf(b, "fn %s(seed: i64) -> i64 {\n    var acc: i64 = seed & 1023\n", name)
	rem := target - 4
	for i, fn := range callees {
		if rem <= 0 {
			break
		}
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %s(((seed & 511) + %d) & 255))\n", fn, 1+r.intn(31)+i)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %d)\n", 1+r.intn(19))
	}
	b.WriteString("    return acc\n}\n")
}

func emitWorker(b *bytes.Buffer, name string, target int, leafPool []string, r *rng) {
	fmt.Fprintf(b, "fn %s(seed: i64) -> i64 {\n", name)
	b.WriteString("    var acc: i64 = seed & 511\n")
	b.WriteString("    var fsum: f32 = f32(acc) * scale_f\n")
	b.WriteString("    var arr: [stride]i64 = zeroed()\n")
	b.WriteString("    var cell = Cell{pos: Vec2{x: fsum, y: 1.0}, mass: acc + 1, tag: 1}\n")
	rem := target - 8
	for id := 1; rem > 0; id++ {
		rem -= emitChunk(b, rem, id, leafPool, r)
	}
	b.WriteString("    let out = Acc{sum: wrapping_add(acc, cell.mass), energy: fsum}\n")
	b.WriteString("    return wrapping_add(out.sum, i64(cell.tag))\n}\n")
}

func emitChunk(b *bytes.Buffer, rem, id int, leafPool []string, r *rng) int {
	k := 1 + r.intn(29)
	switch r.intn(8) {
	case 0:
		if rem >= 5 {
			fmt.Fprintf(b, "    for idx%d in 0..arr.len {\n", id)
			fmt.Fprintf(b, "        arr[idx%d] = wrapping_add(acc, idx%d * %d + %d)\n", id, id, 1+r.intn(7), k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, arr[idx%d] & 255)\n", id)
			fmt.Fprintf(b, "        fsum += f32(idx%d) * 0.125\n    }\n", id)
			return 5
		}
	case 1:
		if rem >= 7 {
			fmt.Fprintf(b, "    if (acc & %d) == 0 {\n", (1<<uint(1+r.intn(3)))-1)
			fmt.Fprintf(b, "        cell.pos.x += fsum * 0.0625\n")
			fmt.Fprintf(b, "        cell.mass = wrapping_add(cell.mass, %d)\n    } else {\n", k)
			fmt.Fprintf(b, "        cell.pos.y += 0.5\n")
			fmt.Fprintf(b, "        acc = wrapping_sub(acc, %d)\n    }\n", k)
			return 7
		}
	case 2:
		if rem >= 5 {
			fmt.Fprintf(b, "    var k%d: i64 = 0\n    for k%d < 3 {\n", id, id)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, k%d + %d)\n", id, k)
			fmt.Fprintf(b, "        k%d += 1\n    }\n", id)
			return 5
		}
	case 3:
		if rem >= 3 {
			fmt.Fprintf(b, "    let tmp%d: i64 = select((acc & 1) == 0, acc & 127, %d)\n", id, k)
			fmt.Fprintf(b, "    arr[%d] = wrapping_mul(tmp%d, %d)\n", r.intn(4), id, 1+r.intn(5))
			fmt.Fprintf(b, "    acc = wrapping_add(acc, arr[%d] & 511)\n", r.intn(4))
			return 3
		}
	case 4:
		if rem >= 2 && len(leafPool) > 0 {
			callee := leafPool[r.intn(len(leafPool))]
			fmt.Fprintf(b, "    let c%d = %s(((acc & 511) + %d) & 63)\n", id, callee, k)
			fmt.Fprintf(b, "    acc = wrapping_add(acc, c%d & 255)\n", id)
			return 2
		}
	case 5:
		if rem >= 2 {
			b.WriteString("    cell.pos = Vec2{x: cell.pos.x * 0.5 + 0.25, y: cell.pos.y * 0.5 + 0.125}\n")
			b.WriteString("    fsum = fsum * 0.5 + cell.pos.x\n")
			return 2
		}
	case 6:
		fmt.Fprintf(b, "    cell.tag = wrapping_add(cell.tag, %d)\n", 1+r.intn(13))
		return 1
	}
	fmt.Fprintf(b, "    acc = wrapping_add(acc, %d)\n", k)
	return 1
}

// Measure returns the non-blank/non-comment line count, byte size, and
// approximate non-newline token count of src.
func Measure(src []byte) Stats {
	st := Stats{Bytes: len(src)}
	for _, line := range bytes.Split(src, []byte{'\n'}) {
		if t := bytes.TrimSpace(line); len(t) > 0 && !bytes.HasPrefix(t, []byte("//")) {
			st.Lines++
		}
	}
	for i, n := 0, len(src); i < n; {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		st.Tokens++
		if isIdent(c, true) {
			for i++; i < n && isIdent(src[i], false); i++ {
			}
		} else if c >= '0' && c <= '9' {
			for i++; i < n && (isIdent(src[i], false) || (src[i] == '.' && !(i+1 < n && src[i+1] == '.'))); i++ {
			}
		} else if i+2 < n && (string(src[i:i+3]) == "<<=" || string(src[i:i+3]) == ">>=") {
			i += 3
		} else if i+1 < n && strings.Contains(" -> .. == != <= >= += -= *= /= %= &= |= ^= << >> ", " "+string(src[i:i+2])+" ") {
			i += 2
		} else {
			i++
		}
	}
	return st
}

func isIdent(c byte, start bool) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (!start && c >= '0' && c <= '9')
}
