package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
	} {
		if _, err := parseFrontEnd([]byte(tc.out)); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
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
	cur, base := t.TempDir(), t.TempDir()
	_, rows, _, err := compareFrontEnd(1, true, makeFrontEndRunner(goCmd, base), makeFrontEndRunner(goCmd, cur))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2*len(feBenches) {
		t.Fatalf("got %d rows, want %d", len(rows), 2*len(feBenches))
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
		_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), feConst(1000, 50, &cc))
		if err != nil || reg {
			t.Fatalf("reg=%v err=%v", reg, err)
		}
		if bc != 4 || cc != 4 {
			t.Fatalf("calls base=%d cur=%d, want 4 each (1 warm-up + 3)", bc, cc)
		}
		for _, r := range rows {
			if r.result != "ok" || !r.hasBase {
				t.Fatalf("row %+v, want ok", r)
			}
		}
	})

	t.Run("slower time is a regression, bytes stay ok", func(t *testing.T) {
		var bc, cc int
		_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), feConst(1200, 50, &cc))
		if err != nil || !reg {
			t.Fatalf("reg=%v err=%v, want a regression", reg, err)
		}
		if bc != 8 || cc != 8 {
			t.Fatalf("calls base=%d cur=%d, want 8 each (measured twice)", bc, cc)
		}
		for _, r := range rows {
			want := "regression"
			if r.bytes {
				want = "ok"
			}
			if r.result != want {
				t.Fatalf("%s: %s, want %s", r.item, r.result, want)
			}
		}
	})

	t.Run("more bytes is a regression", func(t *testing.T) {
		var bc, cc int
		_, rows, reg, err := compareFrontEnd(3, false, feConst(1000, 50, &bc), feConst(1000, 60, &cc))
		if err != nil || !reg {
			t.Fatalf("reg=%v err=%v, want a regression", reg, err)
		}
		for _, r := range rows {
			if r.bytes != (r.result == "regression") {
				t.Fatalf("%s: %s", r.item, r.result)
			}
		}
	})

	t.Run("6 percent slower is a slowdown, not a regression", func(t *testing.T) {
		var bc, cc int
		_, rows, reg, err := compareFrontEnd(3, true, feConst(1000, 50, &bc), feConst(1060, 50, &cc))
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
		}, feConst(1000, 50, &cc))
		if err != nil || reg || cc != 3 {
			t.Fatalf("reg=%v err=%v calls=%d", reg, err, cc)
		}
		if len(cur) != 2*len(feBenches) || rows[0].result != "no baseline" {
			t.Fatalf("cur=%d rows[0]=%+v", len(cur), rows[0])
		}
	})
}

func TestFrontEndLinearityAndThroughput(t *testing.T) {
	var calls int
	_, cur, _, err := measureFrontEnd(1, true, nil, feConst(1000, 50, &calls))
	if err != nil {
		t.Fatal(err)
	}
	timeLin, bytesLin := frontEndLinearity(cur)
	if timeLin != 1 || bytesLin != 1 {
		t.Fatalf("linearity = %v, %v; want 1, 1", timeLin, bytesLin)
	}
	for _, m := range cur {
		if m.bytes {
			continue
		}
		if lps, err := linesPerSec(m); err != nil || lps != 1e6 {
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
	timeLin, bytesLin = frontEndLinearity(cur)
	if timeLin != 2 || bytesLin != 3 {
		t.Fatalf("linearity = %v, %v; want 2, 3", timeLin, bytesLin)
	}
}
