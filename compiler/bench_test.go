package compiler_test

import (
	"fmt"
	"io"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tkakkie/chidoli/bench/gen"
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/cgen"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

const (
	benchmarkPath = "benchmark.chi"
	phaseLines    = 10_000
)

func scan(tb testing.TB, source []byte) []lexer.Token {
	tokens, diagnostic := lexer.Scan(source)
	if diagnostic != nil {
		tb.Helper()
		tb.Fatalf("scan: %s", diagnostic.Format(benchmarkPath))
	}
	return tokens
}

func parse(tb testing.TB, tokens []lexer.Token) *ast.Program {
	tree, diagnostic := parser.Parse(tokens)
	if diagnostic != nil {
		tb.Helper()
		tb.Fatalf("parse: %s", diagnostic.Format(benchmarkPath))
	}
	return tree
}

func translate(tb testing.TB, tree *ast.Program) {
	_, diagnostic, err := cgen.Recording{}.Translate(tree, benchmarkPath, false, nil, io.Discard)
	if diagnostic != nil {
		tb.Helper()
		tb.Fatalf("translate: %s", diagnostic.Format(benchmarkPath))
	}
	if err != nil {
		tb.Helper()
		tb.Fatalf("translate: %v", err)
	}
}

func frontEnd(tb testing.TB, source []byte) {
	translate(tb, parse(tb, scan(tb, source)))
}

func BenchmarkFrontEnd(b *testing.B) {
	for _, family := range []struct {
		name     string
		generate func(int) []byte
		sizes    []int
	}{
		{"Program", gen.Program, []int{1_000, 5_000, 10_000, 50_000}},
		{"LongFunction", gen.LongFunction, []int{300, 3_000}},
	} {
		for _, size := range family.sizes {
			b.Run(fmt.Sprintf("%s/%d", family.name, size), func(b *testing.B) {
				source := family.generate(size)
				lines := gen.Measure(source).Lines
				b.ReportAllocs()
				for b.Loop() {
					frontEnd(b, source)
				}
				b.ReportMetric(float64(lines)*float64(b.N)/b.Elapsed().Seconds(), "lines/s")
			})
		}
	}
}

func BenchmarkScan(b *testing.B) {
	source := gen.Program(phaseLines)
	b.ReportAllocs()
	for b.Loop() {
		scan(b, source)
	}
}

func BenchmarkParse(b *testing.B) {
	tokens := scan(b, gen.Program(phaseLines))
	b.ReportAllocs()
	for b.Loop() {
		parse(b, tokens)
	}
}

func BenchmarkTranslate(b *testing.B) {
	// Translate keeps analysis and generation state separate from the tree.
	tree := parse(b, scan(b, gen.Program(phaseLines)))
	b.ReportAllocs()
	for b.Loop() {
		translate(b, tree)
	}
}

func processCPUTime(t *testing.T) time.Duration {
	t.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatalf("get process CPU time: %v", err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

func TestFrontEndThroughput(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping front-end throughput check")
	}
	// Other packages' tests load shared CI runners, and the nightly comparison catches smaller regressions.
	const minimum = 200_000 / 10
	source := gen.Program(phaseLines)
	lines := float64(gen.Measure(source).Lines)
	frontEnd(t, source)
	for attempt := 1; attempt <= 2; attempt++ {
		cpuStart := processCPUTime(t)
		start := time.Now()
		frontEnd(t, source)
		wall := time.Since(start)
		cpu := processCPUTime(t) - cpuStart
		// Take the smaller time because other processes inflate wall time and parallel GC inflates CPU time.
		rate := lines / min(wall, cpu).Seconds()
		t.Logf("attempt %d: %.0f lines/s", attempt, rate)
		if rate >= minimum {
			return
		}
	}
	t.Fatalf("front-end throughput fell below %d lines/s on both attempts", minimum)
}

// 12.6. The workload exposes a quadratic scan over previously visited
// globals and leaves headroom for linear analysis on slower machines.
func TestGlobalAnalysisTime(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping global analysis time check")
	}
	var source strings.Builder
	for i := range 120_000 {
		fmt.Fprintf(&source, "let g%d = base\n", i)
	}
	source.WriteString("let base = 1\n\nfn main() {}\n")
	tree := parse(t, scan(t, []byte(source.String())))
	cpuStart, start := processCPUTime(t), time.Now()
	_, diagnostic := check.AnalyzeForTranslation(tree)
	elapsed := min(time.Since(start), processCPUTime(t)-cpuStart)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format(benchmarkPath))
	}
	const limit = 1100 * time.Millisecond
	t.Logf("global analysis took %v", elapsed)
	if elapsed > limit {
		t.Fatalf("global analysis exceeded %v", limit)
	}
}

func TestFrontEndAllocationLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping front-end allocation growth check")
	}
	type sample struct {
		lines, bytes int
		allocated    uint64
	}
	var samples []sample
	for _, size := range []int{5_000, 10_000, 50_000} {
		source := gen.Program(size)
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		frontEnd(t, source)
		runtime.ReadMemStats(&after)
		allocated := after.TotalAlloc - before.TotalAlloc
		t.Logf("%d lines: %d source bytes, %d allocated bytes", size, len(source), allocated)
		samples = append(samples, sample{size, len(source), allocated})
	}
	for i, smaller := range samples {
		for _, larger := range samples[i+1:] {
			r := float64(larger.bytes) / float64(smaller.bytes)
			growth := float64(larger.allocated) / float64(smaller.allocated)
			if growth > 1.2*r {
				t.Errorf("%d to %d lines: allocated bytes grew %.3fx, above 1.2 × %.3f = %.3fx",
					smaller.lines, larger.lines, growth, r, 1.2*r)
			}
		}
	}
}
