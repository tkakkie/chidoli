package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildRejectsFileAliases(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.chi")
	sourceText := []byte("fn main() {}\n")
	if err := os.WriteFile(source, sourceText, 0600); err != nil {
		t.Fatal(err)
	}
	hardLink := filepath.Join(dir, "hard-link")
	if err := os.Link(source, hardLink); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(dir, "other", "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	jump := filepath.Join(dir, "jump")
	if err := os.Symlink(nested, jump); err != nil {
		t.Fatal(err)
	}
	cLink := filepath.Join(dir, "dangling")
	target := filepath.Join(dir, "other", "out")
	if err := os.Symlink(target, cLink); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink("loop", loop); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{
		{"-o", source},
		{"-o", hardLink},
		{"-o", jump + "/../out", "--emit-c", cLink},
		{"-o", loop},
		{"-o", filepath.Join(dir, "new"), "--emit-c", hardLink},
	} {
		var stderr bytes.Buffer
		code := run(append([]string{"build", source}, paths...), &stderr)
		if code != 2 {
			t.Errorf("%v: got exit %d and %q, want usage error", paths, code, stderr.String())
		}
	}
	actual, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(actual, sourceText) {
		t.Fatalf("source changed: %v, %q", err, actual)
	}
	for _, path := range []string{target, filepath.Join(dir, "new")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected output left at %s: %v", path, err)
		}
	}
}

func TestBuildCCompilerFailureCleansUnwrittenOutput(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.chi")
	if err := os.WriteFile(source, []byte("fn main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	output, emitC := filepath.Join(dir, "exe target"), filepath.Join(dir, "emitted.c")
	link := filepath.Join(dir, "exe link")
	if err := os.Symlink(output, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", filepath.Join(dir, "nonexistent clang -O9"))
	var stderr bytes.Buffer
	args := []string{"build", "--emit-c", emitC, source, "-o", link}
	if code := run(args, &stderr); code != 2 || !strings.Contains(stderr.String(), "C compiler") {
		t.Fatalf("got exit %d and %s", code, stderr.String())
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Errorf("unwritten output left: %v", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("output symlink lost: %v", err)
	}
	if data, err := os.ReadFile(emitC); err != nil || !bytes.Contains(data, []byte("chdu_main")) {
		t.Errorf("C output missing: %v", err)
	}
}

func TestBuildDefaultOutputAndFlagValue(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("-source.chi", []byte("fn main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		out  string
	}{
		{[]string{"build", "--virtual-clock", "./-source.chi"}, "-source"},
		{[]string{"build", "-o", "--sanitize", "./-source.chi"}, "--sanitize"},
	} {
		var stderr bytes.Buffer
		if code := run(tc.args, &stderr); code != 0 {
			t.Fatalf("%v exited %d: %s", tc.args, code, stderr.String())
		}
		if info, err := os.Stat(tc.out); err != nil || info.Mode()&0100 == 0 {
			t.Errorf("executable %q missing: %v", tc.out, err)
		}
	}
}

func TestStackReportLimits(t *testing.T) {
	for _, tc := range []struct {
		name, records string
		wantError     bool
	}{
		{"clang-at-limit", "example.chi:1:chdu_main\t1008\tstatic\n", false},
		{"gcc-clone-too-large", "example.chi:1:1:chdu_main\t0\tstatic\nexample.chi:1:1:chdu_main.constprop\t1009\tstatic\n", true},
		{"dynamic", "example.chi:1:1:chdu_main\t0\tdynamic,bounded\n", true},
		{"missing", "example.chi:1:chd_start\t0\tstatic\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "program.su"), []byte(tc.records), 0600); err != nil {
				t.Fatal(err)
			}
			err := checkStackReports(dir, map[string]int64{"chdu_main": 256})
			if (err != nil) != tc.wantError {
				t.Errorf("stack check error = %v, want error %t", err, tc.wantError)
			}
		})
	}
}
