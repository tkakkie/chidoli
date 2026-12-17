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
`, "9\n0\n", "", "--link", "nx.c")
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
