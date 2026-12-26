package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMedianFloat64(t *testing.T) {
	cases := []struct {
		name string
		in   []float64
		want float64
	}{
		{"sorted", []float64{1.01, 1.02, 1.03, 1.04, 1.05}, 1.03},
		{"unsorted", []float64{1.09, 1.01, 1.05, 1.02, 1.07}, 1.05},
		{"reverse", []float64{2.0, 1.8, 1.6, 1.4, 1.2}, 1.6},
		{"duplicates", []float64{1.05, 1.05, 1.05, 1.04, 1.06}, 1.05},
		{"unrounded", []float64{1.04, 1.0504, 1.06, 1.03, 1.07}, 1.0504},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := append([]float64(nil), tc.in...)
			got := medianFloat64(tc.in)
			if got != tc.want {
				t.Fatalf("medianFloat64(%v) = %v, want %v", tc.in, got, tc.want)
			}
			for i := range orig {
				if tc.in[i] != orig[i] {
					t.Fatalf("medianFloat64 mutated input at %d: got %v, want %v", i, tc.in, orig)
				}
			}
		})
	}
}

func makeWorkloadRatio(name string, checked, unchecked float64) workloadRatio {
	chi := 1000.0
	chk := chi / checked
	unc := chi / unchecked
	return workloadRatio{
		Name:      name,
		Checked:   checked,
		Unchecked: unchecked,
		Places: placeMedians{
			Chidoli:   [numPlaces]float64{chi, chi, chi, chi},
			Checked:   [numPlaces]float64{chk, chk, chk, chk},
			Unchecked: [numPlaces]float64{unc, unc, unc, unc},
		},
	}
}

func makeWorkloadRatioFromPlaces(name string, p placeMedians) workloadRatio {
	chiMean := meanPlaces(p.Chidoli)
	return workloadRatio{
		Name:      name,
		Checked:   chiMean / meanPlaces(p.Checked),
		Unchecked: chiMean / meanPlaces(p.Unchecked),
		Places:    p,
	}
}

func makeFiveRuns(specs []workloadSpec, checked, unchecked [acceptRuns]float64) []runRatios {
	runs := make([]runRatios, acceptRuns)
	for i := 0; i < acceptRuns; i++ {
		wrs := make([]workloadRatio, len(specs))
		for j, s := range specs {
			wrs[j] = makeWorkloadRatio(s.name, checked[i], unchecked[i])
		}
		runs[i] = runRatios{Workloads: wrs}
	}
	return runs
}

func TestEvaluateAcceptExactAndJustAbove(t *testing.T) {
	specs := []workloadSpec{
		{name: "particles_aos", targetChecked: 1.05, targetUnchecked: 1.10},
	}

	t.Run("met at exact figure", func(t *testing.T) {
		runs := makeFiveRuns(
			specs,
			[acceptRuns]float64{1.02, 1.08, 1.05, 1.04, 1.06},
			[acceptRuns]float64{1.12, 1.09, 1.10, 1.08, 1.15},
		)
		res, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
		rows := res.rows
		if len(rows) != 2 {
			t.Fatalf("got %d rows, want 2", len(rows))
		}
		if !rows[0].binding || !rows[0].met || rows[0].median != 1.05 {
			t.Fatalf("checked row = %+v, want binding met at 1.05", rows[0])
		}
		if rows[1].binding || !rows[1].met || rows[1].median != 1.10 {
			t.Fatalf("unchecked row = %+v, want goal met at 1.10", rows[1])
		}
		if code := acceptExitCode(rows); code != 0 {
			t.Fatalf("acceptExitCode = %d, want 0", code)
		}
	})

	t.Run("missed just above figure without rounding", func(t *testing.T) {
		justAboveChecked := 1.0504
		justAboveUnchecked := math.Nextafter(1.10, 2.0)
		runs := makeFiveRuns(
			specs,
			[acceptRuns]float64{1.04, 1.06, justAboveChecked, 1.03, 1.07},
			[acceptRuns]float64{1.09, 1.11, justAboveUnchecked, 1.08, 1.12},
		)
		res, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
		rows := res.rows
		if rows[0].met {
			t.Fatalf("checked row unexpectedly met: median=%g target=%g", rows[0].median, rows[0].target)
		}
		if rows[1].met {
			t.Fatalf("unchecked row unexpectedly met: median=%.17g target=%.17g", rows[1].median, rows[1].target)
		}
		if code := acceptExitCode(rows); code != 1 {
			t.Fatalf("acceptExitCode = %d, want 1", code)
		}
	})
}

func TestAcceptExitCode(t *testing.T) {
	specs := []workloadSpec{
		{name: "particles_aos", targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "integers", targetChecked: 1.05, targetUnchecked: 1.50},
	}

	t.Run("goal missed alone gives status 0", func(t *testing.T) {
		runs := make([]runRatios, acceptRuns)
		for i := 0; i < acceptRuns; i++ {
			runs[i] = runRatios{Workloads: []workloadRatio{
				makeWorkloadRatio("particles_aos", 1.02, 1.08),
				makeWorkloadRatio("integers", 1.04, 1.65),
			}}
		}
		res, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
		if code := acceptExitCode(res.rows); code != 0 {
			t.Fatalf("acceptExitCode = %d, want 0", code)
		}
	})

	t.Run("binding missed gives status 1", func(t *testing.T) {
		runs := make([]runRatios, acceptRuns)
		for i := 0; i < acceptRuns; i++ {
			runs[i] = runRatios{Workloads: []workloadRatio{
				makeWorkloadRatio("particles_aos", 1.02, 1.08),
				makeWorkloadRatio("integers", 1.0501, 1.20),
			}}
		}
		res, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
		if code := acceptExitCode(res.rows); code != 1 {
			t.Fatalf("acceptExitCode = %d, want 1", code)
		}
	})
}

func TestFmtMedian(t *testing.T) {
	cases := []struct {
		name   string
		median float64
		target float64
		want   string
	}{
		{"met exact", 1.05, 1.05, "1.050x"},
		{"met below", 1.0499, 1.05, "1.050x"},
		{"missed clear", 1.051, 1.05, "1.051x"},
		{"missed rounds up at 3", 1.0506, 1.05, "1.051x"},
		{"missed needs 4 decimals", 1.0504, 1.05, "1.0504x"},
		{"missed needs 7 decimals", 1.0500001, 1.05, "1.0500001x"},
		{"missed ulp above", math.Nextafter(1.05, 2.0), 1.05, "1.0500000000000003x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fmtMedian(tc.median, tc.target)
			if got != tc.want {
				t.Fatalf("fmtMedian(%g, %g) = %q, want %q", tc.median, tc.target, got, tc.want)
			}
		})
	}
}

func TestWriteAcceptReportMissedGoals(t *testing.T) {
	rows := []acceptRow{
		{
			workload: "particles_aos",
			baseline: "checked C",
			ratios:   [acceptRuns]float64{1.01, 1.02, 1.03, 1.04, 1.05},
			median:   1.03,
			target:   1.05,
			binding:  true,
			met:      true,
		},
		{
			workload: "integers",
			baseline: "unchecked C",
			ratios:   [acceptRuns]float64{1.49, 1.5004, 1.51, 1.50, 1.52},
			median:   1.5004,
			target:   1.50,
			binding:  false,
			met:      false,
		},
	}

	var buf bytes.Buffer
	if err := writeAcceptReport(&buf, "cc", acceptResult{rows: rows}); err != nil {
		t.Fatalf("writeAcceptReport unexpected error: %v", err)
	}
	out := buf.String()

	for _, want := range []string{
		"Repetitions per place: 3 (4 code places: +0, +16, +32, +48 bytes; 12 runs per version",
		"## Ratios (median of 5 runs vs D19 figures)",
		"Medians are compared without rounding; the table rounds them.",
		"| particles_aos | checked C |",
		"| binding | met |",
		"| integers | unchecked C |",
		"| 1.5004x | 1.50x | goal | missed |",
		"Missed goals:",
		"`integers` vs unchecked C",
		"acceptance pull request",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\nfull report:\n%s", want, out)
		}
	}
}

type failingWriter struct {
	err error
}

func (f failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestWriteAcceptReportWriteError(t *testing.T) {
	wantErr := errors.New("disk full")
	rows := []acceptRow{
		{
			workload: "particles_aos",
			baseline: "checked C",
			ratios:   [acceptRuns]float64{1.01, 1.02, 1.03, 1.04, 1.05},
			median:   1.03,
			target:   1.05,
			binding:  true,
			met:      true,
		},
	}

	err := writeAcceptReport(failingWriter{err: wantErr}, "cc", acceptResult{rows: rows})
	if !errors.Is(err, wantErr) {
		t.Fatalf("writeAcceptReport error = %v, want %v", err, wantErr)
	}
}

func TestParseArgs(t *testing.T) {
	valid := []struct {
		name string
		args []string
		want cliConfig
	}{
		{"default", nil, cliConfig{runs: 1}},
		{"runs", []string{"-runs", "3"}, cliConfig{runs: 3}},
		{"runs max", []string{"-runs", "1000"}, cliConfig{runs: 1000}},
		{"accept", []string{"-accept"}, cliConfig{runs: defaultRuns, accept: true}},
		{"only", []string{"-only", "sprites"}, cliConfig{runs: 1, only: "sprites"}},
		{"ratios-out", []string{"-ratios-out", "/tmp/r.json"}, cliConfig{runs: defaultRuns, ratiosOut: "/tmp/r.json"}},
		{"offset", []string{"-ratios-out", "/tmp/r.json", "-offset", "2"}, cliConfig{runs: defaultRuns, ratiosOut: "/tmp/r.json", offset: 2}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArgs(tc.args)
			if err != nil {
				t.Fatalf("parseArgs(%v) unexpected error: %v", tc.args, err)
			}
			if got != tc.want {
				t.Fatalf("parseArgs(%v) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		args []string
	}{
		{"accept with runs default", []string{"-accept", "-runs", "2"}},
		{"accept with runs other", []string{"-accept", "-runs", "3"}},
		{"accept with ratios-out", []string{"-accept", "-ratios-out", "/tmp/r.json"}},
		{"accept with only", []string{"-accept", "-only", "sprites"}},
		{"accept with offset", []string{"-accept", "-offset", "1"}},
		{"runs zero", []string{"-runs", "0"}},
		{"runs negative", []string{"-runs", "-2"}},
		{"runs above max", []string{"-runs", "1001"}},
		{"extra arg", []string{"extra"}},
		{"unknown flag", []string{"-bogus"}},
	}
	for _, tc := range invalid {
		t.Run("reject "+tc.name, func(t *testing.T) {
			if _, err := parseArgs(tc.args); err == nil {
				t.Fatalf("parseArgs(%v) succeeded, want error", tc.args)
			}
		})
	}
}

func TestRatiosFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ratios.json")
	want := runRatios{
		Workloads: []workloadRatio{
			{
				Name:      "particles_aos",
				Checked:   math.Nextafter(1.05, 2.0),
				Unchecked: 1.1000001,
				Places: placeMedians{
					Chidoli:   [numPlaces]float64{math.Nextafter(100.1, 200.0), 101.25, 102.75, 103.125},
					Checked:   [numPlaces]float64{95.5, math.Nextafter(96.3, 100.0), 97.125, 98.875},
					Unchecked: [numPlaces]float64{90.25, 91.5, 92.75, math.Nextafter(93.9, 100.0)},
				},
			},
		},
	}
	if err := writeRatiosFile(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := readRatiosFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Workloads) != 1 || got.Workloads[0] != want.Workloads[0] {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", got, want)
	}
}

func TestExtractRatios(t *testing.T) {
	chi := [numPlaces]float64{101.5, 102.5, 103.5, 104.5}
	chk := [numPlaces]float64{91.5, 92.5, 93.5, 94.5}
	unc := [numPlaces]float64{81.5, 82.5, 83.5, 84.5}
	res := []workloadResult{
		{
			spec: workloadSpec{name: "particles_aos"},
			stats: [3]versionStats{
				{figure: meanPlaces(chi), placeMedians: chi},
				{figure: meanPlaces(chk), placeMedians: chk},
				{figure: meanPlaces(unc), placeMedians: unc},
			},
		},
	}

	got, err := extractRatios(res)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Workloads) != 1 {
		t.Fatalf("got %d workloads, want 1", len(got.Workloads))
	}
	w := got.Workloads[0]
	if w.Name != "particles_aos" {
		t.Fatalf("Name = %q, want particles_aos", w.Name)
	}
	if w.Places.Chidoli != chi {
		t.Fatalf("Chidoli places = %v, want %v", w.Places.Chidoli, chi)
	}
	if w.Places.Checked != chk {
		t.Fatalf("Checked places = %v, want %v", w.Places.Checked, chk)
	}
	if w.Places.Unchecked != unc {
		t.Fatalf("Unchecked places = %v, want %v", w.Places.Unchecked, unc)
	}
	wantChk := meanPlaces(chi) / meanPlaces(chk)
	wantUnc := meanPlaces(chi) / meanPlaces(unc)
	if w.Checked != wantChk || w.Unchecked != wantUnc {
		t.Fatalf("ratios = (%v, %v), want (%v, %v)", w.Checked, w.Unchecked, wantChk, wantUnc)
	}
}

func TestWriteAcceptReportPlaces(t *testing.T) {
	specs := []workloadSpec{
		{name: "particles_aos", targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "integers", targetChecked: 1.05, targetUnchecked: 1.50},
	}
	runs := make([]runRatios, acceptRuns)
	for r := 0; r < acceptRuns; r++ {
		wrs := make([]workloadRatio, len(specs))
		for wi, spec := range specs {
			base := float64((wi+1)*10000 + (r+1)*1000)
			var p placeMedians
			for k := 0; k < numPlaces; k++ {
				p.Chidoli[k] = base + 300 + float64(k*10+r) + 0.5
				p.Checked[k] = base + 200 + float64(k*13+r*2) + 0.2
				p.Unchecked[k] = base + 100 + float64(k*17+r*3) + 0.7
			}
			wrs[wi] = makeWorkloadRatioFromPlaces(spec.name, p)
		}
		runs[r] = runRatios{Workloads: wrs}
	}

	res, err := evaluateAccept(specs, runs)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := writeAcceptReport(&buf, "cc", res); err != nil {
		t.Fatal(err)
	}
	out := buf.String()

	for _, want := range []string{
		"## Medians by Code Place",
		"Both code-place sections are a record only: the decision uses the ratios above, and place +N of one version is not the same loop position as place +N of another.",
		"| Workload | Run | Version | +0 B | +16 B | +32 B | +48 B | Slowest / fastest |",
		"## Ratios by Code Place",
		"| Workload | Baseline | +0 B | +16 B | +32 B | +48 B | Max |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\nfull report:\n%s", want, out)
		}
	}

	// Verify every (workload, run, version) row has the right values in the right cells.
	for wi, spec := range specs {
		for r := 0; r < acceptRuns; r++ {
			byVer := runs[r].Workloads[wi].placesByVersion()
			for v := 0; v < 3; v++ {
				m := byVer[v]
				wantRow := fmt.Sprintf("| %s | %d | %s | %.1fns | %.1fns | %.1fns | %.1fns | %s |",
					spec.name, r+1, versionNames[v], m[0], m[1], m[2], m[3], fmtPlaceSpread(m))
				if !strings.Contains(out, wantRow) {
					t.Errorf("report missing place row %q", wantRow)
				}
			}
		}
	}

	// Verify every (workload, baseline) row in Ratios by Code Place.
	for _, pr := range res.placeRatios {
		wantRow := fmt.Sprintf("| %s | %s | %.3fx | %.3fx | %.3fx | %.3fx | %.3fx |",
			pr.workload, pr.baseline, pr.places[0], pr.places[1], pr.places[2], pr.places[3], pr.max)
		if !strings.Contains(out, wantRow) {
			t.Errorf("report missing place-ratio row %q", wantRow)
		}
	}
}

func TestEvaluateAcceptPlaceRatioMedianOfRatios(t *testing.T) {
	specs := []workloadSpec{
		{name: "collision", targetChecked: 1.05, targetUnchecked: 1.50},
	}
	// Place 0 (median of ratios != ratio of medians for both baselines):
	//   Chidoli:   [100, 100, 100, 300, 300] -> median 100
	//   Checked:   [100, 100,  50, 150, 150] -> median 100 (ratio of medians 1.0); ratios [1, 1, 2, 2, 2] -> median 2.0
	//   Unchecked: [ 50,  50,  20,  60,  60] -> median  50 (ratio of medians 2.0); ratios [2, 2, 5, 5, 5] -> median 5.0
	// Places 1..3 (constant across runs):
	//   Checked:   200/160=1.25, 240/80=3.0, 350/200=1.75 (max 3.0 at place 2)
	//   Unchecked: 200/80=2.5,   240/40=6.0, 350/50=7.0   (max 7.0 at place 3)
	chi0 := [acceptRuns]float64{100, 100, 100, 300, 300}
	chk0 := [acceptRuns]float64{100, 100, 50, 150, 150}
	unc0 := [acceptRuns]float64{50, 50, 20, 60, 60}

	runs := make([]runRatios, acceptRuns)
	for i := 0; i < acceptRuns; i++ {
		p := placeMedians{
			Chidoli:   [numPlaces]float64{chi0[i], 200, 240, 350},
			Checked:   [numPlaces]float64{chk0[i], 160, 80, 200},
			Unchecked: [numPlaces]float64{unc0[i], 80, 40, 50},
		}
		runs[i] = runRatios{Workloads: []workloadRatio{makeWorkloadRatioFromPlaces("collision", p)}}
	}

	res, err := evaluateAccept(specs, runs)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.placeRatios) != 2 {
		t.Fatalf("got %d place ratio rows, want 2", len(res.placeRatios))
	}
	wantChk := [numPlaces]float64{2.0, 1.25, 3.0, 1.75}
	chkRow := res.placeRatios[0]
	if chkRow.baseline != "checked C" || chkRow.places != wantChk || chkRow.max != 3.0 {
		t.Fatalf("checked place ratio row = %+v, want places=%v max=3.0", chkRow, wantChk)
	}
	wantUnc := [numPlaces]float64{5.0, 2.5, 6.0, 7.0}
	uncRow := res.placeRatios[1]
	if uncRow.baseline != "unchecked C" || uncRow.places != wantUnc || uncRow.max != 7.0 {
		t.Fatalf("unchecked place ratio row = %+v, want places=%v max=7.0", uncRow, wantUnc)
	}
}

func TestEvaluateAcceptPlaceRefusals(t *testing.T) {
	specs := []workloadSpec{
		{name: "particles_aos", targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "integers", targetChecked: 1.05, targetUnchecked: 1.50},
	}

	baseRuns := func() []runRatios {
		runs := make([]runRatios, acceptRuns)
		for i := 0; i < acceptRuns; i++ {
			runs[i] = runRatios{Workloads: []workloadRatio{
				makeWorkloadRatio("particles_aos", 1.02, 1.08),
				makeWorkloadRatio("integers", 1.03, 1.25),
			}}
		}
		return runs
	}

	// Tolerance boundary: 5e-10 relative difference is accepted.
	t.Run("within relative tolerance accepted", func(t *testing.T) {
		runs := baseRuns()
		runs[2].Workloads[1].Checked *= 1 + 5e-10
		if _, err := evaluateAccept(specs, runs); err != nil {
			t.Fatalf("unexpected error within tolerance: %v", err)
		}
	})

	t.Run("decides with recomputed ratio when stored differs within tolerance", func(t *testing.T) {
		oneSpec := []workloadSpec{
			{name: "particles_aos", targetChecked: 1.05, targetUnchecked: 1.10},
		}
		// Place medians give exact recomputed checked ratio 1.0500000005 (> 1.05)
		// and unchecked ratio 1.1000000005 (> 1.10), while stored ratios are
		// exactly 1.05 and 1.10 (within 1e-9 relative tolerance).
		// Decision must follow the recomputed ratios (missed).
		var missRuns []runRatios
		for i := 0; i < acceptRuns; i++ {
			missRuns = append(missRuns, runRatios{Workloads: []workloadRatio{{
				Name:      "particles_aos",
				Checked:   1.05,
				Unchecked: 1.10,
				Places: placeMedians{
					Chidoli:   [numPlaces]float64{1050000000.5, 1050000000.5, 1050000000.5, 1050000000.5},
					Checked:   [numPlaces]float64{1000000000.0, 1000000000.0, 1000000000.0, 1000000000.0},
					Unchecked: [numPlaces]float64{1050000000.5 / 1.1000000005, 1050000000.5 / 1.1000000005, 1050000000.5 / 1.1000000005, 1050000000.5 / 1.1000000005},
				},
			}}})
		}
		res, err := evaluateAccept(oneSpec, missRuns)
		if err != nil {
			t.Fatalf("evaluateAccept unexpected error: %v", err)
		}
		if res.rows[0].met || res.rows[0].median <= 1.05 {
			t.Fatalf("checked row = %+v, want missed using recomputed ratio > 1.05", res.rows[0])
		}
		if res.rows[1].met || res.rows[1].median <= 1.10 {
			t.Fatalf("unchecked row = %+v, want missed using recomputed ratio > 1.10", res.rows[1])
		}

		// Opposite direction: recomputed ratios are exactly 1.05 and 1.10 (met),
		// while stored ratios are 5e-10 above the targets.
		var metRuns []runRatios
		for i := 0; i < acceptRuns; i++ {
			metRuns = append(metRuns, runRatios{Workloads: []workloadRatio{{
				Name:      "particles_aos",
				Checked:   1.05 * (1 + 5e-10),
				Unchecked: 1.10 * (1 + 5e-10),
				Places: placeMedians{
					Chidoli:   [numPlaces]float64{1050.0, 1050.0, 1050.0, 1050.0},
					Checked:   [numPlaces]float64{1000.0, 1000.0, 1000.0, 1000.0},
					Unchecked: [numPlaces]float64{1050.0 / 1.10, 1050.0 / 1.10, 1050.0 / 1.10, 1050.0 / 1.10},
				},
			}}})
		}
		res, err = evaluateAccept(oneSpec, metRuns)
		if err != nil {
			t.Fatalf("evaluateAccept unexpected error: %v", err)
		}
		if !res.rows[0].met || res.rows[0].median != 1.05 {
			t.Fatalf("checked row = %+v, want met at recomputed 1.05", res.rows[0])
		}
		if !res.rows[1].met || res.rows[1].median != 1.10 {
			t.Fatalf("unchecked row = %+v, want met at recomputed 1.10", res.rows[1])
		}
	})

	setVersionPlaces := func(wr *workloadRatio, v int, p [numPlaces]float64) {
		switch v {
		case 0:
			wr.Places.Chidoli = p
		case 1:
			wr.Places.Checked = p
		case 2:
			wr.Places.Unchecked = p
		}
	}

	for v := 0; v < 3; v++ {
		cases := []struct {
			name   string
			mutate func(wr *workloadRatio)
		}{
			{
				name: "missing",
				mutate: func(wr *workloadRatio) {
					setVersionPlaces(wr, v, [numPlaces]float64{})
				},
			},
			{
				name: "zero",
				mutate: func(wr *workloadRatio) {
					setVersionPlaces(wr, v, [numPlaces]float64{100, 0, 100, 100})
				},
			},
			{
				name: "negative",
				mutate: func(wr *workloadRatio) {
					setVersionPlaces(wr, v, [numPlaces]float64{100, -5, 100, 100})
				},
			},
			{
				name: "NaN",
				mutate: func(wr *workloadRatio) {
					setVersionPlaces(wr, v, [numPlaces]float64{100, math.NaN(), 100, 100})
				},
			},
			{
				name: "+Inf",
				mutate: func(wr *workloadRatio) {
					setVersionPlaces(wr, v, [numPlaces]float64{100, math.Inf(1), 100, 100})
				},
			},
			{
				name: "-Inf",
				mutate: func(wr *workloadRatio) {
					setVersionPlaces(wr, v, [numPlaces]float64{100, math.Inf(-1), 100, 100})
				},
			},
			{
				name: "disagrees with ratio",
				mutate: func(wr *workloadRatio) {
					p := wr.placesByVersion()[v]
					p[0] *= 1 + 1e-7
					setVersionPlaces(wr, v, p)
				},
			},
		}

		for _, tc := range cases {
			t.Run(versionNames[v]+"/"+tc.name, func(t *testing.T) {
				runs := baseRuns()
				tc.mutate(&runs[2].Workloads[1])
				_, err := evaluateAccept(specs, runs)
				if err == nil {
					t.Fatalf("evaluateAccept succeeded for %s/%s, want error", versionNames[v], tc.name)
				}
				msg := err.Error()
				if !strings.Contains(msg, "run 3") || !strings.Contains(msg, "integers") {
					t.Fatalf("error %q must name run 3 and workload integers", msg)
				}
			})
		}
	}
}

func TestEvaluateAcceptInputRefusals(t *testing.T) {
	specs := []workloadSpec{
		{name: "particles_aos", targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "integers", targetChecked: 1.05, targetUnchecked: 1.50},
	}
	validFive := func() []runRatios {
		return makeFiveRuns(
			specs,
			[acceptRuns]float64{1.01, 1.02, 1.03, 1.04, 1.02},
			[acceptRuns]float64{1.05, 1.06, 1.07, 1.08, 1.06},
		)
	}

	t.Run("wrong run count", func(t *testing.T) {
		for _, n := range []int{0, 4, 6} {
			t.Run(fmt.Sprintf("%d runs", n), func(t *testing.T) {
				var runs []runRatios
				if n > 0 {
					five := validFive()
					for i := 0; i < n; i++ {
						runs = append(runs, five[i%acceptRuns])
					}
				}
				_, err := evaluateAccept(specs, runs)
				if err == nil {
					t.Fatalf("evaluateAccept with %d runs succeeded, want error", n)
				}
				wantCount := fmt.Sprintf("got %d runs", n)
				if !strings.Contains(err.Error(), wantCount) {
					t.Fatalf("error %q must name count %q", err.Error(), wantCount)
				}
			})
		}
	})

	t.Run("duplicate workload in one run", func(t *testing.T) {
		runs := validFive()
		runs[2].Workloads = append(runs[2].Workloads, makeWorkloadRatio("integers", 1.03, 1.07))
		_, err := evaluateAccept(specs, runs)
		if err == nil {
			t.Fatal("evaluateAccept succeeded with duplicate workload, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "run 3") || !strings.Contains(msg, "duplicate") || !strings.Contains(msg, "integers") {
			t.Fatalf("error %q must name run 3, duplicate, and workload integers", msg)
		}
	})

	t.Run("missing workload in non-first run", func(t *testing.T) {
		runs := validFive()
		runs[3].Workloads = runs[3].Workloads[:1]
		_, err := evaluateAccept(specs, runs)
		if err == nil {
			t.Fatal("evaluateAccept succeeded with missing workload, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "run 4") || !strings.Contains(msg, "missing") || !strings.Contains(msg, "integers") {
			t.Fatalf("error %q must name run 4, missing, and workload integers", msg)
		}
	})

	badValues := []struct {
		name string
		val  float64
	}{
		{"zero", 0},
		{"negative", -1},
		{"NaN", math.NaN()},
		{"+Inf", math.Inf(1)},
	}
	for _, field := range []string{"checked", "unchecked"} {
		for _, bv := range badValues {
			t.Run("invalid "+field+" ratio/"+bv.name, func(t *testing.T) {
				runs := validFive()
				if field == "checked" {
					runs[2].Workloads[1].Checked = bv.val
				} else {
					runs[2].Workloads[1].Unchecked = bv.val
				}
				_, err := evaluateAccept(specs, runs)
				if err == nil {
					t.Fatalf("evaluateAccept succeeded with %s=%v, want error", field, bv.val)
				}
				msg := err.Error()
				if !strings.Contains(msg, "run 3") || !strings.Contains(msg, "invalid ratio") || !strings.Contains(msg, "integers") {
					t.Fatalf("error %q must name run 3, invalid ratio, and workload integers", msg)
				}
			})
		}
	}
}

func TestExtractRatiosRefusals(t *testing.T) {
	validPlaces := [numPlaces]float64{100, 100, 100, 100}
	cases := []struct {
		name      string
		chidoli   float64
		checked   float64
		unchecked float64
		wantSub   string
	}{
		{"chidoli zero", 0, 100, 100, "chidoli=0"},
		{"chidoli negative", -5, 100, 100, "chidoli=-5"},
		{"checked zero", 100, 0, 100, "checked=0"},
		{"checked negative", 100, -5, 100, "checked=-5"},
		{"unchecked zero", 100, 100, 0, "unchecked=0"},
		{"unchecked negative", 100, 100, -5, "unchecked=-5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := []workloadResult{
				{
					spec: workloadSpec{name: "particles_aos"},
					stats: [3]versionStats{
						{figure: tc.chidoli, placeMedians: validPlaces},
						{figure: tc.checked, placeMedians: validPlaces},
						{figure: tc.unchecked, placeMedians: validPlaces},
					},
				},
			}
			_, err := extractRatios(res)
			if err == nil {
				t.Fatalf("extractRatios(%s) succeeded, want error", tc.name)
			}
			msg := err.Error()
			if !strings.Contains(msg, "particles_aos") || !strings.Contains(msg, tc.wantSub) {
				t.Fatalf("error %q must name workload particles_aos and %q", msg, tc.wantSub)
			}
		})
	}

	for v := 0; v < 3; v++ {
		for _, bad := range []struct {
			name string
			val  float64
		}{
			{"zero", 0},
			{"negative", -1},
		} {
			t.Run(versionNames[v]+" place median "+bad.name, func(t *testing.T) {
				res := []workloadResult{
					{
						spec: workloadSpec{name: "particles_aos"},
						stats: [3]versionStats{
							{figure: 100, placeMedians: validPlaces},
							{figure: 100, placeMedians: validPlaces},
							{figure: 100, placeMedians: validPlaces},
						},
					},
				}
				res[0].stats[v].placeMedians[2] = bad.val
				_, err := extractRatios(res)
				if err == nil {
					t.Fatalf("extractRatios(%s place=%v) succeeded, want error", versionNames[v], bad.val)
				}
				msg := err.Error()
				if !strings.Contains(msg, "particles_aos") || !strings.Contains(msg, versionNames[v]) {
					t.Fatalf("error %q must name workload particles_aos and %q", msg, versionNames[v])
				}
			})
		}
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = f
	defer func() {
		os.Stdout = orig
		f.Close()
	}()
	fn()
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRunAccept(t *testing.T) {
	t.Run("all five meet targets", func(t *testing.T) {
		t.Setenv(testHelperEnv, "accept-child")
		t.Setenv(acceptModeEnv, "pass")
		var (
			code int
			err  error
		)
		out := captureStdout(t, func() {
			code, err = runAccept("cc")
		})
		if err != nil {
			t.Fatalf("runAccept unexpected error: %v", err)
		}
		if code != 0 {
			t.Fatalf("runAccept status = %d, want 0", code)
		}
		for _, want := range []string{
			"# Chidoli Run-Time Acceptance Report",
			"## Ratios (median of 5 runs vs D19 figures)",
			"| particles_aos | checked C |",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("captured report missing %q", want)
			}
		}
	})

	t.Run("binding missed in three runs", func(t *testing.T) {
		t.Setenv(testHelperEnv, "accept-child")
		t.Setenv(acceptModeEnv, "miss-binding")
		var (
			code int
			err  error
		)
		captureStdout(t, func() {
			code, err = runAccept("cc")
		})
		if err != nil {
			t.Fatalf("runAccept unexpected error: %v", err)
		}
		if code != 1 {
			t.Fatalf("runAccept status = %d, want 1", code)
		}
	})

	t.Run("goal missed in all five runs", func(t *testing.T) {
		t.Setenv(testHelperEnv, "accept-child")
		t.Setenv(acceptModeEnv, "miss-goal")
		var (
			code int
			err  error
		)
		out := captureStdout(t, func() {
			code, err = runAccept("cc")
		})
		if err != nil {
			t.Fatalf("runAccept unexpected error: %v", err)
		}
		if code != 0 {
			t.Fatalf("runAccept status = %d, want 0", code)
		}
		if !strings.Contains(out, "| goal | missed |") {
			t.Errorf("captured report missing %q", "| goal | missed |")
		}
	})

	errCases := []struct {
		name    string
		mode    string
		wantSub []string
	}{
		{
			name:    "non-zero exit with stderr on run 3",
			mode:    "fail-run-3",
			wantSub: []string{"run 3/5", "exit status 1", "simulated child failure on run 3"},
		},
		{
			name:    "non-zero exit without stderr on run 3",
			mode:    "fail-silent-run-3",
			wantSub: []string{"run 3/5", "exit status 1"},
		},
		{
			name:    "status 0 with missing ratios file on run 2",
			mode:    "no-file-run-2",
			wantSub: []string{"run 2/5"},
		},
		{
			name:    "status 0 with non-JSON ratios file on run 4",
			mode:    "bad-json-run-4",
			wantSub: []string{"run 4/5", "decode ratios file"},
		},
		{
			name:    "missing workload refused by evaluateAccept on run 4",
			mode:    "omit-workload-run-4",
			wantSub: []string{"run 4", defaultWorkloads[0].name},
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(testHelperEnv, "accept-child")
			t.Setenv(acceptModeEnv, tc.mode)
			var (
				code int
				err  error
			)
			captureStdout(t, func() {
				code, err = runAccept("cc")
			})
			if code != 2 {
				t.Fatalf("runAccept status = %d, want 2 (err=%v)", code, err)
			}
			if err == nil {
				t.Fatal("runAccept error = nil, want non-nil")
			}
			msg := err.Error()
			for _, sub := range tc.wantSub {
				if !strings.Contains(msg, sub) {
					t.Errorf("error %q missing %q", msg, sub)
				}
			}
		})
	}

	t.Run("unwritable stdout", func(t *testing.T) {
		t.Setenv(testHelperEnv, "accept-child")
		t.Setenv(acceptModeEnv, "pass")
		f, err := os.CreateTemp(t.TempDir(), "closed-stdout-*")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		orig := os.Stdout
		os.Stdout = f
		defer func() { os.Stdout = orig }()

		code, err := runAccept("cc")
		if code != 2 {
			t.Fatalf("runAccept status = %d, want 2 (err=%v)", code, err)
		}
		if err == nil {
			t.Fatal("runAccept error = nil, want non-nil")
		}
		if !strings.Contains(err.Error(), "write acceptance report") {
			t.Fatalf("error %q missing %q", err.Error(), "write acceptance report")
		}
	})
}

func runMainHelper(t *testing.T, exe string, args, extraEnv []string) (code int, stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), extraEnv...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("main %v timed out: %v", args, ctx.Err())
	}
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("main %v err = %v, want *exec.ExitError", args, err)
		}
		code = exitErr.ExitCode()
	}
	return code, outBuf.String(), errBuf.String()
}

func TestMainAcceptExit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		mode       string
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:     "all binding figures met",
			mode:     "pass",
			wantCode: 0,
			wantStdout: []string{
				"# Chidoli Run-Time Acceptance Report",
				"## Ratios (median of 5 runs vs D19 figures)",
				"| particles_aos | checked C |",
			},
		},
		{
			name:     "binding figure missed",
			mode:     "miss-binding",
			wantCode: 1,
			wantStdout: []string{
				"# Chidoli Run-Time Acceptance Report",
				"## Ratios (median of 5 runs vs D19 figures)",
				"| binding | missed |",
			},
		},
		{
			name:       "child process failure",
			mode:       "fail-run-3",
			wantCode:   2,
			wantStderr: []string{"runtime:", "run 3/5", "simulated child failure on run 3"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCode, stdout, stderr := runMainHelper(t, exe, []string{"-accept"}, []string{
				testHelperEnv + "=main-accept",
				acceptModeEnv + "=" + tc.mode,
			})
			if gotCode != tc.wantCode {
				t.Fatalf("main -accept exit code = %d, want %d (stderr: %s)", gotCode, tc.wantCode, stderr)
			}
			for _, want := range tc.wantStdout {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout missing %q", want)
				}
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr %q missing %q", stderr, want)
				}
			}
		})
	}
}

func TestSelectWorkloads(t *testing.T) {
	if all, err := selectWorkloads(""); err != nil || len(all) != len(defaultWorkloads) {
		t.Errorf("no name: %d workloads, %v", len(all), err)
	}
	if one, err := selectWorkloads("sprites"); err != nil || len(one) != 1 || one[0].name != "sprites" {
		t.Errorf("sprites: %v, %v", one, err)
	}
}

func TestMainArgs(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStderr []string
	}{
		{
			name:       "conflicting accept and runs",
			args:       []string{"-accept", "-runs", "3"},
			wantCode:   2,
			wantStderr: []string{"-accept cannot be combined with -runs", usageLine},
		},
		{
			name:       "unknown flag",
			args:       []string{"-nonsense"},
			wantCode:   2,
			wantStderr: []string{"-nonsense", usageLine},
		},
		{
			name:       "runs above max",
			args:       []string{"-runs", "1001"},
			wantCode:   2,
			wantStderr: []string{"-runs must be between 1 and 1000", usageLine},
		},
		{
			name:       "unknown workload",
			args:       []string{"-only", "nonsense"},
			wantCode:   2,
			wantStderr: []string{`unknown workload "nonsense"`},
		},
		{
			name:       "help flag",
			args:       []string{"-h"},
			wantCode:   0,
			wantStderr: []string{usageLine},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCode, _, stderr := runMainHelper(t, exe, tc.args, []string{
				testHelperEnv + "=main-accept",
			})
			if gotCode != tc.wantCode {
				t.Fatalf("main %v exit code = %d, want %d (stderr: %s)", tc.args, gotCode, tc.wantCode, stderr)
			}
			for _, want := range tc.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr %q missing %q", stderr, want)
				}
			}
		})
	}
}
