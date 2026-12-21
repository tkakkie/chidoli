package main

import (
	"bytes"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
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

func makeFiveRuns(specs []workloadSpec, checked, unchecked [acceptRuns]float64) []runRatios {
	runs := make([]runRatios, acceptRuns)
	for i := 0; i < acceptRuns; i++ {
		wrs := make([]workloadRatio, len(specs))
		for j, s := range specs {
			wrs[j] = workloadRatio{
				Name:      s.name,
				Checked:   checked[i],
				Unchecked: unchecked[i],
			}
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
		rows, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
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
		rows, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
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
				{Name: "particles_aos", Checked: 1.02, Unchecked: 1.08},
				{Name: "integers", Checked: 1.04, Unchecked: 1.65},
			}}
		}
		rows, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
		if code := acceptExitCode(rows); code != 0 {
			t.Fatalf("acceptExitCode = %d, want 0", code)
		}
	})

	t.Run("binding missed gives status 1", func(t *testing.T) {
		runs := make([]runRatios, acceptRuns)
		for i := 0; i < acceptRuns; i++ {
			runs[i] = runRatios{Workloads: []workloadRatio{
				{Name: "particles_aos", Checked: 1.02, Unchecked: 1.08},
				{Name: "integers", Checked: 1.0501, Unchecked: 1.20},
			}}
		}
		rows, err := evaluateAccept(specs, runs)
		if err != nil {
			t.Fatal(err)
		}
		if code := acceptExitCode(rows); code != 1 {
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
	if err := writeAcceptReport(&buf, "cc", rows); err != nil {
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

	err := writeAcceptReport(failingWriter{err: wantErr}, "cc", rows)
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
		{"accept", []string{"-accept"}, cliConfig{runs: defaultRuns, accept: true}},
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
		{"accept with offset", []string{"-accept", "-offset", "1"}},
		{"runs zero", []string{"-runs", "0"}},
		{"runs negative", []string{"-runs", "-2"}},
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
			{Name: "particles_aos", Checked: math.Nextafter(1.05, 2.0), Unchecked: 1.1000001},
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
