package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/tkakkie/chidoli/compiler/cgen"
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
				if code := compileSource(opts, sourceText, outputs, &stderr, nil); code != 2 ||
					!strings.HasPrefix(stderr.String(), "usage error: ") || !strings.Contains(stderr.String(), target) {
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

// Rule 11.8. The reports of one function add up, with 16 bytes added to each.
// The sum is at most four times the cost of a Chidoli function, and at most
// 4 KiB for a function for columns.
func TestStackReportLimits(t *testing.T) {
	const main = "x:1:chdu_main\t0\tstatic\n"
	for _, tc := range []struct {
		name, records, wantError string
	}{
		{"clang-at-limit", "example.chi:1:chdu_main\t1008\tstatic\n", ""},
		{"one-byte-over", "example.chi:1:chdu_main\t1009\tstatic\n", "exceed their limit"},
		{"copies-at-limit", "x:1:1:chdu_main\t492\tstatic\nx:2:1:chdu_main.constprop.0\t500\tdynamic,bounded\n", ""},
		{"copies-one-byte-over", "x:1:1:chdu_main\t492\tstatic\nx:2:1:chdu_main.constprop.0\t501\tdynamic,bounded\n", "exceed their limit"},
		{"copies-overflow", "x:1:1:chdu_main\t492\tstatic\nx:2:1:chdu_main.cold\t9223372036854775807\tstatic\n", "exceed their limit"},
		{"copy-only", "x:1:1:chdu_main.constprop.0\t16\tstatic\n", "missing C stack usage report"},
		{"bounded-within-limit", "example.chi:1:1:chdu_main\t1007\tdynamic,bounded\n", ""},
		{"bounded-at-limit", "example.chi:1:1:chdu_main\t1008\tdynamic,bounded\n", ""},
		{"bounded-too-large", "example.chi:1:1:chdu_main\t1009\tdynamic,bounded\n", "exceed their limit"},
		{"dynamic", "example.chi:1:1:chdu_main\t0\tdynamic\n", "is unbounded"},
		{"unknown-qualifier", "example.chi:1:1:chdu_main\t0\tunknown\n", "unknown C stack usage qualifier \"unknown\""},
		{"invalid-size", "example.chi:1:1:chdu_main\t-1\tstatic\n", "invalid C stack frame size"},
		{"missing", "example.chi:1:chd_start\t0\tstatic\n", "missing C stack usage report"},
		{"runtime-copy", "x:1:chdu_main\t0\tstatic\nx:2:chd_start.cold.1\t16\tstatic\n", ""},
		{"unknown-symbol", "x:1:chdu_main\t0\tstatic\nx:2:chd_unknown\t0\tstatic\n", "unknown C stack usage symbol chd_unknown"},
		{"unknown-copy", "x:1:chdu_main\t0\tstatic\nx:2:chd_unknown.cold.1\t0\tstatic\n", "unknown C stack usage symbol chd_unknown.cold.1"},
		{"column-at-limit", main + "x:2:chd_column\t4080\tstatic\n", ""},
		{"column-one-byte-over", main + "x:2:chd_column\t4081\tstatic\n", "frames for chd_column exceed their limit"},
		{"column-pieces-at-limit", main + "x:2:chd_column\t2000\tstatic\nx:2:chd_column.cold.1\t2064\tstatic\n", ""},
		{"column-pieces-one-byte-over", main + "x:2:chd_column\t2000\tstatic\nx:2:chd_column.cold.1\t2065\tstatic\n", "frames for chd_column exceed their limit"},
		{"column-copy-only", main + "x:2:chd_column.constprop.0\t16\tstatic\n", ""},
		{"empty-suffix", "x:1:1:chdu_main.\t16\tstatic\n", "unknown C stack usage symbol chdu_main."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "program.su"), []byte(tc.records), 0600); err != nil {
				t.Fatal(err)
			}
			frames := cgen.StackFrames{
				Costs: map[string]int64{"chdu_main": 256}, Runtime: map[string]bool{"chd_start": true},
			}
			if strings.HasPrefix(tc.name, "column") {
				frames.Columns = map[string]bool{"chd_column": true}
			}
			failures, err := checkStackReports(frames, filepath.Join(dir, "program.c"), filepath.Join(dir, "program.su"))
			if err == nil && len(failures) != 0 {
				err = failures[0].err
			}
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

func TestBuildAddsExecuteBitsToExistingOutput(t *testing.T) {
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "source.chi"), "fn main() {}\n", 0600)
	binary := testFile(t, filepath.Join(dir, "binary"), "new executable", 0600)
	output := testFile(t, filepath.Join(dir, "out"), "old", 0600)
	if err := os.Chmod(binary, 0771); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(output, 0644); err != nil {
		t.Fatal(err)
	}
	outputs, err := reserveOutputs(options{source: source, exe: output})
	if err != nil {
		t.Fatal(err)
	}
	defer outputs.cleanup()
	if err := outputs.exe.write(binary, true); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0755 {
		t.Errorf("output mode = %04o, want 0755", got)
	}
}

func TestBuildRejectsNonRegularOutputs(t *testing.T) {
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "source.chi"), "fn main() {}\n", 0600)
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	// Reservation must reject these paths before invoking the C compiler.
	t.Setenv("CC", filepath.Join(dir, "missing-cc"))
	for _, path := range []string{os.DevNull, fifo} {
		for _, flag := range []string{"-o", "--emit-c"} {
			t.Run(filepath.Base(path)+"/"+flag, func(t *testing.T) {
				args := []string{"build", source, flag, path}
				if flag == "--emit-c" {
					args = append(args, "-o", filepath.Join(dir, "out"))
				}
				var stderr bytes.Buffer
				want := fmt.Sprintf("usage error: output must be a regular file: %q\n", path)
				if code := run(args, &stderr); code != 2 || stderr.String() != want {
					t.Errorf("exit %d and stderr %q, want exit 2 and stderr %q", code, &stderr, want)
				}
			})
		}
	}
}

func TestBuildReplacesRunningExecutable(t *testing.T) {
	dir := t.TempDir()
	live := testFile(t, filepath.Join(dir, "live.chi"), "fn main() {\n    print(\"ready\")\n    for {\n    }\n}\n", 0600)
	next := testFile(t, filepath.Join(dir, "next.chi"), "fn main() {\n    print(\"new\")\n}\n", 0600)
	output := filepath.Join(dir, "lv")
	link := filepath.Join(dir, "link")
	if err := os.Symlink("lv", link); err != nil {
		t.Fatal(err)
	}
	build := func(source string) {
		t.Helper()
		var stderr bytes.Buffer
		if code := run([]string{"build", source, "-o", link}, &stderr); code != 0 {
			t.Fatalf("build exited %d: %s", code, &stderr)
		}
	}
	build(live)
	original, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(output, 0750); err != nil {
		t.Fatal(err)
	}
	old, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	cmd := testCommand(t, output)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	if line, err := bufio.NewReader(pipe).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("waiting for old program: %q, %v", line, err)
	}
	build(next)
	if out, err := testCommand(t, link).CombinedOutput(); err != nil || string(out) != "new\n" {
		t.Errorf("replacement executable returned %q, %v", out, err)
	}
	current, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	wantMode := old.Mode().Perm() | original.Mode().Perm()&0111
	if os.SameFile(old, current) || current.Mode().Perm() != wantMode {
		t.Errorf("output identity or mode: same inode=%v, mode=%04o, want mode %04o", os.SameFile(old, current), current.Mode().Perm(), wantMode)
	}
	if target, err := os.Readlink(link); err != nil || target != "lv" {
		t.Errorf("output symlink changed: %q, %v", target, err)
	}

	t.Setenv("CC", filepath.Join(dir, "missing-cc"))
	var stderr bytes.Buffer
	if code := run([]string{"build", live, "-o", link}, &stderr); code != 2 {
		t.Errorf("failed compilation exited %d: %s", code, &stderr)
	}
	afterFailure, err := os.Stat(output)
	if err != nil || !os.SameFile(current, afterFailure) {
		t.Errorf("failed build replaced the executable: %v", err)
	}
	if out, err := testCommand(t, link).CombinedOutput(); err != nil || string(out) != "new\n" {
		t.Errorf("executable after failed build returned %q, %v", out, err)
	}
}

func TestBuildWithDashPrefixedTMPDIR(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("-tmp", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", "-tmp")
	source := testFile(t, "main.chi", "fn main() {}\n", 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", source}, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, &stderr)
	}
	if entries, err := os.ReadDir("-tmp"); err != nil || len(entries) != 0 {
		t.Errorf("temporary directory not cleared: %v, %v", entries, err)
	}
}

func TestBuildWritesInPlaceInReadOnlyDirectory(t *testing.T) {
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "source.chi"), "fn main() {}\n", 0600)
	binary := testFile(t, filepath.Join(dir, "binary"), "new executable", 0700)
	output := filepath.Join(dir, "out")
	opts := options{source: source, exe: output}
	creator, err := reserveOutputs(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer creator.cleanup()
	if err := os.Chmod(output, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(binary, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if temp, err := os.CreateTemp(dir, "probe"); err == nil {
		temp.Close()
		os.Remove(temp.Name())
		t.Skip("can create files in the read-only directory")
	} else if !os.IsPermission(err) {
		t.Fatal(err)
	}
	outputs, err := reserveOutputs(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer outputs.cleanup()
	if err := outputs.exe.write(binary, true); err != nil {
		t.Fatal(err)
	}
	// Restore directory writes so a failed creator could unlink the result
	// if cleanup checked its inode without checking that it is still empty.
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	creator.cleanup()
	if data, err := os.ReadFile(output); err != nil || string(data) != "new executable" {
		t.Errorf("output = %q, %v", data, err)
	}
	info, err := os.Stat(output)
	if err != nil || !os.SameFile(outputs.exe.info, info) {
		t.Errorf("output was replaced: %v", err)
	}
	if err == nil && info.Mode().Perm() != 0700 {
		t.Errorf("output mode = %04o, want 0700", info.Mode().Perm())
	}
}

// 11.8, 12.2, 14.9. Verify the second translation matches --emit-c before
// using its frame metadata to rebuild the emitted file with the standard flags.
func rebuildEmittedC(t *testing.T, opts options, source, exe string) {
	t.Helper()
	program, diagnostic, err := loadProgram(opts.source, []byte(source), nil)
	if diagnostic != nil || err != nil {
		t.Fatalf("load %s for frame metadata: %v, %v", opts.source, diagnostic, err)
	}
	var translated bytes.Buffer
	frames, diagnostic, err := translateSource(opts, program, nil, func() (io.Writer, error) {
		return &translated, nil
	})
	if diagnostic != nil || err != nil {
		t.Fatalf("translate %s for frame metadata: %v, %v", opts.source, diagnostic, err)
	}
	emitted, err := os.ReadFile(opts.emitC)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(emitted, translated.Bytes()) {
		t.Fatalf("emitted C %s differs from the second translation", opts.emitC)
	}
	cc, signals := compilerName(), interrupts(nil)
	var stderr bytes.Buffer
	family, code, err := signals.cCompilerFamily(cc, filepath.Dir(opts.emitC), &stderr)
	if code != 0 || err != nil {
		t.Fatalf("identify C compiler: exit %d, %v\n%s", code, err, &stderr)
	}
	flags := cCompilerFlags(false, family, runtime.GOARCH)
	code, err, stackErr := signals.compileCheckedC(cc, opts.emitC, exe, generatedCFlags(flags, family), flags, &stderr, frames, translateSingleLoops(opts, program), opts.links...)
	if stackErr != nil {
		t.Fatalf("rebuild stack check: %v", stackErr)
	}
	if code != 0 || err != nil {
		t.Fatalf("rebuild: exit %d, %v\n%s", code, err, &stderr)
	}
}

// 11.8, 14.9. Instrumented runtime tests add C functions or replace main.
// Their C harness has no Chidoli frame metadata and is outside the frame check.
func (signals interrupts) compileC(cc, source, exe string, sanitize bool, stderr io.Writer, links ...string) (int, error) {
	family, code, err := signals.cCompilerFamily(cc, filepath.Dir(source), stderr)
	if code != 0 || err != nil {
		return code, err
	}
	args := cCompilerFlags(sanitize, family, runtime.GOARCH)
	inputs, code, err := signals.compileLinkInputs(cc, filepath.Dir(source), stderr, args, links)
	if code != 0 || err != nil {
		return code, err
	}
	return signals.linkC(cc, source, exe, stderr, generatedCFlags(args, family), inputs)
}
