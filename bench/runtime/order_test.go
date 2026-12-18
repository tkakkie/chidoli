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

// fakeVersions writes three programs that log their name to one file and
// print frames and a checksum as the workloads do.
func fakeVersions(t *testing.T, frames int) (bins [3]string, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "order.log")
	for v, name := range []string{"chi", "checked", "unchecked"} {
		bins[v] = filepath.Join(dir, name)
		script := fmt.Sprintf("#!/bin/sh\necho %s >> %q\ni=0\nwhile [ $i -lt %d ]; do echo 1000; i=$((i+1)); done\necho 42\n", name, log, frames)
		if err := os.WriteFile(bins[v], []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bins, log
}

// TestMeasureWorkloadRotatesFirstVersion checks the order in which the
// versions run: the first one rotates between repetitions and with the
// offset of the process, and each repetition runs each version once.
func TestMeasureWorkloadRotatesFirstVersion(t *testing.T) {
	for _, tc := range []struct {
		offset int
		want   string
	}{
		{0, "chi checked unchecked | checked unchecked chi | unchecked chi checked | chi checked unchecked"},
		{1, "checked unchecked chi | unchecked chi checked | chi checked unchecked | checked unchecked chi"},
		{2, "unchecked chi checked | chi checked unchecked | checked unchecked chi | unchecked chi checked"},
	} {
		bins, log := fakeVersions(t, 2)
		w := workloadSpec{name: "fake", measured: 2}
		res, err := measureWorkload(bins, w, 4, tc.offset)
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
		var reps []string
		for i := 0; i+3 <= len(names); i += 3 {
			reps = append(reps, strings.Join(names[i:i+3], " "))
		}
		if got := strings.Join(reps, " | "); got != tc.want || len(names) != 12 {
			t.Errorf("offset %d: order\n got %s\nwant %s", tc.offset, got, tc.want)
		}
	}
}

// TestAcceptProcessesStartOnEachVersion checks that the five acceptance
// processes get different offsets, so that over them every version is run
// first in about as many repetitions as the others.
func TestAcceptProcessesStartOnEachVersion(t *testing.T) {
	var first [3]int
	for i := 0; i < acceptRuns; i++ {
		args := acceptArgs(i, "r.json")
		cfg, err := parseArgs(args)
		if err != nil {
			t.Fatalf("acceptArgs(%d) = %v: %v", i, args, err)
		}
		if cfg.ratiosOut != "r.json" || cfg.offset != i {
			t.Fatalf("acceptArgs(%d) = %+v", i, cfg)
		}
		for r := 0; r < 5; r++ {
			first[runOrder(r, cfg.offset)[0]]++
		}
	}
	for v, n := range first {
		if n < 8 || n > 9 {
			t.Fatalf("version %d first in %d of 25 repetitions, want 8 or 9 (%v)", v, n, first)
		}
	}
}

// TestBuildWorkloadPassesNoCache builds a workload with stand-ins for the
// compiler and the C compiler that log their arguments, and checks that the
// .chi version is built with --no-cache (15.7).
func TestBuildWorkloadPassesNoCache(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args.log")
	// Both stand-ins log their arguments on one line and create the file of -o.
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nprev=\nfor a in \"$@\"; do\n    if [ \"$prev\" = -o ]; then : > \"$a\"; fi\n    prev=$a\ndone\n", log)
	chidoli, cc := filepath.Join(dir, "chidoli"), filepath.Join(dir, "cc")
	for _, p := range []string{chidoli, cc} {
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	work := t.TempDir()
	if _, err := buildWorkload(chidoli, cc, work, workloadSpec{name: "slices", count: 64, warmup: 1, measured: 1}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	want := "build " + filepath.Join(work, "slices.chi") + " -o " + filepath.Join(work, "slices_chi") + " --no-cache"
	if len(lines) != 3 || lines[0] != want {
		t.Fatalf("calls %q, want first %q", lines, want)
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
