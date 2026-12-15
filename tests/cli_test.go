package tests

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const cliValidProgram = "fn main() {\n    print(42)\n}\n"

func setupCLITest(t *testing.T, cfg implConfig) (runner testRunner, listed bool) {
	t.Helper()

	info, err := os.Stat(cfg.cmdDir)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("%s not present at %s", cfg.name, cfg.cmdDir)
	}
	if err != nil || !info.IsDir() {
		t.Fatalf("%s invalid (%s): %v", cfg.name, cfg.cmdDir, err)
	}

	allTests, err := discoverTests("v0.0.1")
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadConformanceList(cfg.listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", cfg.listFile, err)
	}
	listed = sectionListed(allTests, required, "v0.0.1/12/")
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !listed && !runAll {
		t.Skipf("v0.0.1/12/ not listed in %s; set CHIDOLI_ALL=1 to run", cfg.listFile)
	}

	bin := buildImpl(t, cfg.cmdDir, cfg.binName)
	return testRunner{kind: cfg.kind, bin: bin, timeout: defaultProcessTimeout}, listed
}

func failOrSkip(t *testing.T, listed bool, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if !listed {
		t.Skip(err.Error())
	}
	t.Fatal(err.Error())
}

func dirIsCaseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	lower := filepath.Join(dir, "case_probe")
	upper := filepath.Join(dir, "CASE_PROBE")
	if err := os.WriteFile(lower, []byte("x"), 0o644); err != nil {
		t.Fatalf("case probe write: %v", err)
	}
	defer os.Remove(lower)
	infoL, err := os.Stat(lower)
	if err != nil {
		t.Fatalf("case probe stat lower: %v", err)
	}
	infoU, err := os.Stat(upper)
	if err != nil {
		return false
	}
	return os.SameFile(infoL, infoU)
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// TestCompilerCLI checks command-line rules 12.2 and 12.3:
// output write/create errors exit 2, same-file output detection (including
// case-only differences on case-insensitive file systems), and cleanup of
// empty output files created during the check.
func TestCompilerCLI(t *testing.T) {
	runner, listed := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli", listFile: "../compiler/conformance.txt",
	})

	// Rule 12.2, 12.3: valid -o and --emit-c paths succeed (exit 0).
	t.Run("rule_12_2/valid_outputs", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := filepath.Join(dir, "app.chi")
		if err := os.WriteFile(src, []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out_exe", "--emit-c", "out.c")
		failOrSkip(t, listed, runner.checkExecOK(res, 0, "build", nil))
		if !fileExists(filepath.Join(dir, "out_exe")) {
			failOrSkip(t, listed, fmt.Errorf("expected executable out_exe to exist"))
		}
		if !fileExists(filepath.Join(dir, "out.c")) {
			failOrSkip(t, listed, fmt.Errorf("expected C file out.c to exist"))
		}
	})

	// Rule 12.2, 12.3: unwritable --emit-c path (missing parent directory) exits 2.
	t.Run("rule_12_3/emit_c_missing_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "app.chi"), []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out_exe", "--emit-c", filepath.Join("no_such_dir", "out.c"))
		failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
		if fileExists(filepath.Join(dir, "out_exe")) {
			failOrSkip(t, listed, fmt.Errorf("out_exe should be removed after usage error"))
		}
	})

	// Rule 12.2, 12.3: unwritable -o path (missing parent directory) exits 2.
	t.Run("rule_12_3/exe_missing_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "app.chi"), []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", filepath.Join("no_such_dir", "out_exe"), "--emit-c", "out.c")
		failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
		if fileExists(filepath.Join(dir, "out.c")) {
			failOrSkip(t, listed, fmt.Errorf("out.c should be removed after usage error"))
		}
	})

	// Rule 12.2, 12.3: --emit-c pointing to an existing directory exits 2.
	t.Run("rule_12_3/emit_c_is_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "app.chi"), []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "existing_dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "--emit-c", "existing_dir")
		failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
	})

	// Rule 12.2, 12.3: -o pointing to an existing directory exits 2.
	t.Run("rule_12_3/exe_is_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "app.chi"), []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "existing_dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "existing_dir")
		failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
	})

	// Rule 12.2: identical -o and --emit-c paths exit 2 and leave no empty file behind.
	t.Run("rule_12_2/same_output_exact", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "app.chi"), []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "same", "--emit-c", "same")
		failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
		if fileExists(filepath.Join(dir, "same")) {
			failOrSkip(t, listed, fmt.Errorf("empty output file 'same' was not removed on error"))
		}
	})

	// Rule 12.2: -o or --emit-c matching the source file exits 2 and preserves the source.
	t.Run("rule_12_2/output_same_as_source", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		srcPath := filepath.Join(dir, "app.chi")
		if err := os.WriteFile(srcPath, []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "app.chi")
		failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
		got, err := os.ReadFile(srcPath)
		if err != nil || string(got) != cliValidProgram {
			failOrSkip(t, listed, fmt.Errorf("source file was modified or removed (err=%v)", err))
		}
	})

	// Rule 12.2: two non-existent output paths differing only in case.
	t.Run("rule_12_2/same_output_case_only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "app.chi"), []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		caseInsensitive := dirIsCaseInsensitive(t, dir)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out", "--emit-c", "OUT")
		if caseInsensitive {
			failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
			if fileExists(filepath.Join(dir, "out")) || fileExists(filepath.Join(dir, "OUT")) {
				failOrSkip(t, listed, fmt.Errorf("empty output file created for case-colliding outputs was not removed"))
			}
		} else {
			failOrSkip(t, listed, runner.checkExecOK(res, 0, "build", nil))
			if !fileExists(filepath.Join(dir, "out")) || !fileExists(filepath.Join(dir, "OUT")) {
				failOrSkip(t, listed, fmt.Errorf("expected both out and OUT on case-sensitive file system"))
			}
		}
	})

	// Rule 12.2: output path differing from source only in case on a case-insensitive file system.
	t.Run("rule_12_2/output_same_as_source_case_only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		srcPath := filepath.Join(dir, "app.chi")
		if err := os.WriteFile(srcPath, []byte(cliValidProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		if !dirIsCaseInsensitive(t, dir) {
			t.Skip("file system is case-sensitive")
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "APP.CHI")
		failOrSkip(t, listed, runner.checkExecOK(res, 2, "build", nil))
		got, err := os.ReadFile(srcPath)
		if err != nil || string(got) != cliValidProgram {
			failOrSkip(t, listed, fmt.Errorf("source file was modified or removed (err=%v)", err))
		}
	})

	// Rule 12.2: empty output files created during the same-file check are removed on compile error.
	t.Run("rule_12_2/cleanup_on_compile_error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "bad.chi"), []byte("let x = ;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "bad.chi", "-o", "out_exe", "--emit-c", "out.c")
		failOrSkip(t, listed, runner.checkExecOK(res, 1, "compile", nil))
		if fileExists(filepath.Join(dir, "out_exe")) {
			failOrSkip(t, listed, fmt.Errorf("out_exe was not removed after compile error"))
		}
		if fileExists(filepath.Join(dir, "out.c")) {
			failOrSkip(t, listed, fmt.Errorf("out.c was not removed after compile error"))
		}
	})
}

// TestInterpCLI checks reference interpreter command-line rules 12.2 and 12.5:
// .chi file check, option order, repeated/unknown options, missing/extra files,
// unreadable files, and paths containing a byte below 0x20.
func TestInterpCLI(t *testing.T) {
	runner, listed := setupCLITest(t, implConfig{
		name: "interpreter", kind: implInterp,
		cmdDir: "../interp/cmd/interp", binName: "interp", listFile: "../interp/conformance.txt",
	})

	okCases := []struct {
		name string
		args []string
	}{
		{"file_only", []string{"ok.chi"}},
		{"file_then_vclock", []string{"ok.chi", "--virtual-clock"}},
		{"vclock_then_file", []string{"--virtual-clock", "ok.chi"}},
	}
	for _, tc := range okCases {
		tc := tc
		t.Run("rule_12_5/valid/"+tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "ok.chi"), []byte(cliValidProgram), 0o644); err != nil {
				t.Fatal(err)
			}
			res := runner.execCmd(dir, runner.bin, tc.args...)
			if err := runner.checkExecOK(res, 0, "run", nil); err != nil {
				failOrSkip(t, listed, err)
			}
			if res.stdout != "42\n" {
				failOrSkip(t, listed, fmt.Errorf("stdout = %q, want %q", res.stdout, "42\n"))
			}
		})
	}

	errCases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		args  []string
	}{
		{"no_args", nil, nil},
		{"only_option", nil, []string{"--virtual-clock"}},
		{"two_files", func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, "a.chi"), []byte(cliValidProgram), 0o644)
			_ = os.WriteFile(filepath.Join(dir, "b.chi"), []byte(cliValidProgram), 0o644)
		}, []string{"a.chi", "b.chi"}},
		{"repeated_vclock", func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, "ok.chi"), []byte(cliValidProgram), 0o644)
		}, []string{"--virtual-clock", "ok.chi", "--virtual-clock"}},
		{"unknown_option", func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, "ok.chi"), []byte(cliValidProgram), 0o644)
		}, []string{"--sanitize", "ok.chi"}},
		{"unknown_short_option", func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, "ok.chi"), []byte(cliValidProgram), 0o644)
		}, []string{"-o", "ok.chi"}},
		{"non_chi_extension", func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, "ok.txt"), []byte(cliValidProgram), 0o644)
		}, []string{"ok.txt"}},
		{"bare_dot_chi", func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, ".chi"), []byte(cliValidProgram), 0o644)
		}, []string{".chi"}},
		{"unreadable_missing_file", nil, []string{"missing.chi"}},
		{"control_byte_in_path", nil, []string{"bad\tname.chi"}},
	}
	for _, tc := range errCases {
		tc := tc
		t.Run("rule_12_5/usage_error/"+tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			res := runner.execCmd(dir, runner.bin, tc.args...)
			failOrSkip(t, listed, runner.checkExecOK(res, 2, "interp", nil))
		})
	}
}
