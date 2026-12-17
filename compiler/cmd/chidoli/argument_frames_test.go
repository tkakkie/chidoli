package main

import (
	"fmt"
	"os"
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
