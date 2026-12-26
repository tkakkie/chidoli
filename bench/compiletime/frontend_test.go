package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tkakkie/chidoli/bench/gen"
)

const feOutput = `goos: darwin
goarch: arm64
pkg: github.com/tkakkie/chidoli/compiler
cpu: Apple M5
BenchmarkFrontEnd/Program/1000-10         	      40	   3100000 ns/op	  322580 lines/s	 3000000 B/op	   55000 allocs/op
BenchmarkFrontEnd/Program/5000-10         	       8	  15500000 ns/op	  322580 lines/s	15000000 B/op	  275000 allocs/op
BenchmarkFrontEnd/Program/10000-10        	       5	  31684483 ns/op	  315612 lines/s	29795041 B/op	  550369 allocs/op
BenchmarkFrontEnd/Program/50000-10        	       1	 160000000 ns/op	  312500 lines/s	150000000 B/op	 2750000 allocs/op
BenchmarkFrontEnd/LongFunction/300-10     	     100	   1000000 ns/op	  300000 lines/s	  900000 B/op	   16000 allocs/op
BenchmarkFrontEnd/LongFunction/3000-10    	      10	  10500000 ns/op	  285714 lines/s	 9000000 B/op	  160000 allocs/op
PASS
ok  	github.com/tkakkie/chidoli/compiler	12.345s
`

func TestParseFrontEnd(t *testing.T) {
	got, err := parseFrontEnd([]byte(feOutput))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(feBenches) {
		t.Fatalf("got %d sub-benchmarks, want %d: %v", len(got), len(feBenches), got)
	}
	if v := got["Program/10000"]; v.ns != 31684483 || v.bytes != 29795041 {
		t.Fatalf("Program/10000 = %+v, want ns 31684483 and bytes 29795041", v)
	}
	if v := got["LongFunction/3000"]; v.ns != 10500000 || v.bytes != 9000000 {
		t.Fatalf("LongFunction/3000 = %+v", v)
	}

	for _, tc := range []struct{ name, out string }{
		{"missing sub-benchmark", strings.Replace(feOutput, "BenchmarkFrontEnd/LongFunction/300-10", "BenchmarkOther/LongFunction/300-10", 1)},
		{"missing B/op", strings.Replace(feOutput, "29795041 B/op", "29795041 X/op", 1)},
		{"reported twice", feOutput + "BenchmarkFrontEnd/Program/1000-10 40 3100000 ns/op 3000000 B/op\n"},
		{"bad value", strings.Replace(feOutput, "31684483 ns/op", "fast ns/op", 1)},
		{"duplicate ns/op before B/op", strings.Replace(feOutput, "31684483 ns/op", "31684483 ns/op 31684484 ns/op", 1)},
		{"duplicate ns/op after B/op", strings.Replace(feOutput, "29795041 B/op", "29795041 B/op 31684484 ns/op", 1)},
		{"duplicate ns/op starting with zero", strings.Replace(feOutput, "31684483 ns/op", "0 ns/op 31684483 ns/op", 1)},
		{"duplicate B/op after ns/op", strings.Replace(feOutput, "29795041 B/op", "29795041 B/op 29795042 B/op", 1)},
		{"duplicate B/op before and after ns/op", strings.Replace(feOutput, "31684483 ns/op", "29795042 B/op 31684483 ns/op", 1)},
	} {
		if _, err := parseFrontEnd([]byte(tc.out)); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
}

// TestCompareFrontEndPartialBaseline checks E3-9: a sub-benchmark missing
// only from the older baseline is reported as having no baseline, while the
// remaining sub-benchmarks are still compared (and catch regressions). A
// sub-benchmark missing from the current result is still an error.
func TestCompareFrontEndPartialBaseline(t *testing.T) {
	old := strings.Replace(feOutput, "BenchmarkFrontEnd/LongFunction/300-10", "BenchmarkOther/LongFunction/300-10", 1)
	base := func(int) (feSample, error) {
		return parseFrontEndBaseline([]byte(old))
	}
	cur := func(int) (feSample, error) {
		return parseFrontEnd([]byte(strings.Replace(feOutput, "31684483 ns/op", "63368966 ns/op", 1)))
	}
	_, rows, reg, err := compareFrontEnd(3, true, base, cur, allSame)
	if err != nil {
		t.Fatalf("compareFrontEnd: %v", err)
	}
	if !reg {
		t.Fatal("expected regression on Program/10000 to be detected despite missing baseline LongFunction/300")
	}
	byItem := map[string]compareRow{}
	for _, r := range rows {
		byItem[r.item] = r
	}
	for _, item := range []string{"1: Front-end time (LongFunction/300)", "1: Front-end bytes (LongFunction/300)"} {
		r, ok := byItem[item]
		if !ok || r.hasBase || r.result != "no baseline" {
			t.Errorf("%s: got %+v, want hasBase=false result='no baseline'", item, r)
		}
	}
	if r := byItem["1: Front-end time (Program/10000)"]; !r.hasBase || r.result != "regression" {
		t.Errorf("Program/10000 time: got %+v, want hasBase=true result='regression'", r)
	}
	if r := byItem["1: Front-end time (Program/1000)"]; !r.hasBase || r.result != "ok" {
		t.Errorf("Program/1000 time: got %+v, want hasBase=true result='ok'", r)
	}
	if r := byItem["1: Front-end bytes (Program/1000)"]; !r.hasBase || r.result != "recorded" {
		t.Errorf("Program/1000 bytes: got %+v, want hasBase=true result='recorded'", r)
	}

	// Missing sub-benchmark in the current result is still an error.
	if _, _, _, err := compareFrontEnd(1, true, base, base, allSame); err == nil {
		t.Fatal("missing sub-benchmark in current result succeeded, want error")
	}
	// Baseline with no BenchmarkFrontEnd lines at all is rejected by parseFrontEndBaseline.
	if _, err := parseFrontEndBaseline([]byte("PASS\nok example.com 0.1s\n")); err == nil {
		t.Fatal("parseFrontEndBaseline accepted output with no results, want error")
	}
}

// TestFrontEndRunnerArgs runs a stand-in for go that logs its directory and
// arguments, and checks that each checkout runs the benchmark as a black box.
func TestFrontEndRunnerArgs(t *testing.T) {
	dir := t.TempDir()
	goCmd := filepath.Join(dir, "go")
	out := filepath.Join(dir, "out.txt")
	log := filepath.Join(dir, "log.txt")
	if err := os.WriteFile(out, []byte(feOutput), 0o644); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\necho \"$(pwd -P) $*\" >> %q\ncat %q\n", log, out)
	if err := os.WriteFile(goCmd, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// The older checkout lacks one sub-benchmark.
	older := filepath.Join(dir, "go-older")
	script = fmt.Sprintf("#!/bin/sh\necho \"$(pwd -P) $*\" >> %q\ngrep -v LongFunction/300- %q\n", log, out)
	if err := os.WriteFile(older, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cur, base := t.TempDir(), t.TempDir()
	_, rows, _, err := compareFrontEnd(1, true, makeFrontEndBaselineRunner(older, base), makeFrontEndRunner(goCmd, cur), allSame)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2*len(feBenches) {
		t.Fatalf("got %d rows, want %d", len(rows), 2*len(feBenches))
	}
	for i, row := range rows {
		if lacks := feBenches[i/2].name == "LongFunction/300"; (row.result == "no baseline") != lacks {
			t.Errorf("%s: result %q", row.item, row.result)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	real := func(p string) string {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	args := "test -run ^$ -bench FrontEnd -benchmem -count 1 ./compiler"
	// Warm-up base first, then run 1 base first.
	want := []string{real(base) + " " + args, real(cur) + " " + args, real(base) + " " + args, real(cur) + " " + args}
	if got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("go calls:\n got %q\nwant %q", got, want)
	}
}

// feConst returns a runner whose every sub-benchmark takes ns and allocates
// bytes, scaled by its size so that both grow linearly.
func feConst(ns, bytes float64, calls *int) func(int) (feSample, error) {
	return func(int) (feSample, error) {
		*calls++
		s := feSample{}
		for _, b := range feBenches {
			s[b.name] = feValue{ns: ns * float64(b.lines), bytes: bytes * float64(b.lines)}
		}
		return s, nil
	}
}

func TestCompareFrontEndDecisions(t *testing.T) {
	t.Run("equal versions are ok and measured once", func(t *testing.T) {
		var bc, cc int
		_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), feConst(1000, 50, &cc), allSame)
		if err != nil || reg {
			t.Fatalf("reg=%v err=%v", reg, err)
		}
		if bc != 4 || cc != 4 {
			t.Fatalf("calls base=%d cur=%d, want 4 each (1 warm-up + 3)", bc, cc)
		}
		for _, r := range rows {
			want := "ok"
			if r.bytes {
				want = "recorded"
			}
			if r.result != want || !r.hasBase {
				t.Fatalf("row %+v, want %s", r, want)
			}
		}
	})

	t.Run("slower time is a regression, bytes are recorded", func(t *testing.T) {
		var bc, cc int
		_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), feConst(1200, 50, &cc), allSame)
		if err != nil || !reg {
			t.Fatalf("reg=%v err=%v, want a regression", reg, err)
		}
		if bc != 8 || cc != 8 {
			t.Fatalf("calls base=%d cur=%d, want 8 each (measured twice)", bc, cc)
		}
		for _, r := range rows {
			want := "regression"
			if r.bytes {
				want = "recorded"
			}
			if r.result != want {
				t.Fatalf("%s: %s, want %s", r.item, r.result, want)
			}
		}
	})

	t.Run("more bytes alone is recorded, not a slowdown", func(t *testing.T) {
		var bc, cc int
		_, rows, reg, err := compareFrontEnd(3, false, feConst(1000, 50, &bc), feConst(1000, 60, &cc), allSame)
		if err != nil || reg {
			t.Fatalf("reg=%v err=%v, want no regression", reg, err)
		}
		if bc != 4 || cc != 4 {
			t.Fatalf("calls base=%d cur=%d, want 4 each (bytes alone never re-measure)", bc, cc)
		}
		for _, r := range rows {
			want := "ok"
			if r.bytes {
				want = "recorded"
			}
			if r.result != want || !r.hasBase {
				t.Fatalf("%s: %s, want %s with both medians", r.item, r.result, want)
			}
		}
	})

	t.Run("6 percent slower is a slowdown, not a regression", func(t *testing.T) {
		var bc, cc int
		_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), feConst(1060, 50, &cc), allSame)
		if err != nil || reg {
			t.Fatalf("reg=%v err=%v", reg, err)
		}
		if rows[0].result != "slowdown" {
			t.Fatalf("%s: %s, want slowdown", rows[0].item, rows[0].result)
		}
	})

	t.Run("no baseline", func(t *testing.T) {
		var cc int
		cur, rows, reg, err := compareFrontEnd(2, true, func(int) (feSample, error) {
			return nil, errors.New("old checkout has no front-end benchmark")
		}, feConst(1000, 50, &cc), allSame)
		if err != nil || reg || cc != 3 {
			t.Fatalf("reg=%v err=%v calls=%d", reg, err, cc)
		}
		if len(cur) != 2*len(feBenches) || rows[0].result != "no baseline" {
			t.Fatalf("cur=%d rows[0]=%+v", len(cur), rows[0])
		}
	})
}

// TestCompareFrontEndBaselineRemeasureFailure checks D26 for item 1: a
// baseline that worked in the first measurement and fails during slowdown
// re-measurement (completely or by dropping the slow sub-benchmark) is a
// measurement failure (exit code 2) that keeps the first measurement's results,
// while a baseline that never worked stays "no baseline".
func TestCompareFrontEndBaselineRemeasureFailure(t *testing.T) {
	slowerOne := func(target string, mult float64) func(int) (feSample, error) {
		var cc int
		return func(iter int) (feSample, error) {
			s, err := feConst(1000, 50, &cc)(iter)
			v := s[target]
			v.ns *= mult
			s[target] = v
			return s, err
		}
	}

	t.Run("baseline fails completely on second measurement", func(t *testing.T) {
		baseCalls := 0
		base := func(iter int) (feSample, error) {
			baseCalls++
			// runs=2 -> warm-up + 2 timed runs = 3 calls in the first measurement.
			if baseCalls <= 3 {
				var dummy int
				return feConst(1000, 50, &dummy)(iter)
			}
			return nil, errors.New("baseline failed on re-measurement")
		}
		cur, rows, reg, err := compareFrontEnd(2, true, base, slowerOne("Program/10000", 1.2), allSame)
		if err == nil {
			t.Fatal("baseline failure on second measurement succeeded, want error")
		}
		if reg {
			t.Fatalf("reg = true, want false")
		}
		if len(cur) != 2*len(feBenches) || len(rows) != 2*len(feBenches) {
			t.Fatalf("len(cur)=%d len(rows)=%d, want %d each", len(cur), len(rows), 2*len(feBenches))
		}
		byItem := map[string]compareRow{}
		for _, r := range rows {
			byItem[r.item] = r
		}
		slow := byItem["1: Front-end time (Program/10000)"]
		if !slow.hasBase || slow.result != "slowdown (re-measurement failed)" {
			t.Fatalf("Program/10000 time = %+v, want hasBase=true result='slowdown (re-measurement failed)'", slow)
		}
		if slow.base.med != 1000*10000 || slow.cur.med != 1200*10000 {
			t.Fatalf("Program/10000 medians = (base %v, cur %v), want first measurement (1e7, 1.2e7)", slow.base.med, slow.cur.med)
		}
		okRow := byItem["1: Front-end time (Program/1000)"]
		if !okRow.hasBase || okRow.result != "ok" {
			t.Fatalf("Program/1000 time = %+v, want hasBase=true result='ok'", okRow)
		}
		bytesRow := byItem["1: Front-end bytes (Program/10000)"]
		if !bytesRow.hasBase || bytesRow.result != "recorded" {
			t.Fatalf("Program/10000 bytes = %+v, want hasBase=true result='recorded'", bytesRow)
		}
		if code := exitCode(err != nil, reg, false); code != 2 {
			t.Fatalf("exitCode = %d, want 2", code)
		}
	})

	t.Run("baseline drops slow sub-benchmark on second measurement", func(t *testing.T) {
		baseCalls := 0
		base := func(iter int) (feSample, error) {
			baseCalls++
			var dummy int
			s, err := feConst(1000, 50, &dummy)(iter)
			if baseCalls > 3 {
				delete(s, "Program/10000")
			}
			return s, err
		}
		_, rows, reg, err := compareFrontEnd(2, true, base, slowerOne("Program/10000", 1.2), allSame)
		if err == nil {
			t.Fatal("missing sub-benchmark on second measurement succeeded, want error")
		}
		if reg {
			t.Fatalf("reg = true, want false")
		}
		byItem := map[string]compareRow{}
		for _, r := range rows {
			byItem[r.item] = r
		}
		slow := byItem["1: Front-end time (Program/10000)"]
		if !slow.hasBase || slow.result != "slowdown (re-measurement failed)" {
			t.Fatalf("Program/10000 time = %+v, want hasBase=true result='slowdown (re-measurement failed)'", slow)
		}
		if slow.base.med != 1000*10000 || slow.cur.med != 1200*10000 {
			t.Fatalf("Program/10000 medians = (base %v, cur %v), want first measurement (1e7, 1.2e7)", slow.base.med, slow.cur.med)
		}
		if code := exitCode(err != nil, reg, false); code != 2 {
			t.Fatalf("exitCode = %d, want 2", code)
		}
	})

	t.Run("regression beside a missing sub-benchmark", func(t *testing.T) {
		for _, tc := range []struct {
			name, missing, regressed string
		}{
			{"regression_before_missing", "Program/10000", "Program/1000"},
			{"missing_before_regression", "Program/1000", "Program/10000"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				baseCalls := 0
				base := func(iter int) (feSample, error) {
					baseCalls++
					var dummy int
					s, err := feConst(1000, 50, &dummy)(iter)
					if baseCalls > 3 {
						delete(s, tc.missing)
					}
					return s, err
				}
				slower := slowerOne(tc.missing, 1.2)
				cur := func(iter int) (feSample, error) {
					s, err := slower(iter)
					v := s[tc.regressed]
					v.ns *= 1.2
					s[tc.regressed] = v
					return s, err
				}
				_, rows, reg, err := compareFrontEnd(2, true, base, cur, allSame)
				if !errors.Is(err, errBaselineRemeasure) || !reg {
					t.Fatalf("err=%v reg=%v, want a failed re-measurement and a regression", err, reg)
				}
				results := map[string]string{}
				for _, r := range rows {
					results[r.item] = r.result
				}
				if got := results["1: Front-end time ("+tc.regressed+")"]; got != "regression" {
					t.Errorf("%s: %q, want regression", tc.regressed, got)
				}
				if got := results["1: Front-end time ("+tc.missing+")"]; got != "slowdown (re-measurement failed)" {
					t.Errorf("%s: %q, want a failed re-measurement", tc.missing, got)
				}
			})
		}
	})

	t.Run("baseline never worked stays no baseline", func(t *testing.T) {
		var cc int
		_, rows, reg, err := compareFrontEnd(2, true, func(int) (feSample, error) {
			return nil, errors.New("no front-end benchmark")
		}, feConst(1000, 50, &cc), allSame)
		if err != nil || reg {
			t.Fatalf("err=%v reg=%v, want nil/false", err, reg)
		}
		for _, r := range rows {
			if r.hasBase || r.result != "no baseline" {
				t.Fatalf("row %+v, want hasBase=false result='no baseline'", r)
			}
		}
		if code := exitCode(false, reg, false); code != 0 {
			t.Fatalf("exitCode = %d, want 0", code)
		}
	})
}

func TestFrontEndLinearityAndThroughput(t *testing.T) {
	var calls int
	_, cur, _, err := measureFrontEnd(1, true, nil, feConst(1000, 50, &calls))
	if err != nil {
		t.Fatal(err)
	}
	timeLin, bytesLin, err := frontEndLinearity(cur)
	if err != nil {
		t.Fatal(err)
	}
	if timeLin != 1 || bytesLin != 1 {
		t.Fatalf("linearity = %v, %v; want 1, 1", timeLin, bytesLin)
	}
	for _, m := range cur {
		if m.bytes {
			continue
		}
		if lps, _, err := throughput(m); err != nil || math.Abs(lps-1e6) > 1e-6 {
			t.Fatalf("%s: %v lines/s, %v; want 1e6", m.bench.name, lps, err)
		}
	}

	// Program/50000 twice as slow per line and LongFunction/300 a third of
	// the bytes per line: time grows 2x faster than r between 1,000 (or any
	// smaller Program) and 50,000; bytes 3x between 300 and 3,000.
	for i := range cur {
		switch {
		case cur[i].bench.name == "Program/50000" && !cur[i].bytes:
			cur[i].s.med *= 2
		case cur[i].bench.name == "LongFunction/300" && cur[i].bytes:
			cur[i].s.med /= 3
		}
	}
	timeLin, bytesLin, err = frontEndLinearity(cur)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(timeLin-2) > 1e-3 || math.Abs(bytesLin-3) > 1e-3 {
		t.Fatalf("linearity = %v, %v; want 2, 3", timeLin, bytesLin)
	}

	// Zero allocated bytes: zero to zero meets the target; zero to 1,000
	// has no finite growth and is a measurement failure, whose message the
	// reports can hold.
	_, lin, _, err := measureFrontEnd(1, true, nil, feConst(1000, 50, &calls))
	if err != nil {
		t.Fatal(err)
	}
	setBytes := func(name string, b float64) {
		for i := range lin {
			if lin[i].bench.name == name && lin[i].bytes {
				lin[i].s.med = b
			}
		}
	}
	setBytes("LongFunction/300", 0)
	setBytes("LongFunction/3000", 0)
	if timeLin, bytesLin, err := frontEndLinearity(lin); err != nil || timeLin != 1 || bytesLin != 1 {
		t.Fatalf("zero to zero: linearity = %v, %v, %v; want 1, 1, no error", timeLin, bytesLin, err)
	}
	setBytes("LongFunction/3000", 1000)
	if _, _, err := frontEndLinearity(lin); err == nil || !strings.Contains(err.Error(), "LongFunction/3000") {
		t.Fatalf("zero to 1,000 bytes: error %v, want a failure naming LongFunction/3000", err)
	}
	if _, _, _, err := frontEndResults(lin, target1LinesPerSec, 1, 1); err == nil {
		t.Fatal("zero to 1,000 bytes: frontEndResults has no error")
	}

	// With -runs 2, LongFunction/300 allocating 0 and 1 bytes has the median
	// 0.5, not 0: its growth to LongFunction/3000 (5 and 15 bytes, median 10)
	// is a finite ratio, 20/r, not a failure.
	call := 0
	twoRuns := func(int) (feSample, error) {
		s, err := feConst(1000, 50, &calls)(0)
		lo, hi := s["LongFunction/300"], s["LongFunction/3000"]
		lo.bytes, hi.bytes = float64(call%2), float64(5+10*(call%2))
		s["LongFunction/300"], s["LongFunction/3000"] = lo, hi
		call++
		return s, err
	}
	_, frac, _, err := measureFrontEnd(2, true, nil, twoRuns)
	if err != nil {
		t.Fatal(err)
	}
	r := float64(feBenches[5].lines) / float64(feBenches[4].lines)
	if _, bytesLin, err := frontEndLinearity(frac); err != nil || math.Abs(bytesLin-20/r) > 1e-9 {
		t.Fatalf("bytes 0 and 1, then 5 and 15: linearity %v, %v; want %v, no error", bytesLin, err, 20/r)
	}
}

// TestFrontEndLinesAreMeasured checks that throughput and linearity use the
// lines that each sub-benchmark's program really has, as gen.Measure counts
// them, not the number in the benchmark's name.
func TestFrontEndLinesAreMeasured(t *testing.T) {
	for _, b := range feBenches {
		var src []byte
		switch b.family {
		case "Program":
			src = gen.Program(feSize(t, b.name))
		case "LongFunction":
			src = gen.LongFunction(feSize(t, b.name))
		default:
			t.Fatalf("%s: unknown family %q", b.name, b.family)
		}
		if want := gen.Measure(src).Lines; b.lines != want {
			t.Errorf("%s: %d lines, want %d", b.name, b.lines, want)
		}
	}
}

func feSize(t *testing.T, name string) int {
	t.Helper()
	_, num, _ := strings.Cut(name, "/")
	n, err := strconv.Atoi(num)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return n
}

func TestParseFrontEndRejectsMalformedNumbers(t *testing.T) {
	line := "BenchmarkFrontEnd/Program/10000-10        \t       5\t  31684483 ns/op\t  315612 lines/s\t29795041 B/op\t  550369 allocs/op"
	for _, tc := range []struct{ name, old, new string }{
		{"NaN time", "31684483 ns/op", "NaN ns/op"},
		{"infinite time", "31684483 ns/op", "+Inf ns/op"},
		{"infinite bytes", "29795041 B/op", "Inf B/op"},
		{"negative bytes", "29795041 B/op", "-1 B/op"},
		{"zero time", "31684483 ns/op", "0 ns/op"},
		{"time beyond a duration", "31684483 ns/op", "1e19 ns/op"},
		{"bytes beyond a duration", "29795041 B/op", "1e19 B/op"},
		{"overflowing number", "31684483 ns/op", "1e400 ns/op"},
		{"no iterations", "       5\t", "       x\t"},
		{"zero iterations", "       5\t", "       0\t"},
		{"value without unit", "550369 allocs/op", "550369"},
	} {
		bad := strings.Replace(feOutput, line, strings.Replace(line, tc.old, tc.new, 1), 1)
		if bad == feOutput {
			t.Fatalf("%s: line not changed", tc.name)
		}
		if _, err := parseFrontEnd([]byte(bad)); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
}

func allSame(string) bool { return true }

// TestCompareFrontEndChangedWorkload checks that a sub-benchmark whose
// program differs between the checkouts is not compared, however its times
// differ.
func TestCompareFrontEndChangedWorkload(t *testing.T) {
	var bc, cc int
	same := sameWorkloads(
		map[string]string{"Program/1000": "a", "Program/5000": "b", "Program/10000": "OLD"},
		map[string]string{"Program/1000": "a", "Program/5000": "b", "Program/10000": "c"},
	)
	slower := func(iter int) (feSample, error) {
		s, err := feConst(1000, 50, &cc)(iter)
		v := s["Program/10000"]
		v.ns *= 2
		s["Program/10000"] = v
		return s, err
	}
	_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), slower, same)
	if err != nil || reg {
		t.Fatalf("reg=%v err=%v, want no regression", reg, err)
	}
	if bc != 4 {
		t.Fatalf("base calls = %d, want 4 (no re-measurement)", bc)
	}
	for _, r := range rows {
		want := "ok"
		switch {
		case strings.Contains(r.item, "Program/10000"), strings.Contains(r.item, "Program/50000"), strings.Contains(r.item, "LongFunction"):
			want = "no baseline (workload changed)"
		case r.bytes:
			want = "recorded"
		}
		if r.result != want {
			t.Errorf("%s: %s, want %s", r.item, r.result, want)
		}
	}
}

// TestFrontEndIdentities runs the identity program in this checkout and
// checks it against the generator linked into this test.
func TestFrontEndIdentities(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go run")
	}
	ids, err := frontEndIdentities("go", filepath.Join("..", ".."), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != len(feBenches) {
		t.Fatalf("got %d identities, want %d: %v", len(ids), len(feBenches), ids)
	}
	for _, b := range feBenches {
		src := gen.Program(feSize(t, b.name))
		if b.family == "LongFunction" {
			src = gen.LongFunction(feSize(t, b.name))
		}
		if want := fmt.Sprintf("%x", sha256.Sum256(src)); ids[b.name] != want {
			t.Errorf("%s: %s, want %s", b.name, ids[b.name], want)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "chidolifeid")); !os.IsNotExist(err) {
		t.Fatalf("the identity program was written into the checkout: %v", err)
	}
}

// writeGenModule makes a small checkout whose bench/gen has only the given
// generators, and returns its directory.
func writeGenModule(t *testing.T, gens ...feGenerator) string {
	t.Helper()
	dir := t.TempDir()
	src := "package gen\n\nimport \"strconv\"\n"
	for _, g := range gens {
		src += fmt.Sprintf("\nfunc %s(n int) []byte { return []byte(\"%s:\" + strconv.Itoa(n)) }\n", g.name, g.name)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bench", "gen"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"go.mod":           "module github.com/tkakkie/chidoli\n\ngo 1.21\n",
		"bench/gen/gen.go": src,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestCompareWorkloadsPartialBaseline checks R-E4 (#794): a generator that
// the baseline lacks is named and leaves only its own sub-benchmarks without
// a baseline, so a slowdown of the others is still a regression. In the
// current checkout a missing generator is an error.
func TestCompareWorkloadsPartialBaseline(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go run")
	}
	full := writeGenModule(t, feGenerators...)
	for i, missing := range feGenerators {
		t.Run("without_"+missing.name, func(t *testing.T) {
			partial := writeGenModule(t, slices.Delete(slices.Clone(feGenerators), i, i+1)...)
			var stderr bytes.Buffer
			same, err := compareWorkloads("go", partial, full, t.TempDir(), &stderr)
			if err != nil {
				t.Fatal(err)
			}
			if out := stderr.String(); strings.Count(out, "no baseline for part of 1: Front end") != 1 || !strings.Contains(out, "identities for "+missing.name+" in ") {
				t.Errorf("stderr = %q, want one line naming %s", out, missing.name)
			}
			var bc, cc int
			_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), feConst(2000, 50, &cc), same)
			if err != nil {
				t.Fatal(err)
			}
			if !reg {
				t.Errorf("no regression reported without %s", missing.name)
			}
			for _, r := range rows {
				want := "regression"
				if r.bytes {
					want = "recorded"
				}
				if strings.Contains(r.item, missing.name+"/") {
					want = "no baseline (workload changed)"
				}
				if r.result != want {
					t.Errorf("%s: result %q, want %q", r.item, r.result, want)
				}
			}

			if _, err := compareWorkloads("go", full, partial, t.TempDir(), io.Discard); err == nil || !strings.Contains(err.Error(), "identities for "+missing.name+" in ") {
				t.Errorf("error for the current checkout = %v, want one naming %s", err, missing.name)
			}
		})
	}
}

// TestFrontEndResults checks that a linearity miss of item 1 is an ordinary
// target miss (exit 1 even with -baseline), and that the throughput's median
// and IQR come from the observations, in the text and the JSON report.
func TestFrontEndResults(t *testing.T) {
	var calls int
	_, cur, _, err := measureFrontEnd(1, true, nil, feConst(1000, 50, &calls))
	if err != nil {
		t.Fatal(err)
	}
	for i := range cur {
		if cur[i].bench.name == "Program/50000" && !cur[i].bytes {
			cur[i].s.med *= 2
		}
		if cur[i].bench.name == "Program/1000" && !cur[i].bytes {
			// 1,000 lines in 2, 4, 5 and 10 ms: 500,000, 250,000, 200,000 and
			// 100,000 lines/s.
			cur[i].bench.lines = 1000
			cur[i].obs = []float64{float64(2 * time.Millisecond), float64(4 * time.Millisecond), float64(5 * time.Millisecond), float64(10 * time.Millisecond)}
		}
	}
	rows, items, missed, err := frontEndResults(cur, target1LinesPerSec, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !missed {
		t.Fatal("linearity miss not reported as a missed target")
	}
	if code := exitCode(false, false, missed); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	status := map[string]string{}
	foundItem := false
	for _, it := range items {
		status[it.Name] = it.Status
		if it.Name == "1: Front end (Program/1000)" {
			foundItem = true
			// Sorted 100,000, 200,000, 250,000, 500,000: median 225,000;
			// quartiles 175,000 and 312,500.
			if it.Median != 225000 || it.IQR != 137500 {
				t.Errorf("Program/1000: median %v, IQR %v; want 225000, 137500", it.Median, it.IQR)
			}
		}
	}
	if !foundItem {
		t.Fatal("missing JSON item 1: Front end (Program/1000)")
	}
	if status["1: Front-end time linearity (max growth/r)"] != "miss" || status["1: Front-end bytes linearity (max growth/r)"] != "pass" {
		t.Fatalf("statuses %v", status)
	}
	foundRow := false
	for _, r := range rows {
		if r.item == "1: Front end (Program/1000)" {
			foundRow = true
			if r.median != "225000 lines/s" || r.iqr != "137500 lines/s" {
				t.Errorf("row %+v, want median 225000 lines/s and IQR 137500 lines/s", r)
			}
		}
	}
	if !foundRow {
		t.Fatal("missing report row 1: Front end (Program/1000)")
	}

	// The allocated bytes of every sub-benchmark are recorded without a
	// target, in the text and the JSON report, with their median and IQR,
	// and never count as a miss: every target of this fixture is met.
	_, ok, _, err := measureFrontEnd(1, true, nil, feConst(1000, 50, &calls))
	if err != nil {
		t.Fatal(err)
	}
	ok[1].s.iqr = 1250000 // Program/1000, bytes: prints as 1.25 MB, its median 50,000 as 0.05 MB
	if !ok[1].bytes || ok[1].bench.name != "Program/1000" {
		t.Fatalf("ok[1] = %s, want the bytes of Program/1000", ok[1].label())
	}
	rows, items, missed, err = frontEndResults(ok, target1LinesPerSec, 1, 1)
	if err != nil || missed {
		t.Fatalf("missed %v, error %v; want neither", missed, err)
	}
	byItem := map[string]jsonItem{}
	for _, it := range items {
		byItem[it.Name] = it
	}
	byRow := map[string]row{}
	for _, r := range rows {
		byRow[r.item] = r
	}
	for _, b := range feBenches {
		name := "1: Front-end bytes (" + b.name + ")"
		want := jsonItem{Name: name, Unit: "B", Median: 50 * float64(b.lines), Status: "recorded"}
		if b.name == "Program/1000" {
			want.IQR = 1250000
		}
		if got := byItem[name]; got != want {
			t.Errorf("JSON item %+v, want %+v", got, want)
		}
		wantRow := row{name, fmtBytes(want.Median), fmtBytes(want.IQR), "none", "recorded"}
		if got := byRow[name]; got != wantRow {
			t.Errorf("row %+v, want %+v", got, wantRow)
		}
	}
}

func TestSummarizeFrontEndPreservesFraction(t *testing.T) {
	mk := func(ns, by float64) feSample {
		s := feSample{}
		for _, b := range feBenches {
			s[b.name] = feValue{ns: ns, bytes: by}
		}
		return s
	}
	ms := summarizeFrontEnd([]feSample{mk(20_000_000, 0), mk(20_000_001, 1)})
	timeM, bytesM := ms[0], ms[1]
	if timeM.s.med != 20_000_000.5 || timeM.s.iqr != 0.5 {
		t.Fatalf("front-end time stats = (%v, %v), want (20000000.5, 0.5)", timeM.s.med, timeM.s.iqr)
	}
	if bytesM.s.med != 0.5 || bytesM.s.iqr != 0.5 {
		t.Fatalf("front-end bytes stats = (%v, %v), want (0.5, 0.5)", bytesM.s.med, bytesM.s.iqr)
	}
}

func TestEffectiveCalibration(t *testing.T) {
	const refCal = 100 * time.Millisecond
	const calDur = 2 * refCal

	if cal, ref := effectiveCalibration(false, calDur, refCal); cal != 1 || ref != 1 {
		t.Fatalf("effectiveCalibration(false) = (%v, %v), want (1ns, 1ns)", cal, ref)
	}
	if cal, ref := effectiveCalibration(true, calDur, refCal); cal != calDur || ref != refCal {
		t.Fatalf("effectiveCalibration(true) = (%v, %v), want (%v, %v)", cal, ref, calDur, refCal)
	}

	// Front-end throughput of 125,000 lines/s (8,000 ns/line) misses the
	// unscaled 200,000 lines/s target and passes when scaled by 2x (100,000).
	var calls int
	_, cur, _, err := measureFrontEnd(1, true, nil, feConst(8000, 50, &calls))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scale      bool
		wantMissed bool
		wantTarget float64
	}{
		{false, true, 200_000},
		{true, false, 100_000},
	} {
		feCal, feRef := effectiveCalibration(tc.scale, calDur, refCal)
		_, items, missed, err := frontEndResults(cur, target1LinesPerSec, feCal, feRef)
		if err != nil {
			t.Fatalf("scale=%v: %v", tc.scale, err)
		}
		if items[0].Target != tc.wantTarget {
			t.Errorf("frontEndResults scale=%v: target %v, want %v", tc.scale, items[0].Target, tc.wantTarget)
		}
		if missed != tc.wantMissed {
			t.Errorf("frontEndResults scale=%v: missed=%v, want %v", tc.scale, missed, tc.wantMissed)
		}

		// Duration of 15 ms against a 10 ms target misses unscaled and passes
		// when scaled by 2x (20 ms).
		_, _, durMissed := durationResult("item", "item", stats{med: float64(15 * time.Millisecond)}, 10*time.Millisecond, tc.scale, calDur, refCal, 2)
		if durMissed != tc.wantMissed {
			t.Errorf("durationResult scale=%v: missed=%v, want %v", tc.scale, durMissed, tc.wantMissed)
		}
	}
}
