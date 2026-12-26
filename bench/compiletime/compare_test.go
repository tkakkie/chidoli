package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSlowdownCounts(t *testing.T) {
	tests := []struct {
		name string
		base stats
		cur  stats
		want bool
	}{
		{
			name: "exact 5 percent does not count",
			base: stats{med: 1000, iqr: 0},
			cur:  stats{med: 1050, iqr: 0},
			want: false,
		},
		{
			name: "just over 5 percent with zero IQR counts",
			base: stats{med: 1000, iqr: 0},
			cur:  stats{med: 1051, iqr: 0},
			want: true,
		},
		{
			name: "exact twice larger base IQR does not count",
			base: stats{med: 1000, iqr: 50},
			cur:  stats{med: 1100, iqr: 10},
			want: false,
		},
		{
			name: "just over twice larger base IQR counts",
			base: stats{med: 1000, iqr: 50},
			cur:  stats{med: 1101, iqr: 10},
			want: true,
		},
		{
			name: "exact twice larger cur IQR does not count",
			base: stats{med: 1000, iqr: 10},
			cur:  stats{med: 1100, iqr: 50},
			want: false,
		},
		{
			name: "just over twice larger cur IQR counts",
			base: stats{med: 1000, iqr: 10},
			cur:  stats{med: 1101, iqr: 50},
			want: true,
		},
		{
			name: "faster current version does not count",
			base: stats{med: 1000, iqr: 0},
			cur:  stats{med: 800, iqr: 0},
			want: false,
		},
		{
			name: "equal medians do not count",
			base: stats{med: 1000, iqr: 0},
			cur:  stats{med: 1000, iqr: 0},
			want: false,
		},
		{
			name: "zero baseline does not count",
			base: stats{med: 0, iqr: 0},
			cur:  stats{med: 100, iqr: 0},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := slowdownCounts(tc.base, tc.cur); got != tc.want {
				t.Fatalf("slowdownCounts(%+v, %+v) = %v, want %v", tc.base, tc.cur, got, tc.want)
			}
		})
	}
}

func TestIsRegression(t *testing.T) {
	b := stats{med: 1000, iqr: 10}
	tests := []struct {
		name           string
		b1, c1, b2, c2 stats
		want           bool
	}{
		{
			name: "exact 10 percent on both runs is regression",
			b1:   b, c1: stats{med: 1100, iqr: 10},
			b2: b, c2: stats{med: 1100, iqr: 10},
			want: true,
		},
		{
			name: "just below 10 percent on first run is not regression",
			b1:   b, c1: stats{med: 1099, iqr: 10},
			b2: b, c2: stats{med: 1150, iqr: 10},
			want: false,
		},
		{
			name: "just below 10 percent on second run is not regression",
			b1:   b, c1: stats{med: 1150, iqr: 10},
			b2: b, c2: stats{med: 1099, iqr: 10},
			want: false,
		},
		{
			name: "not reproduced on second run is not regression",
			b1:   b, c1: stats{med: 1200, iqr: 10},
			b2: b, c2: stats{med: 1020, iqr: 10},
			want: false,
		},
		{
			name: "second run >= 10 percent but masked by IQR is not regression",
			b1:   b, c1: stats{med: 1200, iqr: 10},
			b2: stats{med: 1000, iqr: 100}, c2: stats{med: 1200, iqr: 10},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRegression(tc.b1, tc.c1, tc.b2, tc.c2); got != tc.want {
				t.Fatalf("isRegression = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRunnerFactorAndScaleTarget(t *testing.T) {
	if _, err := runnerFactor(200*time.Millisecond, 0); err == nil {
		t.Fatal("expected error for zero referenceCalibration")
	}
	if _, err := runnerFactor(0, 200*time.Millisecond); err == nil {
		t.Fatal("expected error for zero calibration time")
	}
	f, err := runnerFactor(300*time.Millisecond, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if f != 1.5 {
		t.Fatalf("factor = %v, want 1.5", f)
	}
	if got := scaleTarget(100*time.Millisecond, f); got != float64(150*time.Millisecond) {
		t.Fatalf("scaleTarget(100ms, 1.5) = %v, want 150ms", got)
	}
	if got := scaleTarget(0, f); got != 0 {
		t.Fatalf("scaleTarget(0, 1.5) = %v, want 0", got)
	}

	// Exact integer boundary: 173,000,692 / 173,000,000 * 20ms is exactly
	// 20,000,080 ns, even though the float64 product is 20,000,079.999999996.
	// Equal must pass; half a nanosecond more must miss.
	const (
		refCal   = 173_000_000 * time.Nanosecond
		exactCal = 173_000_692 * time.Nanosecond
		fracCal  = 173_000_005 * time.Nanosecond
	)
	if status, missed := judgeDuration(stats{med: 20_000_080}, 20*time.Millisecond, exactCal, refCal); status != "pass" || missed {
		t.Fatalf("judgeDuration(20,000,080ns, 20ms * 173000692/173000000) = (%q, %v), want (pass, false)", status, missed)
	}
	if status, missed := judgeDuration(stats{med: 20_000_080.5}, 20*time.Millisecond, exactCal, refCal); status != "miss" || !missed {
		t.Fatalf("judgeDuration(20,000,080.5ns, 20ms * 173000692/173000000) = (%q, %v), want (miss, true)", status, missed)
	}

	// Fractional nanosecond target must not be rounded before comparison:
	// 173,000,005 / 173,000,000 * 20ms = 20,000,000.578... ns, so 20,000,001 ns misses.
	fracFactor, err := runnerFactor(fracCal, refCal)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	eff := scaleTarget(20*time.Millisecond, fracFactor)
	if status, missed := judgeDuration(stats{med: 20_000_001}, 20*time.Millisecond, fracCal, refCal); status != "miss" || !missed {
		t.Fatalf("judgeDuration(20,000,001ns, 20ms * 173000005/173000000) = (%q, %v), want (miss, true)", status, missed)
	}
	if status, missed := judgeDuration(stats{med: 20_000_000}, 20*time.Millisecond, fracCal, refCal); status != "pass" || missed {
		t.Fatalf("judgeDuration(20,000,000ns, 20ms * 173000005/173000000) = (%q, %v), want (pass, false)", status, missed)
	}
	if got := fmtDurNS(eff); got != "20.0ms" {
		t.Fatalf("fmtDurNS(%.6f) = %q, want 20.0ms", eff, got)
	}
}

func TestMissedThreeInARow(t *testing.T) {
	const (
		bytesLin   = "1: Front-end bytes linearity (max growth/r)"
		throughput = "1: Front-end throughput (Program 1,000)"
	)
	cur := []jsonItem{
		{Name: feTimeLinearityItem, Status: "miss"},
		{Name: bytesLin, Status: "miss"},
		{Name: throughput, Status: "miss"},
		{Name: "b", Status: "miss"},
		{Name: "c", Status: "pass"},
		{Name: "e", Status: "miss"},
	}
	prev1 := jsonReport{Items: []jsonItem{
		{Name: feTimeLinearityItem, Status: "miss"},
		{Name: bytesLin, Status: "miss"},
		{Name: throughput, Status: "miss"},
		{Name: "b", Status: "pass"},
		{Name: "c", Status: "miss"},
		// "e" absent from prev1
	}}
	prev2 := jsonReport{Items: []jsonItem{
		{Name: feTimeLinearityItem, Status: "miss"},
		{Name: bytesLin, Status: "miss"},
		{Name: throughput, Status: "miss"},
		{Name: "b", Status: "miss"},
		{Name: "c", Status: "miss"},
		{Name: "e", Status: "miss"},
	}}
	wantMissed := []string{bytesLin, throughput}
	wantConfirm := []string{feTimeLinearityItem}
	gotMissed, gotConfirm := missedThreeInARow(cur, prev1, prev2)
	if !reflect.DeepEqual(gotMissed, wantMissed) || !reflect.DeepEqual(gotConfirm, wantConfirm) {
		t.Fatalf("missedThreeInARow(prev1, prev2) = (%v, %v), want (%v, %v)", gotMissed, gotConfirm, wantMissed, wantConfirm)
	}
	// Order of previous files must not matter.
	gotMissed, gotConfirm = missedThreeInARow(cur, prev2, prev1)
	if !reflect.DeepEqual(gotMissed, wantMissed) || !reflect.DeepEqual(gotConfirm, wantConfirm) {
		t.Fatalf("missedThreeInARow(prev2, prev1) = (%v, %v), want (%v, %v)", gotMissed, gotConfirm, wantMissed, wantConfirm)
	}
	// Missed only twice appears in neither list.
	twicePrev1 := jsonReport{Items: []jsonItem{
		{Name: feTimeLinearityItem, Status: "pass"},
		{Name: bytesLin, Status: "pass"},
	}}
	gotMissed, gotConfirm = missedThreeInARow(cur, twicePrev1, prev2)
	if len(gotMissed) != 0 || len(gotConfirm) != 0 {
		t.Fatalf("missed only twice: got (%v, %v), want both empty", gotMissed, gotConfirm)
	}
	// Empty results must be non-nil empty slices.
	emptyMissed, emptyConfirm := missedThreeInARow([]jsonItem{{Name: feTimeLinearityItem, Status: "pass"}}, prev1, prev2)
	if emptyMissed == nil || len(emptyMissed) != 0 || emptyConfirm == nil || len(emptyConfirm) != 0 {
		t.Fatalf("expected non-nil empty slices, got (%#v, %#v)", emptyMissed, emptyConfirm)
	}
}

func TestExitCodePrecedence(t *testing.T) {
	tests := []struct {
		name                      string
		hasErr, hasReg, anyMissed bool
		want                      int
	}{
		{"all pass", false, false, false, 0},
		{"target missed, linearity of the generated C and of the front end included, is 1", false, false, true, 1},
		{"regression wins over target miss", false, true, true, 3},
		{"regression alone is 3", false, true, false, 3},
		{"error wins over regression", true, true, true, 2},
		{"error wins over target miss", true, false, true, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := exitCode(tc.hasErr, tc.hasReg, tc.anyMissed)
			if got != tc.want {
				t.Fatalf("exitCode = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestValidateConfig(t *testing.T) {
	if _, err := validateConfig(config{runs: 0}, 0); err == nil {
		t.Fatal("expected error for runs=0")
	}
	if _, err := validateConfig(config{runs: maxRuns}, 0); err != nil {
		t.Fatalf("unexpected error for runs=%d: %v", maxRuns, err)
	}
	if _, err := validateConfig(config{runs: maxRuns + 1}, 0); err == nil {
		t.Fatalf("expected error for runs=%d", maxRuns+1)
	}
	if _, err := validateConfig(config{runs: 5, scale: true}, 0); err == nil {
		t.Fatal("expected error for -scale with zero referenceCalibration")
	}
	if _, err := validateConfig(config{runs: 5, scale: true}, 150*time.Millisecond); err != nil {
		t.Fatalf("unexpected error for -scale with positive ref: %v", err)
	}
	if _, err := validateConfig(config{runs: 5, scale: false}, 0); err != nil {
		t.Fatalf("unexpected error without -scale: %v", err)
	}
	for _, bad := range []string{"onlyone.json", "a.json,b.json,c.json", ",b.json", "a.json,"} {
		if _, err := validateConfig(config{runs: 5, previous: bad}, 0); err == nil {
			t.Fatalf("expected error for -previous=%q", bad)
		}
	}
	paths, err := validateConfig(config{runs: 5, previous: "a.json, b.json"}, 0)
	if err != nil {
		t.Fatalf("unexpected error for valid -previous: %v", err)
	}
	if !reflect.DeepEqual(paths, []string{"a.json", "b.json"}) {
		t.Fatalf("paths = %v, want [a.json b.json]", paths)
	}
}

func TestPreviousRefusesSameFile(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "prev1.json")
	f2 := filepath.Join(dir, "prev2.json")
	rep := jsonReport{Items: []jsonItem{{Name: "x", Status: "miss"}}}
	if err := writeJSON(f1, rep); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(f2, rep); err != nil {
		t.Fatal(err)
	}
	sym := filepath.Join(dir, "prev1_link.json")
	if err := os.Symlink(f1, sym); err != nil {
		t.Fatal(err)
	}
	relSame := dir + "/./prev1.json"

	for _, tc := range []struct {
		name   string
		p1, p2 string
	}{
		{"identical path", f1, f1},
		{"dot segment to same file", f1, relSame},
		{"symlink to same file", f1, sym},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateConfig(config{runs: 5, previous: tc.p1 + "," + tc.p2}, 0); err == nil {
				t.Fatalf("validateConfig accepted same file (%q, %q)", tc.p1, tc.p2)
			}
			if _, _, err := readPreviousReports(tc.p1, tc.p2); err == nil {
				t.Fatalf("readPreviousReports accepted same file (%q, %q)", tc.p1, tc.p2)
			}
		})
	}

	if _, err := validateConfig(config{runs: 5, previous: f1 + "," + f2}, 0); err != nil {
		t.Fatalf("validateConfig rejected distinct files: %v", err)
	}
	if _, _, err := readPreviousReports(f1, f2); err != nil {
		t.Fatalf("readPreviousReports rejected distinct files: %v", err)
	}
}

func TestMeasureAlternatingOrderAndFallback(t *testing.T) {
	t.Run("alternates versions and which goes first", func(t *testing.T) {
		var order []string
		runBase := func(iter int) (time.Duration, error) {
			order = append(order, fmt.Sprintf("B:%d", iter))
			return 100 * time.Millisecond, nil
		}
		runCur := func(iter int) (time.Duration, error) {
			order = append(order, fmt.Sprintf("C:%d", iter))
			return 120 * time.Millisecond, nil
		}
		b, c, hasBase, err := measureAlternating(4, true, runBase, runCur)
		if err != nil || !hasBase {
			t.Fatalf("got hasBase=%v err=%v", hasBase, err)
		}
		if b.med != float64(100*time.Millisecond) || c.med != float64(120*time.Millisecond) {
			t.Fatalf("medians = (%v, %v), want (100ms, 120ms)", b.med, c.med)
		}
		want := []string{"B:-1", "C:-1", "B:0", "C:0", "C:1", "B:1", "B:2", "C:2", "C:3", "B:3"}
		if !reflect.DeepEqual(order, want) {
			t.Fatalf("order = %v, want %v", order, want)
		}
	})

	t.Run("nil baseline still runs all current runs", func(t *testing.T) {
		var curIters []int
		_, c, hasBase, err := measureAlternating(3, true, nil, func(iter int) (time.Duration, error) {
			curIters = append(curIters, iter)
			return 50 * time.Millisecond, nil
		})
		if err != nil || hasBase {
			t.Fatalf("got hasBase=%v err=%v", hasBase, err)
		}
		if c.med != float64(50*time.Millisecond) {
			t.Fatalf("cur med = %v, want 50ms", c.med)
		}
		if !reflect.DeepEqual(curIters, []int{-1, 0, 1, 2}) {
			t.Fatalf("curIters = %v, want [-1 0 1 2]", curIters)
		}
	})

	t.Run("baseline failure mid-run drops baseline and finishes current", func(t *testing.T) {
		var baseIters, curIters []int
		_, c, hasBase, err := measureAlternating(3, true,
			func(iter int) (time.Duration, error) {
				baseIters = append(baseIters, iter)
				if iter == 1 {
					return 0, errors.New("baseline rejected workload")
				}
				return 100 * time.Millisecond, nil
			},
			func(iter int) (time.Duration, error) {
				curIters = append(curIters, iter)
				return 80 * time.Millisecond, nil
			},
		)
		if err != nil || hasBase {
			t.Fatalf("got hasBase=%v err=%v", hasBase, err)
		}
		if c.med != float64(80*time.Millisecond) {
			t.Fatalf("cur med = %v, want 80ms", c.med)
		}
		if !reflect.DeepEqual(baseIters, []int{-1, 0, 1}) {
			t.Fatalf("baseIters = %v, want [-1 0 1]", baseIters)
		}
		if !reflect.DeepEqual(curIters, []int{-1, 0, 1, 2}) {
			t.Fatalf("curIters = %v, want [-1 0 1 2]", curIters)
		}
	})

	t.Run("current failure returns error", func(t *testing.T) {
		_, _, _, err := measureAlternating(3, true,
			func(int) (time.Duration, error) { return 10 * time.Millisecond, nil },
			func(iter int) (time.Duration, error) {
				if iter == 0 {
					return 0, errors.New("cur failed")
				}
				return 10 * time.Millisecond, nil
			},
		)
		if err == nil {
			t.Fatal("expected error when current fails")
		}
	})
}

func TestCompareItemDecisions(t *testing.T) {
	makeSeries := func(vals ...time.Duration) func(int) (time.Duration, error) {
		i := 0
		return func(int) (time.Duration, error) {
			v := vals[i]
			i++
			return v, nil
		}
	}

	t.Run("regression reproduces at >=10 percent", func(t *testing.T) {
		// runs=1 -> 2 calls per full measurement (warm-up + 1 run), 4 calls total.
		base := makeSeries(100, 100, 100, 100)
		cur := makeSeries(115, 115, 112, 112)
		c, cmp, reg, err := compareItem("item", 1, true, base, cur)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !reg || cmp.result != "regression" {
			t.Fatalf("got reg=%v result=%q, want true/regression", reg, cmp.result)
		}
		if c.med != 115 {
			t.Fatalf("cur med = %v, want 115 (first measurement)", c.med)
		}
	})

	t.Run("slowdown not reproduced does not fail", func(t *testing.T) {
		base := makeSeries(100, 100, 100, 100)
		cur := makeSeries(120, 120, 102, 102)
		_, cmp, reg, err := compareItem("item", 1, true, base, cur)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if reg || cmp.result != "slowdown (not reproduced)" {
			t.Fatalf("got reg=%v result=%q, want false/'slowdown (not reproduced)'", reg, cmp.result)
		}
	})

	t.Run("reproduced slowdown below 10 percent does not fail", func(t *testing.T) {
		base := makeSeries(1000, 1000, 1000, 1000)
		cur := makeSeries(1070, 1070, 1080, 1080)
		_, cmp, reg, err := compareItem("item", 1, true, base, cur)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if reg || cmp.result != "slowdown" {
			t.Fatalf("got reg=%v result=%q, want false/slowdown", reg, cmp.result)
		}
	})

	t.Run("missing baseline reports no baseline", func(t *testing.T) {
		cur := makeSeries(50, 50)
		c, cmp, reg, err := compareItem("item", 1, true, nil, cur)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if reg || cmp.hasBase || cmp.result != "no baseline" || c.med != 50 {
			t.Fatalf("unexpected result: c=%+v cmp=%+v reg=%v", c, cmp, reg)
		}
	})

	t.Run("baseline rejecting new workload does not fail comparison", func(t *testing.T) {
		baseCalls, curCalls := 0, 0
		base := func(int) (time.Duration, error) {
			baseCalls++
			return 0, errors.New("baseline compiler exited 1 on new workload")
		}
		cur := func(int) (time.Duration, error) {
			curCalls++
			return 120 * time.Millisecond, nil
		}
		c, cmp, reg, err := compareItem("3: Build Appendix D", 3, true, base, cur)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if reg || cmp.hasBase || cmp.result != "no baseline" {
			t.Fatalf("got cmp=%+v reg=%v, want hasBase=false result='no baseline' reg=false", cmp, reg)
		}
		if c.med != float64(120*time.Millisecond) {
			t.Fatalf("cur med = %v, want 120ms", c.med)
		}
		if baseCalls != 1 || curCalls != 4 {
			t.Fatalf("calls base=%d cur=%d, want 1 (warm-up only) and 4 (warm-up + 3 runs)", baseCalls, curCalls)
		}
		if code := exitCode(false, reg, false); code != 0 {
			t.Fatalf("exitCode = %d, want 0", code)
		}
	})
}

// TestCompareItemBaselineRemeasureFailure checks D26: a baseline that worked
// in the first measurement and fails during slowdown re-measurement is a
// measurement failure (exit code 2) that keeps the first measurement's result,
// while a baseline that never worked stays "no baseline".
func TestCompareItemBaselineRemeasureFailure(t *testing.T) {
	t.Run("baseline fails on second measurement", func(t *testing.T) {
		baseCalls := 0
		base := func(int) (time.Duration, error) {
			baseCalls++
			// runs=2 -> warm-up + 2 timed runs = 3 calls in the first measurement.
			if baseCalls <= 3 {
				return 100 * time.Millisecond, nil
			}
			return 0, errors.New("baseline crashed on re-measurement")
		}
		cur := func(int) (time.Duration, error) {
			return 120 * time.Millisecond, nil
		}
		c, cmp, reg, err := compareItem("3: Build 1,000 lines", 2, true, base, cur)
		if err == nil {
			t.Fatal("baseline failure on second measurement succeeded, want error")
		}
		if reg {
			t.Fatalf("reg = true, want false")
		}
		if !cmp.hasBase {
			t.Fatalf("cmp.hasBase = false (result=%q), want first measurement kept", cmp.result)
		}
		if cmp.base.med != float64(100*time.Millisecond) || cmp.cur.med != float64(120*time.Millisecond) || c.med != float64(120*time.Millisecond) {
			t.Fatalf("medians = (base %v, cur %v, ret %v), want (100ms, 120ms, 120ms)", cmp.base.med, cmp.cur.med, c.med)
		}
		if cmp.result != "slowdown (re-measurement failed)" {
			t.Fatalf("cmp.result = %q, want %q", cmp.result, "slowdown (re-measurement failed)")
		}
		if code := exitCode(err != nil, reg, false); code != 2 {
			t.Fatalf("exitCode = %d, want 2", code)
		}
	})

	t.Run("baseline never worked stays no baseline", func(t *testing.T) {
		base := func(int) (time.Duration, error) {
			return 0, errors.New("baseline rejected workload")
		}
		cur := func(int) (time.Duration, error) {
			return 120 * time.Millisecond, nil
		}
		c, cmp, reg, err := compareItem("3: Build Appendix G", 2, true, base, cur)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if reg || cmp.hasBase || cmp.result != "no baseline" || c.med != float64(120*time.Millisecond) {
			t.Fatalf("got c=%+v cmp=%+v reg=%v, want no baseline with cur=120ms", c, cmp, reg)
		}
		if code := exitCode(false, reg, false); code != 0 {
			t.Fatalf("exitCode = %d, want 0", code)
		}
	})
}

func TestJSONReadWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.json")
	in := jsonReport{
		CalibrationNS: 180_000_000,
		Factor:        1.25,
		Items: []jsonItem{
			{Name: "2a: Start-up (lexical error)", Unit: "ns", Median: 5_000_000, IQR: 200_000, Target: 20_000_000, Status: "pass"},
		},
	}
	if err := writeJSON(path, in); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(raw), `"missed_three_in_a_row": []`) {
		t.Fatalf("expected empty JSON array for missed_three_in_a_row, got:\n%s", raw)
	}
	if !strings.Contains(string(raw), `"confirm_on_reference": []`) {
		t.Fatalf("expected empty JSON array for confirm_on_reference, got:\n%s", raw)
	}
	got, err := readJSON(path)
	if err != nil {
		t.Fatalf("readJSON: %v", err)
	}
	if got.CalibrationNS != in.CalibrationNS || got.Factor != in.Factor || len(got.Items) != 1 || len(got.MissedThreeInARow) != 0 || len(got.ConfirmOnReference) != 0 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}

	if _, err := readJSON(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("expected error for missing file")
	}
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readJSON(badPath); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	emptyObj := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyObj, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readJSON(emptyObj); err == nil {
		t.Fatal("expected error for JSON missing items")
	}
}

// TestReadJSONValidation checks E3-11: an earlier result with an unknown
// status, a repeated item, or an empty name is rejected, while an earlier
// result that lacks items is still accepted.
func TestReadJSONValidation(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		body string
	}{
		{"unknown status", `{"items":[{"name":"x","status":"mis"}]}`},
		{"empty status", `{"items":[{"name":"x","status":""}]}`},
		{"repeated item", `{"items":[{"name":"x","status":"pass"},{"name":"x","status":"miss"}]}`},
		{"empty name", `{"items":[{"name":"","status":"pass"}]}`},
		{"blank name", `{"items":[{"name":"   ","status":"pass"}]}`},
	} {
		p := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
		if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readJSON(p); err == nil {
			t.Errorf("%s: readJSON succeeded, want error", tc.name)
		}
	}

	// Earlier reports with fewer items (or none) and valid statuses are allowed.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"empty items", `{"items":[]}`},
		{"subset with all valid statuses", `{"items":[{"name":"a","status":"pass"},{"name":"b","status":"miss"},{"name":"c","status":"recorded"}]}`},
	} {
		p := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
		if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readJSON(p); err != nil {
			t.Errorf("%s: readJSON failed: %v", tc.name, err)
		}
	}
}

func TestJSONUndefinedCLinearity(t *testing.T) {
	dir := t.TempDir()
	undefItem := cLinearityJSONItem(1.5, true, "miss")
	newPath := filepath.Join(dir, "new.json")
	if err := writeJSON(newPath, jsonReport{
		CalibrationNS: 173_000_000,
		Factor:        1,
		Items:         []jsonItem{undefItem},
	}); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	raw, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(raw), `"median": "undefined"`) {
		t.Fatalf("expected \"median\": \"undefined\" in JSON, got:\n%s", raw)
	}
	if !strings.Contains(string(raw), `"status": "miss"`) {
		t.Fatalf("expected \"status\": \"miss\" in JSON, got:\n%s", raw)
	}

	gotNew, err := readJSON(newPath)
	if err != nil {
		t.Fatalf("readJSON(new): %v", err)
	}
	if len(gotNew.Items) != 1 || !gotNew.Items[0].Undefined || gotNew.Items[0].Median != 0 || gotNew.Items[0].Status != "miss" {
		t.Fatalf("round-trip undefined item = %+v, want Undefined=true Median=0 Status=miss", gotNew.Items)
	}

	// Earlier reports with a numeric median must still decode and participate
	// in the three-in-a-row miss check alongside new reports.
	oldPath := filepath.Join(dir, "old.json")
	oldJSON := `{"calibration_ns":173000000,"factor":1,"items":[{"name":"4: C linearity (max growth/r)","unit":"ratio","median":0,"iqr":0,"target":1.2,"status":"miss"}],"missed_three_in_a_row":[],"confirm_on_reference":[]}`
	if err := os.WriteFile(oldPath, []byte(oldJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	gotOld, err := readJSON(oldPath)
	if err != nil {
		t.Fatalf("readJSON(old): %v", err)
	}
	if len(gotOld.Items) != 1 || gotOld.Items[0].Undefined || gotOld.Items[0].Status != "miss" {
		t.Fatalf("decoded old item = %+v, want Undefined=false Status=miss", gotOld.Items)
	}

	missed, confirm := missedThreeInARow([]jsonItem{undefItem}, gotOld, gotNew)
	if !reflect.DeepEqual(missed, []string{cLinearityItem}) || len(confirm) != 0 {
		t.Fatalf("missedThreeInARow = (%v, %v), want ([%s], [])", missed, confirm, cLinearityItem)
	}

	badMedPath := filepath.Join(dir, "bad_median.json")
	badMedJSON := `{"items":[{"name":"x","unit":"ratio","median":"bogus","iqr":0,"target":1.2,"status":"miss"}]}`
	if err := os.WriteFile(badMedPath, []byte(badMedJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readJSON(badMedPath); err == nil {
		t.Fatal("expected error for invalid string median")
	}
}

// TestCLinearityMissExitStatus follows a miss of the linearity of the
// generated C, with and without -baseline, to the exit status: it is a missed
// target, 1, and never a regression, 3.
func TestCLinearityMissExitStatus(t *testing.T) {
	for _, baseline := range []bool{false, true} {
		status, missed, regression := cLinearityOutcome(true, baseline)
		if status != "miss" || !missed || regression {
			t.Fatalf("baseline=%v: over the target: status %q, missed %v, regression %v; want miss, true, false", baseline, status, missed, regression)
		}
		if got := exitCode(false, regression, missed); got != 1 {
			t.Fatalf("baseline=%v: exit status %d for a linearity miss, want 1", baseline, got)
		}
		status, missed, regression = cLinearityOutcome(false, baseline)
		if status != "pass" || missed || regression {
			t.Fatalf("baseline=%v: at the target: status %q, missed %v, regression %v; want pass, false, false", baseline, status, missed, regression)
		}
		if got := exitCode(false, regression, missed); got != 0 {
			t.Fatalf("baseline=%v: exit status %d at the target, want 0", baseline, got)
		}
	}
}

func TestJudgeThroughputExactScaledBoundary(t *testing.T) {
	const (
		cal = 173_000_173 * time.Nanosecond
		ref = 173_000_000 * time.Nanosecond
	)
	m := feMetric{
		bench: feBench{name: "Program/1000", family: "Program", lines: 1000},
		obs:   []float64{5_000_005},
	}
	if status, missed := judgeThroughput(m, target1LinesPerSec, cal, ref); status != "pass" || missed {
		t.Fatalf("exact boundary: got (%q, %v), want (pass, false)", status, missed)
	}
	m.obs = []float64{5_000_006}
	if status, missed := judgeThroughput(m, target1LinesPerSec, cal, ref); status != "miss" || !missed {
		t.Fatalf("1 ns slower than boundary: got (%q, %v), want (miss, true)", status, missed)
	}
	// Even number of runs: median of 5,000,005 and 5,000,005 is exact.
	m.obs = []float64{5_000_005, 5_000_005}
	if status, missed := judgeThroughput(m, target1LinesPerSec, cal, ref); status != "pass" || missed {
		t.Fatalf("even runs at boundary: got (%q, %v), want (pass, false)", status, missed)
	}
}

func TestDurationResultCalibrationChoice(t *testing.T) {
	const (
		target = 100 * time.Millisecond
		ref    = 173 * time.Millisecond
		cal    = 2 * ref
		factor = 2.0
	)
	s := stats{med: float64(150 * time.Millisecond), iqr: float64(2 * time.Millisecond)}

	r, it, missed := durationResult("display", "stable", s, target, false, cal, ref, factor)
	if !missed || r.status != "miss" || it.Status != "miss" || it.Target != float64(target) {
		t.Fatalf("unscaled: missed=%v row=%+v item=%+v, want miss against unscaled target", missed, r, it)
	}

	r, it, missed = durationResult("display", "stable", s, target, true, cal, ref, factor)
	if missed || r.status != "pass" || it.Status != "pass" || it.Target != float64(2*target) {
		t.Fatalf("scaled: missed=%v row=%+v item=%+v, want pass against 2x target", missed, r, it)
	}

	slow := stats{med: float64(2*target + 1), iqr: 0}
	r, it, missed = durationResult("display", "stable", slow, target, true, cal, ref, factor)
	if !missed || r.status != "miss" || it.Status != "miss" {
		t.Fatalf("scaled over boundary: missed=%v row=%+v item=%+v, want miss", missed, r, it)
	}

	r, it, missed = durationResult("display", "stable", s, 0, true, cal, ref, factor)
	if missed || r.status != "recorded" || r.target != "none" || it.Target != 0 {
		t.Fatalf("zero target: missed=%v row=%+v item=%+v, want recorded/none", missed, r, it)
	}
}

// D26: a failed re-measurement fails the whole run, also beside a regression,
// and the comparisons after it still count.
func TestComparisonOutcome(t *testing.T) {
	failed := fmt.Errorf("%w: item", errBaselineRemeasure)
	for _, tc := range []struct {
		name string
		regs []bool
		errs []error
		want int
	}{
		{"nothing found", []bool{false, false}, []error{nil, nil}, 0},
		{"regression", []bool{true, false}, []error{nil, nil}, 3},
		{"failed", []bool{false, false}, []error{failed, nil}, 2},
		{"regression, then failed", []bool{true, false}, []error{nil, failed}, 2},
		{"failed, then regression", []bool{false, true}, []error{failed, nil}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var o comparisonOutcome
			for i, reg := range tc.regs {
				if err := o.add(reg, tc.errs[i]); err != nil {
					t.Fatalf("add: %v", err)
				}
			}
			if got := o.exitCode(false); got != tc.want {
				t.Errorf("exitCode = %d, want %d", got, tc.want)
			}
		})
	}
	other := errors.New("compiler crashed")
	var o comparisonOutcome
	if err := o.add(false, other); !errors.Is(err, other) || o.measurementFailed {
		t.Errorf("add(other error) = %v, failed = %v, want the error itself and false", err, o.measurementFailed)
	}
}

type failingWriter struct {
	err error
}

func (f failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestPrintReportWriteError(t *testing.T) {
	wantErr := errors.New("disk full")
	rd := reportData{
		runs:   5,
		calDur: 150 * time.Millisecond,
		rows:   []row{{"2a: Start-up (lexical error)", "5.0ms", "0.1ms", "20.0ms", "pass"}},
	}
	if err := printReport(failingWriter{err: wantErr}, rd); !errors.Is(err, wantErr) {
		t.Fatalf("printReport error = %v, want %v", err, wantErr)
	}
}
