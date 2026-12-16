package tests

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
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
	for _, dir := range []string{compilerDir, interpDir} {
		if info, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			t.Skipf("implementation not present at %s", dir)
		} else if err != nil || !info.IsDir() {
			t.Fatalf("invalid implementation dir %s: %v", dir, err)
		}
	}

	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	timeout := defaultProcessTimeout
	if cfg.sanitize != sanitizeNone {
		timeout = sanitizeProcessTimeout
	}
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: timeout, sanitize: cfg.sanitize}
	interpRunner := testRunner{kind: implInterp, bin: interpBin, timeout: timeout}

	indices := []int{cfg.only}
	if !cfg.hasOnly {
		indices = make([]int, cfg.count)
		for i := range indices {
			indices[i] = i
		}
	}
	for _, idx := range indices {
		idx := idx
		t.Run(fmt.Sprintf("seed_%d/idx_%d", cfg.seed, idx), func(t *testing.T) {
			t.Parallel()
			src := generateRandomProgram(cfg.seed, idx)
			fileName := fmt.Sprintf("rand_%d.chi", idx)
			workDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(workDir, fileName), []byte(src), 0o644); err != nil {
				t.Fatalf("writing %s: %v", fileName, err)
			}
			repro := fmt.Sprintf("CC=%q CHIDOLI_SANITIZE=%q CHIDOLI_RANDOM_SEED=%d CHIDOLI_RANDOM_ONLY=%d go test -v -run TestRandomDifferential ./tests/",
				os.Getenv("CC"), os.Getenv("CHIDOLI_SANITIZE"), cfg.seed, idx)
			exePath, err := compRunner.buildCompiledExe(workDir, fileName)
			if err != nil {
				t.Fatalf("compiler rejected generated program (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
					cfg.seed, idx, repro, err, src)
			}
			cRes := compRunner.runCompiledExe(workDir, exePath)
			iRes := interpRunner.execCmd(workDir, interpRunner.bin, fileName, "--virtual-clock")
			if isASanReport(cRes.stderr) {
				t.Fatalf("AddressSanitizer report (seed=%d, index=%d)\nreproduce: %s\nexit=%d\nasan report (first lines):\n%s\nprogram:\n%s",
					cfg.seed, idx, repro, cRes.exitCode, firstLines(cRes.stderr, 10), src)
			}
			if cRes.timedOut || cRes.startErr != nil || iRes.timedOut || iRes.startErr != nil {
				t.Fatalf("execution error (seed=%d, index=%d)\nreproduce: %s\ncompiler: exit=%d timedOut=%v err=%v stderr[1]=%q\ninterp:   exit=%d timedOut=%v err=%v stderr[1]=%q\nprogram:\n%s",
					cfg.seed, idx, repro, cRes.exitCode, cRes.timedOut, cRes.startErr, firstLine(cRes.stderr),
					iRes.exitCode, iRes.timedOut, iRes.startErr, firstLine(iRes.stderr), src)
			}
			if cRes.exitCode != iRes.exitCode || cRes.stdout != iRes.stdout ||
				normalizeStderrFirstLine(cRes.stderr) != normalizeStderrFirstLine(iRes.stderr) {
				t.Fatalf("mismatch (seed=%d, index=%d)\nreproduce: %s\ncompiler: exit=%d stderr[1]=%q\ninterp:   exit=%d stderr[1]=%q\nstdout diff (want=interp, got=compiler):\n%s\nprogram:\n%s",
					cfg.seed, idx, repro, cRes.exitCode, firstLine(cRes.stderr),
					iRes.exitCode, firstLine(iRes.stderr), diffOutput(iRes.stdout, cRes.stdout), src)
			}
		})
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
		"struct ", "[2][g_len]", "copy(", "filled(", "zeroed()", "select(", ".len",
		"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=",
		"if ", "} else if ", "} else {", "for ", " in 0..", "for {", "break", "continue",
		"fn f0(", "-> ", "let g_len: i64 = g_base + 1", "print(",
		"-128", "127", "255", "-32768", "65535", "-2147483648", "4294967295",
		"-9223372036854775808", "18446744073709551615",
		"0.0 / 0.0", "1.0 / 0.0", "-1.0 / 0.0", "-0.0",
		"arena ", "alloc_zeroed(", "alloc_filled(", "alloc_list(",
		"append(", "clear(", "copy_string(", "is_utf8(",
		"ref ", "mut ", "List[", "[]", "str", `\u{`, `""`,
	}
	seen := make([]bool, len(required))
	progs := make([]string, sampleN)
	var totStmts, totFuncs, totStructs, totGlobals, maxNest, structProgs int
	minStmts, maxStmts := 1<<30, 0
	for i := 0; i < sampleN; i++ {
		progs[i] = generateRandomProgram(1, i)
		for j, tok := range required {
			if !seen[j] && strings.Contains(progs[i], tok) {
				seen[j] = true
			}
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
	if testing.Short() {
		return
	}
	const interpDir = "../interp/cmd/interp"
	if _, err := os.Stat(interpDir); errors.Is(err, os.ErrNotExist) {
		t.Skip("interpreter not present")
	}
	interpBin := buildImpl(t, interpDir, "interp")
	runner := testRunner{kind: implInterp, bin: interpBin, timeout: defaultProcessTimeout}

	stopCodes := []string{"R0101", "R0102", "R0103", "R0104", "R0201", "R0501", "R0502", "R0503", "R0504", "R0505"}
	var stops atomic.Int64
	var stopKinds [10]atomic.Int64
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
				res := runner.execCmd(dir, interpBin, fn, "--virtual-clock")
				if res.timedOut || res.startErr != nil || (res.exitCode != 0 && res.exitCode != 101) {
					t.Fatalf("program %d: exit=%d timedOut=%v err=%v stderr=%q", i, res.exitCode, res.timedOut, res.startErr, firstLine(res.stderr))
				}
				if res.exitCode == 101 {
					stops.Add(1)
					line := firstLine(res.stderr)
					for k, code := range stopCodes {
						if strings.Contains(line, code) {
							stopKinds[k].Add(1)
						}
					}
				}
			})
		}
	})
	share := float64(stops.Load()) / float64(sampleN)
	t.Logf("stop share over %d programs: %d/%d (%.1f%%) [R0101=%d R0102=%d R0103=%d R0104=%d R0201=%d R0501=%d R0502=%d R0503=%d R0504=%d R0505=%d]",
		sampleN, stops.Load(), sampleN, share*100,
		stopKinds[0].Load(), stopKinds[1].Load(), stopKinds[2].Load(), stopKinds[3].Load(), stopKinds[4].Load(),
		stopKinds[5].Load(), stopKinds[6].Load(), stopKinds[7].Load(), stopKinds[8].Load(), stopKinds[9].Load())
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
