package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const (
	testHelperEnv = "CHIDOLI_RT_TEST_HELPER"
	acceptModeEnv = "CHIDOLI_RT_ACCEPT_MODE"
	touchMiBEnv   = "CHIDOLI_RT_TOUCH_MIB"
	framesEnv     = "CHIDOLI_RT_FRAMES"
)

func TestMain(m *testing.M) {
	switch os.Getenv(testHelperEnv) {
	case "":
		os.Exit(m.Run())
	case "accept-child":
		runAcceptChildHelper()
	case "main-accept":
		if err := os.Setenv(testHelperEnv, "accept-child"); err != nil {
			fmt.Fprintf(os.Stderr, "helper setenv: %v\n", err)
			os.Exit(3)
		}
		main()
		os.Exit(0)
	case "touch-mem":
		runTouchMemHelper()
	default:
		fmt.Fprintf(os.Stderr, "unknown %s=%q\n", testHelperEnv, os.Getenv(testHelperEnv))
		os.Exit(2)
	}
}

func runAcceptChildHelper() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper parseArgs: %v\n", err)
		os.Exit(2)
	}
	if cfg.runs != acceptPlaceRuns || cfg.ratiosOut == "" {
		fmt.Fprintf(os.Stderr, "helper unexpected args: %+v\n", cfg)
		os.Exit(2)
	}

	mode := os.Getenv(acceptModeEnv)
	switch mode {
	case "no-file-run-2":
		if cfg.offset == 1 {
			os.Exit(0)
		}
	case "bad-json-run-4":
		if cfg.offset == 3 {
			if err := os.WriteFile(cfg.ratiosOut, []byte("{not json"), 0o600); err != nil {
				fmt.Fprintf(os.Stderr, "helper write bad json: %v\n", err)
				os.Exit(2)
			}
			os.Exit(0)
		}
	case "pass", "miss-binding", "miss-goal", "omit-workload-run-4", "fail-run-3", "fail-silent-run-3":
	default:
		fmt.Fprintf(os.Stderr, "unknown %s=%q\n", acceptModeEnv, mode)
		os.Exit(2)
	}

	wrs := make([]workloadRatio, 0, len(defaultWorkloads))
	for j, w := range defaultWorkloads {
		if mode == "omit-workload-run-4" && cfg.offset == 3 && j == 0 {
			continue
		}
		chk := 1.01
		unc := 1.02
		if mode == "miss-binding" && j == 0 && cfg.offset >= 2 {
			chk = w.targetChecked + 0.05
		}
		if mode == "miss-goal" && j == 0 {
			unc = w.targetUnchecked + 0.05
		}
		wrs = append(wrs, makeWorkloadRatio(w.name, chk, unc))
	}
	if err := writeRatiosFile(cfg.ratiosOut, runRatios{Workloads: wrs}); err != nil {
		fmt.Fprintf(os.Stderr, "helper writeRatiosFile: %v\n", err)
		os.Exit(2)
	}
	if cfg.offset == 2 {
		switch mode {
		case "fail-run-3":
			fmt.Fprintln(os.Stderr, "simulated child failure on run 3")
			os.Exit(1)
		case "fail-silent-run-3":
			os.Exit(1)
		}
	}
	os.Exit(0)
}

func runTouchMemHelper() {
	mib, err := strconv.Atoi(os.Getenv(touchMiBEnv))
	if err != nil || mib <= 0 {
		fmt.Fprintf(os.Stderr, "invalid %s=%q\n", touchMiBEnv, os.Getenv(touchMiBEnv))
		os.Exit(2)
	}
	frames := 1
	if s := os.Getenv(framesEnv); s != "" {
		frames, err = strconv.Atoi(s)
		if err != nil || frames <= 0 {
			fmt.Fprintf(os.Stderr, "invalid %s=%q\n", framesEnv, s)
			os.Exit(2)
		}
	}

	buf := make([]byte, mib<<20)
	var sum byte
	for i := 0; i < len(buf); i += 4096 {
		buf[i] = byte(i/4096 + 1)
		sum ^= buf[i]
	}
	runtime.KeepAlive(buf)
	if sum == 0 && buf[0] == 0 {
		os.Exit(3)
	}

	for i := 0; i < frames; i++ {
		fmt.Println(1000)
	}
	fmt.Println(42)
	os.Exit(0)
}

func TestRunBinaryPeakRSS(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const wantMiB = 64
	t.Setenv(testHelperEnv, "touch-mem")
	t.Setenv(touchMiBEnv, strconv.Itoa(wantMiB))
	t.Setenv(framesEnv, "2")

	frames, sum, rss, err := runBinary(exe, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || sum != "42" {
		t.Fatalf("frames=%v sum=%q, want 2 frames and checksum 42", frames, sum)
	}
	const minBytes = int64(wantMiB) << 20
	const maxBytes = int64(1) << 30
	if rss < minBytes || rss >= maxBytes {
		t.Fatalf("peakRSS = %d bytes, want in [%d, %d)", rss, minBytes, maxBytes)
	}
}

func TestMeasureWorkloadPeakRSSMax(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bins, _ := fakeVersions(t, 2)
	countFile := filepath.Join(t.TempDir(), "count")

	// Replace only one middle place (place +32) of checked C (version 1) so
	// that it touches 256 MiB only on its middle repetition (run 2 of 3).
	const spikeMiB = 256
	script := fmt.Sprintf(`#!/bin/sh
n=$(cat %s 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" > %s
if [ "$n" -eq 2 ]; then
    exec env %s=touch-mem %s=%d %s=2 %s
fi
echo 1000
echo 1000
echo 42
`, shQuote(countFile), shQuote(countFile), testHelperEnv, touchMiBEnv, spikeMiB, framesEnv, shQuote(exe))
	if err := os.WriteFile(bins[1][2], []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	w := workloadSpec{name: "fake", measured: 2}
	res, err := measureWorkload(bins, w, 3, 0)
	if err != nil {
		t.Fatal(err)
	}

	const minSpike = int64(spikeMiB) << 20
	const maxSpike = int64(16) << 30 // only a wrong unit exceeds it

	gotSpike := res.stats[1].peakRSS
	if gotSpike < minSpike || gotSpike >= maxSpike {
		t.Fatalf("checked C peakRSS = %d bytes, want in [%d, %d)", gotSpike, minSpike, maxSpike)
	}
	for _, v := range []int{0, 2} {
		got := res.stats[v].peakRSS
		if got <= 0 {
			t.Fatalf("%s peakRSS = %d bytes, want > 0", versionNames[v], got)
		}
		if gotSpike < 2*got {
			t.Fatalf("checked C peakRSS (%d) not at least twice %s (%d)", gotSpike, versionNames[v], got)
		}
	}
}

func TestFmtPlaceSpread(t *testing.T) {
	cases := []struct {
		name string
		in   [numPlaces]float64
		want string
	}{
		{"all equal", [numPlaces]float64{100, 100, 100, 100}, "1.000x"},
		{"fastest first slowest last", [numPlaces]float64{100, 120, 150, 200}, "2.000x"},
		{"slowest first fastest last", [numPlaces]float64{250, 180, 150, 100}, "2.500x"},
		{"fastest middle slowest middle", [numPlaces]float64{120, 80, 200, 150}, "2.500x"},
		{"fastest first slowest middle", [numPlaces]float64{100, 150, 120, 130}, "1.500x"},
		{"fastest middle slowest last", [numPlaces]float64{120, 110, 80, 160}, "2.000x"},
		{"zero at first", [numPlaces]float64{0, 100, 120, 150}, "n/a"},
		{"zero at middle", [numPlaces]float64{100, 0, 120, 150}, "n/a"},
		{"zero at last", [numPlaces]float64{100, 120, 150, 0}, "n/a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fmtPlaceSpread(tc.in); got != tc.want {
				t.Fatalf("fmtPlaceSpread(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRunBinaryFrameTimes(t *testing.T) {
	writeScript := func(t *testing.T, name, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("zero accepted", func(t *testing.T) {
		bin := writeScript(t, "zero.sh", "echo 0\necho 1000\necho 42\n")
		frames, sum, _, err := runBinary(bin, 2)
		if err != nil {
			t.Fatalf("runBinary unexpected error: %v", err)
		}
		if len(frames) != 2 || frames[0] != 0 || frames[1] != 1000 || sum != "42" {
			t.Fatalf("got frames=%v sum=%q, want [0 1000] and \"42\"", frames, sum)
		}
	})

	t.Run("negative rejected", func(t *testing.T) {
		bin := writeScript(t, "neg.sh", "echo 1000\necho -1\necho 42\n")
		if _, _, _, err := runBinary(bin, 2); err == nil {
			t.Fatal("runBinary with negative frame time succeeded, want error")
		} else if !strings.Contains(err.Error(), "invalid frame time") {
			t.Fatalf("error %q missing \"invalid frame time\"", err.Error())
		}
	})
}

func TestRatioStatus(t *testing.T) {
	cases := []struct {
		name   string
		ratio  float64
		target float64
		want   string
	}{
		{"below target", 1.04, 1.05, "met"},
		{"exact target", 1.05, 1.05, "met"},
		{"just above target (ulp)", math.Nextafter(1.05, 2.0), 1.05, "missed"},
		{"just above target (0.0004)", 1.0504, 1.05, "missed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ratioStatus(tc.ratio, tc.target); got != tc.want {
				t.Fatalf("ratioStatus(%.17g, %.17g) = %q, want %q", tc.ratio, tc.target, got, tc.want)
			}
		})
	}
}

func TestParticlesColumnsWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "particles_columns" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("particles_columns missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.10 {
		t.Fatalf("particles_columns targets = (%v, %v), want (1.05, 1.10)", found.targetChecked, found.targetUnchecked)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/particles_columns.chi", false},
		{"workloads/particles_columns_checked.c", true},
		{"workloads/particles_columns_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestParticlesLanesWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "particles_lanes" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("particles_lanes missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.10 {
		t.Fatalf("particles_lanes targets = (%v, %v), want (1.05, 1.10)", found.targetChecked, found.targetUnchecked)
	}
	if found.count%8 == 0 || found.count%4 == 0 {
		t.Fatalf("particles_lanes count = %d, want no multiple of 8 or 4", found.count)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/particles_lanes.chi", false},
		{"workloads/particles_lanes_checked.c", true},
		{"workloads/particles_lanes_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 85, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestSpritesWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "sprites" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("sprites missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.50 {
		t.Fatalf("sprites targets = (%v, %v), want (1.05, 1.50)", found.targetChecked, found.targetUnchecked)
	}
	if found.linkFile != "sprites_draw.c" {
		t.Fatalf("sprites linkFile = %q, want %q", found.linkFile, "sprites_draw.c")
	}
	if _, err := workloadFS.ReadFile("workloads/" + found.linkFile); err != nil {
		t.Fatalf("read %s: %v", found.linkFile, err)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/sprites.chi", false},
		{"workloads/sprites_checked.c", true},
		{"workloads/sprites_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestMapsWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "maps" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("maps missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.50 {
		t.Fatalf("maps targets = (%v, %v), want (1.05, 1.50)", found.targetChecked, found.targetUnchecked)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/maps.chi", false},
		{"workloads/maps_checked.c", true},
		{"workloads/maps_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestDefaultWorkloadsTable(t *testing.T) {
	want := []workloadSpec{
		{name: "particles_aos", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "particles_soa", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "integers", count: 500000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "collision", count: 2000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "slices", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "handles", count: 400000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "spawn", count: 160000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "large_structs", count: 64000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "frame_arena", count: 400000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "particles_columns", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "particles_lanes", count: 500003, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "sprites", count: 64000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50, linkFile: "sprites_draw.c"},
		{name: "maps", count: 100000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
	}
	if len(defaultWorkloads) != len(want) {
		t.Fatalf("len(defaultWorkloads) = %d, want %d", len(defaultWorkloads), len(want))
	}
	for i, w := range want {
		if defaultWorkloads[i] != w {
			t.Errorf("defaultWorkloads[%d] = %+v, want %+v", i, defaultWorkloads[i], w)
		}
		if w.linkFile != "" {
			if _, err := workloadFS.ReadFile("workloads/" + w.linkFile); err != nil {
				t.Errorf("%s: read linkFile %s: %v", w.name, w.linkFile, err)
			}
		}
		for _, f := range []struct {
			suffix string
			isC    bool
		}{
			{".chi", false},
			{"_checked.c", true},
			{"_unchecked.c", true},
		} {
			path := "workloads/" + w.name + f.suffix
			raw, err := workloadFS.ReadFile(path)
			if err != nil {
				t.Errorf("read %s: %v", path, err)
				continue
			}
			if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
				t.Errorf("patchSource(%s): %v", path, err)
			}
		}
	}
}
