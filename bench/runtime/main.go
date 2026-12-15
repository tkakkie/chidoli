// Command runtime measures chidoli's run-time performance against checked and
// unchecked C baselines and prints a Markdown report to standard output.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/tkakkie/chidoli/bench/benchutil"
)

func main() {
	runs := flag.Int("runs", 5, "number of runs per version")
	flag.Parse()
	if *runs < 1 || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: runtime [-runs N]")
		os.Exit(2)
	}
	if err := runAll(*runs); err != nil {
		fmt.Fprintf(os.Stderr, "runtime: %v\n", err)
		os.Exit(2)
	}
}

func runAll(runs int) error {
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
		res, err := measureWorkload(bins, w, runs)
		if err != nil {
			return err
		}
		results = append(results, res)
	}

	printReport(cc, runs, results)
	return nil
}

func printReport(cc string, runs int, results []workloadResult) {
	fmt.Printf("# chidoli Run-Time Benchmark Report\n\n")
	fmt.Printf("- Date: %s\n", time.Now().Format(time.RFC3339))
	fmt.Printf("- OS/Arch: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Printf("- CPU: %s (%d logical CPUs)\n", benchutil.CPUModel(), runtime.NumCPU())
	fmt.Printf("- Go: %s\n", benchutil.CmdFirstLine("go", "version"))
	fmt.Printf("- C compiler: %s\n", benchutil.CmdFirstLine(cc, "--version"))
	fmt.Printf("- C flags: `%s`\n", strings.Join(cFlags, " "))
	fmt.Printf("- Runs per version: %d (alternating chidoli, checked C, unchecked C)\n", runs)
	fmt.Printf("- Allocations: none (v0.0.1 allocates nothing; all arrays live on the stack)\n\n")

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

	fmt.Println("\n## Ratios (chidoli median / baseline median)\n\n| Workload | vs checked C | Target | Status | vs unchecked C | Target | Status |\n| --- | ---: | ---: | --- | ---: | ---: | --- |")
	for _, r := range results {
		chiMed := r.stats[0].median
		rChk := chiMed / r.stats[1].median
		rUnc := chiMed / r.stats[2].median
		fmt.Printf("| %s | %.3fx | %.2fx | %s | %.3fx | %.2fx | %s |\n",
			r.spec.name,
			rChk, r.spec.targetChecked, ratioStatus(rChk, r.spec.targetChecked),
			rUnc, r.spec.targetUnchecked, ratioStatus(rUnc, r.spec.targetUnchecked))
	}
}

func ratioStatus(ratio, target float64) string {
	if ratio <= target {
		return "pass"
	}
	return "miss"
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
