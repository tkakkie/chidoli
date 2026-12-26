package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Rule 14.7. The optimizer can keep wider indices than Chidoli charges for.
func TestStackRetryPrograms(t *testing.T) {
	for _, tc := range []struct {
		name      string
		params    int
		twoSlices bool
	}{{"indices", 250, false}, {"locals-and-two-slices", 300, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var source strings.Builder
			typ := "u8"
			if tc.twoSlices {
				typ = "i8"
			}
			fmt.Fprintf(&source, "struct E {\n    a: %s\n    b: u16\n    c: [21]u8\n}\n\n", typ)
			fmt.Fprintf(&source, "fn h(x: %s) {\n    print(x)\n}\n\nfn f(\n    s0: mut []E,\n", typ)
			if tc.twoSlices {
				source.WriteString("    s1: mut []E,\n")
			}
			for i := range tc.params {
				fmt.Fprintf(&source, "    p%d: %s,\n", i, typ)
			}
			fmt.Fprintf(&source, "    n: %s,\n) {\n", typ)
			index := "p"
			if tc.twoSlices {
				index = "j"
				for i := range tc.params {
					fmt.Fprintf(&source, "    let j%d = p%d\n", i, i)
				}
			}
			source.WriteString("    for k in 0..n {\n        h(k)\n")
			for i := range tc.params {
				fmt.Fprintf(&source, "        s0[%s%d].a = k\n", index, i)
			}
			if tc.twoSlices {
				for i := range tc.params {
					fmt.Fprintf(&source, "        s1[j%d].a = k\n", i)
				}
			}
			source.WriteString("    }\n}\n\nfn main() {\n    arena frame(160) {\n")
			source.WriteString("        var s0: []E = alloc_zeroed(mut frame, 3)\n")
			if tc.twoSlices {
				source.WriteString("        var s1: []E = alloc_zeroed(mut frame, 3)\n")
			}
			source.WriteString("        f(\n            mut s0,\n")
			if tc.twoSlices {
				source.WriteString("            mut s1,\n")
			}
			source.WriteString(strings.Repeat("            1,\n", tc.params))
			source.WriteString("            2,\n        )\n    }\n}\n")
			for _, flags := range [][]string{{"--no-cache"}, {"--sanitize", "--no-cache"}} {
				t.Run(flags[0], func(t *testing.T) {
					t.Setenv("REAL_CC", compilerName())
					dir := t.TempDir()
					marker := filepath.Join(dir, "retried")
					t.Setenv("STACK_RETRY_MARKER", marker)
					t.Setenv("CC", testFile(t, filepath.Join(dir, "cc"), `#!/bin/sh
case "$TMPDIR" in */retry) touch "$STACK_RETRY_MARKER" || exit 1 ;; esac
exec "$REAL_CC" "$@"
`, 0700))
					runProgram(t, source.String(), "0\n1\n", "", flags...)
					_, err := os.Stat(marker)
					if err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
					t.Logf("stack frame retry: %t", err == nil)
				})
			}
		})
	}
}

// Rules 11.8 and 14.9. Cold stop paths should fit the first stack check.
func TestStackColdSplitCompilesOnce(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("CC", testFile(t, "./cc", `#!/bin/sh
set -eu
for arg do
    case "$arg" in
        */program.c) printf x >> calls; break ;;
    esac
done
exec "$REAL_CC" "$@"
`, 0700))
	source := `fn f(a: u8, b: u8) -> u8 {
    return a + b
}

fn g(start: u8) -> u8 {
    var s = start
` + strings.Repeat("    s = f(s, 1)\n", 60) + `    return s
}

fn main() {
    print(g(0))
}
`
	buildProgram(t, source, "--no-cache")
	requireFileContents(t, "calls", "x")
}

// Rules 11.8, 14.7, and 14.9. Different failures reach each retry stage.
const stackRetryCC = `#!/bin/sh
set -eu
if [ "$1" = --version ]; then echo "clang version fixture"; exit 0; fi
flags=
source=
while [ "$1" != -o ]; do
    case "$1" in
        -c) compile_only=yes ;;
        -fsanitize=*) sanitized=yes ;;
        -mllvm)
            case "$2" in
                -inline-threshold=25) inline_limit=yes ;;
                -hotcoldsplit-threshold=1000000) cold_split_limit=yes ;;
                *) exit 1 ;;
            esac
            ;;
        -inline-threshold=25|-hotcoldsplit-threshold=1000000) threshold=yes ;;
        *.c) source=$1 ;;
        *.o)
            if [ -z "${object:-}" ]; then object=$1; else linked=yes; fi
            ;;
    esac
    case "$1" in *.c) ;; *) flags="$flags $1" ;; esac
    shift
done
test "${sanitized:-no}" = "$WANT_SANITIZE"
if [ -z "$source" ]; then
    test "${threshold:-no}" = no
    test "${inline_limit:-no}" = no
    test "${cold_split_limit:-no}" = no
    test "$#" = 3 && test "$3" = -lm
    test "$linked" = yes
    printf x >> final-link-calls
    cp "$object" "$2"
    exit 0
fi
if [ "$source" = ./link.c ]; then
    test "${inline_limit:-no}" = no
    test "${cold_split_limit:-no}" = no
    test "${threshold:-no}" = no
    printf x >> link-calls
    : > "$2"
    exit 0
fi
test "${inline_limit:-no}" = yes
test "${cold_split_limit:-no}" = yes
test "${source%/*}" = "$TMPDIR"
if [ "${compile_only:-no}" = yes ]; then
    test "$#" = 2
    report="${2%.o}.su"
else
    test "$#" = 3 && test "$3" = -lm
    if [ -n "${object:-}" ]; then printf x >> final-link-calls; fi
    report="$2.su"
fi
printf x >> calls
printf 'p.chi:1:chdu_f\t16\tstatic\np.chi:2:chdu_h\t16\tstatic\np.chi:3:chdu_main\t16\tstatic\n' > "$report"
printf 'p.chi:4:chdu_ext\t16384\tstatic\n' >> "$report"
printf 'p.chi:5:chdu_k\t16\tstatic\n' >> "$report"
grep -q '^static .*__attribute__((noinline)) void chdu_main(void) {$' "$source"
grep -q '^static .*__attribute__((noinline)) void chdu_ext(void) {.*}$' "$source"
case "$TMPDIR" in
    */retry/retry)
    test "$flags" = "$(cat first-flags)"
    grep -q '^CHD_STACK_UNOPTIMIZED .*__attribute__((noinline)) void chdu_f(void) {$' "$source"
    grep -q '^static .*__attribute__((noinline)) void chdu_h(void) {$' "$source"
    grep -q '^static .*__attribute__((noinline)) void chdu_k(void) {$' "$source"
    test "$(grep -c '^CHD_STACK_UNOPTIMIZED ' "$source")" = 1
    case "$RETRY" in
        unsupported-compiler)
            expanded=$(
                { sed -n '1,/^#endif$/p' "$source"; echo 'CHD_STACK_UNOPTIMIZED fallback'; } |
                    "$REAL_CC" -E -P -U__clang__ -U__GNUC__ -x c -
            )
            printf '%s\n' "$expanded" | grep -qx '[[:space:]]*fallback[[:space:]]*'
            printf 'p.chi:1:chdu_f\t4096\tstatic\n' >> "$report"
            ;;
        late-frame) printf '%s:1:chdu_f.cold\t4096\tstatic\n' "$source" >> "$report" ;;
        compiler-error) echo 'retry diagnostic' >&2; exit 1 ;;
        warning) echo 'retry warning' >&2 ;;
        signal) kill -TERM "$PPID"; while :; do :; done ;;
    esac
    output=retry
    ;;
    */retry)
    test "$flags" = "$(cat first-flags)"
    if grep -q CHD_STACK_UNOPTIMIZED "$source"; then exit 1; fi
    grep -q '^static .*__attribute__((noinline)) void chdu_f(void) {$' "$source"
    grep -q '^static .*__attribute__((noinline)) void chdu_h(void) {$' "$source"
    grep -q '^static .*__attribute__((noinline)) void chdu_k(void) {$' "$source"
    printf 'p.chi:1:chdu_f.cold\t4096\tstatic\n' >> "$report"
    output=second
    ;;
    *)
    cp "$source" original.c
    printf '%s\n' "$flags" > first-flags
    grep -q '^static __attribute__((used)) void chdu_f(void) {$' "$source"
    grep -q '^static __attribute__((used)) void chdu_h(void) {$' "$source"
    grep -q '^static __attribute__((used)) void chdu_k(void) {$' "$source"
    case "$RETRY" in
        external-only) printf 'p.chi:4:chdu_ext\t16385\tstatic\n' >> "$report" ;;
        unknown) printf 'p.chi:4:chd_fake\t0\tstatic\n' >> "$report" ;;
        unknown-copy) printf 'p.chi:4:chd_fake.cold.1\t0\tstatic\n' >> "$report" ;;
        *) printf 'p.chi:1:chdu_f.constprop.0\t4096\tdynamic,bounded\np.chi:2:chdu_h\t32\tdynamic\n' >> "$report" ;;
    esac
    output=initial
    ;;
esac
printf '#!/bin/sh\necho %s\n' "$output" > "$2"
chmod 755 "$2"
`

func setupStackRetry(t *testing.T) string {
	t.Helper()
	cache := setupResults(t)
	testFile(t, "p.chi", "extern \"external\" fn ext()\n\nfn f() {}\n\nfn h() {}\n\nfn k() {}\n\nfn main() {}\n", 0600)
	testFile(t, os.Getenv("CC"), stackRetryCC, 0700)
	t.Setenv("RETRY", "success")
	t.Setenv("WANT_SANITIZE", "no")
	t.Setenv("TMPDIR", t.TempDir())
	return cache
}

func TestStackRetryStoredResult(t *testing.T) {
	cache := setupStackRetry(t)
	buildResult(t, "first")
	resultEntries(t, cache, 1)
	buildResult(t, "second")
	requireFileContents(t, "calls", "xxx")
	original, err := os.ReadFile("original.c")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		requireFileContents(t, name+".c", string(original))
		out, err := exec.Command("./" + name).CombinedOutput()
		if err != nil || string(out) != "retry\n" {
			t.Fatalf("%s ran with %v and output %q, want retry executable", name, err, out)
		}
	}
}

func TestStackRetryOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, diagnostic, calls string
		exit                    int
	}{
		{"late-frame", "internal error: C stack frames for chdu_f exceed their limit", "xxx", 3},
		{"unsupported-compiler", "internal error: C stack frames for chdu_f exceed their limit", "xxx", 3},
		{"compiler-error", "retry diagnostic", "xxx", 2},
		{"warning", "retry warning", "xxx", 0},
		{"signal", "", "xxx", 143},
		{"external-only", "internal error: C stack frame for chdu_ext exceeds its limit", "x", 3},
		{"unknown", "internal error: unknown C stack usage symbol chd_fake", "x", 3},
		{"unknown-copy", "internal error: unknown C stack usage symbol chd_fake.cold.1", "x", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REAL_CC", compilerName())
			cache := setupStackRetry(t)
			t.Setenv("RETRY", tc.name)
			flags := []string{"build", "p.chi", "-o", "out", "--emit-c", "out.c"}
			if tc.name == "late-frame" {
				t.Setenv("WANT_SANITIZE", "yes")
				flags = append(flags, "--sanitize")
			}
			var stderr bytes.Buffer
			if code := run(flags, &stderr); code != tc.exit || !strings.Contains(stderr.String(), tc.diagnostic) {
				t.Fatalf("exit = %d, stderr = %q, want %d and %q", code, &stderr, tc.exit, tc.diagnostic)
			}
			requireFileContents(t, "calls", tc.calls)
			original, err := os.ReadFile("original.c")
			if err != nil {
				t.Fatal(err)
			}
			requireFileContents(t, "out.c", string(original))
			if tc.exit != 0 {
				checkAbsent(t, "out")
			}
			resultEntries(t, cache, 0)
			entries, err := os.ReadDir(os.Getenv("TMPDIR"))
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary files after retry: %v, %v", entries, err)
			}
		})
	}
}

// Rule 11.8. LTO reports cannot fail the check or supply a missing frame.
func TestStackLinkReports(t *testing.T) {
	for _, tc := range []struct {
		name, link, suffix, linked string
		want                       int
	}{
		{"gcc-report", "x.o", "-program.su", "foreign", 0},
		{"output-report", "x.a", ".su", "foreign", 0},
		{"overwritten-output-report", "x.o", ".su", "add2", 0},
		{"missing-generated-report", "x.o", "", "chdu_main", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupResults(t)
			testFile(t, tc.link, "", 0600)
			t.Setenv("OWN", tc.suffix)
			t.Setenv("LINKED", tc.linked)
			testFile(t, os.Getenv("CC"), `#!/bin/sh
set -eu
if [ "$1" = --version ]; then echo 'cc (GCC) 15.2'; exit 0; fi
while [ "$1" != -o ]; do
    case "$1" in
        -c) compile_only=yes ;;
        */program.c) generated=yes ;;
    esac
    shift
done
base=${2%.o}
if [ "${generated:-no}" = yes ] && [ -n "$OWN" ]; then
    printf 'p.chi:1:5:chdu_main\t8\tstatic\n' > "$base$OWN"
fi
if [ "${compile_only:-no}" = yes ]; then
    : > "$2"
    exit 0
fi
printf x >> final-link-calls
printf 'x.c:1:5:%s\t8\tstatic\n' "$LINKED" > "$2.ltrans0.ltrans.su"
if [ "$LINKED" = add2 ]; then
    printf 'x.c:1:5:add2\t8\tstatic\n' > "$2.su"
fi
echo program > "$2"
chmod 755 "$2"
`, 0700)
			var stderr bytes.Buffer
			code := run([]string{"build", "p.chi", "-o", "out", "--link", tc.link}, &stderr)
			if code != tc.want || code == 3 && !strings.Contains(stderr.String(), "missing C stack usage report for chdu_main") {
				t.Fatalf("exit %d, stderr %q", code, &stderr)
			}
			if tc.want == 0 {
				requireFileContents(t, "final-link-calls", "x")
			} else {
				checkAbsent(t, "final-link-calls")
			}
		})
	}
}

// Rule 11.8. Clang's LTO stack report can use the executable's report name.
func TestStackLinkClangLTO(t *testing.T) {
	cc, err := exec.LookPath("clang")
	if err != nil {
		t.Skipf("Clang is unavailable for the LTO test: %v", err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("CC", cc)
	testFile(t, "e.c", "#include <stdint.h>\nint32_t add2(int32_t a, int32_t b) { return a + b; }\n", 0600)
	if out, err := exec.Command(cc, "-O2", "-flto", "-c", "e.c", "-o", "e.o").CombinedOutput(); err != nil {
		t.Skipf("Clang cannot compile an LTO object: %v\n%s", err, out)
	}
	testFile(t, "probe.c", "#include <stdint.h>\nint32_t add2(int32_t, int32_t);\nint main(void) { return add2(19, 23) != 42; }\n", 0600)
	if out, err := exec.Command(cc, "-fstack-usage", "probe.c", "e.o", "-o", "probe").CombinedOutput(); err != nil {
		t.Skipf("Clang cannot link an LTO object with ordinary C and -fstack-usage: %v\n%s", err, out)
	}
	testFile(t, "m.chi", `extern "add2" fn add2(a: i32, b: i32) -> i32

fn main() {
    print(add2(19, 23))
}
`, 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", "m.chi", "-o", "out", "--link", "e.o"}, &stderr); code != 0 {
		t.Fatalf("build exited %d: %s", code, &stderr)
	}
	if out, err := exec.Command("./out").CombinedOutput(); err != nil || string(out) != "42\n" {
		t.Fatalf("run = %v, output = %q, want 42", err, out)
	}
}

// Rule 11.8. The driver may write its input path verbatim in every record.
func TestStackReportTempDir(t *testing.T) {
	for _, name := range []string{"a\nb", "a\tb", "a:1:foreign\t8\tstatic\nb"} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			testFile(t, "p.chi", "fn main() {}\n", 0600)
			dir := filepath.Join(t.TempDir(), name)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			flags := []string{"build", "p.chi", "-o", "out", "--no-cache"}
			t.Run("real", func(t *testing.T) {
				t.Setenv("TMPDIR", dir)
				var stderr bytes.Buffer
				if code := run(flags, &stderr); code != 0 {
					t.Fatalf("exit %d, stderr %q", code, &stderr)
				}
			})
			t.Run("oversized", func(t *testing.T) {
				setupStackRetry(t)
				t.Setenv("TMPDIR", dir)
				t.Setenv("RETRY", "late-frame")
				var stderr bytes.Buffer
				if code := run(flags, &stderr); code != 3 || !strings.Contains(stderr.String(), "adding chdu_f.cold") {
					t.Fatalf("exit %d, stderr %q", code, &stderr)
				}
				checkAbsent(t, "out")
			})
		})
	}
}

// Rule 14.9. Never proceed with only the flags common to both families.
func TestStackCompilerProbeFailure(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"unknown", "echo 'unrecognized driver'", "cannot identify C compiler"},
		{"failed", "echo 'probe stdout'; echo 'probe stderr' >&2; exit 1", "probe stdout\nprobe stderr\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupResults(t)
			testFile(t, os.Getenv("CC"), "#!/bin/sh\n"+tc.script+"\n", 0700)
			var stderr bytes.Buffer
			if code := run([]string{"build", "p.chi", "-o", "out"}, &stderr); code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, stderr %q", code, &stderr)
			}
		})
	}
}

// Rule 14.9. Check both compiler families and supported architectures.
// 14.9 and 14.10. Check the full compile flags for external and generated C.
func TestStackCompilerFlags(t *testing.T) {
	llvmFlags := []string{"-mllvm", "-inline-threshold=25", "-mllvm", "-hotcoldsplit-threshold=1000000"}
	for _, tc := range []struct {
		version string
		family  cCompilerFamily
		flags   []string
	}{
		{"cc (GCC) 15.1.0", gccCompiler, []string{"-fno-partial-inlining", "-fno-ipa-icf"}},
		{"cc (Debian 14.2.0) 14.2.0\nCopyright (C) Free Software Foundation, Inc.", gccCompiler, []string{"-fno-partial-inlining", "-fno-ipa-icf"}},
		{"Apple clang version 21.0.0", clangCompiler, []string{"-mno-outline"}},
		{"wrapper banner\nApple clang version 21.0.0", clangCompiler, []string{"-mno-outline"}},
		{"clang version 20.1.0", clangCompiler, []string{"-mno-outline"}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("BANNER", tc.version)
			cc := testFile(t, filepath.Join(dir, "cc"), `#!/bin/sh
test "$#" = 1 && test "$1" = --version || exit 1
printf '%s\n' "$BANNER"
`, 0700)
			family, code, err := interrupts(nil).cCompilerFamily(cc, dir, io.Discard)
			if family != tc.family || code != 0 || err != nil {
				t.Fatalf("compiler family = %v, exit = %d, err = %v", family, code, err)
			}
			for _, arch := range []string{"arm64", "amd64"} {
				for _, sanitize := range []bool{false, true} {
					linkFlags := slices.Grow(cCompilerFlags(sanitize, family, arch), len(llvmFlags))
					wantFlags := strings.Fields("-std=c11 -O2 -fwrapv -fno-strict-aliasing -ffp-contract=off -fno-optimize-sibling-calls -fno-finite-loops -fstack-usage -pthread")
					if arch == "amd64" {
						wantFlags = append(wantFlags, "-mno-red-zone")
					}
					if runtime.GOOS == "linux" {
						wantFlags = append(wantFlags, "-fstack-clash-protection")
					}
					if family == gccCompiler || arch == "arm64" {
						wantFlags = append(wantFlags, tc.flags...)
					}
					if sanitize {
						wantFlags = append(wantFlags, "-fsanitize=undefined,float-cast-overflow", "-fno-sanitize-recover=all")
					}
					if !slices.Equal(linkFlags, wantFlags) {
						t.Errorf("%s sanitize=%t: C compiler flags = %v, want %v", arch, sanitize, linkFlags, wantFlags)
					}
					flags := generatedCFlags(linkFlags, family)
					linkArgs := append(linkFlags, "-c", "link.c")
					var wantLLVM []string
					if family == clangCompiler {
						wantLLVM = llvmFlags
					}
					if want := append(slices.Clone(linkFlags), wantLLVM...); !slices.Equal(flags, want) {
						t.Errorf("%s sanitize=%t: generated C flags = %v, want %v", arch, sanitize, flags, want)
					}
					for _, flag := range []string{"-mllvm", "-inline-threshold=25", "-hotcoldsplit-threshold=1000000"} {
						if slices.Contains(linkArgs, flag) {
							t.Errorf("%s sanitize=%t: unexpected %s in link arguments %v", arch, sanitize, flag, linkArgs)
						}
					}
				}
			}
		})
	}
}

// 14.9. The link invocation adds the library and platform stack flag.
func TestLinkCompilerFlags(t *testing.T) {
	dir := t.TempDir()
	cc := testFile(t, filepath.Join(dir, "cc"), "#!/bin/sh\nprintf '%s\\n' \"$@\"\n", 0700)
	program, exe := filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	var out bytes.Buffer
	code, err := interrupts(nil).linkC(cc, program, exe, &out, nil, []string{"extra.o"})
	want := []string{program, "extra.o", "-o", exe, "-lm"}
	if runtime.GOOS == "darwin" {
		want = append([]string{"-Wl,-stack_size,0x14800000"}, want...)
	}
	if code != 0 || err != nil || out.String() != strings.Join(want, "\n")+"\n" {
		t.Fatalf("link exited %d (%v), arguments %q, want %v", code, err, &out, want)
	}
}

// Rule 14.9. A linked C file gets its own flags, and each generated C
// compilation in the retry sequence gets both LLVM thresholds.
func TestStackRetryLinkFlags(t *testing.T) {
	setupStackRetry(t)
	buildResult(t, "linked", "--link", "link.c")
	requireFileContents(t, "link-calls", "x")
	requireFileContents(t, "calls", "xxx")
	requireFileContents(t, "final-link-calls", "x")
	if out, err := exec.Command("./linked").CombinedOutput(); err != nil || string(out) != "retry\n" {
		t.Fatalf("run = %v, output = %q, want retry executable", err, out)
	}
}

// Rule 11.8. An oversized generated frame still fails a build with --link.
func TestStackRetryLinkOversized(t *testing.T) {
	setupStackRetry(t)
	t.Setenv("RETRY", "late-frame")
	var stderr bytes.Buffer
	code := run([]string{"build", "p.chi", "-o", "out", "--link", "link.c"}, &stderr)
	if code != 3 || !strings.Contains(stderr.String(), "internal error: C stack frames for chdu_f exceed their limit (adding chdu_f.cold") {
		t.Fatalf("exit %d, stderr %q", code, &stderr)
	}
	requireFileContents(t, "calls", "xxx")
	requireFileContents(t, "link-calls", "x")
	checkAbsent(t, "final-link-calls")
	checkAbsent(t, "out")
}

// Rules 12.9 and 14.9. Images built before either threshold was added must miss the cache.
func TestStackThresholdFlagsStoredResult(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"before-inline-limit", nil},
		{"before-cold-split-limit", []string{"-mllvm", "-inline-threshold=25"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := setupResults(t)
			buildResult(t, "first", "--no-cache")
			flags := append(cCompilerFlags(false, clangCompiler, runtime.GOARCH), tc.flags...)
			tools := buildTools{os.Getenv("CC"), runningCompiler, runtime.GOOS + "/" + runtime.GOARCH, flags}
			oldKey, ok := tools.buildKey(options{}, "first.c", processStart)
			if !ok {
				t.Fatal("old flag list was ineligible for a stored result")
			}
			oldKey.publish(oldKey.capture("first"), nil)
			resultEntries(t, cache, 1)
			buildResult(t, "second")
			requireFileContents(t, "calls", "xx")
			resultEntries(t, cache, 2)
		})
	}
}

func TestStackFlagsStoredResult(t *testing.T) {
	cache := setupResults(t)
	// Hold the driver's file and environment constant while its version
	// answer changes. The two flag sets must have distinct result keys.
	testFile(t, os.Getenv("CC"), strings.Replace(fixtureCC, `echo "clang version fixture"`, "cat banner", 1), 0700)
	testFile(t, "banner", "Apple clang version 21.0.0\n", 0600)
	buildResult(t, "clang")
	clangResult := resultEntries(t, cache, 1)[0]
	testFile(t, "banner", "cc (GCC) 15.1.0\n", 0600)
	buildResult(t, "gcc")
	resultEntries(t, cache, 2)
	testFile(t, "banner", "Apple clang version 21.0.0\n", 0600)
	buildResult(t, "clang-again")
	requireFileContents(t, "calls", "xx")
	if _, err := os.Stat(clangResult); err != nil {
		t.Fatal(err)
	}
}

func buildStackRetryWithColumns(t *testing.T, failAttempt, failSymbol string) (int, string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("FAIL_ATTEMPT", failAttempt)
	t.Setenv("FAIL_SYMBOL", failSymbol)
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("CC", testFile(t, "./cc", `#!/bin/sh
set -eu
if [ "$1" = --version ]; then exec "$REAL_CC" "$@"; fi
"$REAL_CC" "$@"
generated=no
while [ "$1" != -o ]; do
    case "$1" in */program.c) generated=yes ;; esac
    shift
done
if [ "$generated" = no ]; then exit 0; fi
printf x >> calls
case "$TMPDIR" in
    */retry/retry) attempt=third ;;
    */retry) attempt=second ;;
    *) attempt=first ;;
esac
if [ "$attempt" = first ] || [ -n "$FAIL_ATTEMPT" ]; then
    printf 'p.chi:1:chdu_main\t8192\tstatic\n' >> "${2%.o}.su"
fi
if [ "$attempt" = "$FAIL_ATTEMPT" ]; then
    printf 'p.chi:1:%s\t16385\tstatic\n' "$FAIL_SYMBOL" >> "${2%.o}.su"
fi
`, 0700))
	testFile(t, "ext.c", "#warning external warning\nint external(void) { return 42; }\n", 0600)
	testFile(t, "p.chi", `extern "external" fn zext() -> i32

struct Tile {
    kind: u8
    links: [4]i32
}

fn main() {
    arena work(128) {
        var tiles: soa []Tile = alloc_zeroed(mut work, 3)
        tiles[0].kind = 1
        tiles[0].links[1] = zext()
        tiles[2] = copy(tiles[0])
        print(tiles[2].links[1])
    }
}
`, 0600)
	var stderr bytes.Buffer
	code := run([]string{"build", "p.chi", "-o", "out", "--no-cache", "--link", "ext.c"}, &stderr)
	return code, stderr.String()
}

// Rule 11.8. A failing column helper or external wrapper ends the build even
// when main fails too. Failures are sorted by name: one stands before main and
// the other after it.
func TestStackRetryOtherFailure(t *testing.T) {
	for _, symbol := range []string{"chd_cols_0_read", "chdu_zext"} {
		for _, tc := range []struct{ attempt, calls string }{
			{"first", "x"},
			{"second", "xx"},
			{"third", "xxx"},
		} {
			t.Run(symbol+"/"+tc.attempt, func(t *testing.T) {
				code, stderr := buildStackRetryWithColumns(t, tc.attempt, symbol)
				if code != 3 || !strings.Contains(stderr, "internal error: C stack frame") || !strings.Contains(stderr, " for "+symbol+" exceed") {
					t.Errorf("exit = %d, stderr = %q, want 3 and a failure of %s", code, stderr, symbol)
				}
				requireFileContents(t, "calls", tc.calls)
			})
		}
	}
}

// Rules 14.7 and 21.8. Force a retry on main while using the real compiler to build and link.
func TestStackRetryReusesLinkObject(t *testing.T) {
	code, stderr := buildStackRetryWithColumns(t, "", "")
	if code != 0 {
		t.Fatalf("build exited %d: %s", code, stderr)
	}
	requireFileContents(t, "calls", "xx")
	warnings := 0
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, "warning:") && strings.Contains(line, "external warning") {
			warnings++
		}
	}
	if warnings != 1 {
		t.Errorf("got %d external warnings, want 1:\n%s", warnings, stderr)
	}
	out, err := exec.Command("./out").CombinedOutput()
	if err != nil || string(out) != "42\n" {
		t.Fatalf("run = %v, output = %q, want 42", err, out)
	}
}

// Rules 11.3 and 14.7. Compare the emitted program with and without
// inlining, including an edge in the recursive cycle.
func TestStackInliningAndStop(t *testing.T) {
	const source = `fn hop(n: i64) {
    descend(n)
}

fn descend(n: i64) {
    if n <= 2 {
        print(n)
    }
    hop(n - 1)
}

fn main() {
    descend(114716)
}
`
	dir := t.TempDir()
	c := filepath.Join(dir, "first.c")
	cc := compilerName()
	t.Setenv("REAL_CC", cc)
	t.Setenv("CC", testFile(t, filepath.Join(dir, "cc"), `#!/bin/sh
case "$TMPDIR" in */retry) echo "unexpected retry"; exit 1 ;; esac
exec "$REAL_CC" "$@"
`, 0700))
	_, path := buildProgram(t, source, "--emit-c", c, "--no-cache")
	signals := interrupts(nil)
	family, _, err := signals.cCompilerFamily(cc, dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// Without the lower limit of 14.9, so that Clang inlines an edge here.
	args := cCompilerFlags(false, family, runtime.GOARCH)
	noinline := filepath.Join(dir, "second.c")
	var discarded bytes.Buffer
	costs, diagnostic, err := sourceToC(options{source: path, virtualClock: true}, []byte(source), func() (io.Writer, error) {
		return &discarded, nil
	})
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	if err := writeStackRetry(c, noinline, costs, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file string
		inlined    bool
	}{{"inlined", c, true}, {"noinline", noinline, false}} {
		t.Run(tc.name, func(t *testing.T) {
			assembly := filepath.Join(dir, tc.name+".s")
			if output, err := exec.Command(cc, append(args, "-S", tc.file, "-o", assembly)...).CombinedOutput(); err != nil {
				t.Fatalf("assembly: %v: %s", err, output)
			}
			data, err := os.ReadFile(assembly)
			if err != nil {
				t.Fatal(err)
			}
			calls := func(from, to string) bool {
				label := regexp.MustCompile(`(?m)^_?chdu_` + from + `:[^\n]*\n`).FindIndex(data)
				if label == nil {
					t.Fatalf("missing %s assembly definition", from)
				}
				body, _, ok := strings.Cut(string(data[label[1]:]), ".cfi_endproc")
				if !ok {
					t.Fatalf("missing end of %s assembly definition", from)
				}
				call := regexp.MustCompile(`(?m)^\s*(?:bl|callq?)\s+_?chdu_` + to + `(?:[.\s]|$)`)
				return call.MatchString(body)
			}
			if bothCalls := calls("hop", "descend") && calls("descend", "hop"); bothCalls == tc.inlined {
				t.Fatalf("expected both recursive edges to have calls = %t", !tc.inlined)
			}
			image := filepath.Join(dir, tc.name)
			var stderr bytes.Buffer
			if _, err := signals.linkC(cc, tc.file, image, &stderr, args, nil); err != nil {
				t.Fatalf("compile: %v: %s", err, &stderr)
			}
			stderr.Reset()
			cmd := exec.Command(image)
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			checkExit(t, err, 101)
			if string(out) != "2\n1\n" {
				t.Errorf("stdout = %q", out)
			}
			if want := "stop[R0401] " + path + ":9:5: stack budget exceeded\n"; stderr.String() != want {
				t.Errorf("stderr = %q, want %q", &stderr, want)
			}
		})
	}
}
