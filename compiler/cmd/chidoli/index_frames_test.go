package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

const indexLink = `#include <stdint.h>
int8_t nx(void) { static unsigned i; return i++ % 2; }
`

// Rules 6.17, 6.18, 11.3 and 14.7. Model the array as flat storage with
// nonzero cells. Each level uses the previous result as its low bit.
func TestIndexFrames(t *testing.T) {
	for _, tc := range []struct {
		dims, levels int
		assign       bool
	}{{20, 15, false}, {8, 60, false}, {4, 250, false}, {20, 20, true}} {
		t.Run(fmt.Sprintf("%dx%d", tc.dims, tc.levels), func(t *testing.T) {
			linkDir(t)
			testFile(t, "nx.c", indexLink, 0600)
			d, l := tc.dims, tc.levels
			typ := strings.Repeat("[2]", d) + "i8"
			prefix := "a" + strings.Repeat("[nx()]", d-1) + "["
			place := strings.Repeat(prefix, l) + "nx()" + strings.Repeat("]", l)
			cell := func(i int) string {
				return "a[" + strings.Join(strings.Split(fmt.Sprintf("%0*b", d, i), ""), "][") + "]"
			}
			a := make([]int, 1<<d)
			even := (len(a) - 1) / 3 // 0101...
			odd := 2 * even          // 1010...
			a[even-1], a[odd+1] = 1, 1
			if d == 8 {
				a[odd+1] = 0
			} else if tc.assign {
				a[odd] = 1
			}
			var setup strings.Builder
			for i, v := range a {
				if v != 0 {
					fmt.Fprintf(&setup, "    %s = %d\n", cell(i), v)
				}
			}
			calls := 0
			next := func() int {
				calls++
				return (calls - 1) % 2
			}
			var address func(int) int
			address = func(depth int) int {
				row := 0
				for range d - 1 {
					row = row*2 + next()
				}
				if depth == 1 {
					return row*2 + next()
				}
				return row*2 + a[address(depth-1)]
			}
			pos := address(l)
			result, body, call := " -> i8", "return "+place, "print(go(mut a))"
			want := fmt.Sprintln(a[pos])
			if tc.assign {
				result, body, call = "", place+" = nx()", "go(mut a)"
				a[pos] = next()
				call += "\n    print(" + cell(even-1) + ")\n    print(" + cell(even) + ")"
				want = fmt.Sprintln(a[even-1]) + fmt.Sprintln(a[even])
			}
			source := fmt.Sprintf(`extern "nx" fn nx() -> i8

fn go(a: mut %s)%s {
    %s
}

fn main() {
    var a: %s = zeroed()
%s    %s
    print(nx())
}
`, typ, result, body, typ, setup.String(), call)
			flags := []string{"--link", "nx.c", "--emit-c", "out.c"}
			if d == 8 {
				flags = append(flags, "--sanitize")
			}
			runProgram(t, source, want+fmt.Sprintln(next()), "", flags...)

			// Check every intermediate store even where Clang needs no spills.
			raw, err := os.ReadFile("out.c")
			if err != nil {
				t.Fatal(err)
			}
			parts := strings.Split(string(raw), " = chdu_nx();")
			if len(parts) < l*(d-1)+2 {
				t.Fatal("missing index calls")
			}
			for i, part := range parts[1 : 1+l*(d-1)] {
				check := strings.LastIndex(part, "CHD_INDEX(")
				if check < 0 || strings.Index(part, " = &") < check {
					t.Fatalf("index %d: expected checked address before next call:\n%s", i, part)
				}
			}
		})
	}
}

// Rules 11.3 and 14.7. A deferred index after a call can cost another
// register spill at every level, even when the index is only one byte.
func TestMixedIndexFrames(t *testing.T) {
	linkDir(t)
	testFile(t, "nx.c", indexLink, 0600)
	for _, tc := range []struct {
		prefix, params, args string
		levels               int
	}{
		{"[nx()][m]", ", m: mut i8", ", mut m", 250},
		{"[nx()][v]", "", "", 250},
		{"[nx()][p.x]", ", p: Pair", ", p", 120},
		{"[nx()][p.x][p.y]", ", p: Pair", ", p", 245},
		{"[f(m)][nx()][p.x]", ", m: mut i8, p: Pair", ", mut m, p", 120},
		{"[nx()][m][m]", ", m: mut i8", ", mut m", 245},
		{"[m][p.x][p.y][nx()]", ", m: mut i8, p: Pair", ", mut m, p", 120},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			dims := strings.Count(tc.prefix, "[") + 1
			typ := strings.Repeat("[2]", dims) + "i8"
			init := strings.Repeat("filled(", dims) + "1" + strings.Repeat(")", dims)
			place := strings.Repeat("a"+tc.prefix+"[", tc.levels) + "nx()" + strings.Repeat("]", tc.levels)
			local := ""
			if strings.Contains(tc.prefix, "[v]") {
				local = "    let v = nx()\n"
			}
			source := fmt.Sprintf(`extern "nx" fn nx() -> i8

struct Pair {
    x: i8
    y: i8
}

fn f(x: i8) -> i8 {
    return x + nx()
}

fn go(a: ref %s%s) -> i8 {
%s    return %s
}

fn main() {
    var m: i8 = 0
    let p = Pair{x: 0, y: 1}
    let a: %s = %s
    print(go(a%s))
}
`, typ, tc.params, local, place, typ, init, tc.args)
			runProgram(t, source, "1\n", "", "--link", "nx.c")
		})
	}
}

// Rules 6.18, 6.20, 6.21 and 14.14. Keep the same element through
// field selection, a compound assignment and a mutable borrow.
func TestIndexBorrow(t *testing.T) {
	linkDir(t)
	testFile(t, "nx.c", indexLink, 0600)
	runProgram(t, `extern "nx" fn nx() -> i8

struct Row {
    cells: [2]i8
}

let table: [2][2]i8 = [[1, 2], [3, 4]]

fn add(x: mut i8, y: ref i8) {
    x += y
}

fn update(rows: mut []Row) {
    rows[nx()].cells[nx()] += 7
    add(mut rows[nx()].cells[nx()], table[nx()][nx()])
}

fn main() {
    arena mem(64) {
        var rows: List[Row] = alloc_list(mut mem, 2)
        append(mut rows, zeroed())
        update(mut rows)
        print(rows[nx()].cells[nx()])
        print(rows[0].cells[0])
    }
}
`, "9\n0\n", "", "--link", "nx.c", "--emit-c", "out.c")
	// The assignment and mut borrow need writable pointers. The ref
	// borrow and ordinary read must retain const through the cast.
	raw, err := os.ReadFile("out.c")
	if err != nil {
		t.Fatal(err)
	}
	code := string(raw)
	// The compound assignment uses its designator for both load and store.
	for _, tc := range []struct {
		mode, decl    string
		arrays, casts int
	}{{"mut", "void *volatile chd_mut[1];", 1, 3}, {"ref", "const void *volatile chd_ref[1];", 2, 2}} {
		count := strings.Count(code, tc.decl)
		if tc.mode == "mut" {
			count -= strings.Count(code, "const "+tc.decl)
		}
		if count != tc.arrays {
			t.Errorf("found %d declarations of %s, want %d", count, tc.decl, tc.arrays)
		}
		mode := tc.mode
		parts := strings.Split(code, " *)chd_"+mode+"[0])")
		if len(parts) != tc.casts+1 {
			t.Fatalf("expected %d %s casts", tc.casts, mode)
		}
		for _, before := range parts[:tc.casts] {
			cast := before[strings.LastIndex(before, "(")+1:]
			if strings.HasPrefix(cast, "const ") != (mode == "ref") {
				t.Errorf("inconsistent %s cast to %s", mode, cast)
			}
		}
	}
}

// Rule 14.7. The virtual clock starts at zero. Its call alone must
// cause the first checked address to be saved.
func TestClockIndexAddress(t *testing.T) {
	linkDir(t)
	runProgram(t, `fn main() {
    let a: [2][2]i8 = [[1, 2], [3, 4]]
    print(a[clock_ns()][1])
}
`, "2\n", "", "--emit-c", "out.c")
	raw, err := os.ReadFile("out.c")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(raw), " = chd_clock_ns();")
	if !ok || !strings.Contains(after, " = &chdu_a.e[") {
		t.Fatal("missing saved address after clock_ns")
	}
}

// Rules 6.18 and 11.2. Stop at the second bracket before either later call.
func TestIndexStopOrder(t *testing.T) {
	exe, path := buildProgram(t, `fn pick(x: i8) -> i8 {
    print(x)
    return x
}

fn main() {
    var a: [2][2][2]i8 = zeroed()
    a[pick(1)][pick(2)][pick(0)] = pick(3)
}
`)
	out, err := exec.Command(exe).CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	want := "1\n2\nstop[R0201] " + path + ":8:15: index out of bounds\n"
	if !ok || exit.ExitCode() != 101 || string(out) != want {
		t.Fatalf("got %q (%v), want %q and exit 101", out, err, want)
	}
}

// Rules 11.3 and 14.7. A one-byte parameter struct between pointer
// locals can otherwise pad every saved address to sixteen bytes.
func TestSharedIndexFrames(t *testing.T) {
	for _, tc := range []struct {
		lines, depth int
	}{{600, 2}, {100, 5}, {1, 250}, {400, 1}} {
		t.Run(fmt.Sprintf("%dx%d", tc.lines, tc.depth), func(t *testing.T) {
			place := strings.Repeat("a[pick(m)][", tc.depth) + "m" + strings.Repeat("]", tc.depth)
			dst, cell := "[2]i8", "d[0]"
			// Each lookup in row one flips the low bit, starting at one.
			want := fmt.Sprintln(1 - tc.depth%2)
			var body string
			if tc.lines == 1 {
				dst, cell = "[2][2]i8", "d[1][0]"
				body = "    d" + place[1:] + " = " + place + "\n"
			} else {
				body = "    var x: i8 = 0\n"
				if tc.depth == 1 {
					body += "    x = " + strings.Repeat(place+" + ", tc.lines-1) + place + "\n"
				} else {
					body += strings.Repeat("    x = "+place+"\n", tc.lines)
				}
				body += "    d[0] = x\n"
			}
			linkDir(t)
			runProgram(t, fmt.Sprintf(`fn pick(m: i8) -> i8 {
    return m
}

fn go(a: ref [2][2]i8, d: mut %s, m: mut i8) {
%s}

fn main() {
    var d: %s = zeroed()
    let a: [2][2]i8 = [[0, 1], [1, 0]]
    var m: i8 = 1
    go(a, mut d, mut m)
    print(%s)
}
`, dst, body, dst, cell), want, "", "--emit-c", "out.c")
			checkReadSlots(t, tc.depth)
		})
	}
}

// Rules 6.17, 6.18, 6.21 and 14.14. Both sides use writable slots,
// and the nested index needs two simultaneous read-only slots.
func TestIndexSlotLifetime(t *testing.T) {
	a := [2][2]int{{1, 3}, {5, 7}}
	b := [2][2]int{{10, 20}, {30, 40}}
	b[1][0] = a[0][1]
	b[0][1] += a[1][0]
	want := fmt.Sprintln(a[1][a[0][0]]) + fmt.Sprintln(a[0][1]*10+a[1][1])
	for _, row := range b {
		for _, cell := range row {
			want += fmt.Sprintln(cell)
		}
	}
	runProgram(t, `fn pick(m: i8) -> i8 {
    return m
}

fn read(x: mut i8) -> i8 {
    return x
}

fn pair(x: ref i8, y: ref i8) -> i8 {
    return x * 10 + y
}

fn main() {
    var a: [2][2]i8 = [[1, 3], [5, 7]]
    var b: [2][2]i8 = [[10, 20], [30, 40]]
    b[pick(1)][0] = read(mut a[pick(0)][1])
    b[pick(0)][1] += read(mut a[pick(1)][0])
    print(a[pick(1)][a[pick(0)][0]])
    print(pair(a[pick(0)][1], a[pick(1)][1]))
    print(b[0][0])
    print(b[0][1])
    print(b[1][0])
    print(b[1][1])
}
`, want, "", "--sanitize")
}

// Rules 6.17 and 14.6. A checked non-call index must still contribute
// its bit to the flat offset before the next call.
func TestIndexAfterCall(t *testing.T) {
	runProgram(t, `fn pick(m: i8) -> i8 {
    return m
}

fn go(a: ref [2][2][2][2]i8, m: mut i8, v: i8) {
    print(a[pick(1)][m][v][pick(0)])
}

fn main() {
    let a: [2][2][2][2]i8 = [
        [[[0, 1], [2, 3]], [[4, 5], [6, 7]]],
        [[[8, 9], [10, 11]], [[12, 13], [14, 15]]],
    ]
    var m: i8 = 1
    go(a, mut m, 1)
}
`, "14\n", "")
}

// Rules 6.17 and 14.7. Branches, loop headers and deferred calls all
// consume their loads before the next place. Only one slot is needed.
func TestIndexSlotControlFlow(t *testing.T) {
	linkDir(t)
	runProgram(t, `fn pick(m: i8) -> i8 {
    return m
}

fn go(a: ref [2][2]i8) -> Option[i8] {
    defer print(a[pick(1)][0])
    var x: i8 = 0
    for x < a[pick(0)][1] {
        if a[pick(0)][0] == 0 and (x == 1 or a[pick(1)][1] == 3) {
            x += a[pick(0)][1]
        } else {
            return None
        }
    }
    match Some(a[pick(1)][1]) {
        Some(y) {
            let z = Some(a[pick(1)][0])?
            return Some(select(y > z, a[pick(0)][x], a[pick(1)][x]))
        }
        None {
            return None
        }
    }
}

fn main() {
    let a: [2][2]i8 = [[0, 1], [2, 3]]
    match go(a) {
        Some(x) {
            print(x)
        }
        None {}
    }
}
`, "2\n1\n", "", "--emit-c", "out.c")
	checkReadSlots(t, 1)
}

func checkReadSlots(t *testing.T, depth int) {
	t.Helper()
	raw, err := os.ReadFile("out.c")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), fmt.Sprintf("const void *volatile chd_ref[%d];", depth)) {
		t.Fatalf("expected %d shared read slots", depth)
	}
}

// Rule 11.8. Repeated calls must fit even in the unoptimized retry.
func TestRepeatedIndexCallFrames(t *testing.T) {
	for _, tc := range []struct {
		name, array, stmt string
		count             int
	}{
		// Calls in indexed places and on the right of checked destinations.
		{"copy", "[2]D", "w[ix(k)].t[ix(j)] = w[ix(j)].t[ix(k)]", 400},
		{"column-write", "soa [2]D", "w[ix(k)].t[ix(j)] = value()", 200},
		{"mixed-write", "[2]D", "w[ix(k)].t[j] = value()", 400},
		{"single-write", "[2]D", "w[first()].b = first()", 200},
		{"compound", "[2]D", "w[ix(k)].t[ix(j)].a += w[ix(j)].t[ix(k)].a", 200},
		{"three-indices", "[2][2]D", "w[ix(k)].t[ix(j)][ix(k)] = w[ix(j)].t[ix(k)][ix(j)]", 200},
		// Plain calls in statements, scalar expressions and loop headers.
		{"nop", "[2]D", "nop()", 1600},
		{"nop-near-threshold", "[2]D", "nop()", 150},
		{"scalar", "[2]D", `x = first()
    x += ix(k)
    x = ix(ix(k))
    if yes() {
        let a = first()
        x = a
    }`, 200},
		{"loop", "[2]D", `for i in ix(k)..first() {
        xs[k] = first()
    }`, 200},
		// Calls with an indexed argument, including a later call argument.
		{"indexed-argument", "[2]D", "sink(xs[first()])", 400},
		{"two-arguments", "[2]D", "x = two(xs[first()], first())", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := fmt.Sprintf(`struct D {
    a: u8
}

struct W {
    f: f32
    t: %s
    b: u8
}

fn ix(x: u8) -> u8 {
    return x
}

fn value() -> D {
    return D{a: 1}
}

fn first() -> u8 {
    return 0
}

fn nop() {}

fn yes() -> bool {
    return true
}

fn sink(x: u8) {}

fn two(x: u8, y: u8) -> u8 {
    return x + y
}

fn work(w: mut []W, k: u8, j: u8, xs: mut []u8) {
    var x: u8 = 0
%s}

fn main() {}
`, tc.array, strings.Repeat("    "+tc.stmt+"\n", tc.count))
			code, frames := translateStackSource(t, source)
			if runtime.GOOS != "darwin" {
				checkWorkStackFrame(t, code, frames, true, compilerName(), cCompilerFlags(false, unknownCompiler, runtime.GOARCH))
				return
			}
			for _, target := range []struct{ arch, triple string }{
				{"arm64", "arm64-apple-macos14"}, {"amd64", "x86_64-apple-macos14"},
			} {
				t.Run(target.arch, func(t *testing.T) {
					flags := cCompilerFlags(false, clangCompiler, target.arch)
					flags = append(flags, "-target", target.triple)
					checkWorkStackFrame(t, code, frames, true, "clang", flags)
				})
			}
		})
	}
}
