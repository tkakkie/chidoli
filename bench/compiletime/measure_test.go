package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTouchNextUniqueAcrossCalls(t *testing.T) {
	orig := []byte("package dummy\n")
	touchFile := filepath.Join(t.TempDir(), "dummy.go")
	if err := os.WriteFile(touchFile, orig, 0o644); err != nil {
		t.Fatal(err)
	}

	g := &goBuildCopy{
		touchFile: touchFile,
		origBytes: orig,
	}

	seen := map[string]int{}
	// Simulate two measureWarm calls with 1 warm-up + 1 timed run each.
	for call := 1; call <= 2; call++ {
		for step := 1; step <= 2; step++ {
			if err := g.touchNext(); err != nil {
				t.Fatalf("call %d step %d: touchNext: %v", call, step, err)
			}
			got, err := os.ReadFile(touchFile)
			if err != nil {
				t.Fatalf("call %d step %d: read touched file: %v", call, step, err)
			}
			if !bytes.HasPrefix(got, orig) {
				t.Fatalf("call %d step %d: touched file lost original prefix: %q", call, step, got)
			}
			key := string(got)
			if prev, dup := seen[key]; dup {
				t.Fatalf("call %d step %d: duplicate touched content (already seen at step #%d): %q", call, step, prev, key)
			}
			seen[key] = len(seen) + 1
		}
	}
}

func TestWorkloadsMeasureSamplesWithoutLinearity(t *testing.T) {
	ws := buildWorkloads()
	var appA, appB, late *workload
	for _, w := range ws {
		switch w.name {
		case "Appendix A":
			appA = w
		case "Appendix B":
			appB = w
		case "LateError 10,000":
			late = w
		}
	}
	for _, tc := range []struct {
		name string
		w    *workload
	}{
		{"Appendix A", appA},
		{"Appendix B", appB},
	} {
		if tc.w == nil {
			t.Fatalf("%s workload missing", tc.name)
		}
		if !tc.w.measureC {
			t.Fatalf("%s must be measured for item 4 (measureC=true)", tc.name)
		}
		if tc.w.group != "" {
			t.Fatalf("%s must not be in a linearity group, got %q", tc.name, tc.w.group)
		}
	}
	if late == nil || late.measureC {
		t.Fatal("LateError workload must not be measured for item 4")
	}

	// Set linear netC for grouped workloads and an unusually small netC for
	// Appendix A and Appendix B: if either accidentally enters a linearity group
	// (as the smaller workload), its small denominator raises maxCLinearity well
	// above 1.0.
	for _, w := range ws {
		w.netC = len(w.src) * 20
	}
	appA.netC = len(appA.src)
	appB.netC = len(appB.src)
	if got := maxCLinearity(ws); got < 0.99 || got > 1.01 {
		t.Fatalf("maxCLinearity = %.3f, want 1.000 (sample leaked into linearity)", got)
	}
}

func TestSetupGoBuildCopyCountsOnlyBuiltFiles(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// smallpkg has a tiny build file and a huge _test.go file.
	write("compiler/smallpkg/a.go", "package smallpkg\nconst X = 1\n")
	write("compiler/smallpkg/a_test.go", "package smallpkg\n// "+strings.Repeat("x", 10000)+"\n")
	// ignoredpkg has a huge file excluded by build tag.
	write("compiler/ignoredpkg/c.go", "//go:build ignore\n\npackage ignoredpkg\n// "+strings.Repeat("z", 10000)+"\n")
	// unusedpkg is larger than bigpkg, but nothing under ./compiler/cmd/chidoli imports it.
	write("compiler/unusedpkg/u.go", "package unusedpkg\nconst U = 1\n// "+strings.Repeat("u", 5000)+"\n")
	// bigpkg has the largest non-test, built Go file imported by ./compiler/cmd/chidoli.
	write("compiler/bigpkg/b.go", "package bigpkg\nconst Y = 2\n// "+strings.Repeat("y", 500)+"\n")
	write("compiler/cmd/chidoli/main.go", "package main\n\nimport (\n\t\"example.com/test/compiler/bigpkg\"\n\t\"example.com/test/compiler/smallpkg\"\n)\n\nfunc main() { _ = smallpkg.X + bigpkg.Y }\n")

	got, err := setupGoBuildCopy(repo, t.TempDir())
	if err != nil {
		t.Fatalf("setupGoBuildCopy: %v", err)
	}
	wantPkg := filepath.Join("compiler", "bigpkg")
	if got.pkgRel != wantPkg {
		t.Fatalf("setupGoBuildCopy chose %q, want %q (must choose only among deps of ./compiler/cmd/chidoli and ignore _test.go and excluded files)", got.pkgRel, wantPkg)
	}
}
