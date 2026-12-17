package main

import (
	"fmt"
	"os"
	"os/exec"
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
				check := strings.LastIndex(part, "R0201")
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
	var types []string
	for _, line := range strings.Split(code, "\n") {
		base, name, ok := strings.Cut(line, " *volatile ")
		if !ok {
			continue
		}
		types = append(types, base)
		before, _, found := strings.Cut(code, " *)"+strings.TrimSuffix(name, ";")+")")
		cast := before[strings.LastIndex(before, "(")+1:]
		if !found || strings.HasPrefix(cast, "const ") != (base == "const void") {
			t.Errorf("inconsistent cast for %s", line)
		}
	}
	if got := strings.Join(types, ", "); got != "void, void, const void, const void" {
		t.Fatalf("pointer types for assignment, mut, ref and read: %s", got)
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
