package main

import (
	"debug/elf"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestComputeStatsFourPlaces(t *testing.T) {
	byPlace := [numPlaces][]int64{
		{100, 100, 1000}, // median 100
		{100, 100, 100},  // median 100
		{200, 200, 200},  // median 200
		{500, 500, 500},  // median 500
	}
	// Mean of 4 medians = (100 + 100 + 200 + 500) / 4 = 225.
	// Overall median over all 12 frames = 200 (different from 225).
	// Overall mean over all 12 frames = 300 (different from 225).
	// First place only = 100 (different from 225).
	// Leaving any single place out gives 266.67, 233.33, or 133.33 (all != 225).
	got := computeStats(byPlace, 4096)

	wantMedians := [numPlaces]float64{100, 100, 200, 500}
	if got.placeMedians != wantMedians {
		t.Fatalf("placeMedians = %v, want %v", got.placeMedians, wantMedians)
	}
	if got.figure != 225 {
		t.Fatalf("figure = %v, want 225 (mean of 4 medians)", got.figure)
	}
	if got.mean != 300 {
		t.Fatalf("mean = %v, want 300", got.mean)
	}
	if got.max != 1000 {
		t.Fatalf("max = %v, want 1000", got.max)
	}
	if got.peakRSS != 4096 {
		t.Fatalf("peakRSS = %d, want 4096", got.peakRSS)
	}
}

func TestMeasureWorkloadUsesAllFourPlaces(t *testing.T) {
	dir := t.TempDir()
	// Per-version, per-place frame times:
	//   chi:       [100, 100, 200, 500] -> mean of 4 medians = 225 (all-frame median = 150)
	//   checked:   [100, 100, 200, 400] -> mean of 4 medians = 200 (all-frame median = 150)
	//   unchecked: [ 50,  50, 150, 350] -> mean of 4 medians = 150 (all-frame median = 100)
	times := [3][numPlaces]int64{
		{100, 100, 200, 500},
		{100, 100, 200, 400},
		{50, 50, 150, 350},
	}
	var bins [3][numPlaces]string
	for v := 0; v < 3; v++ {
		for p := 0; p < numPlaces; p++ {
			bin := filepath.Join(dir, fmt.Sprintf("v%d_p%d", v, p))
			script := fmt.Sprintf("#!/bin/sh\necho %d\necho %d\necho %d\necho 99\n",
				times[v][p], times[v][p], times[v][p])
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			bins[v][p] = bin
		}
	}

	w := workloadSpec{name: "synthetic", measured: 3}
	res, err := measureWorkload(bins, w, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantFigures := [3]float64{225, 200, 150}
	for v := 0; v < 3; v++ {
		if res.stats[v].figure != wantFigures[v] {
			t.Fatalf("version %d figure = %v, want %v", v, res.stats[v].figure, wantFigures[v])
		}
		for p := 0; p < numPlaces; p++ {
			if res.stats[v].placeMedians[p] != float64(times[v][p]) {
				t.Fatalf("version %d place %d median = %v, want %d",
					v, p, res.stats[v].placeMedians[p], times[v][p])
			}
		}
	}
	ratios, err := extractRatios([]workloadResult{res})
	if err != nil {
		t.Fatal(err)
	}
	if len(ratios.Workloads) != 1 {
		t.Fatalf("got %d ratio rows, want 1", len(ratios.Workloads))
	}
	got := ratios.Workloads[0]
	if math.Abs(got.Checked-225.0/200.0) > 1e-12 {
		t.Fatalf("checked ratio = %v, want %v", got.Checked, 225.0/200.0)
	}
	if math.Abs(got.Unchecked-225.0/150.0) > 1e-12 {
		t.Fatalf("unchecked ratio = %v, want %v", got.Unchecked, 225.0/150.0)
	}
}

func TestCheckShiftAddrs(t *testing.T) {
	valid := []struct {
		name  string
		addrs [numPlaces]uint64
	}{
		{"aligned 0", [numPlaces]uint64{0x1000, 0x1010, 0x1020, 0x1030}},
		{"offset mod 16", [numPlaces]uint64{0x100c, 0x101c, 0x102c, 0x103c}},
		{"wrap mod 64", [numPlaces]uint64{0x1020, 0x1030, 0x1040, 0x1050}},
		{"permuted", [numPlaces]uint64{0x1034, 0x1004, 0x1024, 0x1014}},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := checkShiftAddrs(tc.addrs); err != nil {
				t.Fatalf("checkShiftAddrs(%v) unexpected error: %v", tc.addrs, err)
			}
		})
	}

	invalid := []struct {
		name  string
		addrs [numPlaces]uint64
	}{
		{"same mod 64", [numPlaces]uint64{0x1000, 0x1040, 0x1020, 0x1030}},
		{"all identical", [numPlaces]uint64{0x1000, 0x1000, 0x1000, 0x1000}},
		{"wrong mod 16", [numPlaces]uint64{0x1000, 0x1014, 0x1020, 0x1030}},
		{"4 bytes apart", [numPlaces]uint64{0x1000, 0x1004, 0x1008, 0x100c}},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := checkShiftAddrs(tc.addrs); err == nil {
				t.Fatalf("checkShiftAddrs(%v) succeeded, want error", tc.addrs)
			}
		})
	}
}

func TestCCWrapperScript(t *testing.T) {
	base := t.TempDir()
	ccDir := filepath.Join(base, "cc dir with space")
	padDir := filepath.Join(base, "pad dir with space")
	scriptDir := filepath.Join(base, "script dir with space")
	for _, d := range []string{ccDir, padDir, scriptDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	fakeCC := filepath.Join(ccDir, "my cc")
	fakeCCBody := `#!/bin/sh
for a in "$@"; do
    printf 'ARG:%s\n' "$a"
done
exit "${FAKE_EXIT:-0}"
`
	if err := os.WriteFile(fakeCC, []byte(fakeCCBody), 0o755); err != nil {
		t.Fatal(err)
	}
	padHdr := filepath.Join(padDir, "pad 16.h")
	if err := os.WriteFile(padHdr, []byte("/* pad */\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	wrapper, err := writeCCWrapper(scriptDir, fakeCC, padHdr, 16)
	if err != nil {
		t.Fatal(err)
	}

	runWrapper := func(exitCode string, args ...string) ([]string, int) {
		t.Helper()
		cmd := exec.Command(wrapper, args...)
		cmd.Env = withEnv(os.Environ(), "FAKE_EXIT", exitCode)
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("run wrapper: %v", err)
			}
			code = ee.ExitCode()
		}
		raw := strings.TrimSuffix(string(out), "\n")
		if raw == "" {
			return nil, code
		}
		return strings.Split(raw, "\n"), code
	}

	t.Run("c source preserves spaces", func(t *testing.T) {
		got, code := runWrapper("0", "-O2", "-DMSG=hello world", "/tmp/my file.c")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		want := []string{
			"ARG:-include",
			"ARG:" + padHdr,
			"ARG:-O2",
			"ARG:-DMSG=hello world",
			"ARG:/tmp/my file.c",
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("args:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("stdin c source adds include", func(t *testing.T) {
		got, code := runWrapper("0", "-x", "c", "-o", "/tmp/out file", "-")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		want := []string{
			"ARG:-include",
			"ARG:" + padHdr,
			"ARG:-x",
			"ARG:c",
			"ARG:-o",
			"ARG:/tmp/out file",
			"ARG:-",
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("args:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("non-c invocation unchanged", func(t *testing.T) {
		got, code := runWrapper("0", "--version", "file with space.o")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		want := []string{
			"ARG:--version",
			"ARG:file with space.o",
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("args:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("preserves non-zero exit status with c source", func(t *testing.T) {
		_, code := runWrapper("7", "foo.c")
		if code != 7 {
			t.Fatalf("exit code = %d, want 7", code)
		}
	})

	t.Run("preserves non-zero exit status without c source", func(t *testing.T) {
		_, code := runWrapper("13", "--version")
		if code != 13 {
			t.Fatalf("exit code = %d, want 13", code)
		}
	})
}

func elfFuncSym(name string, sect elf.SectionIndex, addr uint64) elf.Symbol {
	return elf.Symbol{
		Name:    name,
		Info:    elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC),
		Section: sect,
		Value:   addr,
	}
}

func elfLabelSym(name string, sect elf.SectionIndex, addr uint64) elf.Symbol {
	return elf.Symbol{
		Name:    name,
		Info:    elf.ST_INFO(elf.STB_GLOBAL, elf.STT_NOTYPE),
		Section: sect,
		Value:   addr,
	}
}

func TestCheckELFShiftSyms(t *testing.T) {
	const textSect elf.SectionIndex = 14
	const otherSect elf.SectionIndex = 15

	t.Run("accepts fixed main when first function after pad shifts", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				// C runtime start function before the pad must be ignored.
				elfFuncSym("_start", textSect, 0x1000),
				// Pad labels (even if marked STT_FUNC) must not be chosen.
				elfFuncSym(padStartSymbol, textSect, 0x1040),
				elfFuncSym(padEndSymbol, textSect, padEnd),
				// Non-function label at pad end must be ignored.
				elfLabelSym("label_at_pad_end", textSect, padEnd),
				// Function in another section must be ignored.
				elfFuncSym("other_sect_fn", otherSect, padEnd),
				// First function after pad shifts by +0, +16, +32, +48.
				elfFuncSym("axpy", textSect, padEnd),
				// Main stays at the same address mod 64 (e.g. after GCC .p2align 6).
				elfFuncSym("bench_main", textSect, 0x1400),
			}
		}
		if err := checkELFShiftSyms(places, "bench_main"); err != nil {
			t.Fatalf("checkELFShiftSyms unexpected error: %v", err)
		}
	})

	t.Run("accepts main as first function after pad", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfFuncSym("_start", textSect, 0x1000),
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("chdu_main", textSect, padEnd),
			}
		}
		if err := checkELFShiftSyms(places, "chdu_main"); err != nil {
			t.Fatalf("checkELFShiftSyms unexpected error: %v", err)
		}
	})

	t.Run("fails when first function after pad does not move", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfFuncSym("_start", textSect, 0x1000),
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				// First function aligned to 64 bytes in all four builds.
				elfFuncSym("axpy", textSect, 0x1100),
				elfFuncSym("bench_main", textSect, uint64(0x1400+shift)),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when first function does not move")
		}
		if !strings.Contains(err.Error(), "axpy") {
			t.Fatalf("error = %q, want mention of first function axpy", err.Error())
		}
	})

	t.Run("fails when main lies before pad", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfFuncSym("bench_main", textSect, 0x1020),
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("axpy", textSect, padEnd),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when main lies before pad")
		}
		if !strings.Contains(err.Error(), "lies before pad end") {
			t.Fatalf("error = %q, want mention of main lying before pad end", err.Error())
		}
	})

	t.Run("fails when main is missing", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("axpy", textSect, padEnd),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when main is missing")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Fatalf("error = %q, want mention of missing main symbol", err.Error())
		}
	})

	t.Run("fails when main is in a different section", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("axpy", textSect, padEnd),
				elfFuncSym("bench_main", otherSect, 0x2000),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when main is in another section")
		}
		if !strings.Contains(err.Error(), "section") {
			t.Fatalf("error = %q, want mention of section mismatch", err.Error())
		}
	})

	t.Run("fails when pad end symbol is missing", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			places[p] = []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfFuncSym("bench_main", textSect, uint64(0x1080+shift)),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when pad end symbol is missing")
		}
		if !strings.Contains(err.Error(), padEndSymbol) {
			t.Fatalf("error = %q, want mention of %q", err.Error(), padEndSymbol)
		}
	})
}
