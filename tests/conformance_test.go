package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// suiteVersion is what the runner needs to know of one version of the suite.
type suiteVersion struct {
	dir     string // the tests are in tests/<dir>/
	externs bool   // "extern" declares external functions (15.3); before, it is an ordinary name
	record  string // the version in the first line of a record (18.2), empty without records
}

// suiteVersions lists the versions in the tree, the current one last.
var suiteVersions = []suiteVersion{
	{dir: "v0.0.4", externs: true, record: "v0.0.4"},
}

var testVersions = func() []string {
	dirs := make([]string, len(suiteVersions))
	for i, v := range suiteVersions {
		dirs[i] = v.dir
	}
	return dirs
}()

// currentVersion is the version whose behaviour the compiler has.
func currentVersion() suiteVersion { return suiteVersions[len(suiteVersions)-1] }

// versionOf gives the version of a test path; a path of no version gets the zero value.
func versionOf(relPath string) suiteVersion {
	for _, v := range suiteVersions {
		if strings.HasPrefix(relPath, v.dir+"/") {
			return v
		}
	}
	return suiteVersion{}
}

// cacheHome is the XDG_CACHE_HOME of every program that the tests start, made for
// this run and removed after it, so that stored build results (12.9) neither come
// from nor go into the user's own directory. "go build" keeps its own cache.
var cacheHome string

func TestMain(m *testing.M) {
	if os.Getenv("CHIDOLI_FAKE_HELPER") != "" {
		os.Exit(m.Run()) // a stand-in for an implementation, started by a test
	}
	dir, err := os.MkdirTemp("", "chidoli-cache-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cacheHome = dir
	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

// processTimeout only stops programs that hang and must be long enough for a slow, busy machine.
const processTimeout = 60 * time.Second

type sanitizeMode int

const (
	sanitizeNone sanitizeMode = iota
	sanitizeUBSan
	sanitizeAddress
)

func parseSanitizeEnv() (sanitizeMode, error) {
	v := os.Getenv("CHIDOLI_SANITIZE")
	switch v {
	case "", "0":
		return sanitizeNone, nil
	case "1":
		return sanitizeUBSan, nil
	case "address":
		return sanitizeAddress, nil
	default:
		return sanitizeNone, fmt.Errorf("invalid CHIDOLI_SANITIZE=%q: want empty, 0, 1, or address", v)
	}
}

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

type implDirStatus int

const (
	implDirPresent implDirStatus = iota
	implDirSkip
)

// checkImplDir checks whether cmdDir exists and is a directory.
// Missing directories return implDirSkip unless requireAll is true;
// any other stat error or non-directory always returns an error.
func checkImplDir(name, cmdDir string, requireAll bool, stat func(string) (os.FileInfo, error)) (implDirStatus, error) {
	info, err := stat(cmdDir)
	if errors.Is(err, os.ErrNotExist) {
		if requireAll {
			return implDirSkip, fmt.Errorf("%s not present at %s (required by CHIDOLI_REQUIRE_ALL=1)", name, cmdDir)
		}
		return implDirSkip, nil
	}
	if err != nil {
		return implDirSkip, fmt.Errorf("%s stat %s: %w", name, cmdDir, err)
	}
	if !info.IsDir() {
		return implDirSkip, fmt.Errorf("%s invalid (%s): not a directory", name, cmdDir)
	}
	return implDirPresent, nil
}

// hasImplDir reports whether cmdDir exists and is a directory. It fails the
// test if cmdDir is missing under CHIDOLI_REQUIRE_ALL=1, if cmdDir is not a
// directory, or if os.Stat returns any error other than os.ErrNotExist.
func hasImplDir(t *testing.T, name, cmdDir string) bool {
	t.Helper()
	status, err := checkImplDir(name, cmdDir, os.Getenv("CHIDOLI_REQUIRE_ALL") == "1", os.Stat)
	if err != nil {
		t.Fatal(err)
	}
	return status == implDirPresent
}

// requireImplDir checks cmdDir with hasImplDir and skips the test if it is
// absent (when CHIDOLI_REQUIRE_ALL=1 is not set).
func requireImplDir(t *testing.T, name, cmdDir string) {
	t.Helper()
	if !hasImplDir(t, name, cmdDir) {
		t.Skipf("%s not present at %s", name, cmdDir)
	}
}

func TestCheckImplDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	regFile := filepath.Join(dir, "not_a_dir")
	if err := os.WriteFile(regFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	notDirChild := filepath.Join(regFile, "child") // os.Stat returns ENOTDIR (not ErrNotExist)

	for _, requireAll := range []bool{false, true} {
		if st, err := checkImplDir("compiler", dir, requireAll, os.Stat); err != nil || st != implDirPresent {
			t.Fatalf("existing dir (requireAll=%v): got (%v, %v), want (present, nil)", requireAll, st, err)
		}
		if _, err := checkImplDir("compiler", regFile, requireAll, os.Stat); err == nil {
			t.Fatalf("regular file (requireAll=%v): expected error", requireAll)
		}
		if _, err := checkImplDir("compiler", notDirChild, requireAll, os.Stat); err == nil {
			t.Fatalf("ENOTDIR stat error (requireAll=%v): expected error", requireAll)
		}
		permStat := func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
		if _, err := checkImplDir("compiler", dir, requireAll, permStat); err == nil {
			t.Fatalf("permission stat error (requireAll=%v): expected error", requireAll)
		}
	}

	if st, err := checkImplDir("compiler", missing, false, os.Stat); err != nil || st != implDirSkip {
		t.Fatalf("missing dir (requireAll=false): got (%v, %v), want (skip, nil)", st, err)
	}
	if _, err := checkImplDir("compiler", missing, true, os.Stat); err == nil {
		t.Fatal("missing dir (requireAll=true): expected error")
	}
}

func runImplementationSuite(t *testing.T, cfg implConfig) {
	var sanitize sanitizeMode
	if cfg.kind == implCompiler {
		var err error
		sanitize, err = parseSanitizeEnv()
		if err != nil {
			t.Fatal(err)
		}
	}

	requireImplDir(t, cfg.name, cfg.cmdDir)

	bin := buildImpl(t, cfg.cmdDir, cfg.binName)
	allTests, err := discoverTests(testVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	var required map[string]bool
	if cfg.kind == implCompiler {
		required, err = loadCompilerConformanceList(cfg.listFile, allTests)
	} else {
		required, err = loadConformanceList(cfg.listFile, allTests)
	}
	if err != nil {
		t.Fatalf("%s: %v", cfg.listFile, err)
	}

	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	requireAll := os.Getenv("CHIDOLI_REQUIRE_ALL") == "1"

	missing, err := findMissingConformance(allTests, cfg.kind, readTestHeaderKind, required)
	if err != nil {
		t.Fatalf("checking conformance list: %v", err)
	}
	if err := reportMissingConformance(cfg.listFile, cfg.kind, missing, requireAll, os.Stderr); err != nil {
		t.Errorf("%v", err)
	}

	runner := testRunner{kind: cfg.kind, bin: bin, timeout: processTimeout, sanitize: sanitize}
	if cfg.kind == implCompiler {
		runner.interp = buildInterp(t)
	}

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
			if sanitize == sanitizeAddress && hdr.kind == expectStop && hdr.code == "R0401" {
				t.Skip("skipping R0401 stop test under CHIDOLI_SANITIZE=address (rule 14.7)")
			}
			if err := runner.runTest(t.TempDir(), relPath, raw, hdr); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
		})
	}
}

var (
	recordedImplDepsMu sync.Mutex
	recordedImplDeps   = make(map[string]bool)
)

// recordImplDeps opens go.mod, go.sum (if present), and all non-test files
// under implRoot, and lists its directories with os.ReadDir. Because buildImpl
// runs "go build" in a child process, Go's test cache would not otherwise
// notice changes, additions, or removals in the implementation tree.
func recordImplDeps(t *testing.T, cmdDir string) {
	t.Helper()
	implRoot, err := implRootDir(cmdDir)
	if err != nil {
		t.Fatal(err)
	}

	recordedImplDepsMu.Lock()
	defer recordedImplDepsMu.Unlock()
	if recordedImplDeps[implRoot] {
		return
	}

	if err := touchBuildFile("../go.mod", false); err != nil {
		t.Fatalf("recording build dependency ../go.mod: %v", err)
	}
	if err := touchBuildFile("../go.sum", true); err != nil {
		t.Fatalf("recording build dependency ../go.sum: %v", err)
	}
	if err := walkBuildDeps(implRoot); err != nil {
		t.Fatalf("recording build dependencies under %s: %v", implRoot, err)
	}
	recordedImplDeps[implRoot] = true
}

func implRootDir(cmdDir string) (string, error) {
	rel, ok := strings.CutPrefix(filepath.ToSlash(cmdDir), "../")
	if !ok || rel == "" {
		return "", fmt.Errorf("unexpected implementation cmdDir %q", cmdDir)
	}
	top, _, _ := strings.Cut(rel, "/")
	if top == "" || top == "." || top == ".." {
		return "", fmt.Errorf("unexpected implementation cmdDir %q", cmdDir)
	}
	return filepath.Join("..", top), nil
}

func touchBuildFile(path string, optional bool) error {
	f, err := os.Open(path)
	if err != nil {
		if optional && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return f.Close()
}

func walkBuildDeps(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		if entry.IsDir() {
			if name == "testdata" {
				continue
			}
			if err := walkBuildDeps(path); err != nil {
				return err
			}
			continue
		}
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if err := touchBuildFile(path, false); err != nil {
			return err
		}
	}
	return nil
}

func buildImpl(t *testing.T, cmdDir, binName string) string {
	t.Helper()
	recordImplDeps(t, cmdDir)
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

// buildInterp builds the interpreter for tests that compare it with the compiler.
// Without one it gives an empty path.
func buildInterp(t *testing.T) string {
	t.Helper()
	const cmdDir = "../interp/cmd/interp"
	if !hasImplDir(t, "interpreter", cmdDir) {
		return ""
	}
	return buildImpl(t, cmdDir, "interp")
}

func discoverTests(roots ...string) ([]string, error) {
	var paths []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr == nil && !d.IsDir() && filepath.Ext(d.Name()) == ".chi" {
				paths = append(paths, filepath.ToSlash(path))
			}
			return walkErr
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// compilerSpecialEntries are the lines of the compiler's list that name no test file
// but switch on tests written in Go.
var compilerSpecialEntries = func() map[string]bool {
	entries := map[string]bool{checkSectionEntry: true}
	for _, v := range suiteVersions {
		entries[fmtSectionEntryFor(v.dir)] = true
	}
	return entries
}()

func loadConformanceList(listPath string, allTests []string) (map[string]bool, error) {
	return loadConformanceListMode(listPath, allTests, false)
}

func loadCompilerConformanceList(listPath string, allTests []string) (map[string]bool, error) {
	return loadConformanceListMode(listPath, allTests, true)
}

func loadConformanceListMode(listPath string, allTests []string, allowSpecial bool) (map[string]bool, error) {
	raw, err := os.ReadFile(listPath)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	return parseConformanceListMode(string(raw), allTests, allowSpecial)
}

func parseConformanceList(data string, allTests []string) (map[string]bool, error) {
	return parseConformanceListMode(data, allTests, false)
}

func parseConformanceListMode(data string, allTests []string, allowSpecial bool) (map[string]bool, error) {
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
		if allowSpecial && compilerSpecialEntries[entry] {
			required[entry], matched = true, true
		} else if entry == "all" || strings.HasSuffix(entry, "/") {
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

func readTestHeaderKind(relPath string) (expectKind, error) {
	raw, err := os.ReadFile(relPath)
	if err != nil {
		return "", err
	}
	hdr, issues := parseTestHeader(raw)
	if len(issues) > 0 {
		return "", fmt.Errorf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
	}
	return hdr.kind, nil
}

// findMissingConformance returns the test paths from allTests that the given
// implementation's conformance list should contain but does not: for the
// interpreter every run and stop test, for the compiler every test of the current
// version. The compiler has the behaviour of the current version only, so a test of
// an older one whose meaning has changed since is not required of it.
func findMissingConformance(allTests []string, kind implKind, headerKind func(string) (expectKind, error), required map[string]bool) ([]string, error) {
	var missing []string
	for _, relPath := range allTests {
		if kind == implCompiler && versionOf(relPath).dir != currentVersion().dir {
			continue
		}
		if kind == implInterp {
			k, err := headerKind(relPath)
			if err != nil {
				return nil, err
			}
			if k == expectCompileError {
				continue
			}
		}
		if !required[relPath] {
			missing = append(missing, relPath)
		}
	}
	sort.Strings(missing)
	return missing, nil
}

// reportMissingConformance reports entries missing from listFile. They fail,
// except that those missing from the list of the compiler are only printed to
// out unless requireAll is true.
func reportMissingConformance(listFile string, kind implKind, missing []string, requireAll bool, out io.Writer) error {
	if len(missing) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s is missing %d conformance entries:\n", listFile, len(missing))
	for _, m := range missing {
		fmt.Fprintf(&b, "  - %s\n", m)
	}
	if requireAll || kind == implInterp {
		return errors.New(strings.TrimSuffix(b.String(), "\n"))
	}
	fmt.Fprint(out, b.String())
	return nil
}

type testRunner struct {
	kind     implKind
	bin      string
	interp   string // the interpreter that replays the records of the compiler; may be empty
	cc       string
	timeout  time.Duration
	sanitize sanitizeMode
	env      []string
	// firstCalls stands for firstExternCalls in the tests of the runner, if not nil.
	firstCalls map[string]firstExternCall
}

type execResult struct {
	cmd, stdout, stderr string
	exitCode            int
	timedOut            bool
	startErr            error
}

// declaresExtern reports whether src contains a standalone "extern" keyword
// token outside line comments and string literals (rules 2.4, 3.21).
func declaresExtern(src []byte) bool {
	for i := 0; i < len(src); {
		b := src[i]
		switch {
		case b == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case b == '"':
			i++
			for i < len(src) && src[i] != '\n' {
				c := src[i]
				i++
				if c == '\\' && i < len(src) && src[i] != '\n' {
					i++
				} else if c == '"' {
					break
				}
			}
		case isIdentStart(b):
			start := i
			for i < len(src) && isIdentPart(src[i]) {
				i++
			}
			if string(src[start:i]) == "extern" {
				return true
			}
		default:
			i++
		}
	}
	return false
}

func (r testRunner) runTest(workDir, relPath string, raw []byte, hdr testHeader) error {
	baseName := filepath.Base(relPath)
	extern := versionOf(relPath).externs && declaresExtern(raw)
	if err := os.WriteFile(filepath.Join(workDir, baseName), raw, 0o644); err != nil {
		return fmt.Errorf("copying %s: %w", relPath, err)
	}
	if r.kind == implInterp {
		if hdr.kind == expectCompileError {
			return nil
		}
		if extern {
			return r.runExternInterp(workDir, relPath, hdr)
		}
		return r.checkRuntime(r.execCmd(workDir, r.bin, baseName, "--virtual-clock"), baseName, hdr)
	}
	if hdr.kind == expectCompileError {
		buildRes := r.execCmd(workDir, r.bin, "build", baseName, "--virtual-clock")
		if err := r.checkExecOK(buildRes, 1, "compile", nil); err != nil {
			return err
		}
		if err := checkCompileErrorDiagnosticsForPath(buildRes.stderr, baseName, relPath, hdr); err != nil {
			return errors.New(formatFailure(err.Error(), buildRes, nil))
		}
		return nil
	}
	exePath, err := r.buildCompiledExe(workDir, baseName)
	if err != nil {
		return err
	}
	if err := r.checkRuntime(r.runCompiledExe(workDir, exePath), baseName, hdr); err != nil {
		return err
	}
	// The AddressSanitizer build is made from the C of build, which has no --record.
	if !extern || r.sanitize == sanitizeAddress {
		return nil
	}
	return r.runExternReplays(workDir, relPath, raw, hdr)
}

func (r testRunner) buildCompiledExe(workDir, baseName string) (string, error) {
	stem := strings.TrimSuffix(baseName, ".chi")
	exeName := stem
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	if r.sanitize == sanitizeAddress {
		cFile := stem + ".c"
		buildRes := r.execCmd(workDir, r.bin, "build", baseName, "--virtual-clock", "--emit-c", cFile)
		if err := r.checkBuildOK(buildRes, "build", baseName); err != nil {
			return "", err
		}
		cc := r.cc
		if cc == "" {
			cc = os.Getenv("CC")
		}
		if cc == "" {
			cc = "clang"
		}
		asanExe := stem + ".asan"
		if runtime.GOOS == "windows" {
			asanExe += ".exe"
		}
		ccArgs := []string{
			"-std=c11", "-O2", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off",
			"-fno-optimize-sibling-calls", "-fno-finite-loops", "-fstack-usage",
			"-fsanitize=address",
		}
		if runtime.GOARCH == "amd64" {
			ccArgs = append(ccArgs, "-mno-red-zone")
		}
		if runtime.GOOS == "linux" {
			ccArgs = append(ccArgs, "-fstack-clash-protection")
		}
		ccArgs = append(ccArgs, cFile, "-o", asanExe, "-pthread", "-lm")
		ccRes := r.execCmd(workDir, cc, ccArgs...)
		if err := r.checkBuildOK(ccRes, "asan-compile", baseName); err != nil {
			return "", err
		}
		return filepath.Join(workDir, asanExe), nil
	}
	buildArgs := []string{"build", baseName, "--virtual-clock"}
	if r.sanitize == sanitizeUBSan {
		buildArgs = append(buildArgs, "--sanitize")
	}
	buildRes := r.execCmd(workDir, r.bin, buildArgs...)
	if err := r.checkBuildOK(buildRes, "build", baseName); err != nil {
		return "", err
	}
	return filepath.Join(workDir, exeName), nil
}

func (r testRunner) runCompiledExe(workDir, exePath string) execResult {
	if r.sanitize == sanitizeAddress {
		asanOpt := "detect_leaks=0"
		if cur := os.Getenv("ASAN_OPTIONS"); cur != "" {
			asanOpt = cur + ":detect_leaks=0"
		}
		return r.execCmdEnv(workDir, []string{"ASAN_OPTIONS=" + asanOpt}, exePath)
	}
	return r.execCmd(workDir, exePath)
}

func (r testRunner) execCmd(dir, name string, args ...string) execResult {
	return r.execCmdEnv(dir, nil, name, args...)
}

func (r testRunner) execCmdEnv(dir string, extraEnv []string, name string, args ...string) execResult {
	timeout := r.timeout
	if timeout <= 0 {
		timeout = processTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	env := append([]string{}, os.Environ()...)
	env = append(env, r.env...)
	env = append(env, extraEnv...)
	cmd.Env = append(env, "XDG_CACHE_HOME="+cacheHome)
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

func (r testRunner) checkBuildOK(res execResult, phase, program string) error {
	if err := r.checkExecOK(res, 0, phase, nil); err != nil {
		return err
	}
	if res.stderr != "" {
		msg := fmt.Sprintf("%s of %s wrote to stderr:\n%s", phase, program, firstLines(res.stderr, 10))
		return errors.New(formatFailure(msg, res, nil))
	}
	return nil
}

func isASanReport(stderr string) bool {
	return strings.Contains(stderr, "AddressSanitizer") || strings.Contains(stderr, "ERROR: LeakSanitizer")
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\r\n"), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

func (r testRunner) checkRuntime(res execResult, baseName string, hdr testHeader) error {
	if isASanReport(res.stderr) {
		return errors.New(formatFailure("AddressSanitizer report", res, &hdr.stdout))
	}
	switch hdr.kind {
	case expectStop:
		if err := r.checkExecOK(res, 101, "run", &hdr.stdout); err != nil {
			return err
		}
		wantPrefix := fmt.Sprintf("stop[%s] %s:%d:%d:", hdr.code, baseName, hdr.line, hdr.column)
		if err := checkStopDiagnostic(res.stderr, wantPrefix); err != nil {
			return errors.New(formatFailure(err.Error(), res, &hdr.stdout))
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

// splitStderrLines splits a non-empty newline-terminated stderr into lines.
func splitStderrLines(stderr string) ([]string, error) {
	if stderr == "" {
		return nil, errors.New("stderr is empty")
	}
	if !strings.HasSuffix(stderr, "\n") {
		return nil, fmt.Errorf("stderr does not end with a newline: %q", stderr)
	}
	trimmed := strings.TrimSuffix(stderr, "\n")
	lines := strings.Split(trimmed, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines, nil
}

// helpAlwaysDue lists the codes of which every trigger has a row in 13.5. For
// the others the code alone does not say whether a help line is due.
var helpAlwaysDue = map[string]bool{
	"E1005": true, "E1006": true, "E2002": true, "E2003": true, "E2007": true, "E2008": true, "E2009": true,
	"E2010": true, "E3003": true, "E3004": true, "E4021": true, "E4022": true, "E4026": true, "E4028": true,
	"E5009": true, "E6001": true, "E6003": true,
}

// helpDuePaths lists programs whose error code is not in helpAlwaysDue, but
// whose trigger is a row of 13.5 so a non-blank help line is required. Every
// row of 13.5 not covered by helpAlwaysDue is represented here.
var helpDuePaths = map[string]bool{
	// E1003 triggers (13.5)
	"v0.0.4/02/disallowed_and_and.chi":               true, // &&
	"v0.0.4/02/disallowed_or_or.chi":                 true, // ||
	"v0.0.4/02/disallowed_bang.chi":                  true, // !
	"v0.0.4/02/disallowed_inc.chi":                   true, // ++
	"v0.0.4/02/disallowed_dec_longest_match.chi":     true, // --
	"v0.0.4/02/disallowed_walrus.chi":                true, // :=
	"v0.0.4/02/disallowed_inclusive_range.chi":       true, // ..=
	"v0.0.4/02/op_question_dot_e1003.chi":            true, // ?.
	"v0.0.4/02/op_question_question_e1003.chi":       true, // ??
	"v0.0.4/02/op_question_question_tight_e1003.chi": true, // ??
	"v0.0.4/02/disallowed_unary_amp.chi":             true, // &x
	"v0.0.4/02/disallowed_unary_amp_mut.chi":         true, // &mut x
	"v0.0.4/02/disallowed_single_quote.chi":          true, // '
	// E1004 triggers (13.5)
	"v0.0.4/02/reserved_while.chi":  true, // while
	"v0.0.4/02/reserved_loop.chi":   true, // loop
	"v0.0.4/02/reserved_do.chi":     true, // do
	"v0.0.4/02/reserved_const.chi":  true, // const
	"v0.0.4/02/reserved_static.chi": true, // static
	// E1008 triggers (13.5)
	"v0.0.4/02/string_invalid_escape.chi": true, // \ that starts no escape
	// E2001 triggers (13.5)
	"v0.0.4/03/disallowed_ternary.chi":           true, // operand right after ?
	"v0.0.4/03/question_ternary_literals.chi":    true, // operand right after ?
	"v0.0.4/03/question_ternary_names.chi":       true, // operand right after ?
	"v0.0.4/03/distinct_without_distinct.chi":    true, // type without distinct
	"v0.0.4/03/extern_without_name.chi":          true, // extern without string
	"v0.0.4/03/extern_name_not_string.chi":       true, // extern without string
	"v0.0.4/03/match_arm_else.chi":               true, // else where an arm is expected
	"v0.0.4/03/list_type_angle_brackets.chi":     true, // List<T>
	"v0.0.4/03/list_type_missing_brackets.chi":   true, // List without [
	"v0.0.4/03/option_type_missing_brackets.chi": true, // Option without [
	"v0.0.4/03/result_type_missing_brackets.chi": true, // Result without [
	"v0.0.4/03/pool_type_missing_brackets.chi":   true, // Pool without [
	"v0.0.4/03/handle_type_missing_brackets.chi": true, // Handle without [
	"v0.0.4/03/type_brackets_option_angle.chi":   true, // Option<T>
	"v0.0.4/03/type_brackets_result_angle.chi":   true, // Result<T, E>
	"v0.0.4/03/arena_missing_capacity.chi":       true, // arena name {
	"v0.0.4/03/fn_colon_return_type.chi":         true, // fn f(): T
	"v0.0.4/03/for_in_without_range.chi":         true, // for x in a
	"v0.0.4/03/slice_range_index.chi":            true, // a[1..3]
	// E2006 triggers (13.5)
	"v0.0.4/03/struct_field_trailing_comma.chi":   true, // , after struct field
	"v0.0.4/03/block_stmt_same_line_as_brace.chi": true, // if x { return }
	"v0.0.4/03/block_brace_own_line.chi":          true, // { on its own line
	"v0.0.4/03/arena_block_brace_own_line.chi":    true, // { on its own line
	"v0.0.4/03/match_brace_own_line.chi":          true, // { on its own line
	"v0.0.4/03/union_brace_own_line.chi":          true, // { on its own line
	// E4001 triggers (13.5)
	"v0.0.4/10/is_utf8_str_arg.chi":                  true, // is_utf8(s)
	"v0.0.4/10/copy_string_str_arg.chi":              true, // copy_string with str
	"v0.0.4/06/literal_int_for_float_type.chi":       true, // int literal for float
	"v0.0.4/06/literal_expr_mixed_default_float.chi": true, // 1 + 2.0
	"v0.0.4/05/distinct_from_int_literal_e4001.chi":  true, // int literal for distinct float
	// E4020 triggers (13.5)
	"v0.0.4/05/type_pos_extern_param_slice.chi":        true, // non-primitive in extern
	"v0.0.4/05/type_pos_extern_result_str.chi":         true, // non-primitive in extern
	"v0.0.4/05/type_pos_param_slice_no_mode.chi":       true, // view param without mode
	"v0.0.4/05/type_pos_param_pool_no_mode.chi":        true, // managed param without mode
	"v0.0.4/05/type_pos_param_pool_struct_no_mode.chi": true, // managed param without mode
	"v0.0.4/05/type_pos_return_str.chi":                true, // str as result
	"v0.0.4/05/type_pos_return_slice.chi":              true, // view as result
	"v0.0.4/05/type_pos_return_list.chi":               true, // view as result
	"v0.0.4/05/type_pos_return_pool.chi":               true, // managed as result
	"v0.0.4/05/type_pos_return_pool_struct.chi":        true, // managed as result
	// E4024 triggers (13.5)
	"v0.0.4/07/match_pattern_without_union_e4024.chi":            true, // pattern without union name
	"v0.0.4/07/match_unqualified_case_without_payload_e4024.chi": true, // pattern without union name
}

func checkHelpDuePathsExist(paths map[string]bool) error {
	var missing []string
	for p := range paths {
		if _, err := os.Stat(filepath.FromSlash(p)); err != nil {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("helpDuePaths lists missing program(s): %s", strings.Join(missing, ", "))
	}
	return nil
}

func TestHelpDuePathsExist(t *testing.T) {
	t.Parallel()
	if err := checkHelpDuePathsExist(helpDuePaths); err != nil {
		t.Fatal(err)
	}
}

// checkCompileErrorDiagnostics verifies rules 13.1, 13.5, 15.3, and 17.3:
// standard error without its optional single "help: " line per diagnostic has
// exactly one error line for each expected error in order, and then exactly
// "more errors: <n>" if hdr.moreErrors > 0.
func checkCompileErrorDiagnostics(stderr, baseName string, hdr testHeader) error {
	return checkCompileErrorDiagnosticsForPath(stderr, baseName, "", hdr)
}

func checkCompileErrorDiagnosticsForPath(stderr, baseName, relPath string, hdr testHeader) error {
	lines, err := splitStderrLines(stderr)
	if err != nil {
		return err
	}
	errs := hdr.errors
	if len(errs) == 0 && hdr.code != "" {
		errs = []expectedError{{code: hdr.code, line: hdr.line, column: hdr.column}}
	}
	if len(errs) == 0 {
		return errors.New("test header has no expected compile errors")
	}

	pathNeedsHelp := relPath != "" && helpDuePaths[filepath.ToSlash(relPath)]
	idx := 0
	for i, want := range errs {
		wantPrefix := fmt.Sprintf("error[%s] %s:%d:%d:", want.code, baseName, want.line, want.column)
		if idx >= len(lines) {
			return fmt.Errorf("stderr ended after %d error(s), missing error %d starting with %q: %q", i, i+1, wantPrefix, stderr)
		}
		if !strings.HasPrefix(lines[idx], wantPrefix) {
			return fmt.Errorf("stderr line %d (error %d) does not start with %q: got %q", idx+1, i+1, wantPrefix, lines[idx])
		}
		if err := checkMessage(lines[idx], wantPrefix); err != nil {
			return err
		}
		idx++
		if idx < len(lines) && strings.HasPrefix(lines[idx], "help: ") {
			help := strings.TrimPrefix(lines[idx], "help: ")
			if strings.TrimSpace(help) == "" {
				return fmt.Errorf("compile error %d has an empty help line (13.5): %q", i+1, stderr)
			}
			idx++
		} else if helpAlwaysDue[want.code] || pathNeedsHelp {
			return fmt.Errorf("compile error %d (%s) missing required help line (13.5): %q", i+1, want.code, stderr)
		}
	}

	if hdr.moreErrors > 0 {
		wantMore := fmt.Sprintf("more errors: %d", hdr.moreErrors)
		if idx >= len(lines) {
			return fmt.Errorf("stderr missing expected trailing %q line (17.3): %q", wantMore, stderr)
		}
		if lines[idx] != wantMore {
			return fmt.Errorf("stderr trailing line %d = %q, want %q (17.3)", idx+1, lines[idx], wantMore)
		}
		idx++
	}

	if idx != len(lines) {
		return fmt.Errorf("stderr has unexpected trailing line %d %q (expected %d error(s)): %q", idx+1, lines[idx], len(errs), stderr)
	}
	return nil
}

// checkCompileErrorDiagnostic verifies rules 13.1 and 13.5: exactly one error
// line starting with wantPrefix, followed by one "help: " line (required when
// requireHelp is true, optional otherwise).
func checkCompileErrorDiagnostic(stderr, wantPrefix string, requireHelp bool) error {
	lines, err := splitStderrLines(stderr)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(lines[0], wantPrefix) {
		return fmt.Errorf("stderr first line does not start with %q", wantPrefix)
	}
	if err := checkMessage(lines[0], wantPrefix); err != nil {
		return err
	}
	if len(lines) == 1 {
		if requireHelp {
			return fmt.Errorf("compile error missing required help line (13.5): %q", stderr)
		}
		return nil
	}
	if help, ok := strings.CutPrefix(lines[1], "help: "); len(lines) == 2 && ok {
		if strings.TrimSpace(help) == "" {
			return fmt.Errorf("compile error has an empty help line (13.5): %q", stderr)
		}
		return nil
	}
	return fmt.Errorf("compile error wrote %d lines (expected 1 error line and at most 1 help line): %q", len(lines), stderr)
}

// checkMessage checks that a diagnostic line that starts with prefix, which ends
// with the anchor and its ":", goes on with a space and a message (13.1, 13.2).
func checkMessage(line, prefix string) error {
	if rest := strings.TrimPrefix(line, prefix); !strings.HasPrefix(rest, " ") || strings.TrimSpace(rest) == "" {
		return fmt.Errorf("no space and message after the anchor (13.1, 13.2): %q", line)
	}
	return nil
}

// checkStopDiagnostic verifies rule 13.2: exactly one stop line starting with
// wantPrefix.
func checkStopDiagnostic(stderr, wantPrefix string) error {
	lines, err := splitStderrLines(stderr)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(lines[0], wantPrefix) {
		return fmt.Errorf("stderr first line does not start with %q", wantPrefix)
	}
	if err := checkMessage(lines[0], wantPrefix); err != nil {
		return err
	}
	if len(lines) != 1 {
		return fmt.Errorf("stop wrote %d lines (expected 1 stop line): %q", len(lines), stderr)
	}
	return nil
}

// TestDiagnosticLineCount checks over a small fixed set of programs (one for
// each kind of command output) that compile errors print one error line and at
// most one help line (13.1, 13.5) and stops print one stop line (13.2).
func TestDiagnosticLineCount(t *testing.T) {
	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)

	const (
		errNoHelpSrc   = "fn main() {\n    print(missing)\n}\n"
		errWithHelpSrc = "/* block */\nfn main() {}\n"
		stopSrc        = "fn main() {\n    print(1 / 0)\n}\n"
	)

	if hasImplDir(t, "compiler", compilerDir) {
		bin := buildImpl(t, compilerDir, "chidoli")
		r := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

		t.Run("build/compile_error_no_help", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(errNoHelpSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			res := r.execCmd(dir, r.bin, "build", "a.chi", "--virtual-clock")
			if err := r.checkExecOK(res, 1, "build", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkCompileErrorDiagnostic(res.stderr, "error[E3001] a.chi:2:11:", false); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
		})

		t.Run("build/compile_error_with_help", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(errWithHelpSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			res := r.execCmd(dir, r.bin, "build", "a.chi", "--virtual-clock")
			if err := r.checkExecOK(res, 1, "build", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkCompileErrorDiagnostic(res.stderr, "error[E1006] a.chi:1:1:", true); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
		})

		t.Run("build/stop", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(stopSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			exePath, err := r.buildCompiledExe(dir, "a.chi")
			if err != nil {
				t.Fatal(err)
			}
			res := r.runCompiledExe(dir, exePath)
			if err := r.checkExecOK(res, 101, "run", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkStopDiagnostic(res.stderr, "stop[R0102] a.chi:2:13:"); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
		})

		t.Run("run/compile_error", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(errWithHelpSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			res := r.execCmd(dir, r.bin, "run", "a.chi", "--virtual-clock")
			if err := r.checkExecOK(res, 1, "run", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkCompileErrorDiagnostic(res.stderr, "error[E1006] a.chi:1:1:", true); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
		})

		t.Run("run/stop", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(stopSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			res := r.execCmd(dir, r.bin, "run", "a.chi", "--virtual-clock")
			if err := r.checkExecOK(res, 101, "run", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkStopDiagnostic(res.stderr, "stop[R0102] a.chi:2:13:"); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
		})

		t.Run("check/compile_error", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(errWithHelpSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			res := r.execCmd(dir, r.bin, "check", "a.chi")
			if err := r.checkExecOK(res, 1, "check", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkCompileErrorDiagnostic(res.stderr, "error[E1006] a.chi:1:1:", true); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
		})

		t.Run("fmt/compile_error", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(errWithHelpSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"fmt", "a.chi"}, {"fmt", "--check", "a.chi"}} {
				res := r.execCmd(dir, r.bin, args...)
				if err := r.checkExecOK(res, 1, strings.Join(args, " "), nil); err != nil {
					t.Fatal(err)
				}
				if err := checkCompileErrorDiagnostic(res.stderr, "error[E1006] a.chi:1:1:", true); err != nil {
					t.Fatal(formatFailure(err.Error(), res, nil))
				}
			}
		})
	}

	if hasImplDir(t, "interpreter", interpDir) {
		bin := buildImpl(t, interpDir, "interp")
		r := testRunner{kind: implInterp, bin: bin, timeout: processTimeout}

		t.Run("interp/stop", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(stopSrc), 0o644); err != nil {
				t.Fatal(err)
			}
			res := r.execCmd(dir, r.bin, "a.chi", "--virtual-clock")
			if err := r.checkExecOK(res, 101, "interp", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkStopDiagnostic(res.stderr, "stop[R0102] a.chi:2:13:"); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
		})
	}
}

func formatFailure(reason string, res execResult, wantStdout *string) string {
	code := fmt.Sprintf("%d", res.exitCode)
	if res.timedOut {
		code = "timeout"
	}
	msg := fmt.Sprintf("%s\n  command:   %s\n  exit code: %s\n  stderr[1]: %q",
		reason, res.cmd, code, firstLine(res.stderr))
	if isASanReport(res.stderr) {
		msg += "\n  asan report (first lines):\n" + firstLines(res.stderr, 10)
	}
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
