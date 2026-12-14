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
	expectCompileRe = regexp.MustCompile(`^// expect: compile-error E[0-9]{4} line [1-9][0-9]* column [1-9][0-9]*$`)
	expectStopRe    = regexp.MustCompile(`^// expect: stop R[0-9]{4} line [1-9][0-9]* column [1-9][0-9]*$`)
)

func TestConformanceFormat(t *testing.T) {
	const root = "v0.0.1"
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
		t.Errorf("%s:1: path must match tests/v0.0.1/<two-digit section>/<lower_case_words>.chi", disp)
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
	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Errorf("%s:1: missing // rule: header line", disp)
		return
	}

	ruleLine := strings.TrimSuffix(lines[0], "\r")
	ruleMatch := ruleLineRe.FindStringSubmatch(ruleLine)
	if ruleMatch == nil {
		t.Errorf("%s:1: invalid rule header %q", disp, ruleLine)
	} else if sectionDirRe.MatchString(sectionDir) {
		mainSec, _ := strconv.Atoi(ruleMatch[1])
		wantDir := fmt.Sprintf("%02d", mainSec)
		if sectionDir != wantDir {
			t.Errorf("%s:1: section directory %q does not match main rule section %q", disp, sectionDir, wantDir)
		}
	}

	if len(lines) < 2 {
		t.Errorf("%s:2: missing // expect: header line", disp)
		return
	}
	expectLine := strings.TrimSuffix(lines[1], "\r")
	isCompileError := false
	switch {
	case expectLine == "// expect: run":
	case expectCompileRe.MatchString(expectLine):
		isCompileError = true
	case expectStopRe.MatchString(expectLine):
	default:
		t.Errorf("%s:2: invalid expect header %q", disp, expectLine)
	}

	if len(lines) < 3 {
		return
	}
	third := strings.TrimSuffix(lines[2], "\r")
	if !strings.HasPrefix(third, "// stdout:") {
		return
	}
	if third != "// stdout:" {
		t.Errorf("%s:3: stdout header must be exactly \"// stdout:\"", disp)
		return
	}
	if isCompileError {
		t.Errorf("%s:3: compile-error test must not have a stdout block", disp)
		return
	}

	for i := 3; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if line == "// end" {
			return
		}
		if line != "//" && !strings.HasPrefix(line, "// ") {
			t.Errorf("%s:%d: stdout line must be \"//\" or start with \"// \"", disp, i+1)
			return
		}
	}
	t.Errorf("%s:3: unterminated stdout block (missing \"// end\")", disp)
}
