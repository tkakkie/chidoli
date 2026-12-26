package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

const (
	defaultRandomSeed  uint64 = 1
	defaultRandomCount        = 20
)

type randomConfig struct {
	seed     uint64
	count    int
	only     int
	hasOnly  bool
	sanitize sanitizeMode
}

func parseRandomConfig() (randomConfig, error) {
	cfg := randomConfig{seed: defaultRandomSeed, count: defaultRandomCount}
	if v := os.Getenv("CHIDOLI_RANDOM_SEED"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return cfg, fmt.Errorf("invalid CHIDOLI_RANDOM_SEED=%q: want non-negative integer", v)
		}
		cfg.seed = n
	}
	if v := os.Getenv("CHIDOLI_RANDOM_COUNT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return cfg, fmt.Errorf("invalid CHIDOLI_RANDOM_COUNT=%q: want integer >= 1", v)
		}
		cfg.count = n
	}
	if v := os.Getenv("CHIDOLI_RANDOM_ONLY"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return cfg, fmt.Errorf("invalid CHIDOLI_RANDOM_ONLY=%q: want non-negative integer", v)
		}
		cfg.only, cfg.hasOnly = n, true
	}
	san, err := parseSanitizeEnv()
	if err != nil {
		return cfg, err
	}
	cfg.sanitize = san
	return cfg, nil
}

// validStopCodes lists all stop codes defined in rule 11.2.
var validStopCodes = map[string]bool{
	"R0101": true, "R0102": true, "R0103": true, "R0104": true,
	"R0201": true, "R0301": true, "R0401": true,
	"R0501": true, "R0502": true, "R0503": true, "R0504": true, "R0505": true,
	"R0506": true, "R0507": true, "R0508": true,
}

var (
	stopPrefixRe    = regexp.MustCompile(`^stop\[(R[0-9]{4})\] `)
	stopLocMsgRe    = regexp.MustCompile(`^[1-9][0-9]*:[1-9][0-9]*: .+$`)
	siblingCallRe   = regexp.MustCompile(`fn0\(mut (v[0-9]+)\.f0, (v[0-9]+)\.f1,`)
	mixedFnDeclRe   = regexp.MustCompile(`^fn (fn[0-9]+)\(([^)]+)\)`)
	mixedCallExprRe = regexp.MustCompile(`(wrapping_add|wrapping_sub|select\(| \^ | \+ | - | \* )`)
	posInfExprRe    = regexp.MustCompile(`(?:^|[^-0-9.])1\.0 / 0\.0(?:[^0-9eE.]|$)`)
	filledCallRe    = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])filled\(`)
	soaArrRe        = regexp.MustCompile(`\bsoa \[[0-9A-Za-z_]+\]`)
	soaSliceRe      = regexp.MustCompile(`\bsoa \[\]`)
	soaSliceAllocRe = regexp.MustCompile(`\bsoa \[\]([A-Za-z_][A-Za-z0-9_]*)\s*=\s*alloc_(?:zeroed|filled)\([^,]+,\s*([0-9]+)`)
	soaZeroLenRe    = regexp.MustCompile(`\bsoa \[0\]|:\s*soa \[\][A-Za-z0-9_]+\s*=\s*alloc_(?:zeroed|filled)\([^,]+,\s*0\b`)
	soaVarDeclRe    = regexp.MustCompile(`(?:(?:let|var)\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*soa \[|([a-zA-Z_][a-zA-Z0-9_]*):\s*(?:(?:ref|mut)\s+)?soa \[)`)
	u8PrefixAllocRe = regexp.MustCompile(`:\s*\[\]u8\s*=\s*alloc_zeroed\([^,]+,\s*([1-9][0-9]*)\)`)
	vecVarDeclRe    = regexp.MustCompile(`(?:(?:let|var)\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*Vec[234]\b|([a-zA-Z_][a-zA-Z0-9_]*):\s*(?:(?:ref|mut)\s+)?Vec[234]\s*(?:[,)]|$))`)
	dotCallRe       = regexp.MustCompile(`\bdot\(`)
	crossCallRe     = regexp.MustCompile(`\bcross\(`)
	sqrtCallRe      = regexp.MustCompile(`\bsqrt\(`)
	swizzleSuffixRe = regexp.MustCompile(`\.([xyzw]{2,4})\b`)
	stopLineColRe   = regexp.MustCompile(`^stop\[R[0-9]{4}\] [^:]+:([1-9][0-9]*):([1-9][0-9]*):`)
)

// validateRandomRun checks that a single execution of a generated program
// ended cleanly (exit 0, empty stderr) or stopped with exactly one valid 13.2
// stop line for fileName (exit 101) carrying a rule 11.2 stop code.
// It returns the parsed stop code (empty on exit 0).
func validateRandomRun(impl string, res execResult, fileName string) (string, error) {
	return validateRandomRunFiles(impl, res, fileName)
}

// validateRandomRunFiles is like validateRandomRun, accepting a 13.2 stop line
// naming any of allowedFiles (for multi-module programs, 23.15).
func validateRandomRunFiles(impl string, res execResult, allowedFiles ...string) (string, error) {
	if isASanReport(res.stderr) {
		return "", fmt.Errorf("%s: AddressSanitizer report (exit=%d):\n%s", impl, res.exitCode, firstLines(res.stderr, 10))
	}
	if res.timedOut {
		return "", fmt.Errorf("%s: timed out", impl)
	}
	if res.startErr != nil {
		return "", fmt.Errorf("%s: did not run to its end: %v", impl, res.startErr)
	}
	switch res.exitCode {
	case 0:
		if res.stderr != "" {
			return "", fmt.Errorf("%s: exit 0 with non-empty stderr: %q", impl, res.stderr)
		}
		return "", nil
	case 101:
		lines, err := splitStderrLines(res.stderr)
		if err != nil {
			return "", fmt.Errorf("%s: exit 101 with invalid stderr: %v", impl, err)
		}
		if len(lines) != 1 {
			return "", fmt.Errorf("%s: exit 101 wrote %d stderr lines (want 1 stop line): %q", impl, len(lines), res.stderr)
		}
		m := stopPrefixRe.FindStringSubmatchIndex(lines[0])
		if m == nil {
			return "", fmt.Errorf("%s: exit 101 stderr is not a valid 13.2 stop line for %q: %q", impl, strings.Join(allowedFiles, ", "), lines[0])
		}
		code := lines[0][m[2]:m[3]]
		if !validStopCodes[code] {
			return "", fmt.Errorf("%s: exit 101 stderr has unknown stop code %q (rule 11.2): %q", impl, code, lines[0])
		}
		rest := lines[0][m[1]:]
		matched := false
		for _, fn := range allowedFiles {
			if afterFile, ok := strings.CutPrefix(rest, fn+":"); ok && stopLocMsgRe.MatchString(afterFile) {
				matched = true
				break
			}
		}
		if !matched {
			return "", fmt.Errorf("%s: exit 101 stderr is not a valid 13.2 stop line for %q: %q", impl, strings.Join(allowedFiles, ", "), lines[0])
		}
		return code, nil
	default:
		return "", fmt.Errorf("%s: unexpected exit code %d (want 0 or 101), stderr[1]=%q", impl, res.exitCode, firstLine(res.stderr))
	}
}

// normalizeStderrFirstLine keeps stop[CODE] path:line:col: (rule 12.5 allows
// the message text after the column to differ between compiler and interpreter).
func normalizeStderrFirstLine(stderr string) string {
	line := firstLine(stderr)
	if !strings.HasPrefix(line, "stop[") {
		return line
	}
	for i, colons := 0, 0; i < len(line); i++ {
		if line[i] == ':' {
			colons++
			if colons == 3 {
				return line[:i+1]
			}
		}
	}
	return line
}

func TestRandomDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping random differential tests in -short mode")
	}
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)

	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: cfg.sanitize}
	interpRunner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}
	ver := compilerVersion(t)

	indices := []int{cfg.only}
	if !cfg.hasOnly {
		indices = make([]int, cfg.count)
		for i := range indices {
			indices[i] = i
		}
	}
	// The programs of random_checks_test.go reach checks of 12.10 that a compiler
	// may leave out or must keep (15.7): one per index, and at least one for
	// every required case.
	checks := indices
	if !cfg.hasOnly {
		checks = make([]int, checksProgramCount(cfg.count))
		for i := range checks {
			checks[i] = i
		}
	}
	// Two-module programs with generics and maps run on every fourth index
	// (or on the single index named by CHIDOLI_RANDOM_ONLY) so nightly runs stay fast.
	mods := indices
	if !cfg.hasOnly {
		mods = nil
		for _, idx := range indices {
			if idx%4 == 0 {
				mods = append(mods, idx)
			}
		}
	}
	for _, kind := range []string{"idx", "checks", "mod"} {
		for _, idx := range map[string][]int{"idx": indices, "checks": checks, "mod": mods}[kind] {
			t.Run(fmt.Sprintf("seed_%d/%s_%d", cfg.seed, kind, idx), func(t *testing.T) {
				t.Parallel()
				switch kind {
				case "mod":
					p := generateRandomModuleProgram(cfg.seed, idx)
					runRandomDifferentialFiles(t, cfg, compRunner, interpRunner, idx,
						map[string]string{"main.chi": p.mainSrc, p.modFile: p.modSrc},
						"main.chi", []string{"main.chi", p.modFile})
				case "checks":
					src, fileName := generateChecksProgram(cfg.seed, idx), fmt.Sprintf("checks_%d.chi", idx)
					runRandomDifferential(t, cfg, compRunner, interpRunner, idx, src, fileName)
				default:
					src, fileName := generateRandomProgramForVersion(cfg.seed, idx, ver), fmt.Sprintf("rand_%d.chi", idx)
					runRandomDifferential(t, cfg, compRunner, interpRunner, idx, src, fileName)
				}
			})
		}
	}
}

// runRandomDifferential builds and runs one generated program with the
// compiler and the interpreter and compares them (rule 12.5).
func runRandomDifferential(t *testing.T, cfg randomConfig, compRunner, interpRunner testRunner, idx int, src, fileName string) {
	runRandomDifferentialFiles(t, cfg, compRunner, interpRunner, idx,
		map[string]string{fileName: src}, fileName, []string{fileName})
}

func formatProgramFiles(files map[string]string, fileOrder []string) string {
	if len(fileOrder) == 1 {
		return files[fileOrder[0]]
	}
	var b strings.Builder
	for i, fn := range fileOrder {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "--- %s ---\n%s", fn, files[fn])
	}
	return b.String()
}

// runRandomDifferentialFiles builds and runs a single- or multi-file generated
// program with the compiler and the interpreter and compares them (12.5, 23.15).
func runRandomDifferentialFiles(t *testing.T, cfg randomConfig, compRunner, interpRunner testRunner, idx int, files map[string]string, mainFile string, fileOrder []string) {
	workDir := t.TempDir()
	for _, fn := range fileOrder {
		if err := os.WriteFile(filepath.Join(workDir, fn), []byte(files[fn]), 0o644); err != nil {
			t.Fatalf("writing %s: %v", fn, err)
		}
	}
	repro := fmt.Sprintf("CC=%q CHIDOLI_SANITIZE=%q CHIDOLI_RANDOM_SEED=%d CHIDOLI_RANDOM_ONLY=%d go test -v -run %q ./tests/",
		os.Getenv("CC"), os.Getenv("CHIDOLI_SANITIZE"), cfg.seed, idx, t.Name())
	if len(fileOrder) == 1 {
		wantChecks, err := predictChecks(files[mainFile], mainFile)
		if err != nil {
			t.Fatalf("predictChecks (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
				cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
		}
		chkRes := compRunner.execCmd(workDir, compRunner.bin, "check", "--checks", mainFile)
		if err := compRunner.checkExecOK(chkRes, 0, "check --checks", nil); err != nil {
			t.Fatalf("check --checks (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
				cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
		}
		if chkRes.stderr != "" {
			t.Fatalf("check --checks stderr (seed=%d, index=%d)\nreproduce: %s\n%q\nprogram:\n%s",
				cfg.seed, idx, repro, chkRes.stderr, formatProgramFiles(files, fileOrder))
		}
		if err := compareChecksOutput(chkRes.stdout, wantChecks); err != nil {
			t.Fatalf("check --checks mismatch (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
				cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
		}
	}
	exePath, err := compRunner.buildCompiledExe(workDir, mainFile)
	if err != nil {
		t.Fatalf("compiler rejected generated program (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
			cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
	}
	cRes := compRunner.runCompiledExe(workDir, exePath)
	iRes := interpRunner.execCmd(workDir, interpRunner.bin, mainFile, "--virtual-clock")
	if _, err := validateRandomRunFiles("compiler", cRes, fileOrder...); err != nil {
		t.Fatalf("invalid run (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
			cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
	}
	if _, err := validateRandomRunFiles("interp", iRes, fileOrder...); err != nil {
		t.Fatalf("invalid run (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
			cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
	}
	if cRes.exitCode != iRes.exitCode || cRes.stdout != iRes.stdout ||
		normalizeStderrFirstLine(cRes.stderr) != normalizeStderrFirstLine(iRes.stderr) {
		t.Fatalf("mismatch (seed=%d, index=%d)\nreproduce: %s\ncompiler: exit=%d stderr[1]=%q\ninterp:   exit=%d stderr[1]=%q\nstdout diff (want=interp, got=compiler):\n%s\nprogram:\n%s",
			cfg.seed, idx, repro, cRes.exitCode, firstLine(cRes.stderr),
			iRes.exitCode, firstLine(iRes.stderr), diffOutput(iRes.stdout, cRes.stdout), formatProgramFiles(files, fileOrder))
	}
}

func TestRandomConfigValidation(t *testing.T) {
	for _, k := range []string{"CHIDOLI_RANDOM_SEED", "CHIDOLI_RANDOM_COUNT", "CHIDOLI_RANDOM_ONLY", "CHIDOLI_SANITIZE"} {
		t.Setenv(k, "")
	}
	if cfg, err := parseRandomConfig(); err != nil || cfg.seed != defaultRandomSeed || cfg.count != defaultRandomCount || cfg.hasOnly || cfg.sanitize != sanitizeNone {
		t.Fatalf("defaults: got (%+v, %v)", cfg, err)
	}
	for _, tc := range []struct{ k, v string }{
		{"CHIDOLI_RANDOM_SEED", "-1"}, {"CHIDOLI_RANDOM_SEED", "abc"},
		{"CHIDOLI_RANDOM_COUNT", "0"}, {"CHIDOLI_RANDOM_COUNT", "-5"},
		{"CHIDOLI_RANDOM_ONLY", "-1"}, {"CHIDOLI_RANDOM_ONLY", "x"},
		{"CHIDOLI_SANITIZE", "yes"},
	} {
		t.Run(tc.k+"="+tc.v, func(t *testing.T) {
			t.Setenv(tc.k, tc.v)
			if _, err := parseRandomConfig(); err == nil {
				t.Fatalf("expected error for %s=%q", tc.k, tc.v)
			}
		})
	}
}

func TestRandomGeneratorProperties(t *testing.T) {
	for i := 0; i < 10; i++ {
		if generateRandomProgram(42, i) != generateRandomProgram(42, i) {
			t.Fatalf("non-deterministic output for seed=42 index=%d", i)
		}
	}
	if generateRandomProgram(1, 0) == generateRandomProgram(1, 1) {
		t.Fatal("expected distinct programs for different indices")
	}

	const sampleN = 300
	required := []string{
		"i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f32", "f64", "bool",
		" + ", " - ", " * ", " / ", " % ", " & ", " | ", " ^ ", " << ", " >> ",
		" == ", " != ", " < ", " <= ", " > ", " >= ", " and ", " or ", "not ", "~",
		"wrapping_add(", "wrapping_sub(", "wrapping_mul(", "wrapping_neg(", "wrapping_shl(",
		"struct ", "[2][g_len]", "copy(", "zeroed()", "select(", ".len",
		"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=",
		"if ", "} else if ", "} else {", "for ", " in 0..", "for {", "break", "continue",
		"fn f0(", "-> ", "let g_len: i64 = g_base + 1", "print(",
		"-128", "127", "255", "-32768", "65535", "-2147483648", "4294967295",
		"-9223372036854775808", "18446744073709551615",
		"0.0 / 0.0", "-1.0 / 0.0", "-0.0",
		"arena ", "alloc_zeroed(", "alloc_filled(", "alloc_list(",
		"append(", "clear(", "copy_string(", "is_utf8(",
		"ref ", "mut ", "ref [][g_len]", "List[", "[]", ": str ", `\u{`, `""`, // ": str ", not "struct"
	}
	requiredWhole := []struct {
		name string
		re   *regexp.Regexp
	}{
		{"1.0 / 0.0", posInfExprRe},
		{"filled(", filledCallRe},
	}
	seen := make([]bool, len(required))
	seenWhole := make([]bool, len(requiredWhole))
	progs := make([]string, sampleN)
	stats := make([]genStats, sampleN)
	var totStmts, totFuncs, totStructs, totGlobals, maxNest, structProgs int
	var siblingFieldCalls, mixedModeCalls int
	var totCov genCoverage
	var totV005 emittedV005
	minStmts, maxStmts := 1<<30, 0
	for i := 0; i < sampleN; i++ {
		var st genStats
		progs[i], st = generateRandomProgramWithStats(1, i)
		stats[i] = st
		totCov.add(st.cov)
		totV005.add(countEmittedV005(progs[i]))
		for j, tok := range required {
			if !seen[j] && strings.Contains(progs[i], tok) {
				seen[j] = true
			}
		}
		for j, req := range requiredWhole {
			if !seenWhole[j] && req.re.MatchString(progs[i]) {
				seenWhole[j] = true
			}
		}
		if hasSiblingFieldCall(progs[i]) {
			siblingFieldCalls++
		}
		if hasMixedModeExprCall(progs[i]) {
			mixedModeCalls++
		}
		if i%8 != 0 {
			structProgs++
			st, fn, sr, gl, nest := measureProgramVariety(progs[i])
			totStmts += st
			totFuncs += fn
			totStructs += sr
			totGlobals += gl
			if st < minStmts {
				minStmts = st
			}
			if st > maxStmts {
				maxStmts = st
			}
			if nest > maxNest {
				maxNest = nest
			}
		}
	}
	t.Logf("structured variety over %d programs: stmts=%d..%d (avg %.1f), funcs avg %.1f, structs avg %.1f, globals avg %.1f, max nesting=%d",
		structProgs, minStmts, maxStmts, float64(totStmts)/float64(structProgs),
		float64(totFuncs)/float64(structProgs), float64(totStructs)/float64(structProgs),
		float64(totGlobals)/float64(structProgs), maxNest)
	for j, tok := range required {
		if !seen[j] {
			t.Errorf("construct %q never appeared in %d programs", tok, sampleN)
		}
	}
	for j, req := range requiredWhole {
		if !seenWhole[j] {
			t.Errorf("whole expression %q never appeared in %d programs", req.name, sampleN)
		}
	}
	v005Items := totV005.items()
	var v005Summary []string
	for _, it := range v005Items {
		v005Summary = append(v005Summary, fmt.Sprintf("%s=%d", it.name, it.count))
		if it.count == 0 {
			t.Errorf("emitted construct %s never appeared in %d programs", it.name, sampleN)
		}
	}
	t.Logf("emitted v0.0.5 coverage over %d programs: %s", sampleN, strings.Join(v005Summary, ", "))
	if siblingFieldCalls == 0 {
		t.Errorf("sibling-field borrow call (mut v.f0 alongside v.f1) never appeared in %d programs", sampleN)
	}
	if mixedModeCalls == 0 {
		t.Errorf("mixed mut/ref/value call with expression value argument never appeared in %d programs", sampleN)
	}
	var covSummary []string
	for k, name := range covNames {
		covSummary = append(covSummary, fmt.Sprintf("%s=%d", name, totCov[k]))
		if totCov[k] == 0 {
			t.Errorf("generator never emitted %s in %d programs", name, sampleN)
		}
	}
	t.Logf("generator coverage over %d programs: %s", sampleN, strings.Join(covSummary, ", "))
	if testing.Short() {
		return
	}
	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)
	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout}
	runner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}

	stopCodes := []string{"R0101", "R0102", "R0103", "R0104", "R0201", "R0301", "R0401", "R0501", "R0502", "R0503", "R0504", "R0505", "R0506"}
	stopCodeIndex := make(map[string]int, len(stopCodes))
	for k, code := range stopCodes {
		stopCodeIndex[code] = k
	}
	type poolStopCheck struct {
		cov  covKind
		code string
	}
	poolStopChecks := []poolStopCheck{
		{covPoolStopFull, "R0506"},
		{covPoolStopHandleAt, "R0201"},
		{covPoolStopRowsOOB, "R0201"},
		{covPoolStopNegCap, "R0501"},
		{covPoolStopNoFit, "R0503"},
		{covSoaStopNoFit, "R0503"},
		{covSoaStopBounds, "R0201"},
	}
	var stops atomic.Int64
	var recFinVerified atomic.Int64
	var colBoundsStops atomic.Int64
	stopKinds := make([]atomic.Int64, len(stopCodes))
	poolStopReached := make([]atomic.Int64, len(poolStopChecks))
	t.Run("stop_share", func(t *testing.T) {
		for i := 0; i < sampleN; i++ {
			i := i
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				fn := fmt.Sprintf("p_%d.chi", i)
				if err := os.WriteFile(filepath.Join(dir, fn), []byte(progs[i]), 0o644); err != nil {
					t.Fatal(err)
				}
				checkRes := compRunner.execCmd(dir, compBin, "check", fn)
				if err := compRunner.checkExecOK(checkRes, 0, "check", nil); err != nil {
					t.Fatalf("compiler rejected generated program (seed=1, index=%d): %v\nprogram:\n%s", i, err, progs[i])
				}
				if checkRes.stderr != "" {
					t.Fatalf("compiler check wrote stderr (seed=1, index=%d): %q\nprogram:\n%s", i, checkRes.stderr, progs[i])
				}
				fmtRes := compRunner.execCmd(dir, compBin, "fmt", "--check", fn)
				if err := checkCleanSuccess(compRunner, fmtRes, "fmt --check"); err != nil {
					t.Fatalf("non-canonical layout (seed=1, index=%d): %v\nprogram:\n%s", i, err, progs[i])
				}
				res := runner.execCmd(dir, interpBin, fn, "--virtual-clock")
				code, err := validateRandomRun("interp", res, fn)
				if err != nil {
					t.Fatalf("seed=1 index=%d: %v\nprogram:\n%s", i, err, progs[i])
				}
				if code != "" {
					stops.Add(1)
					if k, ok := stopCodeIndex[code]; ok {
						stopKinds[k].Add(1)
					}
					if code == "R0201" && isColumnBoundsStop(progs[i], res.stderr) {
						colBoundsStops.Add(1)
					}
				}
				// The marker shows that the call was reached, also in a program that
				// stops later.
				if stats[i].cov[covRecFinite] > 0 {
					_, rest, reached := strings.Cut("\n"+res.stdout, "\n"+recFinMarker+"\n")
					switch {
					case !reached && code == "":
						t.Errorf("seed=1 index=%d: the finite recursion was not reached\nprogram:\n%s", i, progs[i])
					case reached && !strings.HasPrefix(rest, fmt.Sprintf("%d\n", stats[i].recFinWant)):
						t.Errorf("seed=1 index=%d: finite recursion did not give %d\nstdout:\n%s\nprogram:\n%s",
							i, stats[i].recFinWant, res.stdout, progs[i])
					case reached:
						recFinVerified.Add(1)
					}
				}
				builtPoolStop := -1
				for j, ps := range poolStopChecks {
					if stats[i].cov[ps.cov] > 0 {
						builtPoolStop = j
						break
					}
				}
				if builtPoolStop >= 0 {
					ps := poolStopChecks[builtPoolStop]
					wantLine, wantCol := stats[i].wantStopLine, stats[i].wantStopCol
					gotLine, gotCol, hasLoc := parseStopLineCol(res.stderr)
					if wantLine == 0 || wantCol == 0 {
						t.Errorf("seed=1 index=%d: generator did not record stop location for %s (%s)\nprogram:\n%s",
							i, covNames[ps.cov], ps.code, progs[i])
					} else if code != ps.code || !hasLoc || gotLine != wantLine || gotCol != wantCol {
						t.Errorf("seed=1 index=%d: built to reach %s (%s at %d:%d), got stop %q at %d:%d (stderr=%q)\nprogram:\n%s",
							i, covNames[ps.cov], ps.code, wantLine, wantCol, code, gotLine, gotCol, firstLine(res.stderr), progs[i])
					} else {
						poolStopReached[builtPoolStop].Add(1)
					}
				} else if stats[i].cov[covPoolStructDecl] > 0 {
					if code == "R0501" || code == "R0502" || code == "R0503" || code == "R0506" {
						t.Errorf("seed=1 index=%d: non-hazard pool setup stopped unexpectedly with %s\nprogram:\n%s",
							i, code, progs[i])
					}
				} else if stats[i].cov[covSoaExactArena] > 0 && code == "R0503" {
					t.Errorf("seed=1 index=%d: exact-size column arena stopped unexpectedly with R0503\nprogram:\n%s",
						i, progs[i])
				}
			})
		}
	})
	share := float64(stops.Load()) / float64(sampleN)
	var stopParts []string
	for k, code := range stopCodes {
		stopParts = append(stopParts, fmt.Sprintf("%s=%d", code, stopKinds[k].Load()))
	}
	t.Logf("stop share over %d programs: %d/%d (%.1f%%) [%s]",
		sampleN, stops.Load(), sampleN, share*100, strings.Join(stopParts, " "))
	var poolStopParts []string
	for j, ps := range poolStopChecks {
		n := poolStopReached[j].Load()
		poolStopParts = append(poolStopParts, fmt.Sprintf("%s=%d", covNames[ps.cov], n))
		if n == 0 {
			t.Errorf("pool stop %s (%s) never reached in %d programs", covNames[ps.cov], ps.code, sampleN)
		}
	}
	t.Logf("pool stops reached over %d programs: %s", sampleN, strings.Join(poolStopParts, ", "))
	t.Logf("column bounds stops reached over %d programs: %d", sampleN, colBoundsStops.Load())
	if colBoundsStops.Load() == 0 {
		t.Errorf("stop at a bounds check of a column (R0201) never triggered in %d programs", sampleN)
	}
	if recFinVerified.Load() == 0 {
		t.Errorf("finite recursion result never verified in %d programs", sampleN)
	}
	if share < 0.15 || share > 0.40 {
		t.Fatalf("stop share %.1f%% out of [15%%, 40%%]", share*100)
	}
	for k, code := range stopCodes {
		if stopKinds[k].Load() == 0 {
			t.Errorf("stop code %s never triggered in %d programs", code, sampleN)
		}
	}
}

func measureProgramVariety(src string) (stmts, funcs, structs, globals, maxNest int) {
	inFn := false
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "struct "):
			structs++
		case strings.HasPrefix(line, "let "):
			globals++
		case strings.HasPrefix(line, "fn "):
			funcs++
			inFn = true
		case line == "}":
			inFn = false
		case inFn && !strings.HasPrefix(trim, "}"):
			stmts++
			indent := (len(line) - len(strings.TrimLeft(line, " "))) / 4
			if indent > maxNest {
				maxNest = indent
			}
		}
	}
	return stmts, funcs, structs, globals, maxNest
}

func hasSiblingFieldCall(src string) bool {
	for _, m := range siblingCallRe.FindAllStringSubmatch(src, -1) {
		if m[1] == m[2] {
			return true
		}
	}
	return false
}

func extractCallArgs(s string) ([]string, bool) {
	src := []byte(s)
	var args []string
	depth := 0
	start := 0
	for i := 0; i < len(src); {
		if end, ok := skipChidoliLiteralOrComment(src, i); ok {
			i = end
			continue
		}
		switch src[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				if src[i] != ')' {
					return nil, false
				}
				tail := strings.TrimSpace(s[start:i])
				if tail != "" || len(args) > 0 {
					args = append(args, tail)
				}
				return args, true
			}
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
		i++
	}
	return nil, false
}

func isIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func hasMixedModeExprCall(src string) bool {
	mixedFns := map[string][]int{}
	lines := strings.Split(src, "\n")
	for _, line := range lines {
		m := mixedFnDeclRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var hasMut, hasRef bool
		var valPositions []int
		for i, p := range strings.Split(m[2], ",") {
			p = strings.TrimSpace(p)
			_, typ, ok := strings.Cut(p, ":")
			if !ok {
				continue
			}
			typ = strings.TrimSpace(typ)
			switch {
			case strings.HasPrefix(typ, "mut "):
				hasMut = true
			case strings.HasPrefix(typ, "ref "):
				hasRef = true
			default:
				valPositions = append(valPositions, i)
			}
		}
		if hasMut && hasRef && len(valPositions) > 0 {
			mixedFns[m[1]] = valPositions
		}
	}
	if len(mixedFns) == 0 {
		return false
	}
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "fn ") {
			continue
		}
		for fn, valPositions := range mixedFns {
			needle := fn + "("
			for off := 0; off < len(trim); {
				idx := strings.Index(trim[off:], needle)
				if idx < 0 {
					break
				}
				pos := off + idx
				off = pos + len(needle)
				if pos > 0 && isIdentByte(trim[pos-1]) {
					continue
				}
				args, ok := extractCallArgs(trim[off:])
				if !ok {
					continue
				}
				hasMutArg := false
				for _, arg := range args {
					if strings.HasPrefix(arg, "mut ") {
						hasMutArg = true
						break
					}
				}
				if !hasMutArg {
					continue
				}
				for _, vp := range valPositions {
					if vp < len(args) && mixedCallExprRe.MatchString(args[vp]) {
						return true
					}
				}
			}
		}
	}
	return false
}

func TestHasMixedModeExprCall(t *testing.T) {
	t.Parallel()
	const decl = "fn fn4(p0: mut i32, p1: ref []i32, p2: i32) -> i32 {\n    return p2\n}\n"
	if !hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, z + 1)\n}\n") {
		t.Fatal("mixed-mode call with expression value argument rejected")
	}
	if !hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, wrapping_add(a, b))\n}\n") {
		t.Fatal("mixed-mode call with wrapping_add value argument rejected")
	}
	if !hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, ')' + z)\n}\n") {
		t.Fatal("mixed-mode call with byte literal containing ')' rejected")
	}
	if hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, z) + 1\n}\n") {
		t.Fatal("expression after call unexpectedly matched value argument")
	}
	if hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut a[i + 1], ys, z)\n}\n") {
		t.Fatal("expression in earlier argument unexpectedly matched value argument")
	}
}

func TestValidateRandomRun(t *testing.T) {
	t.Parallel()
	const fn = "rand_0.chi"
	if code, err := validateRandomRun("compiler", execResult{exitCode: 0}, fn); err != nil || code != "" {
		t.Fatalf("clean exit 0: got (%q, %v), want (\"\", nil)", code, err)
	}
	if code, err := validateRandomRun("interp", execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: division by zero\n"}, fn); err != nil || code != "R0102" {
		t.Fatalf("valid stop: got (%q, %v), want (\"R0102\", nil)", code, err)
	}
	if code, err := validateRandomRun("interp", execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: called from x:2:3: division by zero\n"}, fn); err != nil || code != "R0102" {
		t.Fatalf("valid stop with location in message: got (%q, %v), want (\"R0102\", nil)", code, err)
	}
	if code, err := validateRandomRun("interp", execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: division by zero (not R0101)\n"}, fn); err != nil || code != "R0102" {
		t.Fatalf("valid stop mentioning second code in message: got (%q, %v), want (\"R0102\", nil)", code, err)
	}
	badCases := []struct {
		name string
		res  execResult
		want string // the cause that the error names
	}{
		{"crash_sigsegv_empty", execResult{exitCode: 139}, "unexpected exit code 139"},
		{"exit_1_error", execResult{exitCode: 1, stderr: "error[E3001] rand_0.chi:1:1: bad\n"}, "unexpected exit code 1"},
		{"exit_0_nonempty_stderr", execResult{exitCode: 0, stderr: "warning\n"}, "non-empty stderr"},
		{"exit_101_empty_stderr", execResult{exitCode: 101}, "invalid stderr"},
		{"exit_101_two_stop_lines", execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: a\nstop[R0102] rand_0.chi:4:12: b\n"}, "wrote 2 stderr lines"},
		{"exit_101_wrong_file", execResult{exitCode: 101, stderr: "stop[R0102] other.chi:4:12: a\n"}, "not a valid 13.2 stop line"},
		{"exit_101_unknown_code", execResult{exitCode: 101, stderr: "stop[R9999] rand_0.chi:4:12: unknown\n"}, "unknown stop code"},
		{"exit_101_malformed", execResult{exitCode: 101, stderr: "fatal: boom\n"}, "not a valid 13.2 stop line"},
		{"timed_out", execResult{exitCode: -1, timedOut: true}, "timed out"},
		{"asan_report", execResult{exitCode: 1, stderr: "==1==ERROR: AddressSanitizer: boom\n"}, "AddressSanitizer report"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := validateRandomRun("compiler", tc.res, fn)
			checkErrSubstr(t, err, tc.want)
		})
	}
}

func TestViewsWalkerSiblingFields(t *testing.T) {
	t.Parallel()
	i32T := vPrim(intPrims[2])
	arrT := genType{kind: gkArray, elem: ptrType(i32T), arrLen: 2, arrLenStr: "2"}
	g := &viewsGen{
		rng: newRNG(1, 0),
		structs: []genStruct{
			{name: "Pair", fields: []genField{
				{name: "x", typ: i32T},
				{name: "y", typ: i32T},
			}},
			{name: "ArrPair", fields: []genField{
				{name: "a", typ: arrT},
				{name: "b", typ: arrT},
			}},
		},
		lockedLists:  map[string]bool{},
		nonEmptySeqs: map[string]string{},
		sb:           &stmtBorrows{},
	}
	pairT := genType{kind: gkStruct, structIdx: 0}
	arrPairT := genType{kind: gkStruct, structIdx: 1}
	scope := []vVar{
		{name: "p", typ: pairT, mutable: true, listCap: -1},
		{name: "q", typ: arrPairT, mutable: true, listCap: -1},
	}

	// Reserve mut p.x and mut q.a: walkers must still find p.y and q.b,
	// and never return p, p.x, q, or q.a.
	g.sb.borrowMut(placePath{root: "p"}.withField("x"))
	g.sb.borrowMut(placePath{root: "q"}.withField("a"))

	refPlaces := g.collectPlaces(scope, false, &i32T, 2, false)
	var refCodes []string
	for _, pl := range refPlaces {
		refCodes = append(refCodes, pl.code)
		if pathsOverlap(pl.path, placePath{root: "p"}.withField("x")) || pathsOverlap(pl.path, placePath{root: "q"}.withField("a")) {
			t.Fatalf("collectPlaces(ref) returned overlapping path %q", pl.code)
		}
	}
	if !containsStr(refCodes, "p.y") {
		t.Fatalf("collectPlaces(ref) did not find sibling p.y; got %v", refCodes)
	}

	mutPlaces := g.collectPlaces(scope, true, &i32T, 2, true)
	var mutCodes []string
	for _, pl := range mutPlaces {
		mutCodes = append(mutCodes, pl.code)
		if pathsOverlap(pl.path, placePath{root: "p"}.withField("x")) {
			t.Fatalf("collectPlaces(mut) returned overlapping path %q", pl.code)
		}
	}
	if !containsStr(mutCodes, "p.y") {
		t.Fatalf("collectPlaces(mut) did not find sibling p.y; got %v", mutCodes)
	}

	slicePlaces := g.collectSliceArgPlaces(scope, i32T, false)
	var sliceCodes []string
	for _, pl := range slicePlaces {
		sliceCodes = append(sliceCodes, pl.code)
		if pathsOverlap(pl.path, placePath{root: "q"}.withField("a")) {
			t.Fatalf("collectSliceArgPlaces returned overlapping path %q", pl.code)
		}
	}
	if !containsStr(sliceCodes, "q.b") {
		t.Fatalf("collectSliceArgPlaces did not find sibling q.b; got %v", sliceCodes)
	}

	// Reserve whole p: neither p, p.x, nor p.y may be returned.
	g.sb = &stmtBorrows{}
	g.sb.borrowMut(placePath{root: "p"})
	for _, pl := range g.collectPlaces(scope[:1], false, nil, 2, false) {
		t.Fatalf("collectPlaces after whole-struct borrow returned %q", pl.code)
	}
}

func TestEmitUseValueNestedPayload(t *testing.T) {
	t.Parallel()
	i32T := genType{kind: gkPrim, prim: intPrims[2]}
	u0 := genUnion{
		name: "U0",
		cases: []genCase{
			{name: "A", hasPayload: true, payload: i32T},
			{name: "B"},
		},
	}
	optU0 := genType{kind: gkOption, elem: &genType{kind: gkUnion, unionIdx: 0}}
	g := &structGen{unions: []genUnion{u0}}
	g.emitUseValue("p", optU0, "")
	got := g.buf.String()
	want := "match p {\n" +
		"    Some(v1) {\n" +
		"        print(0)\n" +
		"        match v1 {\n" +
		"            U0.A(v2) {\n" +
		"                print(0)\n" +
		"                print(v2)\n" +
		"            }\n" +
		"            U0.B {\n" +
		"                print(1)\n" +
		"            }\n" +
		"        }\n" +
		"    }\n" +
		"    None {\n" +
		"        print(1)\n" +
		"    }\n" +
		"}\n"
	if got != want {
		t.Fatalf("emitUseValue(Option[U0]) =\n%s\nwant:\n%s", got, want)
	}
	// Rules 5.14, 7.10: emitPoolMatchOpt must print None differently from Some(0).
	g.buf.Reset()
	g.emitPoolMatchOpt("get(p, h)", genType{kind: gkPrim, prim: intPrims[2]}, "")
	gotPoolOpt := g.buf.String()
	wantPoolOpt := "match get(p, h) {\n" +
		"    Some(v3) {\n" +
		"        print(\"some\")\n" +
		"        print(v3)\n" +
		"    }\n" +
		"    None {\n" +
		"        print(\"none\")\n" +
		"    }\n" +
		"}\n"
	if gotPoolOpt != wantPoolOpt {
		t.Fatalf("emitPoolMatchOpt(i32) =\n%s\nwant:\n%s", gotPoolOpt, wantPoolOpt)
	}
}

func containsStr(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

type emittedV005 struct {
	colArray           int
	colArrayField      int
	colArrayParam      int
	colArrayResult     int
	colSlice           int
	colFieldBorrow     int
	colWholeRead       int
	colWholeWrite      int
	colZeroLen         int
	soaWideElem        int
	soaUnalignedPrefix int
	vecAdd             int
	vecSub             int
	vecNeg             int
	vecMulR            int
	vecMulL            int
	vecDiv             int
	vecAddAssign       int
	vecSubAssign       int
	vecMulAssign       int
	vecDivAssign       int
	swizzle            int
	swizzleRepeat      int
	dot                int
	cross              int
	sqrt               int
}

func (e *emittedV005) add(o emittedV005) {
	e.colArray += o.colArray
	e.colArrayField += o.colArrayField
	e.colArrayParam += o.colArrayParam
	e.colArrayResult += o.colArrayResult
	e.colSlice += o.colSlice
	e.colFieldBorrow += o.colFieldBorrow
	e.colWholeRead += o.colWholeRead
	e.colWholeWrite += o.colWholeWrite
	e.colZeroLen += o.colZeroLen
	e.soaWideElem += o.soaWideElem
	e.soaUnalignedPrefix += o.soaUnalignedPrefix
	e.vecAdd += o.vecAdd
	e.vecSub += o.vecSub
	e.vecNeg += o.vecNeg
	e.vecMulR += o.vecMulR
	e.vecMulL += o.vecMulL
	e.vecDiv += o.vecDiv
	e.vecAddAssign += o.vecAddAssign
	e.vecSubAssign += o.vecSubAssign
	e.vecMulAssign += o.vecMulAssign
	e.vecDivAssign += o.vecDivAssign
	e.swizzle += o.swizzle
	e.swizzleRepeat += o.swizzleRepeat
	e.dot += o.dot
	e.cross += o.cross
	e.sqrt += o.sqrt
}

func (e emittedV005) items() []struct {
	name  string
	count int
} {
	return []struct {
		name  string
		count int
	}{
		{"column array", e.colArray},
		{"column array field", e.colArrayField},
		{"column array parameter", e.colArrayParam},
		{"column array result", e.colArrayResult},
		{"column slice", e.colSlice},
		{"field borrow", e.colFieldBorrow},
		{"whole element read", e.colWholeRead},
		{"whole element written", e.colWholeWrite},
		{"zero length", e.colZeroLen},
		{"SoaElem >=17 fields", e.soaWideElem},
		{"unaligned []u8 prefix before column slice", e.soaUnalignedPrefix},
		{"vector +", e.vecAdd},
		{"vector -", e.vecSub},
		{"vector unary -", e.vecNeg},
		{"vector * scalar", e.vecMulR},
		{"scalar * vector", e.vecMulL},
		{"vector / scalar", e.vecDiv},
		{"vector +=", e.vecAddAssign},
		{"vector -=", e.vecSubAssign},
		{"vector *=", e.vecMulAssign},
		{"vector /=", e.vecDivAssign},
		{"swizzle", e.swizzle},
		{"swizzle with repeated letter", e.swizzleRepeat},
		{"dot", e.dot},
		{"cross", e.cross},
		{"sqrt", e.sqrt},
	}
}

// soaVarsAtLine returns the names of soa variables in scope at 1-indexed lineNum:
// top-level globals plus parameters and locals of the function containing lineNum.
func soaVarsAtLine(lines []string, lineNum int) map[string]bool {
	out := map[string]bool{}
	var curFn map[string]bool
	inFn := false
	curHasTarget := false
	for i, l := range lines {
		ln := i + 1
		if !inFn && strings.HasPrefix(l, "let ") {
			addMatchedVars(out, soaVarDeclRe, l)
			continue
		}
		if strings.HasPrefix(l, "fn ") {
			inFn = true
			curFn = map[string]bool{}
			curHasTarget = (ln == lineNum)
			addMatchedVars(curFn, soaVarDeclRe, l)
			continue
		}
		if l == "}" {
			if curHasTarget {
				for v := range curFn {
					out[v] = true
				}
			}
			inFn = false
			curFn = nil
			curHasTarget = false
			continue
		}
		if inFn {
			if ln == lineNum {
				curHasTarget = true
			}
			if ln <= lineNum {
				addMatchedVars(curFn, soaVarDeclRe, strings.TrimSpace(l))
			}
		}
	}
	if curHasTarget {
		for v := range curFn {
			out[v] = true
		}
	}
	return out
}

func hasRepeatedLetter(s string) bool {
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			if s[i] == s[j] {
				return true
			}
		}
	}
	return false
}

func isSingleFieldAccess(after string) bool {
	if len(after) < 2 || after[0] != '.' {
		return false
	}
	c := after[1]
	isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	return isLetter && (len(after) == 2 || !isIdentByte(after[2]))
}

func addMatchedVars(dst map[string]bool, re *regexp.Regexp, line string) {
	for _, m := range re.FindAllStringSubmatch(line, -1) {
		if m[1] != "" {
			dst[m[1]] = true
		} else if m[2] != "" {
			dst[m[2]] = true
		}
	}
}

// parseSourceAligns parses top-level struct, union and distinct type
// declarations from Chidoli source and returns a lookup for type alignments
// (5.5, 5.11, 5.15, 5.17, 21.2, 22.2).
func parseSourceAligns(src string) func(string) int64 {
	structFields := map[string][]string{}
	unionPayloads := map[string][]string{}
	distinctBase := map[string]string{}
	var curStruct, curUnion string
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if curStruct != "" {
			if line == "}" {
				curStruct = ""
				continue
			}
			if _, typ, ok := strings.Cut(trim, ":"); ok {
				structFields[curStruct] = append(structFields[curStruct], strings.TrimSpace(typ))
			}
			continue
		}
		if curUnion != "" {
			if line == "}" {
				curUnion = ""
				continue
			}
			if open := strings.IndexByte(trim, '('); open >= 0 {
				if close := strings.LastIndexByte(trim, ')'); close > open {
					unionPayloads[curUnion] = append(unionPayloads[curUnion], strings.TrimSpace(trim[open+1:close]))
				}
			}
			continue
		}
		if strings.HasPrefix(line, "struct ") {
			if name, _, ok := strings.Cut(strings.TrimPrefix(line, "struct "), " "); ok {
				curStruct = name
				structFields[name] = nil
			}
		} else if strings.HasPrefix(line, "union ") {
			if name, _, ok := strings.Cut(strings.TrimPrefix(line, "union "), " "); ok {
				curUnion = name
				unionPayloads[name] = nil
			}
		} else if strings.HasPrefix(line, "type ") {
			if name, base, ok := strings.Cut(strings.TrimPrefix(line, "type "), "="); ok {
				distinctBase[strings.TrimSpace(name)] = strings.TrimPrefix(strings.TrimSpace(base), "distinct ")
			}
		}
	}
	memo := map[string]int64{}
	visiting := map[string]bool{}
	var alignOf func(string) int64
	alignOf = func(t string) int64 {
		t = strings.TrimSpace(t)
		if a, ok := memo[t]; ok {
			return a
		}
		if visiting[t] {
			return 1
		}
		visiting[t] = true
		defer delete(visiting, t)
		var a int64 = 1
		switch {
		case t == "bool" || t == "i8" || t == "u8":
			a = 1
		case t == "i16" || t == "u16":
			a = 2
		case t == "i32" || t == "u32" || t == "f32" || t == "Vec2" || t == "Vec3" || t == "Vec4":
			a = 4
		case t == "i64" || t == "u64" || t == "f64" || t == "str":
			a = 8
		case strings.HasPrefix(t, "soa ["):
			if close := strings.IndexByte(t, ']'); close >= 5 {
				lenStr := strings.TrimSpace(t[5:close])
				if lenStr == "" {
					a = 8
				} else if lenStr == "0" {
					a = 1
				} else {
					a = alignOf(t[close+1:])
				}
			}
		case strings.HasPrefix(t, "["):
			if close := strings.IndexByte(t, ']'); close > 0 {
				lenStr := strings.TrimSpace(t[1:close])
				if lenStr == "" {
					a = 8
				} else if lenStr == "0" {
					a = 1
				} else {
					a = alignOf(t[close+1:])
				}
			}
		case strings.HasPrefix(t, "List[") || strings.HasPrefix(t, "Pool["):
			a = 8
		case strings.HasPrefix(t, "Handle["):
			a = 4
		case strings.HasPrefix(t, "Option[") && strings.HasSuffix(t, "]"):
			a = max(4, alignOf(t[len("Option["):len(t)-1]))
		case strings.HasPrefix(t, "Result[") && strings.HasSuffix(t, "]"):
			inner := t[len("Result[") : len(t)-1]
			depth := 0
			a = 4
			for i := 0; i < len(inner); i++ {
				switch inner[i] {
				case '[':
					depth++
				case ']':
					depth--
				case ',':
					if depth == 0 {
						a = max(a, alignOf(inner[:i]), alignOf(inner[i+1:]))
					}
				}
			}
		default:
			if fs, ok := structFields[t]; ok {
				for _, ft := range fs {
					a = max(a, alignOf(ft))
				}
			} else if ps, ok := unionPayloads[t]; ok {
				a = 4
				for _, pt := range ps {
					a = max(a, alignOf(pt))
				}
			} else if base, ok := distinctBase[t]; ok {
				a = alignOf(base)
			}
		}
		memo[t] = a
		return a
	}
	return alignOf
}

// countEmittedV005 counts v0.0.5 constructs directly from emitted Chidoli source.
// Vector operators, swizzles, dot, cross and sqrt are counted only outside the
// fixed vec_ops_check helper so random-generator coverage is measured directly.
func countEmittedV005(src string) emittedV005 {
	var c emittedV005
	c.colArray = len(soaArrRe.FindAllStringIndex(src, -1))
	c.colSlice = len(soaSliceRe.FindAllStringIndex(src, -1))
	c.colZeroLen = len(soaZeroLenRe.FindAllStringIndex(src, -1))

	globalSoa := map[string]bool{}
	globalVec := map[string]bool{}
	soaVars := map[string]bool{}
	vecVars := map[string]bool{}

	alignOf := parseSourceAligns(src)
	inFn := false
	inVecFixed := false
	inStruct := false
	inSoaElem := false
	soaElemFields := 0
	inArena := false
	arenaIndent := 0
	var arenaPrefixBytes int64
	arenaSawSoaSlice := false
	arenaUnalignedSoa := false
	for _, line := range strings.Split(src, "\n") {
		if !inFn && !inStruct && strings.HasPrefix(line, "struct ") {
			inStruct = true
			inSoaElem = strings.HasPrefix(line, "struct SoaElem ")
			soaElemFields = 0
			continue
		}
		if inStruct {
			if line == "}" {
				if inSoaElem && soaElemFields >= 17 {
					c.soaWideElem++
				}
				inStruct = false
				inSoaElem = false
				continue
			}
			trim := strings.TrimSpace(line)
			if trim != "" {
				if inSoaElem {
					soaElemFields++
				}
				c.colArrayField += len(soaArrRe.FindAllStringIndex(trim, -1))
			}
			continue
		}
		if !inFn && strings.HasPrefix(line, "let ") {
			addMatchedVars(globalSoa, soaVarDeclRe, line)
			addMatchedVars(globalVec, vecVarDeclRe, line)
			continue
		}
		if strings.HasPrefix(line, "fn ") {
			inFn = true
			inVecFixed = strings.HasPrefix(line, "fn vec_ops_check(")
			inArena = false
			if openIdx := strings.IndexByte(line, '('); openIdx > 3 {
				fnName := line[3:openIdx]
				if fnName != "main" && !strings.HasPrefix(fnName, "soa_") {
					if closeIdx := strings.IndexByte(line[openIdx+1:], ')'); closeIdx >= 0 {
						params := line[openIdx+1 : openIdx+1+closeIdx]
						c.colArrayParam += len(soaArrRe.FindAllStringIndex(params, -1))
						afterParams := line[openIdx+1+closeIdx+1:]
						if _, retPart, ok := strings.Cut(afterParams, "->"); ok {
							c.colArrayResult += len(soaArrRe.FindAllStringIndex(retPart, -1))
						}
					}
				}
			}
			soaVars = map[string]bool{}
			for k := range globalSoa {
				soaVars[k] = true
			}
			vecVars = map[string]bool{}
			for k := range globalVec {
				vecVars[k] = true
			}
			addMatchedVars(soaVars, soaVarDeclRe, line)
			addMatchedVars(vecVars, vecVarDeclRe, line)
			continue
		}
		if line == "}" {
			inFn = false
			inVecFixed = false
			inArena = false
			continue
		}
		if inVecFixed {
			continue
		}
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "struct ") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if strings.HasPrefix(trim, "arena ") {
			inArena = true
			arenaIndent = indent
			arenaPrefixBytes = 0
			arenaSawSoaSlice = false
			arenaUnalignedSoa = false
		} else if inArena {
			if trim == "}" && indent == arenaIndent {
				if arenaUnalignedSoa {
					c.soaUnalignedPrefix++
				}
				inArena = false
			} else if !arenaSawSoaSlice {
				if m := u8PrefixAllocRe.FindStringSubmatch(trim); m != nil {
					if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
						arenaPrefixBytes += n
					}
				}
				if m := soaSliceAllocRe.FindStringSubmatch(trim); m != nil {
					if n, err := strconv.ParseInt(m[2], 10, 64); err == nil && n > 0 {
						arenaSawSoaSlice = true
						elemAlign := alignOf(m[1])
						if alignUp(arenaPrefixBytes, elemAlign) > arenaPrefixBytes {
							arenaUnalignedSoa = true
						}
					}
				}
			}
		}
		addMatchedVars(soaVars, soaVarDeclRe, trim)
		addMatchedVars(vecVars, vecVarDeclRe, trim)
		c.dot += len(dotCallRe.FindAllStringIndex(trim, -1))
		c.cross += len(crossCallRe.FindAllStringIndex(trim, -1))
		c.sqrt += len(sqrtCallRe.FindAllStringIndex(trim, -1))

		for v := range soaVars {
			needle := v + "["
			for off := 0; off < len(trim); {
				idx := strings.Index(trim[off:], needle)
				if idx < 0 {
					break
				}
				pos := off + idx
				off = pos + len(needle)
				if pos > 0 && isIdentByte(trim[pos-1]) {
					continue
				}
				// Find matching ']'.
				depth := 1
				end := off
				for end < len(trim) && depth > 0 {
					if trim[end] == '[' {
						depth++
					} else if trim[end] == ']' {
						depth--
					}
					end++
				}
				if depth != 0 {
					continue
				}
				after := trim[end:]
				before := strings.TrimSpace(trim[:pos])
				if strings.HasPrefix(after, ".") {
					// Field access on column element: check if borrowed (mut or ref arg to user fn).
					if strings.HasSuffix(before, "mut") && (len(before) == 3 || !isIdentByte(before[len(before)-4])) {
						c.colFieldBorrow++
					} else if strings.HasPrefix(trim, "soa_") && (strings.HasSuffix(before, "(") || strings.HasSuffix(before, ",")) {
						c.colFieldBorrow++
					}
				} else if before == "" && strings.HasPrefix(after, " = ") {
					c.colWholeWrite++
				} else {
					c.colWholeRead++
				}
			}
		}

		// Vector operators on declared vector variables (excluding scalar component accesses like v.x).
		for v := range vecVars {
			for off := 0; off < len(trim); {
				idx := strings.Index(trim[off:], v)
				if idx < 0 {
					break
				}
				pos := off + idx
				end := pos + len(v)
				off = end
				if (pos > 0 && isIdentByte(trim[pos-1])) || (end < len(trim) && isIdentByte(trim[end])) {
					continue
				}
				// Skip declaration LHS.
				if strings.HasPrefix(trim, "let "+v+":") || strings.HasPrefix(trim, "var "+v+":") {
					if pos < 6 {
						continue
					}
				}
				after := trim[end:]
				if isSingleFieldAccess(after) {
					continue
				}
				before := trim[:pos]
				switch {
				case strings.HasPrefix(after, " += "):
					c.vecAddAssign++
				case strings.HasPrefix(after, " -= "):
					c.vecSubAssign++
				case strings.HasPrefix(after, " *= "):
					c.vecMulAssign++
				case strings.HasPrefix(after, " /= "):
					c.vecDivAssign++
				case strings.HasPrefix(after, " + "):
					c.vecAdd++
				case strings.HasPrefix(after, " - "):
					c.vecSub++
				case strings.HasPrefix(after, " * "):
					c.vecMulR++
				case strings.HasPrefix(after, " / "):
					c.vecDiv++
				}
				if strings.HasSuffix(before, " * ") {
					c.vecMulL++
				}
				if strings.HasSuffix(before, "-") {
					c.vecNeg++
				}
			}
		}

		// Swizzles (.xy, .zyx, .xx, etc.) on vector variables or expressions.
		for _, m := range swizzleSuffixRe.FindAllStringSubmatchIndex(trim, -1) {
			dotPos := m[0]
			sw := trim[m[2]:m[3]]
			if dotPos == 0 {
				continue
			}
			prev := trim[dotPos-1]
			isVecRecv := prev == ')' || prev == '}'
			if !isVecRecv && isIdentByte(prev) {
				start := dotPos - 1
				for start > 0 && isIdentByte(trim[start-1]) {
					start--
				}
				if vecVars[trim[start:dotPos]] {
					isVecRecv = true
				}
			}
			if isVecRecv {
				c.swizzle++
				if hasRepeatedLetter(sw) {
					c.swizzleRepeat++
				}
			}
		}
	}
	return c
}

// parseStopLineCol extracts the 1-based line and column from a 13.2 stop line.
func parseStopLineCol(stderr string) (line, col int, ok bool) {
	m := stopLineColRe.FindStringSubmatch(firstLine(stderr))
	if m == nil {
		return 0, 0, false
	}
	line, err1 := strconv.Atoi(m[1])
	col, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return line, col, true
}

// isColumnBoundsStop reports whether stderr names a stop whose line and column
// match the '[' of an index into one of src's declared soa variables.
func isColumnBoundsStop(src, stderr string) bool {
	m := stopLineColRe.FindStringSubmatch(firstLine(stderr))
	if m == nil {
		return false
	}
	lineNum, err1 := strconv.Atoi(m[1])
	colNum, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || lineNum < 1 || colNum < 1 {
		return false
	}
	lines := strings.Split(src, "\n")
	if lineNum > len(lines) {
		return false
	}
	line := lines[lineNum-1]
	for v := range soaVarsAtLine(lines, lineNum) {
		needle := v + "["
		for off := 0; off < len(line); {
			idx := strings.Index(line[off:], needle)
			if idx < 0 {
				break
			}
			pos := off + idx
			off = pos + len(needle)
			if (pos == 0 || !isIdentByte(line[pos-1])) && colNum == pos+len(v)+1 {
				return true
			}
		}
	}
	return false
}

func TestRequiredWholeExprMatch(t *testing.T) {
	t.Parallel()
	if posInfExprRe.MatchString("let x: f64 = -1.0 / 0.0") {
		t.Error("posInfExprRe matched -1.0 / 0.0")
	}
	if posInfExprRe.MatchString("let x: f64 = 1.0 / 0.05") {
		t.Error("posInfExprRe matched 1.0 / 0.05")
	}
	if !posInfExprRe.MatchString("let x: f64 = (1.0 / 0.0)") {
		t.Error("posInfExprRe missed (1.0 / 0.0)")
	}
	if !posInfExprRe.MatchString("let x: f32 = f32(1.0 / 0.0)") {
		t.Error("posInfExprRe missed f32(1.0 / 0.0)")
	}
	if filledCallRe.MatchString("let xs: []i32 = alloc_filled(mut a, 2, 0)") {
		t.Error("filledCallRe matched alloc_filled(")
	}
	if !filledCallRe.MatchString("let xs: [2]i32 = filled(7)") {
		t.Error("filledCallRe missed filled(")
	}
}

// TestUnalignedColumnCounters compares the generator's counters of unaligned
// column allocations with the count from the source text. The generator counts
// only arenas of exact size or one byte less, the source count has every arena.
// It takes more programs than the default run: aligned prefixes are rare in
// arenas that are one byte too small.
func TestUnalignedColumnCounters(t *testing.T) {
	t.Parallel()
	const programs = 5000
	noFit := 0
	for i := 0; i < programs; i++ {
		src, st := generateRandomProgramWithStats(1, i)
		noFit += st.cov[covSoaUnalignedNoFit]
		n := st.cov[covSoaUnalignedExact] + st.cov[covSoaUnalignedNoFit]
		if got := countEmittedV005(src).soaUnalignedPrefix; n > got {
			t.Errorf("seed=1 index=%d: the generator counts %d unaligned column allocations, the program has %d\nprogram:\n%s",
				i, n, got, src)
		}
	}
	if noFit == 0 {
		t.Errorf("no unaligned column allocation that does not fit in %d programs", programs)
	}
}

// TestParseSourceAligns holds parseSourceAligns to the layout rules. 5.11 gives
// str, slices, column slices and lists a size but no alignment; the 8 expected
// for them is only what the counters use.
func TestParseSourceAligns(t *testing.T) {
	t.Parallel()
	alignOf := parseSourceAligns(`type Meters = distinct i64

type Small = distinct u16

struct Bytes {
    f0: u8
    f1: [3]u8
}

struct Mixed {
    f0: u8
    f1: Meters
}

struct Links {
    f0: u8
    f1: Handle[Mixed]
}

union Shape {
    Dot
    Line(u8)
    Far(Mixed)
}
`)
	for _, tc := range []struct {
		typ  string
		want int64
	}{
		{"bool", 1}, {"u8", 1}, {"i16", 2}, {"f32", 4}, {"u64", 8}, {"str", 8},
		{"Vec2", 4}, {"Vec3", 4}, {"Vec4", 4},
		{"Meters", 8}, {"Small", 2}, {"Handle[Mixed]", 4},
		{"Bytes", 1}, {"Mixed", 8}, {"Links", 4}, {"Shape", 8},
		{"[]u8", 8}, {"[0]Mixed", 1}, {"[2]Small", 2}, {"[2][3]Links", 4},
		{"soa []Bytes", 8}, {"soa [0]Mixed", 1}, {"soa [2]Mixed", 8},
		{"List[u8]", 8}, {"Option[u8]", 4}, {"Option[Meters]", 8},
		{"Result[u8, Small]", 4}, {"Result[Option[u8], Mixed]", 8},
	} {
		if got := alignOf(tc.typ); got != tc.want {
			t.Errorf("alignment of %s: got %d, want %d", tc.typ, got, tc.want)
		}
	}
}

func TestCountEmittedV005(t *testing.T) {
	t.Parallel()
	src := `struct P {
    f0: i32
    f1: i32
}

struct Holder {
    cols: soa [2]P
}

struct SoaElem {
    f0: i32
    f1: i32
    f2: i32
    f3: i32
    f4: i32
    f5: i32
    f6: i32
    f7: i32
    f8: i32
    f9: i32
    f10: i32
    f11: i32
    f12: i32
    f13: i32
    f14: i32
    f15: i32
    f16: i32
}

fn fn0(p0: soa [2]P) -> soa [2]P {
    return copy(p0)
}

fn vec_ops_check(v: Vec3) {
    let fixed: Vec3 = -v + v * 2.0
    print(dot(v, fixed))
    print(sqrt(1.0))
}

fn main() {
    var ca: soa [2]P = zeroed()
    var cz: soa [0]P = zeroed()
    arena ar(64) {
        let pad: []u8 = alloc_zeroed(mut ar, 3)
        var cs: soa []P = alloc_zeroed(mut ar, 2)
        soa_borrow_pair(mut ca[0].f0, ca[1].f1)
        let w: P = copy(ca[0])
        cs[0] = copy(ca[1])
    }
    var v: Vec3 = Vec3{x: 1.0, y: 2.0, z: 3.0}
    v += v
    v -= v
    v *= 2.0
    v /= 2.0
    let a: Vec3 = v + v - (-v)
    let b: Vec3 = 2.0 * v + v * 3.0 + v / 4.0
    let s: Vec3 = v.xxy
    let d: f32 = dot(v, s)
    let c: Vec3 = cross(v, s)
    let r: f32 = sqrt(d)
}
`
	got := countEmittedV005(src)
	for _, it := range got.items() {
		if it.count == 0 {
			t.Errorf("countEmittedV005 missed %s (got 0)", it.name)
		}
	}
	// Column arrays in main and soa_* helpers must not count as outside-main shapes,
	// and SoaElem with 16 fields must not count as >=17 fields.
	narrowOnly := `struct SoaElem {
    f0: i32
    f1: i32
    f2: i32
    f3: i32
    f4: i32
    f5: i32
    f6: i32
    f7: i32
    f8: i32
    f9: i32
    f10: i32
    f11: i32
    f12: i32
    f13: i32
    f14: i32
    f15: i32
}

fn soa_helper(p0: soa [2]SoaElem) -> soa [2]SoaElem {
    return copy(p0)
}

fn main() {
    var ca: soa [2]SoaElem = zeroed()
}
`
	nGot := countEmittedV005(narrowOnly)
	if nGot.colArrayField != 0 || nGot.colArrayParam != 0 || nGot.colArrayResult != 0 || nGot.soaWideElem != 0 {
		t.Errorf("countEmittedV005 counted narrow/helper/main shapes: %+v", nGot)
	}
	// R4: fixed vec_ops_check body must not contribute to counts.
	fixedOnly := `fn vec_ops_check(v: Vec3) {
    let fixed: Vec3 = -v + v * 2.0
    let sw: Vec2 = v.xx
    let c: Vec3 = cross(v, fixed)
    print(dot(v, c))
    print(sqrt(1.0))
}
`
	fGot := countEmittedV005(fixedOnly)
	if fGot.vecNeg != 0 || fGot.vecAdd != 0 || fGot.vecMulR != 0 || fGot.swizzle != 0 || fGot.cross != 0 || fGot.dot != 0 || fGot.sqrt != 0 {
		t.Errorf("countEmittedV005 counted constructs inside vec_ops_check: %+v", fGot)
	}
	// R5: scalar arithmetic on a single component (v.x) must not count as a vector operator.
	compOnly := `fn main() {
    var v: Vec3 = Vec3{x: 1.0, y: 2.0, z: 3.0}
    let a: f32 = 2.0 * v.x
    let b: f32 = (-v.x) + v.y - v.z / 2.0
    v.x += 1.0
}
`
	cGot := countEmittedV005(compOnly)
	if cGot.vecAdd != 0 || cGot.vecSub != 0 || cGot.vecNeg != 0 || cGot.vecMulL != 0 || cGot.vecMulR != 0 || cGot.vecDiv != 0 || cGot.vecAddAssign != 0 {
		t.Errorf("countEmittedV005 counted scalar component arithmetic as vector op: %+v", cGot)
	}
	// A prefix whose size is already a multiple of the
	// element alignment must not count as an unaligned column allocation.
	alignedPrefixes := `struct Align4 {
    f0: i32
}

struct Align1 {
    f0: u8
}

fn main() {
    arena a1(64) {
        let pad: []u8 = alloc_zeroed(mut a1, 4)
        var cs: soa []Align4 = alloc_zeroed(mut a1, 2)
    }
    arena a2(64) {
        let pad: []u8 = alloc_zeroed(mut a2, 3)
        var cs: soa []Align1 = alloc_zeroed(mut a2, 2)
    }
}
`
	alignedPrefixes += `
struct Cell {
    f0: i64
}

struct Links {
    f0: Handle[Cell]
}

fn g() {
    arena a3(64) {
        let pad: []u8 = alloc_zeroed(mut a3, 4)
        var cs: soa []Links = alloc_zeroed(mut a3, 2)
    }
}
`
	if got := countEmittedV005(alignedPrefixes); got.soaUnalignedPrefix != 0 {
		t.Errorf("countEmittedV005 counted already-aligned prefixes as unaligned: %d", got.soaUnalignedPrefix)
	}
	unalignedDistinct := `type Meters = distinct i64

struct Row {
    f0: Meters
}

fn main() {
    arena a1(64) {
        let pad: []u8 = alloc_zeroed(mut a1, 1)
        var cs: soa []Row = alloc_zeroed(mut a1, 2)
    }
}
`
	if got := countEmittedV005(unalignedDistinct); got.soaUnalignedPrefix != 1 {
		t.Errorf("countEmittedV005 missed the unaligned prefix before a distinct i64: got %d, want 1", got.soaUnalignedPrefix)
	}
	// R7: column must match the '[' of a column variable in scope at that line.
	if !isColumnBoundsStop(src, "stop[R0201] p_0.chi:48:11: bounds\n") {
		t.Error("isColumnBoundsStop missed cs[ on line 48 col 11")
	}
	if !isColumnBoundsStop(src, "stop[R0201] p_0.chi:48:24: bounds\n") {
		t.Error("isColumnBoundsStop missed ca[ on line 48 col 24")
	}
	if isColumnBoundsStop(src, "stop[R0201] p_0.chi:48:9: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched col 9 (not '[') on line 48")
	}
	if isColumnBoundsStop(src, "stop[R0201] p_0.chi:50:5: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched non-column line 50")
	}
	mixedLine := "fn main() {\n    var cs: soa []P = alloc_zeroed(mut ar, 2)\n    cs[0].f0 = arr[3]\n}\n"
	if isColumnBoundsStop(mixedLine, "stop[R0201] p_0.chi:3:19: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched arr[ on a line that also names cs")
	}
	if !isColumnBoundsStop(mixedLine, "stop[R0201] p_0.chi:3:7: bounds\n") {
		t.Error("isColumnBoundsStop missed cs[ on mixed line")
	}
	// Same local name in two functions: soa in one, plain array in the other.
	sameNameFns := "fn f0() {\n    var v3: soa [2]S0 = zeroed()\n    print(v3[2].f0)\n}\n\nfn main() {\n    var v3: [2]i32 = zeroed()\n    print(v3[2])\n}\n"
	if isColumnBoundsStop(sameNameFns, "stop[R0201] p_0.chi:8:13: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched plain array v3[ in main because f0 declared v3: soa [2]S0")
	}
	if !isColumnBoundsStop(sameNameFns, "stop[R0201] p_0.chi:3:13: bounds\n") {
		t.Error("isColumnBoundsStop missed soa v3[ in f0")
	}
}

func TestVecVarDeclRe(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]bool{
		"let v1: Vec3 = zeroed()":                      true,
		"fn f(v2: Vec2, n: i64) {":                     true,
		"fn f(v2: mut Vec4) -> i64 {":                  true,
		"let s = S0{f0: Vec3{x: 1.0, y: 2.0, z: 3.0}}": false,
	} {
		if got := vecVarDeclRe.MatchString(line); got != want {
			t.Errorf("vecVarDeclRe on %q = %t, want %t", line, got, want)
		}
	}
}

// poolSoaTarget reports whether e, the target of an assignment or an argument
// with mut in the function fn, lies in the rows of a pool or in a column.
func poolSoaTarget(e interp.Expr, fn string) bool {
	switch x := e.(type) {
	case *interp.FieldExpr:
		return x.IsRows || poolSoaTarget(x.Base, fn)
	case *interp.IndexExpr:
		if isSoa(x.Base.GetType()) {
			return true
		}
		// The parameter of this helper is a slice, but it always gets rows.
		if id, ok := x.Base.(*interp.IdentExpr); ok && fn == "pool_touch_st" && id.Name == "rows" {
			return true
		}
		return poolSoaTarget(x.Base, fn)
	}
	return false
}

func isSoa(t *interp.Type) bool {
	return t != nil && (t.Kind == interp.TySoaArray || t.Kind == interp.TySoaSlice)
}

// writesPoolSoa reports whether the statement s of the function fn itself
// writes to a pool or a column.
func writesPoolSoa(s interp.Stmt, fn string) bool {
	switch st := s.(type) {
	case *interp.AssignStmt:
		return poolSoaTarget(st.Target, fn)
	case *interp.CallStmt:
		for i, isMut := range st.Call.ArgMut {
			if !isMut {
				continue
			}
			arg := st.Call.Args[i]
			t := arg.GetType()
			if poolSoaTarget(arg, fn) || isSoa(t) || t != nil && (t.Kind == interp.TyPool || t.IsPoolStruct) {
				return true
			}
		}
	case *interp.MatchStmt:
		c, ok := st.Subject.(*interp.CallExpr)
		return ok && (c.Kind == interp.CallSet || c.Kind == interp.CallRemove)
	}
	return false
}

// walkStmts numbers the statements of p in source order and calls visit with
// each. If visit returns true, the statement is deleted and the walk ends.
func walkStmts(p *interp.Program, visit func(n int, s interp.Stmt, fn string) bool) {
	n := 0
	var walk func(b *interp.Block, fn string) bool
	walk = func(b *interp.Block, fn string) bool {
		if b == nil {
			return false
		}
		for i, s := range b.Stmts {
			if visit(n, s, fn) {
				b.Stmts = append(b.Stmts[:i], b.Stmts[i+1:]...)
				return true
			}
			n++
			var inner []*interp.Block
			switch st := s.(type) {
			case *interp.MatchStmt:
				for _, a := range st.Arms {
					inner = append(inner, a.Body)
				}
			case *interp.IfStmt:
				inner = append(inner, st.Then)
				if st.Else != nil {
					inner = append(inner, &interp.Block{Stmts: []interp.Stmt{st.Else}})
				}
			case *interp.Block:
				inner = append(inner, st)
			case *interp.ForRangeStmt:
				inner = append(inner, st.Body)
			case *interp.ForCondStmt:
				inner = append(inner, st.Body)
			case *interp.ArenaStmt:
				inner = append(inner, st.Body)
			}
			for _, in := range inner {
				if walk(in, fn) {
					return true
				}
			}
		}
		return false
	}
	for _, fn := range p.Funcs {
		if walk(fn.Body, fn.Name) {
			return
		}
	}
}

// clearMatchArms empties the arm bodies of statement target if it is a MatchStmt.
func clearMatchArms(p *interp.Program, target int) bool {
	cleared := false
	n := 0
	var walk func(b *interp.Block) bool
	walk = func(b *interp.Block) bool {
		if b == nil {
			return false
		}
		for _, s := range b.Stmts {
			if n == target {
				if ms, ok := s.(*interp.MatchStmt); ok {
					for _, arm := range ms.Arms {
						arm.Body = &interp.Block{}
					}
					cleared = true
				}
				return true
			}
			n++
			var inner []*interp.Block
			switch st := s.(type) {
			case *interp.MatchStmt:
				for _, a := range st.Arms {
					inner = append(inner, a.Body)
				}
			case *interp.IfStmt:
				inner = append(inner, st.Then)
				if st.Else != nil {
					inner = append(inner, &interp.Block{Stmts: []interp.Stmt{st.Else}})
				}
			case *interp.Block:
				inner = append(inner, st)
			case *interp.ForRangeStmt:
				inner = append(inner, st.Body)
			case *interp.ForCondStmt:
				inner = append(inner, st.Body)
			case *interp.ArenaStmt:
				inner = append(inner, st.Body)
			}
			for _, in := range inner {
				if walk(in) {
					return true
				}
			}
		}
		return false
	}
	for _, fn := range p.Funcs {
		if walk(fn.Body) {
			return cleared
		}
	}
	return cleared
}

// stripFnPrints removes the direct prints of function fnName, so that deleting
// a call to fnName is not counted as observed merely because its prints vanish.
func stripFnPrints(p *interp.Program, fnName string) {
	var strip func(b *interp.Block)
	strip = func(b *interp.Block) {
		if b == nil {
			return
		}
		kept := b.Stmts[:0]
		for _, s := range b.Stmts {
			if cs, ok := s.(*interp.CallStmt); ok && cs.Call.Name == "print" {
				continue
			}
			switch st := s.(type) {
			case *interp.MatchStmt:
				for _, a := range st.Arms {
					strip(a.Body)
				}
			case *interp.IfStmt:
				strip(st.Then)
				if st.Else != nil {
					if eb, ok := st.Else.(*interp.Block); ok {
						strip(eb)
					} else if ei, ok := st.Else.(*interp.IfStmt); ok {
						strip(&interp.Block{Stmts: []interp.Stmt{ei}})
					}
				}
			case *interp.Block:
				strip(st)
			case *interp.ForRangeStmt:
				strip(st.Body)
			case *interp.ForCondStmt:
				strip(st.Body)
			case *interp.ArenaStmt:
				strip(st.Body)
			}
			kept = append(kept, s)
		}
		b.Stmts = kept
	}
	for _, fn := range p.Funcs {
		if fn.Name == fnName {
			strip(fn.Body)
		}
	}
}

// TestRandomPoolSoaWritesObserved deletes each write to a pool or a column from
// random programs, one at a time. A program whose output stays the same does
// not show that the write happens, so a compiler that loses it would pass.
// For `match set(...)` / `match remove(...)`, the baseline empties the match
// arms so output printed inside the match itself is not counted. For a user
// call statement, prints inside the callee are stripped from both baseline and
// mutated runs so deleting the call is not counted merely for its own prints.
func TestRandomPoolSoaWritesObserved(t *testing.T) {
	t.Parallel()
	// Measured: 1410 of 1610 (87.58%).
	const programs, minPercent = 60, 80
	parse := func(src string) *interp.Program {
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("lex: %v", err)
		}
		p, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return p
	}
	run := func(p *interp.Program) string {
		cp, err := interp.Check(p)
		if err != nil {
			return "rejected"
		}
		var out bytes.Buffer
		stop := interp.Run(cp, interp.RunOptions{VirtualClock: true, WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		}})
		if stop != nil {
			// The interpreter finds a conflict of borrows (E5009) only here.
			if stop.IsInternal || stop.IsMemErr {
				return "rejected"
			}
			out.WriteString("stop " + stop.Code)
		}
		return out.String()
	}
	total, seen := 0, 0
	unseen := map[string]int{}
	for idx, found := 0, 0; found < programs; idx++ {
		src, _ := generateStructuredProgramWithStats(newRNG(defaultRandomSeed, idx))
		if !strings.Contains(src, "Pool[") && !strings.Contains(src, "soa [") {
			continue
		}
		found++
		whole := parse(src)
		want := run(whole)
		if want == "rejected" {
			t.Fatalf("program %d is rejected", idx)
		}
		var writes []int
		var kinds []string
		var isMatch []bool
		var callees []string
		walkStmts(whole, func(n int, s interp.Stmt, fn string) bool {
			if writesPoolSoa(s, fn) {
				writes = append(writes, n)
				kinds = append(kinds, fmt.Sprintf("%s %T", fn, s))
				_, m := s.(*interp.MatchStmt)
				isMatch = append(isMatch, m)
				callee := ""
				if cs, ok := s.(*interp.CallStmt); ok && cs.Call.Kind == interp.CallUser {
					callee = cs.Call.Name
				}
				callees = append(callees, callee)
			}
			return false
		})
		for i, w := range writes {
			baseWant := want
			if isMatch[i] {
				base := parse(src)
				clearMatchArms(base, w)
				baseWant = run(base)
				if baseWant == "rejected" {
					t.Fatalf("program %d with cleared match arms %d (%s) is rejected", idx, w, kinds[i])
				}
			} else if callees[i] != "" {
				base := parse(src)
				stripFnPrints(base, callees[i])
				baseWant = run(base)
				if baseWant == "rejected" {
					t.Fatalf("program %d with stripped prints in %s (%s) is rejected", idx, callees[i], kinds[i])
				}
			}
			p := parse(src)
			walkStmts(p, func(n int, _ interp.Stmt, _ string) bool { return n == w })
			// Only now, since taking statements away changes the numbers.
			if callees[i] != "" {
				stripFnPrints(p, callees[i])
			}
			total++
			switch run(p) {
			case "rejected":
				t.Fatalf("program %d without statement %d (%s) is rejected", idx, w, kinds[i])
			case baseWant:
				unseen[kinds[i]]++
			default:
				seen++
			}
		}
	}
	if total == 0 || seen*100 < total*minPercent {
		t.Fatalf("%d of %d writes to pools and columns show in the output, want at least %d%%; the others: %v", seen, total, minPercent, unseen)
	}
	t.Logf("%d of %d writes to pools and columns show in the output (%.2f%%); the others: %v",
		seen, total, 100*float64(seen)/float64(total), unseen)
}

// TestRandomLanesStoresObserved deletes each call statement of store4 and
// store8 from the default random programs, one at a time, and checks that both
// widths affect the output and that no reached store in lanes_step is invisible.
func TestRandomLanesStoresObserved(t *testing.T) {
	t.Parallel()
	parse := func(src string) *interp.Program {
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("lex: %v", err)
		}
		p, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return p
	}
	run := func(p *interp.Program) string {
		cp, err := interp.Check(p)
		if err != nil {
			return "rejected"
		}
		var out bytes.Buffer
		stop := interp.Run(cp, interp.RunOptions{VirtualClock: true, WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		}})
		if stop != nil {
			if stop.IsInternal || stop.IsMemErr {
				return "rejected"
			}
			out.WriteString("stop " + stop.Code)
		}
		return out.String()
	}

	type storeSite struct {
		idx  int
		fn   string
		name string
	}
	total := map[string]int{"store4": 0, "store8": 0}
	seen := map[string]int{"store4": 0, "store8": 0}
	unseenLanes := 0
	for i := 0; i < defaultRandomCount; i++ {
		src, _ := generateRandomProgramWithStats(defaultRandomSeed, i)
		if !strings.Contains(src, "store4(") && !strings.Contains(src, "store8(") {
			continue
		}
		whole := parse(src)
		var sites []storeSite
		walkStmts(whole, func(n int, s interp.Stmt, fn string) bool {
			if cs, ok := s.(*interp.CallStmt); ok && (cs.Call.Name == "store4" || cs.Call.Name == "store8") {
				sites = append(sites, storeSite{idx: n, fn: fn, name: cs.Call.Name})
			}
			return false
		})
		if len(sites) == 0 {
			continue
		}
		want := run(whole)
		if want == "rejected" {
			t.Fatalf("program %d is rejected", i)
		}
		for _, site := range sites {
			p := parse(src)
			walkStmts(p, func(n int, _ interp.Stmt, _ string) bool { return n == site.idx })
			got := run(p)
			if got == "rejected" {
				t.Fatalf("program %d without %s at stmt %d (%s) is rejected", i, site.name, site.idx, site.fn)
			}
			total[site.name]++
			if got != want {
				seen[site.name]++
			} else if site.fn == "lanes_step" {
				unseenLanes++
				t.Errorf("program %d: deleting %s in lanes_step (stmt %d) did not change output", i, site.name, site.idx)
			}
		}
	}
	for _, w := range []string{"store4", "store8"} {
		if seen[w] == 0 {
			t.Fatalf("no %s deletion changed the output (total %d)", w, total[w])
		}
	}
	t.Logf("store4: %d/%d observed, store8: %d/%d observed, unseen in lanes_step: %d",
		seen["store4"], total["store4"], seen["store8"], total["store8"], unseenLanes)
}

func exprHasUserCall(e interp.Expr) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *interp.ParenExpr:
		return exprHasUserCall(x.Inner)
	case *interp.UnaryExpr:
		return exprHasUserCall(x.Operand)
	case *interp.BinaryExpr:
		return exprHasUserCall(x.Left) || exprHasUserCall(x.Right)
	case *interp.FieldExpr:
		return exprHasUserCall(x.Base)
	case *interp.IndexExpr:
		return exprHasUserCall(x.Base) || exprHasUserCall(x.Index)
	case *interp.CallExpr:
		if x.Kind == interp.CallUser || x.Kind == interp.CallPrint {
			return true
		}
		for _, a := range x.Args {
			if exprHasUserCall(a) {
				return true
			}
		}
	case *interp.StructLitExpr:
		for _, f := range x.Fields {
			if exprHasUserCall(f.Value) {
				return true
			}
		}
	case *interp.ArrayLitExpr:
		for _, el := range x.Elems {
			if exprHasUserCall(el) {
				return true
			}
		}
	case *interp.CaseValueExpr:
		for _, a := range x.Args {
			if exprHasUserCall(a) {
				return true
			}
		}
	case *interp.QuestionExpr:
		return exprHasUserCall(x.Operand)
	}
	return false
}

// TestRandomViewsWritesObserved deletes each pure assignment in views programs,
// one at a time, and checks that at least half of them change the output (15.7).
// Many others leave the value as it was, such as `&= 7` for a small number.
// Assignments whose RHS calls a user function are skipped so output printed
// inside the RHS is not counted as observing the write.
func TestRandomViewsWritesObserved(t *testing.T) {
	t.Parallel()
	const programs, minPercent = 16, 50
	parse := func(src string) *interp.Program {
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("lex: %v", err)
		}
		p, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return p
	}
	run := func(p *interp.Program) string {
		cp, err := interp.Check(p)
		if err != nil {
			return "rejected"
		}
		var out bytes.Buffer
		stop := interp.Run(cp, interp.RunOptions{VirtualClock: true, WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		}})
		if stop != nil {
			if stop.IsInternal || stop.IsMemErr {
				return "rejected"
			}
			out.WriteString("stop " + stop.Code)
		}
		return out.String()
	}
	total, seen := 0, 0
	for k := 0; k < programs; k++ {
		idx := 2*k + 1 // odd indices use generateViewsProgram
		src := generateRandomProgram(defaultRandomSeed, idx)
		whole := parse(src)
		want := run(whole)
		if want == "rejected" {
			t.Fatalf("views program %d is rejected", idx)
		}
		var writes []int
		walkStmts(whole, func(n int, s interp.Stmt, _ string) bool {
			if as, ok := s.(*interp.AssignStmt); ok && !exprHasUserCall(as.Value) && !exprHasUserCall(as.Target) {
				writes = append(writes, n)
			}
			return false
		})
		for _, w := range writes {
			p := parse(src)
			walkStmts(p, func(n int, _ interp.Stmt, _ string) bool { return n == w })
			total++
			got := run(p)
			if got == "rejected" {
				t.Fatalf("views program %d without assignment %d is rejected", idx, w)
			}
			if got != want {
				seen++
			}
		}
	}
	if total == 0 || seen*100 < total*minPercent {
		t.Fatalf("%d of %d assignments in views programs show in the output (%.1f%%), want at least %d%%",
			seen, total, 100*float64(seen)/float64(max(total, 1)), minPercent)
	}
	t.Logf("%d of %d assignments in views programs show in the output (%.1f%%)",
		seen, total, 100*float64(seen)/float64(max(total, 1)))
}

// TestRandomDefaultV007Coverage checks that the default random programs
// (seed 1, indices 0..defaultRandomCount-1) cover v0.0.7 constructs:
// whole column arguments (21.10), lanes and masks (28), and @noalloc (29).
func TestRandomDefaultV007Coverage(t *testing.T) {
	t.Parallel()
	counts := map[string]int{
		"column_arg_ref": 0,
		"column_arg_mut": 0,
		"f32x4":          0,
		"f32x8":          0,
		"boolx4":         0,
		"boolx8":         0,
		"load4":          0,
		"load8":          0,
		"store4":         0,
		"store8":         0,
		"any_of":         0,
		"all_of":         0,
		"count_of":       0,
		"mask_select":    0,
		"noalloc":        0,
	}
	for i := 0; i < defaultRandomCount; i++ {
		src, _ := generateRandomProgramWithStats(defaultRandomSeed, i)
		if strings.Contains(src, "\n@noalloc\n") || strings.HasPrefix(src, "@noalloc\n") {
			counts["noalloc"]++
		}
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("index %d lex: %v", i, err)
		}
		prog, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("index %d parse: %v", i, err)
		}
		if _, err := interp.Check(prog); err != nil {
			t.Fatalf("index %d check: %v", i, err)
		}
		var walkE func(e interp.Expr)
		walkE = func(e interp.Expr) {
			if e == nil {
				return
			}
			if et := e.GetType(); et != nil {
				switch et.Kind {
				case interp.TyF32x4:
					counts["f32x4"]++
				case interp.TyF32x8:
					counts["f32x8"]++
				case interp.TyBoolx4:
					counts["boolx4"]++
				case interp.TyBoolx8:
					counts["boolx8"]++
				}
			}
			switch x := e.(type) {
			case *interp.ParenExpr:
				walkE(x.Inner)
			case *interp.UnaryExpr:
				walkE(x.Operand)
			case *interp.BinaryExpr:
				walkE(x.Left)
				walkE(x.Right)
			case *interp.FieldExpr:
				walkE(x.Base)
			case *interp.IndexExpr:
				walkE(x.Base)
				walkE(x.Index)
			case *interp.CallExpr:
				switch x.Kind {
				case interp.CallLoad4:
					counts["load4"]++
				case interp.CallLoad8:
					counts["load8"]++
				case interp.CallStore4:
					counts["store4"]++
				case interp.CallStore8:
					counts["store8"]++
				case interp.CallAnyOf:
					counts["any_of"]++
				case interp.CallAllOf:
					counts["all_of"]++
				case interp.CallCountOf:
					counts["count_of"]++
				case interp.CallSelect:
					if len(x.Args) == 3 && x.Args[0].GetType() != nil &&
						(x.Args[0].GetType().Kind == interp.TyBoolx4 || x.Args[0].GetType().Kind == interp.TyBoolx8) {
						counts["mask_select"]++
					}
				}
				for j, a := range x.Args {
					if fe, ok := unwrapParen(a).(*interp.FieldExpr); ok && fe.IsSoaCol {
						if j < len(x.ArgMut) && x.ArgMut[j] {
							counts["column_arg_mut"]++
						} else {
							counts["column_arg_ref"]++
						}
					}
					walkE(a)
				}
			case *interp.StructLitExpr:
				for _, f := range x.Fields {
					walkE(f.Value)
				}
			case *interp.ArrayLitExpr:
				for _, el := range x.Elems {
					walkE(el)
				}
			case *interp.CaseValueExpr:
				for _, a := range x.Args {
					walkE(a)
				}
			case *interp.QuestionExpr:
				walkE(x.Operand)
			}
		}
		var walkS func(s interp.Stmt)
		walkS = func(s interp.Stmt) {
			if s == nil {
				return
			}
			switch st := s.(type) {
			case *interp.Block:
				for _, bs := range st.Stmts {
					walkS(bs)
				}
			case *interp.LetDecl:
				walkE(st.Init)
			case *interp.AssignStmt:
				walkE(st.Target)
				walkE(st.Value)
			case *interp.CallStmt:
				walkE(st.Call)
			case *interp.IfStmt:
				walkE(st.Cond)
				walkS(st.Then)
				walkS(st.Else)
			case *interp.ForRangeStmt:
				walkE(st.Start)
				walkE(st.End)
				walkS(st.Body)
			case *interp.ForCondStmt:
				walkE(st.Cond)
				walkS(st.Body)
			case *interp.ArenaStmt:
				walkE(st.Capacity)
				walkS(st.Body)
			case *interp.ReturnStmt:
				walkE(st.Value)
			case *interp.MatchStmt:
				walkE(st.Subject)
				for _, a := range st.Arms {
					walkS(a.Body)
				}
			case *interp.DeferStmt:
				walkE(st.Call)
			}
		}
		for _, fn := range prog.Funcs {
			walkS(fn.Body)
		}
	}
	t.Logf("default v0.0.7 coverage over %d programs: %v", defaultRandomCount, counts)
	for k, n := range counts {
		if n == 0 {
			t.Errorf("default random programs (count=%d) never emitted %s", defaultRandomCount, k)
		}
	}
}

func TestRandomByteLiteralsVersion(t *testing.T) {
	t.Parallel()
	var sawConst, sawGlobal, sawIndex bool
	for i := 0; i < 60; i++ {
		if i%2 == 1 {
			continue // views generator
		}
		oldSrc := generateRandomProgramForVersion(1, i, "v0.0.7")
		toks, err := interp.Lex([]byte(oldSrc))
		if err != nil {
			t.Fatalf("v0.0.7 index %d lex: %v", i, err)
		}
		for _, tok := range toks {
			if tok.Kind == interp.TokByte {
				t.Fatalf("v0.0.7 index %d emitted byte literal %q", i, tok.Text)
			}
		}

		src := generateRandomProgramForVersion(1, i, "v0.1.0")
		toks, err = interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("v0.1.0 index %d lex: %v\n%s", i, err, src)
		}
		prog, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("v0.1.0 index %d parse: %v\n%s", i, err, src)
		}
		if _, err := interp.Check(prog); err != nil {
			t.Fatalf("v0.1.0 index %d check: %v\n%s", i, err, src)
		}
		if _, err := predictChecks(src, fmt.Sprintf("rand_%d.chi", i)); err != nil {
			t.Fatalf("v0.1.0 index %d predictChecks: %v\n%s", i, err, src)
		}
		for _, g := range prog.Globals {
			if _, ok := g.Init.(*interp.ByteLitExpr); ok {
				sawGlobal = true
			}
		}
		var walkE func(interp.Expr)
		walkE = func(e interp.Expr) {
			if e == nil {
				return
			}
			switch x := e.(type) {
			case *interp.ByteLitExpr:
				sawConst = true
			case *interp.IndexExpr:
				if _, ok := x.Index.(*interp.ByteLitExpr); ok {
					sawIndex = true
				}
				walkE(x.Base)
				walkE(x.Index)
			case *interp.ParenExpr:
				walkE(x.Inner)
			case *interp.UnaryExpr:
				walkE(x.Operand)
			case *interp.BinaryExpr:
				walkE(x.Left)
				walkE(x.Right)
			case *interp.FieldExpr:
				walkE(x.Base)
			case *interp.CallExpr:
				for _, a := range x.Args {
					walkE(a)
				}
			case *interp.StructLitExpr:
				for _, f := range x.Fields {
					walkE(f.Value)
				}
			case *interp.ArrayLitExpr:
				for _, el := range x.Elems {
					walkE(el)
				}
			case *interp.CaseValueExpr:
				for _, a := range x.Args {
					walkE(a)
				}
			case *interp.QuestionExpr:
				walkE(x.Operand)
			}
		}
		walkStmts(prog, func(_ int, s interp.Stmt, _ string) bool {
			switch st := s.(type) {
			case *interp.LetDecl:
				walkE(st.Init)
			case *interp.AssignStmt:
				walkE(st.Target)
				walkE(st.Value)
			case *interp.CallStmt:
				walkE(st.Call)
			case *interp.ReturnStmt:
				walkE(st.Value)
			}
			return false
		})
	}
	if !sawConst || !sawGlobal || !sawIndex {
		t.Fatalf("v0.1.0 random generator missing byte literals: const=%v global=%v index=%v", sawConst, sawGlobal, sawIndex)
	}
}
