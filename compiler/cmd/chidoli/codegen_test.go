package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func runProgram(t *testing.T, source, stdout, stop string, flags ...string) {
	t.Helper()
	exe, path := buildProgram(t, source, flags...)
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
					"lo < hi", "hi > 0",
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

// Rules 14.4–14.6. Keep GCC from folding narrowed wrapping operations.
func TestWrappingConstantOperands(t *testing.T) {
	const operations = `    print(wrapping_mul(%[2]s, hi_%[1]s))
    print(wrapping_mul(hi_%[1]s, %[3]s))
    print(wrapping_add(hi_%[1]s, 1))
    print(wrapping_add(hi_%[1]s, hi_%[1]s))
    print(wrapping_sub(lo_%[1]s, hi_%[1]s))
    print(wrapping_neg(lo_%[1]s))
`
	var globals, body, want strings.Builder
	limits := []struct {
		typ, lo, hi, doubledHi string
	}{
		{"i8", "-128", "127", "-2"},
		{"i16", "-32768", "32767", "-2"},
		{"i32", "-2147483648", "2147483647", "-2"},
		{"i64", "-9223372036854775808", "9223372036854775807", "-2"},
		{"u8", "0", "255", "254"},
		{"u16", "0", "65535", "65534"},
		{"u32", "0", "4294967295", "4294967294"},
		{"u64", "0", "18446744073709551615", "18446744073709551614"},
	}
	for _, tc := range limits {
		fmt.Fprintf(&globals, "let lo_%s: %s = %s\nlet hi_%s: %s = %s\n", tc.typ, tc.typ, tc.lo, tc.typ, tc.typ, tc.hi)
		fmt.Fprintf(&body, operations, tc.typ, tc.lo, tc.hi)
		fmt.Fprintf(&want, "%s\n1\n%s\n%s\n1\n%s\n", tc.lo, tc.lo, tc.doubledHi, tc.lo)
	}
	input := globals.String() + "\nfn main() {\n" + body.String() + "}\n"
	for _, mode := range []struct {
		name  string
		flags []string
	}{
		{"default", nil},
		{"sanitize", []string{"--sanitize"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			dir := t.TempDir()
			path, cFile, exe := filepath.Join(dir, "source.chi"), filepath.Join(dir, "source.c"), filepath.Join(dir, "program")
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			args := append([]string{"build", path, "-o", exe, "--emit-c", cFile}, mode.flags...)
			if code := run(args, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("build returned %d, stderr = %q", code, stderr.String())
			}
			emitted, err := os.ReadFile(cFile)
			if err != nil {
				t.Fatal(err)
			}
			const temp = `\(uint64_t\)chdt_[0-9a-z]+\b`
			for _, check := range []struct {
				pattern string
				perType int
			}{
				{temp + ` \* \(uint64_t\)`, 2},
				{temp + ` \+ \(uint64_t\)`, 2},
				{temp + ` - \(uint64_t\)`, 1},
				{`UINT64_C\(0\) - ` + temp, 1},
			} {
				pattern := regexp.MustCompile(check.pattern)
				if count := len(pattern.FindAll(emitted, -1)); count != len(limits)*check.perType {
					t.Errorf("C matched %q %d times, want %d", check.pattern, count, len(limits)*check.perType)
				}
			}
			cmd := exec.Command(exe)
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || string(out) != want.String() || stderr.Len() != 0 {
				t.Errorf("run returned %v, stdout = %q, stderr = %q, want stdout %q and empty stderr", err, out, stderr.String(), want.String())
			}
		})
	}
}

// Rules 6.17 and 6.18. The outer index check precedes the RHS call, and
// the loop counter is stable across calls that change other state.
func TestScalarOperandOrder(t *testing.T) {
	const source = `fn advance(state: mut i64) -> i64 {
    state += 1
    print(state)
    return state
}

fn main() {
    var state: i64 = 10
    var index: i64 = 0
    var values: [3]i64 = [5, 6, 7]
    for i in 0..3 {
        values[index] += i + advance(mut state)
        print(values[index])
        index += 1
    }
}
`
	runProgram(t, source, "11\n16\n12\n19\n13\n22\n", "", "--sanitize")

	// Passing the index itself as mut while reading it in the assignment
	// target is an exclusivity error, as is the analogous binary expression.
	const assignment = "values[index] += i + advance(mut state)"
	for _, stmt := range []string{
		"values[index] += i + advance(mut index)",
		"print(index + advance(mut index))",
	} {
		var stdout, stderr bytes.Buffer
		input := strings.Replace(source, assignment, stmt, 1)
		exit := checkSource(options{source: "a.chi"}, []byte(input), &stdout, &stderr)
		if exit != 1 || !strings.HasPrefix(stderr.String(), "error[E5009]") {
			t.Errorf("%s: check exited %d: %s", stmt, exit, &stderr)
		}
	}
}

// Rules 12.10, 14.4 and 14.5. A valid literal index into an array has no
// check. Narrow index expressions and names still need bounds checks.
func TestNarrowIndexStops(t *testing.T) {
	for _, tc := range []struct{ name, index, literal string }{
		{"i8", "-128", "1"},
		{"u8", "255", "0"},
		{"i16", "-32768", "1"},
		{"u32", "4294967295", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := fmt.Sprintf(`fn read(index: %s) {
    let values: [2]i64 = [4, 5]
    print(values[%s])
    print(values[index - index + 1])
    print(values[index])
}

fn main() {
    read(%s)
}
`, tc.name, tc.literal, tc.index)
			exe, path := buildProgram(t, source, "--sanitize")
			out, err := exec.Command(exe).CombinedOutput()
			first := "4"
			if tc.literal == "1" {
				first = "5"
			}
			want := first + "\n5\nstop[R0201] " + path + ":5:17: index out of bounds\n"
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 101 || string(out) != want {
				t.Fatalf("got %q (%v), want %q and exit 101", out, err, want)
			}
			const checks = "a.chi:4:17: bounds check\na.chi:4:24: overflow check\n" +
				"a.chi:4:32: overflow check\na.chi:5:17: bounds check\n"
			if got := listedChecks(t, source); got != checks {
				t.Fatalf("remaining checks = %q", got)
			}
		})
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

// 6.14, 30.2. An array element has the full range of its type, so the
// conversion guard runs even when the stored value fits exactly.
func TestIntegerConversionCodegenLimits(t *testing.T) {
	for _, bits := range []int{8, 16, 32, 64} {
		signed, unsigned := fmt.Sprintf("i%d", bits), fmt.Sprintf("u%d", bits)
		maxSigned := uint64(1)<<(bits-1) - 1
		minSigned := "-" + strconv.FormatUint(maxSigned+1, 10)
		maxUnsigned := maxSigned<<1 | 1
		type conversionCase struct{ label, from, to, value, stop string }
		cases := []conversionCase{
			{"signed_above_max", "u64", signed, strconv.FormatUint(maxSigned+1, 10), "R0104"},
			{"signed_at_max", "u64", signed, strconv.FormatUint(maxSigned, 10), ""},
			{"unsigned_below_zero", "i64", unsigned, "-1", "R0104"},
			{"unsigned_at_zero", "i64", unsigned, "0", ""},
		}
		if bits < 64 {
			cases = append(cases,
				conversionCase{"signed_at_min", "i64", signed, minSigned, ""},
				conversionCase{"signed_below_min", "i64", signed, fmt.Sprintf("-%d", maxSigned+2), "R0104"},
				conversionCase{"unsigned_at_max", "u64", unsigned, strconv.FormatUint(maxUnsigned, 10), ""},
				conversionCase{"unsigned_above_max", "u64", unsigned, strconv.FormatUint(maxUnsigned+1, 10), "R0104"})
		}
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%d/%s", bits, tc.label), func(t *testing.T) {
				t.Parallel()
				path := filepath.Join(t.TempDir(), "program.c")
				source := fmt.Sprintf("fn main() {\n    var values: [1]%s = [%s]\n    print(%s(values[0]))\n}\n", tc.from, tc.value, tc.to)
				want := ""
				if tc.stop == "" {
					want = tc.value + "\n"
				}
				runProgram(t, source, want, tc.stop, "--emit-c", path)
				code, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Contains(code, []byte(`chd_stop("R0104"`)) {
					t.Fatal("generated C omitted conversion check")
				}
			})
		}
	}
}

// 6.5, 6.6, 30.2. The run-time guards accept these representable results.
func TestIntegerArithmeticCodegenLimits(t *testing.T) {
	const source = `fn main() {
    var signed: [2]i64 = [-9223372036854775807, -1]
    var shift: [1]u32 = [63]
    var unsigned: [1]u64 = [1]
    print(signed[0] / signed[1])
    print(signed[1] << shift[0])
    print(unsigned[0] << shift[0])
}
`
	runProgram(t, source, "9223372036854775807\n-9223372036854775808\n9223372036854775808\n", "", "--sanitize")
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

func TestZeroDeepComposites(t *testing.T) {
	var source strings.Builder
	source.WriteString("struct Nest0 {\n    value: i32\n}\n\n")
	for i := 1; i < 1000; i++ {
		fmt.Fprintf(&source, "struct Nest%d {\n    child: Nest%d\n}\n\n", i, i-1)
	}
	arrayType := strings.Repeat("[1]", 450) + "i32"
	source.WriteString("let global_record: Nest999 = zeroed()\n")
	fmt.Fprintf(&source, "let global_array: %s = zeroed()\n\n", arrayType)
	source.WriteString("fn main() {\n    let record: Nest999 = zeroed()\n")
	fmt.Fprintf(&source, "    let array: %s = zeroed()\n", arrayType)
	for _, name := range []string{"record", "global_record"} {
		fmt.Fprintf(&source, "    print(%s%s.value)\n", name, strings.Repeat(".child", 999))
	}
	for _, name := range []string{"array", "global_array"} {
		fmt.Fprintf(&source, "    print(%s%s)\n", name, strings.Repeat("[0]", 450))
	}
	source.WriteString("}\n")
	runProgram(t, source.String(), "0\n0\n0\n0\n", "")
}

func TestStackCheckWithManyCopiedParameters(t *testing.T) {
	var source strings.Builder
	source.WriteString("fn check(\n")
	const count = 4096
	for i := range count {
		fmt.Fprintf(&source, "    p%d: i8,\n", i)
	}
	source.WriteString(") {\n")
	params := source.String()
	var body strings.Builder
	for i := range count {
		fmt.Fprintf(&body, "    assert(p%d == 1)\n", i)
	}
	main := "}\n\nfn main() {\n    check(\n" + strings.Repeat("        1,\n", count) + "    )\n}\n"
	t.Run("used", func(t *testing.T) {
		runProgram(t, params+body.String()+main, "", "")
		runProgram(t, params+body.String()+main, "", "", "--sanitize")
	})
	t.Run("unused", func(t *testing.T) {
		runProgram(t, params+main, "", "")
		runProgram(t, params+main, "", "", "--sanitize")
	})
}

func TestStackCheckWithManyBooleanParameters(t *testing.T) {
	// Rule 14.7 reads by-value booleans through the parameter struct.
	const count = 1500
	var source strings.Builder
	source.WriteString("fn take(x: bool) {}\n\nfn check(\n")
	for i := range count {
		fmt.Fprintf(&source, "    p%d: bool,\n", i)
	}
	source.WriteString(") {\n")
	for i := range count {
		fmt.Fprintf(&source, "    take(p%d)\n", i)
	}
	source.WriteString("    print(p0 and not p1)\n")
	fmt.Fprintf(&source, "    print(p%d)\n", count-1)
	source.WriteString("}\n\nfn main() {\n    check(\n")
	for i := range count {
		fmt.Fprintf(&source, "        %t,\n", i%2 == 0)
	}
	source.WriteString("    )\n}\n")

	runProgram(t, source.String(), "true\nfalse\n", "", "--sanitize")
}

func TestStackCheckWithShortCircuitTemporaries(t *testing.T) {
	var source, want strings.Builder
	source.WriteString(`struct Payload {
    bytes: [256]u8
}

fn probe(payload: Payload, id: i64) -> bool {
    print(id)
    return payload.bytes[0] == 7
}

fn main() {
    let payload = Payload{bytes: filled(7)}
`)
	// Rule 14.7 checks the frame at build time, even for skipped operands.
	const pairs = 32
	var terms []string
	for i := range pairs {
		terms = append(terms, fmt.Sprintf("(probe(copy(payload), %d) or probe(copy(payload), -1))", i))
		fmt.Fprintln(&want, i)
	}
	terms = append(terms, fmt.Sprintf("(false and probe(copy(payload), -2) or probe(copy(payload), %d))", pairs))
	fmt.Fprintf(&source, "    let result = %s\n", strings.Join(terms, " and\n        "))
	source.WriteString("    print(result)\n}\n")
	fmt.Fprintln(&want, pairs)
	fmt.Fprintln(&want, "true")

	runProgram(t, source.String(), want.String(), "")
	runProgram(t, source.String(), want.String(), "", "--sanitize")
}

func TestMutableListParameterReadsCurrentLength(t *testing.T) {
	runProgram(t, `fn add(list: mut List[i32]) {
    append(mut list, 42)
}

fn show(list: mut List[i32]) {
    print(list.len)
    add(mut list)
    print(list.len)
    print(list[0])
    clear(mut list)
    print(list.len)
}

fn main() {
    arena a(8) {
        var list: List[i32] = alloc_list(mut a, 2)
        show(mut list)
        print(list.len)
    }
}
`, "0\n1\n42\n0\n0\n", "", "--sanitize")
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

func TestPrintStringBytes(t *testing.T) {
	runProgram(t, `fn show(text: ref str) {
    print(text)
    print(text.len)
    print(text[1])
}

fn main() {
    show("a\u{0}\nb")
    print("")
    print("".len)
    print("é"[1])
}
`, "a\x00\nb\n4\n0\n\n0\n169\n", "", "--sanitize")
}

func TestPrintStringShortWrites(t *testing.T) {
	dir := t.TempDir()
	cFile, exe := filepath.Join(dir, "program.c"), filepath.Join(dir, "program")
	buildProgram(t, `fn main() {
    print("x")
    print("abcde")
    print("")
}
`, "--emit-c", cFile)
	const shim = `
static ssize_t test_writev(int fd, const struct iovec *parts, int count) {
    // x then LF, ab then an error, cde and LF together, then the empty line.
    static const int steps[] = {1, 1, 2, -1, 0, 1};
    static size_t step;
    if (step == sizeof steps / sizeof steps[0]) abort();
    int size = steps[step++];
    if (size < 0) {
        const char *fault = getenv("CHIDOLI_TEST_WRITEV_ERROR");
        errno = fault && strcmp(fault, "EIO") == 0 ? EIO : EINTR;
        return -1;
    }
    if (size == 0) return writev(fd, parts, count);
    if (count < 1 || (size_t)size > parts[0].iov_len) abort();
    return write(fd, parts[0].iov_base, (size_t)size);
}
#define writev test_writev
`
	emitted, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	const lastHeader = "#include <unistd.h>\n"
	before, after, ok := strings.Cut(string(emitted), lastHeader)
	if !ok {
		t.Fatal("missing runtime header " + lastHeader)
	}
	if err := os.WriteFile(cFile, []byte(before+lastHeader+shim+after), 0600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if _, err := interrupts(nil).compileC(compilerName(), cFile, exe, false, &stderr); err != nil {
		t.Fatalf("compile with writev shim: %v\n%s", err, stderr.String())
	}
	for _, tc := range []struct {
		fault, stdout string
		exit          int
	}{
		{"EINTR", "x\nabcde\n\n", 0},
		{"EIO", "x\nab", 103},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			cmd := exec.Command(exe)
			cmd.Env = append(cmd.Environ(), "CHIDOLI_TEST_WRITEV_ERROR="+tc.fault)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if cmd.ProcessState.ExitCode() != tc.exit || string(out) != tc.stdout || stderr.Len() != 0 {
				t.Fatalf("run returned %v, stdout = %q, stderr = %q, want exit %d and stdout %q", err, out, stderr.String(), tc.exit, tc.stdout)
			}
		})
	}
}

func TestForwardMutableParameters(t *testing.T) {
	runProgram(t, `fn bump(value: mut i32) {
    value += 2
}

fn edit(items: mut []i32) {
    bump(mut items[0])
    items[1] = items[0] + 3
    items[1] += 1
    print(items.len)
}

fn forward_slice(view: mut []i32) {
    edit(mut view)
}

fn forward_array(array: mut [2]i32) {
    bump(mut array[0])
    forward_slice(mut array)
}

fn main() {
    var data: [2]i32 = [1, 0]
    forward_array(mut data)
    print(data[0])
    print(data[1])
}
`, "2\n5\n9\n", "", "--sanitize")
}

func TestBorrowConstantAndField(t *testing.T) {
	runProgram(t, `struct Pair {
    values: [2]i32
}

let fixed: [2]i32 = [4, 7]

fn read_view(view: ref []i32) {
    print(view.len)
    if view.len != 0 {
        print(view[1])
    }
}

fn read_array(array: ref [2]i32) {
    read_view(array)
}

fn read_field(pair: Pair) {
    read_array(pair.values)
    read_view(pair.values)
}

fn main() {
    read_array(fixed)
    read_field(Pair{values: [2, 5]})
    let empty: [0]i32 = []
    read_view(empty)
    read_view([])
}
`, "2\n7\n2\n5\n2\n5\n0\n0\n", "", "--sanitize")
}

func TestBorrowedIndexStopOrder(t *testing.T) {
	const source = `fn i() -> i64 {
    print(1)
    return %d
}

fn j() -> i64 {
    print(2)
    return %d
}

fn f(first: mut i32, second: i32) {
    print(3)
    first += second
}

fn main() {
    var a: [1]i32 = [4]
    let b: [1]i32 = [5]
    f(mut a[i()], b[j()])
    print(a[0])
}
`
	runProgram(t, fmt.Sprintf(source, 1, 1), "1\n", "R0201", "--sanitize")
	runProgram(t, fmt.Sprintf(source, 0, 1), "1\n2\n", "R0201", "--sanitize")
	runProgram(t, fmt.Sprintf(source, 0, 0), "1\n2\n3\n9\n", "", "--sanitize")
}

func TestBorrowLargeArrayThroughRecursion(t *testing.T) {
	runProgram(t, `fn descend(data: ref [1048576]u8, depth: i64) {
    if depth == 0 {
        print(data.len)
        print(data[0])
        print(data[1048575])
    } else {
        descend(data, depth - 1)
    }
}

fn main() {
    let bytes: [1048576]u8 = filled(7)
    descend(bytes, 10000)
}
`, "1048576\n7\n7\n", "", "--sanitize")
}

// 11.8, 12.2 and 14.9.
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
	opts, err := parseOptions(args)
	if err != nil {
		t.Fatal(err)
	}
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
	storage := regexp.MustCompile(`typedef int32_t (chd_arr_\d+)_data\[2\];`).FindAllStringSubmatch(string(emitted), -1)
	if len(storage) != 1 {
		t.Errorf("generated %d definitions of [2]i32, want one", len(storage))
	} else if name := storage[0][1]; strings.Count(string(emitted), "typedef struct { "+name+"_data e; } "+name+";") != 1 {
		t.Errorf("%s has no single definition as a value", name)
	}
	rebuilt := filepath.Join(dir, "rebuilt")
	rebuildEmittedC(t, opts, source, rebuilt)
	for _, bin := range []string{exe, rebuilt} {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil || string(out) != "5\n" {
			t.Errorf("%s: %v, output %q", bin, err, out)
		}
	}
}
