package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Rules 14.6, 14.7 and 19.2. Check the store order even on targets where
// the C compiler can keep the frame small without it.
func runArgumentFrame(t *testing.T, source, want, stop string) {
	t.Helper()
	runProgram(t, source, want, stop, "--link", "args.c", "--emit-c", "args.c.out")
	raw, err := os.ReadFile("args.c.out")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(string(raw), " = chdu_next();", 3)
	if len(parts) != 3 || !strings.Contains(parts[0], "chd_params_take chdt_") ||
		!strings.Contains(parts[1], ".chdu_p0 = ") {
		t.Fatal("first argument was not stored before evaluating the second")
	}
}

func TestArgumentFrames(t *testing.T) {
	for _, tc := range []struct{ typ, ctype, expr, want string }{
		{"i8", "int8_t", "i++ % 100", "0\n95\n"},
		{"bool", "bool", "i++ % 2", "false\ntrue\n"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			linkDir(t)
			testFile(t, "args.c", fmt.Sprintf(`#include <stdint.h>
#include <stdbool.h>
%s next(void) { static unsigned i; return %s; }
`, tc.ctype, tc.expr), 0600)
			var source strings.Builder
			fmt.Fprintf(&source, "extern \"next\" fn next() -> %s\n\nfn take(\n", tc.typ)
			for i := range 4096 {
				fmt.Fprintf(&source, "    p%d: %s,\n", i, tc.typ)
			}
			source.WriteString(") {\n    print(p0)\n    print(p4095)\n}\n\nfn main() {\n    take(\n")
			source.WriteString(strings.Repeat("        next(),\n", 4096))
			source.WriteString("    )\n}\n")
			runArgumentFrame(t, source.String(), tc.want, "")
		})
	}
}

func TestExternalArgumentFrames(t *testing.T) {
	// Rule 12.6 allows 256 open brackets including the body brace and next().
	for _, depth := range []int{8, 254} {
		t.Run(strconv.Itoa(depth), func(t *testing.T) {
			linkDir(t)
			var source, c strings.Builder
			source.WriteString("extern \"next\" fn next() -> i8\n\nextern \"take\" fn take(\n")
			c.WriteString("#include <stdint.h>\nint8_t next(void) { return 1; }\nint8_t take(")
			for i := range 127 {
				fmt.Fprintf(&source, "    p%d: i8,\n", i)
				if i != 0 {
					c.WriteString(", ")
				}
				fmt.Fprintf(&c, "int8_t p%d", i)
			}
			c.WriteString(") { return p0 == 1 && p125 == 1 ? p126 : 0; }\n")
			testFile(t, "args.c", c.String(), 0600)
			source.WriteString(") -> i8\n\nfn main() {\n    let result = ")
			source.WriteString(strings.Repeat("take("+strings.Repeat("next(), ", 126), depth))
			source.WriteString("next()" + strings.Repeat(")", depth) + "\n    print(result)\n}\n")
			runArgumentFrame(t, source.String(), "1\n", "")
		})
	}
}

func TestArgumentExit(t *testing.T) {
	// Rules 6.17 and 14.6. Only the first two calls to next may run.
	for _, tc := range []struct{ name, middle, want, stop string }{
		{"propagate", "missing()?", "1\n2\n3\n", ""},
		{"stop", "fail()", "1\n2\n", "R0301"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			linkDir(t)
			testFile(t, "args.c", "#include <stdint.h>\nint8_t step(void) { static int8_t i; return ++i; }\n", 0600)
			runArgumentFrame(t, fmt.Sprintf(`extern "step" fn step() -> i8

fn next() -> i8 {
    let x = step()
    print(x)
    return x
}

fn missing() -> Option[i8] {
    return None
}

fn fail() -> i8 {
    assert(false)
    return 0
}

fn take(p0: i8, p1: i8, p2: i8, p3: i8) {
    print(99)
}

fn attempt() -> Option[i8] {
    take(next(), next(), %s, next())
    return Some(next())
}

fn main() {
    match attempt() {
        None {
            print(step())
        }
        Some(x) {
            print(x)
        }
    }
}
`, tc.middle), tc.want, tc.stop)
		})
	}
}

const dedicatedCallCount = 64

func TestParameterSlotLifetimes(t *testing.T) {
	// Rules 6.19, 14.6, 14.7 and 14.15.
	const prelude = "fn warm() {}\n\n"
	// Consume the dedicated calls in the function under test.
	warmup := strings.Repeat("    warm()\n", dedicatedCallCount)
	for _, tc := range []struct{ name, source, want string }{
		{"nested", `fn f(x: i64, y: i64) -> i64 {
    return x * 10 + y
}

fn main() {
%s    print(f(f(1, 2), f(3, 4)))
}
`, "154\n"},
		{"call in a borrowed index", `fn f(x: i64, y: ref i64) -> i64 {
    return x + y
}

fn main() {
%s    let zero = 0
    let values = [7, 8]
    print(f(10, values[f(0, zero)]))
}
`, "17\n"},
		{"defer", `fn f(x: i64, y: i64) -> i64 {
    return x * 10 + y
}

fn show(x: i64) {
    print(x)
}

fn main() {
%s    var x: i64 = 1
    defer show(f(x, f(2, 3)))
    defer show(f(4, 5))
    show(f(6, 7))
    x = 8
}
`, "67\n45\n103\n"},
		{"loop", `fn f(x: i64, y: i64) -> i64 {
    return x + y
}

fn main() {
%s    for i in f(0, 0)..f(1, f(2, 0)) {
        print(f(i, f(2, i)))
    }
}
`, "2\n4\n6\n"},
		{"propagation", `fn f(x: i64, y: i64) -> Option[i64] {
    if y < 0 {
        return None
    }
    return Some(x * 10 + y)
}

fn show(x: Option[i64]) {
    match x {
        None {
            print("none")
        }
        Some(value) {
            print(value)
        }
    }
}

fn attempt(y: i64) -> Option[i64] {
%s    defer show(f(4, 5))
    return f(1, f(2, y)?)
}

fn main() {
    show(attempt(3))
    show(attempt(-1))
}
`, "45\n33\n45\nnone\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProgram(t, prelude+fmt.Sprintf(tc.source, warmup), tc.want, "")
		})
	}
}

func TestStreamedParameterSlots(t *testing.T) {
	const prelude = `fn warm() {}

fn f(x: i64, y: i64) -> i64 {
    return x * 10 + y
}

`
	cases := []struct {
		name       string
		statements int
	}{{"first", 4000}, {"second", 100}}
	var source strings.Builder
	source.WriteString(prelude)
	for _, tc := range cases {
		fmt.Fprintf(&source, "fn %s() -> i64 {\n    var sum = 0\n", tc.name)
		source.WriteString(strings.Repeat("    warm()\n", dedicatedCallCount-1))
		source.WriteString(strings.Repeat("    sum += f(f(1, 2), f(3, 4))\n", tc.statements))
		source.WriteString("    return sum\n}\n\n")
	}
	source.WriteString("fn main() {\n    print(first())\n    print(second())\n}\n")
	path := filepath.Join(t.TempDir(), "streamed.c")
	runProgram(t, source.String(), "616000\n15400\n", "", "--emit-c", path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	declaration := regexp.MustCompile(`\bchd_params_f (chdt_[0-9a-z]+);`)
	call := regexp.MustCompile(`chdu_f\(&(chdt_[0-9a-z]+)\)`)
	code := string(raw)
	for _, tc := range cases {
		_, rest, found := strings.Cut(code, " chdu_"+tc.name+"(void) {\n")
		const end = "__builtin_unreachable(); }\n"
		body, _, ended := strings.Cut(rest, end)
		if !found || !ended {
			t.Fatalf("missing body of %s", tc.name)
		}
		bodyBytes := len(body) + len(end)
		if got, want := bodyBytes > 1<<20, tc.name == "first"; got != want {
			t.Fatalf("%s: body has %d bytes, want streamed = %t", tc.name, bodyBytes, want)
		}
		declared, used := make(map[string]bool), make(map[string]bool)
		for _, match := range declaration.FindAllStringSubmatch(body, -1) {
			declared[match[1]] = true
		}
		calls := call.FindAllStringSubmatch(body, -1)
		for _, match := range calls {
			used[match[1]] = true
		}
		if len(declared) != 3 || len(calls) != tc.statements*3 || !maps.Equal(declared, used) {
			t.Fatalf("%s: got %d declarations and %d calls, declared %v, used %v", tc.name, len(declared), len(calls), declared, used)
		}
		// Call 64 is the outer call, emitted after calls 65 and 66.
		// Its dedicated struct lets both inner calls use the same shared slot.
		firstInner, secondInner, outer := calls[0][1], calls[1][1], calls[2][1]
		if firstInner != secondInner || strings.Count(body, "&"+outer+")") != 1 {
			t.Errorf("%s: wrong slots across the cutoff: %s, %s, %s", tc.name, firstInner, secondInner, outer)
		}
	}
}

// TestRepeatedCallsReturnBudget checks that calls after the dedicated ones give
// their cost back (11.3): each budget is the deepest recursion that still fits,
// so one call that keeps its cost stops the program.
func TestRepeatedCallsReturnBudget(t *testing.T) {
	const program = `fn nop() {}

fn down(n: i64) {
    if n > 0 {
        down(n - 1)
    }
}

fn main() {
%s    down(%d)
    down(%[2]d)
    print(1)
}
`
	calls := strings.Repeat("    nop()\n", dedicatedCallCount+1)
	runProgram(t, fmt.Sprintf(program, calls, 220027), "1\n", "")
	runProgram(t, fmt.Sprintf(program, calls, 220028), "", "R0401")
}
