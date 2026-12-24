package main

import (
	"testing"
	"time"

	"github.com/tkakkie/chidoli/bench/benchutil"
	"github.com/tkakkie/chidoli/bench/gen"
)

func TestCompileTimeSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping compile-time smoke test in -short mode")
	}

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	bin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		t.Fatal(err)
	}

	checkTimed := func(name string, target time.Duration, measure func() (stats, error)) {
		t.Helper()
		limit := 4 * target
		s1, err := measure()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s1.med <= float64(limit) {
			t.Logf("%s: %s (limit %s)", name, fmtDurNS(s1.med), fmtDur(limit))
			return
		}
		s2, err := measure()
		if err != nil {
			t.Fatalf("%s (retry): %v", name, err)
		}
		if s2.med > float64(limit) {
			t.Errorf("%s: %s then %s on retry, both exceed 4x target (%s)", name, fmtDurNS(s1.med), fmtDurNS(s2.med), fmtDur(limit))
			return
		}
		t.Logf("%s: %s on retry (first %s, limit %s)", name, fmtDurNS(s2.med), fmtDurNS(s1.med), fmtDur(limit))
	}

	p1k := gen.Program(1000)
	p10k := gen.Program(10000)
	late10k := gen.LateError(10000)

	// 2a: start-up on lexical error.
	checkTimed("2a start-up", target2a, func() (stats, error) {
		return measureBuildFile(bin, tmpDir, "lex.chi", []byte(lexicalErrorSrc), 1, 1, "error[E1006] lex.chi:1:1:")
	})

	// 2b: 10,000-line late error.
	checkTimed("2b late-error 10k", target2b, func() (stats, error) {
		return measureBuildFile(bin, tmpDir, "late10k.chi", late10k, 1, 1, lateErrorPrefix("late10k.chi", late10k))
	})

	// 3: full builds of 1,000 and 10,000 lines.
	checkTimed("3 build 1k", target3_1k, func() (stats, error) {
		return measureBuildFile(bin, tmpDir, "p1k.chi", p1k, 1, 0, "")
	})
	checkTimed("3 build 10k", target3_10k, func() (stats, error) {
		return measureBuildFile(bin, tmpDir, "p10k.chi", p10k, 1, 0, "")
	})

	// 4: C expansion ratio on 1,000 and 10,000 lines.
	baseC, err := emitCSize(bin, tmpDir, []gen.File{{Name: "empty.chi", Src: []byte(emptyMainSrc)}}, nil, "")
	if err != nil {
		t.Fatalf("4 baseline: %v", err)
	}
	for _, tc := range []struct {
		name string
		file string
		src  []byte
	}{
		{"4 C ratio 1k", "c1k.chi", p1k},
		{"4 C ratio 10k", "c10k.chi", p10k},
	} {
		cBytes, err := emitCSize(bin, tmpDir, []gen.File{{Name: tc.file, Src: tc.src}}, nil, "")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ratio := float64(cBytes-baseC) / float64(len(tc.src))
		t.Logf("%s: %.2fx (limit %.0fx)", tc.name, ratio, target4Ratio)
		if ratio > target4Ratio {
			t.Errorf("%s: %.2fx exceeds target %.0fx", tc.name, ratio, target4Ratio)
		}
	}

	// 5: warm go build of the compiler.
	goCopy, err := setupGoBuildCopy(repoRoot, tmpDir)
	if err != nil {
		t.Fatalf("5 setup: %v", err)
	}
	checkTimed("5 warm go build", target5Warm, func() (stats, error) {
		return goCopy.measureWarm(tmpDir, 1)
	})
}
