// Command compiletime measures Chidoli's compile-time targets and writes a
// Markdown report to standard output.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/tkakkie/chidoli/bench/benchutil"
	"github.com/tkakkie/chidoli/bench/gen"
)

// workload is one source program (one or more Chidoli files) of the
// compile-time report. A workload with a buildLabel is built and timed
// (item 2b or 3) under it and must exit with wantExit and, if set, a standard
// error starting with wantErr.
// A zero buildTarget is a build that is reported but binds no target. D26
// item 3 binds 300 ms to the sample of the version measured only, so the
// target moves with each version (for v0.1.0 it is on Appendices H and I) and
// earlier samples stay recorded without one, as some generated programs do.
// A workload with measureC is part of item 4.
type workload struct {
	name, dir, group string
	measureC         bool
	files            []gen.File // entry module first, followed by sibling modules
	link             []byte     // C file given with --link, if any
	linkFile         string     // filename for --link, or "" for <base>_link.c
	stats            gen.Stats
	netC             int

	buildLabel  string
	buildTarget time.Duration
	wantExit    int
	wantErr     string
}

func (w *workload) srcBytes() int {
	total := 0
	for _, f := range w.files {
		total += len(f.Src)
	}
	return total
}

func lateErrorPrefix(file string, src []byte) string {
	line := gen.LateErrorLine(src)
	if line <= 0 {
		panic(fmt.Sprintf("lateErrorPrefix: no injected error line in %s", file))
	}
	lines := strings.Split(string(src), "\n")
	idx := strings.Index(lines[line-1], "= true")
	if idx < 0 {
		panic(fmt.Sprintf("lateErrorPrefix: unexpected injected line %q in %s", lines[line-1], file))
	}
	col := idx + len("= ") + 1
	return fmt.Sprintf("error[E4001] %s:%d:%d:", file, line, col)
}

func buildWorkloads() []*workload {
	mk := func(name, file, group string, measureC bool, src []byte) *workload {
		files := []gen.File{{Name: file, Src: src}}
		return &workload{name: name, group: group, measureC: measureC, files: files, stats: gen.MeasureFiles(files)}
	}
	mkMulti := func(name, dir, group string, measureC bool, files []gen.File, link []byte, linkFile string) *workload {
		return &workload{name: name, dir: dir, group: group, measureC: measureC, files: files, link: link, linkFile: linkFile, stats: gen.MeasureFiles(files)}
	}
	timed := func(w *workload, label string, target time.Duration) *workload {
		w.buildLabel, w.buildTarget = label, target
		return w
	}
	appC := mk("Appendix C", "appc.chi", "", true, gen.AppendixC())
	appC.link = gen.AppendixCLink()
	appF := mkMulti("Appendix F", "appf", "", true, gen.AppendixF(), gen.AppendixFLink(), "level.c")
	appH := mkMulti("Appendices H and I", "apph", "", true, gen.AppendixH(), gen.AppendixHLink(), "screen.c")
	mod10k := mkMulti("Modules 10,000", "mod10k", "", true, gen.Modules(10000), gen.ModulesLink(), "vault.c")
	lateSrc := gen.LateError(10000)
	late := timed(mk("LateError 10,000", "late10k.chi", "", false, lateSrc), "2b: 10,000-line late error", target2b)
	late.wantExit, late.wantErr = 1, lateErrorPrefix("late10k.chi", lateSrc)
	return []*workload{
		late,
		timed(mk("Appendix A", "appa.chi", "", true, gen.AppendixA()), "3: Build Appendix A", 0),
		timed(mk("Appendix B", "appb.chi", "", true, gen.AppendixB()), "3: Build Appendix B", 0),
		timed(appC, "3: Build Appendix C", 0),
		timed(mk("Appendix D", "appd.chi", "", true, gen.AppendixD()), "3: Build Appendix D", 0),
		timed(mk("Appendix E", "appe.chi", "", true, gen.AppendixE()), "3: Build Appendix E", 0),
		timed(appF, "3: Build Appendix F", 0),
		timed(mk("Appendix G", "appg.chi", "", true, gen.AppendixG()), "3: Build Appendix G", 0),
		// The 300 ms sample target (D26, 3) moves with each version.
		timed(appH, "3: Build Appendices H and I", target3Sample),
		timed(mk("Program 1,000", "p1k.chi", "prog", true, gen.Program(1000)), "3: Build 1,000 lines", target3_1k),
		timed(mk("Program 5,000", "p5k.chi", "prog", true, gen.Program(5000)), "3: Build 5,000 lines", 0),
		timed(mk("Program 10,000", "p10k.chi", "prog", true, gen.Program(10000)), "3: Build 10,000 lines", target3_10k),
		// No timed build: docs/design/compile-time.md limits builds to 10,000 lines.
		mk("Program 50,000", "p50k.chi", "prog", true, gen.Program(50000)),
		timed(mk("LongFunction 300", "lf300.chi", "long", true, gen.LongFunction(300)), "3: Build LongFunction 300", 0),
		timed(mk("LongFunction 3,000", "lf3000.chi", "long", true, gen.LongFunction(3000)), "3: Build LongFunction 3,000", 0),
		timed(mod10k, "3: Build Modules 10,000", 0),
		timed(mk("Lanes 1,000", "lanes1k.chi", "", true, gen.Lanes(1000)), "3: Build Lanes 1,000", 0),
	}
}

// builtWorkloads returns the workloads that are built and timed: every one with
// a build label, whether or not it binds a target.
func builtWorkloads(workloads []*workload) []*workload {
	var built []*workload
	for _, w := range workloads {
		if w.buildLabel != "" {
			built = append(built, w)
		}
	}
	return built
}

// cLinearityOutcome judges the growth of the generated C. A miss is a missed
// target, exit status 1, with or without a baseline: it is not a regression
// against the baseline, which would be exit status 3.
func cLinearityOutcome(overLimit bool, baseline bool) (status string, missed, regression bool) {
	if overLimit {
		return "miss", true, false
	}
	return "pass", false, false
}

// maxCLinearity returns the worst-case C growth factor divided by source-size
// ratio (for display), whether any same-group pair exceeds the 1.2 (6/5)
// limit, and whether any pair had an undefined ratio (smaller workload had no
// positive net C bytes while the larger had positive net C bytes). The limit
// is judged in exact int64 arithmetic:
// 5*netLarge*sourceSmall > 6*netSmall*sourceLarge.
// Because a valid Chidoli source file is at most 4 MiB (12.6),
// 6*source <= 25,165,824, so netC would have to exceed 366 GiB to overflow
// int64.
func maxCLinearity(workloads []*workload) (maxLin float64, missed, undef bool) {
	for i := 0; i < len(workloads); i++ {
		for j := i + 1; j < len(workloads); j++ {
			a, b := workloads[i], workloads[j]
			if a.group == "" || a.group != b.group {
				continue
			}
			if a.srcBytes() > b.srcBytes() {
				a, b = b, a
			}
			if a.netC <= 0 {
				if b.netC > 0 {
					missed, undef = true, true
				}
				continue
			}
			aBytes, bBytes := a.srcBytes(), b.srcBytes()
			if lin := (float64(b.netC) / float64(a.netC)) / (float64(bBytes) / float64(aBytes)); lin > maxLin {
				maxLin = lin
			}
			if 5*int64(b.netC)*int64(aBytes) > 6*int64(a.netC)*int64(bBytes) {
				missed = true
			}
		}
	}
	return maxLin, missed, undef
}

const cLinearityItem = "4: C linearity (max growth/r)"

func cLinearityDisplay(maxLin float64, undef bool) string {
	if undef {
		return "undefined"
	}
	return fmt.Sprintf("%.3fx", maxLin)
}

func cLinearityJSONItem(maxLin float64, undef bool, status string) jsonItem {
	it := jsonItem{
		Name:   cLinearityItem,
		Unit:   "ratio",
		Median: maxLin,
		IQR:    0,
		Target: target4Linear,
		Status: status,
	}
	if undef {
		it.Median = 0
		it.Undefined = true
	}
	return it
}

// judgeDuration compares s.med against target * (cal / ref) in exact integer
// arithmetic so floating-point rounding never flips a boundary result. Pass
// cal == ref (such as 1, 1) when targets are not scaled.
func judgeDuration(s stats, target, cal, ref time.Duration) (status string, missed bool) {
	if target == 0 {
		return "recorded", false
	}
	twiceMed := big.NewInt(int64(math.Round(2 * s.med)))
	lhs := new(big.Int).Mul(twiceMed, big.NewInt(int64(ref)))
	rhs := new(big.Int).Mul(big.NewInt(int64(target)), big.NewInt(int64(cal)))
	rhs.Lsh(rhs, 1)
	if lhs.Cmp(rhs) > 0 {
		return "miss", true
	}
	return "pass", false
}

// effectiveCalibration returns the calibration and reference durations to
// apply when scale is true, or equal units (1, 1) when targets are unscaled.
func effectiveCalibration(scale bool, calDur, refCal time.Duration) (cal, ref time.Duration) {
	if scale {
		return calDur, refCal
	}
	return 1, 1
}

func durationResult(displayName, stableName string, s stats, target time.Duration, scale bool, calDur, refCal time.Duration, factor float64) (row, jsonItem, bool) {
	eff := float64(target)
	if scale && target > 0 {
		eff = scaleTarget(target, factor)
	}
	cal, ref := effectiveCalibration(scale && target > 0, calDur, refCal)
	status, durMissed := judgeDuration(s, target, cal, ref)
	targetStr := fmtDurNS(eff)
	if target == 0 {
		targetStr = "none"
	}
	r := row{displayName, fmtDurNS(s.med), fmtDurNS(s.iqr), targetStr, status}
	it := jsonItem{
		Name: stableName, Unit: "ns", Median: s.med, IQR: s.iqr, Target: eff, Status: status,
	}
	return r, it, durMissed
}

type row struct{ item, median, iqr, target, status string }

type reportData struct {
	runs               int
	calDur             time.Duration
	factor             float64
	scaled             bool
	workloads          []*workload
	rows               []row
	cmpRows            []compareRow
	hasPrevious        bool
	missedThree        []string
	confirmOnReference []string
}

func main() {
	var cfg config
	flag.IntVar(&cfg.runs, "runs", 5, "number of timed runs after warm-up")
	flag.StringVar(&cfg.baseline, "baseline", "", "root directory of baseline repository checkout")
	flag.BoolVar(&cfg.scale, "scale", false, "scale time targets by runner calibration factor")
	flag.StringVar(&cfg.jsonOut, "json", "", "write results as JSON to file")
	flag.StringVar(&cfg.previous, "previous", "", "two comma-separated JSON files from prior runs")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: compiletime [-runs N] [-baseline dir] [-scale] [-json file] [-previous file1,file2]")
		os.Exit(2)
	}
	prevPaths, err := validateConfig(cfg, referenceCalibration)
	if err != nil {
		fmt.Fprintf(os.Stderr, "compiletime: %v\n", err)
		os.Exit(2)
	}
	code, err := runAll(cfg, prevPaths)
	if err != nil {
		fmt.Fprintf(os.Stderr, "compiletime: %v\n", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func runAll(cfg config, prevPaths []string) (int, error) {
	var prev1, prev2 jsonReport
	if len(prevPaths) == 2 {
		var err error
		if prev1, prev2, err = readPreviousReports(prevPaths[0], prevPaths[1]); err != nil {
			return 2, err
		}
	}

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		return 2, err
	}
	tmpDir, err := os.MkdirTemp("", "chidoli-bench-*")
	if err != nil {
		return 2, err
	}
	defer os.RemoveAll(tmpDir)

	curDir := filepath.Join(tmpDir, "cur")
	if err := os.MkdirAll(curDir, 0o755); err != nil {
		return 2, err
	}
	bin, err := benchutil.BuildCompiler(repoRoot, curDir)
	if err != nil {
		return 2, err
	}

	var baseBin, baseDir string
	if cfg.baseline != "" {
		baseDir = filepath.Join(tmpDir, "base")
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			return 2, err
		}
		b, berr := benchutil.BuildCompiler(cfg.baseline, baseDir)
		if berr != nil {
			fmt.Fprintf(os.Stderr, "compiletime: no baseline: %v\n", berr)
		} else {
			baseBin = b
		}
	}

	calDur, err := measureCalibration()
	if err != nil {
		return 2, fmt.Errorf("calibration: %w", err)
	}
	var factor float64
	if referenceCalibration > 0 {
		factor, err = runnerFactor(calDur, referenceCalibration)
		if err != nil {
			return 2, err
		}
	}

	workloads := buildWorkloads()

	var rows []row
	var jsonItems []jsonItem
	var cmpRows []compareRow
	missed := false
	var outcome comparisonOutcome
	cmpIdx := 0

	addDur := func(displayName, stableName string, s stats, target time.Duration) {
		r, it, durMissed := durationResult(displayName, stableName, s, target, cfg.scale, calDur, referenceCalibration, factor)
		if durMissed {
			missed = true
		}
		rows = append(rows, r)
		jsonItems = append(jsonItems, it)
	}

	measureTimed := func(stableName string, baseFn, curFn func(int) (time.Duration, error)) (stats, error) {
		if cfg.baseline == "" {
			return measureDurations(cfg.runs, curFn)
		}
		if measure := baseFn; measure != nil {
			baseFn = func(iter int) (time.Duration, error) {
				d, err := measure(iter)
				if err != nil {
					fmt.Fprintf(os.Stderr, "compiletime: baseline failed for %s: %v\n", stableName, err)
				}
				return d, err
			}
		}
		startBaseFirst := cmpIdx%2 == 0
		cmpIdx++
		cur, cmp, reg, err := compareItem(stableName, cfg.runs, startBaseFirst, baseFn, curFn)
		if err := outcome.add(reg, err); err != nil {
			return stats{}, err
		}
		cmpRows = append(cmpRows, cmp)
		return cur, nil
	}

	measureBuild := func(label, subDir string, files []gen.File, link []byte, linkFile string, wantExit int, wantErrPrefix string, target time.Duration) error {
		curWorkDir := curDir
		if subDir != "" {
			curWorkDir = filepath.Join(curDir, subDir)
		}
		curFn, err := makeBuildRunner(bin, curWorkDir, files, link, linkFile, wantExit, wantErrPrefix)
		if err != nil {
			return err
		}
		var baseFn func(int) (time.Duration, error)
		if baseBin != "" {
			baseWorkDir := baseDir
			if subDir != "" {
				baseWorkDir = filepath.Join(baseDir, subDir)
			}
			baseFn, err = makeBuildRunner(baseBin, baseWorkDir, files, link, linkFile, wantExit, wantErrPrefix)
			if err != nil {
				return err
			}
		}
		s, err := measureTimed(label, baseFn, curFn)
		if err != nil {
			return err
		}
		addDur(label, label, s, target)
		return nil
	}

	// Item 1: the front end's time and allocated bytes, and how they grow.
	// Only sub-benchmarks that read the same program in both checkouts are
	// compared; any other has no earlier result.
	var baseFE func(int) (feSample, error)
	same := func(string) bool { return false }
	if cfg.baseline != "" {
		if same, err = compareWorkloads("go", cfg.baseline, repoRoot, tmpDir, os.Stderr); err != nil {
			return 2, fmt.Errorf("item 1: %w", err)
		}
		measure := makeFrontEndBaselineRunner("go", cfg.baseline)
		baseFE = func(iter int) (feSample, error) {
			s, err := measure(iter)
			if err != nil {
				fmt.Fprintf(os.Stderr, "compiletime: baseline failed for 1: Front end: %v\n", err)
			}
			return s, err
		}
	}
	feCur, feRows, feReg, err := compareFrontEnd(cfg.runs, cmpIdx%2 == 0, baseFE, makeFrontEndRunner("go", repoRoot), same)
	if err := outcome.add(feReg, err); err != nil {
		return 2, fmt.Errorf("item 1: %w", err)
	}
	cmpIdx++
	if cfg.baseline != "" {
		cmpRows = append(cmpRows, feRows...)
	}
	feCal, feRef := effectiveCalibration(cfg.scale, calDur, referenceCalibration)
	feRowsOut, feItems, feMissed, err := frontEndResults(feCur, target1LinesPerSec, feCal, feRef)
	if err != nil {
		return 2, fmt.Errorf("item 1: %w", err)
	}
	rows, jsonItems, missed = append(rows, feRowsOut...), append(jsonItems, feItems...), missed || feMissed

	if err := measureBuild("2a: Start-up (lexical error)", "", []gen.File{{Name: "lex.chi", Src: []byte(lexicalErrorSrc)}}, nil, "", 1, "error[E1006] lex.chi:1:1:", target2a); err != nil {
		return 2, fmt.Errorf("item 2a: %w", err)
	}
	for _, w := range builtWorkloads(workloads) {
		if err := measureBuild(w.buildLabel, w.dir, w.files, w.link, w.linkFile, w.wantExit, w.wantErr, w.buildTarget); err != nil {
			return 2, fmt.Errorf("%s: %w", w.buildLabel, err)
		}
	}

	baseC, err := emitCSize(bin, curDir, []gen.File{{Name: "empty.chi", Src: []byte(emptyMainSrc)}}, nil, "")
	if err != nil {
		return 2, fmt.Errorf("item 4 baseline: %w", err)
	}
	for _, w := range workloads {
		if !w.measureC {
			continue
		}
		workDir := curDir
		if w.dir != "" {
			workDir = filepath.Join(curDir, w.dir)
		}
		cBytes, err := emitCSize(bin, workDir, w.files, w.link, w.linkFile)
		if err != nil {
			return 2, fmt.Errorf("item 4 (%s): %w", w.name, err)
		}
		w.netC = cBytes - baseC
		ratio := float64(w.netC) / float64(w.srcBytes())
		status := "pass"
		if ratio > target4Ratio {
			status, missed = "miss", true
		}
		name := "4: C ratio (" + w.name + ")"
		rows = append(rows, row{name, fmt.Sprintf("%.2fx", ratio), "0.00x", fmt.Sprintf("%.0fx", target4Ratio), status})
		jsonItems = append(jsonItems, jsonItem{
			Name: name, Unit: "ratio", Median: ratio, IQR: 0, Target: target4Ratio, Status: status,
		})
	}

	maxLin, linOver, linUndef := maxCLinearity(workloads)
	linStatus, linMissed, linRegression := cLinearityOutcome(linOver, cfg.baseline != "")
	missed, outcome.regression = missed || linMissed, outcome.regression || linRegression
	rows = append(rows, row{cLinearityItem, cLinearityDisplay(maxLin, linUndef), "0.000x", fmt.Sprintf("%.2fx", target4Linear), linStatus})
	jsonItems = append(jsonItems, cLinearityJSONItem(maxLin, linUndef, linStatus))

	goCopy, err := setupGoBuildCopy(repoRoot, curDir)
	if err != nil {
		return 2, fmt.Errorf("item 5 setup: %w", err)
	}
	curWarmFn, err := goCopy.prepareWarm(curDir)
	if err != nil {
		return 2, fmt.Errorf("item 5 warm: %w", err)
	}
	var baseWarmFn func(int) (time.Duration, error)
	if baseBin != "" {
		baseGoCopy, berr := setupGoBuildCopy(cfg.baseline, baseDir)
		if berr == nil {
			baseWarmFn, berr = baseGoCopy.prepareWarm(baseDir)
		}
		if berr != nil {
			fmt.Fprintf(os.Stderr, "compiletime: no baseline for 5: Warm go build: %v\n", berr)
		}
	}
	warmStats, err := measureTimed("5: Warm go build", baseWarmFn, curWarmFn)
	if err != nil {
		return 2, fmt.Errorf("item 5 warm: %w", err)
	}
	addDur("5: Warm go build ("+goCopy.pkgRel+")", "5: Warm go build", warmStats, target5Warm)

	cleanStats, err := goCopy.measureClean(curDir, cfg.runs)
	if err != nil {
		return 2, fmt.Errorf("item 5 clean: %w", err)
	}
	addDur("5 clean: Empty-cache go build", "5 clean: Empty-cache go build", cleanStats, 0)

	missedThree, confirmOnRef := []string{}, []string{}
	if len(prevPaths) == 2 {
		missedThree, confirmOnRef = missedThreeInARow(jsonItems, prev1, prev2)
	}
	if cfg.jsonOut != "" {
		rep := jsonReport{
			CalibrationNS:      int64(calDur),
			Factor:             factor,
			Items:              jsonItems,
			MissedThreeInARow:  missedThree,
			ConfirmOnReference: confirmOnRef,
		}
		if err := writeJSON(cfg.jsonOut, rep); err != nil {
			return 2, fmt.Errorf("write json: %w", err)
		}
	}

	if err := printReport(os.Stdout, reportData{
		runs:               cfg.runs,
		calDur:             calDur,
		factor:             factor,
		scaled:             cfg.scale,
		workloads:          workloads,
		rows:               rows,
		cmpRows:            cmpRows,
		hasPrevious:        len(prevPaths) == 2,
		missedThree:        missedThree,
		confirmOnReference: confirmOnRef,
	}); err != nil {
		return 2, fmt.Errorf("write report: %w", err)
	}
	return outcome.exitCode(missed), nil
}

func printReport(w io.Writer, rd reportData) error {
	var buf bytes.Buffer
	cc := benchutil.CCompiler()
	fmt.Fprintf(&buf, "# Chidoli Compile-Time Benchmark Report\n\n")
	calLine := fmtDur(rd.calDur)
	if rd.scaled {
		calLine = fmt.Sprintf("%s (factor %.2fx, targets scaled)", calLine, rd.factor)
	}
	fmt.Fprintf(&buf, "- Date: %s\n- OS/Arch: %s/%s\n- CPU: %s (%d logical CPUs)\n- Go: %s\n- C compiler: %s\n- Runs: 1 warm-up + %d timed\n- Calibration: %s\n\n",
		time.Now().Format(time.RFC3339), runtime.GOOS, runtime.GOARCH, benchutil.CPUModel(), runtime.NumCPU(),
		benchutil.CmdFirstLine("go", "version"), benchutil.CmdFirstLine(cc, "--version"), rd.runs, calLine)
	fmt.Fprintln(&buf, "## Workloads\n\n| Workload | Lines | Bytes | Tokens (approx) |\n| --- | ---: | ---: | ---: |")
	for _, wl := range rd.workloads {
		fmt.Fprintf(&buf, "| %s | %d | %d | %d |\n", wl.name, wl.stats.Lines, wl.stats.Bytes, wl.stats.Tokens)
	}
	fmt.Fprintln(&buf, "\n## Results\n\n| Item | Median | IQR | Target | Status |\n| --- | ---: | ---: | ---: | --- |")
	for _, r := range rd.rows {
		fmt.Fprintf(&buf, "| %s | %s | %s | %s | %s |\n", r.item, r.median, r.iqr, r.target, r.status)
	}
	if len(rd.cmpRows) > 0 {
		fmt.Fprintln(&buf, "\n## Comparison\n\n| Item | Baseline median | Current median | Change | Larger IQR | Result |\n| --- | ---: | ---: | ---: | ---: | --- |")
		for _, c := range rd.cmpRows {
			fmtV := fmtDurNS
			if c.bytes {
				fmtV = fmtBytes
			}
			if !c.hasBase {
				fmt.Fprintf(&buf, "| %s | - | %s | - | - | %s |\n", c.item, fmtV(c.cur.med), c.result)
				continue
			}
			pct := 0.0
			if c.base.med > 0 {
				pct = 100 * (c.cur.med - c.base.med) / c.base.med
			}
			fmt.Fprintf(&buf, "| %s | %s | %s | %+.1f%% | %s | %s |\n",
				c.item, fmtV(c.base.med), fmtV(c.cur.med), pct, fmtV(maxFloat(c.base.iqr, c.cur.iqr)), c.result)
		}
	}
	if rd.hasPrevious {
		fmt.Fprint(&buf, "\n## Missed three runs in a row\n\n")
		if len(rd.missedThree) == 0 {
			fmt.Fprintln(&buf, "None.")
		} else {
			for _, name := range rd.missedThree {
				fmt.Fprintf(&buf, "- %s\n", name)
			}
		}
		fmt.Fprint(&buf, "\n## Missed three runs in a row on a shared runner; to be checked on the reference machine\n\n")
		if len(rd.confirmOnReference) == 0 {
			fmt.Fprintln(&buf, "None.")
		} else {
			for _, name := range rd.confirmOnReference {
				fmt.Fprintf(&buf, "- %s\n", name)
			}
		}
	}
	_, err := buf.WriteTo(w)
	return err
}

func fmtDur(d time.Duration) string {
	return fmtDurNS(float64(d))
}

func fmtDurNS(ns float64) string {
	if ns >= float64(time.Second) {
		return fmt.Sprintf("%.2fs", ns/float64(time.Second))
	}
	return fmt.Sprintf("%.1fms", ns/float64(time.Millisecond))
}

// fmtBytes formats a byte count kept in stats (see feMetric).
func fmtBytes(b float64) string {
	return fmt.Sprintf("%.2f MB", b/1e6)
}
