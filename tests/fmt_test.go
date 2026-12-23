package tests

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

func fmtSectionEntryFor(version string) string {
	return version + "/16/"
}

func versionRelativePath(relPath string) string {
	if _, rest, ok := strings.Cut(relPath, "/"); ok {
		return rest
	}
	return relPath
}

var fmtPairNameRe = regexp.MustCompile(`^[a-z0-9]+(_[a-z0-9]+)*$`)

// nonCanonicalConformanceTests lists the run, stop, and later-phase tests
// (relative to their version directory) that intentionally do not use the
// canonical layout of 16.2. line is the one fmt --check names (16.4).
// Keep this slice sorted by path. An entry may exist in only one version: it
// applies to the versions that have the file (and must exist in at least one).
var nonCanonicalConformanceTests = []struct {
	path   string
	line   int
	reason string
}{
	{"02/crlf_line_endings.chi", 1, "rule 16.2 Line endings (CRLF instead of LF)"},
	{"02/no_final_newline.chi", 8, "rule 16.2 Line endings (missing final newline)"},
	{"03/empty_blocks_and_else_if.chi", 17, "rule 16.2 Block braces ({ } instead of {}); line 19: rule 16.2 Blank lines (blank line before })"},
	{"03/match_arm_empty_forms_valid.chi", 17, "rule 16.2 Block braces ({ } instead of {}, the point of the test); line 18: rule 16.2 Block braces ({ and } on two lines for a body with nothing in it)"},
	{"03/union_empty_space_braces.chi", 3, "rule 16.2 Block braces (union Empty { } instead of {}, the point of the test)"},
	{"06/literal_range_valid.chi", 18, "rule 16.2 Spaces (a space after a unary -, the point of the test)"},
}

// nonCanonicalEntryExists reports whether a file of nonCanonicalConformanceTests
// (relative to its version directory) exists in at least one version.
func nonCanonicalEntryExists(path string) bool {
	for _, v := range suiteVersions {
		if _, err := os.Stat(filepath.Join(v, path)); err == nil {
			return true
		}
	}
	return false
}

const maxIdentLimit = 255 // 12.6 identifier length limit

var (
	e9001GlobalLetRe = regexp.MustCompile(`^let ([A-Za-z_]\w*)`)
	e9001ImportRe    = regexp.MustCompile(`^import ([A-Za-z_]\w*)`)
)

func anchorLine(src []byte, line, col int) (string, error) {
	if line < 1 || col < 1 {
		return "", fmt.Errorf("invalid anchor line %d column %d", line, col)
	}
	lines := strings.Split(string(src), "\n")
	if line > len(lines) {
		return "", fmt.Errorf("anchor line %d column %d out of range", line, col)
	}
	text := strings.TrimSuffix(lines[line-1], "\r")
	if col > len(text) {
		return "", fmt.Errorf("anchor line %d column %d out of range", line, col)
	}
	return text, nil
}

func isSwizzleName(name string) bool {
	if len(name) < 2 || len(name) > 4 {
		return false
	}
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case 'x', 'y', 'z', 'w':
		default:
			return false
		}
	}
	return true
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func hasTargetFollow(s string) bool {
	s = strings.TrimLeft(s, " ")
	if s == "" {
		return false
	}
	if s[0] == ',' || s[0] == ')' {
		return true
	}
	for _, op := range []string{"<<=", ">>=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^="} {
		if strings.HasPrefix(s, op) {
			return true
		}
	}
	return s[0] == '=' && (len(s) == 1 || s[1] != '=')
}

// isPhase5E5008 reports whether the E5008 error at 1-based (line, col) in src
// is a phase 5 .len or swizzle error (3.7, 3.14, 13.3, 22.6) rather than a
// phase 3 shape error.
func isPhase5E5008(src []byte, line, col int) (bool, error) {
	text, err := anchorLine(src, line, col)
	if err != nil {
		return false, err
	}
	s := text[col-1:]
	if len(s) == 0 || s[0] < 'a' || s[0] > 'z' {
		return false, nil
	}
	i := 1
	for i < len(s) && isWordByte(s[i]) {
		i++
	}
	hasLenOrSwizzle := false
path:
	for i < len(s) {
		switch s[i] {
		case '.':
			i++
			start := i
			for i < len(s) && isWordByte(s[i]) {
				i++
			}
			if i == start {
				return false, nil
			}
			field := s[start:i]
			if field == "len" || isSwizzleName(field) {
				hasLenOrSwizzle = true
			}
		case '[':
			depth := 1
			for i++; i < len(s) && depth > 0; i++ {
				if s[i] == '[' {
					depth++
				} else if s[i] == ']' {
					depth--
				}
			}
			if depth != 0 {
				return false, fmt.Errorf("E5008 anchor at line %d column %d has unclosed index bracket", line, col)
			}
		default:
			break path
		}
	}
	if !hasTargetFollow(s[i:]) {
		return false, nil
	}
	if hasLenOrSwizzle {
		return true, nil
	}
	return false, fmt.Errorf("E5008 anchor at line %d column %d is a target path without .len or swizzle", line, col)
}

// isPhase4GlobalConstE9001 reports whether the E9001 error at 1-based
// (line, col) in src is the phase 4 global constant size limit (12.6, 13.3):
// a top-level let declaration at column 1 whose name is within the limit.
func isPhase4GlobalConstE9001(src []byte, line, col int) (bool, error) {
	text, err := anchorLine(src, line, col)
	if err != nil {
		return false, err
	}
	if col != 5 {
		return false, nil
	}
	m := e9001GlobalLetRe.FindStringSubmatch(text)
	return m != nil && len(m[1]) <= maxIdentLimit, nil
}

// isPhase3ModuleLimitE9001 reports whether the E9001 error at 1-based (line, col)
// in src is the 1,024-module limit of 23.3, which fmt does not check (23.14):
// an import declaration anchored at its module name, within the identifier limit.
func isPhase3ModuleLimitE9001(src []byte, line, col int) (bool, error) {
	text, err := anchorLine(src, line, col)
	if err != nil {
		return false, err
	}
	if col != 8 {
		return false, nil
	}
	m := e9001ImportRe.FindStringSubmatch(text)
	return m != nil && len(m[1]) <= maxIdentLimit, nil
}

// isPhase7ColumnLimitE9001 reports whether the E9001 error at 1-based (line, col)
// in src is the phase 7 column limit of 12.6, anchored at the word "soa".
func isPhase7ColumnLimitE9001(src []byte, line, col int) (bool, error) {
	text, err := anchorLine(src, line, col)
	if err != nil {
		return false, err
	}
	rest := text[col-1:]
	if !strings.HasPrefix(rest, "soa") {
		return false, nil
	}
	return len(rest) == 3 || !isWordByte(rest[3]), nil
}

func isPhase1To3Error(src []byte, hdr testHeader) (bool, error) {
	_, ok, err := isPhase1To3ErrorForFile(src, "", false, hdr)
	return ok, err
}

// isPhase1To3ErrorForFile reports whether the file fileName (with source src)
// has an expected phase 1-3 error on its own when formatted by `chidoli fmt`
// (15.5, 15.7, 23.14). Neither an error in another module nor a 23.3 limit
// across modules is expected.
func isPhase1To3ErrorForFile(src []byte, fileName string, isMulti bool, hdr testHeader) (expectedError, bool, error) {
	if hdr.kind != expectCompileError {
		return expectedError{}, false, nil
	}
	first := expectedError{file: hdr.file, code: hdr.code, line: hdr.line, column: hdr.column}
	if len(hdr.errors) > 0 {
		first = hdr.errors[0]
	}
	if isMulti {
		if fileName == "main.chi" {
			if first.file != "" {
				return expectedError{}, false, nil
			}
		} else if first.file != fileName {
			return expectedError{}, false, nil
		}
	}
	switch {
	case strings.HasPrefix(first.code, "E1"), strings.HasPrefix(first.code, "E2"):
		return first, true, nil
	case first.code == "E5008":
		isPhase5, err := isPhase5E5008(src, first.line, first.column)
		if err != nil {
			return expectedError{}, false, err
		}
		return first, !isPhase5, nil
	case first.code == "E9001":
		isGlobalConst, err := isPhase4GlobalConstE9001(src, first.line, first.column)
		if err != nil {
			return expectedError{}, false, err
		}
		if isGlobalConst {
			return expectedError{}, false, nil
		}
		isModLimit, err := isPhase3ModuleLimitE9001(src, first.line, first.column)
		if err != nil {
			return expectedError{}, false, err
		}
		if isModLimit {
			return expectedError{}, false, nil
		}
		isColLimit, err := isPhase7ColumnLimitE9001(src, first.line, first.column)
		if err != nil {
			return expectedError{}, false, err
		}
		return first, !isColLimit, nil
	default:
		return expectedError{}, false, nil
	}
}

// setupListedTest builds the compiler for the tests behind a special line of its
// list. It skips the test if the line is missing, unless CHIDOLI_ALL=1.
func setupListedTest(t *testing.T, entry string) (runner testRunner, listed bool) {
	t.Helper()

	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)

	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}

	listed = required[entry]
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	requireAll := os.Getenv("CHIDOLI_REQUIRE_ALL") == "1"
	if !listed && requireAll {
		if err := reportMissingConformance(listFile, implCompiler, []string{entry}, true, os.Stderr); err != nil {
			t.Fatal(err)
		}
	}
	if !listed && !runAll {
		t.Skipf("%s not listed in %s; set CHIDOLI_ALL=1 to run", entry, listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	return testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}, listed
}

// setupFmtVersions builds the compiler for formatter tests across all versions
// in suiteVersions. It skips if no version's 16/ section is listed and
// CHIDOLI_ALL=1 is not set.
func setupFmtVersions(t *testing.T) (runner testRunner, required map[string]bool, anyListed, runAll bool) {
	t.Helper()

	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)

	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err = loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}

	runAll = os.Getenv("CHIDOLI_ALL") == "1"
	requireAll := os.Getenv("CHIDOLI_REQUIRE_ALL") == "1"

	for _, v := range suiteVersions {
		if required[fmtSectionEntryFor(v)] {
			anyListed = true
		}
	}
	missing, err := findMissingFmtVersions(allTests, required, discoverFmtPairs)
	if err != nil {
		t.Fatal(err)
	}
	if err := reportMissingConformance(listFile, implCompiler, missing, requireAll, os.Stderr); err != nil {
		t.Fatal(err)
	}
	if !anyListed && !runAll {
		t.Skipf("no <version>/16/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	return testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}, required, anyListed, runAll
}

func failListed(t *testing.T, listed bool, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if !listed {
		t.Skip(err.Error())
	}
	t.Fatal(err.Error())
}

// firstDiffLine returns the 1-based line number in in of the first byte that
// differs from out, or the last line of in if in is only too short (16.4).
func firstDiffLine(in, out []byte) int {
	n := len(in)
	if len(out) < n {
		n = len(out)
	}
	for i := 0; i < n; i++ {
		if in[i] != out[i] {
			return bytes.Count(in[:i], []byte{'\n'}) + 1
		}
	}
	if len(in) > len(out) {
		return bytes.Count(in[:n], []byte{'\n'}) + 1
	}
	if len(in) == 0 {
		return 1
	}
	if in[len(in)-1] == '\n' {
		return bytes.Count(in[:len(in)-1], []byte{'\n'}) + 1
	}
	return bytes.Count(in, []byte{'\n'}) + 1
}

func checkSingleLayoutLine(res execResult, wantPrefix string) error {
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if strings.Count(res.stderr, "\n") != 1 || !strings.HasSuffix(res.stderr, "\n") {
		return errors.New(formatFailure("expected exactly one stderr line", res, nil))
	}
	line := strings.TrimSuffix(strings.TrimSuffix(res.stderr, "\n"), "\r")
	if !strings.HasPrefix(line, wantPrefix) {
		return errors.New(formatFailure(fmt.Sprintf("stderr does not start with %q", wantPrefix), res, nil))
	}
	if rest := strings.TrimPrefix(line, wantPrefix); !strings.HasPrefix(rest, " ") || strings.TrimSpace(rest[1:]) == "" {
		return errors.New(formatFailure("stderr has no space and message after layout line (16.4)", res, nil))
	}
	return nil
}

func checkCleanSuccess(r testRunner, res execResult, phase string) error {
	if err := r.checkExecOK(res, 0, phase, nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if res.stderr != "" {
		return errors.New(formatFailure("expected empty stderr", res, nil))
	}
	return nil
}

func checkDirFiles(dir string, want ...string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	wantCopy := append([]string(nil), want...)
	sort.Strings(wantCopy)
	if len(got) != len(wantCopy) {
		return fmt.Errorf("dir %s entries = %v, want %v", dir, got, wantCopy)
	}
	for i := range got {
		if got[i] != wantCopy[i] {
			return fmt.Errorf("dir %s entries = %v, want %v", dir, got, wantCopy)
		}
	}
	return nil
}

func discoverFmtPairs(sectionEntry string) ([]string, error) {
	entries, err := os.ReadDir(sectionEntry)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".in") {
			names = append(names, strings.TrimSuffix(e.Name(), ".in"))
		}
	}
	sort.Strings(names)
	return names, nil
}

// findMissingFmtVersions returns the missing formatter pair paths across the
// versions checked for the compiler: the current version and also the newest
// version in suiteVersions that has a listed test in required.
func findMissingFmtVersions(allTests []string, required map[string]bool, pairsFor func(string) ([]string, error)) ([]string, error) {
	checked := compilerCheckedVersions(allTests, required)
	var missing []string
	for _, v := range suiteVersions {
		entry := fmtSectionEntryFor(v)
		if required[entry] || !checked[v] {
			continue
		}
		pairs, err := pairsFor(entry)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("discovering fmt pairs in %s: %w", entry, err)
		}
		missing = append(missing, findMissingFmtPairs(entry, pairs, false)...)
	}
	return missing, nil
}

// findMissingFmtPairs returns every formatter pair path when the formatter
// section is not listed in compiler/conformance.txt.
func findMissingFmtPairs(sectionEntry string, pairs []string, listed bool) []string {
	if listed || len(pairs) == 0 {
		return nil
	}
	missing := make([]string, len(pairs))
	for i, name := range pairs {
		missing[i] = sectionEntry + name
	}
	sort.Strings(missing)
	return missing
}

// TestFmtPairsStructure always runs to verify tests/<version>/16/ contains only
// matching <name>.in / <name>.out pairs following rule 15.1 naming.
func TestFmtPairsStructure(t *testing.T) {
	t.Parallel()

	for _, version := range suiteVersions {
		sectionEntry := fmtSectionEntryFor(version)
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			entries, err := os.ReadDir(sectionEntry)
			if errors.Is(err, os.ErrNotExist) {
				t.Skipf("no pairs in %s yet", sectionEntry)
			}
			if err != nil {
				t.Fatalf("reading %s: %v", sectionEntry, err)
			}
			hasIn := make(map[string]bool)
			hasOut := make(map[string]bool)
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() {
					t.Errorf("%s%s: unexpected subdirectory", sectionEntry, name)
					continue
				}
				switch {
				case strings.HasSuffix(name, ".in"):
					stem := strings.TrimSuffix(name, ".in")
					if !fmtPairNameRe.MatchString(stem) {
						t.Errorf("%s%s: name must be lower case words joined by '_'", sectionEntry, name)
					}
					hasIn[stem] = true
				case strings.HasSuffix(name, ".out"):
					stem := strings.TrimSuffix(name, ".out")
					if !fmtPairNameRe.MatchString(stem) {
						t.Errorf("%s%s: name must be lower case words joined by '_'", sectionEntry, name)
					}
					hasOut[stem] = true
				default:
					t.Errorf("%s%s: unexpected file (only .in and .out allowed)", sectionEntry, name)
				}
			}
			if len(hasIn) == 0 {
				t.Fatalf("no .in files found in %s", sectionEntry)
			}
			for stem := range hasIn {
				if !hasOut[stem] {
					t.Errorf("%s%s.in: missing matching .out file", sectionEntry, stem)
				}
			}
			for stem := range hasOut {
				if !hasIn[stem] {
					t.Errorf("%s%s.out: missing matching .in file", sectionEntry, stem)
				}
			}
		})
	}
}

func TestFirstDiffLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in, out string
		want    int
	}{
		{"a\nb\nc\n", "a\nx\nc\n", 2},
		{" \n \n", "", 1},
		{"a\n\n\n", "a\n", 2},
		{"a\nb", "a\nb\n", 2},
		{"a\nb\n", "a\nb\nc\n", 2},
	} {
		if got := firstDiffLine([]byte(tc.in), []byte(tc.out)); got != tc.want {
			t.Errorf("firstDiffLine(%q, %q) = %d, want %d", tc.in, tc.out, got, tc.want)
		}
	}
}

func TestParseConformanceListFmtSection(t *testing.T) {
	t.Parallel()
	var all []string
	for _, v := range suiteVersions {
		all = append(all, v+"/02/a.chi")
	}

	// Every version of suiteVersions has its line.
	for _, v := range suiteVersions {
		entry := fmtSectionEntryFor(v)
		got, err := parseConformanceListMode(entry+"\n", all, true)
		if err != nil || !got[entry] {
			t.Fatalf("compiler list with %s: got (%v, %v), want %s listed", entry, got, err, entry)
		}
		if _, err := parseConformanceList(entry+"\n", all); err == nil {
			t.Fatalf("expected non-compiler list with %s to fail", entry)
		}
	}
}

func TestFmtPairs(t *testing.T) {
	runner, required, _, runAll := setupFmtVersions(t)

	for _, version := range suiteVersions {
		sectionEntry := fmtSectionEntryFor(version)
		listed := required[sectionEntry]
		if !listed && !runAll {
			continue
		}
		pairs, err := discoverFmtPairs(sectionEntry)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("discovering fmt pairs in %s: %v", sectionEntry, err)
		}

		for _, name := range pairs {
			name := name
			t.Run(sectionEntry+name, func(t *testing.T) {
				t.Parallel()
				inBytes, err := os.ReadFile(filepath.Join(sectionEntry, name+".in"))
				if err != nil {
					t.Fatalf("reading .in: %v", err)
				}
				outBytes, err := os.ReadFile(filepath.Join(sectionEntry, name+".out"))
				if err != nil {
					t.Fatalf("reading .out: %v", err)
				}

				dir := t.TempDir()
				chiName := name + ".chi"
				chiPath := filepath.Join(dir, chiName)
				if err := os.WriteFile(chiPath, inBytes, 0o644); err != nil {
					t.Fatalf("writing %s: %v", chiPath, err)
				}

				if !bytes.Equal(inBytes, outBytes) {
					checkRes := runner.execCmd(dir, runner.bin, "fmt", "--check", chiName)
					failListed(t, listed, runner.checkExecOK(checkRes, 1, "fmt --check", nil))
					wantPrefix := fmt.Sprintf("layout %s:%d:", chiName, firstDiffLine(inBytes, outBytes))
					failListed(t, listed, checkSingleLayoutLine(checkRes, wantPrefix))
					got, err := os.ReadFile(chiPath)
					if err != nil || !bytes.Equal(got, inBytes) {
						t.Fatalf("fmt --check modified %s (err=%v)", chiName, err)
					}
				}

				fmtRes := runner.execCmd(dir, runner.bin, "fmt", chiName)
				failListed(t, listed, checkCleanSuccess(runner, fmtRes, "fmt"))
				got, err := os.ReadFile(chiPath)
				if err != nil {
					t.Fatalf("reading formatted %s: %v", chiName, err)
				}
				if !bytes.Equal(got, outBytes) {
					failListed(t, listed, fmt.Errorf("%s: formatted bytes differ from %s.out\ngot:\n%q\nwant:\n%q", chiName, name, got, outBytes))
				}

				fmtAgain := runner.execCmd(dir, runner.bin, "fmt", chiName)
				failListed(t, listed, checkCleanSuccess(runner, fmtAgain, "fmt (idempotent)"))
				gotAgain, err := os.ReadFile(chiPath)
				if err != nil {
					t.Fatalf("reading re-formatted %s: %v", chiName, err)
				}
				if !bytes.Equal(gotAgain, outBytes) {
					failListed(t, listed, fmt.Errorf("%s: second fmt changed bytes", chiName))
				}

				checkOut := runner.execCmd(dir, runner.bin, "fmt", "--check", chiName)
				failListed(t, listed, checkCleanSuccess(runner, checkOut, "fmt --check (.out)"))
			})
		}
	}
}

func TestFmtConformanceCorpus(t *testing.T) {
	runner, required, _, runAll := setupFmtVersions(t)

	for _, version := range suiteVersions {
		sectionEntry := fmtSectionEntryFor(version)
		listed := required[sectionEntry]
		if !listed && !runAll {
			continue
		}

		allVersionTests, err := discoverTests(version)
		if err != nil {
			t.Fatalf("discovering %s tests: %v", version, err)
		}
		testSet := make(map[string]bool, len(allVersionTests))
		for _, p := range allVersionTests {
			files, err := testModuleFiles(p)
			if err != nil {
				t.Fatalf("listing module files of %s: %v", p, err)
			}
			for _, f := range files {
				testSet[versionRelativePath(f)] = true
			}
		}

		nonCanonical := make(map[string]int, len(nonCanonicalConformanceTests))
		prev := ""
		for _, entry := range nonCanonicalConformanceTests {
			if entry.path <= prev {
				t.Fatalf("nonCanonicalConformanceTests not strictly sorted at %q", entry.path)
			}
			prev = entry.path
			if !testSet[entry.path] {
				if !nonCanonicalEntryExists(entry.path) {
					t.Fatalf("nonCanonicalConformanceTests entry %q does not exist in any version", entry.path)
				}
				continue
			}
			nonCanonical[entry.path] = entry.line
		}

		for _, relPath := range allVersionTests {
			relPath := relPath
			raw, err := os.ReadFile(relPath)
			if err != nil {
				t.Fatalf("reading %s: %v", relPath, err)
			}
			hdr, issues := parseTestHeader(raw)
			if len(issues) > 0 {
				t.Fatalf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
			}
			files, err := testModuleFiles(relPath)
			if err != nil {
				t.Fatalf("listing module files of %s: %v", relPath, err)
			}

			for _, fileRelPath := range files {
				fileRelPath := fileRelPath
				fileRaw := raw
				if fileRelPath != relPath {
					fileRaw, err = os.ReadFile(fileRelPath)
					if err != nil {
						t.Fatalf("reading %s: %v", fileRelPath, err)
					}
				}
				t.Run(fileRelPath, func(t *testing.T) {
					t.Parallel()
					failListed(t, listed, runFmtCorpusFile(runner, t.TempDir(), relPath, fileRelPath, fileRaw, hdr, nonCanonical[versionRelativePath(fileRelPath)]))
				})
			}
		}
	}
}

// runFmtCorpusFile runs `chidoli fmt` / `chidoli fmt --check` on one file of a
// conformance test by itself (15.5, 15.7, 23.14), without copying any other
// module into the working directory.
func runFmtCorpusFile(runner testRunner, workDir, testRelPath, fileRelPath string, fileRaw []byte, hdr testHeader, nonCanonicalLine int) error {
	baseName := filepath.Base(fileRelPath)
	isMulti := isMultiModuleTest(testRelPath)
	wantErr, phase1To3, err := isPhase1To3ErrorForFile(fileRaw, baseName, isMulti, hdr)
	if err != nil {
		return fmt.Errorf("%s: %w", fileRelPath, err)
	}
	if phase1To3 {
		fileHdr := testHeader{
			kind:   expectCompileError,
			file:   wantErr.file,
			code:   wantErr.code,
			line:   wantErr.line,
			column: wantErr.column,
			errors: []expectedError{wantErr},
		}
		for idx, args := range [][]string{{"fmt", baseName}, {"fmt", "--check", baseName}} {
			dir := filepath.Join(workDir, fmt.Sprintf("run_%d", idx))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			p := filepath.Join(dir, baseName)
			if err := os.WriteFile(p, fileRaw, 0o644); err != nil {
				return fmt.Errorf("writing %s: %w", p, err)
			}
			res := runner.execCmd(dir, runner.bin, args...)
			if err := checkFmtCompileError(runner, res, strings.Join(args, " "), baseName, testRelPath, fileHdr); err != nil {
				return err
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, fileRaw) {
				return fmt.Errorf("%s modified %s (err=%v)", strings.Join(args, " "), baseName, err)
			}
		}
		return nil
	}

	p := filepath.Join(workDir, baseName)
	if err := os.WriteFile(p, fileRaw, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", p, err)
	}
	res := runner.execCmd(workDir, runner.bin, "fmt", "--check", baseName)
	if nonCanonicalLine > 0 {
		if err := runner.checkExecOK(res, 1, "fmt --check", nil); err != nil {
			return err
		}
		return checkSingleLayoutLine(res, fmt.Sprintf("layout %s:%d:", baseName, nonCanonicalLine))
	}
	return checkCleanSuccess(runner, res, "fmt --check")
}

func TestFmtCLI(t *testing.T) {
	runner, _, listed, _ := setupFmtVersions(t)

	const (
		canonicalSrc    = "fn main() {\n    print(1)\n}\n"
		nonCanonicalSrc = "fn main() {\n  print(1)\n}\n"
	)

	t.Run("canonical_preserves_mtime", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "a.chi")
		writeCLIFile(t, p, canonicalSrc)
		oldTime := time.Now().Add(-30 * time.Second).Truncate(time.Second)
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatalf("Chtimes: %v", err)
		}
		for _, args := range [][]string{{"fmt", "--check", "a.chi"}, {"fmt", "a.chi"}} {
			phase := strings.Join(args, " ")
			res := runner.execCmd(dir, runner.bin, args...)
			failListed(t, listed, checkCleanSuccess(runner, res, phase))
			info, err := os.Stat(p)
			if err != nil {
				t.Fatalf("Stat: %v", err)
			}
			if !info.ModTime().Equal(oldTime) {
				failListed(t, listed, fmt.Errorf("%s: ModTime = %v, want %v (canonical file was rewritten)", phase, info.ModTime(), oldTime))
			}
			got, err := os.ReadFile(p)
			if err != nil || string(got) != canonicalSrc {
				t.Fatalf("%s changed a.chi (err=%v)", phase, err)
			}
			failListed(t, listed, checkDirFiles(dir, "a.chi"))
		}
	})

	t.Run("canonical_readonly_file_and_dir", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test as root")
		}
		dir := t.TempDir()
		roDir := filepath.Join(dir, "ro")
		if err := os.Mkdir(roDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
		p := filepath.Join(roDir, "a.chi")
		writeCLIFile(t, p, canonicalSrc)
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatalf("Chmod file: %v", err)
		}
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatalf("Chmod dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", filepath.Join("ro", "a.chi"))
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		failListed(t, listed, checkDirFiles(roDir, "a.chi"))
	})

	t.Run("preserves_mode_0640", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "a.chi")
		writeCLIFile(t, p, nonCanonicalSrc)
		if err := os.Chmod(p, 0o640); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", "a.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if got := info.Mode().Perm(); got != fs.FileMode(0o640) {
			failListed(t, listed, fmt.Errorf("mode = %04o, want 0640", got))
		}
		failListed(t, listed, checkDirFiles(dir, "a.chi"))
	})

	t.Run("symlink_updates_target_and_keeps_link", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		target := filepath.Join(dir, "target.chi")
		link := filepath.Join(dir, "link.chi")
		writeCLIFile(t, target, nonCanonicalSrc)
		if err := os.Symlink("target.chi", link); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", "link.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		linfo, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("Lstat: %v", err)
		}
		if linfo.Mode()&os.ModeSymlink == 0 {
			failListed(t, listed, errors.New("link.chi is no longer a symbolic link"))
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != canonicalSrc {
			failListed(t, listed, fmt.Errorf("target.chi = %q (err=%v), want %q", got, err, canonicalSrc))
		}
		failListed(t, listed, checkDirFiles(dir, "link.chi", "target.chi"))
	})

	t.Run("hardlink_other_keeps_old_contents", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		a := filepath.Join(dir, "a.chi")
		b := filepath.Join(dir, "b.chi")
		writeCLIFile(t, a, nonCanonicalSrc)
		if err := os.Link(a, b); err != nil {
			t.Fatalf("Link: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", "a.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		gotA, err := os.ReadFile(a)
		if err != nil || string(gotA) != canonicalSrc {
			failListed(t, listed, fmt.Errorf("a.chi = %q (err=%v), want %q", gotA, err, canonicalSrc))
		}
		gotB, err := os.ReadFile(b)
		if err != nil || string(gotB) != nonCanonicalSrc {
			failListed(t, listed, fmt.Errorf("b.chi = %q (err=%v), want %q", gotB, err, nonCanonicalSrc))
		}
		failListed(t, listed, checkDirFiles(dir, "a.chi", "b.chi"))
	})

	t.Run("readonly_file_needs_change", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test as root")
		}
		dir := t.TempDir()
		p := filepath.Join(dir, "a.chi")
		writeCLIFile(t, p, nonCanonicalSrc)
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
		res := runner.execCmd(dir, runner.bin, "fmt", "a.chi")
		failListed(t, listed, runner.checkExecOK(res, 2, "fmt", nil))
		got, err := os.ReadFile(p)
		if err != nil || string(got) != nonCanonicalSrc {
			t.Fatalf("a.chi changed or removed (err=%v)", err)
		}
		failListed(t, listed, checkDirFiles(dir, "a.chi"))
	})

	t.Run("readonly_dir_needs_change", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test as root")
		}
		dir := t.TempDir()
		roDir := filepath.Join(dir, "ro")
		if err := os.Mkdir(roDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
		p := filepath.Join(roDir, "a.chi")
		writeCLIFile(t, p, nonCanonicalSrc)
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatalf("Chmod dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", filepath.Join("ro", "a.chi"))
		failListed(t, listed, runner.checkExecOK(res, 2, "fmt", nil))
		got, err := os.ReadFile(p)
		if err != nil || string(got) != nonCanonicalSrc {
			t.Fatalf("a.chi changed or removed (err=%v)", err)
		}
		failListed(t, listed, checkDirFiles(roDir, "a.chi"))
	})

	t.Run("options_both_orders", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{{"fmt", "--check", "a.chi"}, {"fmt", "a.chi", "--check"}} {
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "a.chi"), canonicalSrc)
			res := runner.execCmd(dir, runner.bin, args...)
			failListed(t, listed, checkCleanSuccess(runner, res, strings.Join(args, " ")))
		}
	})

	usageCases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		args  []string
	}{
		{"no_file", nil, []string{"fmt"}},
		{"only_check", nil, []string{"fmt", "--check"}},
		{"two_files", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), canonicalSrc)
			writeCLIFile(t, filepath.Join(dir, "b.chi"), canonicalSrc)
		}, []string{"fmt", "a.chi", "b.chi"}},
		{"check_twice", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), canonicalSrc)
		}, []string{"fmt", "--check", "--check", "a.chi"}},
		{"unknown_option_o", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), canonicalSrc)
		}, []string{"fmt", "-o", "x", "a.chi"}},
		{"non_chi_extension", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.txt"), canonicalSrc)
		}, []string{"fmt", "a.txt"}},
		{"bare_dot_chi", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, ".chi"), canonicalSrc)
		}, []string{"fmt", ".chi"}},
		{"missing_file", nil, []string{"fmt", "missing.chi"}},
		{"missing_file_check", nil, []string{"fmt", "--check", "missing.chi"}},
	}
	for _, tc := range usageCases {
		tc := tc
		t.Run("usage_error/"+tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			res := runner.execCmd(dir, runner.bin, tc.args...)
			failListed(t, listed, runner.checkExecOK(res, 2, strings.Join(tc.args, " "), nil))
		})
	}

	t.Run("rule_16_3/comment_limit_exceeded", func(t *testing.T) {
		t.Parallel()
		const commentLines = 1_048_570
		var buf bytes.Buffer
		buf.Grow(commentLines*4 + len("fn main() {}\n"))
		for i := 0; i < commentLines; i++ {
			buf.WriteString("//x\n")
		}
		buf.WriteString("fn main() {}\n")
		src := buf.Bytes()

		for _, args := range [][]string{{"fmt", "big.chi"}, {"fmt", "--check", "big.chi"}} {
			dir := t.TempDir()
			p := filepath.Join(dir, "big.chi")
			if err := os.WriteFile(p, src, 0o644); err != nil {
				t.Fatalf("writing big.chi: %v", err)
			}
			res := runner.execCmd(dir, runner.bin, args...)
			failListed(t, listed, checkCommentLimitResult(runner, res, strings.Join(args, " ")))
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("%s modified big.chi (err=%v)", strings.Join(args, " "), err)
			}
			failListed(t, listed, checkDirFiles(dir, "big.chi"))
		}
	})

	t.Run("rule_16_3/comment_limit_one_line_accepted", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "small.chi")
		writeCLIFile(t, p, "//x\nfn main() {}\n")
		res := runner.execCmd(dir, runner.bin, "fmt", "small.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		got, err := os.ReadFile(p)
		if err != nil || string(got) != "// x\nfn main() {}\n" {
			failListed(t, listed, fmt.Errorf("small.chi = %q (err=%v), want %q", got, err, "// x\nfn main() {}\n"))
		}
		checkRes := runner.execCmd(dir, runner.bin, "fmt", "--check", "small.chi")
		failListed(t, listed, checkCleanSuccess(runner, checkRes, "fmt --check"))
	})
}

func checkFmtCompileError(r testRunner, res execResult, command, baseName, relPath string, hdr testHeader) error {
	if err := r.checkExecOK(res, 1, command, nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if err := checkCompileErrorDiagnosticsForPath(res.stderr, baseName, relPath, hdr); err != nil {
		return errors.New(formatFailure(err.Error(), res, nil))
	}
	return nil
}

// checkCommentLimitResult checks what fmt and fmt --check give for the file over the
// limit of 16.3 in TestFmtCLI: exit code 1 and exactly the E9001 diagnostic at 1:1,
// with its message (13.1) and at most a help line.
func checkCommentLimitResult(r testRunner, res execResult, command string) error {
	if err := r.checkExecOK(res, 1, command, nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if err := checkCompileErrorDiagnostic(res.stderr, "error[E9001] big.chi:1:1:", false); err != nil {
		return errors.New(formatFailure(err.Error(), res, nil))
	}
	return nil
}

// TestCheckFmtCompileError sees the faults of checkFmtCompileError.
func TestCheckFmtCompileError(t *testing.T) {
	t.Parallel()
	var r testRunner
	hdr := testHeader{kind: expectCompileError, errors: []expectedError{{code: "E1005", line: 2, column: 5}}}
	diag := "error[E1005] a.chi:2:5: unexpected semicolon\nhelp: Remove `;`.\n"
	for _, tc := range []struct {
		name    string
		res     execResult
		wantErr string
	}{
		{"ok", execResult{exitCode: 1, stderr: diag}, ""},
		{"stdout", execResult{exitCode: 1, stdout: "noise\n", stderr: diag}, "expected empty stdout"},
		{"exit", execResult{exitCode: 0, stderr: diag}, "exited with 0, want 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErrSubstr(t, checkFmtCompileError(r, tc.res, "fmt a.chi", "a.chi", "", hdr), tc.wantErr)
		})
	}
}

// TestCheckCommentLimitResult sees the faults of checkCommentLimitResult.
func TestCheckCommentLimitResult(t *testing.T) {
	t.Parallel()
	var r testRunner
	for _, tc := range []struct {
		name    string
		res     execResult
		wantErr string
	}{
		{"ok", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1: too many lines\n"}, ""},
		{"ok_help", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1: too many lines\nhelp: split the file\n"}, ""},
		{"stdout", execResult{exitCode: 1, stdout: "noise\n", stderr: "error[E9001] big.chi:1:1: too many lines\n"}, "expected empty stdout"},
		{"no_message", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1:\n"}, "no space and message"},
		{"blank_message", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1:  \n"}, "no space and message"},
		{"exit", execResult{exitCode: 0}, "exited with 0, want 1"},
		{"anchor", execResult{exitCode: 1, stderr: "error[E9001] big.chi:2:1: too many lines\n"}, "does not start with"},
		{"second_error", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1: x\nerror[E9001] big.chi:1:1: x\n"}, "wrote 2 lines"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErrSubstr(t, checkCommentLimitResult(r, tc.res, "fmt --check"), tc.wantErr)
		})
	}
}

func TestIsPhase5E5008(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		line    int
		col     int
		want    bool
		wantErr string
	}{
		{"assign_len", "fn main() {\n    a.len = 3\n}\n", 2, 5, true, ""},
		{"assign_len_compound", "fn main() {\n    a.len += 1\n}\n", 2, 5, true, ""},
		{"assign_len_shift_compound", "fn main() {\n    a.len <<= 1\n}\n", 2, 5, true, ""},
		{"assign_rows_len", "fn main() {\n    bodies.rows.len = 3\n}\n", 2, 5, true, ""},
		{"assign_fields_indices_len", "fn main() {\n    g.items[i + 1].rows[0].len = 2\n}\n", 2, 5, true, ""},
		{"assign_len_then_index", "fn main() {\n    a.len[0] = true\n}\n", 2, 5, true, ""},
		{"assign_len_then_field", "fn main() {\n    a.len.x = 1\n}\n", 2, 5, true, ""},
		{"assign_index_len_and_outer_len", "fn main() {\n    a[b.len].len = 1\n}\n", 2, 5, true, ""},
		{"mut_arg_len", "fn main() {\n    f(mut a.len)\n}\n", 2, 11, true, ""},
		{"mut_arg_rows_len", "fn main() {\n    take(mut bodies.rows.len)\n}\n", 2, 14, true, ""},
		{"mut_arg_fields_indices_len_comma", "fn main() {\n    take(mut g.items[i].rows.len, 1)\n}\n", 2, 14, true, ""},
		{"mut_arg_len_then_index", "fn main() {\n    f(mut a.len[0])\n}\n", 2, 11, true, ""},
		{"assign_swizzle", "fn main() {\n    v.xy = a\n}\n", 2, 5, true, ""},
		{"assign_swizzle_four", "fn main() {\n    v.wzyx = a\n}\n", 2, 5, true, ""},
		{"assign_swizzle_compound", "fn main() {\n    v.xy += a\n}\n", 2, 5, true, ""},
		{"mut_arg_swizzle", "fn main() {\n    turn(mut v.xy)\n}\n", 2, 14, true, ""},
		{"assign_fields_indices_swizzle", "fn main() {\n    g.items[i + 1].pos[0].xyz = a\n}\n", 2, 5, true, ""},
		{"assign_swizzle_then_field", "fn main() {\n    v.xy.x = 1.0\n}\n", 2, 5, true, ""},
		{"assign_paren", "fn main() {\n    (a)[0] = 3\n}\n", 2, 5, false, ""},
		{"assign_paren_len", "fn main() {\n    (a.len) = 3\n}\n", 2, 5, false, ""},
		{"assign_call", "fn main() {\n    f() = 1\n}\n", 2, 5, false, ""},
		{"assign_literal", "fn main() {\n    1 = 2\n}\n", 2, 5, false, ""},
		{"assign_binary", "fn main() {\n    a + b = 1\n}\n", 2, 5, false, ""},
		{"assign_case_value", "fn main() {\n    Shape.Nothing = 1\n}\n", 2, 5, false, ""},
		{"assign_eq_comparison", "fn main() {\n    a.len == 1\n}\n", 2, 5, false, ""},
		{"mut_arg_paren", "fn main() {\n    f(mut (x))\n}\n", 2, 11, false, ""},
		{"mut_arg_call", "fn main() {\n    f(mut g(1))\n}\n", 2, 11, false, ""},
		{"mut_arg_literal", "fn main() {\n    f(mut 1)\n}\n", 2, 11, false, ""},
		{"mut_arg_binary", "fn main() {\n    f(mut a + b)\n}\n", 2, 11, false, ""},
		{"mut_arg_case_value", "fn main() {\n    f(mut Shape.Nothing)\n}\n", 2, 11, false, ""},
		{"valid_assign_no_len", "fn main() {\n    a = 1\n}\n", 2, 5, false, "without .len or swizzle"},
		{"valid_assign_len_in_index_only", "fn main() {\n    a[b.len] = 1\n}\n", 2, 5, false, "without .len or swizzle"},
		{"valid_mut_arg_no_len", "fn main() {\n    f(mut a[b.len])\n}\n", 2, 11, false, "without .len or swizzle"},
		{"valid_assign_one_letter_field", "fn main() {\n    v.x = 1.0\n}\n", 2, 5, false, "without .len or swizzle"},
		{"valid_assign_five_letter_swizzle", "fn main() {\n    v.xyzxy = a\n}\n", 2, 5, false, "without .len or swizzle"},
		{"valid_assign_non_swizzle_letter", "fn main() {\n    v.xya = a\n}\n", 2, 5, false, "without .len or swizzle"},
		{"valid_assign_upper_swizzle_letter", "fn main() {\n    v.XY = a\n}\n", 2, 5, false, "without .len or swizzle"},
		{"nested_index_brackets_len", "fn main() {\n    a[b[0]].len = 1\n}\n", 2, 5, true, ""},
		{"nested_index_brackets_deep_swizzle", "fn main() {\n    a[b[c[0]]].xy = v\n}\n", 2, 5, true, ""},
		{"nested_index_brackets_mut_arg", "fn main() {\n    f(mut a[b[0]].len)\n}\n", 2, 11, true, ""},
		{"nested_index_brackets_no_len", "fn main() {\n    a[b[c.len]] = 1\n}\n", 2, 5, false, "without .len or swizzle"},
		{"nested_index_brackets_unclosed", "fn main() {\n    a[b[0] = 1\n}\n", 2, 5, false, "unclosed index bracket"},
		{"out_of_range_line", "fn main() {}\n", 9, 1, false, "out of range"},
		{"out_of_range_col", "fn main() {}\n", 1, 20, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase5E5008([]byte(tc.src), tc.line, tc.col)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase5E5008 = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsPhase4GlobalConstE9001(t *testing.T) {
	t.Parallel()
	id255 := strings.Repeat("a", 255)
	id256 := strings.Repeat("a", 256)
	cases := []struct {
		name    string
		src     string
		line    int
		col     int
		want    bool
		wantErr string
	}{
		{"global_const_short", "let e: u8 = 0\n", 1, 5, true, ""},
		{"global_const_255_bytes", "let " + id255 + ": u8 = 0\n", 1, 5, true, ""},
		{"global_const_256_bytes", "let " + id256 + ": u8 = 0\n", 1, 5, false, ""},
		{"local_let_short", "fn main() {\n    let x = 1\n}\n", 2, 9, false, ""},
		{"local_let_256_bytes", "fn main() {\n    let " + id256 + " = 1\n}\n", 2, 9, false, ""},
		{"anchor_not_at_name", "let e: u8 = 0\n", 1, 1, false, ""},
		{"brackets_over_limit", "fn main() {\n    let x = (((1)))\n}\n", 2, 15, false, ""},
		{"unary_minus_over_limit", "fn main() {\n    let x = - - a\n}\n", 2, 15, false, ""},
		{"struct_ident_256", "struct A" + id255 + " {\n    x: i32\n}\n", 1, 8, false, ""},
		{"out_of_range_line", "let e: u8 = 0\n", 9, 1, false, "out of range"},
		{"out_of_range_col", "let e: u8 = 0\n", 1, 20, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase4GlobalConstE9001([]byte(tc.src), tc.line, tc.col)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase4GlobalConstE9001 = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsPhase1To3Error(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		hdr     testHeader
		want    bool
		wantErr string
	}{
		{"run", "fn main() {}\n", testHeader{kind: expectRun}, false, ""},
		{"stop", "fn main() {}\n", testHeader{kind: expectStop, code: "R0201", line: 1, column: 1}, false, ""},
		{"lex_e1", "fn main() {}\n", testHeader{kind: expectCompileError, code: "E1001", line: 1, column: 1}, true, ""},
		{"syntax_e2", "fn main() {}\n", testHeader{kind: expectCompileError, code: "E2001", line: 1, column: 1}, true, ""},
		{"name_e3", "fn main() {}\n", testHeader{kind: expectCompileError, code: "E3001", line: 1, column: 1}, false, ""},
		{"e5008_phase3", "fn main() {\n    (a)[0] = 1\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, true, ""},
		{"e5008_phase5", "fn main() {\n    a.len = 1\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, false, ""},
		{"e5008_phase5_swizzle", "fn main() {\n    v.xy = a\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, false, ""},
		{"e9001_phase1_to_3", "fn main() {\n    let x = - - a\n}\n", testHeader{kind: expectCompileError, code: "E9001", line: 2, column: 15}, true, ""},
		{"e9001_phase4", "let e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E9001", line: 1, column: 5}, false, ""},
		{"multi_error_keeps_first_code", "fn main() {\n    let x: bool = e\n}\nlet e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E4001", line: 2, column: 19, errors: []expectedError{{code: "E4001", line: 2, column: 19}, {code: "E9001", line: 4, column: 5}}}, false, ""},
		{"e5008_bad_anchor", "fn main() {\n    a = 1\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, false, "without .len or swizzle"},
		{"e9001_bad_anchor", "let e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E9001", line: 9, column: 1}, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase1To3Error([]byte(tc.src), tc.hdr)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase1To3Error = %v, want %v", got, tc.want)
			}
		})
	}
}
