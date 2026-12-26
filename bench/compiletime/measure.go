package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/tkakkie/chidoli/bench/gen"
)

const (
	target2a        = 20 * time.Millisecond
	target2b        = 100 * time.Millisecond
	target3Sample   = 300 * time.Millisecond
	target3_1k      = 500 * time.Millisecond
	target3_10k     = 5 * time.Second
	target4Ratio    = 25.0
	target4Linear   = 1.2
	target5Warm     = 1 * time.Second
	lexicalErrorSrc = "/* lexical error\n"
	emptyMainSrc    = "fn main() {}\n"
)

func runTimed(dir, bin string, args, extraEnv []string, wantExit int, wantErrPrefix string) (time.Duration, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Environ(), extraEnv...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)

	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return 0, fmt.Errorf("exec %s: %w", bin, err)
		}
		exitCode = exitErr.ExitCode()
	}
	if exitCode != wantExit {
		return 0, fmt.Errorf("%s %v exited %d, want %d\nstderr: %s", filepath.Base(bin), args, exitCode, wantExit, stderr.String())
	}
	if wantErrPrefix != "" && !strings.HasPrefix(stderr.String(), wantErrPrefix) {
		return 0, fmt.Errorf("%s %v stderr = %q, want prefix %q", filepath.Base(bin), args, stderr.String(), wantErrPrefix)
	}
	return elapsed, nil
}

func summarizeFloats(xs []float64) stats {
	cp := append([]float64(nil), xs...)
	sort.Float64s(cp)
	if len(cp) < 2 {
		return stats{med: percentileFloat(cp, 0.5)}
	}
	return stats{med: percentileFloat(cp, 0.5), iqr: percentileFloat(cp, 0.75) - percentileFloat(cp, 0.25)}
}

func summarizeDurations(xs []time.Duration) stats {
	fs := make([]float64, len(xs))
	for i, d := range xs {
		fs[i] = float64(d)
	}
	return summarizeFloats(fs)
}

func measureDurations(runs int, fn func(iter int) (time.Duration, error)) (stats, error) {
	if _, err := fn(-1); err != nil {
		return stats{}, fmt.Errorf("warm-up: %w", err)
	}
	xs := make([]time.Duration, runs)
	for i := range xs {
		d, err := fn(i)
		if err != nil {
			return stats{}, fmt.Errorf("run %d: %w", i+1, err)
		}
		xs[i] = d
	}
	return summarizeDurations(xs), nil
}

func percentileFloat(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := p * float64(len(sorted)-1)
	lo := int(pos)
	if lo+1 >= len(sorted) {
		return sorted[lo]
	}
	return sorted[lo] + (pos-float64(lo))*(sorted[lo+1]-sorted[lo])
}

// buildArgs returns the arguments of a timed or measured `chidoli build`.
// Every one has --no-cache (15.7): times are measured without stored
// results, on both sides of a comparison. link is the --link file or "".
func buildArgs(name, exe, link string, extra ...string) []string {
	args := []string{"build", name, "-o", exe, "--no-cache"}
	if link != "" {
		args = append(args, "--link", link)
	}
	return append(args, extra...)
}

// writeSources writes a workload's Chidoli source files and its --link C file,
// if any, into dir (creating dir if needed). It returns the entry module
// filename (files[0].Name) and the --link filename or "".
func writeSources(dir string, files []gen.File, link []byte, linkName string) (entry, linkFile string, err error) {
	if len(files) == 0 {
		return "", "", errors.New("writeSources: no source files")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.Name), f.Src, 0o644); err != nil {
			return "", "", err
		}
	}
	entry = files[0].Name
	if link == nil {
		return entry, "", nil
	}
	if linkName == "" {
		linkName = strings.TrimSuffix(entry, ".chi") + "_link.c"
	}
	return entry, linkName, os.WriteFile(filepath.Join(dir, linkName), link, 0o644)
}

func removeOutput(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove earlier output %s: %w", filepath.Base(path), err)
	}
	return nil
}

func checkOutputFile(path string, needExec bool) (int64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, fmt.Errorf("missing output %s: %w", filepath.Base(path), err)
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("output %s is not a regular file", filepath.Base(path))
	}
	if info.Size() <= 0 {
		return 0, fmt.Errorf("output %s is empty", filepath.Base(path))
	}
	if needExec {
		const accessXOK = 1
		if info.Mode()&0o111 == 0 || syscall.Access(path, accessXOK) != nil {
			return 0, fmt.Errorf("output %s is not executable", filepath.Base(path))
		}
	}
	return info.Size(), nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// writeNoCCStub writes a stand-in CC executable that records a marker file and
// exits non-zero, used on compile-error paths (2a, 2b) where D26 (2) forbids
// invoking the C compiler.
func writeNoCCStub(workDir, base string) (ccPath, markerPath string, err error) {
	absDir, err := filepath.Abs(workDir)
	if err != nil {
		return "", "", err
	}
	ccPath = filepath.Join(absDir, base+".no-cc")
	markerPath = filepath.Join(absDir, base+".no-cc.called")
	script := fmt.Sprintf("#!/bin/sh\n: > %s\nexit 1\n", shellQuote(markerPath))
	if err := os.WriteFile(ccPath, []byte(script), 0o755); err != nil {
		return "", "", err
	}
	return ccPath, markerPath, nil
}

func makeBuildRunner(bin, workDir string, files []gen.File, link []byte, linkFile string, wantExit int, wantErrPrefix string) (func(int) (time.Duration, error), error) {
	entry, linkName, err := writeSources(workDir, files, link, linkFile)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(entry, ".chi")
	exe := base + ".out"
	exePath := filepath.Join(workDir, exe)
	args := buildArgs(entry, exe, linkName)
	var extraEnv []string
	var ccMarker string
	if wantExit != 0 {
		ccPath, markerPath, err := writeNoCCStub(workDir, base)
		if err != nil {
			return nil, err
		}
		extraEnv = []string{"CC=" + ccPath}
		ccMarker = markerPath
	}
	return func(_ int) (time.Duration, error) {
		if err := removeOutput(exePath); err != nil {
			return 0, err
		}
		if ccMarker != "" {
			if err := removeOutput(ccMarker); err != nil {
				return 0, err
			}
		}
		d, err := runTimed(workDir, bin, args, extraEnv, wantExit, wantErrPrefix)
		if ccMarker != "" {
			if _, statErr := os.Stat(ccMarker); statErr == nil {
				return 0, errors.New("C compiler was called on compile-error path")
			} else if !errors.Is(statErr, os.ErrNotExist) {
				return 0, statErr
			}
		}
		if err != nil {
			return 0, err
		}
		if wantExit == 0 {
			if _, err := checkOutputFile(exePath, true); err != nil {
				return 0, err
			}
		} else if _, statErr := os.Lstat(exePath); statErr == nil {
			return 0, fmt.Errorf("unexpected output %s on compile-error path", exe)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return 0, statErr
		}
		return d, nil
	}, nil
}

func measureBuildFile(bin, tmpDir, name string, src []byte, runs, wantExit int, wantErrPrefix string) (stats, error) {
	fn, err := makeBuildRunner(bin, tmpDir, []gen.File{{Name: name, Src: src}}, nil, "", wantExit, wantErrPrefix)
	if err != nil {
		return stats{}, err
	}
	return measureDurations(runs, fn)
}

func emitCSize(bin, tmpDir string, files []gen.File, link []byte, linkFile string) (int, error) {
	entry, linkName, err := writeSources(tmpDir, files, link, linkFile)
	if err != nil {
		return 0, err
	}
	base := strings.TrimSuffix(entry, ".chi")
	exe := base + ".out"
	cFile := base + ".c"
	exePath := filepath.Join(tmpDir, exe)
	cPath := filepath.Join(tmpDir, cFile)
	if err := removeOutput(exePath); err != nil {
		return 0, err
	}
	if err := removeOutput(cPath); err != nil {
		return 0, err
	}
	if _, err := runTimed(tmpDir, bin, buildArgs(entry, exe, linkName, "--emit-c", cFile), nil, 0, ""); err != nil {
		return 0, err
	}
	if _, err := checkOutputFile(exePath, true); err != nil {
		return 0, err
	}
	sz, err := checkOutputFile(cPath, false)
	if err != nil {
		return 0, err
	}
	return int(sz), nil
}

type goBuildCopy struct {
	dir, touchFile, pkgRel string
	origBytes              []byte
	touchSeq               int
}

func setupGoBuildCopy(repoRoot, tmpDir string) (*goBuildCopy, error) {
	dstRoot := filepath.Join(tmpDir, "repo")
	if err := os.MkdirAll(dstRoot, 0o755); err != nil {
		return nil, err
	}
	for _, meta := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(repoRoot, meta))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && meta == "go.sum" {
				continue
			}
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dstRoot, meta), data, 0o644); err != nil {
			return nil, err
		}
	}

	err := filepath.WalkDir(filepath.Join(repoRoot, "compiler"), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		return nil, err
	}

	bestPkg, bestFile, err := largestCompilerDepPkg(dstRoot)
	if err != nil {
		return nil, err
	}
	orig, err := os.ReadFile(bestFile)
	if err != nil {
		return nil, err
	}
	return &goBuildCopy{dir: dstRoot, touchFile: bestFile, origBytes: orig, pkgRel: bestPkg}, nil
}

// largestCompilerDepPkg runs `go list -deps -json ./compiler/cmd/chidoli` in
// repoDir and returns the relative path and largest built Go file of the
// largest main-module dependency package under compiler/.
func largestCompilerDepPkg(repoDir string) (pkgRel, touchFile string, err error) {
	cmd := exec.Command("go", "list", "-deps", "-json", "./compiler/cmd/chidoli")
	cmd.Dir = repoDir
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", "", fmt.Errorf("go list -deps ./compiler/cmd/chidoli: %w\n%s", err, exitErr.Stderr)
		}
		return "", "", fmt.Errorf("go list -deps ./compiler/cmd/chidoli: %w", err)
	}
	base, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		base = repoDir
	}

	var bestPkg, bestFile string
	var bestBytes int64
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p struct {
			Dir      string
			GoFiles  []string
			CgoFiles []string
			Module   *struct {
				Main bool
			}
		}
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", "", fmt.Errorf("decode go list output: %w", err)
		}
		if p.Module == nil || !p.Module.Main || p.Dir == "" {
			continue
		}
		dir := p.Dir
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		rel, err := filepath.Rel(base, dir)
		if err != nil {
			return "", "", err
		}
		if rel != "compiler" && !strings.HasPrefix(rel, "compiler"+string(filepath.Separator)) {
			continue
		}
		var pkgBytes, fileBestBytes int64
		var fileBest string
		for _, name := range append(p.GoFiles, p.CgoFiles...) {
			full := filepath.Join(p.Dir, name)
			info, err := os.Stat(full)
			if err != nil {
				return "", "", err
			}
			pkgBytes += info.Size()
			if fileBest == "" || info.Size() > fileBestBytes || (info.Size() == fileBestBytes && name < filepath.Base(fileBest)) {
				fileBestBytes = info.Size()
				fileBest = full
			}
		}
		if fileBest != "" && (pkgBytes > bestBytes || (pkgBytes == bestBytes && rel < bestPkg)) {
			bestBytes, bestPkg, bestFile = pkgBytes, rel, fileBest
		}
	}
	if bestPkg == "" {
		return "", "", errors.New("no Go package found among dependencies of ./compiler/cmd/chidoli under compiler/")
	}
	return bestPkg, bestFile, nil
}

func (g *goBuildCopy) touchNext() error {
	g.touchSeq++
	touched := append(append([]byte(nil), g.origBytes...), fmt.Sprintf("\nconst chidoliBenchTouch = %d\n", g.touchSeq)...)
	return os.WriteFile(g.touchFile, touched, 0o644)
}

func (g *goBuildCopy) prepareWarm(tmpDir string) (func(int) (time.Duration, error), error) {
	gocache := filepath.Join(tmpDir, "gocache-warm")
	if err := os.MkdirAll(gocache, 0o755); err != nil {
		return nil, err
	}
	outBin := filepath.Join(tmpDir, "chidoli-warm")
	env := []string{"GOCACHE=" + gocache}
	if err := removeOutput(outBin); err != nil {
		return nil, err
	}
	if _, err := runTimed(g.dir, "go", []string{"build", "-o", outBin, "./compiler/cmd/chidoli"}, env, 0, ""); err != nil {
		return nil, fmt.Errorf("initial warm build: %w", err)
	}
	if _, err := checkOutputFile(outBin, true); err != nil {
		return nil, fmt.Errorf("initial warm build: %w", err)
	}
	return func(_ int) (time.Duration, error) {
		if err := g.touchNext(); err != nil {
			return 0, err
		}
		if err := removeOutput(outBin); err != nil {
			return 0, err
		}
		d, err := runTimed(g.dir, "go", []string{"build", "-o", outBin, "./compiler/cmd/chidoli"}, env, 0, "")
		if err != nil {
			return 0, err
		}
		if _, err := checkOutputFile(outBin, true); err != nil {
			return 0, err
		}
		return d, nil
	}, nil
}

func (g *goBuildCopy) measureWarm(tmpDir string, runs int) (stats, error) {
	fn, err := g.prepareWarm(tmpDir)
	if err != nil {
		return stats{}, err
	}
	return measureDurations(runs, fn)
}

func (g *goBuildCopy) measureClean(tmpDir string, runs int) (stats, error) {
	if err := os.WriteFile(g.touchFile, g.origBytes, 0o644); err != nil {
		return stats{}, err
	}
	outBin := filepath.Join(tmpDir, "chidoli-clean")
	return measureDurations(runs, func(iter int) (time.Duration, error) {
		gocache := filepath.Join(tmpDir, fmt.Sprintf("gocache-clean-%d", iter+1))
		if err := os.MkdirAll(gocache, 0o755); err != nil {
			return 0, err
		}
		defer os.RemoveAll(gocache)
		if err := removeOutput(outBin); err != nil {
			return 0, err
		}
		d, err := runTimed(g.dir, "go", []string{"build", "-o", outBin, "./compiler/cmd/chidoli"}, []string{"GOCACHE=" + gocache}, 0, "")
		if err != nil {
			return 0, err
		}
		if _, err := checkOutputFile(outBin, true); err != nil {
			return 0, err
		}
		return d, nil
	})
}
