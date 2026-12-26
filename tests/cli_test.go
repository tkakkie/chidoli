package tests

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const cliValidProgram = "fn main() {\n    print(42)\n}\n"

func setupCLITest(t *testing.T, cfg implConfig) testRunner {
	t.Helper()

	requireImplDir(t, cfg.name, cfg.cmdDir)

	bin := buildImpl(t, cfg.cmdDir, cfg.binName)
	return testRunner{kind: cfg.kind, bin: bin, timeout: processTimeout}
}

func writeCLIFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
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
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatalf("case probe stat upper: %v", err)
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
	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})

	// Rule 12.2, 12.3: valid -o and --emit-c paths succeed (exit 0).
	t.Run("rule_12_2/valid_outputs", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out_exe", "--emit-c", "out.c")
		if err := runner.checkBuildOK(res, "build", "app.chi"); err != nil {
			t.Fatal(err)
		}
		if !fileExists(filepath.Join(dir, "out_exe")) {
			t.Fatal("expected executable out_exe to exist")
		}
		if !fileExists(filepath.Join(dir, "out.c")) {
			t.Fatal("expected C file out.c to exist")
		}
	})

	// Rule 12.2, 12.3: unwritable --emit-c path (missing parent directory) exits 2.
	t.Run("rule_12_3/emit_c_missing_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out_exe", "--emit-c", filepath.Join("no_such_dir", "out.c"))
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "out_exe")) {
			t.Fatal("out_exe should be removed after usage error")
		}
	})

	// Rule 12.2, 12.3: unwritable -o path (missing parent directory) exits 2.
	t.Run("rule_12_3/exe_missing_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", filepath.Join("no_such_dir", "out_exe"), "--emit-c", "out.c")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "out.c")) {
			t.Fatal("out.c should be removed after usage error")
		}
	})

	// Rule 12.2, 12.3: --emit-c pointing to an existing directory exits 2.
	t.Run("rule_12_3/emit_c_is_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		if err := os.Mkdir(filepath.Join(dir, "existing_dir"), 0o755); err != nil {
			t.Fatalf("creating existing_dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "--emit-c", "existing_dir")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
	})

	// Rule 12.2, 12.3: -o pointing to an existing directory exits 2.
	t.Run("rule_12_3/exe_is_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		if err := os.Mkdir(filepath.Join(dir, "existing_dir"), 0o755); err != nil {
			t.Fatalf("creating existing_dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "existing_dir")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
	})

	// Rule 12.2: identical -o and --emit-c paths exit 2 and leave no empty file behind.
	t.Run("rule_12_2/same_output_exact", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "same", "--emit-c", "same")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "same")) {
			t.Fatal("empty output file 'same' was not removed on error")
		}
	})

	// Rule 12.2: -o or --emit-c matching the source file exits 2 and preserves the source.
	t.Run("rule_12_2/output_same_as_source", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		srcPath := filepath.Join(dir, "app.chi")
		writeCLIFile(t, srcPath, cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "app.chi")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(srcPath)
		if err != nil || string(got) != cliValidProgram {
			t.Fatalf("source file was modified or removed (err=%v)", err)
		}
	})

	// Rule 12.2: two non-existent output paths differing only in case.
	t.Run("rule_12_2/same_output_case_only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		caseInsensitive := dirIsCaseInsensitive(t, dir)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out", "--emit-c", "OUT")
		if caseInsensitive {
			if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkUsageStderr(res); err != nil {
				t.Fatal(err)
			}
			if fileExists(filepath.Join(dir, "out")) || fileExists(filepath.Join(dir, "OUT")) {
				t.Fatal("empty output file created for case-colliding outputs was not removed")
			}
		} else {
			if err := runner.checkBuildOK(res, "build", "app.chi"); err != nil {
				t.Fatal(err)
			}
			if !fileExists(filepath.Join(dir, "out")) || !fileExists(filepath.Join(dir, "OUT")) {
				t.Fatal("expected both out and OUT on case-sensitive file system")
			}
		}
	})

	// Rule 12.2: output path differing from source only in case on a case-insensitive file system.
	t.Run("rule_12_2/output_same_as_source_case_only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		srcPath := filepath.Join(dir, "app.chi")
		writeCLIFile(t, srcPath, cliValidProgram)
		if !dirIsCaseInsensitive(t, dir) {
			t.Skip("file system is case-sensitive")
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "APP.CHI")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(srcPath)
		if err != nil || string(got) != cliValidProgram {
			t.Fatalf("source file was modified or removed (err=%v)", err)
		}
	})

	// Rule 12.2: empty output files created during the same-file check are removed on compile error.
	t.Run("rule_12_2/cleanup_on_compile_error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "bad.chi"), "let x = ;\n")
		res := runner.execCmd(dir, runner.bin, "build", "bad.chi", "-o", "out_exe", "--emit-c", "out.c")
		if err := runner.checkExecOK(res, 1, "compile", nil); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "out_exe")) {
			t.Fatal("out_exe was not removed after compile error")
		}
		if fileExists(filepath.Join(dir, "out.c")) {
			t.Fatal("out.c was not removed after compile error")
		}
	})

	// Rules 12.2, 18.1, 23.3, 23.14: build -o, build --emit-c, and run --record
	// naming an imported module file must exit 2 (usage error), even when a module
	// has a phase 4 error, and leave the imported file unchanged.
	const (
		modMainValid  = "import score\n\nfn main() {\n    print(score.value())\n}\n"
		modMainPhase4 = "import score\n\nlet bad: i32 = true\n\nfn main() {\n    print(score.value())\n}\n"
		modScoreSrc   = "pub fn value() -> i64 {\n    return 7\n}\n"
	)
	for _, variant := range []struct {
		name    string
		mainSrc string
	}{
		{"valid", modMainValid},
		{"phase4_error", modMainPhase4},
	} {
		for _, alias := range []struct {
			name string
			args []string
		}{
			{"build_o", []string{"build", "main.chi", "-o", "score.chi"}},
			{"build_emit_c", []string{"build", "main.chi", "--emit-c", "score.chi"}},
			{"run_record", []string{"run", "main.chi", "--record", "score.chi"}},
		} {
			variant := variant
			alias := alias
			t.Run("rule_23_14/imported_module_alias/"+variant.name+"/"+alias.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeCLIFile(t, filepath.Join(dir, "main.chi"), variant.mainSrc)
				scorePath := filepath.Join(dir, "score.chi")
				writeCLIFile(t, scorePath, modScoreSrc)
				res := runner.execCmd(dir, runner.bin, alias.args...)
				if err := runner.checkExecOK(res, 2, alias.args[0], nil); err != nil {
					t.Fatal(err)
				}
				if err := checkUsageStderr(res); err != nil {
					t.Fatal(err)
				}
				if res.stdout != "" {
					t.Fatalf("expected empty stdout, got %q", res.stdout)
				}
				got, err := os.ReadFile(scorePath)
				if err != nil || string(got) != modScoreSrc {
					t.Fatalf("imported module score.chi was modified or removed (err=%v, got=%q)", err, string(got))
				}
			})
		}
	}
}

// TestInterpCLI checks reference interpreter command-line rules 12.2 and 12.5:
// .chi file check, option order, repeated/unknown options, missing/extra files,
// unreadable files, and paths containing a byte below 0x20.
func TestInterpCLI(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "interpreter", kind: implInterp,
		cmdDir: "../interp/cmd/interp", binName: "interp",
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
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
			res := runner.execCmd(dir, runner.bin, tc.args...)
			if err := runner.checkExecOK(res, 0, "run", nil); err != nil {
				t.Fatal(err)
			}
			if res.stdout != "42\n" {
				t.Fatalf("stdout = %q, want %q", res.stdout, "42\n")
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
			writeCLIFile(t, filepath.Join(dir, "a.chi"), cliValidProgram)
			writeCLIFile(t, filepath.Join(dir, "b.chi"), cliValidProgram)
		}, []string{"a.chi", "b.chi"}},
		{"repeated_vclock", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"--virtual-clock", "ok.chi", "--virtual-clock"}},
		{"unknown_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"--sanitize", "ok.chi"}},
		{"unknown_option_record_version", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"--record-version", "v0.0.7", "ok.chi"}},
		{"unknown_option_record_version_with_replay", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
			writeCLIFile(t, filepath.Join(dir, "ok.rec"), recordHeadFor("v0.0.7", []byte(cliValidProgram)))
		}, []string{"--record-version", "v0.0.7", "ok.chi", "--replay", "ok.rec"}},
		{"unknown_short_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"-o", "ok.chi"}},
		{"non_chi_extension", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.txt"), cliValidProgram)
		}, []string{"ok.txt"}},
		{"bare_dot_chi", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, ".chi"), cliValidProgram)
		}, []string{".chi"}},
		{"unreadable_missing_file", nil, []string{"missing.chi"}},
		{"control_byte_in_path", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "bad\tname.chi"), cliValidProgram)
		}, []string{"bad\tname.chi"}},
		{"control_byte_in_replay_path", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
			writeCLIFile(t, filepath.Join(dir, "bad\trec.rec"), recordHead([]byte(cliValidProgram)))
		}, []string{"--replay", "bad\trec.rec", "ok.chi"}},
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
			if err := runner.checkExecOK(res, 2, "interp", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkUsageStderr(res); err != nil {
				t.Fatal(err)
			}
			if res.stdout != "" {
				t.Fatalf("stdout = %q, want empty", res.stdout)
			}
		})
	}
}
