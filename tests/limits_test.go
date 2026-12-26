package tests

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const (
	limitFileSize      = 4 * 1024 * 1024
	limitTokens        = 1_000_000
	limitBrackets      = 256
	limitStructFields  = 65_536
	limitFnParams      = 65_536
	limitArrayElements = 65_536
	limitTypeDepth     = 1_000
	limitUnionCases    = 65_536
	limitMatchArms     = 65_536
	limitExternParams  = 127
)

type limitCase struct {
	name      string
	fileName  string
	src       []byte
	expectErr bool
	code      string
	line      int
	col       int
	link      []byte // a C file given with --link, if not nil
}

// lineColAt returns the 1-based line and byte column of byte offset pos in src (13.1).
func lineColAt(src []byte, pos int) (line, col int) {
	line, col = 1, 1
	for _, b := range src[:pos] {
		if b == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

// genFileSize generates a valid program of exactly limitFileSize + extra bytes (rule 12.6).
// When extra > 0, anchorOffset is the byte offset limitFileSize (the first byte over 4 MiB).
func genFileSize(extra int) ([]byte, int) {
	const header = "// rule: 12.6\n"
	suffix := "fn main() {}\n"
	if extra > 0 {
		// Omit the final newline (allowed by 2.12) so the first byte over 4 MiB is '}'.
		suffix = "fn main() {}"
	}
	target := limitFileSize + extra
	padBytes := target - len(header) - len(suffix)

	var buf bytes.Buffer
	buf.Grow(target)
	buf.WriteString(header)

	// Each full padding line is 100 bytes: "// " + 96 'a's + "\n".
	fullLine := "// " + strings.Repeat("a", 96) + "\n"
	for padBytes >= len(fullLine)+4 {
		buf.WriteString(fullLine)
		padBytes -= len(fullLine)
	}
	// Final padding comment line has length padBytes (>= 4).
	buf.WriteString("// ")
	buf.WriteString(strings.Repeat("a", padBytes-4))
	buf.WriteByte('\n')

	buf.WriteString(suffix)
	src := buf.Bytes()
	anchor := -1
	if extra > 0 {
		anchor = limitFileSize
	}
	return src, anchor
}

// genTokens generates a valid program with exactly target tokens, not counting NL and EOF (rule 12.6).
// When target > limitTokens, the final '}' is the (limitTokens+1)th token and anchorOffset is its byte offset.
func genTokens(target int) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(target * 21 / 10)

	// 5 + 6 = 11 tokens before the body statements, and 1 token for the closing '}'.
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("fn main() {\n")
	buf.WriteString("    var a: u8 = 0\n")

	rem := target - 12
	// Each full line has 100 '0's and 99 '|'s: "a = 0" (3 tokens) + 99 * ("|", "0") = 201 tokens.
	const chunkTokens = 201
	chunkLine := "    a = 0" + strings.Repeat(" | 0", (chunkTokens-3)/2) + "\n"
	for rem >= chunkTokens+6 {
		buf.WriteString(chunkLine)
		rem -= chunkTokens
	}
	if rem%2 == 0 {
		buf.WriteString("    a = 0\n")
		rem -= 3
	}
	buf.WriteString("    a = 0")
	buf.WriteString(strings.Repeat(" | 0", (rem-3)/2))
	buf.WriteByte('\n')

	anchor := -1
	if target > limitTokens {
		anchor = buf.Len()
	}
	buf.WriteString("}\n")
	return buf.Bytes(), anchor
}

// genStructFields generates a program with a struct having n u8 fields (rule 12.6).
// When n > limitStructFields, anchorOffset is the start of the (limitStructFields+1)th field name.
func genStructFields(n int) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(n * 16)
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("struct Big {\n")

	anchor := -1
	for i := 0; i < n; i++ {
		if i == limitStructFields {
			anchor = buf.Len() + 4
		}
		fmt.Fprintf(&buf, "    f%d: u8\n", i)
	}
	buf.WriteString("}\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

// genFnParams generates a program with a function having n u8 parameters (rule 12.6).
// When n > limitFnParams, anchorOffset is the start of the (limitFnParams+1)th parameter name.
func genFnParams(n int) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(n * 17)
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("fn many(\n")

	anchor := -1
	for i := 0; i < n; i++ {
		if i == limitFnParams {
			anchor = buf.Len() + 4
		}
		fmt.Fprintf(&buf, "    p%d: u8,\n", i)
	}
	buf.WriteString(") {}\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

// genArrayElements generates a program with an array literal having n u8 elements (rule 12.6).
// When n > limitArrayElements, anchorOffset is the start of the (limitArrayElements+1)th element.
func genArrayElements(n int) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(n*12 + 64)
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("fn main() {\n")
	fmt.Fprintf(&buf, "    let a: [%d]u8 = [\n", n)

	anchor := -1
	for i := 0; i < n; i++ {
		if i == limitArrayElements {
			anchor = buf.Len() + 8
		}
		buf.WriteString("        0,\n")
	}
	buf.WriteString("    ]\n}\n")
	return buf.Bytes(), anchor
}

func makeLimitCaseWithCode(name, fileName, code string, src []byte, anchorOffset int) limitCase {
	tc := limitCase{name: name, fileName: fileName, src: src}
	if anchorOffset >= 0 {
		tc.expectErr = true
		tc.code = code
		tc.line, tc.col = lineColAt(src, anchorOffset)
	}
	return tc
}

func makeLimitCase(name, fileName string, src []byte, anchorOffset int) limitCase {
	return makeLimitCaseWithCode(name, fileName, "E9001", src, anchorOffset)
}

func generateLimitCases() []limitCase {
	src, anchor := genFileSize(0)
	c1 := makeLimitCase("rule_12_6/file_size_at_limit", "limit_file_size_ok.chi", src, anchor)
	src, anchor = genFileSize(1)
	c2 := makeLimitCase("rule_12_6/file_size_over_limit", "limit_file_size_over.chi", src, anchor)

	src, anchor = genTokens(limitTokens)
	c3 := makeLimitCase("rule_12_6/tokens_at_limit", "limit_tokens_ok.chi", src, anchor)
	src, anchor = genTokens(limitTokens + 1)
	c4 := makeLimitCase("rule_12_6/tokens_over_limit", "limit_tokens_over.chi", src, anchor)

	src, anchor = genStructFields(limitStructFields)
	c5 := makeLimitCase("rule_12_6/struct_fields_at_limit", "limit_struct_fields_ok.chi", src, anchor)
	src, anchor = genStructFields(limitStructFields + 1)
	c6 := makeLimitCase("rule_12_6/struct_fields_over_limit", "limit_struct_fields_over.chi", src, anchor)

	src, anchor = genFnParams(limitFnParams)
	c7 := makeLimitCase("rule_12_6/fn_params_at_limit", "limit_fn_params_ok.chi", src, anchor)
	src, anchor = genFnParams(limitFnParams + 1)
	c8 := makeLimitCase("rule_12_6/fn_params_over_limit", "limit_fn_params_over.chi", src, anchor)

	src, anchor = genArrayElements(limitArrayElements)
	c9 := makeLimitCase("rule_12_6/array_elements_at_limit", "limit_array_elements_ok.chi", src, anchor)
	src, anchor = genArrayElements(limitArrayElements + 1)
	c10 := makeLimitCase("rule_12_6/array_elements_over_limit", "limit_array_elements_over.chi", src, anchor)

	return append([]limitCase{c1, c2, c3, c4, c5, c6, c7, c8, c9, c10}, generateParseLimitCases()...)
}

// generateParseLimitCases gives the cases of moreLimitGens, at and just past each
// limit.
func generateParseLimitCases() []limitCase {
	var cases []limitCase
	for _, g := range moreLimitGens {
		src, anchor := g.gen(g.limit)
		cases = append(cases, makeLimitCase("rule_12_6/"+g.name+"_at_limit", "limit_"+g.name+"_ok.chi", src, anchor))
		if g.name == "extern_params" {
			cases[len(cases)-1].link = externParamsC(g.limit)
		}
		src, anchor = g.gen(g.limit + 1)
		cases = append(cases, makeLimitCase("rule_12_6/"+g.name+"_over_limit", "limit_"+g.name+"_over.chi", src, anchor))
	}
	return cases
}

// limitCommands are the commands that 15.7 tests with the programs of a limit
// besides build. Covered: with check, the programs of generateLimitCases (the
// limits of 12.6 of file size, tokens, struct fields, function parameters, array
// elements, union cases, match arms and external parameters, at and past each); with
// fmt --check, those and the programs of generateV2LimitCases (strings, brackets,
// ref slice parameters, nested type brackets). check gives the error of the case
// at its anchor, or nothing at the limit. fmt --check gives only an error of phases
// 1 to 3 of 13.3 (15.7, 16.3), here E9001, and exit 0 for any other program in the
// canonical layout (16.2, 16.4), so for the nested type brackets at the limit, whose
// E4020 is of phase 4, it gives exit 0. The programs at a limit are in the canonical
// layout and list no copy (12.7).
var limitCommands = [][]string{{"check"}, {"fmt", "--check"}}

// fmtReports reports whether fmt --check gives the error with this code: only one of
// phases 1 to 3 of 13.3 among the codes the limit programs give (E9001 for a limit,
// E1xxx, E2001 to E2010; none gives the E5008 of phase 3).
func fmtReports(code string) bool {
	return code == "E9001" || strings.HasPrefix(code, "E1") || strings.HasPrefix(code, "E20")
}

// runLimitCommandCase runs a command of limitCommands on the program of tc. The
// programs at a limit list no copy and are in the canonical layout, so a success
// writes nothing. The C file of an external-parameter program is not given: check has
// no --link (12.8).
func (r testRunner) runLimitCommandCase(workDir string, tc limitCase, command []string) error {
	if command[0] == "fmt" && tc.expectErr && !fmtReports(tc.code) {
		tc.expectErr = false
	}
	filePath := filepath.Join(workDir, tc.fileName)
	if err := os.WriteFile(filePath, tc.src, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", tc.fileName, err)
	}
	name := strings.Join(command, " ")
	res := r.execCmd(workDir, r.bin, append(append([]string{}, command...), tc.fileName)...)
	var err error
	if !tc.expectErr {
		err = checkCleanSuccess(r, res, name)
	} else if e := r.checkExecOK(res, 1, name, nil); e != nil {
		err = e
	} else if res.stdout != "" {
		err = errors.New(formatFailure("expected empty stdout", res, nil))
	} else {
		err = checkLimitDiagnostics(res, tc)
	}
	if err != nil {
		return err
	}
	if command[0] == "fmt" {
		after, readErr := os.ReadFile(filePath)
		if readErr != nil {
			return fmt.Errorf("reading %s after %s: %w", tc.fileName, name, readErr)
		}
		if !bytes.Equal(after, tc.src) {
			return fmt.Errorf("%s modified %s (16.4)", name, tc.fileName)
		}
	}
	return nil
}

// moreLimitGens are the generators of the limits of 12.6 on unions, match and
// external functions; last is what the anchor past the limit begins.
var moreLimitGens = []struct {
	name, last, each string // each: what every case, arm or parameter has once
	limit            int
	gen              func(int) ([]byte, int)
}{
	{"union_cases", "C65536\n}", "\n    C", limitUnionCases, genUnionCases},
	{"match_arms", "Big.C0 {}\n    }", "\n        Big.C", limitMatchArms, genMatchArms},
	{"extern_params", "p127: u8,\n)", ": u8,\n", limitExternParams, genExternParams},
}

// genUnionCases generates a program with a union of n cases (rule 12.6).
// When n > limitUnionCases, anchorOffset is the start of the (limitUnionCases+1)th case.
func genUnionCases(n int) ([]byte, int) {
	var buf bytes.Buffer
	buf.WriteString("// rule: 12.6\nunion Big {\n")
	anchor := -1
	for i := 0; i < n; i++ {
		if i == limitUnionCases {
			anchor = buf.Len() + 4
		}
		fmt.Fprintf(&buf, "    C%d\n", i)
	}
	buf.WriteString("}\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

// genMatchArms generates a program with a match of n arms over a union of
// limitUnionCases cases (rule 12.6), arm i for case i modulo that number. Past the
// limit an arm repeats a case, an error of phase 5 that the limit (phase 3) hides
// (13.3). When n > limitMatchArms, anchorOffset is the start of the
// (limitMatchArms+1)th arm.
func genMatchArms(n int) ([]byte, int) {
	union, _ := genUnionCases(limitUnionCases)
	buf := bytes.NewBuffer(bytes.TrimSuffix(union, []byte("fn main() {}\n")))
	buf.WriteString("fn main() {\n    let b: Big = Big.C1\n    match b {\n")
	anchor := -1
	for i := 0; i < n; i++ {
		if i == limitMatchArms {
			anchor = buf.Len() + 8
		}
		fmt.Fprintf(buf, "        Big.C%d {}\n", i%limitUnionCases)
	}
	buf.WriteString("    }\n}\n")
	return buf.Bytes(), anchor
}

// genExternParams generates a program with an external function of n u8
// parameters that is never called (rule 12.6). When n > limitExternParams,
// anchorOffset is the start of the (limitExternParams+1)th parameter name.
func genExternParams(n int) ([]byte, int) {
	var buf bytes.Buffer
	buf.WriteString("// rule: 12.6\nextern \"chidoli_limit_many\" fn many(\n")
	anchor := -1
	for i := 0; i < n; i++ {
		if i == limitExternParams {
			anchor = buf.Len() + 4
		}
		fmt.Fprintf(&buf, "    p%d: u8,\n", i)
	}
	buf.WriteString(")\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

// externParamsC defines the function of genExternParams with n parameters, so that
// the program links (12.8).
func externParamsC(n int) []byte {
	params := make([]string, n)
	for i := range params {
		params[i] = fmt.Sprintf("uint8_t p%d", i)
	}
	return []byte("#include <stdint.h>\n\nvoid chidoli_limit_many(" + strings.Join(params, ", ") + ") {}\n")
}

func (r testRunner) runLimitCase(workDir string, tc limitCase) error {
	if err := os.WriteFile(filepath.Join(workDir, tc.fileName), tc.src, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", tc.fileName, err)
	}
	args := []string{"build", tc.fileName, "--virtual-clock"}
	if tc.link != nil {
		cFile := strings.TrimSuffix(tc.fileName, ".chi") + ".c"
		if err := os.WriteFile(filepath.Join(workDir, cFile), tc.link, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", cFile, err)
		}
		args = append(args, "--link", cFile)
	}
	buildRes := r.execCmd(workDir, r.bin, args...)
	if tc.expectErr {
		if err := r.checkExecOK(buildRes, 1, "compile", nil); err != nil {
			return err
		}
		if buildRes.stdout != "" {
			return errors.New(formatFailure("expected empty stdout", buildRes, nil))
		}
		return checkLimitDiagnostics(buildRes, tc)
	}
	return r.checkBuildOK(buildRes, "build", tc.fileName)
}

// checkLimitDiagnostics compares the whole standard error of a limit case that
// expects an error (17.3): exactly the one expected error, with an optional help
// line, and nothing else. Every generated program has errors in one declaration
// only, so a second error is a failure.
func checkLimitDiagnostics(res execResult, tc limitCase) error {
	hdr := testHeader{errors: []expectedError{{code: tc.code, line: tc.line, column: tc.col}}}
	if err := checkCompileErrorDiagnostics(res.stderr, tc.fileName, hdr); err != nil {
		return errors.New(formatFailure(err.Error(), res, nil))
	}
	return nil
}

// anyFmtSectionListed reports whether any version's 16/ formatter section is
// listed in required.
func anyFmtSectionListed(required map[string]bool) bool {
	for _, v := range suiteVersions {
		if required[fmtSectionEntryFor(v)] {
			return true
		}
	}
	return false
}

// anySectionTestListed reports whether at least one test of the section of any
// of the versions is listed. Tests of the section that are not listed yet
// (new ones) do not switch it off.
func anySectionTestListed(allTests []string, required map[string]bool, versions []string, section string) bool {
	for _, v := range versions {
		prefix := v + "/" + section + "/"
		for _, p := range allTests {
			if strings.HasPrefix(p, prefix) && required[p] {
				return true
			}
		}
	}
	return false
}

// TestCompilerLimits checks the large implementation limits of rule 12.6
// (file size, token count, struct fields, function parameters, array literal elements)
// using generated sources written only to a temporary directory.
func TestCompilerLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 12.6 limit tests in -short mode")
	}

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
	listed := anySectionTestListed(allTests, required, suiteVersions, "12")
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("no test of a 12/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

	for _, tc := range generateLimitCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := runner.runLimitCase(t.TempDir(), tc); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
		})
	}
}

// TestCompilerLimitCommands runs the programs of generateLimitCases with check and
// fmt --check, and those of generateV2LimitCases with fmt --check (check runs them in
// TestCompilerLimitsV2), as limitCommands says (15.7). check runs when a test of a
// 12/ section and "check" are listed; fmt --check runs when a test of a 12/ section
// and any version's 16/ section are listed (or CHIDOLI_ALL=1).
func TestCompilerLimitCommands(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 12.6 limit tests in -short mode")
	}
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
	limitsListed := anySectionTestListed(allTests, required, suiteVersions, "12")
	cmdListed := []bool{required[checkSectionEntry], anyFmtSectionListed(required)}
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !runAll && !(limitsListed && (cmdListed[0] || cmdListed[1])) {
		t.Skipf("no test of a 12/ section, or neither %q nor any <version>/16/, listed in %s; set CHIDOLI_ALL=1 to run", checkSectionEntry, listFile)
	}

	runner := testRunner{kind: implCompiler, bin: buildImpl(t, cmdDir, "chidoli"), timeout: processTimeout}
	cases := generateLimitCases()
	fmtCases := append(append([]limitCase{}, cases...), generateV2LimitCases()...)
	for i, command := range limitCommands {
		listed := limitsListed && cmdListed[i]
		if !listed && !runAll {
			continue
		}
		cs := cases
		if command[0] == "fmt" {
			cs = fmtCases
		}
		for _, tc := range cs {
			t.Run(strings.Join(command, "_")+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				failListed(t, listed, runner.runLimitCommandCase(t.TempDir(), tc, command))
			})
		}
	}
}

func TestLimitGenerators(t *testing.T) {
	t.Parallel()

	src, anchor := genFileSize(0)
	if len(src) != limitFileSize || anchor != -1 {
		t.Fatalf("file_size_at_limit: len=%d anchor=%d, want len=%d anchor=-1", len(src), anchor, limitFileSize)
	}
	src, anchor = genFileSize(1)
	if len(src) != limitFileSize+1 || anchor != limitFileSize || src[anchor] != '}' {
		t.Fatalf("file_size_over_limit: len=%d anchor=%d byte=%q", len(src), anchor, src[anchor])
	}

	src, anchor = genTokens(limitTokens)
	if got := countSimpleTokens(src); got != limitTokens || anchor != -1 {
		t.Fatalf("tokens_at_limit: tokens=%d anchor=%d, want %d and -1", got, anchor, limitTokens)
	}
	if len(src) > limitFileSize {
		t.Fatalf("tokens_at_limit exceeds 4 MiB: %d", len(src))
	}
	src, anchor = genTokens(limitTokens + 1)
	if got := countSimpleTokens(src); got != limitTokens+1 || anchor < 0 || src[anchor] != '}' {
		t.Fatalf("tokens_over_limit: tokens=%d anchor=%d", got, anchor)
	}
	if len(src) > limitFileSize {
		t.Fatalf("tokens_over_limit exceeds 4 MiB: %d", len(src))
	}

	src, anchor = genStructFields(limitStructFields)
	if bytes.Count(src, []byte(": u8\n")) != limitStructFields || anchor != -1 {
		t.Fatalf("struct_fields_at_limit: unexpected count or anchor %d", anchor)
	}
	src, anchor = genStructFields(limitStructFields + 1)
	if !bytes.HasPrefix(src[anchor:], []byte("f65536: u8\n")) {
		t.Fatalf("struct_fields_over_limit: bad anchor at %d", anchor)
	}

	src, anchor = genFnParams(limitFnParams)
	if bytes.Count(src, []byte(": u8,\n")) != limitFnParams || anchor != -1 {
		t.Fatalf("fn_params_at_limit: unexpected count or anchor %d", anchor)
	}
	src, anchor = genFnParams(limitFnParams + 1)
	if !bytes.HasPrefix(src[anchor:], []byte("p65536: u8,\n")) {
		t.Fatalf("fn_params_over_limit: bad anchor at %d", anchor)
	}

	src, anchor = genArrayElements(limitArrayElements)
	if bytes.Count(src, []byte("        0,\n")) != limitArrayElements || anchor != -1 {
		t.Fatalf("array_elements_at_limit: unexpected count or anchor %d", anchor)
	}
	src, anchor = genArrayElements(limitArrayElements + 1)
	if !bytes.HasPrefix(src[anchor:], []byte("0,\n    ]\n")) {
		t.Fatalf("array_elements_over_limit: bad anchor at %d", anchor)
	}

	for _, g := range moreLimitGens {
		if src, anchor := g.gen(g.limit); anchor != -1 || len(src) > limitFileSize || bytes.Count(src, []byte(g.each)) != g.limit {
			t.Fatalf("%s_at_limit: anchor %d, size %d", g.name, anchor, len(src))
		}
		src, anchor := g.gen(g.limit + 1)
		if anchor < 0 || len(src) > limitFileSize || !bytes.HasPrefix(src[anchor:], []byte(g.last)) {
			t.Fatalf("%s_over_limit: bad anchor at %d or size %d", g.name, anchor, len(src))
		}
	}
}

func TestRunLimitCase(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)

	okCase := limitCase{name: "ok", fileName: "limit_ok.chi", src: []byte("fn main() {}\n")}
	errCase := limitCase{
		name: "over", fileName: "limit_over.chi", src: []byte("fn main() {}\n"),
		expectErr: true, code: "E9001", line: 42, col: 9,
	}

	cases := []struct {
		name    string
		tc      limitCase
		exit    string
		stdout  string
		stderr  string
		wantErr string
	}{
		{"ok_pass", okCase, "0", "", "", ""},
		{"ok_stdout", okCase, "0", "noise\n", "", "expected empty stdout"},
		{"ok_exit_1", okCase, "1", "", "error[E9001] limit_ok.chi:1:1: too big\n", "build exited with 1, want 0"},
		{"ok_exit_3", okCase, "3", "", "internal error: not implemented yet: code generation\n", "build exited with 3, want 0"},
		{"err_pass", errCase, "1", "", "error[E9001] limit_over.chi:42:9: limit exceeded\n", ""},
		{"err_stdout", errCase, "1", "noise\n", "error[E9001] limit_over.chi:42:9: limit exceeded\n", "expected empty stdout"},
		{"err_wrong_exit", errCase, "0", "", "", "compile exited with 0, want 1"},
		{"err_wrong_pos", errCase, "1", "", "error[E9001] limit_over.chi:42:10: limit exceeded\n", "does not start with"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := fakeEnv(c.exit, c.stderr, "", "", "")
			if c.stdout != "" {
				env = append(env, "CHIDOLI_FAKE_BUILD_STDOUT="+c.stdout)
			}
			r := testRunner{kind: implCompiler, bin: bin, env: env}
			checkErrSubstr(t, r.runLimitCase(t.TempDir(), c.tc), c.wantErr)
		})
	}
}

// TestFmtReports pins, apart from the runner, which codes of the limit programs
// fmt --check gives (13.3, 16.3): those of phases 1 to 3, not the E4020 of phase 4
// that the nested type brackets at the limit give under check.
func TestFmtReports(t *testing.T) {
	t.Parallel()
	for code, want := range map[string]bool{"E9001": true, "E1001": true, "E2001": true, "E2010": true, "E4020": false, "E3001": false, "E7001": false} {
		if got := fmtReports(code); got != want {
			t.Errorf("fmtReports(%q) = %v, want %v", code, got, want)
		}
	}
	if tc := genNestedTypeBrackets(limitBrackets); tc.code != "E4020" || fmtReports(tc.code) {
		t.Errorf("%s: code %s, want E4020, which fmt --check does not give", tc.name, tc.code)
	}
}

// TestRunLimitCommandCase checks that runLimitCommandCase accepts a command that
// does what 15.7 asks for with each program of generateLimitCases and sees each
// fault: a program at the limit refused, the first case, arm or parameter past it
// accepted, the error at another anchor or with no message (13.1), and output.
func TestRunLimitCommandCase(t *testing.T) {
	t.Parallel()
	bin := makeArgsFake(t)
	cases := generateLimitCases()
	if len(cases) != 16 {
		t.Fatalf("generateLimitCases gives %d cases, want 16", len(cases))
	}
	v2 := generateV2LimitCases()
	if len(v2) != 10 {
		t.Fatalf("generateV2LimitCases gives %d cases, want 10", len(v2))
	}
	// The fake needs no big program: a small one with the same name, code and anchor
	// shows the runner's handling of each fault (the real compiler runs the real ones).
	small := func(cs []limitCase) []limitCase {
		out := make([]limitCase, len(cs))
		for i, c := range cs {
			c.src, c.link = []byte("fn main() {}\n"), nil
			out[i] = c
		}
		return out
	}
	for _, command := range limitCommands {
		cs := small(cases)
		if command[0] == "fmt" {
			cs = append(cs, small(v2)...)
		}
		for _, tc := range cs {
			wantErr := tc.expectErr && (command[0] != "fmt" || fmtReports(tc.code))
			diag := fmt.Sprintf("error[%s] %s:%d:%d:", tc.code, tc.fileName, tc.line, tc.col)
			faults := []struct{ name, exit, stdout, stderr, wantErr string }{
				{"ok", "0", "", "", ""},
				{"refused", "1", "", "error[E9001] " + tc.fileName + ":1:1: too many\n", "exited with 1, want 0"},
				{"stdout", "0", "x\n", "", "expected empty stdout"},
			}
			if wantErr {
				faults = []struct{ name, exit, stdout, stderr, wantErr string }{
					{"ok", "1", "", diag + " too many\n", ""},
					{"ok_help", "1", "", diag + " too many\nhelp: use fewer\n", ""},
					{"accepted", "0", "", "", "exited with 0, want 1"},
					{"other_anchor", "1", "", fmt.Sprintf("error[%s] %s:%d:%d: too many\n", tc.code, tc.fileName, tc.line, tc.col+1), "does not start with"},
					{"other_code", "1", "", strings.Replace(diag, tc.code, "E2001", 1) + " too many\n", "does not start with"},
					{"no_message", "1", "", diag + "\n", "no space and message"},
					{"stdout", "1", "x\n", diag + " too many\n", "expected empty stdout"},
				}
			}
			for _, f := range faults {
				t.Run(strings.Join(command, "_")+"/"+tc.name+"/"+f.name, func(t *testing.T) {
					t.Parallel()
					args := strings.Join(append(append([]string{}, command...), tc.fileName), " ")
					r := testRunner{bin: bin, env: []string{"FAKE_ARGS=" + args, "FAKE_EXIT=" + f.exit, "FAKE_OUT=" + f.stdout, "FAKE_ERR=" + f.stderr}}
					checkErrSubstr(t, r.runLimitCommandCase(t.TempDir(), tc, command), f.wantErr)
				})
			}
		}
	}
	// A fmt --check that empties the file must fail on both success and error (16.4).
	for _, tc := range []struct {
		name      string
		expectErr bool
		exit      string
		stderr    string
	}{
		{"ok", false, "0", ""},
		{"err", true, "1", "error[E9001] a.chi:1:1: too many\n"},
	} {
		t.Run("fmt_--check/empties_file/"+tc.name, func(t *testing.T) {
			t.Parallel()
			lc := limitCase{name: tc.name, fileName: "a.chi", src: []byte("fn main() {}\n"), expectErr: tc.expectErr, code: "E9001", line: 1, col: 1}
			r := testRunner{bin: bin, env: []string{"FAKE_ARGS=fmt --check a.chi", "FAKE_EXIT=" + tc.exit, "FAKE_ERR=" + tc.stderr, "FAKE_EMPTY=1"}}
			checkErrSubstr(t, r.runLimitCommandCase(t.TempDir(), lc, []string{"fmt", "--check"}), "modified a.chi (16.4)")
		})
	}
}

// TestRunLimitCheckCase checks how runLimitCheckCase handles the result of check
// for a program at a limit, with a fake command: a silent success passes (12.7,
// 15.7); a refusal and output on stdout or stderr fail. The generated programs
// themselves run in TestCompilerLimitsV2.
func TestRunLimitCheckCase(t *testing.T) {
	t.Parallel()
	bin := makeArgsFake(t)
	tc := limitCase{name: "ok", fileName: "limit_ok.chi", src: []byte("fn main() {}\n")}
	faults := []struct{ name, exit, stdout, stderr, wantErr string }{
		{"ok", "0", "", "", ""},
		{"refused", "1", "", "error[E9001] limit_ok.chi:1:1: too many\n", "exited with 1, want 0"},
		{"stdout", "0", "x\n", "", "expected empty stdout"},
		{"stderr", "0", "", "warning\n", "expected empty stderr"},
	}
	for _, f := range faults {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner{bin: bin, env: []string{"FAKE_ARGS=check " + tc.fileName, "FAKE_EXIT=" + f.exit, "FAKE_OUT=" + f.stdout, "FAKE_ERR=" + f.stderr}}
			checkErrSubstr(t, r.runLimitCheckCase(t.TempDir(), tc), f.wantErr)
		})
	}
	errTC := limitCase{name: "over", fileName: "limit_over.chi", src: []byte("fn main() {}\n"), expectErr: true, code: "E9001", line: 1, col: 1}
	errDiag := "error[E9001] limit_over.chi:1:1: too many\n"
	for _, f := range []struct{ name, exit, stdout, stderr, wantErr string }{
		{"err_ok", "1", "", errDiag, ""},
		{"err_stdout", "1", "x\n", errDiag, "expected empty stdout"},
	} {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner{bin: bin, env: []string{"FAKE_ARGS=check " + errTC.fileName, "FAKE_EXIT=" + f.exit, "FAKE_OUT=" + f.stdout, "FAKE_ERR=" + f.stderr}}
			checkErrSubstr(t, r.runLimitCheckCase(t.TempDir(), errTC), f.wantErr)
		})
	}
}

// makeArgsFake writes a program that accepts only the arguments in FAKE_ARGS and a
// last one that is a file, and ends as FAKE_OUT, FAKE_ERR and FAKE_EXIT say.
func makeArgsFake(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-args")
	const script = "#!/bin/sh\n[ \"$*\" = \"$FAKE_ARGS\" ] || exit 99\neval \"last=\\${$#}\"\n[ -f \"$last\" ] || exit 98\n" +
		"[ \"$FAKE_EMPTY\" = 1 ] && : > \"$last\"\n" +
		"printf %s \"$FAKE_OUT\"\nprintf %s \"$FAKE_ERR\" >&2\nexit \"$FAKE_EXIT\"\n"
	// See makeFakeBin for the lock.
	syscall.ForkLock.RLock()
	err := os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

// countSimpleTokens counts tokens (excluding NL and EOF) in sources produced by genTokens.
func countSimpleTokens(src []byte) int {
	n := 0
	for i := 0; i < len(src); {
		b := src[i]
		if end, ok := skipChidoliLiteralOrComment(src, i); ok {
			if b != '/' {
				n++
			}
			i = end
			continue
		}
		switch {
		case b == ' ' || b == '\n':
			i++
		case (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9'):
			for i < len(src) && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= '0' && src[i] <= '9')) {
				i++
			}
			n++
		default:
			// Single-character punctuation/operators: ( ) { } : = | + .
			i++
			n++
		}
	}
	return n
}

func TestCountSimpleTokens(t *testing.T) {
	t.Parallel()
	// Rule 31.1: each byte literal counts as a single token even with punctuation or escapes.
	const src = "let a = 'a' + '\\'' + '\\x41' + ')'\n"
	if got := countSimpleTokens([]byte(src)); got != 10 {
		t.Fatalf("countSimpleTokens(%q) = %d, want 10", src, got)
	}
}

// genStringTokens generates a valid v0.0.2 program with exactly target tokens
// (excluding NL and EOF), where many tokens are string literals containing
// spaces, //, brackets, and escapes (rule 12.6).
func genStringTokens(target int) ([]byte, int) {
	const (
		richLines       = 1000
		richLineTokens  = 5
		chunkTerms      = 50
		chunkLineTokens = 2 + chunkTerms*3 + (chunkTerms - 1) // 201
	)

	var buf bytes.Buffer
	buf.Grow(target * 23 / 10)

	// 5 + 6 = 11 tokens before the body statements, and 1 token for the closing '}'.
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("fn main() {\n")
	buf.WriteString("    var n: i64 = 0\n")

	richLine := "    n = \" // ([{}]) \\n\\t\\\\\\\"\\u{41}\".len\n"
	for i := 0; i < richLines; i++ {
		buf.WriteString(richLine)
	}

	rem := target - 12 - richLines*richLineTokens
	chunkLine := "    n = \"\".len" + strings.Repeat(" + \"\".len", chunkTerms-1) + "\n"
	for rem >= chunkLineTokens+10 {
		buf.WriteString(chunkLine)
		rem -= chunkLineTokens
	}
	for rem > 5 && rem%3 != 0 {
		buf.WriteString("    n = \"\".len\n")
		rem -= 5
	}
	for rem >= 3 {
		buf.WriteString("    n = 0\n")
		rem -= 3
	}

	anchor := -1
	if target > limitTokens {
		anchor = buf.Len()
	}
	buf.WriteString("}\n")
	return buf.Bytes(), anchor
}

// genStringFileSize generates a valid v0.0.2 program with a single string literal
// making the file exactly limitFileSize + extra bytes (rule 12.6).
func genStringFileSize(extra int) ([]byte, int) {
	const prefix = "// rule: 12.6\nfn main() {\n    let s = \""
	suffix := "\"\n}\n"
	if extra > 0 {
		// Omit the final newline (allowed by 2.12) so the first byte over 4 MiB is '}'.
		suffix = "\"\n}"
	}
	target := limitFileSize + extra
	padBytes := target - len(prefix) - len(suffix)

	var buf bytes.Buffer
	buf.Grow(target)
	buf.WriteString(prefix)
	buf.WriteString(strings.Repeat("a", padBytes))
	buf.WriteString(suffix)

	anchor := -1
	if extra > 0 {
		anchor = limitFileSize
	}
	return buf.Bytes(), anchor
}

// genBracketsWithString generates a valid v0.0.2 program with openCount open
// brackets at the same time (including the function body's '{'). When withString
// is true, a string literal containing brackets is nested inside them (rule 12.6).
func genBracketsWithString(openCount int, withString bool) ([]byte, int) {
	var buf bytes.Buffer
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("fn main() {\n")
	buf.WriteString("    let n: i64 = ")

	parens := openCount - 1
	anchor := -1
	for i := 0; i < parens; i++ {
		if i == limitBrackets-1 {
			anchor = buf.Len()
		}
		buf.WriteByte('(')
	}
	if withString {
		buf.WriteString("\"([{[(\".len")
	} else {
		buf.WriteByte('1')
	}
	for i := 0; i < parens; i++ {
		buf.WriteByte(')')
	}
	buf.WriteString("\n}\n")
	return buf.Bytes(), anchor
}

// genRefSliceParams generates a v0.0.2 program with a function having n
// parameters of type ref []u8 (rule 12.6).
func genRefSliceParams(n int) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(n * 24)
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("fn many(\n")

	anchor := -1
	for i := 0; i < n; i++ {
		if i == limitFnParams {
			anchor = buf.Len() + 4
		}
		fmt.Fprintf(&buf, "    p%d: ref []u8,\n", i)
	}
	buf.WriteString(") {}\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

// genNestedTypeBrackets generates a v0.0.2 program with List[ and [] nested in
// brackets to the given open-bracket depth (rule 12.6). At depth 256 there is no
// phase 1-3 error and the inner []u8 triggers E4020 (5.10); at 257 it triggers E9001.
func genNestedTypeBrackets(depth int) limitCase {
	var buf bytes.Buffer
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString("fn f(x: ref List[[")

	// Three brackets are already open: '(', '[', '['.
	parens := depth - 3
	e9001Anchor := -1
	for i := 0; i < parens; i++ {
		if 3+i == limitBrackets {
			e9001Anchor = buf.Len()
		}
		buf.WriteByte('(')
	}
	buf.WriteByte('1')
	for i := 0; i < parens; i++ {
		buf.WriteByte(')')
	}
	buf.WriteByte(']')
	e4020Anchor := buf.Len()
	buf.WriteString("[]u8]) {}\n\nfn main() {}\n")
	src := buf.Bytes()

	if e9001Anchor >= 0 {
		tc := makeLimitCase("rule_12_6/v2_nested_type_brackets_over_limit", "limit_v2_type_brackets_over.chi", src, e9001Anchor)
		return tc
	}
	line, col := lineColAt(src, e4020Anchor)
	return limitCase{
		name:      "rule_12_6/v2_nested_type_brackets_at_limit",
		fileName:  "limit_v2_type_brackets_ok.chi",
		src:       src,
		expectErr: true,
		code:      "E4020",
		line:      line,
		col:       col,
	}
}

func generateV2LimitCases() []limitCase {
	src, anchor := genStringTokens(limitTokens)
	c1 := makeLimitCase("rule_12_6/v2_string_tokens_at_limit", "limit_v2_string_tokens_ok.chi", src, anchor)
	src, anchor = genStringTokens(limitTokens + 1)
	c2 := makeLimitCase("rule_12_6/v2_string_tokens_over_limit", "limit_v2_string_tokens_over.chi", src, anchor)

	src, anchor = genStringFileSize(0)
	c3 := makeLimitCase("rule_12_6/v2_string_file_size_at_limit", "limit_v2_string_file_size_ok.chi", src, anchor)
	src, anchor = genStringFileSize(1)
	c4 := makeLimitCase("rule_12_6/v2_string_file_size_over_limit", "limit_v2_string_file_size_over.chi", src, anchor)

	src, anchor = genBracketsWithString(limitBrackets, true)
	c5 := makeLimitCase("rule_12_6/v2_brackets_with_string_at_limit", "limit_v2_brackets_ok.chi", src, anchor)
	src, anchor = genBracketsWithString(limitBrackets+1, false)
	c6 := makeLimitCase("rule_12_6/v2_brackets_over_limit", "limit_v2_brackets_over.chi", src, anchor)

	src, anchor = genRefSliceParams(limitFnParams)
	c7 := makeLimitCase("rule_12_6/v2_ref_slice_params_at_limit", "limit_v2_ref_slice_params_ok.chi", src, anchor)
	src, anchor = genRefSliceParams(limitFnParams + 1)
	c8 := makeLimitCase("rule_12_6/v2_ref_slice_params_over_limit", "limit_v2_ref_slice_params_over.chi", src, anchor)

	c9 := genNestedTypeBrackets(limitBrackets)
	c10 := genNestedTypeBrackets(limitBrackets + 1)

	return []limitCase{c1, c2, c3, c4, c5, c6, c7, c8, c9, c10}
}

func (r testRunner) runLimitCheckCase(workDir string, tc limitCase) error {
	if err := os.WriteFile(filepath.Join(workDir, tc.fileName), tc.src, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", tc.fileName, err)
	}
	res := r.execCmd(workDir, r.bin, "check", tc.fileName)
	if tc.expectErr {
		if err := r.checkExecOK(res, 1, "check", nil); err != nil {
			return err
		}
		if res.stdout != "" {
			return errors.New(formatFailure("expected empty stdout", res, nil))
		}
		return checkLimitDiagnostics(res, tc)
	}
	return checkCleanSuccess(r, res, "check")
}

// TestCompilerLimitsV2 checks the rule 12.6 limits with v0.0.2 constructs using
// chidoli check, gated on any test of a 12/ section and check in compiler/conformance.txt (or CHIDOLI_ALL=1).
func TestCompilerLimitsV2(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated v0.0.2 12.6 limit tests in -short mode")
	}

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
	listed := anySectionTestListed(allTests, required, suiteVersions, "12") && required[checkSectionEntry]
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("no test of a 12/ section or %q not listed in %s; set CHIDOLI_ALL=1 to run", checkSectionEntry, listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

	for _, tc := range generateV2LimitCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := runner.runLimitCheckCase(t.TempDir(), tc); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
		})
	}
}

func TestLimitGeneratorsV2(t *testing.T) {
	t.Parallel()

	src, anchor := genStringTokens(limitTokens)
	if got := countSimpleTokens(src); got != limitTokens || anchor != -1 {
		t.Fatalf("v2_string_tokens_at_limit: tokens=%d anchor=%d, want %d and -1", got, anchor, limitTokens)
	}
	if len(src) > limitFileSize {
		t.Fatalf("v2_string_tokens_at_limit exceeds 4 MiB: %d", len(src))
	}
	src, anchor = genStringTokens(limitTokens + 1)
	if got := countSimpleTokens(src); got != limitTokens+1 || anchor < 0 || src[anchor] != '}' {
		t.Fatalf("v2_string_tokens_over_limit: tokens=%d anchor=%d", got, anchor)
	}
	if len(src) > limitFileSize {
		t.Fatalf("v2_string_tokens_over_limit exceeds 4 MiB: %d", len(src))
	}

	src, anchor = genStringFileSize(0)
	if len(src) != limitFileSize || anchor != -1 {
		t.Fatalf("v2_string_file_size_at_limit: len=%d anchor=%d", len(src), anchor)
	}
	src, anchor = genStringFileSize(1)
	if len(src) != limitFileSize+1 || anchor != limitFileSize || src[anchor] != '}' {
		t.Fatalf("v2_string_file_size_over_limit: len=%d anchor=%d", len(src), anchor)
	}

	src, anchor = genBracketsWithString(limitBrackets, true)
	if anchor != -1 || !bytes.Contains(src, []byte("\"([{[(\".len")) {
		t.Fatalf("v2_brackets_with_string_at_limit: unexpected anchor %d or missing string", anchor)
	}
	src, anchor = genBracketsWithString(limitBrackets+1, false)
	openAtAnchor := bytes.Count(src[:anchor+1], []byte{'('}) - bytes.Count(src[:anchor+1], []byte{')'}) + bytes.Count(src[:anchor+1], []byte{'{'})
	if anchor < 0 || src[anchor] != '(' || openAtAnchor != limitBrackets+1 {
		t.Fatalf("v2_brackets_over_limit: bad anchor %d (open=%d)", anchor, openAtAnchor)
	}

	src, anchor = genRefSliceParams(limitFnParams)
	if bytes.Count(src, []byte(": ref []u8,\n")) != limitFnParams || anchor != -1 {
		t.Fatalf("v2_ref_slice_params_at_limit: unexpected count or anchor %d", anchor)
	}
	src, anchor = genRefSliceParams(limitFnParams + 1)
	if !bytes.HasPrefix(src[anchor:], []byte("p65536: ref []u8,\n")) {
		t.Fatalf("v2_ref_slice_params_over_limit: bad anchor at %d", anchor)
	}

	c256 := genNestedTypeBrackets(limitBrackets)
	if !c256.expectErr || c256.code != "E4020" {
		t.Fatalf("v2_nested_type_brackets_at_limit: got (%v, %q), want E4020", c256.expectErr, c256.code)
	}
	c257 := genNestedTypeBrackets(limitBrackets + 1)
	if !c257.expectErr || c257.code != "E9001" {
		t.Fatalf("v2_nested_type_brackets_over_limit: got (%v, %q), want E9001", c257.expectErr, c257.code)
	}

	src, anchor = genTypeDepthChain(limitTypeDepth, false)
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth || anchor != -1 {
		t.Fatalf("type_depth_chain_at_limit: unexpected struct count or anchor %d", anchor)
	}
	src, anchor = genTypeDepthChain(limitTypeDepth+1, false)
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth+1 || anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("S1001 {\n")) {
		t.Fatalf("type_depth_chain_over_limit: bad anchor at %d", anchor)
	}
	src, anchor = genTypeDepthChain(limitTypeDepth+1, true)
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth+1 || anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("S1001 {\n")) {
		t.Fatalf("type_depth_chain_reverse_over_limit: bad anchor at %d", anchor)
	}

	src, anchor = genTypeDepthArrayField()
	if anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("[1]S1000\n")) {
		t.Fatalf("type_depth_array_field_over_limit: bad anchor at %d", anchor)
	}

	src, anchor = genTypeDepthRefSliceParam(false)
	if anchor != -1 || !bytes.Contains(src, []byte("s: ref []S1000")) {
		t.Fatalf("type_depth_ref_slice_param_at_limit: unexpected anchor %d or missing param", anchor)
	}
	src, anchor = genTypeDepthRefSliceParam(true)
	if anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("[1]S1000)")) {
		t.Fatalf("type_depth_ref_slice_array_param_over_limit: bad anchor at %d", anchor)
	}

	src, anchor = genTypeDepthAlternating(false)
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth/2 || anchor != -1 {
		t.Fatalf("type_depth_alternating_at_limit: unexpected struct count or anchor %d", anchor)
	}
	src, anchor = genTypeDepthAlternating(true)
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth/2+1 || anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("[1]S1000\n")) {
		t.Fatalf("type_depth_alternating_over_limit: bad anchor at %d", anchor)
	}

	src, anchor = genTypeDepthArrayLiteral()
	if anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("[v]\n")) {
		t.Fatalf("type_depth_array_literal_over_limit: bad anchor at %d", anchor)
	}

	src, anchor = genTypeDepthStructWithFields("    a: S1000\n    b: u8\n")
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth+1 || anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("S1001 {\n    a: S1000\n    b: u8\n")) {
		t.Fatalf("type_depth_first_field_over_limit: bad anchor at %d", anchor)
	}
	src, anchor = genTypeDepthStructWithFields("    a: u8\n    b: S1000\n")
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth+1 || anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("S1001 {\n    a: u8\n    b: S1000\n")) {
		t.Fatalf("type_depth_last_field_over_limit: bad anchor at %d", anchor)
	}
	src, anchor = genTypeDepthStructWithFields("    a: [0]S999\n")
	if bytes.Count(src, []byte("struct S")) != limitTypeDepth+1 || anchor < 0 || !bytes.HasPrefix(src[anchor:], []byte("S1001 {\n    a: [0]S999\n")) {
		t.Fatalf("type_depth_zero_len_array_field_over_limit: bad anchor at %d", anchor)
	}
}

// writeStructChain writes structs S1..Sn (or Sn..S1 when reverse is true),
// where S1 has an i32 field and each Sk (k > 1) has a field of type S(k-1).
// When n > limitTypeDepth, it returns the byte offset of S1001 in its declaration.
func writeStructChain(buf *bytes.Buffer, n int, reverse bool) int {
	anchor := -1
	for step := 0; step < n; step++ {
		k := step + 1
		if reverse {
			k = n - step
		}
		if k == limitTypeDepth+1 {
			anchor = buf.Len() + len("struct ")
		}
		fmt.Fprintf(buf, "struct S%d {\n", k)
		if k == 1 {
			buf.WriteString("    f: i32\n")
		} else {
			fmt.Fprintf(buf, "    f: S%d\n", k-1)
		}
		buf.WriteString("}\n\n")
	}
	return anchor
}

// genTypeDepthChain generates a v0.0.2 program with a chain of n structs
// (declared in reverse order when reverse is true), a local zeroed() of Sn in
// main, and a print of its innermost field (rule 5.6).
func genTypeDepthChain(n int, reverse bool) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(n*32 + 128)
	buf.WriteString("// rule: 5.6\n")
	anchor := writeStructChain(&buf, n, reverse)

	fmt.Fprintf(&buf, "fn main() {\n    let x: S%d = zeroed()\n    print(x", n)
	for i := 0; i < n; i++ {
		buf.WriteString(".f")
	}
	buf.WriteString(")\n}\n")
	return buf.Bytes(), anchor
}

// genTypeDepthArrayField generates S1..S1000 and a struct with field [1]S1000 (rule 5.6).
func genTypeDepthArrayField() ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(limitTypeDepth*32 + 128)
	buf.WriteString("// rule: 5.6\n")
	writeStructChain(&buf, limitTypeDepth, false)

	buf.WriteString("struct Wrap {\n    a: ")
	anchor := buf.Len()
	buf.WriteString("[1]S1000\n}\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

// genTypeDepthRefSliceParam generates S1..S1000 and a function taking ref []S1000
// (accepted) or ref [][1]S1000 (E4012 at the second '[') (rule 5.6).
func genTypeDepthRefSliceParam(nestedArray bool) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(limitTypeDepth*32 + 256)
	buf.WriteString("// rule: 5.6\n")
	writeStructChain(&buf, limitTypeDepth, false)

	if !nestedArray {
		buf.WriteString("fn take(s: ref []S1000) {\n    print(s.len)\n}\n\n")
		buf.WriteString("fn main() {\n    arena a(1024) {\n        var xs: []S1000 = alloc_zeroed(mut a, 1)\n        take(xs)\n    }\n}\n")
		return buf.Bytes(), -1
	}

	buf.WriteString("fn take(s: ref []")
	anchor := buf.Len()
	buf.WriteString("[1]S1000) {}\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

// genTypeDepthAlternating generates alternating structs and [1] arrays of depth
// 1,000 (accepted) or 1,001 (E4012 at the '[' of [1]S1000 inside S1002) (rule 5.6).
func genTypeDepthAlternating(overLimit bool) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow((limitTypeDepth/2)*36 + 2048)
	buf.WriteString("// rule: 5.6\n")

	count := limitTypeDepth / 2
	for i := 1; i <= count; i++ {
		depth := i * 2
		fmt.Fprintf(&buf, "struct S%d {\n", depth)
		if i == 1 {
			buf.WriteString("    f: [1]i32\n")
		} else {
			fmt.Fprintf(&buf, "    f: [1]S%d\n", depth-2)
		}
		buf.WriteString("}\n\n")
	}

	if !overLimit {
		fmt.Fprintf(&buf, "fn main() {\n    let x: S%d = zeroed()\n    print(x", limitTypeDepth)
		for i := 0; i < count; i++ {
			buf.WriteString(".f[0]")
		}
		buf.WriteString(")\n}\n")
		return buf.Bytes(), -1
	}

	fmt.Fprintf(&buf, "struct S%d {\n    f: ", limitTypeDepth+2)
	anchor := buf.Len()
	fmt.Fprintf(&buf, "[1]S%d\n}\n\nfn main() {}\n", limitTypeDepth)
	return buf.Bytes(), anchor
}

// genTypeDepthArrayLiteral generates S1..S1000 and an untyped array literal [v]
// holding one S1000 value (rule 5.6).
func genTypeDepthArrayLiteral() ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(limitTypeDepth*32 + 128)
	buf.WriteString("// rule: 5.6\n")
	writeStructChain(&buf, limitTypeDepth, false)

	buf.WriteString("fn main() {\n    let v: S1000 = zeroed()\n    let a = ")
	anchor := buf.Len()
	buf.WriteString("[v]\n}\n")
	return buf.Bytes(), anchor
}

// genTypeDepthStructWithFields generates S1..S1000 and a struct S1001 with
// the given field lines, returning the byte offset of S1001 as the E4012 anchor
// (rule 5.6).
func genTypeDepthStructWithFields(fields string) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(limitTypeDepth*32 + len(fields) + 64)
	buf.WriteString("// rule: 5.6\n")
	writeStructChain(&buf, limitTypeDepth, false)

	buf.WriteString("struct ")
	anchor := buf.Len()
	buf.WriteString("S1001 {\n")
	buf.WriteString(fields)
	buf.WriteString("}\n\nfn main() {}\n")
	return buf.Bytes(), anchor
}

func generateTypeDepthLimitCases() []limitCase {
	src, anchor := genTypeDepthChain(limitTypeDepth, false)
	c1 := makeLimitCaseWithCode("rule_5_6/struct_chain_at_limit", "limit_type_depth_chain_ok.chi", "E4012", src, anchor)
	src, anchor = genTypeDepthChain(limitTypeDepth+1, false)
	c2 := makeLimitCaseWithCode("rule_5_6/struct_chain_over_limit", "limit_type_depth_chain_over.chi", "E4012", src, anchor)
	src, anchor = genTypeDepthChain(limitTypeDepth+1, true)
	c3 := makeLimitCaseWithCode("rule_5_6/struct_chain_reverse_over_limit", "limit_type_depth_chain_rev_over.chi", "E4012", src, anchor)

	src, anchor = genTypeDepthArrayField()
	c4 := makeLimitCaseWithCode("rule_5_6/array_field_over_limit", "limit_type_depth_array_field_over.chi", "E4012", src, anchor)

	src, anchor = genTypeDepthRefSliceParam(false)
	c5 := makeLimitCaseWithCode("rule_5_6/ref_slice_param_at_limit", "limit_type_depth_ref_slice_ok.chi", "E4012", src, anchor)
	src, anchor = genTypeDepthRefSliceParam(true)
	c6 := makeLimitCaseWithCode("rule_5_6/ref_slice_array_param_over_limit", "limit_type_depth_ref_slice_array_over.chi", "E4012", src, anchor)

	src, anchor = genTypeDepthAlternating(false)
	c7 := makeLimitCaseWithCode("rule_5_6/alternating_at_limit", "limit_type_depth_alt_ok.chi", "E4012", src, anchor)
	src, anchor = genTypeDepthAlternating(true)
	c8 := makeLimitCaseWithCode("rule_5_6/alternating_over_limit", "limit_type_depth_alt_over.chi", "E4012", src, anchor)

	src, anchor = genTypeDepthArrayLiteral()
	c9 := makeLimitCaseWithCode("rule_5_6/array_literal_over_limit", "limit_type_depth_array_lit_over.chi", "E4012", src, anchor)

	src, anchor = genTypeDepthStructWithFields("    a: S1000\n    b: u8\n")
	c10 := makeLimitCaseWithCode("rule_5_6/first_field_over_limit", "limit_type_depth_first_field_over.chi", "E4012", src, anchor)

	src, anchor = genTypeDepthStructWithFields("    a: u8\n    b: S1000\n")
	c11 := makeLimitCaseWithCode("rule_5_6/last_field_over_limit", "limit_type_depth_last_field_over.chi", "E4012", src, anchor)

	src, anchor = genTypeDepthStructWithFields("    a: [0]S999\n")
	c12 := makeLimitCaseWithCode("rule_5_6/zero_len_array_field_over_limit", "limit_type_depth_zero_len_array_field_over.chi", "E4012", src, anchor)

	return []limitCase{c1, c2, c3, c4, c5, c6, c7, c8, c9, c10, c11, c12}
}

// TestCompilerTypeDepthLimits checks the rule 5.6 value type depth limit (1,000)
// using generated sources built with chidoli build (so accepted cases also go
// through the C compiler).
func TestCompilerTypeDepthLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 5.6 type depth limit tests in -short mode")
	}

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
	listed := anySectionTestListed(allTests, required, suiteVersions, "05")
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("no test of a 05/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

	for _, tc := range generateTypeDepthLimitCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := runner.runLimitCase(t.TempDir(), tc); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
		})
	}
}

type cBracketDepth struct {
	paren, bracket, brace int
}

// maxCBracketDepth scans C source text and returns the maximum simultaneous
// nesting depth of '(', '[' and '{' separately, ignoring comments, string
// literals, and character literals (rule 14.5).
func maxCBracketDepth(src []byte) (cBracketDepth, error) {
	var cur, maxD cBracketDepth
	for i := 0; i < len(src); {
		b := src[i]
		switch {
		case b == '/' && i+1 < len(src) && src[i+1] == '/':
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case b == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			closed := false
			for i+1 < len(src) {
				if src[i] == '*' && src[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return maxD, errors.New("unterminated block comment in C output")
			}
		case b == '"' || b == '\'':
			quote := b
			i++
			closed := false
			for i < len(src) {
				c := src[i]
				i++
				if c == '\\' && i < len(src) {
					i++
				} else if c == quote {
					closed = true
					break
				}
			}
			if !closed {
				return maxD, fmt.Errorf("unterminated %q literal in C output", quote)
			}
		case b == '(':
			cur.paren++
			if cur.paren > maxD.paren {
				maxD.paren = cur.paren
			}
			i++
		case b == ')':
			cur.paren--
			if cur.paren < 0 {
				return maxD, errors.New("unmatched ')' in C output")
			}
			i++
		case b == '[':
			cur.bracket++
			if cur.bracket > maxD.bracket {
				maxD.bracket = cur.bracket
			}
			i++
		case b == ']':
			cur.bracket--
			if cur.bracket < 0 {
				return maxD, errors.New("unmatched ']' in C output")
			}
			i++
		case b == '{':
			cur.brace++
			if cur.brace > maxD.brace {
				maxD.brace = cur.brace
			}
			i++
		case b == '}':
			cur.brace--
			if cur.brace < 0 {
				return maxD, errors.New("unmatched '}' in C output")
			}
			i++
		default:
			i++
		}
	}
	if cur.paren != 0 || cur.bracket != 0 || cur.brace != 0 {
		return maxD, fmt.Errorf("unclosed brackets in C output: (=%d [=%d {=%d", cur.paren, cur.bracket, cur.brace)
	}
	return maxD, nil
}

func TestMaxCBracketDepth(t *testing.T) {
	t.Parallel()
	const sample = `// ((((( [[[[[ {{{{{
/* ((( [[ { */
int f(int a) {
    const char *s = "((( \" [[ {{{";
    char c1 = '(';
    char c2 = '\'';
    char c3 = '{';
    int x = ((a + (1)));
    int y = arr[idx[0]];
    if (x) { { int z = 0; } }
    return x + y;
}
`
	got, err := maxCBracketDepth([]byte(sample))
	if err != nil {
		t.Fatalf("maxCBracketDepth(sample): %v", err)
	}
	want := cBracketDepth{paren: 3, bracket: 2, brace: 3}
	if got != want {
		t.Fatalf("maxCBracketDepth(sample) = %+v, want %+v", got, want)
	}
	if _, err := maxCBracketDepth([]byte("int f() { ) }\n")); err == nil {
		t.Fatal("expected error for unmatched ')'")
	}
	if _, err := maxCBracketDepth([]byte("int f() {\n")); err == nil {
		t.Fatal("expected error for unclosed '{'")
	}
	if _, err := maxCBracketDepth([]byte("/* unclosed")); err == nil {
		t.Fatal("expected error for unterminated block comment")
	}
	if _, err := maxCBracketDepth([]byte("const char *s = \"unclosed;")); err == nil {
		t.Fatal("expected error for unterminated string literal")
	}
}

func genCBracketNestedIfAdd() []byte {
	var buf bytes.Buffer
	buf.WriteString("// rule: 14.5\nfn main() {\n    var x: i64 = 1\n")
	depth := limitBrackets - 1 // main's '{' is 1; 255 nested if blocks make 256
	for i := 0; i < depth; i++ {
		buf.WriteString("if true {\n")
	}
	buf.WriteString("x = x + 1\n")
	for i := 0; i < depth; i++ {
		buf.WriteString("}\n")
	}
	buf.WriteString("print(x)\n}\n")
	return buf.Bytes()
}

func genCBracketNestedCalls() []byte {
	var buf bytes.Buffer
	buf.WriteString("// rule: 14.5\nfn id(x: i64) -> i64 {\n    return x\n}\n\nfn main() {\n    let n: i64 = ")
	depth := limitBrackets - 1 // main's '{' is 1; 255 nested calls make 256
	for i := 0; i < depth; i++ {
		buf.WriteString("id(")
	}
	buf.WriteByte('1')
	for i := 0; i < depth; i++ {
		buf.WriteByte(')')
	}
	buf.WriteString("\n    print(n)\n}\n")
	return buf.Bytes()
}

func genCBracketNestedArrayLit() []byte {
	var buf bytes.Buffer
	depth := limitBrackets - 1 // main's '{' is 1; 255 nested '[' make 256
	buf.WriteString("// rule: 14.5\nfn main() {\n    let a: ")
	for i := 0; i < depth; i++ {
		buf.WriteString("[1]")
	}
	buf.WriteString("i32 = ")
	for i := 0; i < depth; i++ {
		buf.WriteByte('[')
	}
	buf.WriteByte('1')
	for i := 0; i < depth; i++ {
		buf.WriteByte(']')
	}
	buf.WriteString("\n    print(a")
	for i := 0; i < depth; i++ {
		buf.WriteString("[0]")
	}
	buf.WriteString(")\n}\n")
	return buf.Bytes()
}

func genCBracketNestedStructLit() []byte {
	var buf bytes.Buffer
	depth := limitBrackets - 1 // main's '{' is 1; 255 nested struct literals make 256
	buf.WriteString("// rule: 14.5\n")
	writeStructChain(&buf, depth, false)
	fmt.Fprintf(&buf, "fn main() {\n    let s: S%d = ", depth)
	for i := depth; i >= 1; i-- {
		fmt.Fprintf(&buf, "S%d { f: ", i)
	}
	buf.WriteByte('1')
	for i := 0; i < depth; i++ {
		buf.WriteString(" }")
	}
	buf.WriteString("\n    print(s")
	for i := 0; i < depth; i++ {
		buf.WriteString(".f")
	}
	buf.WriteString(")\n}\n")
	return buf.Bytes()
}

func genCBracketLogicChains() []byte {
	var buf bytes.Buffer
	const chainLen = 300
	buf.WriteString("// rule: 14.5\nfn main() {\n    var b: bool = true\n    if b")
	for i := 0; i < chainLen; i++ {
		buf.WriteString(" and b")
	}
	buf.WriteString(" {\n        print(1)\n    }\n    if b")
	for i := 0; i < chainLen; i++ {
		buf.WriteString(" or b")
	}
	buf.WriteString(" {\n        print(2)\n    }\n}\n")
	return buf.Bytes()
}

// TestCompilerCBracketDepth checks rule 14.5: for accepted programs up to the
// 12.6 limits, the generated C never has more than 256 brackets of one kind
// ('(', '[' or '{') open at once.
func TestCompilerCBracketDepth(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 14.5 C bracket depth tests in -short mode")
	}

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
	listed := anySectionTestListed(allTests, required, suiteVersions, "12")
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("no test of a 12/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

	parensSrc, _ := genBracketsWithString(limitBrackets, false)
	deepStructSrc, _ := genTypeDepthChain(limitTypeDepth, false)

	cases := []struct {
		name     string
		fileName string
		src      []byte
	}{
		{"rule_14_5/nested_if_checked_add", "c_brackets_if_add.chi", genCBracketNestedIfAdd()},
		{"rule_14_5/nested_parens", "c_brackets_parens.chi", parensSrc},
		{"rule_14_5/nested_calls", "c_brackets_calls.chi", genCBracketNestedCalls()},
		{"rule_14_5/nested_array_literals", "c_brackets_array_lit.chi", genCBracketNestedArrayLit()},
		{"rule_14_5/nested_struct_literals", "c_brackets_struct_lit.chi", genCBracketNestedStructLit()},
		{"rule_14_5/logic_chains_and_or", "c_brackets_logic.chi", genCBracketLogicChains()},
		{"rule_14_5/deepest_struct_nesting", "c_brackets_deep_struct.chi", deepStructSrc},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(workDir, tc.fileName), tc.src, 0o644); err != nil {
				t.Fatalf("writing %s: %v", tc.fileName, err)
			}
			cFile := strings.TrimSuffix(tc.fileName, ".chi") + ".c"
			res := runner.execCmd(workDir, runner.bin, "build", tc.fileName, "--virtual-clock", "--emit-c", cFile)
			if err := runner.checkBuildOK(res, "build", tc.fileName); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
			cBytes, err := os.ReadFile(filepath.Join(workDir, cFile))
			if err != nil {
				t.Fatalf("reading emitted C %s: %v", cFile, err)
			}
			depth, err := maxCBracketDepth(cBytes)
			if err != nil {
				t.Fatalf("scanning emitted C: %v", err)
			}
			t.Logf("max C bracket depth: (=%d [=%d {=%d", depth.paren, depth.bracket, depth.brace)
			if depth.paren > limitBrackets || depth.bracket > limitBrackets || depth.brace > limitBrackets {
				msg := fmt.Sprintf("generated C exceeded %d open brackets: (=%d [=%d {=%d",
					limitBrackets, depth.paren, depth.bracket, depth.brace)
				if !listed {
					t.Skip(msg)
				}
				t.Fatal(msg)
			}
		})
	}
}

// genTypeDepthV3 generates the structs S1..S1000 followed by tail, a program of
// v0.0.3 constructs for rule 5.6 (unions, Option, Result, Some). The anchor is
// the byte offset of the first occurrence of mark in tail, or -1 when mark is
// empty.
func genTypeDepthV3(tail, mark string) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(limitTypeDepth*32 + len(tail) + 64)
	buf.WriteString("// rule: 5.6\n")
	writeStructChain(&buf, limitTypeDepth, false)
	anchor := -1
	if mark != "" {
		i := strings.Index(tail, mark)
		if i < 0 {
			panic("genTypeDepthV3: mark not in tail")
		}
		anchor = buf.Len() + i
	}
	buf.WriteString(tail)
	return buf.Bytes(), anchor
}

const (
	typeDepthV3ValidTail = "union Deep {\n    Data(S999)\n}\n\n" +
		"fn probe(s: ref S999, o: ref Option[S999], r: ref Result[S999, i32], d: ref Deep) {\n    let a = Some(s)\n}\n\n" +
		"fn main() {}\n"
	typeDepthV3OptionTail = "fn probe(o: ref Option[S1000]) {}\n\nfn main() {}\n"
	typeDepthV3SomeTail   = "fn probe(s: ref S1000) {\n    let a = Some(s)\n}\n\nfn main() {}\n"
	typeDepthV3UnionTail  = "union Deep {\n    Data(S1000)\n}\n\nfn main() {}\n"
)

// generateTypeDepthV3LimitCases returns the rule 5.6 depth cases that need
// v0.0.3 (they run when a test of section 05 of v0.0.3 or later is listed for
// the compiler): the examples of 5.6 with S1001 and [1]S1000, and the depth of
// unions, Option, Result and Some.
func generateTypeDepthV3LimitCases() []limitCase {
	const code = "E4012"
	src, anchor := genTypeDepthChain(limitTypeDepth+1, false)
	c1 := makeLimitCaseWithCode("rule_5_6/v3_struct_s1001_over_limit", "limit_type_depth_v3_s1001_over.chi", code, src, anchor)
	src, anchor = genTypeDepthArrayField()
	c2 := makeLimitCaseWithCode("rule_5_6/v3_array_of_s1000_over_limit", "limit_type_depth_v3_array_s1000_over.chi", code, src, anchor)

	src, anchor = genTypeDepthV3(typeDepthV3ValidTail, "")
	c3 := makeLimitCaseWithCode("rule_5_6/v3_depth_at_limit_valid", "limit_type_depth_v3_ok.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV3OptionTail, "Option[S1000]")
	c4 := makeLimitCaseWithCode("rule_5_6/v3_option_over_limit", "limit_type_depth_v3_option_over.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV3SomeTail, "Some(s)")
	c5 := makeLimitCaseWithCode("rule_5_6/v3_some_over_limit", "limit_type_depth_v3_some_over.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV3UnionTail, "Deep")
	c6 := makeLimitCaseWithCode("rule_5_6/v3_union_over_limit", "limit_type_depth_v3_union_over.chi", code, src, anchor)

	return []limitCase{c1, c2, c3, c4, c5, c6}
}

func TestCheckLimitDiagnostics(t *testing.T) {
	t.Parallel()
	tc := limitCase{fileName: "a.chi", expectErr: true, code: "E4012", line: 3, col: 5}
	first := "error[E4012] a.chi:3:5: type nesting too deep\n"
	cases := []struct {
		name   string
		stderr string
		ok     bool
	}{
		{"one_error", first, true},
		{"one_error_with_help", first + "help: shorten the chain\n", true},
		{"second_error", first + "error[E4012] a.chi:4:1: type nesting too deep\n", false},
		{"second_error_other_code", first + "error[E4001] a.chi:9:1: unknown type\n", false},
		{"second_error_after_help", first + "help: shorten the chain\nerror[E4012] a.chi:4:1: x\n", false},
		{"more_errors_line", first + "more errors: 1\n", false},
		{"wrong_position", "error[E4012] a.chi:3:6: x\n", false},
		{"wrong_code", "error[E4013] a.chi:3:5: x\n", false},
		{"empty", "", false},
	}
	for _, c := range cases {
		err := checkLimitDiagnostics(execResult{stderr: c.stderr}, tc)
		if (err == nil) != c.ok {
			t.Errorf("%s: got err=%v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestLimitGeneratorsV3(t *testing.T) {
	t.Parallel()

	cases := generateTypeDepthV3LimitCases()
	if len(cases) != 6 {
		t.Fatalf("got %d cases, want 6", len(cases))
	}
	byName := map[string]limitCase{}
	for _, c := range cases {
		byName[c.name] = c
	}
	for _, name := range []string{"v3_depth_at_limit_valid"} {
		c := byName["rule_5_6/"+name]
		if c.expectErr || bytes.Count(c.src, []byte("struct S")) != limitTypeDepth || !bytes.Contains(c.src, []byte("Option[S999]")) {
			t.Fatalf("%s: unexpected case", name)
		}
	}
	const base = 2 + 4*limitTypeDepth // first line after the chain
	over := []struct {
		name, at  string
		line, col int // 0: only the anchor text is checked
	}{
		{"v3_struct_s1001_over_limit", "S1001 {", base, 8},
		{"v3_array_of_s1000_over_limit", "[1]S1000", 0, 0},
		{"v3_option_over_limit", "Option[S1000]", base, 17},
		{"v3_some_over_limit", "Some(s)", base + 1, 13},
		{"v3_union_over_limit", "Deep", base, 7},
	}
	for _, w := range over {
		c := byName["rule_5_6/"+w.name]
		if !c.expectErr || c.code != "E4012" || (w.line != 0 && (c.line != w.line || c.col != w.col)) {
			t.Fatalf("%s: expectErr=%v code=%s at %d:%d, want %d:%d", w.name, c.expectErr, c.code, c.line, c.col, w.line, w.col)
		}
		lines := bytes.Split(c.src, []byte("\n"))
		if !bytes.HasPrefix(lines[c.line-1][c.col-1:], []byte(w.at)) {
			t.Fatalf("%s: anchor %d:%d does not start with %q", w.name, c.line, c.col, w.at)
		}
	}
}

// TestCompilerTypeDepthLimitsV3 checks the rule 5.6 depth cases for unions,
// Option, Result and Some. It runs when a test of a 05/ section is listed in
// compiler/conformance.txt (or with CHIDOLI_ALL=1).
func TestCompilerTypeDepthLimitsV3(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 5.6 type depth limit tests in -short mode")
	}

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
	listed := anySectionTestListed(allTests, required, suiteVersions, "05")
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("no test of a 05/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

	for _, tc := range generateTypeDepthV3LimitCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := runner.runLimitCase(t.TempDir(), tc); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
		})
	}
}

const (
	typeDepthV4ValidTail = "struct World {\n    p: Pool[S1000]\n    v: S999\n}\n\n" +
		"fn probe(h: Handle[S1000], p: ref Pool[S1000], w: ref World, ps: mut Pool[S999], hs: Handle[S999]) {\n" +
		"    let g = get(ps, hs)\n" +
		"    let s = set(mut ps, hs, zeroed())\n" +
		"    let r = remove(mut ps, hs)\n" +
		"}\n\nfn main() {}\n"
	typeDepthV4HandleOverTail     = "fn probe(h: Handle[[1]S1000]) {}\n\nfn main() {}\n"
	typeDepthV4PoolOverTail       = "fn probe(p: ref Pool[[1]S1000]) {}\n\nfn main() {}\n"
	typeDepthV4PoolStructOverTail = "struct World {\n    p: Pool[i32]\n    v: S1000\n}\n\nfn main() {}\n"
	typeDepthV4PoolGetOverTail    = "fn probe(p: ref Pool[S1000], h: Handle[S1000]) {\n    let a = get(p, h)\n}\n\nfn main() {}\n"
	typeDepthV4PoolSetOverTail    = "fn probe(p: mut Pool[S1000], h: Handle[S1000]) {\n    let a = set(mut p, h, zeroed())\n}\n\nfn main() {}\n"
	typeDepthV4PoolRemoveOverTail = "fn probe(p: mut Pool[S1000], h: Handle[S1000]) {\n    let a = remove(mut p, h)\n}\n\nfn main() {}\n"
)

// genTypeDepthV4HandleZeroTail returns the tail for v4_handle_depth_zero_valid:
// in addition to Handle[S1000] in Option, array and structs, it builds a chain
// of limitTypeDepth structs H1..H1000 whose innermost struct holds Handle[S1000],
// which is valid (depth 1,000) only if a handle has depth 0 (5.6).
func genTypeDepthV4HandleZeroTail() string {
	var buf bytes.Buffer
	buf.Grow(limitTypeDepth*32 + 256)
	buf.WriteString("struct H1 {\n    h: Handle[S1000]\n}\n\n")
	for i := 2; i <= limitTypeDepth; i++ {
		fmt.Fprintf(&buf, "struct H%d {\n    v: H%d\n}\n\n", i, i-1)
	}
	buf.WriteString("struct DeepThroughHandle {\n    h: Handle[S1000]\n    v: S999\n}\n\n")
	buf.WriteString("fn probe(o: Option[Handle[S1000]], a: [1]Handle[S1000], hc: ref H1000, d: ref DeepThroughHandle) {}\n\n")
	buf.WriteString("fn main() {}\n")
	return buf.String()
}

// generateTypeDepthV4LimitCases returns the rule 5.6 and 5.17 depth cases for
// Handle, Pool, a pool struct, the Option that get, set and
// remove give, and that an element's depth does not count through a handle (5.6, 5.17).
func generateTypeDepthV4LimitCases() []limitCase {
	const code = "E4012"
	src, anchor := genTypeDepthV3(typeDepthV4ValidTail, "")
	c1 := makeLimitCaseWithCode("rule_5_6/v4_depth_at_limit_valid", "limit_type_depth_v4_ok.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(genTypeDepthV4HandleZeroTail(), "")
	c2 := makeLimitCaseWithCode("rule_5_6/v4_handle_depth_zero_valid", "limit_type_depth_v4_handle_zero_ok.chi", code, src, anchor)

	src, anchor = genTypeDepthV3(typeDepthV4HandleOverTail, "[1]S1000")
	c3 := makeLimitCaseWithCode("rule_5_6/v4_handle_over_limit", "limit_type_depth_v4_handle_over.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV4PoolOverTail, "[1]S1000")
	c4 := makeLimitCaseWithCode("rule_5_6/v4_pool_over_limit", "limit_type_depth_v4_pool_over.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV4PoolStructOverTail, "World")
	c5 := makeLimitCaseWithCode("rule_5_6/v4_pool_struct_over_limit", "limit_type_depth_v4_pool_struct_over.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV4PoolGetOverTail, "get(p, h)")
	c6 := makeLimitCaseWithCode("rule_5_6/v4_pool_get_option_over_limit", "limit_type_depth_v4_pool_get_over.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV4PoolSetOverTail, "set(mut p, h, zeroed())")
	c7 := makeLimitCaseWithCode("rule_5_6/v4_pool_set_option_over_limit", "limit_type_depth_v4_pool_set_over.chi", code, src, anchor)
	src, anchor = genTypeDepthV3(typeDepthV4PoolRemoveOverTail, "remove(mut p, h)")
	c8 := makeLimitCaseWithCode("rule_5_6/v4_pool_remove_option_over_limit", "limit_type_depth_v4_pool_remove_over.chi", code, src, anchor)

	return []limitCase{c1, c2, c3, c4, c5, c6, c7, c8}
}

func TestLimitGeneratorsV4(t *testing.T) {
	t.Parallel()

	cases := generateTypeDepthV4LimitCases()
	if len(cases) != 8 {
		t.Fatalf("got %d cases, want 8", len(cases))
	}
	byName := map[string]limitCase{}
	for _, c := range cases {
		byName[c.name] = c
	}
	for _, name := range []string{"v4_depth_at_limit_valid", "v4_handle_depth_zero_valid"} {
		c := byName["rule_5_6/"+name]
		if c.expectErr || bytes.Count(c.src, []byte("struct S")) != limitTypeDepth {
			t.Fatalf("%s: unexpected case", name)
		}
	}
	if c := byName["rule_5_6/v4_handle_depth_zero_valid"]; bytes.Count(c.src, []byte("struct H")) != limitTypeDepth || !bytes.Contains(c.src, []byte("struct H1 {\n    h: Handle[S1000]\n}")) || !bytes.Contains(c.src, []byte("struct H1000 {\n    v: H999\n}")) {
		t.Fatalf("v4_handle_depth_zero_valid: missing 1,000-struct handle chain")
	}
	const base = 2 + 4*limitTypeDepth // first line after the chain
	over := []struct {
		name, at  string
		line, col int
	}{
		{"v4_handle_over_limit", "[1]S1000", base, 20},
		{"v4_pool_over_limit", "[1]S1000", base, 22},
		{"v4_pool_struct_over_limit", "World", base, 8},
		{"v4_pool_get_option_over_limit", "get(p, h)", base + 1, 13},
		{"v4_pool_set_option_over_limit", "set(mut p, h, zeroed())", base + 1, 13},
		{"v4_pool_remove_option_over_limit", "remove(mut p, h)", base + 1, 13},
	}
	for _, w := range over {
		c := byName["rule_5_6/"+w.name]
		if !c.expectErr || c.code != "E4012" || c.line != w.line || c.col != w.col {
			t.Fatalf("%s: expectErr=%v code=%s at %d:%d, want %d:%d", w.name, c.expectErr, c.code, c.line, c.col, w.line, w.col)
		}
		lines := bytes.Split(c.src, []byte("\n"))
		if !bytes.HasPrefix(lines[c.line-1][c.col-1:], []byte(w.at)) {
			t.Fatalf("%s: anchor %d:%d does not start with %q", w.name, c.line, c.col, w.at)
		}
	}
}

// TestCompilerTypeDepthLimitsV4 checks the rule 5.6 and 5.17 depth cases for
// Handle, Pool, pool structs, and the Option of get, set and remove. It runs
// when a test of a 05/ section is listed in compiler/conformance.txt (or with CHIDOLI_ALL=1).
func TestCompilerTypeDepthLimitsV4(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 5.6 Handle/Pool type depth limit tests in -short mode")
	}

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
	listed := anySectionTestListed(allTests, required, suiteVersions, "05")
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("no test of a 05/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

	for _, tc := range generateTypeDepthV4LimitCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := runner.runLimitCase(t.TempDir(), tc); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err.Error())
			}
		})
	}
}

// TestCompilerByteLiteralBracketsLimit checks that nothing inside a byte
// literal counts as a bracket (rule 31.1, 12.6): a valid program with more
// '(' byte literals than limitBrackets, far from limitTokens, is accepted.
// Skipped while compiler/conformance.txt does not list v0.1.0/31/all_bytes_run.chi.
func TestCompilerByteLiteralBracketsLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 31.1/12.6 byte literal bracket limit test in -short mode")
	}

	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)

	all, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	listed, err := loadConformanceListMode(listFile, all, true)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	if !listed["v0.1.0/31/all_bytes_run.chi"] {
		t.Skipf("%s does not list v0.1.0/31/all_bytes_run.chi", listFile)
	}

	var buf bytes.Buffer
	buf.WriteString("// rule: 31.1, 12.6\n")
	buf.WriteString("fn main() {\n")
	buf.WriteString("    var x: u8 = 0\n")
	for i := 0; i < limitBrackets+10; i++ {
		buf.WriteString("    x = '('\n")
	}
	buf.WriteString("    print(x)\n")
	buf.WriteString("}\n")

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}
	tc := limitCase{
		name:     "rule_31_1/byte_literal_brackets",
		fileName: "limit_byte_brackets_ok.chi",
		src:      buf.Bytes(),
	}
	if err := runner.runLimitCase(t.TempDir(), tc); err != nil {
		t.Fatal(err.Error())
	}
}
