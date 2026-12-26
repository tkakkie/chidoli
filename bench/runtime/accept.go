package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultRuns      = 1
	maxRuns          = 1000
	acceptPlaceRuns  = 3
	acceptRuns       = 5
	placeRatioRelTol = 1e-9
	usageLine        = "usage: runtime [-runs N] [-only NAME] | runtime -accept"
)

type cliConfig struct {
	runs      int
	accept    bool
	ratiosOut string
	offset    int
	only      string
}

type runRatios struct {
	Workloads []workloadRatio `json:"workloads"`
}

type placeMedians struct {
	Chidoli   [numPlaces]float64 `json:"chidoli"`
	Checked   [numPlaces]float64 `json:"checked"`
	Unchecked [numPlaces]float64 `json:"unchecked"`
}

type workloadRatio struct {
	Name      string       `json:"name"`
	Checked   float64      `json:"checked"`
	Unchecked float64      `json:"unchecked"`
	Places    placeMedians `json:"places"`
}

func (w workloadRatio) placesByVersion() [3][numPlaces]float64 {
	return [3][numPlaces]float64{w.Places.Chidoli, w.Places.Checked, w.Places.Unchecked}
}

type acceptRow struct {
	workload string
	baseline string
	ratios   [acceptRuns]float64
	median   float64
	target   float64
	binding  bool
	met      bool
}

type acceptPlaceRow struct {
	workload string
	run      int
	version  string
	places   [numPlaces]float64
}

type acceptPlaceRatioRow struct {
	workload string
	baseline string
	places   [numPlaces]float64
	max      float64
}

type acceptResult struct {
	rows        []acceptRow
	places      []acceptPlaceRow
	placeRatios []acceptPlaceRatioRow
}

func parseArgs(args []string) (cliConfig, error) {
	fs := flag.NewFlagSet("runtime", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var cfg cliConfig
	fs.IntVar(&cfg.runs, "runs", defaultRuns, "number of repetitions per place")
	fs.BoolVar(&cfg.accept, "accept", false, "run five separate benchmark processes and evaluate D19 targets")
	fs.StringVar(&cfg.ratiosOut, "ratios-out", "", "internal: write unrounded ratios to path")
	fs.IntVar(&cfg.offset, "offset", 0, "internal: shift which version runs first at each place")
	fs.StringVar(&cfg.only, "only", "", "run only the named workload")

	if err := fs.Parse(args); err != nil {
		return cliConfig{}, err
	}
	if fs.NArg() != 0 {
		return cliConfig{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	runsSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "runs" {
			runsSet = true
		}
	})
	if cfg.accept && runsSet {
		return cliConfig{}, errors.New("-accept cannot be combined with -runs")
	}
	if cfg.accept && cfg.ratiosOut != "" {
		return cliConfig{}, errors.New("-accept cannot be combined with -ratios-out")
	}
	if cfg.accept && cfg.offset != 0 {
		return cliConfig{}, errors.New("-accept cannot be combined with -offset")
	}
	if cfg.accept && cfg.only != "" {
		return cliConfig{}, errors.New("-accept cannot be combined with -only")
	}
	if cfg.runs < 1 || cfg.runs > maxRuns {
		return cliConfig{}, fmt.Errorf("-runs must be between 1 and %d, got %d", maxRuns, cfg.runs)
	}
	return cfg, nil
}

func extractRatios(results []workloadResult) (runRatios, error) {
	out := runRatios{Workloads: make([]workloadRatio, 0, len(results))}
	for _, r := range results {
		chiFig := r.stats[0].figure
		chkFig := r.stats[1].figure
		uncFig := r.stats[2].figure
		if !isValidRatio(chiFig) || !isValidRatio(chkFig) || !isValidRatio(uncFig) {
			return runRatios{}, fmt.Errorf("%s: non-positive figure (chidoli=%v, checked=%v, unchecked=%v)", r.spec.name, chiFig, chkFig, uncFig)
		}
		for v := 0; v < 3; v++ {
			if err := validatePlaceMedians(r.stats[v].placeMedians); err != nil {
				return runRatios{}, fmt.Errorf("%s (%s): %w", r.spec.name, versionNames[v], err)
			}
		}
		out.Workloads = append(out.Workloads, workloadRatio{
			Name:      r.spec.name,
			Checked:   chiFig / chkFig,
			Unchecked: chiFig / uncFig,
			Places: placeMedians{
				Chidoli:   r.stats[0].placeMedians,
				Checked:   r.stats[1].placeMedians,
				Unchecked: r.stats[2].placeMedians,
			},
		})
	}
	return out, nil
}

func writeRatiosFile(path string, ratios runRatios) error {
	data, err := json.Marshal(ratios)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func readRatiosFile(path string) (runRatios, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return runRatios{}, err
	}
	var ratios runRatios
	if err := json.Unmarshal(data, &ratios); err != nil {
		return runRatios{}, fmt.Errorf("decode ratios file: %w", err)
	}
	return ratios, nil
}

func medianFloat64(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sorted := append([]float64(nil), vals...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

func evaluateAccept(specs []workloadSpec, runs []runRatios) (acceptResult, error) {
	if len(runs) != acceptRuns {
		return acceptResult{}, fmt.Errorf("got %d runs, want %d", len(runs), acceptRuns)
	}
	byRun := make([]map[string]workloadRatio, acceptRuns)
	for i, rr := range runs {
		m := make(map[string]workloadRatio, len(rr.Workloads))
		for _, wr := range rr.Workloads {
			if _, dup := m[wr.Name]; dup {
				return acceptResult{}, fmt.Errorf("run %d: duplicate workload %q", i+1, wr.Name)
			}
			m[wr.Name] = wr
		}
		byRun[i] = m
	}

	res := acceptResult{
		rows:        make([]acceptRow, 0, len(specs)*2),
		places:      make([]acceptPlaceRow, 0, len(specs)*acceptRuns*3),
		placeRatios: make([]acceptPlaceRatioRow, 0, len(specs)*2),
	}
	for _, spec := range specs {
		var chkRatios, uncRatios [acceptRuns]float64
		var chkPlaceRatios, uncPlaceRatios [numPlaces][acceptRuns]float64
		for i := 0; i < acceptRuns; i++ {
			wr, ok := byRun[i][spec.name]
			if !ok {
				return acceptResult{}, fmt.Errorf("run %d: missing workload %q", i+1, spec.name)
			}
			if !isValidRatio(wr.Checked) || !isValidRatio(wr.Unchecked) {
				return acceptResult{}, fmt.Errorf("run %d: invalid ratio for %q (checked=%v, unchecked=%v)",
					i+1, spec.name, wr.Checked, wr.Unchecked)
			}
			byVer := wr.placesByVersion()
			for v := 0; v < 3; v++ {
				if err := validatePlaceMedians(byVer[v]); err != nil {
					return acceptResult{}, fmt.Errorf("run %d: %q (%s): %w", i+1, spec.name, versionNames[v], err)
				}
			}
			chiMean := meanPlaces(byVer[0])
			wantChecked := chiMean / meanPlaces(byVer[1])
			if !ratiosAgree(wr.Checked, wantChecked) {
				return acceptResult{}, fmt.Errorf("run %d: %q: checked ratio %v disagrees with place medians (%v)",
					i+1, spec.name, wr.Checked, wantChecked)
			}
			wantUnchecked := chiMean / meanPlaces(byVer[2])
			if !ratiosAgree(wr.Unchecked, wantUnchecked) {
				return acceptResult{}, fmt.Errorf("run %d: %q: unchecked ratio %v disagrees with place medians (%v)",
					i+1, spec.name, wr.Unchecked, wantUnchecked)
			}

			chkRatios[i] = wantChecked
			uncRatios[i] = wantUnchecked
			for v := 0; v < 3; v++ {
				res.places = append(res.places, acceptPlaceRow{
					workload: spec.name,
					run:      i + 1,
					version:  versionNames[v],
					places:   byVer[v],
				})
			}
			for p := 0; p < numPlaces; p++ {
				chkPlaceRatios[p][i] = byVer[0][p] / byVer[1][p]
				uncPlaceRatios[p][i] = byVer[0][p] / byVer[2][p]
			}
		}

		chkMed := medianFloat64(chkRatios[:])
		res.rows = append(res.rows, acceptRow{
			workload: spec.name,
			baseline: "checked C",
			ratios:   chkRatios,
			median:   chkMed,
			target:   spec.targetChecked,
			binding:  true,
			met:      chkMed <= spec.targetChecked,
		})

		uncMed := medianFloat64(uncRatios[:])
		res.rows = append(res.rows, acceptRow{
			workload: spec.name,
			baseline: "unchecked C",
			ratios:   uncRatios,
			median:   uncMed,
			target:   spec.targetUnchecked,
			binding:  false,
			met:      uncMed <= spec.targetUnchecked,
		})

		res.placeRatios = append(res.placeRatios,
			makePlaceRatioRow(spec.name, "checked C", chkPlaceRatios),
			makePlaceRatioRow(spec.name, "unchecked C", uncPlaceRatios),
		)
	}
	return res, nil
}

func makePlaceRatioRow(workload, baseline string, byPlace [numPlaces][acceptRuns]float64) acceptPlaceRatioRow {
	var med [numPlaces]float64
	for p := 0; p < numPlaces; p++ {
		med[p] = medianFloat64(byPlace[p][:])
	}
	maxVal := med[0]
	for _, v := range med[1:] {
		if v > maxVal {
			maxVal = v
		}
	}
	return acceptPlaceRatioRow{
		workload: workload,
		baseline: baseline,
		places:   med,
		max:      maxVal,
	}
}

func meanPlaces(m [numPlaces]float64) float64 {
	var sum float64
	for _, v := range m {
		sum += v
	}
	return sum / float64(numPlaces)
}

func validatePlaceMedians(m [numPlaces]float64) error {
	allZero := true
	for _, v := range m {
		if v != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return errors.New("missing place medians")
	}
	for p, v := range m {
		if !isValidRatio(v) {
			return fmt.Errorf("invalid place median at +%d B (%v)", placeShifts[p], v)
		}
	}
	return nil
}

func ratiosAgree(ratio, fromPlaces float64) bool {
	return math.Abs(ratio-fromPlaces) <= placeRatioRelTol*fromPlaces
}

func isValidRatio(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
}

func acceptExitCode(rows []acceptRow) int {
	for _, r := range rows {
		if r.binding && !r.met {
			return 1
		}
	}
	return 0
}

func fmtMedian(median, target float64) string {
	if median <= target {
		return fmt.Sprintf("%.3fx", median)
	}
	for prec := 3; prec <= 17; prec++ {
		ms := strconv.FormatFloat(median, 'f', prec, 64)
		ts := strconv.FormatFloat(target, 'f', prec, 64)
		if ms != ts {
			return ms + "x"
		}
	}
	return strconv.FormatFloat(median, 'g', -1, 64) + "x"
}

func runAccept(cc string) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 2, fmt.Errorf("locate executable: %w", err)
	}
	tmpDir, err := os.MkdirTemp("", "chidoli-rt-accept-*")
	if err != nil {
		return 2, err
	}
	defer os.RemoveAll(tmpDir)

	runs := make([]runRatios, 0, acceptRuns)
	for i := 0; i < acceptRuns; i++ {
		outPath := filepath.Join(tmpDir, fmt.Sprintf("run-%d.json", i+1))
		cmd := exec.Command(exe, acceptArgs(i, outPath)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg != "" {
				return 2, fmt.Errorf("acceptance run %d/%d failed: %v\n%s", i+1, acceptRuns, err, msg)
			}
			return 2, fmt.Errorf("acceptance run %d/%d failed: %v", i+1, acceptRuns, err)
		}
		rr, err := readRatiosFile(outPath)
		if err != nil {
			return 2, fmt.Errorf("acceptance run %d/%d: %w", i+1, acceptRuns, err)
		}
		runs = append(runs, rr)
	}

	res, err := evaluateAccept(defaultWorkloads, runs)
	if err != nil {
		return 2, err
	}
	if err := writeAcceptReport(os.Stdout, cc, res); err != nil {
		return 2, fmt.Errorf("write acceptance report: %w", err)
	}
	return acceptExitCode(res.rows), nil
}

func placeShiftHeaders() string {
	var b strings.Builder
	for _, s := range placeShifts {
		fmt.Fprintf(&b, " +%d B |", s)
	}
	return b.String()
}

func writeAcceptReport(w io.Writer, cc string, res acceptResult) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Chidoli Run-Time Acceptance Report\n\n")
	writeMachineInfo(&buf, cc, acceptPlaceRuns)
	fmt.Fprintf(&buf, "- Acceptance runs: %d separate benchmark processes (D19)\n\n", acceptRuns)

	fmt.Fprintln(&buf, "## Ratios (median of 5 runs vs D19 figures)")
	fmt.Fprintln(&buf)
	fmt.Fprintln(&buf, "Medians are compared without rounding; the table rounds them.")
	fmt.Fprintln(&buf)
	fmt.Fprintln(&buf, "| Workload | Baseline | Run 1 | Run 2 | Run 3 | Run 4 | Run 5 | Median | Target | Kind | Status |")
	fmt.Fprintln(&buf, "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- | --- |")

	var missedGoals []acceptRow
	for _, r := range res.rows {
		kind := "goal"
		if r.binding {
			kind = "binding"
		}
		status := "missed"
		if r.met {
			status = "met"
		}
		if !r.binding && !r.met {
			missedGoals = append(missedGoals, r)
		}
		fmt.Fprintf(&buf, "| %s | %s | %.3fx | %.3fx | %.3fx | %.3fx | %.3fx | %s | %.2fx | %s | %s |\n",
			r.workload, r.baseline,
			r.ratios[0], r.ratios[1], r.ratios[2], r.ratios[3], r.ratios[4],
			fmtMedian(r.median, r.target), r.target, kind, status)
	}

	if len(missedGoals) > 0 {
		fmt.Fprintln(&buf)
		fmt.Fprintln(&buf, "Missed goals:")
		for _, r := range missedGoals {
			fmt.Fprintf(&buf, "- `%s` vs %s (median %s, goal %.2fx)\n",
				r.workload, r.baseline, fmtMedian(r.median, r.target), r.target)
		}
		fmt.Fprintln(&buf)
		fmt.Fprintln(&buf, "The cause of each missed goal belongs in the acceptance pull request.")
	}

	shiftHdr := placeShiftHeaders()
	fmt.Fprintln(&buf)
	fmt.Fprintln(&buf, "## Medians by Code Place")
	fmt.Fprintln(&buf)
	fmt.Fprintln(&buf, "Both code-place sections are a record only: the decision uses the ratios above, and place +N of one version is not the same loop position as place +N of another.")
	fmt.Fprintln(&buf)
	fmt.Fprintf(&buf, "| Workload | Run | Version |%s Slowest / fastest |\n", shiftHdr)
	fmt.Fprintln(&buf, "| --- | ---: | --- |"+strings.Repeat(" ---: |", numPlaces+1))
	for _, r := range res.places {
		fmt.Fprintf(&buf, "| %s | %d | %s |", r.workload, r.run, r.version)
		for _, v := range r.places {
			fmt.Fprintf(&buf, " %.1fns |", v)
		}
		fmt.Fprintf(&buf, " %s |\n", fmtPlaceSpread(r.places))
	}

	fmt.Fprintln(&buf)
	fmt.Fprintln(&buf, "## Ratios by Code Place")
	fmt.Fprintln(&buf)
	fmt.Fprintf(&buf, "| Workload | Baseline |%s Max |\n", shiftHdr)
	fmt.Fprintln(&buf, "| --- | --- |"+strings.Repeat(" ---: |", numPlaces+1))
	for _, r := range res.placeRatios {
		fmt.Fprintf(&buf, "| %s | %s |", r.workload, r.baseline)
		for _, v := range r.places {
			fmt.Fprintf(&buf, " %.3fx |", v)
		}
		fmt.Fprintf(&buf, " %.3fx |\n", r.max)
	}

	_, err := buf.WriteTo(w)
	return err
}

// acceptArgs returns the arguments of acceptance process i (from 0). Each
// process starts its rotation of the three versions on a different one, so
// that no version is always run first (D19).
func acceptArgs(i int, outPath string) []string {
	return []string{"-runs", strconv.Itoa(acceptPlaceRuns), "-ratios-out", outPath, "-offset", strconv.Itoa(i)}
}
