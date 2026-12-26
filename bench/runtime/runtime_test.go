package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/bench/benchutil"
)

func TestRuntimeChecksumsAgree(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping run-time benchmark checksum test in -short mode")
	}

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	compilerBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCommonHeader(tmpDir); err != nil {
		t.Fatal(err)
	}
	cc := benchutil.CCompiler()

	checksums := map[string]string{}
	for _, w := range defaultWorkloads {
		chiSrc := filepath.Join(repoRoot, "bench", "runtime", "workloads", w.name+".chi")
		if out, err := exec.Command(compilerBin, "fmt", "--check", chiSrc).CombinedOutput(); err != nil {
			t.Fatalf("%s: fmt --check failed: %v\n%s", w.name, err, out)
		}
		small := w
		small.count = 64
		small.warmup = 2
		small.measured = 5
		bins, err := buildWorkload(compilerBin, cc, tmpDir, small)
		if err != nil {
			t.Fatalf("%s: %v", w.name, err)
		}
		res, err := measureWorkload(bins, small, 1, 0)
		if err != nil {
			t.Fatalf("%s: %v", w.name, err)
		}
		checksums[w.name] = res.checksum
		t.Logf("%s: checksum=%s", w.name, res.checksum)
	}
	if checksums["particles_columns"] != checksums["particles_soa"] {
		t.Fatalf("particles_columns checksum %q != particles_soa checksum %q",
			checksums["particles_columns"], checksums["particles_soa"])
	}

	// E3-8 (rule 7.6): also check sizes that are not multiples of 4 or 8
	// (85, for which each loop of particles_columns runs five times or more,
	// and 5) across all workloads, building one binary per version to exercise
	// incomplete SIMD tails without repeating the 4x alignment-shift builds.
	for _, count := range []int{85, 5} {
		sizeDir := filepath.Join(tmpDir, fmt.Sprintf("n%d", count))
		if err := os.MkdirAll(sizeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeCommonHeader(sizeDir); err != nil {
			t.Fatal(err)
		}
		sizeSums := map[string]string{}
		for _, w := range defaultWorkloads {
			small := w
			small.count = count
			small.warmup = 2
			small.measured = 5
			sum := checkWorkloadChecksumOnce(t, compilerBin, cc, sizeDir, small)
			sizeSums[w.name] = sum
			t.Logf("%s (count=%d): checksum=%s", w.name, count, sum)
		}
		if sizeSums["particles_columns"] != sizeSums["particles_soa"] {
			t.Fatalf("count=%d: particles_columns checksum %q != particles_soa checksum %q",
				count, sizeSums["particles_columns"], sizeSums["particles_soa"])
		}
	}

	// Length 0 for the column and lane workloads (stack-array workloads cannot
	// have length 0 in C11).
	zeroDir := filepath.Join(tmpDir, "n0")
	if err := os.MkdirAll(zeroDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeCommonHeader(zeroDir); err != nil {
		t.Fatal(err)
	}
	for _, w := range defaultWorkloads {
		if w.name != "particles_columns" && w.name != "particles_lanes" {
			continue
		}
		small := w
		small.count = 0
		small.warmup = 2
		small.measured = 5
		sum := checkWorkloadChecksumOnce(t, compilerBin, cc, zeroDir, small)
		if sum != "0" {
			t.Fatalf("%s (count=0): checksum = %q, want 0", w.name, sum)
		}
	}
}

func checkWorkloadChecksumOnce(t *testing.T, compilerBin, cc, dir string, w workloadSpec) string {
	t.Helper()
	linkPath, linkObj, err := prepareLinkFile(cc, dir, w.linkFile)
	if err != nil {
		t.Fatalf("%s (count=%d): %v", w.name, w.count, err)
	}
	files := [3]struct {
		srcName string
		outName string
		isC     bool
	}{
		{w.name + ".chi", w.name + "_chi", false},
		{w.name + "_checked.c", w.name + "_checked", true},
		{w.name + "_unchecked.c", w.name + "_unchecked", true},
	}
	var want string
	for i, f := range files {
		raw, err := workloadFS.ReadFile("workloads/" + f.srcName)
		if err != nil {
			t.Fatalf("%s: %v", f.srcName, err)
		}
		patched, err := patchSource(raw, f.isC, w.count, w.warmup, w.measured)
		if err != nil {
			t.Fatalf("%s: %v", f.srcName, err)
		}
		srcPath := filepath.Join(dir, f.srcName)
		outPath := filepath.Join(dir, f.outName)
		if err := os.WriteFile(srcPath, patched, 0o644); err != nil {
			t.Fatal(err)
		}
		var cmd *exec.Cmd
		if f.isC {
			args := append([]string{"-I", dir}, cFlags...)
			args = append(args, "-o", outPath, srcPath)
			if linkObj != "" {
				args = append(args, linkObj)
			}
			cmd = exec.Command(cc, args...)
		} else {
			args := chidoliBuildArgs(srcPath, outPath)
			if linkPath != "" {
				args = append(args, "--link", linkPath)
			}
			cmd = exec.Command(compilerBin, args...)
		}
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s (count=%d): build %s: %v\n%s", w.name, w.count, f.srcName, err, out)
		}
		_, sum, _, err := runBinary(outPath, w.measured)
		if err != nil {
			t.Fatalf("%s (count=%d): run %s: %v", w.name, w.count, versionNames[i], err)
		}
		if i == 0 {
			want = sum
		} else if sum != want {
			t.Fatalf("%s (count=%d): checksum mismatch for %s: got %q, want %q",
				w.name, w.count, versionNames[i], sum, want)
		}
	}
	return want
}

func TestBuildWorkloadVerifiesShifts(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-build shift verification test in -short mode")
	}

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	compilerBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCommonHeader(tmpDir); err != nil {
		t.Fatal(err)
	}
	cc := benchutil.CCompiler()
	small := workloadSpec{name: "integers", count: 64, warmup: 1, measured: 1}

	bins, err := buildWorkload(compilerBin, cc, tmpDir, small)
	if err != nil {
		t.Fatalf("buildWorkload(%s) unexpected error: %v", small.name, err)
	}

	for v := 0; v < 3; v++ {
		t.Run("duplicate +0 at +16 for "+versionNames[v], func(t *testing.T) {
			data, err := os.ReadFile(bins[v][0])
			if err != nil {
				t.Fatal(err)
			}
			dupPath := filepath.Join(t.TempDir(), filepath.Base(bins[v][1]))
			if err := os.WriteFile(dupPath, data, 0o755); err != nil {
				t.Fatal(err)
			}
			broken := bins
			broken[v][1] = dupPath
			err = verifyWorkloadShifts(broken, small.name)
			if err == nil {
				t.Fatalf("verifyWorkloadShifts succeeded with %s +16 replaced by +0", versionNames[v])
			}
			if !strings.Contains(err.Error(), versionNames[v]) {
				t.Fatalf("error = %q, want mention of %q", err.Error(), versionNames[v])
			}
		})
	}

	t.Run("buildWorkload fails when CC ignores pad", func(t *testing.T) {
		noPadDir := t.TempDir()
		if err := writeCommonHeader(noPadDir); err != nil {
			t.Fatal(err)
		}
		noPadCC := filepath.Join(t.TempDir(), "cc_no_pad.sh")
		script := fmt.Sprintf(`#!/bin/sh
n=$#
i=0
skip=0
while [ "$i" -lt "$n" ]; do
    arg=$1
    shift
    i=$((i + 1))
    if [ "$skip" -eq 1 ]; then
        skip=0
        continue
    fi
    if [ "$arg" = "-include" ]; then
        skip=1
        continue
    fi
    set -- "$@" "$arg"
done
exec %s "$@"
`, shQuote(cc))
		if err := os.WriteFile(noPadCC, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		// The programs build, so the error must be that of the shift check: the
		// four addresses are equal (Mach-O) or there is no pad (ELF).
		_, err := buildWorkload(compilerBin, noPadCC, noPadDir, small)
		if err == nil {
			t.Fatal("buildWorkload succeeded when C compiler dropped -include pad")
		}
		if msg := err.Error(); !strings.Contains(msg, "duplicate address modulo 64") &&
			!strings.Contains(msg, "pad end symbol") {
			t.Fatalf("error = %q, want one of the shift check", msg)
		}
	})
}

func TestRunAllUnwritableStdout(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the compiler")
	}
	origWorkloads := defaultWorkloads
	defaultWorkloads = nil
	defer func() { defaultWorkloads = origWorkloads }()

	f, err := os.CreateTemp(t.TempDir(), "closed-stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	origStdout := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = origStdout }()

	err = runAll(1, "", 0, "")
	if err == nil {
		t.Fatal("runAll with closed stdout succeeded, want error")
	}
	if !strings.Contains(err.Error(), "write report") {
		t.Fatalf("runAll error = %q, want mention of \"write report\"", err.Error())
	}
}
