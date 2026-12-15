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

func TestBuildRejectsCaseInsensitiveOutputAlias(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.chi")
	sourceText := []byte("fn main() {}\n")
	if err := os.WriteFile(source, sourceText, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "SOURCE.CHI")); os.IsNotExist(err) {
		t.Skip("test directory is on a case-sensitive file system")
	} else if err != nil {
		t.Fatal(err)
	}

	exe, emitC := filepath.Join(dir, "out"), filepath.Join(dir, "OUT")
	var stderr bytes.Buffer
	if code := run([]string{"build", source, "-o", exe, "--emit-c", emitC}, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "must name distinct files") {
		t.Fatalf("exit %d and stderr %q, want an output-alias usage error", code, stderr.String())
	}
	for _, path := range []string{exe, emitC} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected output left at %s: %v", path, err)
		}
	}
	if actual, err := os.ReadFile(source); err != nil || !bytes.Equal(actual, sourceText) {
		t.Errorf("source changed: %v, %q", err, actual)
	}
}

func TestBuildOutputFailureIsUsageError(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.chi")
	sourceText := []byte("fn main() {}\n")
	if err := os.WriteFile(source, sourceText, 0600); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--emit-c", "-o"} {
		t.Run(flag, func(t *testing.T) {
			t.Run("at reservation", func(t *testing.T) {
				exe := filepath.Join(t.TempDir(), "out")
				args := []string{"build", source}
				if flag == "--emit-c" {
					args = append(args, "-o", exe)
				}
				target := filepath.Join(dir, "missing", "out")
				args = append(args, flag, target)
				var stderr bytes.Buffer
				if code := run(args, &stderr); code != 2 || !strings.HasPrefix(stderr.String(), "usage error: ") {
					t.Fatalf("exit %d and stderr %q, want an output usage error", code, stderr.String())
				}
				if _, err := os.Stat(exe); !os.IsNotExist(err) {
					t.Errorf("unexpected executable left at %s: %v", exe, err)
				}
			})
			t.Run("at write", func(t *testing.T) {
				exe := filepath.Join(t.TempDir(), "out")
				opts := options{command: "build", source: source, exe: exe, hasExe: true}
				target := exe
				if flag == "--emit-c" {
					opts.emitC, opts.hasC = filepath.Join(filepath.Dir(exe), "out.c"), true
					target = opts.emitC
				}
				outputs, err := reserveOutputs(opts)
				if err != nil {
					t.Fatal(err)
				}
				defer outputs.cleanup()
				// A directory at the destination forces the write to fail even
				// when tests are run with privileges that bypass permissions.
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
				var stderr bytes.Buffer
				if code := compileSource(opts, sourceText, outputs, &stderr); code != 2 ||
					!strings.HasPrefix(stderr.String(), "usage error: open "+target+":") {
					t.Fatalf("exit %d and stderr %q, want a write usage error at %s", code, stderr.String(), target)
				}
			})
		})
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
		if code := run(tc.args, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("%v: got exit %d and stderr %q, want a silent success", tc.args, code, stderr.String())
		}
		if info, err := os.Stat(tc.out); err != nil || info.Mode()&0100 == 0 {
			t.Errorf("executable %q missing: %v", tc.out, err)
		}
	}
}

func TestStackReportLimits(t *testing.T) {
	for _, tc := range []struct {
		name, records, wantError string
	}{
		{"clang-at-limit", "example.chi:1:chdu_main\t1008\tstatic\n", ""},
		{"gcc-clone-too-large", "example.chi:1:1:chdu_main\t0\tstatic\nexample.chi:1:1:chdu_main.constprop\t1009\tstatic\n", "exceeds its limit"},
		{"bounded-within-limit", "example.chi:1:1:chdu_main\t1007\tdynamic,bounded\n", ""},
		{"bounded-at-limit", "example.chi:1:1:chdu_main\t1008\tdynamic,bounded\n", ""},
		{"bounded-too-large", "example.chi:1:1:chdu_main\t1009\tdynamic,bounded\n", "exceeds its limit"},
		{"dynamic", "example.chi:1:1:chdu_main\t0\tdynamic\n", "is unbounded"},
		{"unknown-qualifier", "example.chi:1:1:chdu_main\t0\tunknown\n", "unknown C stack usage qualifier \"unknown\""},
		{"invalid-size", "example.chi:1:1:chdu_main\t-1\tstatic\n", "invalid C stack frame size"},
		{"missing", "example.chi:1:chd_start\t0\tstatic\n", "missing C stack usage report"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "program.su"), []byte(tc.records), 0600); err != nil {
				t.Fatal(err)
			}
			err := checkStackReports(dir, map[string]int64{"chdu_main": 256})
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("stack check failed: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("stack check error = %v, want error containing %q", err, tc.wantError)
			}
		})
	}
}
