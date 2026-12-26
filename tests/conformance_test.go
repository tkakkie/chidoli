package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// suiteVersions lists the versions in the tree, the current one last.
var suiteVersions = []string{
	"v0.0.7",
	"v0.1.0",
}

// currentVersion is the newest version in suiteVersions. The compiler may still
// implement an older version until its conformance list names tests of this one.
func currentVersion() string { return suiteVersions[len(suiteVersions)-1] }

// versionOf gives the version of a test path, or "" if it is of no version.
func versionOf(relPath string) string {
	slash := filepath.ToSlash(relPath)
	for _, v := range suiteVersions {
		if strings.HasPrefix(slash, v+"/") || strings.Contains(slash, "/"+v+"/") {
			return v
		}
	}
	return ""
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

// processWaitDelay is how long execCmdEnv waits for stdout/stderr pipes to
// close after the first process exits before returning exec.ErrWaitDelay.
const processWaitDelay = 10 * time.Second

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

// twinRuns reports whether twin runs with at least the same failure strength as
// entry: if twin is listed in required, it always runs and fails on error; if
// neither is listed, runAll runs both with skip-on-failure. When entry is
// listed and twin is not, twin must not cover entry even with runAll, because a
// failure of an unlisted twin only skips.
func twinRuns(required map[string]bool, entry, twin string, runAll bool) bool {
	return required[twin] || (!required[entry] && runAll)
}

// currentVersionTwin returns the path of relPath's twin in currentVersion(),
// or "" if relPath has no version or is already in currentVersion().
func currentVersionTwin(relPath string) string {
	v := versionOf(relPath)
	if v == "" || v == currentVersion() {
		return ""
	}
	return currentVersion() + "/" + versionRelativePath(relPath)
}

// coveredByCurrentVersion reports whether relPath (under root) is a program of
// an older version that currentVersion() has at the same relative path with the
// same bytes (or, for a multi-module directory, the same files and bytes), and
// that twin is itself run (twinRuns(twin)).
func coveredByCurrentVersion(root, relPath string, twinRuns func(twin string) bool) (bool, error) {
	twin := currentVersionTwin(relPath)
	if twin == "" || !twinRuns(twin) {
		return false, nil
	}
	if !isMultiModuleTest(relPath) {
		oldRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
		if err != nil {
			return false, err
		}
		newRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(twin)))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return bytes.Equal(oldRaw, newRaw), nil
	}
	oldDir := filepath.Dir(filepath.Join(root, filepath.FromSlash(relPath)))
	newDir := filepath.Dir(filepath.Join(root, filepath.FromSlash(twin)))
	oldEntries, err := os.ReadDir(oldDir)
	if err != nil {
		return false, err
	}
	newEntries, err := os.ReadDir(newDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(oldEntries) != len(newEntries) {
		return false, nil
	}
	for i := range oldEntries {
		name := oldEntries[i].Name()
		if name != newEntries[i].Name() || oldEntries[i].IsDir() || newEntries[i].IsDir() {
			return false, nil
		}
		oldRaw, err := os.ReadFile(filepath.Join(oldDir, name))
		if err != nil {
			return false, err
		}
		newRaw, err := os.ReadFile(filepath.Join(newDir, name))
		if err != nil {
			return false, err
		}
		if !bytes.Equal(oldRaw, newRaw) {
			return false, nil
		}
	}
	return true, nil
}

// helpClassificationDiffers reports whether classifyHelp gives a different
// result for relPath than for twin on any expected compile error of hdr.
func helpClassificationDiffers(relPath, twin string, raw []byte, hdr testHeader) (bool, error) {
	if hdr.kind != expectCompileError {
		return false, nil
	}
	errs := hdr.errors
	if len(errs) == 0 && hdr.code != "" {
		errs = []expectedError{{file: hdr.file, code: hdr.code, line: hdr.line, column: hdr.column}}
	}
	multi := len(errs) > 1
	for _, want := range errs {
		if !helpPartialCodes[want.code] {
			continue
		}
		diagSrc := raw
		if want.file != "" {
			var err error
			diagSrc, err = os.ReadFile(filepath.FromSlash(diagFilePath(relPath, want.file)))
			if err != nil {
				return false, err
			}
		}
		if classifyHelp(relPath, diagSrc, want, multi) != classifyHelp(twin, diagSrc, want, multi) {
			return true, nil
		}
	}
	return false, nil
}

// runnerVersionMatters reports whether runTest behaves differently for relPath
// than for its currentVersion() twin.
func (r testRunner) runnerVersionMatters(relPath string, raw []byte, hdr testHeader) (bool, error) {
	twin := currentVersionTwin(relPath)
	if hdr.kind == expectCompileError {
		return helpClassificationDiffers(relPath, twin, raw, hdr)
	}
	modules, err := loadProgramModules(relPath, raw)
	if err != nil {
		return false, err
	}
	if !programDeclaresExtern(modules) {
		return false, nil
	}
	if r.kind == implCompiler {
		// runExternReplays checks the version in the head of the record.
		return r.sanitize != sanitizeAddress, nil
	}
	c1, ok1 := r.firstCall(relPath)
	c2, ok2 := r.firstCall(twin)
	return ok1 != ok2 || c1 != c2, nil
}

// It changes suiteVersions, so it is not parallel.
func TestCoveredByCurrentVersion(t *testing.T) {
	saved := suiteVersions
	prev, cur := "v0.8.0", "v0.9.0"
	suiteVersions = []string{prev, cur}
	defer func() { suiteVersions = saved }()

	write := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, content := range files {
			p := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	const prog = "// rule: 2.1\n// expect: run\nfn main() {}\n"
	cases := []struct {
		name     string
		relPath  string
		files    map[string]string
		twinRuns bool
		want     bool
	}{
		{
			name:     "identical_listed_twin",
			relPath:  prev + "/02/a.chi",
			files:    map[string]string{prev + "/02/a.chi": prog, cur + "/02/a.chi": prog},
			twinRuns: true,
			want:     true,
		},
		{
			name:     "twin_differs_one_byte",
			relPath:  prev + "/02/a.chi",
			files:    map[string]string{prev + "/02/a.chi": prog, cur + "/02/a.chi": "// rule: 2.2\n// expect: run\nfn main() {}\n"},
			twinRuns: true,
			want:     false,
		},
		{
			name:     "twin_not_listed",
			relPath:  prev + "/02/a.chi",
			files:    map[string]string{prev + "/02/a.chi": prog, cur + "/02/a.chi": prog},
			twinRuns: false,
			want:     false,
		},
		{
			name:     "no_twin",
			relPath:  prev + "/02/a.chi",
			files:    map[string]string{prev + "/02/a.chi": prog},
			twinRuns: true,
			want:     false,
		},
		{
			name:     "current_version",
			relPath:  cur + "/02/a.chi",
			files:    map[string]string{prev + "/02/a.chi": prog, cur + "/02/a.chi": prog},
			twinRuns: true,
			want:     false,
		},
		{
			name:    "multi_module_identical",
			relPath: prev + "/23/mod/main.chi",
			files: map[string]string{
				prev + "/23/mod/main.chi":   prog,
				prev + "/23/mod/helper.chi": "pub fn f() {}\n",
				cur + "/23/mod/main.chi":    prog,
				cur + "/23/mod/helper.chi":  "pub fn f() {}\n",
			},
			twinRuns: true,
			want:     true,
		},
		{
			name:    "multi_module_second_module_differs",
			relPath: prev + "/23/mod/main.chi",
			files: map[string]string{
				prev + "/23/mod/main.chi":   prog,
				prev + "/23/mod/helper.chi": "pub fn f() {}\n",
				cur + "/23/mod/main.chi":    prog,
				cur + "/23/mod/helper.chi":  "pub fn g() {}\n",
			},
			twinRuns: true,
			want:     false,
		},
		{
			name:    "multi_module_extra_file_in_twin",
			relPath: prev + "/23/mod/main.chi",
			files: map[string]string{
				prev + "/23/mod/main.chi":   prog,
				prev + "/23/mod/helper.chi": "pub fn f() {}\n",
				cur + "/23/mod/main.chi":    prog,
				cur + "/23/mod/helper.chi":  "pub fn f() {}\n",
				cur + "/23/mod/zz.chi":      "pub fn e() {}\n",
			},
			twinRuns: true,
			want:     false,
		},
		{
			name:    "multi_module_same_count_other_name",
			relPath: prev + "/23/mod/main.chi",
			files: map[string]string{
				prev + "/23/mod/main.chi": prog,
				prev + "/23/mod/a.chi":    "pub fn f() {}\n",
				cur + "/23/mod/main.chi":  prog,
				cur + "/23/mod/b.chi":     "pub fn f() {}\n",
			},
			twinRuns: true,
			want:     false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write(t, root, tc.files)
			got, err := coveredByCurrentVersion(root, tc.relPath, func(string) bool { return tc.twinRuns })
			if err != nil {
				t.Fatalf("coveredByCurrentVersion: %v", err)
			}
			if got != tc.want {
				t.Fatalf("coveredByCurrentVersion(%q) = %v, want %v", tc.relPath, got, tc.want)
			}
		})
	}
}

func TestTwinRuns(t *testing.T) {
	t.Parallel()
	const entry = "v0.8.0/02/a.chi"
	const twin = "v0.9.0/02/a.chi"
	cases := []struct {
		name     string
		required map[string]bool
		runAll   bool
		want     bool
	}{
		{"both_listed", map[string]bool{entry: true, twin: true}, false, true},
		{"both_listed_all", map[string]bool{entry: true, twin: true}, true, true},
		{"entry_listed_twin_unlisted", map[string]bool{entry: true}, false, false},
		{"entry_listed_twin_unlisted_all", map[string]bool{entry: true}, true, false},
		{"neither_listed", map[string]bool{}, false, false},
		{"neither_listed_all", map[string]bool{}, true, true},
		{"entry_unlisted_twin_listed", map[string]bool{twin: true}, false, true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := twinRuns(tc.required, entry, twin, tc.runAll); got != tc.want {
				t.Fatalf("twinRuns(%v, %q, %q, %v) = %v, want %v", tc.required, entry, twin, tc.runAll, got, tc.want)
			}
		})
	}
}

// It changes suiteVersions and helpDueEntries, so it is not parallel.
func TestRunnerVersionMatters(t *testing.T) {
	saved := suiteVersions
	prev, cur := "v0.8.0", "v0.9.0"
	suiteVersions = []string{prev, cur}
	defer func() { suiteVersions = saved }()

	parse := func(t *testing.T, src string) ([]byte, testHeader) {
		t.Helper()
		raw := []byte(src)
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("parseTestHeader: %v", issues)
		}
		return raw, hdr
	}

	extRaw, extHdr := parse(t, "// rule: 18.1\n// expect: run\nextern fn abs(x: i32) -> i32\nfn main() {}\n")
	plainRaw, plainHdr := parse(t, "// rule: 2.1\n// expect: run\nfn main() {}\n")
	e4020SameRaw, e4020SameHdr := parse(t, "// rule: 4.1\n// expect: compile-error E4020 line 3 column 1\ntype T = i32\n")

	extRel := prev + "/18/fake_ext.chi"
	extTwin := currentVersionTwin(extRel)
	diffHelpRel := prev + "/04/fake_diff_help.chi"
	helpDueEntries[diffHelpRel] = true
	defer delete(helpDueEntries, diffHelpRel)

	cases := []struct {
		name    string
		runner  testRunner
		relPath string
		raw     []byte
		hdr     testHeader
		want    bool
	}{
		{
			name:    "compiler_extern_kept",
			runner:  testRunner{kind: implCompiler, sanitize: sanitizeNone},
			relPath: extRel,
			raw:     extRaw,
			hdr:     extHdr,
			want:    true,
		},
		{
			name:    "compiler_extern_asan_left_out",
			runner:  testRunner{kind: implCompiler, sanitize: sanitizeAddress},
			relPath: extRel,
			raw:     extRaw,
			hdr:     extHdr,
			want:    false,
		},
		{
			name:    "compiler_plain_run_left_out",
			runner:  testRunner{kind: implCompiler, sanitize: sanitizeNone},
			relPath: prev + "/02/fake_plain.chi",
			raw:     plainRaw,
			hdr:     plainHdr,
			want:    false,
		},
		{
			name: "interp_extern_same_first_call_left_out",
			runner: testRunner{
				kind:       implInterp,
				firstCalls: map[string]firstExternCall{"18/fake_ext.chi": {place: "4:12"}},
			},
			relPath: extRel,
			raw:     extRaw,
			hdr:     extHdr,
			want:    false,
		},
		{
			name: "interp_extern_different_first_call_kept",
			runner: testRunner{
				kind: implInterp,
				firstCalls: map[string]firstExternCall{
					extRel:  {place: "4:12"},
					extTwin: {place: "5:12"},
				},
			},
			relPath: extRel,
			raw:     extRaw,
			hdr:     extHdr,
			want:    true,
		},
		{
			name:    "compile_error_different_help_kept",
			runner:  testRunner{kind: implCompiler},
			relPath: diffHelpRel,
			raw:     e4020SameRaw,
			hdr:     e4020SameHdr,
			want:    true,
		},
		{
			name:    "compile_error_same_help_left_out",
			runner:  testRunner{kind: implCompiler},
			relPath: prev + "/04/fake_e4020.chi",
			raw:     e4020SameRaw,
			hdr:     e4020SameHdr,
			want:    false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.runner.runnerVersionMatters(tc.relPath, tc.raw, tc.hdr)
			if err != nil {
				t.Fatalf("runnerVersionMatters: %v", err)
			}
			if got != tc.want {
				t.Fatalf("runnerVersionMatters(%q) = %v, want %v", tc.relPath, got, tc.want)
			}
		})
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
	allTests, err := discoverTests(suiteVersions...)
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
		runner.interpRecords = buildInterpRecords(t)
	}

	skipped := 0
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
		covered, err := coveredByCurrentVersion(".", relPath, func(twin string) bool {
			return twinRuns(required, relPath, twin, runAll)
		})
		if err != nil {
			t.Fatalf("checking twin of %s: %v", relPath, err)
		}
		if covered {
			keep, err := runner.runnerVersionMatters(relPath, raw, hdr)
			if err != nil {
				t.Fatalf("checking version dependence of %s: %v", relPath, err)
			}
			if !keep {
				skipped++
				continue
			}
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
	t.Logf("left out %d programs identical to a run twin in %s", skipped, currentVersion())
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
	if err := readImplDeps(cmdDir); err != nil {
		t.Fatal(err)
	}
}

func readImplDeps(cmdDir string) error {
	implRoot, err := implRootDir(cmdDir)
	if err != nil {
		return err
	}

	recordedImplDepsMu.Lock()
	defer recordedImplDepsMu.Unlock()
	if recordedImplDeps[implRoot] {
		return nil
	}

	if err := touchBuildFile("../go.mod", false); err != nil {
		return fmt.Errorf("recording build dependency ../go.mod: %w", err)
	}
	if err := touchBuildFile("../go.sum", true); err != nil {
		return fmt.Errorf("recording build dependency ../go.sum: %w", err)
	}
	if err := walkBuildDeps(implRoot); err != nil {
		return fmt.Errorf("recording build dependencies under %s: %w", implRoot, err)
	}
	recordedImplDeps[implRoot] = true
	return nil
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

// testdataLinkPath returns the absolute path to tests/testdata/<name> and opens
// it in the test process so Go's test cache invalidates when the fixture changes.
func testdataLinkPath(t *testing.T, name string) string {
	t.Helper()
	rel := filepath.Join("testdata", name)
	if err := touchBuildFile(rel, false); err != nil {
		t.Fatalf("recording testdata dependency %s: %v", rel, err)
	}
	abs, err := filepath.Abs(rel)
	if err != nil {
		t.Fatal(err)
	}
	return abs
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

// buildInterpRecords builds interp-records for replaying records of another
// version. Without the interpreter it gives an empty path; with it, a missing
// interp-records fails the test instead of leaving out those replays.
func buildInterpRecords(t *testing.T) string {
	t.Helper()
	if !hasImplDir(t, "interpreter", "../interp/cmd/interp") {
		return ""
	}
	return buildImpl(t, "../interp/cmd/interp-records", "interp-records")
}

func discoverTests(roots ...string) ([]string, error) {
	var paths []string
	for _, root := range roots {
		sections, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, sec := range sections {
			secPath := filepath.Join(root, sec.Name())
			if !sec.IsDir() {
				if filepath.Ext(sec.Name()) == ".chi" {
					return nil, fmt.Errorf("%s: test file must stand in a section directory (15.1)", filepath.ToSlash(secPath))
				}
				continue
			}
			entries, err := os.ReadDir(secPath)
			if err != nil {
				return nil, err
			}
			for _, e := range entries {
				entryPath := filepath.Join(secPath, e.Name())
				isDir := e.IsDir()
				if !isDir && e.Type()&os.ModeSymlink != 0 {
					if info, statErr := os.Stat(entryPath); statErr == nil && info.IsDir() {
						isDir = true
					}
				}
				if !isDir {
					if filepath.Ext(e.Name()) == ".chi" {
						paths = append(paths, filepath.ToSlash(entryPath))
					}
					continue
				}
				if err := validateMultiModuleDir(entryPath); err != nil {
					return nil, err
				}
				paths = append(paths, filepath.ToSlash(filepath.Join(entryPath, "main.chi")))
			}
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
		entries[fmtSectionEntryFor(v)] = true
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

// compilerCheckedVersions returns the version directories whose missing entries
// are reported for the compiler: the current version and also the newest version
// in suiteVersions that has a listed test in required.
func compilerCheckedVersions(allTests []string, required map[string]bool) map[string]bool {
	checked := map[string]bool{currentVersion(): true}
	for i := len(suiteVersions) - 1; i >= 0; i-- {
		dir := suiteVersions[i]
		for _, p := range allTests {
			if versionOf(p) == dir && required[p] {
				checked[dir] = true
				return checked
			}
		}
	}
	return checked
}

// findMissingConformance returns the test paths from allTests that the given
// implementation's conformance list should contain but does not: for the
// interpreter every run and stop test, and for the compiler every test of the
// current version and also of the newest version that has a listed test. The
// compiler implements an older version until its list names tests of the
// current one; once it does, older versions are no longer required of it.
func findMissingConformance(allTests []string, kind implKind, headerKind func(string) (expectKind, error), required map[string]bool) ([]string, error) {
	var checked map[string]bool
	if kind == implCompiler {
		checked = compilerCheckedVersions(allTests, required)
	}
	var missing []string
	for _, relPath := range allTests {
		if kind == implCompiler && !checked[versionOf(relPath)] {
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

const maxOutputBytes int64 = 64 << 20 // 64 MiB per stream

// errOutputLimit is wrapped by the error of a program that printed too much.
var errOutputLimit = errors.New("output limit exceeded")

type testRunner struct {
	kind          implKind
	bin           string
	interp        string // the interpreter that replays the records of the compiler; may be empty
	interpRecords string // interp-records, for replaying records of another version; may be empty
	cc            string
	timeout       time.Duration
	waitDelay     time.Duration // 0 means processWaitDelay
	maxOutput     int64         // 0 means maxOutputBytes per stream
	sanitize      sanitizeMode
	env           []string
	// firstCalls stands for firstExternCalls in the tests of the runner, if not nil.
	firstCalls map[string]firstExternCall
}

type execResult struct {
	cmd, stdout, stderr string
	exitCode            int
	timedOut            bool
	startErr            error
}

// skipChidoliLiteralOrComment returns the index after the string literal,
// byte literal, or line comment starting at src[i], and true. If src[i] does
// not start one, it returns (i, false).
//
// A literal ends after its closing quote on the same line (backslash escapes
// skip the next byte before a newline), or at the newline or end of src if
// unclosed (rules 2.14, 31.1, 12.6). A line comment ends at the newline or
// end of src (rule 2.2).
func skipChidoliLiteralOrComment(src []byte, i int) (int, bool) {
	if i >= len(src) {
		return i, false
	}
	switch src[i] {
	case '/':
		if i+1 < len(src) && src[i+1] == '/' {
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			return i, true
		}
	case '"', '\'':
		quote := src[i]
		i++
		for i < len(src) && src[i] != '\n' {
			c := src[i]
			i++
			if c == '\\' && i < len(src) && src[i] != '\n' {
				i++
			} else if c == quote {
				return i, true
			}
		}
		return i, true
	}
	return i, false
}

// declaresExtern reports whether src contains a standalone "extern" keyword
// token outside line comments, string literals, and byte literals (rules 2.4, 3.21, 31.1).
func declaresExtern(src []byte) bool {
	for i := 0; i < len(src); {
		if end, ok := skipChidoliLiteralOrComment(src, i); ok {
			i = end
			continue
		}
		if isIdentStart(src[i]) {
			start := i
			for i < len(src) && isIdentPart(src[i]) {
				i++
			}
			if string(src[start:i]) == "extern" {
				return true
			}
			continue
		}
		i++
	}
	return false
}

func (r testRunner) runTest(workDir, relPath string, raw []byte, hdr testHeader) error {
	baseName, err := stageTestProgram(workDir, relPath, raw)
	if err != nil {
		return err
	}
	modules, err := loadProgramModules(relPath, raw)
	if err != nil {
		return err
	}
	extern := programDeclaresExtern(modules)
	if r.kind == implInterp {
		if hdr.kind == expectCompileError {
			return nil
		}
		if extern {
			return r.runExternInterp(workDir, relPath, modules, hdr)
		}
		return r.checkRuntime(r.execCmd(workDir, r.bin, baseName, "--virtual-clock"), baseName, hdr)
	}
	if hdr.kind == expectCompileError {
		buildRes := r.execCmd(workDir, r.bin, "build", baseName, "--virtual-clock")
		if err := r.checkExecOK(buildRes, 1, "compile", nil); err != nil {
			return err
		}
		if buildRes.stdout != "" {
			return errors.New(formatFailure("expected empty stdout", buildRes, nil))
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
	return r.runExternReplays(workDir, relPath, modules, hdr)
}

type ccKind int

const (
	ccUnknown ccKind = iota
	ccClang
	ccGCC
)

func (k ccKind) String() string {
	switch k {
	case ccClang:
		return "clang"
	case ccGCC:
		return "gcc"
	default:
		return "unknown"
	}
}

// asanCCFlags returns the C compiler flags of rules 14.7 and 14.9 for the
// AddressSanitizer build of the conformance runner.
func asanCCFlags(kind ccKind, goos, goarch string) ([]string, error) {
	flags := []string{
		"-std=c11", "-O2", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off",
		"-fno-optimize-sibling-calls", "-fno-finite-loops", "-fstack-usage",
		"-fsanitize=address",
	}
	if goarch == "amd64" {
		flags = append(flags, "-mno-red-zone")
	}
	if goos == "linux" {
		flags = append(flags, "-fstack-clash-protection")
	}
	switch kind {
	case ccClang:
		if goarch == "arm64" {
			flags = append(flags, "-mno-outline")
		}
		flags = append(flags, "-mllvm", "-inline-threshold=25", "-mllvm", "-hotcoldsplit-threshold=1000000")
	case ccGCC:
		flags = append(flags, "-fno-partial-inlining", "-fno-ipa-icf")
	default:
		return nil, fmt.Errorf("unknown C compiler kind %q for AddressSanitizer flags (14.9)", kind)
	}
	return flags, nil
}

// parseCCKind recognizes Clang or GCC from the first lines of `<cc> --version`.
func parseCCKind(versionText string) ccKind {
	lines := strings.Split(versionText, "\n")
	if len(lines) > 8 {
		lines = lines[:8]
	}
	for _, line := range lines {
		if strings.Contains(strings.ToLower(line), "clang") {
			return ccClang
		}
	}
	for _, line := range lines {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "free software foundation") || strings.Contains(lower, "gcc") {
			return ccGCC
		}
	}
	return ccUnknown
}

type ccKindEntry struct {
	mu   sync.Mutex
	kind ccKind
}

// ccKindCache maps the C compiler as the runner names it to its kind. All
// runners of a process find the same program under one name.
var ccKindCache sync.Map

// detectCCKind asks the C compiler for its version until it is recognized
// once. A failure is not kept, so it stays with the test that met it.
func (r testRunner) detectCCKind(workDir, cc string) (ccKind, error) {
	v, _ := ccKindCache.LoadOrStore(cc, &ccKindEntry{})
	entry := v.(*ccKindEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.kind != ccUnknown {
		return entry.kind, nil
	}
	res := r.execCmd(workDir, cc, "--version")
	if err := r.checkExecOK(res, 0, "cc-version", nil); err != nil {
		return ccUnknown, fmt.Errorf("detecting C compiler %q: %w", cc, err)
	}
	entry.kind = parseCCKind(res.stdout)
	if entry.kind == ccUnknown {
		return ccUnknown, fmt.Errorf("unknown C compiler %q: unrecognized --version output: %q", cc, firstLines(res.stdout, 4))
	}
	return entry.kind, nil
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
		kind, err := r.detectCCKind(workDir, cc)
		if err != nil {
			return "", err
		}
		ccFlags, err := asanCCFlags(kind, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return "", err
		}
		asanExe := stem + ".asan"
		if runtime.GOOS == "windows" {
			asanExe += ".exe"
		}
		ccArgs := append(ccFlags, cFile, "-o", asanExe, "-pthread", "-lm")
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

// outputLate tells from the times alone, not from the moment the runner looks,
// whether the output pipes closed too late: after the deadline of the whole run,
// or longer than delay after the first process ended. The limit that ended first
// counts.
func outputLate(ioEnd, waitEnd time.Time, delay time.Duration, deadline time.Time) (timedOut, waitExpired bool) {
	limit := waitEnd.Add(delay)
	if deadline.Before(limit) {
		return !ioEnd.Before(deadline), false
	}
	return false, ioEnd.After(limit)
}

// waitOutput waits for both output pipes to close after the first process
// ended at waitEnd, regardless of its exit status. Go's exec.Cmd.WaitDelay only
// reports exec.ErrWaitDelay when the first process exited with status 0.
// ioEnd is set before ioDone is closed.
func waitOutput(ctx context.Context, ioDone <-chan struct{}, ioEnd *time.Time, waitEnd time.Time, delay time.Duration) (timedOut, waitExpired bool) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ioDone:
	case <-timer.C:
		waitExpired = true
	case <-ctx.Done():
		timedOut = true
	}
	select {
	case <-ioDone:
		if ioEnd.IsZero() {
			panic("the output pipes closed without a time")
		}
		deadline, _ := ctx.Deadline()
		return outputLate(*ioEnd, waitEnd, delay, deadline)
	default:
		return timedOut, waitExpired
	}
}

func readStreamLimited(r io.Reader, limit int64, cancel func()) (string, bool, error) {
	var buf bytes.Buffer
	_, err := io.Copy(&buf, io.LimitReader(r, limit))
	if err != nil {
		return buf.String(), false, err
	}
	var extra [1]byte
	n, err := r.Read(extra[:])
	if n > 0 {
		cancel()
		return buf.String(), true, nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return buf.String(), false, err
	}
	return buf.String(), false, nil
}

func (r testRunner) execCmd(dir, name string, args ...string) execResult {
	return r.execCmdEnv(dir, nil, name, args...)
}

func (r testRunner) execCmdEnv(dir string, extraEnv []string, name string, args ...string) execResult {
	timeout := r.timeout
	if timeout <= 0 {
		timeout = processTimeout
	}
	waitDelay := r.waitDelay
	if waitDelay <= 0 {
		waitDelay = processWaitDelay
	}
	maxOut := r.maxOutput
	if maxOut <= 0 {
		maxOut = maxOutputBytes
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	res := execResult{cmd: strings.TrimSpace(filepath.Base(name) + " " + strings.Join(args, " "))}

	outR, outW, err := os.Pipe()
	if err != nil {
		res.exitCode, res.startErr = -1, err
		return res
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		res.exitCode, res.startErr = -1, err
		return res
	}

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	// Start the command in its own process group so a timeout or post-Wait
	// cleanup ends the whole group, including children that hold stdout or
	// stderr open. Because commands run in groups of their own, an interrupt
	// from the terminal does not reach them.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil || cmd.Process.Pid <= 0 {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	env := append([]string{}, os.Environ()...)
	env = append(env, r.env...)
	env = append(env, extraEnv...)
	cmd.Env = append(env, "XDG_CACHE_HOME="+cacheHome, "GOTRACEBACK=single")
	cmd.Stdout, cmd.Stderr = outW, errW
	// The pipes are read below, so this only ends a first process that is still
	// there after cmd.Cancel, for example in another process group.
	cmd.WaitDelay = waitDelay

	if err := cmd.Start(); err != nil {
		_ = outW.Close()
		_ = errW.Close()
		_ = outR.Close()
		_ = errR.Close()
		res.exitCode, res.startErr = -1, err
		return res
	}
	_ = outW.Close()
	_ = errW.Close()

	var stdout, stderr string
	var outExceeded, errExceeded bool
	var outCopyErr, errCopyErr error
	var ioEnd time.Time
	ioDone := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			stdout, outExceeded, outCopyErr = readStreamLimited(outR, maxOut, cancel)
		}()
		go func() {
			defer wg.Done()
			stderr, errExceeded, errCopyErr = readStreamLimited(errR, maxOut, cancel)
		}()
		wg.Wait()
		ioEnd = time.Now()
		close(ioDone)
	}()

	waitErr := cmd.Wait()
	waitEnd := time.Now()
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	waitExpired := false
	if !timedOut {
		timedOut, waitExpired = waitOutput(ctx, ioDone, &ioEnd, waitEnd, waitDelay)
	}
	if cmd.Process != nil && cmd.Process.Pid > 0 {
		// Whatever is left of the group; ESRCH if nothing is.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if timedOut {
		// What the group wrote before it was killed is still in the pipes.
		select {
		case <-ioDone:
		case <-time.After(waitDelay):
		}
	}
	// Closing the read ends unblocks the copying goroutines if a child still
	// holds a pipe open (for example after escaping the process group).
	_ = outR.Close()
	_ = errR.Close()
	<-ioDone

	res.stdout, res.stderr = stdout, stderr
	switch {
	case outExceeded:
		res.exitCode, res.startErr = -1, fmt.Errorf("%w: stdout has more than %d bytes", errOutputLimit, maxOut)
	case errExceeded:
		res.exitCode, res.startErr = -1, fmt.Errorf("%w: stderr has more than %d bytes", errOutputLimit, maxOut)
	case timedOut:
		res.timedOut, res.exitCode = true, -1
	case waitExpired:
		res.exitCode, res.startErr = -1, exec.ErrWaitDelay
	case outCopyErr != nil:
		res.exitCode, res.startErr = -1, fmt.Errorf("reading stdout: %w", outCopyErr)
	case errCopyErr != nil:
		res.exitCode, res.startErr = -1, fmt.Errorf("reading stderr: %w", errCopyErr)
	case waitErr != nil:
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.exitCode = exitErr.ExitCode()
		} else {
			res.exitCode, res.startErr = -1, waitErr
		}
	}
	return res
}

func (r testRunner) checkExecOK(res execResult, wantCode int, phase string, wantOut *string) error {
	switch {
	case res.timedOut:
		return errors.New(formatFailure(fmt.Sprintf("%s timed out after %s", phase, r.timeout), res, wantOut))
	case errors.Is(res.startErr, exec.ErrWaitDelay):
		return errors.New(formatFailure(phase+": a child held the output open after the command ended", res, wantOut))
	case errors.Is(res.startErr, errOutputLimit):
		return errors.New(formatFailure(fmt.Sprintf("%s: %v", phase, res.startErr), res, wantOut))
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
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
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
		wantPath := expectedDiagPath(baseName, hdr.file)
		wantPrefix := fmt.Sprintf("stop[%s] %s:%d:%d:", hdr.code, wantPath, hdr.line, hdr.column)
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

// checkCompileErrorDiagnostics verifies rules 13.1, 13.5, 15.3, and 17.3:
// standard error without its optional single "help: " line per diagnostic has
// exactly one error line for each expected error in order, and then exactly
// "more errors: <n>" if hdr.moreErrors > 0.
func checkCompileErrorDiagnostics(stderr, baseName string, hdr testHeader) error {
	return checkCompileErrorDiagnosticsForPath(stderr, baseName, "", hdr)
}

func checkCompileErrorDiagnosticsForPath(stderr, baseName, relPath string, hdr testHeader) error {
	return checkCompileErrorDiagnosticsWithHelp(stderr, baseName, relPath, hdr, false, helpDueEntries, helpNotDueEntries)
}

func checkCompileErrorDiagnosticsWithHelp(stderr, baseName, relPath string, hdr testHeader, exactHelpKey bool, due, notDue map[string]bool) error {
	lines, err := splitStderrLines(stderr)
	if err != nil {
		return err
	}
	errs := hdr.errors
	if len(errs) == 0 && hdr.code != "" {
		errs = []expectedError{{file: hdr.file, code: hdr.code, line: hdr.line, column: hdr.column}}
	}
	if len(errs) == 0 {
		return errors.New("test header has no expected compile errors")
	}

	srcByFile := make(map[string][]byte)
	loadDiagSrc := func(want expectedError) ([]byte, error) {
		if relPath == "" || !helpPartialCodes[want.code] {
			return nil, nil
		}
		p := diagFilePath(relPath, want.file)
		if s, ok := srcByFile[p]; ok {
			return s, nil
		}
		// A test of the runner can name a program that does not exist.
		s, readErr := os.ReadFile(filepath.FromSlash(p))
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return nil, readErr
		}
		srcByFile[p] = s
		return s, nil
	}

	idx := 0
	for i, want := range errs {
		wantPath := expectedDiagPath(baseName, want.file)
		wantPrefix := fmt.Sprintf("error[%s] %s:%d:%d:", want.code, wantPath, want.line, want.column)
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
		src, err := loadDiagSrc(want)
		if err != nil {
			return err
		}
		status := classifyHelpWithMaps(relPath, src, want, len(errs) > 1 || exactHelpKey, due, notDue)
		if src != nil && status == helpUnclassified {
			return fmt.Errorf("compile error %d (%s at %s:%d:%d) is not classified for 13.5 help requirement", i+1, want.code, diagFilePath(relPath, want.file), want.line, want.column)
		}
		if idx < len(lines) && strings.HasPrefix(lines[idx], "help: ") {
			help := strings.TrimPrefix(lines[idx], "help: ")
			if strings.TrimSpace(help) == "" {
				return fmt.Errorf("compile error %d has an empty help line (13.5): %q", i+1, stderr)
			}
			idx++
		} else if status == helpDue {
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
			if res.stdout != "" {
				t.Fatal(formatFailure("expected empty stdout", res, nil))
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
