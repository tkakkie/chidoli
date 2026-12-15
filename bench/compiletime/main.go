// Command compiletime measures chidoli's compile-time targets and writes a
// Markdown report to standard output.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/tkakkie/chidoli/bench/gen"
)

type workload struct {
	name, file, group string
	src               []byte
	stats             gen.Stats
	netC              int
}

type row struct{ item, median, iqr, target, status string }

func main() {
	runs := flag.Int("runs", 5, "number of timed runs after warm-up")
	flag.Parse()
	if *runs < 1 || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: compiletime [-runs N]")
		os.Exit(2)
	}
	code, err := runAll(*runs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "compiletime: %v\n", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func runAll(runs int) (int, error) {
	repoRoot, err := findRepoRoot()
	if err != nil {
		return 2, err
	}
	tmpDir, err := os.MkdirTemp("", "chidoli-bench-*")
	if err != nil {
		return 2, err
	}
	defer os.RemoveAll(tmpDir)

	bin, err := buildCompiler(repoRoot, tmpDir)
	if err != nil {
		return 2, err
	}

	mk := func(name, file, group string, src []byte) *workload {
		return &workload{name: name, file: file, group: group, src: src, stats: gen.Measure(src)}
	}
	appA := mk("Appendix A", "appa.chi", "", gen.AppendixA())
	p1k := mk("Program 1,000", "p1k.chi", "prog", gen.Program(1000))
	p5k := mk("Program 5,000", "p5k.chi", "prog", gen.Program(5000))
	p10k := mk("Program 10,000", "p10k.chi", "prog", gen.Program(10000))
	p50k := mk("Program 50,000", "p50k.chi", "prog", gen.Program(50000))
	lf300 := mk("LongFunction 300", "lf300.chi", "long", gen.LongFunction(300))
	lf3000 := mk("LongFunction 3,000", "lf3000.chi", "long", gen.LongFunction(3000))
	late10k := mk("LateError 10,000", "late10k.chi", "", gen.LateError(10000))
	workloads := []*workload{appA, p1k, p5k, p10k, p50k, lf300, lf3000, late10k}

	var rows []row
	missed := false
	addDur := func(item string, med, iqr, target time.Duration) {
		status, targetStr := "pass", fmtDur(target)
		if target == 0 {
			status, targetStr = "recorded", "none"
		} else if med > target {
			status, missed = "miss", true
		}
		rows = append(rows, row{item, fmtDur(med), fmtDur(iqr), targetStr, status})
	}

	med, iqr, err := measureBuildFile(bin, tmpDir, "lex.chi", []byte(lexicalErrorSrc), runs, 1, "error[E1006] lex.chi:1:1:")
	if err != nil {
		return 2, fmt.Errorf("item 2a: %w", err)
	}
	addDur("2a: Start-up (lexical error)", med, iqr, target2a)

	med, iqr, err = measureBuildFile(bin, tmpDir, late10k.file, late10k.src, runs, 1, "error[E4001] late10k.chi:")
	if err != nil {
		return 2, fmt.Errorf("item 2b: %w", err)
	}
	addDur("2b: 10,000-line late error", med, iqr, target2b)

	for _, tc := range []struct {
		label  string
		w      *workload
		target time.Duration
	}{
		{"3: Build Appendix A", appA, target3AppA},
		{"3: Build 1,000 lines", p1k, target3_1k},
		{"3: Build 10,000 lines", p10k, target3_10k},
	} {
		med, iqr, err = measureBuildFile(bin, tmpDir, tc.w.file, tc.w.src, runs, 0, "")
		if err != nil {
			return 2, fmt.Errorf("%s: %w", tc.label, err)
		}
		addDur(tc.label, med, iqr, tc.target)
	}

	baseC, err := emitCSize(bin, tmpDir, "empty.chi", []byte(emptyMainSrc))
	if err != nil {
		return 2, fmt.Errorf("item 4 baseline: %w", err)
	}
	for _, w := range workloads {
		if w.group == "" {
			continue
		}
		cBytes, err := emitCSize(bin, tmpDir, w.file, w.src)
		if err != nil {
			return 2, fmt.Errorf("item 4 (%s): %w", w.name, err)
		}
		w.netC = cBytes - baseC
		ratio := float64(w.netC) / float64(len(w.src))
		status := "pass"
		if ratio > target4Ratio {
			status, missed = "miss", true
		}
		rows = append(rows, row{"4: C ratio (" + w.name + ")", fmt.Sprintf("%.2fx", ratio), "0.00x", fmt.Sprintf("%.0fx", target4Ratio), status})
	}

	maxLin := 0.0
	for i := 0; i < len(workloads); i++ {
		for j := i + 1; j < len(workloads); j++ {
			a, b := workloads[i], workloads[j]
			if a.group == "" || a.group != b.group {
				continue
			}
			if len(a.src) > len(b.src) {
				a, b = b, a
			}
			if lin := (float64(b.netC) / float64(a.netC)) / (float64(len(b.src)) / float64(len(a.src))); lin > maxLin {
				maxLin = lin
			}
		}
	}
	linStatus := "pass"
	if maxLin > target4Linear {
		linStatus, missed = "miss", true
	}
	rows = append(rows, row{"4: C linearity (max growth/r)", fmt.Sprintf("%.3fx", maxLin), "0.000x", fmt.Sprintf("%.2fx", target4Linear), linStatus})

	goCopy, err := setupGoBuildCopy(repoRoot, tmpDir)
	if err != nil {
		return 2, fmt.Errorf("item 5 setup: %w", err)
	}
	med, iqr, err = goCopy.measureWarm(tmpDir, runs)
	if err != nil {
		return 2, fmt.Errorf("item 5 warm: %w", err)
	}
	addDur("5: Warm go build ("+goCopy.pkgRel+")", med, iqr, target5Warm)

	med, iqr, err = goCopy.measureClean(tmpDir, runs)
	if err != nil {
		return 2, fmt.Errorf("item 5 clean: %w", err)
	}
	addDur("5 clean: Empty-cache go build", med, iqr, 0)

	printReport(runs, workloads, rows)
	if missed {
		return 1, nil
	}
	return 0, nil
}

func printReport(runs int, workloads []*workload, rows []row) {
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "clang"
	}
	fmt.Printf("# chidoli Compile-Time Benchmark Report\n\n")
	fmt.Printf("- Date: %s\n- OS/Arch: %s/%s\n- CPU: %s (%d logical CPUs)\n- Go: %s\n- C compiler: %s\n- Runs: 1 warm-up + %d timed\n\n",
		time.Now().Format(time.RFC3339), runtime.GOOS, runtime.GOARCH, cpuModel(), runtime.NumCPU(),
		cmdFirstLine("go", "version"), cmdFirstLine(cc, "--version"), runs)
	fmt.Println("## Workloads\n\n| Workload | Lines | Bytes | Tokens (approx) |\n| --- | ---: | ---: | ---: |")
	for _, w := range workloads {
		fmt.Printf("| %s | %d | %d | %d |\n", w.name, w.stats.Lines, w.stats.Bytes, w.stats.Tokens)
	}
	fmt.Println("\n## Results\n\n| Item | Median | IQR | Target | Status |\n| --- | ---: | ---: | ---: | --- |")
	for _, r := range rows {
		fmt.Printf("| %s | %s | %s | %s | %s |\n", r.item, r.median, r.iqr, r.target, r.status)
	}
}

func fmtDur(d time.Duration) string {
	if d >= time.Second {
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
	return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond))
}

func cpuModel() string {
	if runtime.GOOS == "darwin" {
		if s := cmdFirstLine("sysctl", "-n", "machdep.cpu.brand_string"); s != "" && s != "unknown" {
			return s
		}
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "model name") {
				if _, after, ok := strings.Cut(line, ":"); ok {
					return strings.TrimSpace(after)
				}
			}
		}
	}
	return runtime.GOARCH
}

func cmdFirstLine(name string, args ...string) string {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "unknown"
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}
