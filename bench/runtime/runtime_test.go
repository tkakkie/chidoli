package main

import (
	"os/exec"
	"path/filepath"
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
		t.Logf("%s: checksum=%s", w.name, res.checksum)
	}
}
