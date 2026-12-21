// Command runtime measures Chidoli's run-time performance against checked and
// unchecked C baselines and prints a Markdown report to standard output.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/tkakkie/chidoli/bench/benchutil"
)

func main() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, usageLine)
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "runtime: %v\n%s\n", err, usageLine)
		os.Exit(2)
	}
	if cfg.accept {
		code, err := runAccept(benchutil.CCompiler())
		if err != nil {
			fmt.Fprintf(os.Stderr, "runtime: %v\n", err)
			os.Exit(2)
		}
		os.Exit(code)
	}
	if err := runAll(cfg.runs, cfg.ratiosOut, cfg.offset); err != nil {
		fmt.Fprintf(os.Stderr, "runtime: %v\n", err)
		os.Exit(2)
	}
}

func runAll(runs int, ratiosOut string, offset int) error {
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "chidoli-rt-bench-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	compilerBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		return err
	}
	if err := writeCommonHeader(tmpDir); err != nil {
		return err
	}
	cc := benchutil.CCompiler()

	results := make([]workloadResult, 0, len(defaultWorkloads))
	for _, w := range defaultWorkloads {
		bins, err := buildWorkload(compilerBin, cc, tmpDir, w)
		if err != nil {
			return err
		}
		res, err := measureWorkload(bins, w, runs, offset)
		if err != nil {
			return err
		}
		results = append(results, res)
	}

	ratios, err := extractRatios(results)
	if err != nil {
		return err
	}
	if ratiosOut != "" {
		if err := writeRatiosFile(ratiosOut, ratios); err != nil {
			return err
		}
	}

	printReport(cc, runs, results)
	return nil
}

func writeMachineInfo(w io.Writer, cc string, runs int) {
	fmt.Fprintf(w, "- Date: %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(w, "- OS/Arch: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(w, "- CPU: %s (%d logical CPUs)\n", benchutil.CPUModel(), runtime.NumCPU())
	fmt.Fprintf(w, "- Go: %s\n", benchutil.CmdFirstLine("go", "version"))
	fmt.Fprintf(w, "- C compiler: %s\n", benchutil.CmdFirstLine(cc, "--version"))
	fmt.Fprintf(w, "- C flags: `%s`\n", strings.Join(cFlags, " "))
	fmt.Fprintf(w, "- Runs per version: %d (the three versions in turn, the first rotating between repetitions)\n", runs)
	fmt.Fprintf(w, "- Allocations: workloads kept from v0.0.1 use the stack only; slices, handles, spawn, large_structs, and frame_arena use arenas (strings are not yet measured)\n")
}

func printReport(cc string, runs int, results []workloadResult) {
	fmt.Printf("# Chidoli Run-Time Benchmark Report\n\n")
	writeMachineInfo(os.Stdout, cc, runs)
	fmt.Println()

	fmt.Println("## Workloads\n\n| Workload | Elements | Warm-up frames | Measured frames | Checksum |\n| --- | ---: | ---: | ---: | ---: |")
	for _, r := range results {
		fmt.Printf("| %s | %d | %d | %d | `%s` |\n",
			r.spec.name, r.spec.count, r.spec.warmup, r.spec.measured, r.checksum)
	}

	fmt.Println("\n## Frame Times and Peak Memory\n\n| Workload | Version | Mean | Median | P95 | P99 | P99.9 | Max | Peak RSS |\n| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, r := range results {
		for v := 0; v < 3; v++ {
			s := r.stats[v]
			fmt.Printf("| %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
				r.spec.name, versionNames[v],
				fmtNs(s.mean), fmtNs(s.median), fmtNs(s.p95), fmtNs(s.p99), fmtNs(s.p999), fmtNs(s.max),
				fmtBytes(s.peakRSS))
		}
	}

	fmt.Println("\n## Ratios (Chidoli median / baseline median)\n\n| Workload | vs checked C | Binding target | Single-run | vs unchecked C | Goal | Single-run |\n| --- | ---: | ---: | --- | ---: | ---: | --- |")
	for _, r := range results {
		chiMed := r.stats[0].median
		rChk := chiMed / r.stats[1].median
		rUnc := chiMed / r.stats[2].median
		fmt.Printf("| %s | %s | %.2fx | %s | %s | %.2fx | %s |\n",
			r.spec.name,
			fmtMedian(rChk, r.spec.targetChecked), r.spec.targetChecked, ratioStatus(rChk, r.spec.targetChecked),
			fmtMedian(rUnc, r.spec.targetUnchecked), r.spec.targetUnchecked, ratioStatus(rUnc, r.spec.targetUnchecked))
	}
	fmt.Println("\nSingle-run status is informational only; run with `-accept` for the binding D19 five-run median decision.")
}

func ratioStatus(ratio, target float64) string {
	if ratio <= target {
		return "met"
	}
	return "missed"
}

func fmtNs(ns float64) string {
	switch {
	case ns >= 1e6:
		return fmt.Sprintf("%.3fms", ns/1e6)
	case ns >= 1e3:
		return fmt.Sprintf("%.1fµs", ns/1e3)
	default:
		return fmt.Sprintf("%.0fns", ns)
	}
}

func fmtBytes(b int64) string {
	return fmt.Sprintf("%.1f MiB", float64(b)/(1024*1024))
}
