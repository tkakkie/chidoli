package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBuildPeakMemory(t *testing.T) {
	// This input stresses generated C size, one of the cases covered by rule 12.6.
	// Each assignment contributes 403 tokens, for 989,665 in the program.
	line := "    a = 1" + strings.Repeat(" / a", 200) + "\n"
	body := "    var a: i64 = 1\n" + strings.Repeat(line, 100) + "}\n\n"
	var source strings.Builder
	for i := range 24 {
		fmt.Fprintf(&source, "fn work%d() {\n", i)
		source.WriteString(body)
	}
	source.WriteString("fn main() {\n    var a: i64 = 1\n")
	source.WriteString(strings.Repeat(line, 55))
	source.WriteString("}\n")
	checkBuildPeakMemory(t, source.String(), 700)
}

func TestSingleDivisionChainPeakMemory(t *testing.T) {
	// Leave room for the statements around the 999,960 operator/operand tokens.
	source := "fn main() {\n    var a: i64 = 1\n    a = 1" +
		strings.Repeat(" / a", 499_980) + "\n    print(a)\n}\n"
	checkBuildPeakMemory(t, source, 750)
}

// 12.6 and 13.3. Every individual array fits, but the file names
// 16,777,216 columns. Checking the limit needs no per-column storage.
func TestColumnLimitPeakMemory(t *testing.T) {
	if runPeakMemoryInTestProcess(t) {
		return
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "chidoli")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build chidoli: %v\n%s", err, out)
	}
	var source strings.Builder
	source.WriteString(columnLimitStruct(1024))
	source.WriteString("fn g0(\n")
	for i := 1; i <= 16_384; i++ {
		fmt.Fprintf(&source, "    p%d: ref soa [%d]T0,\n", i, i)
	}
	source.WriteString(") {}\n\nfn main() {}\n")
	path := filepath.Join(dir, "source.chi")
	if err := os.WriteFile(path, []byte(source.String()), 0600); err != nil {
		t.Fatal(err)
	}
	// Plain check keeps the regression test safe even without the limit.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "check", path)
	cmd.Env = append(os.Environ(), "GOGC=100", "GOMEMLIMIT=off")
	out, err := cmd.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	want := fmt.Sprintf("error[E9001] %s:1285:15: column array types exceed 262,144 columns\n", path)
	if !ok || exit.ExitCode() != 1 || string(out) != want {
		t.Fatalf("check: %v\n%s\nwant %s", err, out, want)
	}
	checkPeakMemory(t, cmd.ProcessState, 128)
}

// 12.6 and 24.6. Many calls share one wide list of type arguments.
func TestWideGenericCallsPeakMemory(t *testing.T) {
	names := make([]string, 64)
	for i := range names {
		names[i] = fmt.Sprintf("A%d", i)
	}
	params := strings.Join(names, ", ")
	source := "struct Big[" + params + "] {\n    n: u8\n}\n\n" +
		"fn f[" + params + "](x: ref Big[" + params + "]) {}\n\n" +
		"fn g[T](x: ref Big[" + strings.Repeat("T, ", 63) + "T]) {\n" +
		strings.Repeat("    f(x)\n", 249_600) + "}\n\nfn main() {}\n"
	checkBuildPeakMemory(t, source, 700)
}

// 12.6 and 21.2. A small source names exactly 262,144 columns.
// Long field names make buffering all C typedefs and assertions exceed the bound.
func TestColumnBuildPeakMemory(t *testing.T) {
	if runPeakMemoryInTestProcess(t) {
		return
	}
	var source strings.Builder
	source.WriteString("struct Row {\n")
	suffix := strings.Repeat("x", 240)
	for i := range 256 {
		fmt.Fprintf(&source, "    field_%d_%s: u8\n", i, suffix)
	}
	source.WriteString("}\n\nfn use(\n")
	for n := 1; n <= 1024; n++ {
		fmt.Fprintf(&source, "    p%d: ref soa [%d]Row,\n", n, n)
	}
	source.WriteString(") {}\n\nfn main() {}\n")
	checkBuildPeakMemory(t, source.String(), 128)
}

// Linux can include the launching process's RSS in the compiler's peak.
// Start these low-bound tests in a fresh process that runs just one test.
func runPeakMemoryInTestProcess(t *testing.T) bool {
	t.Helper()
	requirePeakMemory(t)
	const env = "CHIDOLI_PEAK_MEMORY_TEST"
	if os.Getenv(env) == t.Name() {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=5m")
	cmd.Env = append(os.Environ(), env+"="+t.Name())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("peak memory test process: %v\n%s", err, out)
	}
	t.Logf("%s", out)
	return true
}

func checkBuildPeakMemory(t *testing.T, source string, limitMiB int64) {
	t.Helper()
	requirePeakMemory(t)

	dir := t.TempDir()
	bin := filepath.Join(dir, "chidoli")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build chidoli: %v\n%s", err, out)
	}
	path := filepath.Join(dir, "source.chi")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}

	// The stub exits with a distinct status after seeing the generated file.
	// No executable or C stack report is needed because build stops here.
	cc := filepath.Join(dir, "stub-cc")
	const stub = `#!/bin/sh
if [ "$1" = --version ]; then echo "clang version fixture"; exit 0; fi
for arg do
    case "$arg" in
        *.c) [ -s "$arg" ] && exit 77 ;;
    esac
done
exit 1
`
	if err := os.WriteFile(cc, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "build", path, "-o", filepath.Join(dir, "program"))
	cmd.Env = append(os.Environ(), "CC="+cc, "GOGC=100", "GOMEMLIMIT=off")
	out, err := cmd.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 || string(out) != fmt.Sprintf("usage error: C compiler %q: exit status 77\n", cc) {
		t.Fatalf("build did not reach the C compiler stub: %v\n%s", err, out)
	}
	checkPeakMemory(t, cmd.ProcessState, limitMiB)
}

func requirePeakMemory(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping compiler peak-memory test")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("peak RSS units are known on macOS and Linux")
	}
}

func checkPeakMemory(t *testing.T, state *os.ProcessState, limitMiB int64) {
	t.Helper()
	usage := state.SysUsage().(*syscall.Rusage)
	peak := int64(usage.Maxrss)
	if runtime.GOOS == "linux" {
		// Linux reports KiB and macOS reports bytes. The figure of Linux is at
		// least the peak of the process that started the compiler.
		peak *= 1024
	}
	t.Logf("peak resident memory: %.1f MiB", float64(peak)/(1<<20))
	// Keep a margin below the 1 GiB allowed by rule 12.6.
	if peak <= 0 || peak >= limitMiB<<20 {
		t.Fatalf("peak resident memory = %d bytes, want a positive value below %d MiB", peak, limitMiB)
	}
}
