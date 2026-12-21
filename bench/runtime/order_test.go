package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/bench/benchutil"
)

// fakeVersions writes 3*numPlaces programs that log their name and shift to
// one file and print frames and a checksum as the workloads do.
func fakeVersions(t *testing.T, frames int) (bins [3][numPlaces]string, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "order.log")
	for v, name := range []string{"chi", "checked", "unchecked"} {
		for p, shift := range placeShifts {
			tag := fmt.Sprintf("%s@%d", name, shift)
			bins[v][p] = filepath.Join(dir, fmt.Sprintf("%s_p%d", name, shift))
			script := fmt.Sprintf("#!/bin/sh\necho %s >> %q\ni=0\nwhile [ $i -lt %d ]; do echo 1000; i=$((i+1)); done\necho 42\n", tag, log, frames)
			if err := os.WriteFile(bins[v][p], []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	return bins, log
}

// TestMeasureWorkloadRotatesFirstVersion checks the order in which the
// versions run: within each repetition it visits all four places; at each
// place it runs each version once; and the starting version rotates from one
// place to the next and with the process offset.
func TestMeasureWorkloadRotatesFirstVersion(t *testing.T) {
	for _, tc := range []struct {
		offset int
		want   string
	}{
		{0, "chi@0 checked@0 unchecked@0 | checked@16 unchecked@16 chi@16 | unchecked@32 chi@32 checked@32 | chi@48 checked@48 unchecked@48 | checked@0 unchecked@0 chi@0 | unchecked@16 chi@16 checked@16 | chi@32 checked@32 unchecked@32 | checked@48 unchecked@48 chi@48"},
		{1, "checked@0 unchecked@0 chi@0 | unchecked@16 chi@16 checked@16 | chi@32 checked@32 unchecked@32 | checked@48 unchecked@48 chi@48 | unchecked@0 chi@0 checked@0 | chi@16 checked@16 unchecked@16 | checked@32 unchecked@32 chi@32 | unchecked@48 chi@48 checked@48"},
		{2, "unchecked@0 chi@0 checked@0 | chi@16 checked@16 unchecked@16 | checked@32 unchecked@32 chi@32 | unchecked@48 chi@48 checked@48 | chi@0 checked@0 unchecked@0 | checked@16 unchecked@16 chi@16 | unchecked@32 chi@32 checked@32 | chi@48 checked@48 unchecked@48"},
	} {
		bins, log := fakeVersions(t, 2)
		w := workloadSpec{name: "fake", measured: 2}
		res, err := measureWorkload(bins, w, 2, tc.offset)
		if err != nil {
			t.Fatal(err)
		}
		if res.checksum != "42" {
			t.Fatalf("checksum %q", res.checksum)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		names := strings.Fields(string(data))
		var steps []string
		var first [3]int
		for i := 0; i+3 <= len(names); i += 3 {
			steps = append(steps, strings.Join(names[i:i+3], " "))
			switch {
			case strings.HasPrefix(names[i], "chi@"):
				first[0]++
			case strings.HasPrefix(names[i], "checked@"):
				first[1]++
			case strings.HasPrefix(names[i], "unchecked@"):
				first[2]++
			}
		}
		if got := strings.Join(steps, " | "); got != tc.want || len(names) != 24 {
			t.Errorf("offset %d: order\n got %s\nwant %s", tc.offset, got, tc.want)
		}
		for v, n := range first {
			if n < 2 || n > 3 {
				t.Errorf("offset %d: version %d started %d of 8 places, want 2 or 3 (%v)", tc.offset, v, n, first)
			}
		}
	}
}

// TestAcceptProcessesStartOnEachVersion checks that the five acceptance
// processes get different offsets, so that over them every version is run
// first in about as many place-steps as the others.
func TestAcceptProcessesStartOnEachVersion(t *testing.T) {
	if defaultRuns != 2 {
		t.Fatalf("defaultRuns = %d, want 2", defaultRuns)
	}
	if acceptPlaceRuns != 3 {
		t.Fatalf("acceptPlaceRuns = %d, want 3", acceptPlaceRuns)
	}
	var first [3]int
	totalSteps := acceptRuns * acceptPlaceRuns * numPlaces
	for i := 0; i < acceptRuns; i++ {
		args := acceptArgs(i, "r.json")
		cfg, err := parseArgs(args)
		if err != nil {
			t.Fatalf("acceptArgs(%d) = %v: %v", i, args, err)
		}
		if cfg.runs != acceptPlaceRuns || cfg.ratiosOut != "r.json" || cfg.offset != i {
			t.Fatalf("acceptArgs(%d) = %+v, want runs=%d ratiosOut=r.json offset=%d", i, cfg, acceptPlaceRuns, i)
		}
		for r := 0; r < cfg.runs; r++ {
			for p := 0; p < numPlaces; p++ {
				first[runOrder(r*numPlaces+p, cfg.offset)[0]]++
			}
		}
	}
	lo, hi := totalSteps/3, (totalSteps+2)/3
	for v, n := range first {
		if n < lo || n > hi {
			t.Fatalf("version %d first in %d of %d place-steps, want %d or %d (%v)", v, n, totalSteps, lo, hi, first)
		}
	}
}

// TestBuildWorkloadPassesNoCache builds a workload with stand-ins for the
// compiler and the C compiler that log their arguments, and checks that all
// four .chi builds use --no-cache (15.7) with the CC wrapper and all C builds
// pass -include with the pad header.
func TestBuildWorkloadPassesNoCache(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args.log")
	// Stand-in chidoli logs CC and args and creates the file of -o.
	chiScript := fmt.Sprintf("#!/bin/sh\necho \"CC=$CC $*\" >> %q\nprev=\nfor a in \"$@\"; do\n    if [ \"$prev\" = -o ]; then : > \"$a\"; fi\n    prev=$a\ndone\n", log)
	ccScript := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nprev=\nfor a in \"$@\"; do\n    if [ \"$prev\" = -o ]; then : > \"$a\"; fi\n    prev=$a\ndone\n", log)
	chidoli, cc := filepath.Join(dir, "chidoli"), filepath.Join(dir, "cc")
	if err := os.WriteFile(chidoli, []byte(chiScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cc, []byte(ccScript), 0o755); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if _, err := buildWorkloadUnchecked(chidoli, cc, work, workloadSpec{name: "slices", count: 64, warmup: 1, measured: 1}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 3*numPlaces {
		t.Fatalf("got %d build calls, want %d:\n%s", len(lines), 3*numPlaces, string(data))
	}
	for p, shift := range placeShifts {
		wantChi := fmt.Sprintf("CC=%s build %s -o %s --no-cache",
			filepath.Join(work, fmt.Sprintf("cc_pad_%d.sh", shift)),
			filepath.Join(work, "slices.chi"),
			filepath.Join(work, fmt.Sprintf("slices_chi_p%d", shift)))
		if lines[p] != wantChi {
			t.Fatalf("chi build %d:\n got %q\nwant %q", p, lines[p], wantChi)
		}
		wantInc := "-include " + filepath.Join(work, fmt.Sprintf("pad_%d.h", shift))
		if !strings.Contains(lines[numPlaces+p], wantInc) {
			t.Fatalf("checked C build %d missing %q: %q", p, wantInc, lines[numPlaces+p])
		}
		if !strings.Contains(lines[2*numPlaces+p], wantInc) {
			t.Fatalf("unchecked C build %d missing %q: %q", p, wantInc, lines[2*numPlaces+p])
		}
	}
}

// TestSlicesUsesEveryFrame checks that every frame's smoothing result is
// used: if only the last frame smoothed, as an optimizer could arrange if
// the earlier results were never read, the checksum must change. It runs the
// unchecked C version, whose checksum the other two versions must match
// (TestRuntimeChecksumsAgree).
func TestSlicesUsesEveryFrame(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := workloadFS.ReadFile("workloads/slices_unchecked.c")
	if err != nil {
		t.Fatal(err)
	}
	src, err := patchSource(raw, true, 64, 2, 5)
	if err != nil {
		t.Fatal(err)
	}
	const call = "        smooth3(ys, xs);\n"
	if !bytes.Contains(src, []byte(call)) {
		t.Fatalf("slices_unchecked.c: %q not found", call)
	}
	lastOnly := bytes.Replace(src, []byte(call), []byte("        if (frame == WARMUP_FRAMES + MEASURED_FRAMES - 1) {\n    "+call+"        }\n"), 1)
	checksum := func(name string, src []byte) string {
		t.Helper()
		srcPath, bin := filepath.Join(dir, name+".c"), filepath.Join(dir, name)
		if err := os.WriteFile(srcPath, src, 0o644); err != nil {
			t.Fatal(err)
		}
		args := append([]string{"-I", dir}, cFlags...)
		if out, err := exec.Command(benchutil.CCompiler(), append(args, "-o", bin, srcPath)...).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
		_, sum, _, err := runBinary(bin, 5)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	if every, last := checksum("every", src), checksum("last", lastOnly); every == last {
		t.Fatalf("checksum %s is the same when only the last frame smooths", every)
	}
}
