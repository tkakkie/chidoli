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
	defaultRuns     = 1
	acceptPlaceRuns = 3
	acceptRuns      = 5
	usageLine       = "usage: runtime [-runs N] | runtime -accept"
)

type cliConfig struct {
	runs      int
	accept    bool
	ratiosOut string
	offset    int
}

type runRatios struct {
	Workloads []workloadRatio `json:"workloads"`
}

type workloadRatio struct {
	Name      string  `json:"name"`
	Checked   float64 `json:"checked"`
	Unchecked float64 `json:"unchecked"`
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

func parseArgs(args []string) (cliConfig, error) {
	fs := flag.NewFlagSet("runtime", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var cfg cliConfig
	fs.IntVar(&cfg.runs, "runs", defaultRuns, "number of repetitions per place")
	fs.BoolVar(&cfg.accept, "accept", false, "run five separate benchmark processes and evaluate D19 targets")
	fs.StringVar(&cfg.ratiosOut, "ratios-out", "", "internal: write unrounded ratios to path")
	fs.IntVar(&cfg.offset, "offset", 0, "internal: shift which version runs first at each place")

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
	if cfg.runs < 1 {
		return cliConfig{}, fmt.Errorf("-runs must be at least 1, got %d", cfg.runs)
	}
	return cfg, nil
}

func extractRatios(results []workloadResult) (runRatios, error) {
	out := runRatios{Workloads: make([]workloadRatio, 0, len(results))}
	for _, r := range results {
		chiFig := r.stats[0].figure
		chkFig := r.stats[1].figure
		uncFig := r.stats[2].figure
		if chkFig <= 0 || uncFig <= 0 {
			return runRatios{}, fmt.Errorf("%s: non-positive baseline figure (checked=%v, unchecked=%v)", r.spec.name, chkFig, uncFig)
		}
		out.Workloads = append(out.Workloads, workloadRatio{
			Name:      r.spec.name,
			Checked:   chiFig / chkFig,
			Unchecked: chiFig / uncFig,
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

func evaluateAccept(specs []workloadSpec, runs []runRatios) ([]acceptRow, error) {
	if len(runs) != acceptRuns {
		return nil, fmt.Errorf("got %d runs, want %d", len(runs), acceptRuns)
	}
	byRun := make([]map[string]workloadRatio, acceptRuns)
	for i, rr := range runs {
		m := make(map[string]workloadRatio, len(rr.Workloads))
		for _, wr := range rr.Workloads {
			if _, dup := m[wr.Name]; dup {
				return nil, fmt.Errorf("run %d: duplicate workload %q", i+1, wr.Name)
			}
			m[wr.Name] = wr
		}
		byRun[i] = m
	}

	rows := make([]acceptRow, 0, len(specs)*2)
	for _, spec := range specs {
		var chkRatios, uncRatios [acceptRuns]float64
		for i := 0; i < acceptRuns; i++ {
			wr, ok := byRun[i][spec.name]
			if !ok {
				return nil, fmt.Errorf("run %d: missing workload %q", i+1, spec.name)
			}
			if !isValidRatio(wr.Checked) || !isValidRatio(wr.Unchecked) {
				return nil, fmt.Errorf("run %d: invalid ratio for %q (checked=%v, unchecked=%v)",
					i+1, spec.name, wr.Checked, wr.Unchecked)
			}
			chkRatios[i] = wr.Checked
			uncRatios[i] = wr.Unchecked
		}

		chkMed := medianFloat64(chkRatios[:])
		rows = append(rows, acceptRow{
			workload: spec.name,
			baseline: "checked C",
			ratios:   chkRatios,
			median:   chkMed,
			target:   spec.targetChecked,
			binding:  true,
			met:      chkMed <= spec.targetChecked,
		})

		uncMed := medianFloat64(uncRatios[:])
		rows = append(rows, acceptRow{
			workload: spec.name,
			baseline: "unchecked C",
			ratios:   uncRatios,
			median:   uncMed,
			target:   spec.targetUnchecked,
			binding:  false,
			met:      uncMed <= spec.targetUnchecked,
		})
	}
	return rows, nil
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

	rows, err := evaluateAccept(defaultWorkloads, runs)
	if err != nil {
		return 2, err
	}
	if err := writeAcceptReport(os.Stdout, cc, rows); err != nil {
		return 2, fmt.Errorf("write acceptance report: %w", err)
	}
	return acceptExitCode(rows), nil
}

func writeAcceptReport(w io.Writer, cc string, rows []acceptRow) error {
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
	for _, r := range rows {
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

	_, err := buf.WriteTo(w)
	return err
}

// acceptArgs returns the arguments of acceptance process i (from 0). Each
// process starts its rotation of the three versions on a different one, so
// that no version is always run first (D19).
func acceptArgs(i int, outPath string) []string {
	return []string{"-runs", strconv.Itoa(acceptPlaceRuns), "-ratios-out", outPath, "-offset", strconv.Itoa(i)}
}
