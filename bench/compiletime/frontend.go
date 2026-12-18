package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Item 1 of D26: the front end's time and allocated bytes, measured by the
// compiler's own in-process Go benchmark, run as a black box with go test.

const target1LinesPerSec = 200000.0

// feBench is one sub-benchmark of BenchmarkFrontEnd. Sub-benchmarks of one
// family differ only in size, given in lines.
type feBench struct {
	name, family string
	lines        int
}

var feBenches = []feBench{
	{"Program/1000", "Program", 1000},
	{"Program/5000", "Program", 5000},
	{"Program/10000", "Program", 10000},
	{"Program/50000", "Program", 50000},
	{"LongFunction/300", "LongFunction", 300},
	{"LongFunction/3000", "LongFunction", 3000},
}

// feSample is one result of each sub-benchmark: nanoseconds and allocated
// bytes per operation.
type feSample map[string]feValue

type feValue struct{ ns, bytes float64 }

// feMetric is the summary of one metric of one sub-benchmark. Bytes are kept
// in stats as plain numbers so that the rules of compare.go apply unchanged.
type feMetric struct {
	bench feBench
	bytes bool
	s     stats
}

// frontEndArgs are the arguments of one run of the front-end benchmark: one
// count, so that the two checkouts alternate run by run.
func frontEndArgs() []string {
	return []string{"test", "-run", "^$", "-bench", "FrontEnd", "-benchmem", "-count", "1", "./compiler"}
}

// makeFrontEndRunner returns a function that runs the front-end benchmark of
// the checkout at dir with goCmd and parses its output.
func makeFrontEndRunner(goCmd, dir string) func(int) (feSample, error) {
	return func(_ int) (feSample, error) {
		cmd := exec.Command(goCmd, frontEndArgs()...)
		cmd.Dir = dir
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("go %s in %s: %v\n%s%s", strings.Join(frontEndArgs(), " "), dir, err, stdout.String(), stderr.String())
		}
		return parseFrontEnd(stdout.Bytes())
	}
}

// parseFrontEnd reads lines such as
//
//	BenchmarkFrontEnd/Program/10000-10  5  31684483 ns/op  315612 lines/s  29795041 B/op  550369 allocs/op
//
// and returns ns/op and B/op of every sub-benchmark in feBenches.
func parseFrontEnd(out []byte) (feSample, error) {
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
		v := feValue{ns: -1, bytes: -1}
		for i := 2; i+1 < len(fields); i += 2 {
			x, err := strconv.ParseFloat(fields[i], 64)
			if err != nil {
				return nil, fmt.Errorf("front end: %s: bad value %q", name, fields[i])
			}
			switch fields[i+1] {
			case "ns/op":
				v.ns = x
			case "B/op":
				v.bytes = x
			}
		}
		if v.ns <= 0 || v.bytes < 0 {
			return nil, fmt.Errorf("front end: %s: missing ns/op or B/op in %q", name, line)
		}
		got[name] = v
	}
	for _, b := range feBenches {
		if _, ok := got[b.name]; !ok {
			return nil, fmt.Errorf("front end: no result for BenchmarkFrontEnd/%s", b.name)
		}
	}
	return got, nil
}

// summarizeFrontEnd returns, for each sub-benchmark, the time and the bytes
// metric in that order.
func summarizeFrontEnd(samples []feSample) []feMetric {
	out := make([]feMetric, 0, 2*len(feBenches))
	for _, b := range feBenches {
		ns := make([]time.Duration, len(samples))
		by := make([]time.Duration, len(samples))
		for i, s := range samples {
			ns[i] = time.Duration(s[b.name].ns)
			by[i] = time.Duration(s[b.name].bytes)
		}
		out = append(out, feMetric{bench: b, s: summarizeDurations(ns)}, feMetric{bench: b, bytes: true, s: summarizeDurations(by)})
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
func measureFrontEnd(runs int, startBaseFirst bool, runBase, runCur func(int) (feSample, error)) (base, cur []feMetric, hasBase bool, err error) {
	bs, cs, hasBase, err := alternate(runs, startBaseFirst, runBase, runCur)
	if err != nil {
		return nil, nil, false, err
	}
	cur = summarizeFrontEnd(cs)
	if !hasBase {
		return nil, cur, false, nil
	}
	return summarizeFrontEnd(bs), cur, true, nil
}

// compareFrontEnd applies the rule of compareItem to the median of every
// metric: when one slowdown counts, everything is measured once more in full,
// and each metric whose slowdown counted is judged on both measurements.
func compareFrontEnd(runs int, startBaseFirst bool, runBase, runCur func(int) (feSample, error)) (cur []feMetric, rows []compareRow, reg bool, err error) {
	b1, c1, hasBase, err := measureFrontEnd(runs, startBaseFirst, runBase, runCur)
	if err != nil {
		return nil, nil, false, err
	}
	if !hasBase {
		for _, c := range c1 {
			rows = append(rows, compareRow{item: c.label(), bytes: c.bytes, cur: c.s, result: "no baseline"})
		}
		return c1, rows, false, nil
	}
	anyCounts := false
	for i := range c1 {
		if slowdownCounts(b1[i].s, c1[i].s) {
			anyCounts = true
		}
	}
	var b2, c2 []feMetric
	if anyCounts {
		var hasBase2 bool
		b2, c2, hasBase2, err = measureFrontEnd(runs, !startBaseFirst, runBase, runCur)
		if err != nil {
			return nil, nil, false, err
		}
		if !hasBase2 {
			for _, c := range c1 {
				rows = append(rows, compareRow{item: c.label(), bytes: c.bytes, cur: c.s, result: "no baseline"})
			}
			return c1, rows, false, nil
		}
	}
	for i, c := range c1 {
		row := compareRow{item: c.label(), bytes: c.bytes, hasBase: true, base: b1[i].s, cur: c.s, result: "ok"}
		if slowdownCounts(b1[i].s, c.s) {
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
		rows = append(rows, row)
	}
	return c1, rows, reg, nil
}

// frontEndLinearity returns the largest growth of time and of allocated
// bytes divided by the size ratio r, over every pair of sub-benchmarks of one
// family (docs/design/compile-time.md: at most 1.2).
func frontEndLinearity(ms []feMetric) (timeLin, bytesLin float64) {
	for i := range ms {
		for j := range ms {
			a, b := ms[i], ms[j]
			if a.bytes != b.bytes || a.bench.family != b.bench.family || a.bench.lines >= b.bench.lines || a.s.med <= 0 {
				continue
			}
			r := float64(b.bench.lines) / float64(a.bench.lines)
			lin := float64(b.s.med) / float64(a.s.med) / r
			if a.bytes {
				bytesLin = max(bytesLin, lin)
			} else {
				timeLin = max(timeLin, lin)
			}
		}
	}
	return timeLin, bytesLin
}

// linesPerSec is the throughput of a time metric's median.
func linesPerSec(m feMetric) (float64, error) {
	if m.bytes || m.s.med <= 0 {
		return 0, errors.New("not a positive time")
	}
	return float64(m.bench.lines) * float64(time.Second) / float64(m.s.med), nil
}
