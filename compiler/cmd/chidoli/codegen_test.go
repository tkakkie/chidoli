package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func buildProgram(t *testing.T, source string, flags ...string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path, exe := filepath.Join(dir, "source.chi"), filepath.Join(dir, "program")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	args := append([]string{"build", path, "-o", exe, "--virtual-clock"}, flags...)
	if code := recoverInternal(&stderr, func() int { return run(args, &stderr) }); code != 0 {
		t.Fatalf("build exited %d: %s\n%s", code, stderr.String(), source)
	}
	return exe, path
}

func runProgram(t *testing.T, source, stdout, stop string) {
	t.Helper()
	exe, path := buildProgram(t, source)
	cmd := exec.Command(exe)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if out.String() != stdout {
		t.Errorf("stdout = %q, want %q", out.String(), stdout)
	}
	if stop == "" {
		if err != nil || errOut.Len() != 0 {
			t.Fatalf("run returned %v: %s", err, errOut.String())
		}
		return
	}
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 101 || !strings.HasPrefix(errOut.String(), "stop["+stop+"] "+path+":") {
		t.Fatalf("run returned %v: %s, want stop %s", err, errOut.String(), stop)
	}
}

func TestIntegerCodegenLimits(t *testing.T) {
	for _, width := range []int{8, 16, 32, 64} {
		for _, signed := range []bool{true, false} {
			name := fmt.Sprintf("u%d", width)
			top := uint64(1)<<(width-1) - 1
			low := "-" + strconv.FormatUint(top+1, 10)
			if signed {
				name = fmt.Sprintf("i%d", width)
			} else {
				top = top<<1 | 1
				low = "0"
			}
			preamble := fmt.Sprintf("fn main() {\n    let lo: %s = %s\n    let hi: %s = %d\n", name, low, name, top)
			type arithmeticCase struct{ name, expression, stop string }
			tests := []arithmeticCase{
				{"add", "hi + 1", "R0101"},
				{"sub", "lo - 1", "R0101"},
				{"mul", "hi * 2", "R0101"},
				{"div_zero", "lo / 0", "R0102"},
				{"rem_zero", "hi % 0", "R0102"},
				{"left_overflow", "hi << 2", "R0101"},
				{"left_width", fmt.Sprintf("hi << %d", width), "R0103"},
				{"right_width", fmt.Sprintf("hi >> %d", width), "R0103"},
				{"wrap_width", fmt.Sprintf("wrapping_shl(hi, %d)", width), "R0103"},
			}
			if signed {
				tests = append(tests, arithmeticCase{"neg", "-lo", "R0101"},
					arithmeticCase{"div_neg_one", "lo / -1", "R0101"},
					arithmeticCase{"rem_neg_one", "lo % -1", "R0101"})
			}
			for _, tc := range tests {
				t.Run(name+"/"+tc.name, func(t *testing.T) {
					t.Parallel()
					runProgram(t, preamble+"    print("+tc.expression+")\n}\n", "", tc.stop)
				})
			}
			t.Run(name+"/valid", func(t *testing.T) {
				t.Parallel()
				checks := []string{
					"(lo + 0) == lo", "(hi - 0) == hi", "(hi * 1) == hi",
					"(hi / 1) == hi", "(hi % 1) == 0", "(lo << 0) == lo", "(hi >> 0) == hi",
					"(~lo) == hi", "(hi | lo) == (~0)", "(hi & lo) == 0",
					"(hi ^ lo) == (~0)", "wrapping_add(hi, 1) == lo",
					"wrapping_sub(lo, 1) == hi", "wrapping_shl(hi, 0) == hi",
				}
				if signed {
					checks = append(checks, fmt.Sprintf("(lo >> %d) == -1", width-1),
						fmt.Sprintf("((lo / hi) << %d) == lo", width-1),
						fmt.Sprintf("wrapping_shl(hi, %d) == lo", width-1),
						"wrapping_mul(lo, -1) == lo", "wrapping_neg(lo) == lo")
				} else {
					checks = append(checks, fmt.Sprintf("(hi >> %d) == 1", width-1),
						fmt.Sprintf("wrapping_shl(hi, %d) == %d", width-1, uint64(1)<<(width-1)),
						"wrapping_mul(hi, hi) == 1", "wrapping_neg(hi) == 1")
				}
				var source strings.Builder
				source.WriteString(preamble)
				for _, check := range checks {
					fmt.Fprintf(&source, "    assert(%s)\n", check)
				}
				runProgram(t, source.String()+"}\n", "", "")
			})
		}
	}
}

func TestConversionCodegenLimits(t *testing.T) {
	for _, width := range []int{8, 16, 32, 64} {
		for _, signed := range []bool{true, false} {
			name := fmt.Sprintf("u%d", width)
			lower, upper := 0.0, math.Ldexp(1, width)
			if signed {
				name = fmt.Sprintf("i%d", width)
				upper /= 2
				lower = -upper
			}
			for _, from := range []string{"f32", "f64"} {
				number := func(value float64) string {
					out := strconv.FormatFloat(value, 'f', -1, 64)
					if !strings.Contains(out, ".") {
						out += ".0"
					}
					return out
				}
				limit := math.Nextafter(upper, 0)
				lowFail := math.Min(lower-1, math.Nextafter(lower, math.Inf(-1)))
				if from == "f32" {
					limit = float64(math.Nextafter32(float32(upper), 0))
					lowFail = math.Min(lower-1, float64(math.Nextafter32(float32(lower), float32(math.Inf(-1)))))
				}
				for _, tc := range []struct{ label, values, check, stop string }{
					{"upper", fmt.Sprintf("let x: %s = %s", from, number(upper)), "print(" + name + "(x))", "R0104"},
					{"lower", fmt.Sprintf("let x: %s = %s", from, number(lowFail)), "print(" + name + "(x))", "R0104"},
					{"inside", fmt.Sprintf("let x: %s = %s\n    let y: %s = %s", from, number(limit), from, number(lower)),
						fmt.Sprintf("assert(%s(x) == %s)\n    assert(%s(y) == %.0f)", name, strconv.FormatUint(uint64(limit), 10), name, lower), ""},
				} {
					t.Run(name+"/"+from+"/"+tc.label, func(t *testing.T) {
						t.Parallel()
						runProgram(t, fmt.Sprintf("fn main() {\n    %s\n    %s\n}\n", tc.values, tc.check), "", tc.stop)
					})
				}
			}
		}
	}
}

func TestIntegerConversionCodegenLimits(t *testing.T) {
	for _, bits := range []int{8, 16, 32, 64} {
		signed, unsigned := fmt.Sprintf("i%d", bits), fmt.Sprintf("u%d", bits)
		maxSigned := uint64(1)<<(bits-1) - 1
		minSigned := "-" + strconv.FormatUint(maxSigned+1, 10)
		maxUnsigned := maxSigned<<1 | 1
		type conversionCase struct{ label, expression, stop string }
		cases := []conversionCase{
			{"signed_above_max", fmt.Sprintf("print(%s(u64(%d) + 1))", signed, maxSigned), "R0104"},
			{"signed_at_max", fmt.Sprintf("assert(%s(u64(%d)) == %d)", signed, maxSigned, maxSigned), ""},
			{"unsigned_below_zero", fmt.Sprintf("print(%s(-1))", unsigned), "R0104"},
		}
		if bits < 64 {
			cases = append(cases,
				conversionCase{"signed_at_min", fmt.Sprintf("assert(%s(%s) == %s)", signed, minSigned, minSigned), ""},
				conversionCase{"signed_below_min", fmt.Sprintf("print(%s(-%d))", signed, maxSigned+2), "R0104"},
				conversionCase{"unsigned_at_max", fmt.Sprintf("assert(%s(%d) == %d)", unsigned, maxUnsigned, maxUnsigned), ""},
				conversionCase{"unsigned_above_max", fmt.Sprintf("print(%s(%d))", unsigned, maxUnsigned+1), "R0104"})
		}
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%d/%s", bits, tc.label), func(t *testing.T) {
				t.Parallel()
				runProgram(t, "fn main() {\n    "+tc.expression+"\n}\n", "", tc.stop)
			})
		}
	}
}

func TestNestedCompositeConstants(t *testing.T) {
	t.Run("arrays in arrays", func(t *testing.T) {
		runProgram(t, `let a = [[1, 2], [3, 4]]

fn main() {
    print(a[0][1])
    print(a[1][0])
}
`, "2\n3\n", "")
	})
	t.Run("arrays in structs", func(t *testing.T) {
		runProgram(t, `struct Pair {
    first: [2]i64
    second: [2]i64
}

let pair = Pair{first: [1, 2], second: [3, 4]}

fn main() {
    print(pair.first[1])
    print(pair.second[0])
}
`, "2\n3\n", "")
	})
}

func TestStackBudgetBoundaryAndRelease(t *testing.T) {
	const source = `fn extra() {}
fn leaf() {
    var bytes: [16777216]u8
%s}
fn deep() {
    var bytes: [16777216]u8
    leaf()
}
fn middle() {
    var bytes: [16777216]u8
    deep()
}
fn main() {
    var bytes: [16776192]u8
    middle()
    middle()
}
`
	runProgram(t, fmt.Sprintf(source, ""), "", "")
	runProgram(t, fmt.Sprintf(source, "    extra()\n"), "", "R0401")
}

func TestStackCheckAfterArguments(t *testing.T) {
	runProgram(t, `fn trace(n: i64) -> i64 {
    print(n)
    return n
}
fn descend(depth: i64) {
    var bytes: [16777216]u8
    if depth > 0 {
        descend(trace(depth - 1))
    }
}
fn main() {
    descend(3)
}
`, "2\n1\n0\n", "R0401")
}

func TestRecursiveMain(t *testing.T) {
	runProgram(t, `fn main() {
    let time = clock_ns()
    print(time)
    if time == 0 {
        main()
    }
    print(clock_ns())
}
`, "0\n1000\n2000\n3000\n", "")
}

func TestPrintWithClosedPipe(t *testing.T) {
	exe, _ := buildProgram(t, "fn main() {\n    print(1)\n    assert(false)\n}\n")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = writer, &stderr
	err = cmd.Run()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 103 || stderr.Len() != 0 {
		t.Fatalf("run returned %v, stderr = %q, want silent exit 103", err, stderr.String())
	}
}

func TestEmitStandaloneC(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a?\"\\é.chi")
	exe, cFile := filepath.Join(dir, "program"), filepath.Join(dir, "program.c")
	source := `struct Grid {
    row: [2]i32
}
fn inspect(value: Grid, other: [2]i32) {
    print(value.row[1] + other[0])
}
fn main() {
    inspect(Grid{row: [1, 2]}, [3, 4])
}
`
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	args := []string{"build", "--emit-c", cFile, "--sanitize", "-o", exe, path}
	if code := recoverInternal(&stderr, func() int { return run(args, &stderr) }); code != 0 {
		t.Fatalf("build exited %d: %s", code, stderr.String())
	}
	emitted, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`a\077\"\\\303\251.chi"`, "const chd_params_inspect *chd_args", "_Static_assert(sizeof(chdu_Grid) == 8"} {
		if !strings.Contains(string(emitted), want) {
			t.Errorf("C missing %q", want)
		}
	}
	if count := strings.Count(string(emitted), "typedef struct { int32_t e[2]; }"); count != 1 {
		t.Errorf("generated %d definitions of [2]i32, want one", count)
	}
	rebuilt := filepath.Join(dir, "rebuilt")
	if err := compileC(cFile, rebuilt, false, &stderr); err != nil {
		t.Fatalf("standalone compile failed: %v\n%s", err, stderr.String())
	}
	for _, bin := range []string{exe, rebuilt} {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil || string(out) != "5\n" {
			t.Errorf("%s: %v, output %q", bin, err, out)
		}
	}
}
