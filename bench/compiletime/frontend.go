package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tkakkie/chidoli/bench/gen"
)

// Item 1 of D26: the front end's time and allocated bytes, measured by the
// compiler's own in-process Go benchmark, run as a black box with go test.

const target1LinesPerSec = 200000

// feBench is one sub-benchmark of BenchmarkFrontEnd. Sub-benchmarks of one
// family differ only in size. lines is what gen.Measure counts in the
// program that the sub-benchmark reads, not the number in its name.
type feBench struct {
	name, family string
	lines        int
}

type feGenerator struct {
	name  string
	sizes []int
	gen   func(int) []byte
}

var feGenerators = []feGenerator{
	{"Program", []int{1000, 5000, 10000, 50000}, gen.Program},
	{"LongFunction", []int{300, 3000}, gen.LongFunction},
}

var feBenches = func() []feBench {
	var out []feBench
	for _, g := range feGenerators {
		for _, n := range g.sizes {
			out = append(out, feBench{fmt.Sprintf("%s/%d", g.name, n), g.name, gen.Measure(g.gen(n)).Lines})
		}
	}
	return out
}()

// feSample is one result of each sub-benchmark: nanoseconds and allocated
// bytes per operation.
type feSample map[string]feValue

type feValue struct{ ns, bytes float64 }

// feMetric is the summary of one metric of one sub-benchmark. Bytes are kept
// in stats as plain numbers so that the rules of compare.go apply unchanged.
// obs are the observations of the timed runs. present is false when a
// baseline lacked this sub-benchmark.
type feMetric struct {
	bench   feBench
	bytes   bool
	present bool
	s       stats
	obs     []float64
}

// frontEndArgs are the arguments of one run of the front-end benchmark: one
// count, so that the two checkouts alternate run by run.
func frontEndArgs() []string {
	return []string{"test", "-run", "^$", "-bench", "FrontEnd", "-benchmem", "-count", "1", "./compiler"}
}

// makeFrontEndRunner returns a function that runs the front-end benchmark of
// the current checkout at dir with goCmd and requires every sub-benchmark in
// feBenches.
func makeFrontEndRunner(goCmd, dir string) func(int) (feSample, error) {
	return makeFrontEndRunnerWith(goCmd, dir, parseFrontEnd)
}

// makeFrontEndBaselineRunner returns a function that runs the front-end
// benchmark of an older checkout at dir with goCmd, allowing sub-benchmarks
// that did not exist in the older checkout to be absent.
func makeFrontEndBaselineRunner(goCmd, dir string) func(int) (feSample, error) {
	return makeFrontEndRunnerWith(goCmd, dir, parseFrontEndBaseline)
}

func makeFrontEndRunnerWith(goCmd, dir string, parse func([]byte) (feSample, error)) func(int) (feSample, error) {
	return func(_ int) (feSample, error) {
		cmd := exec.Command(goCmd, frontEndArgs()...)
		cmd.Dir = dir
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("go %s in %s: %v\n%s%s", strings.Join(frontEndArgs(), " "), dir, err, stdout.String(), stderr.String())
		}
		return parse(stdout.Bytes())
	}
}

// parseFrontEnd reads lines such as
//
//	BenchmarkFrontEnd/Program/10000-10  5  31684483 ns/op  315612 lines/s  29795041 B/op  550369 allocs/op
//
// and returns ns/op and B/op of every sub-benchmark in feBenches. Every
// value must be a finite number that a time.Duration can hold, ns/op
// positive and B/op not negative.
func parseFrontEnd(out []byte) (feSample, error) {
	return parseFrontEndOutput(out, true)
}

// parseFrontEndBaseline parses front-end benchmark output from an older
// checkout, allowing sub-benchmarks from feBenches to be absent while still
// validating every reported line and requiring at least one result.
func parseFrontEndBaseline(out []byte) (feSample, error) {
	return parseFrontEndOutput(out, false)
}

func parseFrontEndOutput(out []byte, requireAll bool) (feSample, error) {
	got := feSample{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "BenchmarkFrontEnd/") {
			continue
		}
		name := strings.TrimPrefix(fields[0], "BenchmarkFrontEnd/")
		if i := strings.LastIndexByte(name, '-'); i >= 0 {
			if _, err := strconv.Atoi(name[i+1:]); err == nil {
				name = name[:i]
			}
		}
		if _, dup := got[name]; dup {
			return nil, fmt.Errorf("front end: %s reported twice", name)
		}
		if n, err := strconv.ParseInt(fields[1], 10, 64); err != nil || n < 1 {
			return nil, fmt.Errorf("front end: %s: bad number of iterations %q", name, fields[1])
		}
		if len(fields)%2 != 0 {
			return nil, fmt.Errorf("front end: %s: a value without a unit in %q", name, line)
		}
		v := feValue{ns: -1, bytes: -1}
		for i := 2; i+1 < len(fields); i += 2 {
			x, err := strconv.ParseFloat(fields[i], 64)
			if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || x >= math.MaxInt64 {
				return nil, fmt.Errorf("front end: %s: bad value %q", name, fields[i])
			}
			switch fields[i+1] {
			case "ns/op":
				if v.ns >= 0 {
					return nil, fmt.Errorf("front end: %s: duplicate ns/op in %q", name, line)
				}
				v.ns = x
			case "B/op":
				if v.bytes >= 0 {
					return nil, fmt.Errorf("front end: %s: duplicate B/op in %q", name, line)
				}
				v.bytes = x
			}
		}
		if v.ns <= 0 || v.bytes < 0 {
			return nil, fmt.Errorf("front end: %s: missing ns/op or B/op in %q", name, line)
		}
		got[name] = v
	}
	if requireAll {
		for _, b := range feBenches {
			if _, ok := got[b.name]; !ok {
				return nil, fmt.Errorf("front end: no result for BenchmarkFrontEnd/%s", b.name)
			}
		}
	} else if len(got) == 0 {
		return nil, errors.New("front end: no BenchmarkFrontEnd results")
	}
	return got, nil
}

// summarizeFrontEnd returns, for each sub-benchmark, the time and the bytes
// metric in that order. A sub-benchmark missing from any sample has
// present == false.
func summarizeFrontEnd(samples []feSample) []feMetric {
	out := make([]feMetric, 0, 2*len(feBenches))
	for _, b := range feBenches {
		allPresent := len(samples) > 0
		for _, s := range samples {
			if _, ok := s[b.name]; !ok {
				allPresent = false
				break
			}
		}
		if !allPresent {
			out = append(out,
				feMetric{bench: b},
				feMetric{bench: b, bytes: true})
			continue
		}
		ns := make([]float64, len(samples))
		by := make([]float64, len(samples))
		for i, s := range samples {
			ns[i], by[i] = s[b.name].ns, s[b.name].bytes
		}
		out = append(out,
			feMetric{bench: b, present: true, s: summarizeFloats(ns), obs: ns},
			feMetric{bench: b, bytes: true, present: true, s: summarizeFloats(by), obs: by})
	}
	return out
}

func (m feMetric) label() string {
	if m.bytes {
		return "1: Front-end bytes (" + m.bench.name + ")"
	}
	return "1: Front-end time (" + m.bench.name + ")"
}

// measureFrontEnd measures both checkouts as measureAlternating does and
// returns the summaries, or hasBase false if the baseline failed or is nil.
// Every sub-benchmark in feBenches must be present in the current samples.
func measureFrontEnd(runs int, startBaseFirst bool, runBase, runCur func(int) (feSample, error)) (base, cur []feMetric, hasBase bool, err error) {
	bs, cs, hasBase, err := alternate(runs, startBaseFirst, runBase, runCur)
	if err != nil {
		return nil, nil, false, err
	}
	cur = summarizeFrontEnd(cs)
	for _, m := range cur {
		if !m.present {
			return nil, nil, false, fmt.Errorf("front end: no result for BenchmarkFrontEnd/%s", m.bench.name)
		}
	}
	if !hasBase {
		return nil, cur, false, nil
	}
	return summarizeFrontEnd(bs), cur, true, nil
}

// compareFrontEnd applies the rule of compareItem to the median time of
// every sub-benchmark whose workload is the same in both checkouts
// (sameWorkload): when one slowdown counts, everything is measured once more
// in full, and each time whose slowdown counted is judged on both
// measurements. Allocated bytes are only recorded: a rise in them alone is
// never a slowdown. A sub-benchmark missing from the baseline has no
// baseline; one whose workload changed has no baseline (workload changed).
func compareFrontEnd(runs int, startBaseFirst bool, runBase, runCur func(int) (feSample, error), sameWorkload func(string) bool) (cur []feMetric, rows []compareRow, reg bool, err error) {
	b1, c1, hasBase, err := measureFrontEnd(runs, startBaseFirst, runBase, runCur)
	if err != nil {
		return nil, nil, false, err
	}
	noBase := func(c feMetric, result string) compareRow {
		return compareRow{item: c.label(), bytes: c.bytes, cur: c.s, result: result}
	}
	if !hasBase {
		for _, c := range c1 {
			rows = append(rows, noBase(c, "no baseline"))
		}
		return c1, rows, false, nil
	}
	counts := func(i int, b, c []feMetric) bool {
		return !c[i].bytes && b[i].present && sameWorkload(c[i].bench.name) && slowdownCounts(b[i].s, c[i].s)
	}
	anyCounts := false
	for i := range c1 {
		anyCounts = anyCounts || counts(i, b1, c1)
	}
	var b2, c2 []feMetric
	remeasureFailed := false
	if anyCounts {
		var hasBase2 bool
		b2, c2, hasBase2, err = measureFrontEnd(runs, !startBaseFirst, runBase, runCur)
		if err != nil {
			return nil, nil, false, err
		}
		if !hasBase2 {
			remeasureFailed = true
		}
	}
	for i, c := range c1 {
		if !b1[i].present {
			rows = append(rows, noBase(c, "no baseline"))
			continue
		}
		if !sameWorkload(c.bench.name) {
			rows = append(rows, noBase(c, "no baseline (workload changed)"))
			continue
		}
		row := compareRow{item: c.label(), bytes: c.bytes, hasBase: true, base: b1[i].s, cur: c.s, result: "ok"}
		switch {
		case c.bytes:
			row.result = "recorded"
		case counts(i, b1, c1):
			if b2 == nil || !b2[i].present {
				remeasureFailed = true
				row.result = "slowdown (re-measurement failed)"
			} else {
				row.base, row.cur = b2[i].s, c2[i].s
				switch {
				case isRegression(b1[i].s, c.s, b2[i].s, c2[i].s):
					row.result, reg = "regression", true
				case slowdownCounts(b2[i].s, c2[i].s):
					row.result = "slowdown"
				default:
					row.result = "slowdown (not reproduced)"
				}
			}
		}
		rows = append(rows, row)
	}
	if remeasureFailed {
		return c1, rows, reg, fmt.Errorf("%w: 1: Front end", errBaselineRemeasure)
	}
	return c1, rows, reg, nil
}

// frontEndLinearity returns the largest growth of time and of allocated
// bytes divided by the size ratio r, over every pair of sub-benchmarks of one
// family (docs/design/compile-time.md: at most 1.2). A smaller sub-benchmark
// with a zero median meets the target if the larger one's median is zero too;
// if the larger one's is positive, its growth has no finite ratio and is a
// measurement failure.
func frontEndLinearity(ms []feMetric) (timeLin, bytesLin float64, err error) {
	for i := range ms {
		for j := range ms {
			a, b := ms[i], ms[j]
			if a.bytes != b.bytes || a.bench.family != b.bench.family || a.bench.lines >= b.bench.lines {
				continue
			}
			if a.s.med <= 0 {
				if b.s.med > 0 {
					return 0, 0, fmt.Errorf("%s: growth from zero to %g", b.label(), b.s.med)
				}
				continue
			}
			r := float64(b.bench.lines) / float64(a.bench.lines)
			lin := b.s.med / a.s.med / r
			if a.bytes {
				bytesLin = max(bytesLin, lin)
			} else {
				timeLin = max(timeLin, lin)
			}
		}
	}
	return timeLin, bytesLin, nil
}

// throughput returns the median and interquartile range of the lines per
// second of a time metric's observations.
func throughput(m feMetric) (med, iqr float64, err error) {
	if m.bytes || len(m.obs) == 0 {
		return 0, 0, errors.New("no times")
	}
	lps := make([]float64, len(m.obs))
	for i, d := range m.obs {
		if d <= 0 {
			return 0, 0, errors.New("not a positive time")
		}
		lps[i] = float64(m.bench.lines) * float64(time.Second) / d
	}
	sort.Float64s(lps)
	pct := func(p float64) float64 {
		pos := p * float64(len(lps)-1)
		lo := int(pos)
		if lo+1 >= len(lps) {
			return lps[lo]
		}
		return lps[lo] + (pos-float64(lo))*(lps[lo+1]-lps[lo])
	}
	return pct(0.5), pct(0.75) - pct(0.25), nil
}

// judgeThroughput compares the median throughput of m against
// targetLinesPerSec * (ref / cal) in exact rational arithmetic so
// floating-point rounding never flips a boundary result. Pass cal == ref
// (such as 1, 1) when targets are not scaled.
func judgeThroughput(m feMetric, targetLinesPerSec int64, cal, ref time.Duration) (status string, missed bool) {
	ds := append([]float64(nil), m.obs...)
	sort.Float64s(ds)
	n := len(ds)
	lo, hi := (n-1)/2, n/2
	linesNS := new(big.Rat).Mul(big.NewRat(int64(m.bench.lines), 1), big.NewRat(int64(time.Second), 1))
	med := new(big.Rat).Quo(linesNS, new(big.Rat).SetFloat64(ds[lo]))
	if hi != lo {
		med.Add(med, new(big.Rat).Quo(linesNS, new(big.Rat).SetFloat64(ds[hi])))
		med.Quo(med, big.NewRat(2, 1))
	}
	target := new(big.Rat).Mul(big.NewRat(targetLinesPerSec, 1), big.NewRat(int64(ref), int64(cal)))
	if med.Cmp(target) < 0 {
		return "miss", true
	}
	return "pass", false
}

// frontEndResults reports item 1 against its absolute targets: the
// throughput of every sub-benchmark against targetLinesPerSec * (ref / cal),
// and the linearity of time and of allocated bytes against 1.2. The allocated
// bytes of every sub-benchmark are recorded without a target. A miss is an
// ordinary target miss; only a reproduced slowdown (compareFrontEnd) is a
// regression.
func frontEndResults(cur []feMetric, targetLinesPerSec int64, cal, ref time.Duration) (rows []row, items []jsonItem, missed bool, err error) {
	displayTarget := float64(targetLinesPerSec)
	if cal != ref {
		displayTarget = float64(targetLinesPerSec) / (float64(cal) / float64(ref))
	}
	for _, m := range cur {
		if m.bytes {
			rows = append(rows, row{m.label(), fmtBytes(m.s.med), fmtBytes(m.s.iqr), "none", "recorded"})
			items = append(items, jsonItem{Name: m.label(), Unit: "B", Median: m.s.med, IQR: m.s.iqr, Status: "recorded"})
			continue
		}
		lps, iqr, err := throughput(m)
		if err != nil {
			return nil, nil, false, fmt.Errorf("%s: %w", m.bench.name, err)
		}
		status, tpMissed := judgeThroughput(m, targetLinesPerSec, cal, ref)
		if tpMissed {
			missed = true
		}
		name := "1: Front end (" + m.bench.name + ")"
		rows = append(rows, row{name, fmt.Sprintf("%.0f lines/s", lps), fmt.Sprintf("%.0f lines/s", iqr), fmt.Sprintf("%.0f lines/s", displayTarget), status})
		items = append(items, jsonItem{Name: name, Unit: "lines/s", Median: lps, IQR: iqr, Target: displayTarget, Status: status})
	}
	timeLin, bytesLin, err := frontEndLinearity(cur)
	if err != nil {
		return nil, nil, false, err
	}
	for _, l := range []struct {
		name string
		lin  float64
	}{
		{"1: Front-end time linearity (max growth/r)", timeLin},
		{"1: Front-end bytes linearity (max growth/r)", bytesLin},
	} {
		status := "pass"
		if l.lin > target4Linear {
			status, missed = "miss", true
		}
		rows = append(rows, row{l.name, fmt.Sprintf("%.3fx", l.lin), "0.000x", fmt.Sprintf("%.2fx", target4Linear), status})
		items = append(items, jsonItem{Name: l.name, Unit: "ratio", Median: l.lin, Target: target4Linear, Status: status})
	}
	return rows, items, missed, nil
}

// feIDProgram returns a Go program that prints a hash of each program
// generated by g in the checkout it runs in.
func feIDProgram(g feGenerator) string {
	nums := make([]string, len(g.sizes))
	for i, n := range g.sizes {
		nums[i] = strconv.Itoa(n)
	}
	return fmt.Sprintf(`package main

import (
	"crypto/sha256"
	"fmt"

	"github.com/tkakkie/chidoli/bench/gen"
)

func main() {
	for _, n := range []int{%s} {
		fmt.Printf("%s/%%d %%x\n", n, sha256.Sum256(gen.%s(n)))
	}
}
`, strings.Join(nums, ", "), g.name, g.name)
}

func frontEndGeneratorIdentities(goCmd, dir, abs, tmpDir string, g feGenerator) (map[string]string, error) {
	src := filepath.Join(tmpDir, "feid-"+g.name+".go")
	if err := os.WriteFile(src, []byte(feIDProgram(g)), 0o644); err != nil {
		return nil, err
	}
	virtual := filepath.Join(abs, "bench", "chidolifeid", "main.go")
	overlay := filepath.Join(tmpDir, "feid-"+g.name+"-overlay.json")
	ov := fmt.Sprintf(`{"Replace":{%s:%s}}`, strconv.Quote(virtual), strconv.Quote(src))
	if err := os.WriteFile(overlay, []byte(ov), 0o644); err != nil {
		return nil, err
	}
	cmd := exec.Command(goCmd, "run", "-overlay", overlay, "./bench/chidolifeid")
	cmd.Dir = abs
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("workload identities for %s in %s: %v\n%s", g.name, dir, err, stderr.String())
	}
	ids := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		name, hash, ok := strings.Cut(line, " ")
		if !ok || hash == "" {
			return nil, fmt.Errorf("workload identities for %s in %s: bad line %q", g.name, dir, line)
		}
		ids[name] = hash
	}
	return ids, nil
}

// collectFrontEndIdentities runs feIDProgram for each generator on its own in
// the checkout at dir, through an overlay so nothing is written into dir, and
// returns the hashes collected together with any per-generator errors.
func collectFrontEndIdentities(goCmd, dir, tmpDir string) (map[string]string, []error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, []error{err}
	}
	ids := map[string]string{}
	var errs []error
	for _, g := range feGenerators {
		gIDs, gerr := frontEndGeneratorIdentities(goCmd, dir, abs, tmpDir, g)
		if gerr != nil {
			errs = append(errs, gerr)
			continue
		}
		for k, v := range gIDs {
			ids[k] = v
		}
	}
	return ids, errs
}

// frontEndIdentities runs feIDProgram for every generator in the checkout at
// dir and returns the hash of each sub-benchmark's program. A failure for any
// generator is an error.
func frontEndIdentities(goCmd, dir, tmpDir string) (map[string]string, error) {
	ids, errs := collectFrontEndIdentities(goCmd, dir, tmpDir)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return ids, nil
}

// compareWorkloads returns whether a sub-benchmark reads the same program in
// the checkouts baseDir and curDir. A generator that the baseline lacks is
// named on stderr and leaves only its own sub-benchmarks without a baseline;
// one that fails in curDir is an error.
func compareWorkloads(goCmd, baseDir, curDir, tmpDir string, stderr io.Writer) (func(string) bool, error) {
	cur, err := frontEndIdentities(goCmd, curDir, tmpDir)
	if err != nil {
		return nil, err
	}
	base, errs := collectFrontEndIdentities(goCmd, baseDir, tmpDir)
	for _, err := range errs {
		fmt.Fprintf(stderr, "compiletime: no baseline for part of 1: Front end: %v\n", err)
	}
	return sameWorkloads(base, cur), nil
}

// sameWorkloads returns whether a sub-benchmark reads the same program in
// both checkouts. Without both identities nothing is the same.
func sameWorkloads(base, cur map[string]string) func(string) bool {
	return func(name string) bool {
		b, ok := base[name]
		return ok && b == cur[name]
	}
}
