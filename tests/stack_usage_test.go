package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// makeStackUsageCC writes a stand-in C compiler script in dir that invokes
// realCC and then modifies any -fstack-usage (.su) report according to mode.
// When -fstack-usage is passed and a .su file is found, it appends a line to
// seenFile so the test can confirm the stand-in intercepted the report.
func makeStackUsageCC(t *testing.T, dir, realCC, mode, seenFile string) string {
	t.Helper()
	wrapper := filepath.Join(dir, "cc-wrapper.sh")
	quote := func(s string) string {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	script := fmt.Sprintf(`#!/bin/sh
set -eu
REAL_CC=%s
MODE=%s
SEEN=%s

"$REAL_CC" "$@"

has_su=0
out=""
prev=""
for arg in "$@"; do
    case "$arg" in
        -fstack-usage) has_su=1 ;;
        -o?*) out="${arg#-o}" ;;
    esac
    if [ "$prev" = "-o" ]; then
        out="$arg"
    fi
    prev="$arg"
done

if [ "$has_su" -eq 0 ]; then
    exit 0
fi

if [ -n "$out" ]; then
    su_dir=$(dirname "$out")
else
    su_dir="."
fi

tab=$(printf '\t')
for su in "$su_dir"/*.su; do
    [ -f "$su" ] || continue
    printf '%%s\n' "$su" >> "$SEEN"
    if [ "$MODE" = "pass" ]; then
        continue
    fi
    tmp="$su.tmp.$$"
    : > "$tmp"
    while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in
            *:chdu_main"$tab"*)
                prefix="${line%%%%"$tab"*}"
                case "$MODE" in
                    at_limit)
                        printf '%%s\t1040\tstatic\n' "$prefix" >> "$tmp"
                        ;;
                    over_limit)
                        printf '%%s\t1041\tstatic\n' "$prefix" >> "$tmp"
                        ;;
                    copy_over_limit)
                        printf '%%s\t512\tstatic\n' "$prefix" >> "$tmp"
                        printf '%%s.part.0\t513\tstatic\n' "$prefix" >> "$tmp"
                        ;;
                    copy_without_exact)
                        printf '%%s.part.0\t16\tstatic\n' "$prefix" >> "$tmp"
                        ;;
                    dynamic_bounded)
                        printf '%%s\t64\tdynamic,bounded\n' "$prefix" >> "$tmp"
                        ;;
                    dynamic_unbounded)
                        printf '%%s\t64\tdynamic\n' "$prefix" >> "$tmp"
                        ;;
                    missing_report)
                        ;;
                    *)
                        printf '%%s\n' "$line" >> "$tmp"
                        ;;
                esac
                ;;
            *:chdu_main.*"$tab"*)
                case "$MODE" in
                    at_limit|over_limit|copy_over_limit|copy_without_exact|dynamic_bounded|missing_report)
                        ;;
                    *)
                        printf '%%s\n' "$line" >> "$tmp"
                        ;;
                esac
                ;;
            *)
                printf '%%s\n' "$line" >> "$tmp"
                ;;
        esac
    done < "$su"
    if [ "$MODE" = "unknown_name" ]; then
        printf 'fake.c:1:1:bogus_stack_fn\t16\tstatic\n' >> "$tmp"
    fi
    mv "$tmp" "$su"
done
`, quote(realCC), quote(mode), quote(seenFile))

	syscall.ForkLock.RLock()
	err := os.WriteFile(wrapper, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("writing cc wrapper: %v", err)
	}
	return wrapper
}

// TestCompilerStackUsageReports checks rule 11.8 (and 12.2, 12.3): the compiler
// checks the C compiler's -fstack-usage reports, fails with exit code 3 and
// leaves no output executable behind when a report breaks 11.8, and succeeds
// when the report passes 11.8. Not tested here are the later compilations of
// point 3 and the limit of point 2 for the functions for columns.
//
// Frame cost of cliValidProgram's main ("fn main() { print(42) }") by rule 11.3:
//   - base:                256
//   - parameters / result:   0
//   - locals / arenas:       0
//   - print(42) call:        0 (built-in with no result type)
//   - literal 42 (i64):      8 (rule 5.5)
//     cost(main) = 264.
//
// Limit by rule 11.8 point 1: 4 * cost(main) = 1,056 bytes, with 16 bytes added
// to each report of chdu_main (and its chdu_main.* copies):
//   - single report of 1,040 bytes: 1,040 + 16 = 1,056 <= 1,056 (passes)
//   - single report of 1,041 bytes: 1,041 + 16 = 1,057 >  1,056 (fails)
//   - chdu_main (512) + chdu_main.part.0 (513):
//     each alone is <= 1,056, and 512 + 513 + 16 = 1,041 <= 1,056,
//     but (512 + 16) + (513 + 16) = 1,057 > 1,056 (fails)
func TestCompilerStackUsageReports(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("stack-usage stand-in test runs on macOS and Linux only")
	}

	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})

	realCC := os.Getenv("CC")
	if realCC == "" {
		realCC = "clang"
	}

	// Rule 11.8: valid -fstack-usage reports build and run.
	for _, tc := range []struct {
		name string
		mode string
	}{
		{"rule_11_8/unchanged_builds_and_runs", "pass"},
		{"rule_11_8/at_limit_builds_and_runs", "at_limit"},
		{"rule_11_8/dynamic_bounded_builds_and_runs", "dynamic_bounded"},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
			seen := filepath.Join(dir, "seen.txt")
			cc := makeStackUsageCC(t, dir, realCC, tc.mode, seen)

			res := runner.execCmdEnv(dir, []string{"CC=" + cc}, runner.bin, "build", "app.chi", "-o", "app", "--no-cache")
			if err := runner.checkBuildOK(res, "build", "app.chi"); err != nil {
				t.Fatal(err)
			}
			if !fileExists(seen) {
				t.Fatal("stand-in CC did not observe any -fstack-usage (.su) report")
			}
			exePath := filepath.Join(dir, "app")
			if !fileExists(exePath) {
				t.Fatal("expected built executable to exist")
			}
			runRes := runner.execCmd(dir, exePath)
			if err := runner.checkExecOK(runRes, 0, "run", nil); err != nil {
				t.Fatal(err)
			}
			if runRes.stdout != "42\n" || runRes.stderr != "" {
				t.Fatalf("unexpected run output: stdout=%q stderr=%q", runRes.stdout, runRes.stderr)
			}
		})
	}

	// Rule 11.8, 12.2, 12.3: invalid -fstack-usage reports fail with exit 3,
	// empty stdout, non-empty stderr, and leave no output program behind.
	for _, tc := range []struct {
		name string
		mode string
	}{
		{"rule_11_8/over_limit", "over_limit"},
		{"rule_11_8/copy_over_limit", "copy_over_limit"},
		{"rule_11_8/copy_without_exact", "copy_without_exact"},
		{"rule_11_8/dynamic_unbounded", "dynamic_unbounded"},
		{"rule_11_8/missing_report", "missing_report"},
		{"rule_11_8/unknown_name", "unknown_name"},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
			seen := filepath.Join(dir, "seen.txt")
			cc := makeStackUsageCC(t, dir, realCC, tc.mode, seen)

			res := runner.execCmdEnv(dir, []string{"CC=" + cc}, runner.bin, "build", "app.chi", "-o", "app", "--no-cache")
			if err := runner.checkExecOK(res, 3, "build", nil); err != nil {
				t.Fatal(err)
			}
			if !fileExists(seen) {
				t.Fatal("stand-in CC did not observe any -fstack-usage (.su) report")
			}
			if res.stdout != "" {
				t.Fatalf("expected empty stdout on internal error, got %q", res.stdout)
			}
			if strings.TrimSpace(res.stderr) == "" {
				t.Fatal("expected non-empty stderr on internal error")
			}
			if fileExists(filepath.Join(dir, "app")) {
				t.Fatal("output executable was left behind after failed stack-usage check")
			}
		})
	}
}
