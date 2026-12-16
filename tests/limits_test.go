package tests

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	limitFileSize      = 4 * 1024 * 1024
	limitTokens        = 1_000_000
	limitStructFields  = 65_536
	limitFnParams      = 65_536
	limitArrayElements = 65_536

	limitProcessTimeout = 60 * time.Second
)

type limitCase struct {
	name      string
	fileName  string
	src       []byte
	expectErr bool
	code      string
	line      int
	col       int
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

func makeLimitCase(name, fileName string, src []byte, anchorOffset int) limitCase {
	tc := limitCase{name: name, fileName: fileName, src: src}
	if anchorOffset >= 0 {
		tc.expectErr = true
		tc.code = "E9001"
		tc.line, tc.col = lineColAt(src, anchorOffset)
	}
	return tc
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

	return []limitCase{c1, c2, c3, c4, c5, c6, c7, c8, c9, c10}
}

func (r testRunner) runLimitCase(workDir string, tc limitCase) error {
	if err := os.WriteFile(filepath.Join(workDir, tc.fileName), tc.src, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", tc.fileName, err)
	}
	buildRes := r.execCmd(workDir, r.bin, "build", tc.fileName, "--virtual-clock")
	if tc.expectErr {
		if err := r.checkExecOK(buildRes, 1, "compile", nil); err != nil {
			return err
		}
		wantPrefix := fmt.Sprintf("error[%s] %s:%d:%d:", tc.code, tc.fileName, tc.line, tc.col)
		if !strings.HasPrefix(firstLine(buildRes.stderr), wantPrefix) {
			return errors.New(formatFailure(fmt.Sprintf("stderr first line does not start with %q", wantPrefix), buildRes, nil))
		}
		return nil
	}
	return r.checkExecOK(buildRes, 0, "build", nil)
}

func sectionListed(allTests []string, required map[string]bool, prefix string) bool {
	found := false
	for _, p := range allTests {
		if strings.HasPrefix(p, prefix) {
			found = true
			if !required[p] {
				return false
			}
		}
	}
	return found
}

func anyVersionSectionListed(allTests []string, required map[string]bool, versions []string, section string) bool {
	for _, v := range versions {
		if sectionListed(allTests, required, v+"/"+section+"/") {
			return true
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
	info, err := os.Stat(cmdDir)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("compiler not present at %s", cmdDir)
	}
	if err != nil || !info.IsDir() {
		t.Fatalf("compiler invalid (%s): %v", cmdDir, err)
	}

	allTests, err := discoverTests(testVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	listed := anyVersionSectionListed(allTests, required, testVersions, "12")
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("no version's 12/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: limitProcessTimeout}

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
		stderr  string
		wantErr string
	}{
		{"ok_pass", okCase, "0", "", ""},
		{"ok_exit_1", okCase, "1", "error[E9001] limit_ok.chi:1:1: too big\n", "build exited with 1, want 0"},
		{"ok_exit_3", okCase, "3", "internal error: not implemented yet: code generation\n", "build exited with 3, want 0"},
		{"err_pass", errCase, "1", "error[E9001] limit_over.chi:42:9: limit exceeded\n", ""},
		{"err_wrong_exit", errCase, "0", "", "compile exited with 0, want 1"},
		{"err_wrong_pos", errCase, "1", "error[E9001] limit_over.chi:42:10: limit exceeded\n", "does not start with"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner{kind: implCompiler, bin: bin, env: fakeEnv(c.exit, c.stderr, "", "", "")}
			checkErrSubstr(t, r.runLimitCase(t.TempDir(), c.tc), c.wantErr)
		})
	}
}

// countSimpleTokens counts tokens (excluding NL and EOF) in sources produced by genTokens.
func countSimpleTokens(src []byte) int {
	n := 0
	for i := 0; i < len(src); {
		b := src[i]
		switch {
		case b == ' ' || b == '\n':
			i++
		case b == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9'):
			for i < len(src) && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= '0' && src[i] <= '9')) {
				i++
			}
			n++
		default:
			// Single-character punctuation/operators used by genTokens: ( ) { } : = |
			i++
			n++
		}
	}
	return n
}
