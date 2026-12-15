package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestBuildPeakMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping near-limit build")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("peak RSS units are known on macOS and Linux")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "chidoli")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build chidoli: %v\n%s", err, out)
	}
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
	path := filepath.Join(dir, "source.chi")
	if err := os.WriteFile(path, []byte(source.String()), 0600); err != nil {
		t.Fatal(err)
	}

	// The stub exits with a distinct status after seeing the generated file.
	// No executable or C stack report is needed because build stops here.
	cc := filepath.Join(dir, "stub-cc")
	const stub = `#!/bin/sh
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
	usage := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	peak := int64(usage.Maxrss)
	if runtime.GOOS == "linux" {
		// Linux reports at least the test process's own peak, which can only raise the figure.
		peak *= 1024
	}
	t.Logf("peak resident memory: %.1f MiB", float64(peak)/(1<<20))
	// Rule 12.6 allows 1 GiB. The 700 MiB threshold catches a return to
	// holding the whole generated C in memory for this input.
	if peak <= 0 || peak >= 700<<20 {
		t.Fatalf("peak resident memory = %d bytes, want a positive value below 700 MiB", peak)
	}
}
