package tests

import (
	"fmt"
	"io/fs"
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
	expectCompileRe = regexp.MustCompile(`^// expect: compile-error (E[0-9]{4}) line ([1-9][0-9]*) column ([1-9][0-9]*)$`)
	expectStopRe    = regexp.MustCompile(`^// expect: stop (R[0-9]{4}) line ([1-9][0-9]*) column ([1-9][0-9]*)$`)
)

type expectKind string

const (
	expectRun          expectKind = "run"
	expectCompileError expectKind = "compile-error"
	expectStop         expectKind = "stop"
)

type testHeader struct {
	mainSection int
	kind        expectKind
	code        string
	line        int
	column      int
	stdout      string
}

type headerIssue struct {
	line int
	msg  string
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
		hdr.mainSection, _ = strconv.Atoi(m[1])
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
		hdr.line, _ = strconv.Atoi(m[2])
		hdr.column, _ = strconv.Atoi(m[3])
	case expectStopRe.MatchString(expectLine):
		m := expectStopRe.FindStringSubmatch(expectLine)
		hdr.kind = expectStop
		hdr.code = m[1]
		hdr.line, _ = strconv.Atoi(m[2])
		hdr.column, _ = strconv.Atoi(m[3])
	default:
		issues = append(issues, headerIssue{2, fmt.Sprintf("invalid expect header %q", expectLine)})
	}

	if len(lines) < 3 {
		return hdr, issues
	}
	third := strings.TrimSuffix(lines[2], "\r")
	if !strings.HasPrefix(third, "// stdout:") {
		return hdr, issues
	}
	if third != "// stdout:" {
		return hdr, append(issues, headerIssue{3, `stdout header must be exactly "// stdout:"`})
	}
	if hdr.kind == expectCompileError {
		return hdr, append(issues, headerIssue{3, "compile-error test must not have a stdout block"})
	}

	var sb strings.Builder
	for i := 3; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if line == "// end" {
			hdr.stdout = sb.String()
			return hdr, issues
		}
		if line == "//" {
			sb.WriteByte('\n')
		} else if strings.HasPrefix(line, "// ") {
			sb.WriteString(line[3:])
			sb.WriteByte('\n')
		} else {
			return hdr, append(issues, headerIssue{i + 1, `stdout line must be "//" or start with "// "`})
		}
	}
	return hdr, append(issues, headerIssue{3, `unterminated stdout block (missing "// end")`})
}

func TestConformanceFormat(t *testing.T) {
	for _, root := range testVersions {
		count := 0

		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				t.Errorf("%s: walk error: %v", displayPath(path), walkErr)
				return nil
			}
			if d.IsDir() || filepath.Ext(d.Name()) != ".chi" {
				return nil
			}
			count++
			checkTestFile(t, root, path)
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", displayPath(root), err)
		}
		if count == 0 {
			t.Fatalf("no .chi test files found under %s", displayPath(root))
		}
	}
}

func displayPath(path string) string {
	return "tests/" + filepath.ToSlash(path)
}

func checkTestFile(t *testing.T, root, path string) {
	t.Helper()

	disp := displayPath(path)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		t.Errorf("%s:1: cannot compute relative path: %v", disp, err)
		return
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	sectionDir := ""
	if len(parts) != 2 {
		t.Errorf("%s:1: path must match tests/%s/<two-digit section>/<lower_case_words>.chi", disp, root)
	} else {
		sectionDir = parts[0]
		if !sectionDirRe.MatchString(sectionDir) {
			t.Errorf("%s:1: section directory %q must be two digits", disp, sectionDir)
		}
		if !testFileNameRe.MatchString(parts[1]) {
			t.Errorf("%s:1: file name %q must be lower case words joined by '_'", disp, parts[1])
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s:1: read error: %v", disp, err)
		return
	}
	hdr, issues := parseTestHeader(raw)
	for _, iss := range issues {
		t.Errorf("%s:%d: %s", disp, iss.line, iss.msg)
	}
	if hdr.mainSection > 0 && sectionDirRe.MatchString(sectionDir) {
		wantDir := fmt.Sprintf("%02d", hdr.mainSection)
		if sectionDir != wantDir {
			t.Errorf("%s:1: section directory %q does not match main rule section %q", disp, sectionDir, wantDir)
		}
	}
}
