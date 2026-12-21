package main

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

//go:embed workloads/*
var workloadFS embed.FS

var cFlags = []string{
	"-std=c11", "-O2", "-fwrapv", "-fno-strict-aliasing",
	"-ffp-contract=off", "-fno-finite-loops", "-pthread", "-lm",
}

var versionNames = [3]string{"Chidoli", "checked C", "unchecked C"}

type workloadSpec struct {
	name            string
	count           int
	warmup          int
	measured        int
	targetChecked   float64
	targetUnchecked float64
}

var defaultWorkloads = []workloadSpec{
	{name: "particles_aos", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
	{name: "particles_soa", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
	{name: "integers", count: 500000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
	{name: "collision", count: 1000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
	{name: "slices", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
	{name: "handles", count: 400000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
	{name: "spawn", count: 160000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
	{name: "large_structs", count: 64000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
	{name: "frame_arena", count: 400000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
}

type versionStats struct {
	mean    float64
	median  float64
	p95     float64
	p99     float64
	p999    float64
	max     float64
	peakRSS int64
}

type workloadResult struct {
	spec     workloadSpec
	checksum string
	stats    [3]versionStats
}

func writeCommonHeader(tmpDir string) error {
	data, err := workloadFS.ReadFile("workloads/common.h")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(tmpDir, "common.h"), data, 0o644)
}

func patchSource(src []byte, isC bool, count, warmup, measured int) ([]byte, error) {
	type repl struct{ prefix, line string }
	var repls []repl
	if isC {
		repls = []repl{
			{"#define COUNT ", fmt.Sprintf("#define COUNT %d", count)},
			{"#define WARMUP_FRAMES ", fmt.Sprintf("#define WARMUP_FRAMES %d", warmup)},
			{"#define MEASURED_FRAMES ", fmt.Sprintf("#define MEASURED_FRAMES %d", measured)},
		}
	} else {
		repls = []repl{
			{"let count: i64 = ", fmt.Sprintf("let count: i64 = %d", count)},
			{"let warmup_frames: i64 = ", fmt.Sprintf("let warmup_frames: i64 = %d", warmup)},
			{"let measured_frames: i64 = ", fmt.Sprintf("let measured_frames: i64 = %d", measured)},
		}
	}
	lines := strings.Split(string(src), "\n")
	found := make([]bool, len(repls))
	for i, l := range lines {
		for j, r := range repls {
			if strings.HasPrefix(l, r.prefix) {
				lines[i] = r.line
				found[j] = true
			}
		}
	}
	for j, ok := range found {
		if !ok {
			return nil, fmt.Errorf("constant %q not found", repls[j].prefix)
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

func buildWorkload(compilerBin, cc, tmpDir string, w workloadSpec) ([3]string, error) {
	var bins [3]string
	files := [3]struct {
		srcName string
		outName string
		isC     bool
	}{
		{w.name + ".chi", w.name + "_chi", false},
		{w.name + "_checked.c", w.name + "_checked", true},
		{w.name + "_unchecked.c", w.name + "_unchecked", true},
	}

	for i, f := range files {
		raw, err := workloadFS.ReadFile("workloads/" + f.srcName)
		if err != nil {
			return bins, err
		}
		patched, err := patchSource(raw, f.isC, w.count, w.warmup, w.measured)
		if err != nil {
			return bins, fmt.Errorf("%s: %w", f.srcName, err)
		}
		srcPath := filepath.Join(tmpDir, f.srcName)
		if err := os.WriteFile(srcPath, patched, 0o644); err != nil {
			return bins, err
		}
		outPath := filepath.Join(tmpDir, f.outName)
		var cmd *exec.Cmd
		if f.isC {
			args := append([]string{"-I", tmpDir}, cFlags...)
			args = append(args, "-o", outPath, srcPath)
			cmd = exec.Command(cc, args...)
		} else {
			cmd = exec.Command(compilerBin, chidoliBuildArgs(srcPath, outPath)...)
		}
		cmd.Dir = tmpDir
		if out, err := cmd.CombinedOutput(); err != nil {
			return bins, fmt.Errorf("build %s: %v\n%s", f.srcName, err, out)
		}
		bins[i] = outPath
	}
	return bins, nil
}

func runBinary(bin string, wantFrames int) ([]int64, string, int64, error) {
	cmd := exec.Command(bin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, "", 0, fmt.Errorf("run %s: %v\nstderr: %s", filepath.Base(bin), err, stderr.String())
	}

	var peakRSS int64
	if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok && ru != nil {
		peakRSS = int64(ru.Maxrss)
		if runtime.GOOS != "darwin" {
			peakRSS *= 1024
		}
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != wantFrames+1 {
		return nil, "", 0, fmt.Errorf("%s: got %d lines, want %d", filepath.Base(bin), len(lines), wantFrames+1)
	}
	frames := make([]int64, wantFrames)
	for i := 0; i < wantFrames; i++ {
		v, err := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
		if err != nil || v < 0 {
			return nil, "", 0, fmt.Errorf("%s: invalid frame time line %d: %q", filepath.Base(bin), i+1, lines[i])
		}
		frames[i] = v
	}
	checksum := strings.TrimSpace(lines[wantFrames])
	return frames, checksum, peakRSS, nil
}

func measureWorkload(bins [3]string, w workloadSpec, runs, offset int) (workloadResult, error) {
	var res workloadResult
	res.spec = w
	var allFrames [3][]int64
	var maxRSS [3]int64
	var wantChecksum string

	for r := 0; r < runs; r++ {
		for _, v := range runOrder(r, offset) {
			frames, sum, rss, err := runBinary(bins[v], w.measured)
			if err != nil {
				return res, err
			}
			if wantChecksum == "" {
				wantChecksum = sum
			} else if sum != wantChecksum {
				return res, fmt.Errorf("%s: checksum mismatch for %s on run %d: got %q, want %q",
					w.name, versionNames[v], r+1, sum, wantChecksum)
			}
			allFrames[v] = append(allFrames[v], frames...)
			if rss > maxRSS[v] {
				maxRSS[v] = rss
			}
		}
	}

	res.checksum = wantChecksum
	for v := 0; v < 3; v++ {
		res.stats[v] = computeStats(allFrames[v], maxRSS[v])
	}
	return res, nil
}

func computeStats(samples []int64, peakRSS int64) versionStats {
	sorted := append([]int64(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var sum float64
	for _, x := range sorted {
		sum += float64(x)
	}
	return versionStats{
		mean:    sum / float64(len(sorted)),
		median:  percentileNs(sorted, 0.50),
		p95:     percentileNs(sorted, 0.95),
		p99:     percentileNs(sorted, 0.99),
		p999:    percentileNs(sorted, 0.999),
		max:     float64(sorted[len(sorted)-1]),
		peakRSS: peakRSS,
	}
}

func percentileNs(sorted []int64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := p * float64(len(sorted)-1)
	lo := int(pos)
	if lo+1 >= len(sorted) {
		return float64(sorted[lo])
	}
	return float64(sorted[lo]) + (pos-float64(lo))*float64(sorted[lo+1]-sorted[lo])
}

// chidoliBuildArgs returns the arguments of the build of a workload's .chi
// version. It has --no-cache (15.7): the program is measured as built from
// scratch, never from a stored result.
func chidoliBuildArgs(srcPath, outPath string) []string {
	return []string{"build", srcPath, "-o", outPath, "--no-cache"}
}

// runOrder returns the order in which repetition r of a benchmark process
// runs the three versions. The first version rotates from one repetition to
// the next, and offset shifts the rotation, so that separate processes of
// -accept start on different versions (D19). Every repetition runs each
// version once.
func runOrder(r, offset int) [3]int {
	start := ((r+offset)%3 + 3) % 3
	return [3]int{start, (start + 1) % 3, (start + 2) % 3}
}
