package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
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
		cmd.Env = append(os.Environ(), extraEnv...)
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

func summarizeDurations(xs []time.Duration) stats {
	cp := append([]time.Duration(nil), xs...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	if len(cp) < 2 {
		return stats{med: percentile(cp, 0.5)}
	}
	return stats{med: percentile(cp, 0.5), iqr: percentile(cp, 0.75) - percentile(cp, 0.25)}
}

func measureDurations(runs int, fn func(iter int) (time.Duration, error)) (time.Duration, time.Duration, error) {
	if _, err := fn(-1); err != nil {
		return 0, 0, fmt.Errorf("warm-up: %w", err)
	}
	xs := make([]time.Duration, runs)
	for i := range xs {
		d, err := fn(i)
		if err != nil {
			return 0, 0, fmt.Errorf("run %d: %w", i+1, err)
		}
		xs[i] = d
	}
	s := summarizeDurations(xs)
	return s.med, s.iqr, nil
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	pos := p * float64(len(sorted)-1)
	lo := int(pos)
	if lo+1 >= len(sorted) {
		return sorted[lo]
	}
	return sorted[lo] + time.Duration((pos-float64(lo))*float64(sorted[lo+1]-sorted[lo]))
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

// writeSources writes a workload's source and its --link file, if any, into
// dir and returns the name of the --link file or "".
func writeSources(dir, name string, src, link []byte) (string, error) {
	if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
		return "", err
	}
	if link == nil {
		return "", nil
	}
	linkName := strings.TrimSuffix(name, ".chi") + "_link.c"
	return linkName, os.WriteFile(filepath.Join(dir, linkName), link, 0o644)
}

func makeBuildRunner(bin, workDir, name string, src, link []byte, wantExit int, wantErrPrefix string) (func(int) (time.Duration, error), error) {
	linkName, err := writeSources(workDir, name, src, link)
	if err != nil {
		return nil, err
	}
	args := buildArgs(name, strings.TrimSuffix(name, ".chi")+".out", linkName)
	return func(_ int) (time.Duration, error) {
		return runTimed(workDir, bin, args, nil, wantExit, wantErrPrefix)
	}, nil
}

func measureBuildFile(bin, tmpDir, name string, src []byte, runs, wantExit int, wantErrPrefix string) (time.Duration, time.Duration, error) {
	fn, err := makeBuildRunner(bin, tmpDir, name, src, nil, wantExit, wantErrPrefix)
	if err != nil {
		return 0, 0, err
	}
	return measureDurations(runs, fn)
}

func emitCSize(bin, tmpDir, name string, src, link []byte) (int, error) {
	linkName, err := writeSources(tmpDir, name, src, link)
	if err != nil {
		return 0, err
	}
	base := strings.TrimSuffix(name, ".chi")
	cFile := base + ".c"
	if _, err := runTimed(tmpDir, bin, buildArgs(name, base+".out", linkName, "--emit-c", cFile), nil, 0, ""); err != nil {
		return 0, err
	}
	info, err := os.Stat(filepath.Join(tmpDir, cFile))
	if err != nil {
		return 0, err
	}
	return int(info.Size()), nil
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

	pkgSize, pkgBestSize := map[string]int64{}, map[string]int64{}
	pkgBestFile := map[string]string{}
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
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		pkg := filepath.Dir(rel)
		match, err := build.Default.MatchFile(filepath.Dir(path), d.Name())
		if err != nil {
			return err
		}
		if match {
			pkgSize[pkg] += info.Size()
			if info.Size() > pkgBestSize[pkg] || pkgBestFile[pkg] == "" {
				pkgBestSize[pkg] = info.Size()
				pkgBestFile[pkg] = dst
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	depPkgs, err := listCompilerDepPkgs(dstRoot)
	if err != nil {
		return nil, err
	}

	var bestPkg string
	var bestBytes int64
	for pkg, sz := range pkgSize {
		if !depPkgs[pkg] {
			continue
		}
		if pkgBestFile[pkg] != "" && (sz > bestBytes || (sz == bestBytes && pkg < bestPkg)) {
			bestBytes, bestPkg = sz, pkg
		}
	}
	if bestPkg == "" {
		return nil, errors.New("no Go package found among dependencies of ./compiler/cmd/chidoli under compiler/")
	}
	orig, err := os.ReadFile(pkgBestFile[bestPkg])
	if err != nil {
		return nil, err
	}
	return &goBuildCopy{dir: dstRoot, touchFile: pkgBestFile[bestPkg], origBytes: orig, pkgRel: bestPkg}, nil
}

// listCompilerDepPkgs runs `go list -deps ./compiler/cmd/chidoli` in repoDir
// and returns the set of main-module package paths relative to repoDir.
func listCompilerDepPkgs(repoDir string) (map[string]bool, error) {
	cmd := exec.Command("go", "list", "-deps", "-f", "{{if and .Module .Module.Main}}{{.Dir}}{{end}}", "./compiler/cmd/chidoli")
	cmd.Dir = repoDir
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("go list -deps ./compiler/cmd/chidoli: %w\n%s", err, exitErr.Stderr)
		}
		return nil, fmt.Errorf("go list -deps ./compiler/cmd/chidoli: %w", err)
	}
	base, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		base = repoDir
	}
	pkgs := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		dir := strings.TrimSpace(line)
		if dir == "" {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		rel, err := filepath.Rel(base, dir)
		if err != nil {
			return nil, err
		}
		pkgs[rel] = true
	}
	return pkgs, nil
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
	if _, err := runTimed(g.dir, "go", []string{"build", "-o", outBin, "./compiler/cmd/chidoli"}, env, 0, ""); err != nil {
		return nil, fmt.Errorf("initial warm build: %w", err)
	}
	return func(_ int) (time.Duration, error) {
		if err := g.touchNext(); err != nil {
			return 0, err
		}
		return runTimed(g.dir, "go", []string{"build", "-o", outBin, "./compiler/cmd/chidoli"}, env, 0, "")
	}, nil
}

func (g *goBuildCopy) measureWarm(tmpDir string, runs int) (time.Duration, time.Duration, error) {
	fn, err := g.prepareWarm(tmpDir)
	if err != nil {
		return 0, 0, err
	}
	return measureDurations(runs, fn)
}

func (g *goBuildCopy) measureClean(tmpDir string, runs int) (time.Duration, time.Duration, error) {
	if err := os.WriteFile(g.touchFile, g.origBytes, 0o644); err != nil {
		return 0, 0, err
	}
	outBin := filepath.Join(tmpDir, "chidoli-clean")
	return measureDurations(runs, func(iter int) (time.Duration, error) {
		gocache := filepath.Join(tmpDir, fmt.Sprintf("gocache-clean-%d", iter+1))
		if err := os.MkdirAll(gocache, 0o755); err != nil {
			return 0, err
		}
		defer os.RemoveAll(gocache)
		return runTimed(g.dir, "go", []string{"build", "-o", outBin, "./compiler/cmd/chidoli"}, []string{"GOCACHE=" + gocache}, 0, "")
	})
}
