package main

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/cgen"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

func TestLaneRemainingChecks(t *testing.T) {
	checkAnchors(t, `fn main() {
    var xs: [9]f32 = zeroed()
    let v = |load8(xs, 1) // bounds check
    |store8(mut xs, 0, v) // bounds check
    print(v[0])
    print(v|[8]) // bounds check
    for i in 0..8 {
        print(v[i])
    }
    let i = clock_ns()
    print(v|[i]) // bounds check
}
`)
}

func TestLaneRecordReplay(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `fn main() {
    var data: [9]f32 = zeroed()
    let a: f32x8 = filled(f32(clock_ns()))
    let b: f32x8 = filled(f32(clock_ns()))
    let m = a < b
    let v = select(m & ~zeroed_mask(), b, a)
    store8(mut data, 1, v)
    let result = load8(data, 1)
    print(result[7])
    print(count_of(m))
}

fn zeroed_mask() -> boolx8 {
    return zeroed()
}
`
	recordRun(t, bin, src, 0, "1000\n8\n", "", "--virtual-clock", "--record", "r")
	recordRun(t, bin, src, 0, "1000\n8\n", "", "--replay", "r")
}

func TestLaneHeader(t *testing.T) {
	const source = `extern "receive" fn receive(xs: ref []f32)

fn main() {
    var xs: [4]f32 = zeroed()
    let v = load4(xs, 0)
    store4(mut xs, 0, v)
    receive(xs)
}
`
	got := checkHeaderText(t, "lanes.chi", source)
	want := checkHeaderText(t, "scalar.chi", "extern \"receive\" fn receive(xs: ref []f32)\n\nfn main() {}\n")
	if got != want || !strings.Contains(got, "receive(const float *") {
		t.Fatalf("C header with lanes = %q, want external slice declaration in %q", got, want)
	}
	for _, arg := range []string{"ref f32x4", "ref [1]f32x8", "ref []boolx4", "ref Box"} {
		source := "struct Box {\n    mask: boolx8\n}\n\nextern \"receive\" fn receive(xs: " + arg + ")\n\nfn main() {}\n"
		var out, stderr bytes.Buffer
		if exit := checkSource(options{source: "lanes.chi", cHeader: true}, []byte(source), &out, &stderr); exit != 1 ||
			out.Len() != 0 || !strings.Contains(stderr.String(), "error[E4020]") {
			t.Errorf("%s header exit %d, stdout %q, stderr %q", arg, exit, &out, &stderr)
		}
	}
}

func TestLaneStoreStopsBeforeWriting(t *testing.T) {
	const source = `fn write_signed(xs: mut []f32, i: i64) {
    store8(mut xs, i, filled(99.0))
}

fn write_unsigned(xs: mut []f32, i: u64) {
    store4(mut xs, i, filled(99.0))
}

fn main() {}
`
	tokens, diagnostic := lexer.Scan([]byte(source))
	if diagnostic != nil {
		t.Fatal(diagnostic)
	}
	tree, diagnostic := parser.Parse(tokens)
	if diagnostic != nil {
		t.Fatal(diagnostic)
	}
	var code strings.Builder
	code.WriteString("#define main chidoli_original_main\n")
	if _, ds, err := (cgen.Recording{}).Translate(tree, "lanes.chi", false, nil, &code); ds != nil || err != nil {
		t.Fatalf("translate: %v, %v", ds, err)
	}
	// Let the real run-time stop end the child, then inspect the shared
	// storage from its parent.
	code.WriteString(`
#undef main
#include <sys/wait.h>

int main(void) {
    float *p = mmap(NULL, 8 * sizeof *p, PROT_READ | PROT_WRITE,
                    MAP_SHARED | MAP_ANONYMOUS, -1, 0);
    if (p == MAP_FAILED) return 1;
    for (int i = 0; i < 8; ++i) p[i] = (float)i;
    for (int mode = 0; mode < 3; ++mode) {
        pid_t child = fork();
        if (child < 0) return 2;
        if (child == 0) {
            if (mode == 2) {
                chdu_write_unsigned(&(chd_params_write_unsigned){{p, 8}, UINT64_MAX});
            } else {
                chdu_write_signed(&(chd_params_write_signed){{p, 8}, mode == 0 ? 1 : -1});
            }
            _Exit(3);
        }
        int status;
        if (waitpid(child, &status, 0) != child || !WIFEXITED(status) || WEXITSTATUS(status) != 101)
            return 4;
        for (int i = 0; i < 8; ++i) if (p[i] != (float)i) return 5;
    }
    return 0;
}
`)
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "lanes.c"), code.String(), 0600)
	exe := filepath.Join(dir, "program")
	flags := append(cCompilerFlags(true, unknownCompiler, runtime.GOARCH), path, "-o", exe, "-lm")
	if out, err := exec.Command(compilerName(), flags...).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v: %s", err, out)
	}
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil || strings.Count(string(out), "stop[R0201] lanes.chi:") != 3 {
		t.Fatalf("store harness: %v: %s", err, out)
	}
}

func TestLanesMatchScalarFloat(t *testing.T) {
	linkDir(t)
	testFile(t, "bits.c", `#include <math.h>
#include <stdbool.h>
#include <stdint.h>
#include <string.h>

int64_t offset(const float *p, int64_t n) {
    (void)n;
    return (uintptr_t)(p + 1) % 16 == 0 ? 2 : 1;
}

static uint32_t next_bits(uint32_t *state) {
    *state = *state * UINT32_C(1664525) + UINT32_C(1013904223);
    return *state;
}

void fill_pair(float *a, int64_t na, float *b, int64_t nb, int64_t i, int64_t j, int64_t seed) {
    (void)na;
    (void)nb;
    const uint32_t special_a[8] = {0x45800800, 0x80000000, 1, 0x00800000, 0x7f800000, 0xff800000, 0x7fc00000, 0};
    const uint32_t special_b[8] = {0x45800800, 0, 0x40000000, 0x3f000000, 0, 0xff800000, 0x3f800000, 0x80000000};
    uint32_t state = (uint32_t)seed;
    for (int k = 0; k < 8; ++k) {
        uint32_t x = seed ? next_bits(&state) : special_a[k];
        uint32_t y = seed ? next_bits(&state) : special_b[k];
        if (seed == 129 && k == 2) {
            x = 0x7fc01234;
            y = 0x7fc05678;
        }
        memcpy(a + i + k, &x, sizeof x);
        memcpy(b + j + k, &y, sizeof y);
    }
}

bool identical(float a, float b) {
    return memcmp(&a, &b, sizeof a) == 0;
}

bool same_bits(float a, float b) {
    return (isnan(a) && isnan(b)) || identical(a, b);
}
`, 0600)
	const source = `extern "offset" fn offset(xs: ref []f32) -> i64

extern "fill_pair" fn fill_pair(a: mut []f32, b: mut []f32, i: i64, j: i64, seed: i64)

extern "identical" fn identical(a: f32, b: f32) -> bool

extern "same_bits" fn same_bits(a: f32, b: f32) -> bool

fn main() {
    var a: [11]f32 = zeroed()
    var b: [11]f32 = zeroed()
    var dst: [11]f32 = zeroed()
    let i = offset(a)
    let j = offset(b)
    let d = offset(dst)
    for seed in 0..130 {
        fill_pair(mut a, mut b, i, j, seed)
        let x = load%[1]d(a, i)
        let y = load%[1]d(b, j)
        let sum = x + y
        let sub = x - y
        let mul = x * y
        let div = x / y
        let neg = -x
        let root = sqrt(x)
        let fused = x * y + x
        let lt = x < y
        let eq = x == y
        let ne = x != y
        let le = x <= y
        let gt = x > y
        let ge = x >= y
        let both = le & ge
        let either = lt | gt
        let inverse = ~lt
        let chosen = select(lt, x, y)
        let other = select(inverse, x, y)
        store%[1]d(mut dst, d, fused)
        for k in 0..%[1]d {
            let p = a[i + k]
            let q = b[j + k]
            assert(same_bits(sum[k], p + q))
            assert(same_bits(sub[k], p - q))
            assert(same_bits(mul[k], p * q))
            assert(same_bits(div[k], p / q))
            assert(same_bits(neg[k], -p))
            assert(same_bits(root[k], sqrt(p)))
            assert(same_bits(dst[d + k], p * q + p))
            assert(lt[k] == (p < q))
            assert(eq[k] == (p == q))
            assert(ne[k] == (p != q))
            assert(le[k] == (p <= q))
            assert(gt[k] == (p > q))
            assert(ge[k] == (p >= q))
            assert(both[k] == (p <= q and p >= q))
            assert(either[k] == (p < q or p > q))
            assert(inverse[k] == (not (p < q)))
            assert(identical(chosen[k], select(p < q, p, q)))
            assert(identical(other[k], select(p < q, q, p)))
        }
        assert(dst[d - 1] == 0.0)
        assert(dst[d + %[1]d] == 0.0)
    }
}
`
	for _, width := range []int{4, 8} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			runProgram(t, fmt.Sprintf(source, width), "", "", "--sanitize", "--link", "bits.c")
		})
	}
}

// 28.1, 28.4 and 28.5. Observe the sign of zero and every mask lane.
func TestLaneValues(t *testing.T) {
	const data = "let pairs: [2]f32x4 = [zeroed(), filled(1.0)]\n"
	const negative = "let neg: f32x4 = filled(-0.0)\n"
	const checks = `    for k in 0..4 {
        print(pairs[0][k])
        print(pairs[1][k])
        print(1.0 / neg[k])
    }
}
`
	want := strings.Repeat("0\n1\n-inf\n", 4)
	for _, tc := range []struct{ name, source, output string }{
		{"global", data + negative + "\nfn main() {\n" + checks, want},
		{"local", "fn main() {\n    " + data + "    " + negative + checks, want},
		{"constant operations", `let zero: f32x4 = zeroed()
let minus: f32x4 = -zero
let big: f32x4 = filled(16777216.0)
let one: f32x4 = filled(1.0)
let rounded: f32x4 = big + one - big
let all: boolx4 = filled(true)
let same: boolx4 = one == one

fn main() {
    print(1.0 / minus[3])
    print(rounded[3])
    print(count_of(~all))
    print(count_of(~same))
}
`, "-inf\n0\n0\n0\n"},
		{"calls and indexed update", `fn twice(v: f32x8) -> f32x8 {
    return v + v
}

fn less(a: f32x8, b: f32x8) -> boolx8 {
    return a < b
}

fn update(xs: mut []f32x8, i: i64, a: f32x8, b: f32x8) {
    xs[i] += select(less(a, b), twice(a + b), twice(b - a)) + twice(a)
}

fn main() {
    let a: [8]f32 = [0.0, 1.0, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0]
    let b: [8]f32 = [8.0, 7.0, 6.0, 5.0, 4.0, 3.0, 2.0, 1.0]
    var xs: [2]f32x8 = [load8(a, 0), load8(b, 0)]
    let x = xs[0]
    let y = xs[1]
    update(mut xs, 1, x, y)
    print(xs[1][1])
    print(xs[1][7])
}
`, "25\n3\n"},
		{"groups and mask", `fn main() {
    let xs: [5]f32 = [0.0, 1.0, 2.0, 3.0, 4.0]
    let i: u64 = 1
    let a = load4(xs, (i))
    let b: f32x4 = filled(3.0)
    let m = a < b
    let v = select((m), a, b)
    let repeated: boolx4 = filled(m[0])
    print(count_of(~repeated))
    for k in 0..4 {
        print(v[k])
    }
}
`, "0\n1\n2\n3\n3\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProgram(t, tc.source, tc.output, "", "--sanitize")
		})
	}
}

func checkLaneStackFrame(t *testing.T, source string, loops int, loopFunction, margin bool) {
	t.Helper()
	code, frames := translateStackSource(t, source)
	loopCounter := regexp.MustCompile(`for \(u?int(8|16|32|64)_t chdu_i = `)
	if got := len(loopCounter.FindAllStringIndex(code, -1)); got != loops {
		t.Errorf("got %d loop copies, want %d", got, loops)
	}
	if loopFunction && !strings.Contains(code, "static inline __attribute__((always_inline)) void chdg_") {
		t.Error("missing loop function")
	}
	checkWorkStackFrame(t, code, frames, margin, compilerName(), cCompilerFlags(false, unknownCompiler, runtime.GOARCH))
}

func translateStackSource(t *testing.T, source string) (string, cgen.StackFrames) {
	t.Helper()
	tokens, d := lexer.Scan([]byte(source))
	if d != nil {
		t.Fatal(d.Format("lanes.chi"))
	}
	tree, d := parser.Parse(tokens)
	if d != nil {
		t.Fatal(d.Format("lanes.chi"))
	}
	var code bytes.Buffer
	frames, ds, err := (cgen.Recording{}).Translate(tree, "lanes.chi", false, nil, &code)
	if ds != nil || err != nil {
		t.Fatalf("translate: %v, %v", ds, err)
	}
	return code.String(), frames
}

func checkWorkStackFrame(t *testing.T, code string, frames cgen.StackFrames, margin bool, cc string, flags []string) int64 {
	t.Helper()
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "lanes.c"), code, 0600)
	args := append(flags, "-O0", "-c", path, "-o", filepath.Join(dir, "lanes.o"))
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v: %s", err, out)
	}
	usage := make(map[string]stackUsage)
	if err := checkStackReport(filepath.Join(dir, "lanes.su"), path, frames, usage); err != nil {
		t.Fatal(err)
	}
	u := usage["chdu_work"]
	limit := 4 * frames.Costs["chdu_work"]
	if u.exact && u.err == nil && margin && 100*u.total > 95*limit {
		t.Errorf("frame %d leaves less than 5%% of limit %d", u.total, limit)
	}
	if !u.exact || u.err != nil {
		t.Fatalf("stack report for work: exact=%t, error=%v", u.exact, u.err)
	}
	t.Logf("frame including call allowance = %d, limit = %d", u.total, limit)
	return u.total
}

// 11.8 and 28.6. The local vectors are no part of the cost of 11.3, so the
// unoptimized frame of each operator has to stay within its limit.
func TestLaneStackFrames(t *testing.T) {
	const count = 100
	for _, width := range []int{4, 8} {
		run := func(name, source string, loops int) {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				checkLaneStackFrame(t, source, loops, false, false)
			})
		}
		for _, stmt := range []string{"a += b", "a = -a", "a = a / b", "m = a < b", "m &= n", "m = ~m", "m = m | n",
			"a = select(m, a, b)", "m = select(m, n, m)", "m = select(a < b, m, ~n)", "a = sqrt(a)", "a = filled(b[1])", "print(count_of(m))"} {
			source := fmt.Sprintf("fn work(a: mut f32x%[1]d, b: f32x%[1]d, m: mut boolx%[1]d, n: boolx%[1]d) {\n", width) +
				strings.Repeat("    "+stmt+"\n", count) + "}\n\nfn main() {}\n"
			run(fmt.Sprintf("%s %d", stmt, width), source, 0)
		}
		for _, tc := range []struct{ kind, stmt string }{
			{"f32", "xs[i] += b"},
			{"bool", "xs[i] &= b"},
		} {
			typ := fmt.Sprintf("%sx%d", tc.kind, width)
			repetitions := []int{5, 6}
			if width == 4 {
				repetitions = append(repetitions, count)
			}
			for _, repeats := range repetitions {
				source := fmt.Sprintf(`struct P {
    x: f32
}

fn work(ps: mut soa []P, xs: mut []%[1]s, b: %[1]s, n: i64) {
    for i in 0..n {
        ps[i].x = 1.0
%[2]s    }
}

fn main() {}
`, typ, strings.Repeat("        "+tc.stmt+"\n", repeats))
				loops := 1
				if repeats <= 5 {
					loops = 2
				}
				run(fmt.Sprintf("column %s %d", typ, repeats), source, loops)
			}
		}
		for _, tc := range []struct {
			name, index, operands, target string
			statements                    []string
			max                           int
		}{
			{"mixed-global", "u8", "global", "ps[i].", []string{"l += g", "l *= g", "l -= g", "m &= h"}, 4},
			{"mixed-global", "u32", "global", "ps[i].", []string{"l += g", "m |= h"}, 4},
			{"mixed-global", "i64", "global", "ps[i].", []string{"l += g", "l *= g", "l -= g", "m &= h"}, 5},
			{"lanes-global", "i16", "global", "ps[i].", []string{"l += g"}, 4},
			{"lanes-parameter", "u8", "parameter", "ps[i].", []string{"l /= g"}, 4},
			{"masks-local", "u32", "local", "ps[i].", []string{"m &= h"}, 4},
			{"lanes-parameter", "i64", "parameter", "ps[i].", []string{"l += g"}, 5},
			{"masks-local", "u64", "local", "ps[i].", []string{"m |= h"}, 5},
			{"mixed-mut-parameters", "u8", "global", "", []string{"l += g", "m &= h"}, 4},
		} {
			counts := []int{tc.max, tc.max + 1}
			if width == 8 && tc.index == "u8" && tc.name == "mixed-global" {
				counts = append(counts, 16)
			}
			for _, repeats := range counts {
				var source strings.Builder
				fmt.Fprintf(&source, "struct D {\n    f: f32\n    b: u8\n    l: f32x%[1]d\n    m: boolx%[1]d\n}\n\n", width)
				bindings := fmt.Sprintf("let g: f32x%[1]d = filled(1.0)\nlet h: boolx%[1]d = filled(true)\n", width)
				if tc.operands == "global" {
					source.WriteString(bindings + "\n")
				}
				fmt.Fprintf(&source, "fn work(ps: mut soa []D, n: %s", tc.index)
				if tc.target == "" {
					fmt.Fprintf(&source, ", l: mut f32x%[1]d, m: mut boolx%[1]d", width)
				}
				if tc.operands == "parameter" {
					fmt.Fprintf(&source, ", g: f32x%[1]d, h: boolx%[1]d", width)
				}
				source.WriteString(") {\n")
				if tc.operands == "local" {
					for _, binding := range strings.Split(strings.TrimSpace(bindings), "\n") {
						fmt.Fprintf(&source, "    %s\n", binding)
					}
				}
				source.WriteString("    for i in 0..n {\n")
				if tc.target == "" {
					source.WriteString("        ps[i].l = g\n")
				}
				for i := range repeats {
					fmt.Fprintf(&source, "        %s%s\n", tc.target, tc.statements[i%len(tc.statements)])
				}
				source.WriteString("    }\n}\n\nfn main() {}\n")
				loops := 1
				if repeats == tc.max {
					loops = 2
				}
				run(fmt.Sprintf("lane boundary %d %s %s %d", width, tc.index, tc.name, repeats), source.String(), loops)
			}
		}
	}
}

// 11.8 and 21.9. Padding before the target column exercises the
// unoptimized address calculation in both the checked and unchecked loops.
func TestPaddedColumnStackFrames(t *testing.T) {
	for _, tc := range []struct {
		name, field, params, prefix, stmt string
		counts                            []int
		doubleThrough                     int // Largest tested N with two copies, or -1 without a range loop.
		loopFunction, nested              bool
	}{
		{"Vec4/u8", "p: Vec4", ", n: u8", "", "ps[i].p *= 2.0", []int{16, 40, 70, 100}, 16, true, false},
		{"Vec4/i64", "p: Vec4", ", n: i64", "", "ps[i].p *= 2.0", []int{8, 16, 40, 100}, 100, true, false},
		{"Vec4/other i64", "p: Vec4", ", n: i64, k: i64", "ps[i].b = 1", "ps[k].p *= 2.0", []int{16, 40, 50, 100}, 100, false, false},
		{"Vec2/i8", "p: Vec2", ", n: i8", "", "ps[i].p /= 2.0", []int{8, 100}, 8, true, false},
		{"Vec3/i16", "p: Vec3", ", n: i16, v: Vec3", "", "ps[i].p += v", []int{8, 100}, 8, true, false},
		{"component/u16", "p: Vec4", ", n: u16", "", "ps[i].p.x *= 2.0", []int{8, 100}, 8, true, false},
		{"other u32", "p: Vec3", ", n: i32, k: u32, v: Vec3", "ps[i].b = 1", "ps[k].p -= v", []int{100}, 0, false, false},
		{"constant", "p: Vec2", ", n: u64", "ps[i].b = 1", "ps[1].p *= 2.0", []int{40}, 40, false, false},
		{"typed constant", "p: Vec3", ", n: u8", "ps[i].b = 1", "ps[u8(1)].p /= 2.0", []int{16, 100}, 16, false, false},
		{"outside", "p: Vec4", ", k: u8", "", "ps[k].p *= 2.0", []int{100}, -1, false, false},
		{"nested", "p: Vec4", ", n: u64, again: bool", "", "ps[i].p *= 2.0", []int{40}, 40, true, true},
		{"lanes filled", "l: f32x8", ", n: u8, k: u8", "ps[i].b = 1", "ps[k].l += filled(1.0)", []int{4, 5, 70}, 4, false, false},
		{"mask", "m: boolx8", ", n: u64, m: boolx8", "", "ps[i].m &= m", []int{5, 6, 100}, 5, false, false},
	} {
		for _, n := range tc.counts {
			t.Run(fmt.Sprintf("%s/%d", tc.name, n), func(t *testing.T) {
				t.Parallel()
				var source strings.Builder
				fmt.Fprintf(&source, "struct D {\n    f: f32\n    b: u8\n    %s\n}\n\nfn work(ps: mut soa []D%s) {\n", tc.field, tc.params)
				indent := "    "
				if tc.nested {
					source.WriteString("    for again {\n")
					indent += "    "
				}
				loops := 0
				if tc.doubleThrough >= 0 {
					loops = 1
					if n <= tc.doubleThrough {
						loops = 2
					}
					fmt.Fprintln(&source, indent+"for i in 0..n {")
					indent += "    "
					if tc.prefix != "" {
						fmt.Fprintln(&source, indent+tc.prefix)
					}
				}
				source.WriteString(strings.Repeat(indent+tc.stmt+"\n", n))
				if loops != 0 {
					fmt.Fprintln(&source, indent[:len(indent)-4]+"}")
				}
				if tc.nested {
					source.WriteString("        break\n    }\n")
				}
				source.WriteString("}\n\nfn main() {}\n")
				checkLaneStackFrame(t, source.String(), loops, tc.loopFunction && loops == 2, true)
			})
		}
	}
}

// 11.8 and 21.9. Small rows leave the least room for temporaries per access.
func TestWholeColumnStackFrames(t *testing.T) {
	for _, tc := range []struct {
		name, fields, stmt string
		array              bool
		loops              int
		counts             []int
	}{
		{"byte/read", "x: u8", "let a%d = ps[i]", false, 0, []int{70, 300}},
		{"byte/zero", "x: u8", "ps[i] = zeroed()", false, 0, []int{100, 300}},
		{"pair/copy", "x: u8\n    y: u8", "ps[i] = ps[j]", false, 0, []int{30, 70, 100, 300}},
		{"pair/array", "x: u8\n    y: u8", "ps[i] = ps[j]", true, 0, []int{70, 300}},
		{"float/literal", "x: f32", "ps[i] = D{x: 2.0}", false, 0, []int{70, 300}},
		{"pair/parameter", "x: u8\n    y: u8", "ps[i] = v", true, 0, []int{100, 300}},
		{"byte/single-loop", "x: u8", "ps[j] = ps[j]", false, 1, []int{100, 300}},
		{"pair/array-loop", "x: u8\n    y: u8", "ps[i] = ps[i]", true, 1, []int{300}},
		{"byte/loop", "x: u8", "ps[i] = ps[i]", false, 2, []int{16, 100, 300}},
		{"pair/read-loop", "x: u8\n    y: u8", "let a%d = ps[i]", false, 2, []int{100, 300}},
		{"float/zero-loop", "x: f32", "ps[i] = zeroed()", false, 2, []int{100, 300}},
		{"padded/loop", "x: f32\n    b: u8\n    y: i32", "ps[i] = ps[i]", false, 2, []int{50, 100}},
		{"optional/loop", "x: u8\n    y: Option[u8]", "ps[i] = ps[i]", false, 2, []int{100}},
		{"nested/loop", "x: u8", "ps[i].cells[k] = ps[i].cells[j]", false, 2, []int{300}},
		{"helper/loop", "x: u8\n    y: [16]u8", "ps[i] = copy(ps[i])", false, 2, []int{300}},
		{"large/loop", "x: u8\n    y: [128]i64", "ps[i] = copy(ps[i])", false, 2, []int{16, 100}},
		{"large/array", "x: u8\n    y: [128]i64", "ps[i] = copy(ps[j])", true, 0, []int{100}},
	} {
		for _, n := range tc.counts {
			t.Run(fmt.Sprintf("%s/%d", tc.name, n), func(t *testing.T) {
				t.Parallel()
				var source strings.Builder
				sequence := "[]"
				if tc.array {
					sequence = "[40]"
				}
				params := ", i: u8, j: u8"
				if tc.loops != 0 {
					params = ", n: u8"
				}
				if tc.loops == 1 && !tc.array {
					params += ", j: u8"
				}
				if strings.Contains(tc.stmt, "= v") {
					params += ", v: D"
				}
				fmt.Fprintf(&source, "struct D {\n    %s\n}\n\n", tc.fields)
				row := "D"
				if tc.name == "nested/loop" {
					source.WriteString("struct Outer {\n    cells: soa [2]D\n}\n\n")
					row = "Outer"
					params += ", k: u8, j: u8"
				}
				fmt.Fprintf(&source, "fn work(ps: mut soa %s%s%s) {\n", sequence, row, params)
				indent := "    "
				if tc.loops != 0 {
					source.WriteString("    for i in 0..n {\n")
					indent = "        "
				}
				if tc.loops == 2 && row == "D" {
					fieldValue := "1"
					if strings.Contains(tc.fields, "x: f32") {
						fieldValue = "1.0"
					}
					fmt.Fprintf(&source, "        ps[i].x = %s\n", fieldValue)
				}
				for i := range n {
					fmt.Fprintln(&source, indent+strings.ReplaceAll(tc.stmt, "%d", fmt.Sprint(i)))
				}
				if tc.loops != 0 {
					source.WriteString("    }\n")
				}
				source.WriteString("}\n\nfn main() {}\n")
				checkLaneStackFrame(t, source.String(), tc.loops, tc.name == "padded/loop", true)
			})
		}
	}
	// An outer index that is a call pins the address of the inner columns.
	for _, fields := range []string{"a: u8\n    b: u8", "a: u8\n    b: u8\n    c: i16", "a: f32\n    b: f32", "a: u8\n    b: [16]u8"} {
		for i, stmt := range [][2]string{
			{"w[ix(k)].t[ix(j)]", "w[ix(j)].t[ix(k)]"},
			{"w[ix(k)].t[ix(j)]", "v"},
			{"w[ix(k)].t[j]", "v"},
			{"let a%d", "w[ix(k)].t[ix(j)]"},
		} {
			value := stmt[1]
			if strings.Contains(fields, "[") {
				value = "copy(" + value + ")" // 12.7: a row with an array is not copied without it.
			}
			for _, n := range []int{100, 300} {
				t.Run(fmt.Sprintf("pinned/%s/%d/%d", strings.Join(strings.Fields(fields), ""), i, n), func(t *testing.T) {
					t.Parallel()
					var source strings.Builder
					fmt.Fprintf(&source, "struct D {\n    %s\n}\n\nstruct W {\n    f: f32\n    t: soa [2]D\n}\n\nfn ix(x: u8) -> u8 {\n    return x\n}\n\nfn work(w: mut []W, v: D, k: u8, j: u8) {\n", fields)
					for i := range n {
						fmt.Fprintln(&source, "    "+strings.ReplaceAll(stmt[0], "%d", fmt.Sprint(i))+" = "+value)
					}
					source.WriteString("}\n\nfn main() {}\n")
					checkLaneStackFrame(t, source.String(), 0, false, true)
				})
			}
		}
	}
}
