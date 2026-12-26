package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("CHIDOLI_FAKE_HELPER") != "1" {
		return
	}
	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if ms, _ := strconv.Atoi(os.Getenv("CHIDOLI_FAKE_SLEEP_MS")); ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	if len(args) == 0 {
		os.Exit(2)
	}
	switch args[0] {
	case "build":
		gotSanitize := len(args) == 4 && args[2] == "--virtual-clock" && args[3] == "--sanitize"
		gotEmitC := len(args) == 5 && args[2] == "--virtual-clock" && args[3] == "--emit-c"
		if !(len(args) == 3 && args[2] == "--virtual-clock") && !gotSanitize && !gotEmitC {
			fmt.Fprintf(os.Stderr, "unexpected build args: %v\n", args)
			os.Exit(2)
		}
		if want := os.Getenv("CHIDOLI_FAKE_EXPECT_CACHE"); want != "" && os.Getenv("XDG_CACHE_HOME") != want {
			fmt.Fprintf(os.Stderr, "XDG_CACHE_HOME=%q, want %q\n", os.Getenv("XDG_CACHE_HOME"), want)
			os.Exit(2)
		}
		if want := os.Getenv("CHIDOLI_FAKE_EXPECT_SANITIZE"); want != "" {
			if (want == "1") != gotSanitize {
				fmt.Fprintf(os.Stderr, "sanitize=%v, want %s\n", gotSanitize, want)
				os.Exit(2)
			}
		}
		if want := os.Getenv("CHIDOLI_FAKE_EXPECT_EMIT_C"); want != "" {
			if (want == "1") != gotEmitC {
				fmt.Fprintf(os.Stderr, "emit-c=%v, want %s\n", gotEmitC, want)
				os.Exit(2)
			}
		}
		if _, err := os.Stat(args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "missing source %s: %v\n", args[1], err)
			os.Exit(2)
		}
		code, _ := strconv.Atoi(os.Getenv("CHIDOLI_FAKE_BUILD_EXIT"))
		if _, err := fmt.Fprint(os.Stdout, os.Getenv("CHIDOLI_FAKE_BUILD_STDOUT")); err != nil {
			fmt.Fprintf(os.Stderr, "write to standard output: %v\n", err)
			os.Exit(2)
		}
		fmt.Fprint(os.Stderr, os.Getenv("CHIDOLI_FAKE_BUILD_STDERR"))
		if code == 0 {
			self, _ := os.Executable()
			exe := strings.TrimSuffix(args[1], ".chi")
			script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestHelperProcess$ -- run-exe\n",
				strings.ReplaceAll(self, "'", `'\''`))
			if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
				os.Exit(2)
			}
			if gotEmitC {
				if err := os.WriteFile(args[4], []byte("/* fake c */\n"), 0o644); err != nil {
					os.Exit(2)
				}
			}
		}
		os.Exit(code)
	case "fake-cc":
		kindEnv := os.Getenv("CHIDOLI_FAKE_CC_KIND")
		if len(args) == 2 && args[1] == "--version" {
			if logPath := os.Getenv("CHIDOLI_FAKE_CC_VERSION_LOG"); logPath != "" {
				f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
				if err != nil {
					fmt.Fprintf(os.Stderr, "open version log: %v\n", err)
					os.Exit(2)
				}
				fmt.Fprintln(f, "version")
				f.Close()
			}
			switch kindEnv {
			case "", "clang":
				fmt.Fprint(os.Stdout, "Apple clang version 16.0.0 (clang-1600.0.26.6)\nTarget: arm64-apple-darwin24.3.0\n")
				os.Exit(0)
			case "gcc":
				fmt.Fprint(os.Stdout, "cc (Debian 12.2.0-14) 12.2.0\nCopyright (C) 2022 Free Software Foundation, Inc.\n")
				os.Exit(0)
			case "unknown":
				fmt.Fprint(os.Stdout, "mystery-cc version 1.0\n")
				os.Exit(0)
			case "fail":
				fmt.Fprint(os.Stderr, "fake-cc: --version failed\n")
				os.Exit(1)
			default:
				fmt.Fprintf(os.Stderr, "unexpected CHIDOLI_FAKE_CC_KIND=%q\n", kindEnv)
				os.Exit(2)
			}
		}
		var claimed ccKind
		switch kindEnv {
		case "", "clang":
			claimed = ccClang
		case "gcc":
			claimed = ccGCC
		default:
			fmt.Fprintf(os.Stderr, "fake-cc refused build for kind %q\n", kindEnv)
			os.Exit(2)
		}
		wantFlags, err := asanCCFlags(claimed, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			fmt.Fprintf(os.Stderr, "asanCCFlags: %v\n", err)
			os.Exit(2)
		}
		var outPath, cPath string
		for i := 1; i < len(args); i++ {
			if args[i] == "-o" && i+1 < len(args) {
				outPath = args[i+1]
				i++
			} else if strings.HasSuffix(args[i], ".c") {
				cPath = args[i]
			}
		}
		wantArgs := append(wantFlags, cPath, "-o", outPath, "-pthread", "-lm")
		if outPath == "" || cPath == "" || !reflect.DeepEqual(args[1:], wantArgs) {
			fmt.Fprintf(os.Stderr, "unexpected cc args for %s: got %v, want %v\n", claimed, args[1:], wantArgs)
			os.Exit(2)
		}
		if _, err := os.Stat(cPath); err != nil {
			fmt.Fprintf(os.Stderr, "missing c file %s: %v\n", cPath, err)
			os.Exit(2)
		}
		self, _ := os.Executable()
		script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestHelperProcess$ -- run-exe\n",
			strings.ReplaceAll(self, "'", `'\''`))
		if err := os.WriteFile(outPath, []byte(script), 0o755); err != nil {
			os.Exit(2)
		}
		fmt.Fprint(os.Stderr, os.Getenv("CHIDOLI_FAKE_CC_STDERR"))
		os.Exit(0)
	case "run-exe":
		if os.Getenv("CHIDOLI_FAKE_EXPECT_ASAN_OPTS") == "1" {
			if !strings.Contains(os.Getenv("ASAN_OPTIONS"), "detect_leaks=0") {
				fmt.Fprintf(os.Stderr, "missing detect_leaks=0 in ASAN_OPTIONS=%q\n", os.Getenv("ASAN_OPTIONS"))
				os.Exit(2)
			}
		}
		exitFakeRun()
	default:
		if len(args) != 2 || args[1] != "--virtual-clock" {
			fmt.Fprintf(os.Stderr, "unexpected interp args: %v\n", args)
			os.Exit(2)
		}
		if _, err := os.Stat(args[0]); err != nil {
			fmt.Fprintf(os.Stderr, "missing source %s: %v\n", args[0], err)
			os.Exit(2)
		}
		exitFakeRun()
	}
}

func exitFakeRun() {
	code, _ := strconv.Atoi(os.Getenv("CHIDOLI_FAKE_RUN_EXIT"))
	fmt.Fprint(os.Stdout, os.Getenv("CHIDOLI_FAKE_RUN_STDOUT"))
	fmt.Fprint(os.Stderr, os.Getenv("CHIDOLI_FAKE_RUN_STDERR"))
	os.Exit(code)
}

func makeFakeBin(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "fake-bin")
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestHelperProcess$ -- \"$@\"\n",
		strings.ReplaceAll(self, "'", `'\''`))
	// Hold ForkLock for reading while the executable is open for writing so
	// no parallel test can fork a child that inherits the writable descriptor
	// and triggers ETXTBSY when executing fake-bin.
	syscall.ForkLock.RLock()
	err = os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("writing fake bin: %v", err)
	}
	return bin
}

func fakeEnv(buildExit, buildErr, runExit, runOut, runErr string) []string {
	return []string{
		"CHIDOLI_FAKE_HELPER=1",
		"CHIDOLI_FAKE_BUILD_EXIT=" + buildExit,
		"CHIDOLI_FAKE_BUILD_STDERR=" + buildErr,
		"CHIDOLI_FAKE_RUN_EXIT=" + runExit,
		"CHIDOLI_FAKE_RUN_STDOUT=" + runOut,
		"CHIDOLI_FAKE_RUN_STDERR=" + runErr,
	}
}

func TestParseConformanceList(t *testing.T) {
	t.Parallel()
	all := []string{
		"v0.0.1/02/a.chi",
		"v0.0.1/02/b.chi",
		"v0.0.1/06/c.chi",
		"v0.0.2/02/a.chi",
		"v0.0.2/12/d.chi",
	}

	got, err := loadConformanceList(filepath.Join(t.TempDir(), "missing.txt"), all)
	if err != nil || len(got) != 0 {
		t.Fatalf("missing list file: got (%v, %v), want (empty, nil)", got, err)
	}

	cases := []struct {
		name, input string
		want        map[string]bool
		wantErr     bool
	}{
		{"comments_and_blanks", "# header\n\n  # comment\n", map[string]bool{}, false},
		{"exact_path", "v0.0.1/02/a.chi\n", map[string]bool{"v0.0.1/02/a.chi": true}, false},
		{"exact_path_v002", "v0.0.2/02/a.chi\n", map[string]bool{"v0.0.2/02/a.chi": true}, false},
		{
			"both_versions",
			"v0.0.1/02/a.chi\nv0.0.2/12/d.chi\n",
			map[string]bool{"v0.0.1/02/a.chi": true, "v0.0.2/12/d.chi": true},
			false,
		},
		{"directory_prefix", "v0.0.1/02/\n", map[string]bool{"v0.0.1/02/a.chi": true, "v0.0.1/02/b.chi": true}, false},
		{"version_prefix", "v0.0.2/\n", map[string]bool{"v0.0.2/02/a.chi": true, "v0.0.2/12/d.chi": true}, false},
		{
			"all_keyword",
			"# all\nall\n",
			map[string]bool{
				"v0.0.1/02/a.chi": true,
				"v0.0.1/02/b.chi": true,
				"v0.0.1/06/c.chi": true,
				"v0.0.2/02/a.chi": true,
				"v0.0.2/12/d.chi": true,
			},
			false,
		},
		{"unknown_file_v001", "v0.0.1/02/nope.chi\n", nil, true},
		{"unknown_file_v002", "v0.0.2/02/nope.chi\n", nil, true},
		{"unknown_prefix_v001", "v0.0.1/99/\n", nil, true},
		{"unknown_prefix_v002", "v0.0.2/99/\n", nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseConformanceList(tc.input, all)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got (%v, %v), want (%v, nil)", got, err, tc.want)
			}
		})
	}
}

func TestDiscoverTestsMultipleVersions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, rel := range []string{
		"v0.0.2/03/b.chi",
		"v0.0.1/02/a.chi",
		"v0.0.1/02/ignore.txt",
	} {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("fn main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := discoverTests(filepath.Join(dir, "v0.0.1"), filepath.Join(dir, "v0.0.2"))
	if err != nil {
		t.Fatalf("discoverTests: %v", err)
	}
	want := []string{
		filepath.ToSlash(filepath.Join(dir, "v0.0.1/02/a.chi")),
		filepath.ToSlash(filepath.Join(dir, "v0.0.2/03/b.chi")),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("discoverTests = %v, want %v", got, want)
	}
}

func TestRunnerCompileError(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)
	src := []byte("// rule: 4.5\n// expect: compile-error E3001 line 4 column 15\nfn main() {}\n")
	hdr, _ := parseTestHeader(src)

	cases := []struct{ name, exit, stderr, wantErr string }{
		{"pass", "1", "error[E3001] sample.chi:4:15: undefined name\n", ""},
		{"pass_with_help", "1", "error[E3001] sample.chi:4:15: undefined name\nhelp: check spelling.\n", ""},
		{"second_error_line", "1", "error[E3001] sample.chi:4:15: undefined name\nerror[E1005] sample.chi:5:1: semi\n", "unexpected trailing line"},
		{"non_help_second_line", "1", "error[E3001] sample.chi:4:15: undefined name\ndetail\n", "unexpected trailing line"},
		{"third_line_after_help", "1", "error[E3001] sample.chi:4:15: undefined name\nhelp: check spelling\nextra\n", "unexpected trailing line"},
		{"wrong_exit_0", "0", "error[E3001] sample.chi:4:15: ok\n", "exited with 0, want 1"},
		{"wrong_exit_2", "2", "error[E3001] sample.chi:4:15: usage\n", "exited with 2, want 1"},
		{"wrong_code", "1", "error[E1005] sample.chi:4:15: wrong\n", "does not start with"},
		{"wrong_path", "1", "error[E3001] other.chi:4:15: wrong\n", "does not start with"},
		{"wrong_col", "1", "error[E3001] sample.chi:4:16: wrong\n", "does not start with"},
		{"no_message", "1", "error[E3001] sample.chi:4:15:\n", "no space and message"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner{kind: implCompiler, bin: bin, env: fakeEnv(tc.exit, tc.stderr, "", "", "")}
			checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/02/sample.chi", src, hdr), tc.wantErr)
		})
	}
	t.Run("nonempty_stdout", func(t *testing.T) {
		t.Parallel()
		env := append(fakeEnv("1", "error[E3001] sample.chi:4:15: undefined name\n", "", "", ""), "CHIDOLI_FAKE_BUILD_STDOUT=noise\n")
		r := testRunner{kind: implCompiler, bin: bin, env: env}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/02/sample.chi", src, hdr), "expected empty stdout")
	})
}

func TestRunnerHelpDueByPath(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)

	orSrc := []byte("// rule: 2.10, 13.5\n// expect: compile-error E1003 line 6 column 10\nfn main() {}\n")
	orHdr, _ := parseTestHeader(orSrc)
	symbolSrc := []byte("// rule: 2.10\n// expect: compile-error E1003 line 4 column 13\nfn main() {}\n")
	symbolHdr, _ := parseTestHeader(symbolSrc)

	cases := []struct {
		name    string
		relPath string
		src     []byte
		hdr     testHeader
		stderr  string
		wantErr string
	}{
		{
			"trigger_missing_help",
			"v0.0.7/02/disallowed_or_or.chi", orSrc, orHdr,
			"error[E1003] disallowed_or_or.chi:6:10: disallowed operator\n",
			"missing required help line",
		},
		{
			"trigger_blank_help",
			"v0.0.7/02/disallowed_or_or.chi", orSrc, orHdr,
			"error[E1003] disallowed_or_or.chi:6:10: disallowed operator\nhelp:    \n",
			"empty help line",
		},
		{
			"trigger_with_help",
			"v0.0.7/02/disallowed_or_or.chi", orSrc, orHdr,
			"error[E1003] disallowed_or_or.chi:6:10: disallowed operator\nhelp: Write `and`, `or`, `not`.\n",
			"",
		},
		{
			"other_e1003_without_help",
			"v0.0.7/02/disallowed_hash.chi", symbolSrc, symbolHdr,
			"error[E1003] disallowed_hash.chi:4:13: disallowed symbol\n",
			"",
		},
		{
			"at_without_help_from_v007",
			"v0.0.7/02/disallowed_at.chi", symbolSrc, symbolHdr,
			"error[E1003] disallowed_at.chi:4:13: disallowed symbol\n",
			"missing required help line",
		},
		{
			"at_without_help_from_v010",
			"v0.1.0/02/disallowed_at.chi", symbolSrc, symbolHdr,
			"error[E1003] disallowed_at.chi:4:13: disallowed symbol\n",
			"missing required help line",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner{kind: implCompiler, bin: bin, env: fakeEnv("1", tc.stderr, "", "", "")}
			checkErrSubstr(t, r.runTest(t.TempDir(), tc.relPath, tc.src, tc.hdr), tc.wantErr)
		})
	}
	t.Run("missing_listed_path_fails", func(t *testing.T) {
		t.Parallel()
		err := checkHelpDuePathsExist(map[string]bool{
			"v0.0.7/02/disallowed_or_or.chi": true,
			"v0.0.7/02/does_not_exist.chi":   true,
		})
		checkErrSubstr(t, err, "v0.0.7/02/does_not_exist.chi")
	})
}

func TestRunnerStopAndRun(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)
	stopSrc := []byte("// rule: 6.12\n// expect: stop R0201 line 9 column 12\n// stdout:\n// 1\n// end\nfn main() {}\n")
	stopHdr, _ := parseTestHeader(stopSrc)
	runSrc := []byte("// rule: 7.6\n// expect: run\n// stdout:\n// a\n//\n// b\n// end\nfn main() {}\n")
	runHdr, _ := parseTestHeader(runSrc)

	cases := []struct {
		name                             string
		src                              []byte
		hdr                              testHeader
		runExit, runOut, runErr, wantErr string
	}{
		{"stop_pass", stopSrc, stopHdr, "101", "1\n", "stop[R0201] sample.chi:9:12: bounds\n", ""},
		{"stop_second_line", stopSrc, stopHdr, "101", "1\n", "stop[R0201] sample.chi:9:12: bounds\nstop[R0201] sample.chi:9:12: extra\n", "expected 1 stop line"},
		{"stop_wrong_exit", stopSrc, stopHdr, "0", "1\n", "stop[R0201] sample.chi:9:12: bounds\n", "exited with 0, want 101"},
		{"stop_bad_prefix", stopSrc, stopHdr, "101", "1\n", "stop[R0101] sample.chi:9:12: wrong\n", "does not start with"},
		{"stop_no_message", stopSrc, stopHdr, "101", "1\n", "stop[R0201] sample.chi:9:12:\n", "no space and message"},
		{"stop_stdout_mismatch", stopSrc, stopHdr, "101", "2\n", "stop[R0201] sample.chi:9:12: bounds\n", "stdout diff:"},
		{"run_pass", runSrc, runHdr, "0", "a\n\nb\n", "", ""},
		{"run_nonempty_stderr", runSrc, runHdr, "0", "a\n\nb\n", "warning\n", "expected empty stderr"},
		{"run_stdout_mismatch", runSrc, runHdr, "0", "a\nb\n", "", "stdout diff:"},
	}
	for _, kind := range []implKind{implCompiler, implInterp} {
		prefix := "compiler/"
		if kind == implInterp {
			prefix = "interp/"
		}
		for _, tc := range cases {
			t.Run(prefix+tc.name, func(t *testing.T) {
				t.Parallel()
				r := testRunner{kind: kind, bin: bin, env: fakeEnv("0", "", tc.runExit, tc.runOut, tc.runErr)}
				checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/06/sample.chi", tc.src, tc.hdr), tc.wantErr)
			})
		}
	}

	t.Run("compiler/build_fail", func(t *testing.T) {
		t.Parallel()
		r := testRunner{kind: implCompiler, bin: bin, env: fakeEnv("1", "error[E1001] sample.chi:1:1: bad\n", "", "", "")}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/06/sample.chi", runSrc, runHdr), "build exited with 1, want 0")
	})
	t.Run("compiler/build_stdout", func(t *testing.T) {
		t.Parallel()
		env := append(fakeEnv("0", "", "0", "a\n\nb\n", ""), "CHIDOLI_FAKE_BUILD_STDOUT=noise\n")
		r := testRunner{kind: implCompiler, bin: bin, env: env}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/06/sample.chi", runSrc, runHdr), "expected empty stdout")
	})
	t.Run("interp/skips_compile_error", func(t *testing.T) {
		t.Parallel()
		ceSrc := []byte("// rule: 2.2\n// expect: compile-error E1006 line 4 column 15\nfn main() {}\n")
		ceHdr, _ := parseTestHeader(ceSrc)
		r := testRunner{kind: implInterp, bin: "/nonexistent/interp"}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/02/sample.chi", ceSrc, ceHdr), "")
	})
}

func TestRunnerTimeout(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)
	src := []byte("// rule: 7.6\n// expect: run\nfn main() {}\n")
	hdr, _ := parseTestHeader(src)
	r := testRunner{
		kind: implInterp, bin: bin, timeout: 150 * time.Millisecond,
		env: []string{"CHIDOLI_FAKE_HELPER=1", "CHIDOLI_FAKE_SLEEP_MS=2000"},
	}
	checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/07/slow.chi", src, hdr), "timed out")
}

// waitFIFONoReaders waits up to limit for all readers of fifo to close it,
// which makes opening with O_WRONLY|O_NONBLOCK fail with ENXIO.
func waitFIFONoReaders(t *testing.T, fifo string, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			if errors.Is(err, syscall.ENXIO) {
				return
			}
			t.Fatalf("opening %s: %v", fifo, err)
		}
		_ = f.Close()
		if time.Now().After(deadline) {
			t.Fatalf("a reader still holds %s open after %s", fifo, limit)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRunnerTimeoutKillsProcessGroup checks that timing out a command in
// execCmdEnv ends the whole process group and returns promptly even when a
// child ignores parent termination and holds stdout/stderr open.
func TestRunnerTimeoutKillsProcessGroup(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("process-group timeout test runs on macOS and Linux only")
	}

	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	blockFIFO := filepath.Join(dir, "block.fifo")
	if err := syscall.Mkfifo(blockFIFO, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	// Ensure a leaked child (if the runner fails to kill the group) exits
	// cleanly when the test ends, without signaling any other process.
	defer func() {
		if f, err := os.OpenFile(blockFIFO, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_, _ = f.Write([]byte("\n"))
			_ = f.Close()
		}
	}()

	const script = `
sh -c 'trap "" HUP TERM INT; exec 3<>"$2"; echo $$ > "$1.tmp" && mv "$1.tmp" "$1"; read line <&3' _ "$1" "$2" &
wait
`
	r := testRunner{timeout: 3 * time.Second}
	start := time.Now()
	res := r.execCmd(dir, "sh", "-c", script, "_", pidFile, blockFIFO)
	elapsed := time.Since(start)

	if !res.timedOut {
		t.Fatalf("expected timeout, got exitCode=%d startErr=%v stderr=%q", res.exitCode, res.startErr, res.stderr)
	}
	if elapsed > 8*time.Second {
		t.Fatalf("execCmd took %v with a limit of 3s; it waited for the child", elapsed)
	}

	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("reading child pid file: %v", err)
	}
	if strings.TrimSpace(string(rawPID)) == "" {
		t.Fatal("child pid file is empty")
	}

	waitFIFONoReaders(t, blockFIFO, 5*time.Second)
}

// TestRunnerChildHoldsOutput checks that when the first process exits (with
// status 0, 1, or 101) and leaves a child holding stdout/stderr open,
// execCmdEnv kills the remaining process group after WaitDelay and checkExecOK
// (and checkRuntime for a stop) reports that a child held the output open
// rather than accepting the exit status or saying "failed to start".
func TestRunnerChildHoldsOutput(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("process-group test runs on macOS and Linux only")
	}

	cases := []struct {
		name     string
		exitCode int
		phase    string
		stderr   string
		stopHdr  *testHeader
	}{
		{
			name:     "exit_0",
			exitCode: 0,
			phase:    "run",
		},
		{
			name:     "exit_1",
			exitCode: 1,
			phase:    "compile",
			stderr:   "error[E3001] sample.chi:4:15: undefined name\n",
		},
		{
			name:     "exit_101",
			exitCode: 101,
			phase:    "run",
			stderr:   "stop[R0201] sample.chi:9:12: bounds\n",
			stopHdr:  &testHeader{kind: expectStop, code: "R0201", line: 9, column: 12},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "child.pid")
			blockFIFO := filepath.Join(dir, "block.fifo")
			if err := syscall.Mkfifo(blockFIFO, 0o600); err != nil {
				t.Fatalf("mkfifo: %v", err)
			}

			defer func() {
				if f, err := os.OpenFile(blockFIFO, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_, _ = f.Write([]byte("\n"))
					_ = f.Close()
				}
			}()

			script := fmt.Sprintf(`
sh -c 'trap "" HUP TERM INT; exec 3<>"$2"; echo $$ > "$1.tmp" && mv "$1.tmp" "$1"; read line <&3' _ "$1" "$2" &
while [ ! -f "$1" ]; do :; done
printf '%%s' "$3" >&2
exit %d
`, tc.exitCode)
			r := testRunner{timeout: 10 * time.Second, waitDelay: 300 * time.Millisecond}
			res := r.execCmd(dir, "sh", "-c", script, "_", pidFile, blockFIFO, tc.stderr)

			if res.timedOut {
				t.Fatalf("expected WaitDelay failure, not timeout")
			}
			err := r.checkExecOK(res, tc.exitCode, tc.phase, nil)
			if err == nil {
				t.Fatalf("expected error when child holds output open after command exits with %d", tc.exitCode)
			}
			if !strings.Contains(err.Error(), "child held the output open after the command ended") {
				t.Fatalf("unexpected error: %v", err)
			}
			if strings.Contains(err.Error(), "failed to start") {
				t.Fatalf("error must not say failed to start: %v", err)
			}
			if tc.stopHdr != nil {
				rtErr := r.checkRuntime(res, "sample.chi", *tc.stopHdr)
				if rtErr == nil || !strings.Contains(rtErr.Error(), "child held the output open after the command ended") {
					t.Fatalf("checkRuntime on stop with open pipe: got %v, want child held the output open error", rtErr)
				}
			}

			rawPID, readErr := os.ReadFile(pidFile)
			if readErr != nil || strings.TrimSpace(string(rawPID)) == "" {
				t.Fatalf("child pid file missing or empty: err=%v content=%q", readErr, string(rawPID))
			}

			waitFIFONoReaders(t, blockFIFO, 5*time.Second)
		})
	}
}

func makeFakeCC(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "fake-cc")
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestHelperProcess$ -- fake-cc \"$@\"\n",
		strings.ReplaceAll(self, "'", `'\''`))
	syscall.ForkLock.RLock()
	err = os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("writing fake cc: %v", err)
	}
	return bin
}

func TestSanitizeEnvAndRunner(t *testing.T) {
	for _, tc := range []struct {
		val     string
		want    sanitizeMode
		wantErr bool
	}{
		{"", sanitizeNone, false},
		{"0", sanitizeNone, false},
		{"1", sanitizeUBSan, false},
		{"address", sanitizeAddress, false},
		{"true", sanitizeNone, true},
		{"2", sanitizeNone, true},
		{"asan", sanitizeNone, true},
	} {
		t.Setenv("CHIDOLI_SANITIZE", tc.val)
		got, err := parseSanitizeEnv()
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Fatalf("CHIDOLI_SANITIZE=%q: got (%v, %v), want (%v, err=%v)", tc.val, got, err, tc.want, tc.wantErr)
		}
	}

	bin := makeFakeBin(t)
	cc := makeFakeCC(t)
	runSrc := []byte("// rule: 7.6\n// expect: run\nfn main() {}\n")
	runHdr, _ := parseTestHeader(runSrc)
	stopSrc := []byte("// rule: 6.12\n// expect: stop R0201 line 9 column 12\nfn main() {}\n")
	stopHdr, _ := parseTestHeader(stopSrc)
	ceSrc := []byte("// rule: 2.2\n// expect: compile-error E3001 line 4 column 15\nfn main() {}\n")
	ceHdr, _ := parseTestHeader(ceSrc)

	r := testRunner{kind: implCompiler, bin: bin, sanitize: sanitizeUBSan, env: append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_EXPECT_SANITIZE=1")}
	checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/07/sample.chi", runSrc, runHdr), "")

	rStop := testRunner{kind: implCompiler, bin: bin, sanitize: sanitizeUBSan, env: append(fakeEnv("0", "", "101", "", "stop[R0201] sample.chi:9:12: bounds\n"), "CHIDOLI_FAKE_EXPECT_SANITIZE=1")}
	checkErrSubstr(t, rStop.runTest(t.TempDir(), "v0.0.1/06/sample.chi", stopSrc, stopHdr), "")

	rCE := testRunner{kind: implCompiler, bin: bin, sanitize: sanitizeUBSan, env: append(fakeEnv("1", "error[E3001] sample.chi:4:15: block\n", "", "", ""), "CHIDOLI_FAKE_EXPECT_SANITIZE=0")}
	checkErrSubstr(t, rCE.runTest(t.TempDir(), "v0.0.1/02/sample.chi", ceSrc, ceHdr), "")

	asanEnv := append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_EXPECT_EMIT_C=1", "CHIDOLI_FAKE_EXPECT_ASAN_OPTS=1")
	rASan := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: asanEnv}
	checkErrSubstr(t, rASan.runTest(t.TempDir(), "v0.0.1/07/sample.chi", runSrc, runHdr), "")

	asanStopEnv := append(fakeEnv("0", "", "101", "", "stop[R0201] sample.chi:9:12: bounds\n"), "CHIDOLI_FAKE_EXPECT_EMIT_C=1", "CHIDOLI_FAKE_EXPECT_ASAN_OPTS=1")
	rASanStop := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: asanStopEnv}
	checkErrSubstr(t, rASanStop.runTest(t.TempDir(), "v0.0.1/06/sample.chi", stopSrc, stopHdr), "")

	rASanCE := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: append(fakeEnv("1", "error[E3001] sample.chi:4:15: block\n", "", "", ""), "CHIDOLI_FAKE_EXPECT_EMIT_C=0")}
	checkErrSubstr(t, rASanCE.runTest(t.TempDir(), "v0.0.1/02/sample.chi", ceSrc, ceHdr), "")

	asanReport := "==123==ERROR: AddressSanitizer: stack-buffer-overflow on address 0x1\nREAD of size 4 at 0x1\n    #0 0x2 in chdu_main\n"
	rASanFail := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: fakeEnv("0", "", "1", "", asanReport)}
	err := rASanFail.runTest(t.TempDir(), "v0.0.1/07/sample.chi", runSrc, runHdr)
	checkErrSubstr(t, err, "AddressSanitizer report")
	checkErrSubstr(t, err, "stack-buffer-overflow")
	checkErrSubstr(t, err, "READ of size 4")
}

func TestRunnerBuildStderr(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)
	cc := makeFakeCC(t)

	runSrc := []byte("// rule: 7.6\n// expect: run\n// stdout:\n// ok\n// end\nfn main() {}\n")
	runHdr, err := parseTestHeader(runSrc)
	if err != nil {
		t.Fatal(err)
	}
	stopSrc := []byte("// rule: 6.12\n// expect: stop R0201 line 9 column 12\nfn main() {}\n")
	stopHdr, err := parseTestHeader(stopSrc)
	if err != nil {
		t.Fatal(err)
	}

	const (
		warn1 = "sample.c:12:5: warning: unused variable 'x' [-Wunused-variable]\n"
		warn2 = "    int x = 0;\n"
	)

	cases := []struct {
		name        string
		sanitize    sanitizeMode
		src         []byte
		hdr         testHeader
		buildStderr string
		ccStderr    string
		runExit     string
		runOut      string
		runErr      string
		wantSubs    []string
	}{
		{
			name:     "plain/run_clean",
			sanitize: sanitizeNone, src: runSrc, hdr: runHdr,
			runExit: "0", runOut: "ok\n",
		},
		{
			name:     "plain/run_warning",
			sanitize: sanitizeNone, src: runSrc, hdr: runHdr,
			buildStderr: warn1 + warn2,
			runExit:     "0", runOut: "ok\n",
			wantSubs: []string{"sample.chi", "warning: unused variable", "int x = 0;"},
		},
		{
			name:     "plain/stop_clean",
			sanitize: sanitizeNone, src: stopSrc, hdr: stopHdr,
			runExit: "101", runErr: "stop[R0201] sample.chi:9:12: bounds\n",
		},
		{
			name:     "plain/stop_warning",
			sanitize: sanitizeNone, src: stopSrc, hdr: stopHdr,
			buildStderr: warn1 + warn2,
			runExit:     "101", runErr: "stop[R0201] sample.chi:9:12: bounds\n",
			wantSubs: []string{"sample.chi", "warning: unused variable", "int x = 0;"},
		},
		{
			name:     "ubsan/run_warning",
			sanitize: sanitizeUBSan, src: runSrc, hdr: runHdr,
			buildStderr: warn1,
			runExit:     "0", runOut: "ok\n",
			wantSubs: []string{"sample.chi", "warning: unused variable"},
		},
		{
			name:     "asan/run_clean",
			sanitize: sanitizeAddress, src: runSrc, hdr: runHdr,
			runExit: "0", runOut: "ok\n",
		},
		{
			name:     "asan/run_build_warning",
			sanitize: sanitizeAddress, src: runSrc, hdr: runHdr,
			buildStderr: warn1,
			runExit:     "0", runOut: "ok\n",
			wantSubs: []string{"sample.chi", "warning: unused variable"},
		},
		{
			name:     "asan/run_cc_warning",
			sanitize: sanitizeAddress, src: runSrc, hdr: runHdr,
			ccStderr: warn1 + warn2,
			runExit:  "0", runOut: "ok\n",
			wantSubs: []string{"sample.chi", "warning: unused variable", "int x = 0;"},
		},
		{
			name:     "asan/stop_cc_warning",
			sanitize: sanitizeAddress, src: stopSrc, hdr: stopHdr,
			ccStderr: warn1,
			runExit:  "101", runErr: "stop[R0201] sample.chi:9:12: bounds\n",
			wantSubs: []string{"sample.chi", "warning: unused variable"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := fakeEnv("0", tc.buildStderr, tc.runExit, tc.runOut, tc.runErr)
			if tc.ccStderr != "" {
				env = append(env, "CHIDOLI_FAKE_CC_STDERR="+tc.ccStderr)
			}
			r := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: tc.sanitize, env: env}
			err := r.runTest(t.TempDir(), "v0.0.1/06/sample.chi", tc.src, tc.hdr)
			if len(tc.wantSubs) == 0 {
				checkErrSubstr(t, err, "")
				return
			}
			for _, sub := range tc.wantSubs {
				checkErrSubstr(t, err, sub)
			}
		})
	}
}

func checkErrSubstr(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected error:\n%v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %v, want substring %q", err, want)
	}
}

// It changes suiteVersions, so it is not parallel.
func TestMissingConformanceHelpers(t *testing.T) {
	saved := suiteVersions
	prev, cur := "v0.8.0", "v0.9.0"
	suiteVersions = []string{prev, cur}
	defer func() { suiteVersions = saved }()
	all := []string{
		prev + "/06/old_listed.chi",
		prev + "/06/old_missing.chi",
		cur + "/02/err.chi",
		cur + "/06/run.chi",
		cur + "/06/stop.chi",
	}
	kinds := map[string]expectKind{
		prev + "/06/old_listed.chi":  expectRun,
		prev + "/06/old_missing.chi": expectRun,
		cur + "/02/err.chi":          expectCompileError,
		cur + "/06/run.chi":          expectRun,
		cur + "/06/stop.chi":         expectStop,
	}
	headerKind := func(p string) (expectKind, error) { return kinds[p], nil }

	// When the compiler lists a test of the current version, older versions are not required.
	requiredCur := map[string]bool{prev + "/06/old_listed.chi": true, cur + "/06/run.chi": true}
	compMissing, err := findMissingConformance(all, implCompiler, headerKind, requiredCur)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{cur + "/02/err.chi", cur + "/06/stop.chi"}; !reflect.DeepEqual(compMissing, want) {
		t.Fatalf("compiler missing (cur listed) = %v, want %v", compMissing, want)
	}

	// When the compiler lists only tests of an older version, missing entries of both
	// that version and the current version are reported.
	requiredPrev := map[string]bool{prev + "/06/old_listed.chi": true}
	prevMissing, err := findMissingConformance(all, implCompiler, headerKind, requiredPrev)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{prev + "/06/old_missing.chi", cur + "/02/err.chi", cur + "/06/run.chi", cur + "/06/stop.chi"}; !reflect.DeepEqual(prevMissing, want) {
		t.Fatalf("compiler missing (prev only) = %v, want %v", prevMissing, want)
	}

	// With an empty list, only the current version is reported.
	emptyMissing, err := findMissingConformance(all, implCompiler, headerKind, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{cur + "/02/err.chi", cur + "/06/run.chi", cur + "/06/stop.chi"}; !reflect.DeepEqual(emptyMissing, want) {
		t.Fatalf("compiler missing (empty) = %v, want %v", emptyMissing, want)
	}

	interpMissing, err := findMissingConformance(all, implInterp, headerKind, requiredCur)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{prev + "/06/old_missing.chi", cur + "/06/stop.chi"}; !reflect.DeepEqual(interpMissing, want) {
		t.Fatalf("interp missing = %v, want %v", interpMissing, want)
	}

	var buf bytes.Buffer
	if err := reportMissingConformance("compiler/conformance.txt", implCompiler, compMissing, false, &buf); err != nil {
		t.Fatalf("compiler without CHIDOLI_REQUIRE_ALL should not fail, got %v", err)
	}
	if !strings.Contains(buf.String(), cur+"/02/err.chi") || !strings.Contains(buf.String(), cur+"/06/stop.chi") {
		t.Fatalf("compiler missing output did not list missing entries: %q", buf.String())
	}

	if err := reportMissingConformance("compiler/conformance.txt", implCompiler, compMissing, true, &buf); err == nil {
		t.Fatal("compiler with CHIDOLI_REQUIRE_ALL=1 should fail when entries are missing")
	}

	if err := reportMissingConformance("interp/conformance.txt", implInterp, interpMissing, false, &buf); err == nil {
		t.Fatal("interpreter should fail when run/stop entries are missing")
	}
	if err := reportMissingConformance("interp/conformance.txt", implInterp, interpMissing, true, &buf); err == nil {
		t.Fatal("interpreter with CHIDOLI_REQUIRE_ALL=1 should fail when entries are missing")
	}

	if got := findMissingFmtPairs("v0.0.2/16/", []string{"b", "a"}, true); len(got) != 0 {
		t.Fatalf("listed fmt pairs should have no missing entries, got %v", got)
	}
	if got, want := findMissingFmtPairs("v0.0.2/16/", []string{"b", "a"}, false), []string{"v0.0.2/16/a", "v0.0.2/16/b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unlisted fmt pairs = %v, want %v", got, want)
	}

	pairsFor := func(string) ([]string, error) { return []string{"b", "a"}, nil }
	fmtCases := []struct {
		name     string
		required map[string]bool
		want     []string
	}{
		{"cur_listed_no_fmt", requiredCur, []string{cur + "/16/a", cur + "/16/b"}},
		{"cur_listed_with_fmt", map[string]bool{cur + "/06/run.chi": true, cur + "/16/": true}, nil},
		{"empty_list", map[string]bool{}, []string{cur + "/16/a", cur + "/16/b"}},
		{"prev_only_no_fmt", map[string]bool{prev + "/06/old_listed.chi": true}, []string{prev + "/16/a", prev + "/16/b", cur + "/16/a", cur + "/16/b"}},
		{"prev_only_with_prev_fmt", map[string]bool{prev + "/06/old_listed.chi": true, prev + "/16/": true}, []string{cur + "/16/a", cur + "/16/b"}},
	}
	for _, tc := range fmtCases {
		got, err := findMissingFmtVersions(all, tc.required, pairsFor)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: findMissingFmtVersions = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDiagnosticLineCountHelpers(t *testing.T) {
	t.Parallel()
	const optHelpPrefix = "error[E3001] a.chi:1:1:"
	if err := checkCompileErrorDiagnostic("error[E3001] a.chi:1:1: undefined name\n", optHelpPrefix, false); err != nil {
		t.Fatalf("single error line rejected when help is optional: %v", err)
	}
	if err := checkCompileErrorDiagnostic("error[E3001] a.chi:1:1: undefined name\nhelp: check spelling\n", optHelpPrefix, false); err != nil {
		t.Fatalf("error + help line rejected: %v", err)
	}
	const reqHelpPrefix = "error[E1006] a.chi:1:1:"
	if err := checkCompileErrorDiagnostic("error[E1006] a.chi:1:1: block comment\n", reqHelpPrefix, true); err == nil {
		t.Fatal("E1006 without required help line unexpectedly passed")
	}
	if err := checkCompileErrorDiagnostic("error[E1006] a.chi:1:1: block comment\nhelp: \n", reqHelpPrefix, true); err == nil {
		t.Fatal("empty help line unexpectedly passed")
	}
	if err := checkCompileErrorDiagnostic("error[E1006] a.chi:1:1: block comment\nhelp: use //\n", reqHelpPrefix, true); err != nil {
		t.Fatalf("E1006 with required help line rejected: %v", err)
	}
	for _, bad := range []string{
		"",
		"error[E3001] a.chi:1:1: no newline",
		"error[E3001] a.chi:1:1: first\nerror[E1005] a.chi:2:1: second\n",
		"error[E3001] a.chi:1:1: first\nhelp: one\nhelp: two\n",
		"error[E3001] a.chi:1:1: first\nnot a help line\n",
	} {
		if err := checkCompileErrorDiagnostic(bad, optHelpPrefix, false); err == nil {
			t.Errorf("checkCompileErrorDiagnostic(%q) unexpectedly passed", bad)
		}
	}
	// 13.1 and 13.2: a space and a message follow the anchor.
	for _, bad := range []string{
		"error[E3001] a.chi:1:1:\n", "error[E3001] a.chi:1:1: \n", "error[E3001] a.chi:1:1:undefined\n",
		"error[E3001] a.chi:1:1:\nhelp: check spelling\n",
	} {
		checkErrSubstr(t, checkCompileErrorDiagnostic(bad, optHelpPrefix, false), "no space and message")
		one := testHeader{errors: []expectedError{{code: "E3001", line: 1, column: 1}}}
		checkErrSubstr(t, checkCompileErrorDiagnostics(bad, "a.chi", one), "no space and message")
	}
	for _, bad := range []string{"stop[R0102] a.chi:2:13:\n", "stop[R0102] a.chi:2:13:  \n", "stop[R0102] a.chi:2:13:division\n"} {
		checkErrSubstr(t, checkStopDiagnostic(bad, "stop[R0102] a.chi:2:13:"), "no space and message")
	}

	const stopPrefix = "stop[R0102] a.chi:2:13:"
	if err := checkStopDiagnostic("stop[R0102] a.chi:2:13: division by zero\n", stopPrefix); err != nil {
		t.Fatalf("single stop line rejected: %v", err)
	}
	for _, bad := range []string{
		"",
		"stop[R0102] a.chi:2:13: no newline",
		"stop[R0102] a.chi:2:13: first\nstop[R0102] a.chi:2:13: second\n",
		"stop[R0102] a.chi:2:13: first\nextra\n",
	} {
		if err := checkStopDiagnostic(bad, stopPrefix); err == nil {
			t.Errorf("checkStopDiagnostic(%q) unexpectedly passed", bad)
		}
	}

	const layoutPrefix = "layout a.chi:2:"
	if err := checkSingleLayoutLine(execResult{stderr: "layout a.chi:2: not in canonical layout\n"}, layoutPrefix); err != nil {
		t.Fatalf("valid layout line rejected: %v", err)
	}
	for _, bad := range []string{
		"layout a.chi:2:\n",
		"layout a.chi:2: \n",
		"layout a.chi:2:   \n",
		"layout a.chi:2:\tmsg\n",
		"layout a.chi:2:msg\n",
	} {
		if err := checkSingleLayoutLine(execResult{stderr: bad}, layoutPrefix); err == nil {
			t.Errorf("checkSingleLayoutLine(%q) unexpectedly passed", bad)
		}
	}
}

func makeMultiErrorHeader(n int, tail string) string {
	var b strings.Builder
	b.WriteString("// rule: 17.1\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "// expect: compile-error E3001 line %d column 1\n", i+n+2)
	}
	b.WriteString(tail)
	b.WriteString("fn main() {}\n")
	return b.String()
}

func TestParseTestHeaderMultiError(t *testing.T) {
	t.Parallel()

	t.Run("valid_two_errors_same_line_increasing_col", func(t *testing.T) {
		t.Parallel()
		src := "// rule: 17.1\n" +
			"// expect: compile-error E3001 line 5 column 4\n" +
			"// expect: compile-error E4001 line 5 column 12\n" +
			"fn main() {}\n"
		hdr, issues := parseTestHeader([]byte(src))
		if len(issues) != 0 {
			t.Fatalf("unexpected issues: %v", issues)
		}
		want := []expectedError{
			{code: "E3001", line: 5, column: 4},
			{code: "E4001", line: 5, column: 12},
		}
		if hdr.kind != expectCompileError || !reflect.DeepEqual(hdr.errors, want) || hdr.moreErrors != 0 {
			t.Fatalf("got (kind=%v, errors=%v, more=%d), want (compile-error, %v, 0)", hdr.kind, hdr.errors, hdr.moreErrors, want)
		}
	})

	t.Run("valid_20_errors_with_more_errors", func(t *testing.T) {
		t.Parallel()
		src := makeMultiErrorHeader(20, "// more-errors: 3\n")
		hdr, issues := parseTestHeader([]byte(src))
		if len(issues) != 0 {
			t.Fatalf("unexpected issues: %v", issues)
		}
		if len(hdr.errors) != 20 || hdr.moreErrors != 3 {
			t.Fatalf("got (len=%d, more=%d), want (20, 3)", len(hdr.errors), hdr.moreErrors)
		}
	})

	t.Run("valid_20_errors_without_more_errors", func(t *testing.T) {
		t.Parallel()
		src := makeMultiErrorHeader(20, "")
		hdr, issues := parseTestHeader([]byte(src))
		if len(issues) != 0 {
			t.Fatalf("unexpected issues: %v", issues)
		}
		if len(hdr.errors) != 20 || hdr.moreErrors != 0 {
			t.Fatalf("got (len=%d, more=%d), want (20, 0)", len(hdr.errors), hdr.moreErrors)
		}
	})

	badCases := []struct {
		name string
		src  string
	}{
		{
			"more_errors_with_1_error",
			makeMultiErrorHeader(1, "// more-errors: 1\n"),
		},
		{
			"more_errors_with_19_errors",
			makeMultiErrorHeader(19, "// more-errors: 1\n"),
		},
		{
			"more_errors_with_21_errors",
			makeMultiErrorHeader(21, "// more-errors: 1\n"),
		},
		{
			"21_errors_without_more_errors",
			makeMultiErrorHeader(21, ""),
		},
		{
			"more_errors_zero",
			makeMultiErrorHeader(20, "// more-errors: 0\n"),
		},
		{
			"more_errors_negative",
			makeMultiErrorHeader(20, "// more-errors: -1\n"),
		},
		{
			"more_errors_non_numeric",
			makeMultiErrorHeader(20, "// more-errors: abc\n"),
		},
		{
			"more_errors_with_run",
			"// rule: 7.6\n// expect: run\n// more-errors: 1\nfn main() {}\n",
		},
		{
			"more_errors_with_stop",
			"// rule: 6.12\n// expect: stop R0201 line 4 column 5\n// more-errors: 1\nfn main() {}\n",
		},
		{
			"more_errors_after_stdout_block",
			"// rule: 7.6\n// expect: run\n// stdout:\n// 1\n// end\n// more-errors: 1\nfn main() {}\n",
		},
		{
			"compile_error_then_run",
			"// rule: 17.1\n// expect: compile-error E3001 line 4 column 5\n// expect: run\nfn main() {}\n",
		},
		{
			"compile_error_then_stop",
			"// rule: 17.1\n// expect: compile-error E3001 line 4 column 5\n// expect: stop R0201 line 5 column 5\nfn main() {}\n",
		},
		{
			"run_then_compile_error",
			"// rule: 7.6\n// expect: run\n// expect: compile-error E3001 line 4 column 5\nfn main() {}\n",
		},
		{
			"stop_then_compile_error",
			"// rule: 6.12\n// expect: stop R0201 line 4 column 5\n// expect: compile-error E3001 line 5 column 5\nfn main() {}\n",
		},
		{
			"run_after_stdout_block",
			"// rule: 7.6\n// expect: run\n// stdout:\n// 1\n// end\n// expect: compile-error E3001 line 7 column 5\nfn main() {}\n",
		},
		{
			"out_of_order_line",
			"// rule: 17.1\n// expect: compile-error E3001 line 8 column 1\n// expect: compile-error E4001 line 5 column 1\nfn main() {}\n",
		},
		{
			"out_of_order_column_same_line",
			"// rule: 17.1\n// expect: compile-error E3001 line 5 column 10\n// expect: compile-error E4001 line 5 column 4\nfn main() {}\n",
		},
		{
			"duplicate_line_and_column",
			"// rule: 17.1\n// expect: compile-error E3001 line 5 column 10\n// expect: compile-error E4001 line 5 column 10\nfn main() {}\n",
		},
		{
			"expect_after_more_errors",
			makeMultiErrorHeader(20, "// more-errors: 2\n// expect: compile-error E3001 line 99 column 1\n"),
		},
		{
			"duplicate_more_errors",
			makeMultiErrorHeader(20, "// more-errors: 2\n// more-errors: 3\n"),
		},
		{
			"stdout_with_multi_error",
			"// rule: 17.1\n// expect: compile-error E3001 line 4 column 5\n// expect: compile-error E4001 line 5 column 5\n// stdout:\n// 1\n// end\nfn main() {}\n",
		},
		{
			"stdout_after_blank_line_run",
			"// rule: 7.6\n// expect: run\n\n// stdout:\n// 1\n// end\nfn main() {}\n",
		},
		{
			"stdout_after_blank_line_stop",
			"// rule: 6.12\n// expect: stop R0201 line 7 column 5\n\n// stdout:\n// 1\n// end\nfn main() {}\n",
		},
		{
			"stdout_after_blank_line_compile_error",
			"// rule: 17.1\n// expect: compile-error E3001 line 7 column 5\n\n// stdout:\n// 1\n// end\nfn main() {}\n",
		},
		{
			"expect_after_blank_line_compile_error",
			"// rule: 17.1\n// expect: compile-error E3001 line 5 column 5\n\n// expect: compile-error E4001 line 6 column 5\nfn main() {}\n",
		},
		{
			"expect_after_blank_line_run",
			"// rule: 7.6\n// expect: run\n\n// expect: compile-error E3001 line 5 column 5\nfn main() {}\n",
		},
		{
			"more_errors_after_blank_line_compile_error",
			makeMultiErrorHeader(20, "\n// more-errors: 2\n"),
		},
		{
			"more_errors_after_blank_line_run",
			"// rule: 7.6\n// expect: run\n\n// more-errors: 1\nfn main() {}\n",
		},
		{
			"stdout_after_blank_and_comment_lines",
			"// rule: 7.6\n// expect: run\n\n// note\n   \n// stdout:\n// 1\n// end\nfn main() {}\n",
		},
	}
	for _, tc := range badCases {
		tc := tc
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, issues := parseTestHeader([]byte(tc.src))
			if len(issues) == 0 {
				t.Fatalf("expected header issue for %s, got none", tc.name)
			}
		})
	}
}

func TestCheckCompileErrorDiagnosticsMulti(t *testing.T) {
	t.Parallel()

	twoHdr := testHeader{
		kind: expectCompileError,
		errors: []expectedError{
			{code: "E3001", line: 4, column: 11},
			{code: "E4001", line: 7, column: 14},
		},
	}
	if err := checkCompileErrorDiagnostics(
		"error[E3001] a.chi:4:11: unknown\nerror[E4001] a.chi:7:14: mismatch\n",
		"a.chi", twoHdr,
	); err != nil {
		t.Fatalf("two errors without help rejected: %v", err)
	}
	if err := checkCompileErrorDiagnostics(
		"error[E3001] a.chi:4:11: unknown\nhelp: check name\nerror[E4001] a.chi:7:14: mismatch\nhelp: write 1.0\n",
		"a.chi", twoHdr,
	); err != nil {
		t.Fatalf("two errors with help rejected: %v", err)
	}

	// Build a 20-error header with more-errors: 2.
	var twentyHdr testHeader
	twentyHdr.kind = expectCompileError
	twentyHdr.moreErrors = 2
	var twentyStderr strings.Builder
	for i := 1; i <= 20; i++ {
		twentyHdr.errors = append(twentyHdr.errors, expectedError{code: "E3001", line: i + 25, column: 5})
		fmt.Fprintf(&twentyStderr, "error[E3001] a.chi:%d:5: unknown\n", i+25)
	}
	if err := checkCompileErrorDiagnostics(twentyStderr.String()+"more errors: 2\n", "a.chi", twentyHdr); err != nil {
		t.Fatalf("20 errors + more errors rejected: %v", err)
	}

	// Every failure case must fail.
	badMulti := []struct {
		name   string
		stderr string
		hdr    testHeader
	}{
		{"missing_second_error", "error[E3001] a.chi:4:11: unknown\n", twoHdr},
		{"extra_third_error", "error[E3001] a.chi:4:11: unknown\nerror[E4001] a.chi:7:14: mismatch\nerror[E3001] a.chi:9:1: extra\n", twoHdr},
		{"swapped_order", "error[E4001] a.chi:7:14: mismatch\nerror[E3001] a.chi:4:11: unknown\n", twoHdr},
		{"two_help_lines", "error[E3001] a.chi:4:11: unknown\nhelp: one\nhelp: two\nerror[E4001] a.chi:7:14: mismatch\n", twoHdr},
		{"empty_help_line", "error[E3001] a.chi:4:11: unknown\nhelp:   \nerror[E4001] a.chi:7:14: mismatch\n", twoHdr},
		{"help_before_first_error", "help: stray\nerror[E3001] a.chi:4:11: unknown\nerror[E4001] a.chi:7:14: mismatch\n", twoHdr},
		{"unexpected_more_errors", "error[E3001] a.chi:4:11: unknown\nerror[E4001] a.chi:7:14: mismatch\nmore errors: 1\n", twoHdr},
		{"missing_more_errors", twentyStderr.String(), twentyHdr},
		{"wrong_more_errors_count", twentyStderr.String() + "more errors: 3\n", twentyHdr},
		{"trailing_junk_on_more_errors", twentyStderr.String() + "more errors: 2!\n", twentyHdr},
		{"extra_line_after_more_errors", twentyStderr.String() + "more errors: 2\nhelp: extra\n", twentyHdr},
		{
			"missing_required_help_e2002", "error[E2002] a.chi:4:11: method syntax\n",
			testHeader{kind: expectCompileError, errors: []expectedError{{code: "E2002", line: 4, column: 11}}},
		},
		{
			"missing_required_help_in_second_error",
			"error[E3001] a.chi:4:11: unknown\nerror[E6001] a.chi:7:14: copy\n",
			testHeader{
				kind: expectCompileError,
				errors: []expectedError{
					{code: "E3001", line: 4, column: 11},
					{code: "E6001", line: 7, column: 14},
				},
			},
		},
	}
	for _, tc := range badMulti {
		tc := tc
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if err := checkCompileErrorDiagnostics(tc.stderr, "a.chi", tc.hdr); err == nil {
				t.Fatalf("checkCompileErrorDiagnostics unexpectedly passed for %s", tc.name)
			}
		})
	}
}

func TestRunnerMultiError(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)
	src := []byte("// rule: 17.1\n// expect: compile-error E3001 line 5 column 11\n// expect: compile-error E4001 line 8 column 14\nfn main() {}\n")
	hdr, issues := parseTestHeader(src)
	if len(issues) != 0 {
		t.Fatalf("parseTestHeader: %v", issues)
	}
	rPass := testRunner{
		kind: implCompiler, bin: bin,
		env: fakeEnv("1", "error[E3001] sample.chi:5:11: unknown\nerror[E4001] sample.chi:8:14: mismatch\n", "", "", ""),
	}
	checkErrSubstr(t, rPass.runTest(t.TempDir(), "v0.0.3/17/sample.chi", src, hdr), "")

	rFail := testRunner{
		kind: implCompiler, bin: bin,
		env: fakeEnv("1", "error[E3001] sample.chi:5:11: unknown\n", "", "", ""),
	}
	checkErrSubstr(t, rFail.runTest(t.TempDir(), "v0.0.3/17/sample.chi", src, hdr), "missing error 2")
}

func TestSkipChidoliLiteralOrComment(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		start   int
		wantEnd int
		wantOK  bool
	}{
		{"not_literal", "abc", 0, 0, false},
		{"single_slash", "/a", 0, 0, false},
		{"block_comment_not_skipped", "/*a*/", 0, 0, false},
		{"at_eof", "a", 1, 1, false},
		{"line_comment_eol", "// hi\nx", 0, 5, true},
		{"line_comment_eof", "// hi", 0, 5, true},
		{"string_closed", `"abc"x`, 0, 5, true},
		{"string_empty", `""x`, 0, 2, true},
		{"byte_closed", `'A'x`, 0, 3, true},
		{"byte_escaped_quote", `'\''x`, 0, 4, true},
		{"string_escaped_quote", `"\""x`, 0, 4, true},
		{"byte_escaped_backslash", `'\\'x`, 0, 4, true},
		{"string_escaped_backslash", `"\\"x`, 0, 4, true},
		{"byte_unclosed_eol", "'abc\nx", 0, 4, true},
		{"string_unclosed_eol", "\"abc\nx", 0, 4, true},
		{"byte_unclosed_escaped_eol", "'\\'\nx", 0, 3, true},
		{"string_unclosed_escaped_eol", "\"\\\"\nx", 0, 3, true},
		{"byte_unclosed_backslash_eol", "'a\\\nx", 0, 3, true},
		{"byte_unclosed_eof", "'abc", 0, 4, true},
		{"string_unclosed_eof", "\"abc", 0, 4, true},
		{"byte_unclosed_escaped_eof", "'\\'", 0, 3, true},
		{"byte_holds_double_quote", `'"'x`, 0, 3, true},
		{"string_holds_single_quote", `"'"x`, 0, 3, true},
		{"byte_holds_slashes", `'//'x`, 0, 4, true},
		{"nonzero_start", `let c = '"' + 1`, 8, 11, true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotEnd, gotOK := skipChidoliLiteralOrComment([]byte(tc.src), tc.start)
			if gotEnd != tc.wantEnd || gotOK != tc.wantOK {
				t.Fatalf("skipChidoliLiteralOrComment(%q, %d) = (%d, %v), want (%d, %v)",
					tc.src, tc.start, gotEnd, gotOK, tc.wantEnd, tc.wantOK)
			}
		})
	}
}

func TestDeclaresExtern(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		src  string
		want bool
	}{
		{"plain_program", "fn main() {}\n", false},
		{"in_comment", "// extern \"abs\" fn abs(x: i32) -> i32\nfn main() {}\n", false},
		{"in_string", "fn main() {\n    print(\"extern\")\n}\n", false},
		{"in_escaped_string", "fn main() {\n    print(\"\\\"extern\\\"\")\n}\n", false},
		{"after_double_quote_byte_lit", "fn f(x: u8, s: ref str) {}\n\nfn main() {\n    f('\"', \"extern\")\n}\n", false},
		{"as_identifier_prefix", "fn external() {}\nfn main() {\n    external()\n}\n", false},
		{"as_identifier_suffix", "fn my_extern() {}\nfn main() {\n    my_extern()\n}\n", false},
		{"actual_extern", "extern \"abs\" fn abs(x: i32) -> i32\nfn main() {}\n", true},
	} {
		tc := tc
		t.Run("scan/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if got := declaresExtern([]byte(tc.src)); got != tc.want {
				t.Fatalf("declaresExtern(%q) = %v, want %v", tc.src, got, tc.want)
			}
		})
	}

	bin := makeFakeBin(t)
	ceExternSrc := []byte("// rule: 4.8\n// expect: compile-error E3007 line 3 column 8\nextern \"\" fn f()\nfn main() {}\n")
	ceExternHdr, _ := parseTestHeader(ceExternSrc)

	rCE := testRunner{kind: implCompiler, bin: bin, env: fakeEnv("1", "error[E3007] ext_err.chi:3:8: bad C name\n", "", "", "")}
	checkErrSubstr(t, rCE.runTest(t.TempDir(), "v0.0.3/04/ext_err.chi", ceExternSrc, ceExternHdr), "")
}

func TestAnySectionTestListed(t *testing.T) {
	t.Parallel()
	all := []string{
		"v0.0.2/05/a.chi",
		"v0.0.2/05/b.chi",
		"v0.0.3/05/a.chi",
		"v0.0.3/05/new.chi",
		"v0.0.3/12/a.chi",
	}
	versions := []string{"v0.0.2", "v0.0.3"}

	cases := []struct {
		name     string
		required map[string]bool
		want     bool
	}{
		{"none", map[string]bool{}, false},
		{"other_section_only", map[string]bool{"v0.0.3/12/a.chi": true}, false},
		{"one_test", map[string]bool{"v0.0.3/05/a.chi": true}, true},
		{"all_but_new", map[string]bool{"v0.0.3/05/a.chi": true, "v0.0.2/05/a.chi": true, "v0.0.2/05/b.chi": true}, true},
		{"unknown_version", map[string]bool{"v0.0.1/05/a.chi": true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := anySectionTestListed(all, tc.required, versions, "05"); got != tc.want {
				t.Fatalf("anySectionTestListed = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAnyFmtSectionListed(t *testing.T) {
	t.Parallel()
	cur := currentVersion()
	if !anyFmtSectionListed(map[string]bool{fmtSectionEntryFor(cur): true}) {
		t.Error("current version 16/ does not satisfy anyFmtSectionListed")
	}
	if anyFmtSectionListed(map[string]bool{"check": true}) {
		t.Error("non-fmt entry satisfies anyFmtSectionListed")
	}
}

// TestRunnerCacheHome checks that the compiler gets the XDG_CACHE_HOME of this
// run (12.9), not the user's own.
func TestRunnerCacheHome(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "user"))
	if info, err := os.Stat(cacheHome); err != nil || !info.IsDir() {
		t.Fatalf("no directory for stored build results of this run: %q (%v)", cacheHome, err)
	}
	src := []byte("// rule: 7.6\n// expect: run\nfn main() {}\n")
	hdr, _ := parseTestHeader(src)
	r := testRunner{kind: implCompiler, bin: makeFakeBin(t), env: append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_EXPECT_CACHE="+cacheHome)}
	checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/07/sample.chi", src, hdr), "")
}

// TestASanCCFlags checks rule 14.9 (and 14.7, 11.8) C compiler flags for the
// AddressSanitizer build across target OS, architecture and compiler kind.
func TestASanCCFlags(t *testing.T) {
	t.Parallel()
	base := []string{
		"-std=c11", "-O2", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off",
		"-fno-optimize-sibling-calls", "-fno-finite-loops", "-fstack-usage",
		"-fsanitize=address",
	}
	join := func(extra ...string) []string {
		out := append([]string{}, base...)
		return append(out, extra...)
	}

	cases := []struct {
		name    string
		kind    ccKind
		goos    string
		goarch  string
		want    []string
		wantErr bool
	}{
		{
			name:   "darwin_arm64_clang",
			kind:   ccClang,
			goos:   "darwin",
			goarch: "arm64",
			want:   join("-mno-outline", "-mllvm", "-inline-threshold=25", "-mllvm", "-hotcoldsplit-threshold=1000000"),
		},
		{
			name:   "darwin_arm64_gcc",
			kind:   ccGCC,
			goos:   "darwin",
			goarch: "arm64",
			want:   join("-fno-partial-inlining", "-fno-ipa-icf"),
		},
		{
			name:   "darwin_amd64_clang",
			kind:   ccClang,
			goos:   "darwin",
			goarch: "amd64",
			want:   join("-mno-red-zone", "-mllvm", "-inline-threshold=25", "-mllvm", "-hotcoldsplit-threshold=1000000"),
		},
		{
			name:   "linux_amd64_clang",
			kind:   ccClang,
			goos:   "linux",
			goarch: "amd64",
			want:   join("-mno-red-zone", "-fstack-clash-protection", "-mllvm", "-inline-threshold=25", "-mllvm", "-hotcoldsplit-threshold=1000000"),
		},
		{
			name:   "linux_amd64_gcc",
			kind:   ccGCC,
			goos:   "linux",
			goarch: "amd64",
			want:   join("-mno-red-zone", "-fstack-clash-protection", "-fno-partial-inlining", "-fno-ipa-icf"),
		},
		{
			name:   "linux_arm64_clang",
			kind:   ccClang,
			goos:   "linux",
			goarch: "arm64",
			want:   join("-fstack-clash-protection", "-mno-outline", "-mllvm", "-inline-threshold=25", "-mllvm", "-hotcoldsplit-threshold=1000000"),
		},
		{
			name:   "linux_arm64_gcc",
			kind:   ccGCC,
			goos:   "linux",
			goarch: "arm64",
			want:   join("-fstack-clash-protection", "-fno-partial-inlining", "-fno-ipa-icf"),
		},
		{
			name:    "unknown_darwin_arm64",
			kind:    ccUnknown,
			goos:    "darwin",
			goarch:  "arm64",
			wantErr: true,
		},
		{
			name:    "unknown_linux_amd64",
			kind:    ccUnknown,
			goos:    "linux",
			goarch:  "amd64",
			wantErr: true,
		},
		{
			name:    "unknown_linux_arm64",
			kind:    ccUnknown,
			goos:    "linux",
			goarch:  "arm64",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := asanCCFlags(tc.kind, tc.goos, tc.goarch)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("asanCCFlags(%v, %s, %s) (rule 14.9) = %v, want error", tc.kind, tc.goos, tc.goarch, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("asanCCFlags(%v, %s, %s) (rule 14.9) unexpected error: %v", tc.kind, tc.goos, tc.goarch, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("asanCCFlags(%v, %s, %s) (rule 14.9):\n got: %v\nwant: %v", tc.kind, tc.goos, tc.goarch, got, tc.want)
			}
		})
	}
}

func TestASanCCKindDetection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		out  string
		want ccKind
	}{
		{
			name: "apple_clang_cc_or_gcc",
			out: "Apple clang version 16.0.0 (clang-1600.0.26.6)\n" +
				"Target: arm64-apple-darwin24.3.0\n" +
				"Thread model: posix\n" +
				"InstalledDir: /Library/Developer/CommandLineTools/usr/bin\n",
			want: ccClang,
		},
		{
			name: "ubuntu_clang",
			out: "Ubuntu clang version 18.1.3 (1ubuntu1)\n" +
				"Target: x86_64-pc-linux-gnu\n",
			want: ccClang,
		},
		{
			name: "plain_clang",
			out:  "clang version 19.1.7\n",
			want: ccClang,
		},
		{
			name: "linux_gcc",
			out: "gcc (Ubuntu 13.3.0-6ubuntu2~24.04) 13.3.0\n" +
				"Copyright (C) 2023 Free Software Foundation, Inc.\n" +
				"This is free software; see the source for copying conditions.\n",
			want: ccGCC,
		},
		{
			name: "debian_cc_gcc",
			out: "cc (Debian 12.2.0-14) 12.2.0\n" +
				"Copyright (C) 2022 Free Software Foundation, Inc.\n" +
				"This is free software; see the source for copying conditions.\n",
			want: ccGCC,
		},
		{
			name: "homebrew_gcc",
			out: "gcc-14 (Homebrew GCC 14.2.0_1) 14.2.0\n" +
				"Copyright (C) 2024 Free Software Foundation, Inc.\n",
			want: ccGCC,
		},
		{
			name: "wrapper_banner_clang",
			out: "[wrapper] using toolchain /usr/bin/clang\n" +
				"Debian clang version 16.0.6 (15~deb12u1)\n" +
				"Target: aarch64-unknown-linux-gnu\n",
			want: ccClang,
		},
		{
			name: "wrapper_banner_debian_cc_gcc",
			out: "wrapper: caching enabled\n" +
				"cc (Debian 12.2.0-14) 12.2.0\n" +
				"Copyright (C) 2022 Free Software Foundation, Inc.\n",
			want: ccGCC,
		},
		{
			name: "wrapper_banner_gcc_pointing_to_apple_clang",
			out: "wrapper: invoked as gcc\n" +
				"Apple clang version 16.0.0 (clang-1600.0.26.6)\n",
			want: ccClang,
		},
		{
			name: "unknown_compiler",
			out:  "tcc version 0.9.27 (x86_64 Linux)\n",
			want: ccUnknown,
		},
		{
			name: "empty_output",
			out:  "",
			want: ccUnknown,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseCCKind(tc.out); got != tc.want {
				t.Fatalf("parseCCKind(%q) = %v, want %v", tc.out, got, tc.want)
			}
		})
	}
}

func TestASanFakeCCAndCaching(t *testing.T) {
	t.Parallel()
	bin := makeFakeBin(t)
	runSrc := []byte("// rule: 7.6\n// expect: run\nfn main() {}\n")
	runHdr, _ := parseTestHeader(runSrc)

	t.Run("clang_kind_passes", func(t *testing.T) {
		t.Parallel()
		cc := makeFakeCC(t)
		env := append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_CC_KIND=clang")
		r := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: env}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.7/07/sample.chi", runSrc, runHdr), "")
	})

	t.Run("gcc_kind_passes", func(t *testing.T) {
		t.Parallel()
		cc := makeFakeCC(t)
		env := append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_CC_KIND=gcc")
		r := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: env}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.7/07/sample.chi", runSrc, runHdr), "")
	})

	t.Run("unknown_kind_fails", func(t *testing.T) {
		t.Parallel()
		cc := makeFakeCC(t)
		env := append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_CC_KIND=unknown")
		r := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: env}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.7/07/sample.chi", runSrc, runHdr), "unknown C compiler")
	})

	t.Run("version_command_failure_fails", func(t *testing.T) {
		t.Parallel()
		cc := makeFakeCC(t)
		env := append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_CC_KIND=fail")
		r := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: env}
		checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.7/07/sample.chi", runSrc, runHdr), "cc-version exited with 1")
	})

	t.Run("failure_is_not_kept", func(t *testing.T) {
		t.Parallel()
		cc := makeFakeCC(t)
		for _, step := range []struct{ kind, want string }{{"fail", "cc-version exited with 1"}, {"gcc", ""}} {
			env := append(fakeEnv("0", "", "0", "", ""), "CHIDOLI_FAKE_CC_KIND="+step.kind)
			r := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: env}
			checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.7/07/sample.chi", runSrc, runHdr), step.want)
		}
	})

	t.Run("fake_cc_refuses_missing_or_wrong_flags", func(t *testing.T) {
		t.Parallel()
		cc := makeFakeCC(t)
		dir := t.TempDir()
		cFile := filepath.Join(dir, "sample.c")
		if err := os.WriteFile(cFile, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		outFile := filepath.Join(dir, "sample.asan")

		clangFlags, err := asanCCFlags(ccClang, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			t.Fatal(err)
		}
		gccFlags, err := asanCCFlags(ccGCC, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			t.Fatal(err)
		}

		// The full list of 14.9, but for the flags of one kind of compiler.
		var commonFlags []string
		for _, flag := range gccFlags {
			if flag != "-fno-partial-inlining" && flag != "-fno-ipa-icf" {
				commonFlags = append(commonFlags, flag)
			}
		}
		badInvocations := []struct {
			name string
			kind string
			args []string
		}{
			{
				name: "clang_missing_compiler_flags",
				kind: "clang",
				args: append(append([]string{}, commonFlags...), cFile, "-o", outFile, "-pthread", "-lm"),
			},
			{
				name: "clang_given_gcc_flags",
				kind: "clang",
				args: append(append([]string{}, gccFlags...), cFile, "-o", outFile, "-pthread", "-lm"),
			},
			{
				name: "gcc_missing_compiler_flags",
				kind: "gcc",
				args: append(append([]string{}, commonFlags...), cFile, "-o", outFile, "-pthread", "-lm"),
			},
			{
				name: "gcc_given_clang_flags",
				kind: "gcc",
				args: append(append([]string{}, clangFlags...), cFile, "-o", outFile, "-pthread", "-lm"),
			},
		}

		for _, tc := range badInvocations {
			cmd := exec.Command(cc, tc.args...)
			cmd.Env = append(os.Environ(), "CHIDOLI_FAKE_HELPER=1", "CHIDOLI_FAKE_CC_KIND="+tc.kind)
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "unexpected cc args for "+tc.kind) {
				t.Fatalf("%s: fake-cc did not refuse args %v: %v (output: %s)", tc.name, tc.args, err, out)
			}
		}
	})

	t.Run("version_asked_at_most_once_per_path_in_parallel", func(t *testing.T) {
		t.Parallel()
		cc := makeFakeCC(t)
		logPath := filepath.Join(t.TempDir(), "version.log")
		env := append(fakeEnv("0", "", "0", "", ""),
			"CHIDOLI_FAKE_CC_KIND=gcc",
			"CHIDOLI_FAKE_CC_VERSION_LOG="+logPath,
		)
		r := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: env}

		const workers = 6
		var wg sync.WaitGroup
		errs := make([]error, workers)
		for i := range workers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				errs[idx] = r.runTest(t.TempDir(), "v0.0.7/07/sample.chi", runSrc, runHdr)
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("worker %d failed: %v", i, err)
			}
		}
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("reading version log: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 1 {
			t.Fatalf("--version called %d times for %s, want 1 (log: %q)", len(lines), cc, string(raw))
		}
	})
}

func TestRunnerOutputLate(t *testing.T) {
	t.Parallel()
	const ms = time.Millisecond
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// The first process ends after 100 ms.
	for _, tc := range []struct {
		name                   string
		ioEnd, delay, deadline time.Duration
		timedOut, waitExpired  bool
	}{
		{"in time, however late the runner looks", 300 * ms, 500 * ms, 1000 * ms, false, false},
		{"at the end of the delay", 600 * ms, 500 * ms, 1000 * ms, false, false},
		{"after the delay", 601 * ms, 500 * ms, 1000 * ms, false, true},
		{"after the delay and the deadline", 1001 * ms, 500 * ms, 1000 * ms, false, true},
		{"before the deadline", 249 * ms, 1000 * ms, 250 * ms, false, false},
		{"at the deadline", 250 * ms, 1000 * ms, 250 * ms, true, false},
		{"after the deadline and the delay", 2000 * ms, 1000 * ms, 250 * ms, true, false},
	} {
		// The pipes are closed and every limit has passed when the runner looks.
		ctx, cancel := context.WithDeadline(context.Background(), start.Add(tc.deadline))
		ioDone := make(chan struct{})
		close(ioDone)
		ioEnd := start.Add(tc.ioEnd)
		// Which of the ended waits is seen first is random, so look repeatedly.
		for range 20 {
			timedOut, waitExpired := waitOutput(ctx, ioDone, &ioEnd, start.Add(100*ms), tc.delay)
			if timedOut != tc.timedOut || waitExpired != tc.waitExpired {
				t.Errorf("%s: timed out %t, delay ended %t; want %t, %t", tc.name, timedOut, waitExpired, tc.timedOut, tc.waitExpired)
				break
			}
		}
		cancel()
	}

	// The pipes are still open when a limit ends.
	var ioEnd time.Time
	open := make(chan struct{})
	ctx, cancel := context.WithDeadline(context.Background(), start)
	defer cancel()
	if timedOut, waitExpired := waitOutput(ctx, open, &ioEnd, start, time.Hour); !timedOut || waitExpired {
		t.Errorf("open at the deadline: timed out %t, delay ended %t; want true, false", timedOut, waitExpired)
	}
	if timedOut, waitExpired := waitOutput(context.Background(), open, &ioEnd, start, ms); timedOut || !waitExpired {
		t.Errorf("open after the delay: timed out %t, delay ended %t; want false, true", timedOut, waitExpired)
	}
}

func TestRunnerGoTraceback(t *testing.T) {
	t.Setenv("GOTRACEBACK", "none")
	var r testRunner
	res := r.execCmd(t.TempDir(), "sh", "-c", `printf '%s' "$GOTRACEBACK"`)
	if err := r.checkExecOK(res, 0, "check GOTRACEBACK", nil); err != nil {
		t.Fatal(err)
	}
	if res.stdout != "single" {
		t.Fatalf("GOTRACEBACK = %q, want %q", res.stdout, "single")
	}
}

func TestRunnerExecOutputLimit(t *testing.T) {
	t.Parallel()
	r := testRunner{timeout: 5 * time.Second, waitDelay: time.Second, maxOutput: 16}

	// Exactly at the limit succeeds.
	okRes := r.execCmd(t.TempDir(), "sh", "-c", `printf '0123456789abcdef'`)
	if err := r.checkExecOK(okRes, 0, "at limit", nil); err != nil {
		t.Fatalf("at limit failed: %v", err)
	}
	if okRes.stdout != "0123456789abcdef" {
		t.Fatalf("stdout = %q, want 16 bytes", okRes.stdout)
	}

	// Going past the limit on stdout fails and names the limit.
	outRes := r.execCmd(t.TempDir(), "sh", "-c", `printf '0123456789abcdefX'`)
	if outRes.exitCode != -1 || outRes.startErr == nil || !strings.Contains(outRes.startErr.Error(), "16 bytes") {
		t.Fatalf("stdout over limit: got exitCode=%d startErr=%v, want failure naming 16 bytes", outRes.exitCode, outRes.startErr)
	}
	if outRes.timedOut {
		t.Fatalf("stdout over limit reported as timeout")
	}

	// Going past the limit on stderr fails and names the limit.
	errRes := r.execCmd(t.TempDir(), "sh", "-c", `printf '0123456789abcdefX' >&2`)
	if errRes.exitCode != -1 || errRes.startErr == nil || !strings.Contains(errRes.startErr.Error(), "16 bytes") {
		t.Fatalf("stderr over limit: got exitCode=%d startErr=%v, want failure naming 16 bytes", errRes.exitCode, errRes.startErr)
	}
	if errRes.timedOut {
		t.Fatalf("stderr over limit reported as timeout")
	}

	// A program that never stops printing is ended long before its time is over.
	for _, script := range []string{
		`while :; do echo 0123456789abcdef; done`,
		`while :; do echo 0123456789abcdef >&2; done`,
		`while :; do echo 0123456789abcdef; echo 0123456789abcdef >&2; done`,
	} {
		slow := testRunner{timeout: time.Minute, waitDelay: time.Second, maxOutput: 16}
		start := time.Now()
		res := slow.execCmd(t.TempDir(), "sh", "-c", script)
		if !errors.Is(res.startErr, errOutputLimit) || res.timedOut {
			t.Fatalf("%s: got startErr=%v timedOut=%v, want the output limit", script, res.startErr, res.timedOut)
		}
		if d := time.Since(start); d > 30*time.Second {
			t.Fatalf("%s: ended after %s, want an end at the limit", script, d)
		}
		if err := slow.checkExecOK(res, 0, "run", nil); err == nil || !strings.Contains(err.Error(), "run: output limit exceeded") {
			t.Fatalf("%s: message = %v", script, err)
		}
	}
}
