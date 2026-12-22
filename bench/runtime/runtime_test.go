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
