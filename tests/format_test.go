package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	sectionDirRe    = regexp.MustCompile(`^[0-9]{2}$`)
	testFileNameRe  = regexp.MustCompile(`^[a-z0-9]+(_[a-z0-9]+)*\.chi$`)
	ruleLineRe      = regexp.MustCompile(`^// rule: ([1-9][0-9]*)\.[1-9][0-9]*(, [1-9][0-9]*\.[1-9][0-9]*)*$`)
	specRuleHeadRe  = regexp.MustCompile(`^\*\*([1-9][0-9]*\.[1-9][0-9]*)\*\*`)
	expectCompileRe = regexp.MustCompile(`^// expect: compile-error (E[0-9]{4})(?: ([^ ]+))? line ([1-9][0-9]*) column ([1-9][0-9]*)$`)
	expectStopRe    = regexp.MustCompile(`^// expect: stop (R[0-9]{4})(?: ([^ ]+))? line ([1-9][0-9]*) column ([1-9][0-9]*)$`)
	moreErrorsRe    = regexp.MustCompile(`^// more-errors: ([1-9][0-9]*)$`)
)

const maxReportedErrors = 20

type expectKind string

const (
	expectRun          expectKind = "run"
	expectCompileError expectKind = "compile-error"
	expectStop         expectKind = "stop"
)

type expectedError struct {
	file   string
	code   string
	line   int
	column int
}

type testHeader struct {
	mainSection int
	rules       []string
	kind        expectKind
	file        string
	code        string
	line        int
	column      int
	errors      []expectedError
	moreErrors  int
	stdout      string
}

type headerIssue struct {
	line int
	msg  string
}

func validateExpectFile(file string) string {
	if file == "" {
		return ""
	}
	if file == "main.chi" {
		return "main.chi must be omitted in expect header (15.2)"
	}
	if !isReachableModuleFile(file) {
		return fmt.Sprintf("invalid module file %q in expect header (15.2, 23.2)", file)
	}
	return ""
}

func isStrayHeaderDirective(line string) bool {
	return strings.HasPrefix(line, "// expect:") ||
		strings.HasPrefix(line, "// more-errors:") ||
		strings.HasPrefix(line, "// stdout:")
}

// stdoutLineIssue checks the text after "// " of one expected-output line
// against 15.2 and returns a message, or "" if the line is allowed. The line
// "end" needs no check here: "// end" closes the block, so it cannot reach
// this function.
func stdoutLineIssue(text string) string {
	for k := 0; k < len(text); k++ {
		if b := text[k]; (b < 0x20 && b != '\t') || b == 0x7f {
			return fmt.Sprintf("stdout line contains control character 0x%02x (15.2)", b)
		}
	}
	if text == "" {
		return `empty stdout line must be written as "//" alone (15.2)`
	}
	if strings.HasSuffix(text, " ") {
		return "stdout line must not end with a space (15.2)"
	}
	return ""
}

func parseTestHeader(raw []byte) (testHeader, []headerIssue) {
	var hdr testHeader
	var issues []headerIssue

	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return hdr, append(issues, headerIssue{1, "missing // rule: header line"})
	}

	ruleLine := strings.TrimSuffix(lines[0], "\r")
	if m := ruleLineRe.FindStringSubmatch(ruleLine); m == nil {
		issues = append(issues, headerIssue{1, fmt.Sprintf("invalid rule header %q", ruleLine)})
	} else {
		ruleOK := true
		for idx, item := range strings.Split(strings.TrimPrefix(ruleLine, "// rule: "), ", ") {
			secStr, subStr, _ := strings.Cut(item, ".")
			sec, err1 := strconv.Atoi(secStr)
			_, err2 := strconv.Atoi(subStr)
			if err1 != nil || err2 != nil {
				issues = append(issues, headerIssue{1, fmt.Sprintf("invalid rule number %q in %q", item, ruleLine)})
				ruleOK = false
				break
			}
			if idx == 0 {
				hdr.mainSection = sec
			}
			hdr.rules = append(hdr.rules, item)
		}
		if !ruleOK {
			hdr.mainSection = 0
			hdr.rules = nil
		}
	}

	if len(lines) < 2 {
		return hdr, append(issues, headerIssue{2, "missing // expect: header line"})
	}

	expectLine := strings.TrimSuffix(lines[1], "\r")
	switch {
	case expectLine == "// expect: run":
		hdr.kind = expectRun
	case expectCompileRe.MatchString(expectLine):
		m := expectCompileRe.FindStringSubmatch(expectLine)
		hdr.kind = expectCompileError
		hdr.code = m[1]
		hdr.file = m[2]
		if msg := validateExpectFile(m[2]); msg != "" {
			issues = append(issues, headerIssue{2, msg})
		}
		lineNum, err1 := strconv.Atoi(m[3])
		colNum, err2 := strconv.Atoi(m[4])
		if err1 != nil || err2 != nil {
			issues = append(issues, headerIssue{2, fmt.Sprintf("invalid line or column in expect header %q", expectLine)})
		} else {
			hdr.line = lineNum
			hdr.column = colNum
			hdr.errors = append(hdr.errors, expectedError{file: hdr.file, code: hdr.code, line: hdr.line, column: hdr.column})
		}
	case expectStopRe.MatchString(expectLine):
		m := expectStopRe.FindStringSubmatch(expectLine)
		hdr.kind = expectStop
		hdr.code = m[1]
		hdr.file = m[2]
		if msg := validateExpectFile(m[2]); msg != "" {
			issues = append(issues, headerIssue{2, msg})
		}
		lineNum, err1 := strconv.Atoi(m[3])
		colNum, err2 := strconv.Atoi(m[4])
		if err1 != nil || err2 != nil {
			issues = append(issues, headerIssue{2, fmt.Sprintf("invalid line or column in expect header %q", expectLine)})
		} else {
			hdr.line = lineNum
			hdr.column = colNum
		}
	default:
		issues = append(issues, headerIssue{2, fmt.Sprintf("invalid expect header %q", expectLine)})
	}

	i := 2
	if hdr.kind == expectCompileError {
		finishedFiles := map[string]bool{}
		for i < len(lines) {
			line := strings.TrimSuffix(lines[i], "\r")
			if !strings.HasPrefix(line, "// expect:") {
				break
			}
			m := expectCompileRe.FindStringSubmatch(line)
			if m == nil {
				if line == "// expect: run" || expectStopRe.MatchString(line) {
					issues = append(issues, headerIssue{i + 1, "compile-error cannot be mixed with run or stop"})
				} else {
					issues = append(issues, headerIssue{i + 1, fmt.Sprintf("invalid expect header %q", line)})
				}
				i++
				continue
			}
			errFile := m[2]
			if msg := validateExpectFile(errFile); msg != "" {
				issues = append(issues, headerIssue{i + 1, msg})
			}
			errLine, err1 := strconv.Atoi(m[3])
			errCol, err2 := strconv.Atoi(m[4])
			if err1 != nil || err2 != nil {
				issues = append(issues, headerIssue{i + 1, fmt.Sprintf("invalid line or column in expect header %q", line)})
				i++
				continue
			}
			if len(hdr.errors) > 0 {
				prev := hdr.errors[len(hdr.errors)-1]
				if errFile == prev.file {
					if errLine < prev.line || (errLine == prev.line && errCol <= prev.column) {
						issues = append(issues, headerIssue{i + 1, fmt.Sprintf("compile-error line %d column %d is out of order after line %d column %d", errLine, errCol, prev.line, prev.column)})
					}
				} else {
					finishedFiles[prev.file] = true
					if errFile == "" {
						issues = append(issues, headerIssue{i + 1, "compile-error in main module must come before errors in other modules (23.3)"})
					} else if finishedFiles[errFile] {
						issues = append(issues, headerIssue{i + 1, fmt.Sprintf("compile-error in %s is out of order after errors in another module (23.3)", errFile)})
					}
				}
			}
			hdr.errors = append(hdr.errors, expectedError{file: errFile, code: m[1], line: errLine, column: errCol})
			if len(hdr.errors) > maxReportedErrors {
				issues = append(issues, headerIssue{i + 1, fmt.Sprintf("at most %d compile-error lines allowed (17.3)", maxReportedErrors)})
			}
			i++
		}
		if i < len(lines) {
			line := strings.TrimSuffix(lines[i], "\r")
			if strings.HasPrefix(line, "// more-errors:") {
				m := moreErrorsRe.FindStringSubmatch(line)
				if m == nil {
					issues = append(issues, headerIssue{i + 1, fmt.Sprintf("invalid more-errors header %q (expected positive integer)", line)})
				} else {
					n, err := strconv.Atoi(m[1])
					if err != nil || n < 1 {
						issues = append(issues, headerIssue{i + 1, fmt.Sprintf("invalid more-errors count %q", m[1])})
					} else {
						hdr.moreErrors = n
					}
				}
				if len(hdr.errors) != maxReportedErrors {
					issues = append(issues, headerIssue{i + 1, fmt.Sprintf("more-errors requires exactly %d compile-error lines, got %d (17.3)", maxReportedErrors, len(hdr.errors))})
				}
				i++
			}
		}
		for i < len(lines) {
			trimmed := strings.TrimLeft(strings.TrimSuffix(lines[i], "\r"), " \t")
			if trimmed == "" {
				i++
				continue
			}
			if !strings.HasPrefix(trimmed, "//") {
				break
			}
			switch {
			case strings.HasPrefix(trimmed, "// stdout:"):
				issues = append(issues, headerIssue{i + 1, "compile-error test must not have a stdout block"})
			case strings.HasPrefix(trimmed, "// expect:"):
				issues = append(issues, headerIssue{i + 1, "expect line must not appear here"})
			case strings.HasPrefix(trimmed, "// more-errors:"):
				issues = append(issues, headerIssue{i + 1, "more-errors line must not appear here"})
			}
			i++
		}
		return hdr, issues
	}

	hasStdout := false
	if i < len(lines) {
		line := strings.TrimSuffix(lines[i], "\r")
		if strings.HasPrefix(line, "// stdout:") {
			if line != "// stdout:" {
				return hdr, append(issues, headerIssue{i + 1, `stdout header must be exactly "// stdout:"`})
			}
			var sb strings.Builder
			closed := false
			for j := i + 1; j < len(lines); j++ {
				sl := strings.TrimSuffix(lines[j], "\r")
				if sl == "// end" {
					hdr.stdout = sb.String()
					i = j + 1
					closed = true
					hasStdout = true
					break
				}
				if sl == "//" {
					sb.WriteByte('\n')
				} else if strings.HasPrefix(sl, "// ") {
					if msg := stdoutLineIssue(sl[3:]); msg != "" {
						issues = append(issues, headerIssue{j + 1, msg})
					}
					sb.WriteString(sl[3:])
					sb.WriteByte('\n')
				} else {
					return hdr, append(issues, headerIssue{j + 1, `stdout line must be "//" or start with "// "`})
				}
			}
			if !closed {
				return hdr, append(issues, headerIssue{i + 1, `unterminated stdout block (missing "// end")`})
			}
		}
	}

	for i < len(lines) {
		trimmed := strings.TrimLeft(strings.TrimSuffix(lines[i], "\r"), " \t")
		if trimmed == "" {
			i++
			continue
		}
		if !strings.HasPrefix(trimmed, "//") {
			break
		}
		if isStrayHeaderDirective(trimmed) {
			switch {
			case strings.HasPrefix(trimmed, "// more-errors:"):
				issues = append(issues, headerIssue{i + 1, "more-errors is only allowed with compile-error"})
			case strings.HasPrefix(trimmed, "// expect:"):
				issues = append(issues, headerIssue{i + 1, "run or stop test must not have additional expect lines"})
			case strings.HasPrefix(trimmed, "// stdout:"):
				if hasStdout {
					issues = append(issues, headerIssue{i + 1, "duplicate stdout block"})
				} else {
					issues = append(issues, headerIssue{i + 1, "stdout block must not be separated from header"})
				}
			}
		}
		i++
	}
	return hdr, issues
}

func loadSpecRules(version string) (map[string]bool, error) {
	specDir := filepath.Join("..", "spec", version)
	entries, err := os.ReadDir(specDir)
	if err != nil {
		return nil, err
	}
	rules := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(specDir, entry.Name()))
		if err != nil {
			return nil, err
		}
		inFence := false
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSuffix(line, "\r")
			if strings.HasPrefix(line, "```") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			if m := specRuleHeadRe.FindStringSubmatch(line); m != nil {
				rules[m[1]] = true
			}
		}
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("no rule headings found in %s", specDir)
	}
	return rules, nil
}

func TestConformanceFormat(t *testing.T) {
	if err := validateUnreachedModuleExceptions(unreachedModuleExceptions, suiteVersions); err != nil {
		t.Error(err)
	}
	for _, root := range suiteVersions {
		specRules, err := loadSpecRules(root)
		if err != nil {
			t.Fatalf("loading spec rules for %s: %v", root, err)
		}
		for _, msg := range checkSuiteFormat(root, specRules) {
			t.Error(msg)
		}
	}
}

func displayPath(path string) string {
	return "tests/" + filepath.ToSlash(path)
}

func checkSuiteFormat(root string, specRules map[string]bool) []string {
	var errs []string
	ver := filepath.Base(filepath.Clean(root))
	allowMulti := versionSupportsMultiModule(ver)
	sections, err := os.ReadDir(root)
	if err != nil {
		return []string{fmt.Sprintf("reading %s: %v", displayPath(root), err)}
	}
	count := 0
	for _, sec := range sections {
		secPath := filepath.Join(root, sec.Name())
		if !sec.IsDir() {
			if filepath.Ext(sec.Name()) == ".chi" {
				errs = append(errs, fmt.Sprintf("%s:1: path must match tests/%s/<two-digit section>/<lower_case_words>.chi", displayPath(secPath), ver))
			}
			continue
		}
		secName := sec.Name()
		if !sectionDirRe.MatchString(secName) {
			errs = append(errs, fmt.Sprintf("%s:1: section directory %q must be two digits", displayPath(secPath), secName))
		}
		entries, err := os.ReadDir(secPath)
		if err != nil {
			errs = append(errs, fmt.Sprintf("reading %s: %v", displayPath(secPath), err))
			continue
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
					count++
					errs = append(errs, checkSingleTestFile(ver, secName, entryPath, specRules)...)
				}
				continue
			}
			if !allowMulti {
				errs = append(errs, fmt.Sprintf("%s:1: multi-module test directories are not allowed in %s", displayPath(entryPath), ver))
				continue
			}
			if err := validateMultiModuleDir(entryPath); err != nil {
				errs = append(errs, err.Error())
				continue
			}
			count++
			errs = append(errs, checkMultiModuleTestDir(ver, secName, entryPath, specRules)...)
		}
	}
	if count == 0 && len(errs) == 0 {
		errs = append(errs, fmt.Sprintf("no .chi test files found under %s", displayPath(root)))
	}
	return errs
}

func checkHeaderAgainstSpec(disp, ver, sectionDir string, hdr testHeader, specRules map[string]bool) []string {
	var errs []string
	for _, rule := range hdr.rules {
		if !specRules[rule] {
			errs = append(errs, fmt.Sprintf("%s:1: rule %s has no heading in spec/%s/", disp, rule, ver))
		}
	}
	if hdr.mainSection > 0 && sectionDirRe.MatchString(sectionDir) {
		wantDir := fmt.Sprintf("%02d", hdr.mainSection)
		if sectionDir != wantDir {
			errs = append(errs, fmt.Sprintf("%s:1: section directory %q does not match main rule section %q", disp, sectionDir, wantDir))
		}
	}
	return errs
}

func checkSingleTestFile(ver, sectionDir, path string, specRules map[string]bool) []string {
	var errs []string
	disp := displayPath(path)
	if !testFileNameRe.MatchString(filepath.Base(path)) {
		errs = append(errs, fmt.Sprintf("%s:1: file name %q must be lower case words joined by '_'", disp, filepath.Base(path)))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return append(errs, fmt.Sprintf("%s:1: read error: %v", disp, err))
	}
	hdr, issues := parseTestHeader(raw)
	for _, iss := range issues {
		errs = append(errs, fmt.Sprintf("%s:%d: %s", disp, iss.line, iss.msg))
	}
	if hdr.file != "" {
		errs = append(errs, fmt.Sprintf("%s:2: single-file test must not name another module %q in expect header (15.2)", disp, hdr.file))
	} else {
		for idx, er := range hdr.errors {
			if er.file != "" {
				errs = append(errs, fmt.Sprintf("%s:%d: single-file test must not name another module %q in expect header (15.2)", disp, idx+2, er.file))
			}
		}
	}
	errs = append(errs, checkHeaderAgainstSpec(disp, ver, sectionDir, hdr, specRules)...)
	return errs
}

func checkMultiModuleTestDir(ver, sectionDir, dir string, specRules map[string]bool) []string {
	var errs []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{fmt.Sprintf("reading %s: %v", displayPath(dir), err)}
	}
	existing := make(map[string]bool, len(entries))
	for _, e := range entries {
		existing[e.Name()] = true
	}

	mainPath := filepath.Join(dir, "main.chi")
	mainDisp := displayPath(mainPath)
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		return []string{fmt.Sprintf("%s:1: read error: %v", mainDisp, err)}
	}
	hdr, issues := parseTestHeader(raw)
	for _, iss := range issues {
		errs = append(errs, fmt.Sprintf("%s:%d: %s", mainDisp, iss.line, iss.msg))
	}
	errs = append(errs, checkHeaderAgainstSpec(mainDisp, ver, sectionDir, hdr, specRules)...)

	if hdr.kind == expectStop && hdr.file != "" && !existing[hdr.file] {
		errs = append(errs, fmt.Sprintf("%s:2: expected module file %q does not exist in %s (15.2, 23.2)", mainDisp, hdr.file, displayPath(dir)))
	}
	for idx, er := range hdr.errors {
		if er.file != "" && !existing[er.file] {
			errs = append(errs, fmt.Sprintf("%s:%d: expected module file %q does not exist in %s (15.2, 23.2)", mainDisp, idx+2, er.file, displayPath(dir)))
		}
	}

	for _, e := range entries {
		name := e.Name()
		if name == "main.chi" || filepath.Ext(name) != ".chi" {
			continue
		}
		modPath := filepath.Join(dir, name)
		modDisp := displayPath(modPath)
		modRaw, err := os.ReadFile(modPath)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s:1: read error: %v", modDisp, err))
			continue
		}
		for _, iss := range checkModuleHasNoHeader(modRaw) {
			errs = append(errs, fmt.Sprintf("%s:%d: %s", modDisp, iss.line, iss.msg))
		}
	}
	return errs
}

func TestSpecRulesLookup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ver   string
		wants []string
		bad   string
	}{
		{"v0.0.5", []string{"2.1", "15.1", "21.6", "22.1"}, "22.999"},
		{"v0.0.6", []string{"2.1", "15.1", "23.14", "27.1"}, "27.999"},
	} {
		rules, err := loadSpecRules(tc.ver)
		if err != nil {
			t.Fatalf("loadSpecRules(%s): %v", tc.ver, err)
		}
		for _, want := range tc.wants {
			if !rules[want] {
				t.Errorf("expected rule %s in spec/%s/", want, tc.ver)
			}
		}
		if rules[tc.bad] {
			t.Errorf("unexpected rule %s in spec/%s/", tc.bad, tc.ver)
		}
	}
}

// TestParseTestHeaderStdoutLines checks that the header parser itself refuses
// the expected-output lines that 15.2 rules out, each on its own line, and
// accepts their valid neighbours.
func TestParseTestHeaderStdoutLines(t *testing.T) {
	t.Parallel()

	const head = "// rule: 15.2\n// expect: run\n// stdout:\n"
	const tail = "// end\nfn main() {}\n"

	// Output lines start on line 4. wantLines are the 1-based lines that
	// must carry an issue; none means the header is valid.
	cases := []struct {
		name      string
		body      string
		wantLines []int
	}{
		{"valid_plain", "// one\n// two\n", nil},
		{"valid_empty_line_alone", "// one\n//\n// two\n", nil},
		{"valid_tab_inside", "// a\tb\n", nil},
		{"valid_tab_at_end", "// a\t\n", nil},
		{"valid_tab_at_start", "// \ta\n", nil},
		{"valid_space_inside_and_leading", "//  a b\n", nil},
		{"valid_cr_before_line_feed", "// one\r\n//\r\n", nil},
		{"reject_empty_with_space", "// one\n// \n// two\n", []int{5}},
		{"reject_trailing_space", "// one\n// two \n", []int{5}},
		{"reject_trailing_spaces_after_tab", "// a\t \n", []int{4}},
		{"reject_control_nul", "// a\x00b\n", []int{4}},
		{"reject_control_bell", "// one\n// a\x07\n", []int{5}},
		{"reject_control_escape", "// \x1b[0m\n", []int{4}},
		{"reject_control_cr_inside", "// a\rb\n", []int{4}},
		{"reject_control_cr_twice_at_end", "// a\r\r\n", []int{4}},
		{"reject_control_vertical_tab", "// a\vb\n", []int{4}},
		{"reject_control_delete", "// a\x7fb\n", []int{4}},
		{"reject_each_bad_line", "// ok\n// \n// ok\n// x \n// \x01\n//\n", []int{5, 7, 8}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, issues := parseTestHeader([]byte(head + tc.body + tail))
			var got []int
			for _, iss := range issues {
				got = append(got, iss.line)
			}
			if len(got) != len(tc.wantLines) {
				t.Fatalf("issue lines = %v (%v), want %v", got, issues, tc.wantLines)
			}
			for k := range got {
				if got[k] != tc.wantLines[k] {
					t.Fatalf("issue lines = %v (%v), want %v", got, issues, tc.wantLines)
				}
			}
		})
	}
}

func TestParseTestHeaderIntOverflow(t *testing.T) {
	t.Parallel()
	const big = "999999999999999999999999999999"
	var twentyErrors strings.Builder
	for line := 1; line <= maxReportedErrors; line++ {
		fmt.Fprintf(&twentyErrors, "// expect: compile-error E3001 line %d column 1\n", line)
	}
	cases := []struct {
		name     string
		src      string
		wantLine int
		wantMsg  string
	}{
		{"rule_section", "// rule: " + big + ".1\n// expect: run\nfn main() {}\n", 1, `invalid rule number "` + big + `.1" in "// rule: ` + big + `.1"`},
		{"rule_sub", "// rule: 1." + big + "\n// expect: run\nfn main() {}\n", 1, `invalid rule number "1.` + big + `" in "// rule: 1.` + big + `"`},
		{"rule_second", "// rule: 1.1, " + big + ".1\n// expect: run\nfn main() {}\n", 1, `invalid rule number "` + big + `.1" in "// rule: 1.1, ` + big + `.1"`},
		{"compile_line", "// rule: 1.1\n// expect: compile-error E3001 line " + big + " column 1\nfn main() {}\n", 2, `invalid line or column in expect header "// expect: compile-error E3001 line ` + big + ` column 1"`},
		{"compile_col", "// rule: 1.1\n// expect: compile-error E3001 line 1 column " + big + "\nfn main() {}\n", 2, `invalid line or column in expect header "// expect: compile-error E3001 line 1 column ` + big + `"`},
		{"compile_second_line", "// rule: 1.1\n// expect: compile-error E3001 line 1 column 1\n// expect: compile-error E3001 line " + big + " column 1\nfn main() {}\n", 3, `invalid line or column in expect header "// expect: compile-error E3001 line ` + big + ` column 1"`},
		{"compile_second_col", "// rule: 1.1\n// expect: compile-error E3001 line 1 column 1\n// expect: compile-error E3001 line 2 column " + big + "\nfn main() {}\n", 3, `invalid line or column in expect header "// expect: compile-error E3001 line 2 column ` + big + `"`},
		{"stop_line", "// rule: 1.1\n// expect: stop R0201 line " + big + " column 1\nfn main() {}\n", 2, `invalid line or column in expect header "// expect: stop R0201 line ` + big + ` column 1"`},
		{"stop_col", "// rule: 1.1\n// expect: stop R0201 line 1 column " + big + "\nfn main() {}\n", 2, `invalid line or column in expect header "// expect: stop R0201 line 1 column ` + big + `"`},
		{"more_errors", "// rule: 1.1\n" + twentyErrors.String() + "// more-errors: " + big + "\nfn main() {}\n", maxReportedErrors + 2, `invalid more-errors count "` + big + `"`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, issues := parseTestHeader([]byte(tc.src))
			found := false
			for _, iss := range issues {
				if iss.line == tc.wantLine && iss.msg == tc.wantMsg {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected issue on line %d with msg %q, got %v", tc.wantLine, tc.wantMsg, issues)
			}
		})
	}
}
