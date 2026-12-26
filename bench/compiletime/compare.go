package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type config struct {
	runs     int
	baseline string
	scale    bool
	jsonOut  string
	previous string
}

type stats struct {
	med float64
	iqr float64
}

type compareRow struct {
	item    string
	bytes   bool // medians and IQRs are bytes, not durations
	hasBase bool
	base    stats
	cur     stats
	result  string
}

type jsonReport struct {
	CalibrationNS      int64      `json:"calibration_ns"`
	Factor             float64    `json:"factor"`
	Items              []jsonItem `json:"items"`
	MissedThreeInARow  []string   `json:"missed_three_in_a_row"`
	ConfirmOnReference []string   `json:"confirm_on_reference"`
}

const feTimeLinearityItem = "1: Front-end time linearity (max growth/r)"

type jsonItem struct {
	Name      string  `json:"name"`
	Unit      string  `json:"unit"`
	Median    float64 `json:"median"`
	Undefined bool    `json:"-"`
	IQR       float64 `json:"iqr"`
	Target    float64 `json:"target"`
	Status    string  `json:"status"`
}

func (it jsonItem) MarshalJSON() ([]byte, error) {
	if !it.Undefined {
		type plain jsonItem
		return json.Marshal(plain(it))
	}
	return json.Marshal(struct {
		Name   string  `json:"name"`
		Unit   string  `json:"unit"`
		Median string  `json:"median"`
		IQR    float64 `json:"iqr"`
		Target float64 `json:"target"`
		Status string  `json:"status"`
	}{
		Name:   it.Name,
		Unit:   it.Unit,
		Median: "undefined",
		IQR:    it.IQR,
		Target: it.Target,
		Status: it.Status,
	})
}

func (it *jsonItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name   string          `json:"name"`
		Unit   string          `json:"unit"`
		Median json.RawMessage `json:"median"`
		IQR    float64         `json:"iqr"`
		Target float64         `json:"target"`
		Status string          `json:"status"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*it = jsonItem{
		Name:   raw.Name,
		Unit:   raw.Unit,
		IQR:    raw.IQR,
		Target: raw.Target,
		Status: raw.Status,
	}
	if len(raw.Median) == 0 || string(raw.Median) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(raw.Median, &s); err == nil {
		if s != "undefined" {
			return fmt.Errorf("invalid median %q", s)
		}
		it.Undefined = true
		return nil
	}
	return json.Unmarshal(raw.Median, &it.Median)
}

const maxRuns = 1000

func validateConfig(cfg config, refCal time.Duration) ([]string, error) {
	if cfg.runs < 1 || cfg.runs > maxRuns {
		return nil, fmt.Errorf("-runs must be between 1 and %d", maxRuns)
	}
	if cfg.scale && refCal <= 0 {
		return nil, errors.New("-scale requires a positive referenceCalibration")
	}
	if cfg.previous == "" {
		return nil, nil
	}
	parts := strings.Split(cfg.previous, ",")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return nil, errors.New("-previous requires two comma-separated file paths")
	}
	p1, p2 := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if err := checkDistinctPreviousPaths(p1, p2); err != nil {
		return nil, err
	}
	return []string{p1, p2}, nil
}

func checkDistinctPreviousPaths(p1, p2 string) error {
	if p1 == p2 {
		return errors.New("-previous requires two distinct files")
	}
	info1, err1 := os.Stat(p1)
	info2, err2 := os.Stat(p2)
	if err1 == nil && err2 == nil && os.SameFile(info1, info2) {
		return errors.New("-previous requires two distinct files")
	}
	return nil
}

func readPreviousReports(p1, p2 string) (jsonReport, jsonReport, error) {
	if err := checkDistinctPreviousPaths(p1, p2); err != nil {
		return jsonReport{}, jsonReport{}, err
	}
	r1, err := readJSON(p1)
	if err != nil {
		return jsonReport{}, jsonReport{}, err
	}
	r2, err := readJSON(p2)
	if err != nil {
		return jsonReport{}, jsonReport{}, err
	}
	return r1, r2, nil
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// slowdownCounts reports whether cur is slower than base by more than 5% of
// base's median and by more than twice the larger of the two IQRs.
func slowdownCounts(base, cur stats) bool {
	if base.med <= 0 {
		return false
	}
	diff := cur.med - base.med
	if diff <= 0 {
		return false
	}
	return diff*20 > base.med && diff > 2*maxFloat(base.iqr, cur.iqr)
}

func atLeastTenPercent(base, cur stats) bool {
	if base.med <= 0 {
		return false
	}
	diff := cur.med - base.med
	return diff > 0 && diff*10 >= base.med
}

func isRegression(firstBase, firstCur, secondBase, secondCur stats) bool {
	return slowdownCounts(firstBase, firstCur) &&
		slowdownCounts(secondBase, secondCur) &&
		atLeastTenPercent(firstBase, firstCur) &&
		atLeastTenPercent(secondBase, secondCur)
}

// exitCode is 2 for an error, 3 for a reproduced regression and 1 for a missed
// target, the linearity of the generated C and of the front end included.
func exitCode(hasErr, hasRegression, anyTargetMissed bool) int {
	if hasErr {
		return 2
	}
	if hasRegression {
		return 3
	}
	if anyTargetMissed {
		return 1
	}
	return 0
}

// measureAlternating runs 1 warm-up and runs timed iterations for both versions,
// alternating the two versions run by run and alternating which goes first.
// If runBase is nil or fails at any step, baseline is dropped (hasBase=false)
// and runCur still completes all its runs. Any error from runCur is returned.
func measureAlternating(
	runs int,
	startBaseFirst bool,
	runBase, runCur func(iter int) (time.Duration, error),
) (base, cur stats, hasBase bool, err error) {
	bs, cs, hasBase, err := alternate(runs, startBaseFirst, runBase, runCur)
	if err != nil {
		return stats{}, stats{}, false, err
	}
	cur = summarizeDurations(cs)
	if !hasBase {
		return stats{}, cur, false, nil
	}
	return summarizeDurations(bs), cur, true, nil
}

// alternate is measureAlternating for any kind of sample: it returns the
// samples of the timed runs.
func alternate[T any](
	runs int,
	startBaseFirst bool,
	runBase, runCur func(iter int) (T, error),
) (baseSamples, curSamples []T, hasBase bool, err error) {
	baseOK := runBase != nil
	runPair := func(iter int, baseFirst bool) (bd, cd T, curErr error) {
		stepBase := func() {
			if !baseOK {
				return
			}
			d, berr := runBase(iter)
			if berr != nil {
				baseOK = false
				return
			}
			bd = d
		}
		stepCur := func() {
			cd, curErr = runCur(iter)
		}
		if baseFirst {
			stepBase()
			stepCur()
		} else {
			stepCur()
			if curErr == nil {
				stepBase()
			}
		}
		return bd, cd, curErr
	}

	if _, _, curErr := runPair(-1, startBaseFirst); curErr != nil {
		return nil, nil, false, fmt.Errorf("warm-up: %w", curErr)
	}
	baseSamples = make([]T, runs)
	curSamples = make([]T, runs)
	for i := 0; i < runs; i++ {
		baseFirst := startBaseFirst
		if i%2 == 1 {
			baseFirst = !baseFirst
		}
		bd, cd, curErr := runPair(i, baseFirst)
		if curErr != nil {
			return nil, nil, false, fmt.Errorf("run %d: %w", i+1, curErr)
		}
		if baseOK {
			baseSamples[i] = bd
		}
		curSamples[i] = cd
	}
	if !baseOK {
		return nil, curSamples, false, nil
	}
	return baseSamples, curSamples, true, nil
}

var errBaselineRemeasure = errors.New("baseline failed during slowdown re-measurement")

// comparisonOutcome is what all comparisons of a run mean for its exit code.
type comparisonOutcome struct {
	regression, measurementFailed bool
}

// add records one comparison. A failed re-measurement fails the run only at
// its end, so that the report still has every row; any other error is returned.
func (o *comparisonOutcome) add(regression bool, err error) error {
	o.regression = o.regression || regression
	if errors.Is(err, errBaselineRemeasure) {
		fmt.Fprintf(os.Stderr, "compiletime: %v\n", err)
		o.measurementFailed = true
		return nil
	}
	return err
}

func (o comparisonOutcome) exitCode(missed bool) int {
	return exitCode(o.measurementFailed, o.regression, missed)
}

func compareItem(
	item string,
	runs int,
	startBaseFirst bool,
	runBase, runCur func(iter int) (time.Duration, error),
) (cur stats, cmp compareRow, reg bool, err error) {
	b1, c1, hasBase, err := measureAlternating(runs, startBaseFirst, runBase, runCur)
	if err != nil {
		return stats{}, compareRow{}, false, err
	}
	if !hasBase {
		return c1, compareRow{item: item, cur: c1, result: "no baseline"}, false, nil
	}
	if !slowdownCounts(b1, c1) {
		return c1, compareRow{item: item, hasBase: true, base: b1, cur: c1, result: "ok"}, false, nil
	}

	// Slowdown counts: measure once more in full.
	b2, c2, hasBase2, err := measureAlternating(runs, !startBaseFirst, runBase, runCur)
	if err != nil {
		return stats{}, compareRow{}, false, err
	}
	if !hasBase2 {
		return c1, compareRow{item: item, hasBase: true, base: b1, cur: c1, result: "slowdown (re-measurement failed)"}, false, fmt.Errorf("%w: %s", errBaselineRemeasure, item)
	}
	if isRegression(b1, c1, b2, c2) {
		return c1, compareRow{item: item, hasBase: true, base: b2, cur: c2, result: "regression"}, true, nil
	}
	res := "slowdown (not reproduced)"
	if slowdownCounts(b2, c2) {
		res = "slowdown"
	}
	return c1, compareRow{item: item, hasBase: true, base: b2, cur: c2, result: res}, false, nil
}

func readJSON(path string) (jsonReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return jsonReport{}, err
	}
	var rep jsonReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return jsonReport{}, fmt.Errorf("decode %s: %w", path, err)
	}
	if rep.Items == nil {
		return jsonReport{}, fmt.Errorf("decode %s: missing items", path)
	}
	seen := make(map[string]bool, len(rep.Items))
	for i, it := range rep.Items {
		if strings.TrimSpace(it.Name) == "" {
			return jsonReport{}, fmt.Errorf("decode %s: item %d has empty name", path, i)
		}
		if seen[it.Name] {
			return jsonReport{}, fmt.Errorf("decode %s: duplicate item %q", path, it.Name)
		}
		seen[it.Name] = true
		switch it.Status {
		case "pass", "miss", "recorded":
		default:
			return jsonReport{}, fmt.Errorf("decode %s: item %q has unknown status %q", path, it.Name, it.Status)
		}
	}
	return rep, nil
}

func writeJSON(path string, rep jsonReport) error {
	if rep.MissedThreeInARow == nil {
		rep.MissedThreeInARow = []string{}
	}
	if rep.ConfirmOnReference == nil {
		rep.ConfirmOnReference = []string{}
	}
	if rep.Items == nil {
		rep.Items = []jsonItem{}
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func missedThreeInARow(cur []jsonItem, prev1, prev2 jsonReport) (missed, confirmOnRef []string) {
	missedSet := func(rep jsonReport) map[string]bool {
		m := make(map[string]bool, len(rep.Items))
		for _, it := range rep.Items {
			if it.Status == "miss" {
				m[it.Name] = true
			}
		}
		return m
	}
	m1, m2 := missedSet(prev1), missedSet(prev2)
	missed = []string{}
	confirmOnRef = []string{}
	for _, it := range cur {
		if it.Status == "miss" && m1[it.Name] && m2[it.Name] {
			if it.Name == feTimeLinearityItem {
				confirmOnRef = append(confirmOnRef, it.Name)
			} else {
				missed = append(missed, it.Name)
			}
		}
	}
	return missed, confirmOnRef
}
