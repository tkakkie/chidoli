package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

const defaultProcessTimeout = 10 * time.Second

type implKind int

const (
	implCompiler implKind = iota
	implInterp
)

type implConfig struct {
	name, cmdDir, binName, listFile string
	kind                            implKind
}

func TestCompilerConformance(t *testing.T) {
	runImplementationSuite(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli", listFile: "../compiler/conformance.txt",
	})
}

func TestInterpConformance(t *testing.T) {
	runImplementationSuite(t, implConfig{
		name: "interpreter", kind: implInterp,
		cmdDir: "../interp/cmd/interp", binName: "interp", listFile: "../interp/conformance.txt",
	})
}

func runImplementationSuite(t *testing.T, cfg implConfig) {
	info, err := os.Stat(cfg.cmdDir)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("%s not present at %s", cfg.name, cfg.cmdDir)
	}
	if err != nil || !info.IsDir() {
		t.Fatalf("%s invalid (%s): %v", cfg.name, cfg.cmdDir, err)
	}

	bin := buildImpl(t, cfg.cmdDir, cfg.binName)
	allTests, err := discoverTests("v0.0.1")
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadConformanceList(cfg.listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", cfg.listFile, err)
	}

	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	runner := testRunner{kind: cfg.kind, bin: bin, timeout: defaultProcessTimeout}

	for _, relPath := range allTests {
		listed := required[relPath]
		if !listed && !runAll {
			continue
		}
		raw, err := os.ReadFile(relPath)
		if err != nil {
			t.Fatalf("reading %s: %v", relPath, err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
		}
		if cfg.kind == implInterp && hdr.kind == expectCompileError {
			continue
		}
		t.Run(relPath, func(t *testing.T) {
			t.Parallel()
			if err := runner.runTest(t.TempDir(), relPath, raw, hdr); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
		})
	}
}

func buildImpl(t *testing.T, cmdDir, binName string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	cmd := exec.Command("go", "build", "-o", binPath, "./"+filepath.ToSlash(strings.TrimPrefix(cmdDir, "../")))
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s failed: %v\n%s", cmdDir, err, out)
	}
	return binPath
}

func discoverTests(root string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr == nil && !d.IsDir() && filepath.Ext(d.Name()) == ".chi" {
			paths = append(paths, filepath.ToSlash(path))
		}
		return walkErr
	})
	sort.Strings(paths)
	return paths, err
}

func loadConformanceList(listPath string, allTests []string) (map[string]bool, error) {
	raw, err := os.ReadFile(listPath)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	return parseConformanceList(string(raw), allTests)
}

func parseConformanceList(data string, allTests []string) (map[string]bool, error) {
	testSet := make(map[string]bool, len(allTests))
	for _, p := range allTests {
		testSet[p] = true
	}
	required := make(map[string]bool)
	for i, line := range strings.Split(data, "\n") {
		entry := strings.TrimSpace(line)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		matched := false
		if entry == "all" || strings.HasSuffix(entry, "/") {
			for _, p := range allTests {
				if entry == "all" || strings.HasPrefix(p, entry) {
					required[p], matched = true, true
				}
			}
		} else if testSet[entry] {
			required[entry], matched = true, true
		}
		if !matched {
			return nil, fmt.Errorf("line %d: %q matches no test file", i+1, entry)
		}
	}
	return required, nil
}

type testRunner struct {
	kind    implKind
	bin     string
	timeout time.Duration
	env     []string
}

type execResult struct {
	cmd, stdout, stderr string
	exitCode            int
	timedOut            bool
	startErr            error
}

func (r testRunner) runTest(workDir, relPath string, raw []byte, hdr testHeader) error {
	baseName := filepath.Base(relPath)
	if err := os.WriteFile(filepath.Join(workDir, baseName), raw, 0o644); err != nil {
		return fmt.Errorf("copying %s: %w", relPath, err)
	}
	if r.kind == implInterp {
		if hdr.kind == expectCompileError {
			return nil
		}
		return r.checkRuntime(r.execCmd(workDir, r.bin, baseName, "--virtual-clock"), baseName, hdr)
	}
	buildRes := r.execCmd(workDir, r.bin, "build", baseName, "--virtual-clock")
	if hdr.kind == expectCompileError {
		if err := r.checkExecOK(buildRes, 1, "compile", nil); err != nil {
			return err
		}
		wantPrefix := fmt.Sprintf("error[%s] %s:%d:%d:", hdr.code, baseName, hdr.line, hdr.column)
		if !strings.HasPrefix(firstLine(buildRes.stderr), wantPrefix) {
			return errors.New(formatFailure(fmt.Sprintf("stderr first line does not start with %q", wantPrefix), buildRes, nil))
		}
		return nil
	}
	if err := r.checkExecOK(buildRes, 0, "build", nil); err != nil {
		return err
	}
	exeName := strings.TrimSuffix(baseName, ".chi")
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	return r.checkRuntime(r.execCmd(workDir, filepath.Join(workDir, exeName)), baseName, hdr)
}

func (r testRunner) execCmd(dir, name string, args ...string) execResult {
	timeout := r.timeout
	if timeout <= 0 {
		timeout = defaultProcessTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(r.env) > 0 {
		cmd.Env = append(os.Environ(), r.env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	res := execResult{cmd: strings.TrimSpace(filepath.Base(name) + " " + strings.Join(args, " "))}
	err := cmd.Run()
	res.stdout, res.stderr = stdout.String(), stderr.String()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.timedOut, res.exitCode = true, -1
	} else if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.exitCode = exitErr.ExitCode()
		} else {
			res.exitCode, res.startErr = -1, err
		}
	}
	return res
}

func (r testRunner) checkExecOK(res execResult, wantCode int, phase string, wantOut *string) error {
	switch {
	case res.timedOut:
		return errors.New(formatFailure(fmt.Sprintf("%s timed out after %s", phase, r.timeout), res, wantOut))
	case res.startErr != nil:
		return errors.New(formatFailure(fmt.Sprintf("%s failed to start: %v", phase, res.startErr), res, wantOut))
	case res.exitCode != wantCode:
		return errors.New(formatFailure(fmt.Sprintf("%s exited with %d, want %d", phase, res.exitCode, wantCode), res, wantOut))
	}
	return nil
}

func (r testRunner) checkRuntime(res execResult, baseName string, hdr testHeader) error {
	switch hdr.kind {
	case expectStop:
		if err := r.checkExecOK(res, 101, "run", &hdr.stdout); err != nil {
			return err
		}
		wantPrefix := fmt.Sprintf("stop[%s] %s:%d:%d:", hdr.code, baseName, hdr.line, hdr.column)
		if !strings.HasPrefix(firstLine(res.stderr), wantPrefix) {
			return errors.New(formatFailure(fmt.Sprintf("stderr first line does not start with %q", wantPrefix), res, &hdr.stdout))
		}
	case expectRun:
		if err := r.checkExecOK(res, 0, "run", &hdr.stdout); err != nil {
			return err
		}
		if res.stderr != "" {
			return errors.New(formatFailure("expected empty stderr", res, &hdr.stdout))
		}
	default:
		return fmt.Errorf("unexpected expectation kind %q", hdr.kind)
	}
	if res.stdout != hdr.stdout {
		return errors.New(formatFailure("stdout mismatch", res, &hdr.stdout))
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSuffix(s, "\r")
}

func formatFailure(reason string, res execResult, wantStdout *string) string {
	code := fmt.Sprintf("%d", res.exitCode)
	if res.timedOut {
		code = "timeout"
	}
	msg := fmt.Sprintf("%s\n  command:   %s\n  exit code: %s\n  stderr[1]: %q",
		reason, res.cmd, code, firstLine(res.stderr))
	if wantStdout != nil && *wantStdout != res.stdout {
		msg += "\n  stdout diff:\n" + diffOutput(*wantStdout, res.stdout)
	}
	return msg
}

func diffOutput(want, got string) string {
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		lines := strings.SplitAfter(s, "\n")
		if lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		return lines
	}
	wl, gl := split(want), split(got)
	var b strings.Builder
	for i, shown := 0, 0; i < max(len(wl), len(gl)); i++ {
		w, g := "<missing>", "<missing>"
		if i < len(wl) {
			w = fmt.Sprintf("%q", wl[i])
		}
		if i < len(gl) {
			g = fmt.Sprintf("%q", gl[i])
		}
		if w == g {
			continue
		}
		if shown++; shown > 20 {
			fmt.Fprintf(&b, "    ... (%d more lines)\n", max(len(wl), len(gl))-i)
			break
		}
		fmt.Fprintf(&b, "    line %d: want %s, got %s\n", i+1, w, g)
	}
	return strings.TrimSuffix(b.String(), "\n")
}
