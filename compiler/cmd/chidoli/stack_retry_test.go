package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
        unsupported-compiler)
            expanded=$(
                { sed -n '1,/^#endif$/p' "$source"; echo 'CHD_STACK_UNOPTIMIZED fallback'; } |
                    "$REAL_CC" -E -P -U__clang__ -U__GNUC__ -x c -
            )
            printf '%s\n' "$expanded" | grep -qx '[[:space:]]*fallback[[:space:]]*'
            printf 'p.chi:1:chdu_f\t4096\tstatic\n' >> "$report"
            ;;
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
		{"unsupported-compiler", "internal error: C stack frame for chdu_f exceeds its limit", "xx", 3},
		{"compiler-error", "retry diagnostic", "xx", 2},
		{"warning", "retry warning", "xx", 0},
		{"signal", "", "xx", 143},
		{"external-only", "internal error: C stack frame for chdu_ext exceeds its limit", "x", 3},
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

// Rules 14.7 and 21.8. Force a retry on a user function and column helpers
// while using the real compiler to build and link.
func TestStackRetryReusesLinkObject(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("CC", testFile(t, "./cc", `#!/bin/sh
set -eu
"$REAL_CC" "$@"
for arg do
    if [ "$arg" = -c ]; then exit 0; fi
done
case "$TMPDIR" in
    */retry) ;;
    *) printf 'p.chi:1:%s\t8192\tstatic\n' chdu_main chd_cols_0_offset chd_cols_0_read chd_cols_0_write > "$TMPDIR/forced.su" ;;
esac
`, 0700))
	testFile(t, "ext.c", "#warning external warning\nint external(void) { return 42; }\n", 0600)
	testFile(t, "p.chi", `extern "external" fn ext() -> i32

struct Tile {
    kind: u8
    links: [2]i32
}

fn main() {
    arena work(64) {
        var tiles: soa []Tile = alloc_zeroed(mut work, 3)
        tiles[0].kind = 1
        tiles[0].links[1] = ext()
        tiles[2] = copy(tiles[0])
        print(tiles[2].links[1])
    }
}
`, 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", "p.chi", "-o", "out", "--no-cache", "--link", "ext.c"}, &stderr); code != 0 {
		t.Fatalf("build exited %d: %s", code, &stderr)
	}
	warnings := 0
	for _, line := range strings.Split(stderr.String(), "\n") {
		if strings.Contains(line, "warning:") && strings.Contains(line, "external warning") {
			warnings++
		}
	}
	if warnings != 1 {
		t.Errorf("got %d external warnings, want 1:\n%s", warnings, &stderr)
	}
	out, err := exec.Command("./out").CombinedOutput()
	if err != nil || string(out) != "42\n" {
		t.Fatalf("run = %v, output = %q, want 42", err, out)
	}
}
