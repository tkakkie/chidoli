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

	checkTimed := func(name string, target time.Duration, measure func() (time.Duration, error)) {
		t.Helper()
		limit := 4 * target
		d1, err := measure()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d1 <= limit {
			t.Logf("%s: %s (limit %s)", name, fmtDur(d1), fmtDur(limit))
			return
		}
		d2, err := measure()
		if err != nil {
			t.Fatalf("%s (retry): %v", name, err)
		}
		if d2 > limit {
			t.Errorf("%s: %s then %s on retry, both exceed 4x target (%s)", name, fmtDur(d1), fmtDur(d2), fmtDur(limit))
			return
		}
		t.Logf("%s: %s on retry (first %s, limit %s)", name, fmtDur(d2), fmtDur(d1), fmtDur(limit))
	}

	p1k := gen.Program(1000)
	p10k := gen.Program(10000)
	late10k := gen.LateError(10000)

	// 2a: start-up on lexical error.
	checkTimed("2a start-up", target2a, func() (time.Duration, error) {
		med, _, err := measureBuildFile(bin, tmpDir, "lex.chi", []byte(lexicalErrorSrc), 1, 1, "error[E1006] lex.chi:1:1:")
		return med, err
	})

	// 2b: 10,000-line late error.
	checkTimed("2b late-error 10k", target2b, func() (time.Duration, error) {
		med, _, err := measureBuildFile(bin, tmpDir, "late10k.chi", late10k, 1, 1, "error[E4001] late10k.chi:")
		return med, err
	})

	// 3: full builds of 1,000 and 10,000 lines.
	checkTimed("3 build 1k", target3_1k, func() (time.Duration, error) {
		med, _, err := measureBuildFile(bin, tmpDir, "p1k.chi", p1k, 1, 0, "")
		return med, err
	})
	checkTimed("3 build 10k", target3_10k, func() (time.Duration, error) {
		med, _, err := measureBuildFile(bin, tmpDir, "p10k.chi", p10k, 1, 0, "")
		return med, err
	})

	// 4: C expansion ratio on 1,000 and 10,000 lines.
	baseC, err := emitCSize(bin, tmpDir, "empty.chi", []byte(emptyMainSrc), nil)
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
		cBytes, err := emitCSize(bin, tmpDir, tc.file, tc.src, nil)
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
	checkTimed("5 warm go build", target5Warm, func() (time.Duration, error) {
		med, _, err := goCopy.measureWarm(tmpDir, 1)
		return med, err
	})
}
