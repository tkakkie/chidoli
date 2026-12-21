package main

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const checksExample = `fn main() {
    let a: [4]i32 = [1, 2, 3, 4]
    var sum: i32 = 0
    for i in 0..a.len {
        sum += a[i]
    }
    let k = clock_ns() % 4
    print(a[k] / 2)
    print(a[3])
}
`

func listedChecks(t *testing.T, source string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	opts := options{source: "a.chi", checks: true}
	if exit := checkSource(opts, []byte(source), &stdout, &stderr); exit != 0 || stderr.Len() != 0 {
		t.Fatalf("check --checks exited %d: %s", exit, &stderr)
	}
	return stdout.String()
}

func TestRemainingChecksExample(t *testing.T) {
	want := "a.chi:5:13: overflow check\na.chi:8:12: bounds check\n"
	if got := listedChecks(t, checksExample); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	cFile := filepath.Join(t.TempDir(), "example.c")
	buildProgram(t, checksExample, "--emit-c", cFile)
	emitted, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	compareChecksWithC(t, want, emitted)
}

func TestRemainingCheckOptions(t *testing.T) {
	for _, args := range [][]string{{"check", "--checks", "a.chi"}, {"check", "a.chi", "--checks"}} {
		if opts, err := parseOptions(args); err != nil || !opts.checks || opts.source != "a.chi" {
			t.Errorf("parseOptions(%q) = %+v, %v", args, opts, err)
		}
	}
	for _, args := range [][]string{
		{"build", "--checks", "a.chi"}, {"run", "--checks", "a.chi"}, {"fmt", "--checks", "a.chi"},
		{"check", "--checks", "a.chi", "--checks"},
	} {
		var stderr bytes.Buffer
		if exit := run(args, &stderr); exit != 2 || !strings.HasPrefix(stderr.String(), "usage error:") {
			t.Errorf("run(%q) = %d, %q", args, exit, &stderr)
		}
	}
}

// Mark expected stop anchors with | and the ordered notices on that line
// with a comment. This keeps each proved operation next to its boundary.
func checkAnchors(t *testing.T, annotated string) {
	t.Helper()
	var want, source strings.Builder
	for i, line := range strings.Split(annotated, "\n") {
		code, notices, _ := strings.Cut(line, " // ")
		parts := strings.Split(code, "|")
		column := 1
		wanted := strings.Split(notices, " / ")
		for j, part := range parts {
			if j != 0 {
				for _, notice := range strings.Split(wanted[j-1], ", ") {
					fmt.Fprintf(&want, "a.chi:%d:%d: %s\n", i+1, column, notice)
				}
			}
			source.WriteString(part)
			column += len(part)
		}
		source.WriteByte('\n')
	}
	got := listedChecks(t, source.String())
	if got != want.String() {
		t.Errorf("got:\n%s\nwant:\n%s", got, &want)
	}
	var emitted bytes.Buffer
	_, diagnostic, err := sourceToC(options{source: "a.chi"}, []byte(source.String()), func() (io.Writer, error) {
		return &emitted, nil
	})
	if diagnostic != nil || err != nil {
		t.Fatalf("translation returned %v, %v", diagnostic, err)
	}
	compareChecksWithC(t, got, emitted.Bytes())
}

func TestRemainingCheckRules(t *testing.T) {
	checkAnchors(t, `let global: i64 = 1 + 0
let minus_one: i64 = -1
let step: u32 = 7
let huge: u64 = 18446744073709551615
let base: [2]i64 = zeroed()
let clone = |copy(base) // copy of 16 bytes

fn never_called(x: i64, y: u8, amount: u32, z: f64) {
    let a: [1 + 1]i64 = zeroed()
    let b = |copy(a) // copy of 16 bytes
    print(b[((global))])
    print(b[(-0)])
    print(b|[(2)]) // bounds check
    print(b|[0 |+ 0]) // bounds check / overflow check
    print(b|[huge]) // bounds check
    print(b|[-1]) // bounds check
    print(b|[minus_one]) // bounds check
    print(x / (-2))
    print(x |/ (minus_one)) // overflow check
    print(x |% 0) // zero check
    print(x |/ x) // overflow check, zero check
    print(x |/ (1 |+ 1)) // overflow check, zero check / overflow check
    print(y |% y) // zero check
    print(y |/ y) // zero check
    print(y |<< step) // overflow check
    print(y |<< 8) // overflow check, shift check
    print(y >> 7)
    print(y |>> amount) // shift check
    print(wrapping_shl(y, step))
    print(|wrapping_shl(y, huge)) // shift check
    var v = x
    v /= global
    v |%= minus_one // overflow check
    v |/= 0 // zero check
    v %= 2
    v |<<= (step) // overflow check
    v >>= step
    v |>>= 64 // shift check
    print(i64(y))
    print(u64(y))
    print(f32(x))
    print(f32(z))
    print(|u8(x)) // conversion check
    print(|u16(z)) // conversion check
    print(|u64(x)) // conversion check
    print(|i8(y)) // conversion check
    print(|-(0)) // overflow check
    print(x |+ 0) // overflow check
    let unused = checked_div(x, x)
    print(saturating_add(x, 1))
}

fn main() {}
`)
}

// Rules 12.10 item 3 and 5.15 govern checks for global constant divisors.
func TestRemainingChecksGlobalConstantDivisors(t *testing.T) {
	t.Run("distinct", func(t *testing.T) {
		checkAnchors(t, `type Count = distinct i64

let divisor: Count = 2

fn divide(x: Count) {
    let quotient = x |/ divisor // overflow check, zero check
    let remainder = x |% divisor // overflow check, zero check
    var value = x
    value |%= divisor // overflow check, zero check
}

fn main() {}
`)
	})
	t.Run("plain", func(t *testing.T) {
		checkAnchors(t, `let divisor: i64 = 2

fn divide(x: i64) {
    let quotient = x / divisor
    let remainder = x % divisor
    var value = x
    value %= divisor
}

fn main() {}
`)
	})
}

// Rules 11.2 and 12.10 require a bounds check at the name handle_at.
func TestRemainingChecksHandleAt(t *testing.T) {
	for _, tc := range []struct{ name, function, body string }{
		{"literal", "main()", `        let h = |handle_at(p, 0) // bounds check`},
		{"variable", "main()", `        var i = 0
        let h = |handle_at(p, i) // bounds check`},
		{"unsigned", "main()", `        let i: u64 = 18446744073709551615
        let h = |handle_at(p, i) // bounds check`},
		{"uncalled", "never_called()", `        let h = |handle_at(p, 0) // bounds check`},
		{"inside brackets", "main()", `        print(p.rows|[row(|handle_at(p, 0))]) // bounds check / bounds check`},
		{"same line", "main()", `        print(row(|handle_at(p, 0)) == p.rows|[0]) // bounds check / bounds check`},
		{"defer", "main()", `        defer print(row(|handle_at(p, 0))) // bounds check`},
		{"rows loop", "main()", `        let first = insert(mut p, 1)
        for i in 0..p.rows.len {
            let h = |handle_at(p, i) // bounds check
        }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "fn " + tc.function + ` {
    arena a(256) {
        var p: Pool[i64] = alloc_pool(mut a, 4)
` + tc.body + `
    }
}

fn row(h: Handle[i64]) -> i64 {
    return 0
}
`
			if tc.function != "main()" {
				source += "\nfn main() {}\n"
			}
			checkAnchors(t, source)
		})
	}
}

func TestRangeCheckProofs(t *testing.T) {
	checkAnchors(t, `fn pair() -> [2]i64 {
    return zeroed()
}

fn views(xs: ref []i64, text: ref str, items: mut List[i64]) {
    let a: [2]i64 = zeroed()
    let small: [1]i64 = zeroed()
    let empty: [0]i64 = []
    for i in (0)..((pair()).len) {
        defer print(a[(i)])
        print(small|[i]) // bounds check
        print(empty|[i]) // bounds check
    }
    for i in (0)..(2) {
        for j in 0..3 {
            print(a[i])
            print(a|[j]) // bounds check
        }
    }
    for i in 0..(-1) {
        print(a[i])
        print(empty|[i]) // bounds check
    }
    for i in (-1)..2 {
        print(a|[i]) // bounds check
    }
    for i in 0..xs.len {
        print((xs)[i])
        print(text|[i]) // bounds check
    }
    for i in 0..(text).len {
        print(text[i])
    }
    for i in 0..items.len {
        defer print(items[i])
        if false {
            for j in 0..1 {
                print(j)
            }
        }
    }
    for i in 0..items.len {
        print(items|[i]) // bounds check
        clear(mut items)
    }
}

fn main() {}
`)
}

func TestRangeProofStops(t *testing.T) {
	for _, tc := range []struct{ name, body, output string }{
		{"nested counter", `    for i in 0..2 {
        for j in 0..1 {
            print(a[i])
        }
    }`, "0\n"},
		{"nested header", `    for i in 1..2 {
        for j in 0..a[i] {
            print(j)
        }
    }`, ""},
		{"sibling counter", `    for i in 0..1 {
        print(a[i])
    }
    for i in 1..2 {
        print(a[i])
    }`, "0\n"},
		{"sibling receiver", `    arena memory(128) {
        if true {
            var xs: List[i64] = alloc_list(mut memory, 1)
            append(mut xs, 2)
            for i in 0..xs.len {
                print(xs[i])
            }
        }
        var xs: List[i64] = alloc_list(mut memory, 2)
        append(mut xs, 2)
        append(mut xs, 3)
        for i in 0..xs.len {
            print(a[i])
        }
    }`, "2\n0\n"},
		{"deferred mutation", `    arena memory(128) {
        var xs: List[i64] = alloc_list(mut memory, 1)
        append(mut xs, 2)
        for i in 0..xs.len {
            defer print(xs[i])
            defer clear(mut xs)
        }
    }`, ""},
		{"nested header mutation", `    arena memory(128) {
        var xs: List[i64] = alloc_list(mut memory, 1)
        append(mut xs, 2)
        for i in 0..xs.len {
            for j in 0..empty_list(mut xs) {}
            print(xs[i])
        }
    }`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := `fn empty_list(xs: mut List[i64]) -> i64 {
    clear(mut xs)
    return 0
}

fn main() {
    let a: [1]i64 = zeroed()
` + tc.body + "\n}\n"
			runProgram(t, source, tc.output, "R0201")
			runProgram(t, source, tc.output, "R0201", "--sanitize")
		})
	}
}

func TestChecksReportScopeErrors(t *testing.T) {
	for _, tc := range []struct{ code, source string }{
		{"E3002", "let k: i64 = 0\nfn main() {\n    let a: [1]i64 = zeroed()\n    let k = 1\n    print(a[k])\n}\n"},
		{"E3002", "fn main() {\n    let a: [1]i64 = zeroed()\n    for i in 0..1 {\n        let i = 2\n        print(a[i])\n    }\n}\n"},
		{"E3002", "fn main() {\n    let a: [2]i64 = zeroed()\n    for i in 0..a.len {\n        let a: [1]i64 = zeroed()\n        print(a[i])\n    }\n}\n"},
		{"E3001", "fn main() {\n    let a: [1]i64 = zeroed()\n    for i in 0..a[i] {}\n}\n"},
	} {
		var plain, withChecks, stdout bytes.Buffer
		opts := options{source: "a.chi"}
		a := checkSource(opts, []byte(tc.source), &stdout, &plain)
		opts.checks = true
		b := checkSource(opts, []byte(tc.source), &stdout, &withChecks)
		if a != 1 || b != 1 || !strings.HasPrefix(plain.String(), "error["+tc.code+"]") ||
			plain.String() != withChecks.String() || stdout.Len() != 0 {
			t.Fatalf("plain check: %d %q, --checks: %d %q, stdout: %q", a, &plain, b, &withChecks, &stdout)
		}
	}
}

var listedStop = regexp.MustCompile(
	`chd_stop\("(R010[1-4]|R0201)", ([0-9]+), ([0-9]+),|` +
		`\bCHD_(INDEX|ADD|SUB|MUL)\([^;\n]+, ([0-9]+), ([0-9]+)\);|` +
		`\bchd_pool_[0-9]+_handle_at\([^;\n]+, ([0-9]+), ([0-9]+)\);`)

func compareChecksWithC(t *testing.T, report string, emitted []byte) {
	t.Helper()
	names := map[string]string{
		"R0101": "overflow check", "R0102": "zero check", "R0103": "shift check",
		"R0104": "conversion check", "R0201": "bounds check",
	}
	want := make(map[string]bool)
	for _, match := range listedStop.FindAllSubmatch(emitted, -1) {
		code, line, col := string(match[1]), match[2], match[3]
		switch {
		case len(match[7]) != 0:
			code, line, col = "R0201", match[7], match[8]
		case string(match[4]) == "INDEX":
			code, line, col = "R0201", match[5], match[6]
		case len(match[4]) != 0:
			code, line, col = "R0101", match[5], match[6]
		}
		want[fmt.Sprintf("a.chi:%s:%s: %s", line, col, names[code])] = true
	}
	got := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSuffix(report, "\n"), "\n") {
		if line == "" || strings.Contains(line, ": copy of ") {
			continue
		}
		if got[line] {
			t.Fatalf("duplicate check report %q", line)
		}
		got[line] = true
	}
	if !maps.Equal(got, want) {
		t.Fatalf("check report %v differs from C stops %v", got, want)
	}
}
