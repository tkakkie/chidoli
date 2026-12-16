package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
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
		hasASan, hasC11 := false, false
		var outPath, cPath string
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "-fsanitize=address":
				hasASan = true
			case "-std=c11":
				hasC11 = true
			case "-o":
				if i+1 < len(args) {
					outPath = args[i+1]
					i++
				}
			default:
				if strings.HasSuffix(args[i], ".c") {
					cPath = args[i]
				}
			}
		}
		if !hasASan || !hasC11 || outPath == "" || cPath == "" {
			fmt.Fprintf(os.Stderr, "unexpected cc args: %v\n", args)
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

func TestAnyVersionSectionListed(t *testing.T) {
	t.Parallel()
	all := []string{
		"v0.0.1/12/a.chi",
		"v0.0.1/12/b.chi",
		"v0.0.2/12/a.chi",
		"v0.0.2/12/b.chi",
	}
	versions := []string{"v0.0.1", "v0.0.2"}

	cases := []struct {
		name     string
		required map[string]bool
		want     bool
	}{
		{"neither", map[string]bool{}, false},
		{"partial_v001", map[string]bool{"v0.0.1/12/a.chi": true}, false},
		{"partial_both", map[string]bool{"v0.0.1/12/a.chi": true, "v0.0.2/12/a.chi": true}, false},
		{"full_v001", map[string]bool{"v0.0.1/12/a.chi": true, "v0.0.1/12/b.chi": true}, true},
		{"full_v002", map[string]bool{"v0.0.2/12/a.chi": true, "v0.0.2/12/b.chi": true}, true},
		{
			"full_both",
			map[string]bool{
				"v0.0.1/12/a.chi": true, "v0.0.1/12/b.chi": true,
				"v0.0.2/12/a.chi": true, "v0.0.2/12/b.chi": true,
			},
			true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := anyVersionSectionListed(all, tc.required, versions, "12"); got != tc.want {
				t.Fatalf("anyVersionSectionListed = %v, want %v", got, tc.want)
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
		{"second_error_line", "1", "error[E3001] sample.chi:4:15: undefined name\nerror[E1005] sample.chi:5:1: semi\n", "expected 1 error line"},
		{"non_help_second_line", "1", "error[E3001] sample.chi:4:15: undefined name\ndetail\n", "expected 1 error line"},
		{"third_line_after_help", "1", "error[E3001] sample.chi:4:15: undefined name\nhelp: check spelling\nextra\n", "expected 1 error line"},
		{"wrong_exit_0", "0", "error[E3001] sample.chi:4:15: ok\n", "exited with 0, want 1"},
		{"wrong_exit_2", "2", "error[E3001] sample.chi:4:15: usage\n", "exited with 2, want 1"},
		{"wrong_code", "1", "error[E1005] sample.chi:4:15: wrong\n", "does not start with"},
		{"wrong_path", "1", "error[E3001] other.chi:4:15: wrong\n", "does not start with"},
		{"wrong_col", "1", "error[E3001] sample.chi:4:16: wrong\n", "does not start with"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner{kind: implCompiler, bin: bin, env: fakeEnv(tc.exit, tc.stderr, "", "", "")}
			checkErrSubstr(t, r.runTest(t.TempDir(), "v0.0.1/02/sample.chi", src, hdr), tc.wantErr)
		})
	}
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

func TestMissingConformanceHelpers(t *testing.T) {
	t.Parallel()
	all := []string{
		"v0.0.2/02/err.chi",
		"v0.0.2/06/run.chi",
		"v0.0.2/06/stop.chi",
	}
	kinds := map[string]expectKind{
		"v0.0.2/02/err.chi":  expectCompileError,
		"v0.0.2/06/run.chi":  expectRun,
		"v0.0.2/06/stop.chi": expectStop,
	}
	headerKind := func(p string) (expectKind, error) { return kinds[p], nil }
	required := map[string]bool{"v0.0.2/06/run.chi": true}

	compMissing, err := findMissingConformance(all, implCompiler, headerKind, required)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"v0.0.2/02/err.chi", "v0.0.2/06/stop.chi"}; !reflect.DeepEqual(compMissing, want) {
		t.Fatalf("compiler missing = %v, want %v", compMissing, want)
	}

	interpMissing, err := findMissingConformance(all, implInterp, headerKind, required)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"v0.0.2/06/stop.chi"}; !reflect.DeepEqual(interpMissing, want) {
		t.Fatalf("interp missing = %v, want %v", interpMissing, want)
	}

	var buf bytes.Buffer
	if err := reportMissingConformance("compiler/conformance.txt", implCompiler, compMissing, false, &buf); err != nil {
		t.Fatalf("compiler without CHIDOLI_REQUIRE_ALL should not fail, got %v", err)
	}
	if !strings.Contains(buf.String(), "v0.0.2/02/err.chi") || !strings.Contains(buf.String(), "v0.0.2/06/stop.chi") {
		t.Fatalf("compiler missing output did not list missing entries: %q", buf.String())
	}

	if err := reportMissingConformance("compiler/conformance.txt", implCompiler, compMissing, true, &buf); err == nil {
		t.Fatal("compiler with CHIDOLI_REQUIRE_ALL=1 should fail when entries are missing")
	}

	if err := reportMissingConformance("interp/conformance.txt", implInterp, interpMissing, false, &buf); err == nil {
		t.Fatal("interpreter should always fail when run/stop entries are missing")
	}

	if got := findMissingFmtPairs([]string{"b", "a"}, true); len(got) != 0 {
		t.Fatalf("listed fmt pairs should have no missing entries, got %v", got)
	}
	if got, want := findMissingFmtPairs([]string{"b", "a"}, false), []string{"v0.0.2/16/a", "v0.0.2/16/b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unlisted fmt pairs = %v, want %v", got, want)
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
}
