package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Rule 14.7. The optimizer can keep wider indices than Chidoli charges for.
func TestStackRetryPrograms(t *testing.T) {
	for _, tc := range []struct {
		name   string
		locals int
	}{{"indices", 0}, {"locals-and-two-slices", 1500}} {
		t.Run(tc.name, func(t *testing.T) {
			var source strings.Builder
			source.WriteString("struct E {\n    a: u8\n    b: u16\n    c: [21]u8\n}\n\n")
			source.WriteString("fn h(x: u8) {\n    print(x)\n}\n\nfn f(\n    s0: mut []E,\n")
			if tc.locals != 0 {
				source.WriteString("    s1: mut []i8,\n")
			}
			for i := range 250 {
				fmt.Fprintf(&source, "    j%d: u8,\n", i)
			}
			source.WriteString("    n: u8,\n) {\n")
			for i := range tc.locals {
				fmt.Fprintf(&source, "    let x%d = s1[%d]\n", i, i)
			}
			source.WriteString("    for k in 0..n {\n        h(k)\n")
			for i := range 250 {
				fmt.Fprintf(&source, "        s0[j%d].a = k\n", i)
			}
			for i := range tc.locals {
				fmt.Fprintf(&source, "        s1[%d] = x%d\n", tc.locals-1-i, i)
			}
			source.WriteString("    }\n}\n\nfn main() {\n    arena frame(1600) {\n")
			source.WriteString("        var s0: []E = alloc_zeroed(mut frame, 3)\n")
			if tc.locals != 0 {
				fmt.Fprintf(&source, "        var s1: []i8 = alloc_zeroed(mut frame, %d)\n", tc.locals)
			}
			source.WriteString("        f(\n            mut s0,\n")
			if tc.locals != 0 {
				source.WriteString("            mut s1,\n")
			}
			source.WriteString(strings.Repeat("            1,\n", 250))
			source.WriteString("            2,\n        )\n    }\n}\n")
			for _, flags := range [][]string{{"--no-cache"}, {"--sanitize"}} {
				runProgram(t, source.String(), "0\n1\n", "", flags...)
			}
		})
	}
}

// Rule 14.7. A bounded clone and an unbounded original both require a retry.
const stackRetryCC = `#!/bin/sh
set -eu
while [ "$1" != -o ]; do
    case "$1" in
        -fsanitize=*) sanitized=yes ;;
        *.c) source=$1 ;;
    esac
    shift
done
test "${sanitized:-no}" = "$WANT_SANITIZE"
test "${source%/*}" = "$TMPDIR"
printf x >> calls
report="$TMPDIR/program.su"
printf 'p.chi:1:chdu_f\t16\tstatic\np.chi:2:chdu_h\t16\tstatic\np.chi:3:chdu_main\t16\tstatic\n' > "$report"
printf 'p.chi:4:chdu_ext\t16384\tstatic\n' >> "$report"
if grep -q CHD_STACK_UNOPTIMIZED "$source"; then
    grep -q '^CHD_STACK_UNOPTIMIZED .* chdu_f(.*) {$' "$source"
    grep -q '^CHD_STACK_UNOPTIMIZED .* chdu_h(.*) {$' "$source"
    test "$(grep -c '^CHD_STACK_UNOPTIMIZED ' "$source")" = 2
    case "$RETRY" in
        late-frame) printf 'p.chi:3:chdu_main.cold\t4096\tstatic\n' >> "$report" ;;
        compiler-error) echo 'retry diagnostic' >&2; exit 1 ;;
        warning) echo 'retry warning' >&2 ;;
        signal) kill -TERM "$PPID"; while :; do :; done ;;
    esac
    output=retry
else
    cp "$source" original.c
    if [ "$RETRY" = external-only ]; then
        printf 'p.chi:4:chdu_ext\t16385\tstatic\n' >> "$report"
    else
        printf 'p.chi:1:chdu_f.constprop.0\t4096\tdynamic,bounded\np.chi:2:chdu_h\t32\tdynamic\n' >> "$report"
    fi
    output=initial
fi
printf '#!/bin/sh\necho %s\n' "$output" > "$2"
chmod 755 "$2"
`

func setupStackRetry(t *testing.T) string {
	t.Helper()
	cache := setupResults(t)
	testFile(t, "p.chi", "extern \"external\" fn ext()\n\nfn f() {}\n\nfn h() {}\n\nfn main() {}\n", 0600)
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
	requireFileContents(t, "calls", "xx")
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
		{"late-frame", "internal error: C stack frame for chdu_main.cold exceeds its limit", "xx", 3},
		{"compiler-error", "retry diagnostic", "xx", 2},
		{"warning", "retry warning", "xx", 0},
		{"signal", "", "xx", 143},
		{"external-only", "internal error: C stack frame for chdu_ext exceeds its limit", "x", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
