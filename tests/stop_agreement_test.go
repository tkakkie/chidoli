package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type compilerConfig struct {
	name     string
	cc       string
	sanitize sanitizeMode
	timeout  time.Duration
}

type stopRun struct {
	config string
	res    execResult
}

func detectStopAgreementConfigs() []compilerConfig {
	var configs []compilerConfig
	var clangPath string
	for _, cc := range detectCCompilers() {
		if cc.name == "clang" {
			clangPath = cc.path
		}
		configs = append(configs, compilerConfig{
			name:     cc.name,
			cc:       cc.path,
			sanitize: sanitizeNone,
			timeout:  processTimeout,
		})
	}
	if clangPath != "" {
		configs = append(configs, compilerConfig{
			name:     "clang --sanitize",
			cc:       clangPath,
			sanitize: sanitizeUBSan,
			timeout:  processTimeout,
		})
	}
	return configs
}

func compareStopRuns(r testRunner, program string, hdr testHeader, runs []stopRun) error {
	baseName := filepath.Base(program)
	for _, run := range runs {
		if run.res.exitCode == 102 {
			return fmt.Errorf("%s: %s exited with 102 (sanitizer error)\n  stderr[1]: %q",
				program, run.config, firstLine(run.res.stderr))
		}
		if err := r.checkRuntime(run.res, baseName, hdr); err != nil {
			return fmt.Errorf("%s: %s: %w", program, run.config, err)
		}
	}
	if len(runs) < 2 {
		return nil
	}
	base := runs[0]
	baseErr := firstLine(base.res.stderr)
	for _, other := range runs[1:] {
		if base.res.exitCode != other.res.exitCode {
			return fmt.Errorf("%s: exit code mismatch between %s and %s: %s=%d, %s=%d",
				program, base.config, other.config, base.config, base.res.exitCode, other.config, other.res.exitCode)
		}
		otherErr := firstLine(other.res.stderr)
		if baseErr != otherErr {
			return fmt.Errorf("%s: stderr first line mismatch between %s and %s:\n  %s: %q\n  %s: %q",
				program, base.config, other.config, base.config, baseErr, other.config, otherErr)
		}
		if base.res.stdout != other.res.stdout {
			return fmt.Errorf("%s: stdout mismatch between %s and %s:\n  %s: %q\n  %s: %q",
				program, base.config, other.config, base.config, base.res.stdout, other.config, other.res.stdout)
		}
	}
	return nil
}

// TestCompilerStopAgreement checks rule 14.11: stop programs produce identical
// stdout, exit code, and whole first line of stderr (message included) across
// Clang, GCC (when real GCC is installed), and Clang with --sanitize, with no
// exit code 102.
func TestCompilerStopAgreement(t *testing.T) {
	sanitize, err := parseSanitizeEnv()
	if err != nil {
		t.Fatal(err)
	}
	if sanitize == sanitizeAddress {
		t.Skip("skipping stop agreement test under CHIDOLI_SANITIZE=address (changes frames)")
	}

	const cmdDir = "../compiler/cmd/chidoli"
	requireImplDir(t, "compiler", cmdDir)

	configs := detectStopAgreementConfigs()
	names := make([]string, len(configs))
	for i, c := range configs {
		names[i] = c.name
	}
	if len(configs) < 2 {
		t.Skipf("need at least 2 compiler configurations (clang, gcc, clang --sanitize); found %d (%s)",
			len(configs), strings.Join(names, ", "))
	}
	t.Logf("configurations: %s", strings.Join(names, ", "))

	bin := buildImpl(t, cmdDir, "chidoli")
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList("../compiler/conformance.txt", allTests)
	if err != nil {
		t.Fatalf("../compiler/conformance.txt: %v", err)
	}
	runAll := os.Getenv("CHIDOLI_ALL") == "1"

	skipped := 0
	for _, relPath := range allTests {
		listed := required[relPath]
		if !listed && !runAll {
			continue
		}
		raw, err := os.ReadFile(relPath)
		if err != nil {
			t.Fatalf("reading %s: %v", relPath, err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
		}
		if hdr.kind != expectStop {
			continue
		}
		covered, err := coveredByCurrentVersion(".", relPath, func(twin string) bool {
			return twinRuns(required, relPath, twin, runAll)
		})
		if err != nil {
			t.Fatalf("checking twin of %s: %v", relPath, err)
		}
		if covered {
			skipped++
			continue
		}

		t.Run(relPath, func(t *testing.T) {
			t.Parallel()
			baseName := filepath.Base(relPath)
			runs := make([]stopRun, 0, len(configs))
			for _, cfg := range configs {
				workDir := t.TempDir()
				if _, err := stageTestProgram(workDir, relPath, raw); err != nil {
					t.Fatalf("%s (%s): %v", relPath, cfg.name, err)
				}
				runner := testRunner{
					kind:     implCompiler,
					bin:      bin,
					cc:       cfg.cc,
					timeout:  cfg.timeout,
					sanitize: cfg.sanitize,
					env:      []string{"CC=" + cfg.cc},
				}
				exePath, err := runner.buildCompiledExe(workDir, baseName)
				if err != nil {
					if !listed {
						t.Skipf("%s (%s): %v", relPath, cfg.name, err)
					}
					t.Fatalf("%s (%s): %v", relPath, cfg.name, err)
				}
				res := runner.runCompiledExe(workDir, exePath)
				runs = append(runs, stopRun{config: cfg.name, res: res})
			}
			if err := compareStopRuns(testRunner{kind: implCompiler}, relPath, hdr, runs); err != nil {
				if !listed {
					t.Skip(err.Error())
				}
				t.Fatal(err)
			}
		})
	}
	t.Logf("left out %d programs identical to a run twin in %s", skipped, currentVersion())
}

func TestCompareStopRuns(t *testing.T) {
	t.Parallel()
	const prog = "v0.0.1/06/sample.chi"
	hdr := testHeader{
		kind:   expectStop,
		code:   "R0201",
		line:   9,
		column: 12,
		stdout: "1\n",
	}
	okRes := execResult{
		exitCode: 101,
		stdout:   "1\n",
		stderr:   "stop[R0201] sample.chi:9:12: index out of bounds\n",
	}

	cases := []struct {
		name     string
		runs     []stopRun
		wantSubs []string
	}{
		{
			name: "equal",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{config: "gcc", res: okRes},
				{config: "clang --sanitize", res: okRes},
			},
		},
		{
			name: "extra_stderr_line",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "clang --sanitize",
					res: execResult{
						exitCode: 101,
						stdout:   "1\n",
						stderr:   "stop[R0201] sample.chi:9:12: index out of bounds\nextra line\n",
					},
				},
			},
			wantSubs: []string{prog, "clang --sanitize", "expected 1 stop line"},
		},
		{
			name: "different_message",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "gcc",
					res: execResult{
						exitCode: 101,
						stdout:   "1\n",
						stderr:   "stop[R0201] sample.chi:9:12: different message\n",
					},
				},
			},
			wantSubs: []string{
				prog, "clang", "gcc",
				"stop[R0201] sample.chi:9:12: index out of bounds",
				"stop[R0201] sample.chi:9:12: different message",
			},
		},
		{
			name: "different_output",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "clang --sanitize",
					res: execResult{
						exitCode: 101,
						stdout:   "2\n",
						stderr:   okRes.stderr,
					},
				},
			},
			wantSubs: []string{prog, "clang --sanitize", "stdout mismatch"},
		},
		{
			name: "different_exit_code",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "gcc",
					res: execResult{
						exitCode: 0,
						stdout:   okRes.stdout,
						stderr:   okRes.stderr,
					},
				},
			},
			wantSubs: []string{prog, "gcc", "exited with 0, want 101"},
		},
		{
			name: "exit_code_102",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "clang --sanitize",
					res: execResult{
						exitCode: 102,
						stdout:   okRes.stdout,
						stderr:   "runtime error: signed integer overflow\n",
					},
				},
			},
			wantSubs: []string{prog, "clang --sanitize", "102"},
		},
		{
			name: "both_exit_code_102",
			runs: []stopRun{
				{config: "clang", res: execResult{exitCode: 102}},
				{config: "clang --sanitize", res: execResult{exitCode: 102}},
			},
			wantSubs: []string{prog, "clang", "102"},
		},
		{
			name: "both_equal_abnormal_exit",
			runs: []stopRun{
				{config: "clang", res: execResult{exitCode: 139, stderr: "segmentation fault\n"}},
				{config: "gcc", res: execResult{exitCode: 139, stderr: "segmentation fault\n"}},
			},
			wantSubs: []string{prog, "clang", "exited with 139, want 101"},
		},
	}

	var r testRunner
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := compareStopRuns(r, prog, hdr, tc.runs)
			if len(tc.wantSubs) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %v, got nil", tc.wantSubs)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("error %q missing substring %q", err.Error(), sub)
				}
			}
		})
	}
}

func TestIsRealGCC(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		out  string
		want bool
	}{
		{
			name: "apple_clang_gcc",
			out:  "Apple clang version 21.0.0 (clang-2100.4.1.1)\nTarget: arm64-apple-darwin27.2.0\n",
			want: false,
		},
		{
			name: "clang_that_names_gcc",
			out:  "clang version 18.1.3\nSelected GCC installation: /usr/lib/gcc/x86_64-linux-gnu/13\n",
			want: false,
		},
		{
			name: "ubuntu_gcc",
			out:  "gcc (Ubuntu 13.2.0-23ubuntu4) 13.2.0\nCopyright (C) 2023 Free Software Foundation, Inc.\n",
			want: true,
		},
		{
			name: "fsf_gcc",
			out:  "gcc (GCC) 14.2.1 20240912\nCopyright (C) 2024 Free Software Foundation, Inc.\n",
			want: true,
		},
		{
			name: "empty",
			out:  "",
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isRealGCC(tc.out); got != tc.want {
				t.Fatalf("isRealGCC(%q) = %v, want %v", tc.out, got, tc.want)
			}
		})
	}
}
