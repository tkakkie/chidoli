package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tkakkie/chidoli/bench/gen"
)

func TestTouchNextUniqueAcrossCalls(t *testing.T) {
	orig := []byte("package dummy\n")
	touchFile := filepath.Join(t.TempDir(), "dummy.go")
	if err := os.WriteFile(touchFile, orig, 0o644); err != nil {
		t.Fatal(err)
	}

	g := &goBuildCopy{
		touchFile: touchFile,
		origBytes: orig,
	}

	seen := map[string]int{}
	// Simulate two measureWarm calls with 1 warm-up + 1 timed run each.
	for call := 1; call <= 2; call++ {
		for step := 1; step <= 2; step++ {
			if err := g.touchNext(); err != nil {
				t.Fatalf("call %d step %d: touchNext: %v", call, step, err)
			}
			got, err := os.ReadFile(touchFile)
			if err != nil {
				t.Fatalf("call %d step %d: read touched file: %v", call, step, err)
			}
			if !bytes.HasPrefix(got, orig) {
				t.Fatalf("call %d step %d: touched file lost original prefix: %q", call, step, got)
			}
			key := string(got)
			if prev, dup := seen[key]; dup {
				t.Fatalf("call %d step %d: duplicate touched content (already seen at step #%d): %q", call, step, prev, key)
			}
			seen[key] = len(seen) + 1
		}
	}
}

func TestWorkloadsMeasureSamplesWithoutLinearity(t *testing.T) {
	ws := buildWorkloads()
	var appA, appB, appC, appD, appE, appF, appG, appH, mod10k, lanes1k, late *workload
	for _, w := range ws {
		switch w.name {
		case "Appendix A":
			appA = w
		case "Appendix B":
			appB = w
		case "Appendix C":
			appC = w
		case "Appendix D":
			appD = w
		case "Appendix E":
			appE = w
		case "Appendix F":
			appF = w
		case "Appendix G":
			appG = w
		case "Appendices H and I":
			appH = w
		case "Modules 10,000":
			mod10k = w
		case "Lanes 1,000":
			lanes1k = w
		case "LateError 10,000":
			late = w
		}
	}
	for _, tc := range []struct {
		name string
		w    *workload
	}{
		{"Appendix A", appA},
		{"Appendix B", appB},
		{"Appendix C", appC},
		{"Appendix D", appD},
		{"Appendix E", appE},
		{"Appendix F", appF},
		{"Appendix G", appG},
		{"Appendices H and I", appH},
		{"Modules 10,000", mod10k},
		{"Lanes 1,000", lanes1k},
	} {
		if tc.w == nil {
			t.Fatalf("%s workload missing", tc.name)
		}
		if !tc.w.measureC {
			t.Fatalf("%s must be measured for item 4 (measureC=true)", tc.name)
		}
		if tc.w.group != "" {
			t.Fatalf("%s must not be in a linearity group, got %q", tc.name, tc.w.group)
		}
	}
	if late == nil || late.measureC {
		t.Fatal("LateError workload must not be measured for item 4")
	}

	// Appendix F, Appendices H and I, and Modules 10,000 sum source bytes across all module files.
	for _, tc := range []struct {
		name  string
		w     *workload
		files []gen.File
	}{
		{"Appendix F", appF, gen.AppendixF()},
		{"Appendices H and I", appH, gen.AppendixH()},
		{"Modules 10,000", mod10k, gen.Modules(10000)},
	} {
		wantBytes := 0
		for _, f := range tc.files {
			wantBytes += len(f.Src)
		}
		if got := tc.w.srcBytes(); got != wantBytes || tc.w.stats.Bytes != wantBytes {
			t.Fatalf("%s: srcBytes=%d stats.Bytes=%d, want %d (all modules)", tc.name, got, tc.w.stats.Bytes, wantBytes)
		}
	}

	// Set linear netC for grouped workloads and an unusually small netC for
	// the samples: if one accidentally enters a linearity group
	// (as the smaller workload), its small denominator raises maxCLinearity well
	// above 1.0.
	for _, w := range ws {
		w.netC = w.srcBytes() * 20
	}
	appA.netC = appA.srcBytes()
	appB.netC = appB.srcBytes()
	appC.netC = appC.srcBytes()
	appD.netC = appD.srcBytes()
	appE.netC = appE.srcBytes()
	appF.netC = appF.srcBytes()
	appG.netC = appG.srcBytes()
	appH.netC = appH.srcBytes()
	mod10k.netC = mod10k.srcBytes()
	lanes1k.netC = lanes1k.srcBytes()
	if got, missed, undef := maxCLinearity(ws); missed || undef || got < 0.99 || got > 1.01 {
		t.Fatalf("maxCLinearity = %.3f (missed=%v undef=%v), want 1.000 (sample leaked into linearity)", got, missed, undef)
	}
}

func TestSetupGoBuildCopyCountsOnlyBuiltFiles(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// smallpkg is imported and has a tiny built file, a huge _test.go file,
	// and a huge file excluded by a build tag.
	write("compiler/smallpkg/a.go", "package smallpkg\nconst X = 1\n")
	write("compiler/smallpkg/a_test.go", "package smallpkg\n// "+strings.Repeat("x", 10000)+"\n")
	write("compiler/smallpkg/ignored.go", "//go:build ignore\n\npackage smallpkg\n// "+strings.Repeat("z", 10000)+"\n")
	// unusedpkg is larger than bigpkg, but nothing under ./compiler/cmd/chidoli imports it.
	write("compiler/unusedpkg/u.go", "package unusedpkg\nconst U = 1\n// "+strings.Repeat("u", 5000)+"\n")
	// bigpkg has two built Go files of different sizes; the larger one must be touched.
	write("compiler/bigpkg/a_small.go", "package bigpkg\nconst YSmall = 1\n")
	write("compiler/bigpkg/b.go", "package bigpkg\nconst Y = 2\n// "+strings.Repeat("y", 500)+"\n")
	write("compiler/cmd/chidoli/main.go", "package main\n\nimport (\n\t\"example.com/test/compiler/bigpkg\"\n\t\"example.com/test/compiler/smallpkg\"\n)\n\nfunc main() { _ = smallpkg.X + bigpkg.Y }\n")

	wantPkg := filepath.Join("compiler", "bigpkg")
	checkTouch := func(label string, got *goBuildCopy) {
		t.Helper()
		if got.pkgRel != wantPkg {
			t.Fatalf("%s chose %q, want %q (must choose only among deps of ./compiler/cmd/chidoli and ignore _test.go and excluded files)", label, got.pkgRel, wantPkg)
		}
		gotTouch, err := filepath.EvalSymlinks(got.touchFile)
		if err != nil {
			t.Fatalf("%s EvalSymlinks(%q): %v", label, got.touchFile, err)
		}
		wantTouch, err := filepath.EvalSymlinks(filepath.Join(got.dir, wantPkg, "b.go"))
		if err != nil {
			t.Fatalf("%s EvalSymlinks(wantTouch): %v", label, err)
		}
		if gotTouch != wantTouch {
			t.Fatalf("%s touchFile = %q, want %q", label, gotTouch, wantTouch)
		}
	}

	got, err := setupGoBuildCopy(repo, t.TempDir())
	if err != nil {
		t.Fatalf("setupGoBuildCopy: %v", err)
	}
	checkTouch("setupGoBuildCopy", got)

	// Build tags in GOFLAGS must agree with go list -deps: with -tags=notextra,
	// smallpkg/extra.go is excluded from the build, so bigpkg remains largest.
	write("compiler/smallpkg/extra.go", "//go:build !notextra\n\npackage smallpkg\n// "+strings.Repeat("e", 10000)+"\n")
	t.Setenv("GOFLAGS", "-tags=notextra")
	got, err = setupGoBuildCopy(repo, t.TempDir())
	if err != nil {
		t.Fatalf("setupGoBuildCopy with GOFLAGS: %v", err)
	}
	checkTouch("setupGoBuildCopy with GOFLAGS=-tags=notextra", got)
}

func TestSetupGoBuildCopyCopiesEmbeddedFiles(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rtContent := "/* " + strings.Repeat("r", 2000) + " */\nint chidoli_rt(void) { return 0; }\n"
	write("compiler/embedpkg/runtime/rt.c", rtContent)
	write("compiler/embedpkg/embed.go", "package embedpkg\n\nimport \"embed\"\n\n//go:embed runtime/*.c\nvar Runtime embed.FS\n")
	write("compiler/bigpkg/b.go", "package bigpkg\nconst Y = 2\n// "+strings.Repeat("y", 500)+"\n")
	write("compiler/cmd/chidoli/main.go", "package main\n\nimport (\n\t\"example.com/test/compiler/bigpkg\"\n\t\"example.com/test/compiler/embedpkg\"\n)\n\nfunc main() { _, _ = bigpkg.Y, embedpkg.Runtime }\n")

	got, err := setupGoBuildCopy(repo, t.TempDir())
	if err != nil {
		t.Fatalf("setupGoBuildCopy: %v", err)
	}
	copied, err := os.ReadFile(filepath.Join(got.dir, "compiler", "embedpkg", "runtime", "rt.c"))
	if err != nil {
		t.Fatalf("read copied embedded file: %v", err)
	}
	if string(copied) != rtContent {
		t.Fatalf("copied embedded file content mismatch: got %d bytes, want %d bytes", len(copied), len(rtContent))
	}
	wantPkg := filepath.Join("compiler", "bigpkg")
	if got.pkgRel != wantPkg {
		t.Fatalf("setupGoBuildCopy chose %q, want %q (embedded non-Go file must not affect package size)", got.pkgRel, wantPkg)
	}
}

// fakeCompiler writes a script that logs its arguments, one per line and a
// "---" after each call, to the file named by $FAKE_LOG, and creates non-empty
// outputs for -o (executable) and --emit-c (regular file).
func fakeCompiler(t *testing.T) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "chidoli")
	log = filepath.Join(dir, "args.log")
	script := "#!/bin/sh\nprev=\nfor a in \"$@\"; do\n    printf '%s\\n' \"$a\" >> \"$FAKE_LOG\"\n" +
		"    if [ \"$prev\" = -o ]; then printf '#!/bin/sh\\n' > \"$a\" && chmod +x \"$a\"; fi\n" +
		"    if [ \"$prev\" = --emit-c ]; then printf '/* c */\\n' > \"$a\"; fi\n    prev=$a\ndone\necho --- >> \"$FAKE_LOG\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_LOG", log)
	return bin, log
}

func loggedCalls(t *testing.T, log string) [][]string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	var cur []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == "---" {
			calls = append(calls, cur)
			cur = nil
			continue
		}
		cur = append(cur, line)
	}
	return calls
}

// TestBuildRunnersPassNoCache checks the arguments of every timed or
// measured build: each has --no-cache (15.7), a workload with a C file passes
// it with --link, and a multi-file workload writes all of its sibling modules.
func TestBuildRunnersPassNoCache(t *testing.T) {
	bin, log := fakeCompiler(t)
	dir := t.TempDir()
	plain, err := makeBuildRunner(bin, dir, []gen.File{{Name: "p.chi", Src: []byte("fn main() {}\n")}}, nil, "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	linked, err := makeBuildRunner(bin, dir, []gen.File{{Name: "appc.chi", Src: gen.AppendixC()}}, gen.AppendixCLink(), "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	appFDir := filepath.Join(dir, "appf")
	multi, err := makeBuildRunner(bin, appFDir, gen.AppendixF(), gen.AppendixFLink(), "level.c", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []func(int) (time.Duration, error){plain, linked, multi} {
		if _, err := fn(0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := measureBuildFile(bin, dir, "s.chi", []byte("fn main() {}\n"), 1, 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := emitCSize(bin, dir, []gen.File{{Name: "e.chi", Src: []byte("fn main() {}\n")}}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := emitCSize(bin, dir, []gen.File{{Name: "appc.chi", Src: gen.AppendixC()}}, gen.AppendixCLink(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := emitCSize(bin, appFDir, gen.AppendixF(), gen.AppendixFLink(), "level.c"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"build", "p.chi", "-o", "p.out", "--no-cache"},
		{"build", "appc.chi", "-o", "appc.out", "--no-cache", "--link", "appc_link.c"},
		{"build", "main.chi", "-o", "main.out", "--no-cache", "--link", "level.c"},
		{"build", "s.chi", "-o", "s.out", "--no-cache"}, // warm-up
		{"build", "s.chi", "-o", "s.out", "--no-cache"},
		{"build", "e.chi", "-o", "e.out", "--no-cache", "--emit-c", "e.c"},
		{"build", "appc.chi", "-o", "appc.out", "--no-cache", "--link", "appc_link.c", "--emit-c", "appc.c"},
		{"build", "main.chi", "-o", "main.out", "--no-cache", "--link", "level.c", "--emit-c", "main.c"},
	}
	if got := loggedCalls(t, log); !reflect.DeepEqual(got, want) {
		t.Fatalf("compiler calls:\n got %q\nwant %q", got, want)
	}
	link, err := os.ReadFile(filepath.Join(dir, "appc_link.c"))
	if err != nil || !bytes.Equal(link, gen.AppendixCLink()) {
		t.Fatalf("appc_link.c = %q, %v; want the C file of Appendix C", link, err)
	}
	for _, f := range gen.AppendixF() {
		got, err := os.ReadFile(filepath.Join(appFDir, f.Name))
		if err != nil || !bytes.Equal(got, f.Src) {
			t.Fatalf("appf/%s mismatch: err=%v", f.Name, err)
		}
	}
	appFLink, err := os.ReadFile(filepath.Join(appFDir, "level.c"))
	if err != nil || !bytes.Equal(appFLink, gen.AppendixFLink()) {
		t.Fatalf("appf/level.c mismatch: err=%v", err)
	}
}

// TestLateErrorRejectsEarlyLine checks 13.1, 13.3, and E3-10: the late-error
// measurement requires the injected error's line and column, rejecting both an
// early E4001 and a wrong column on the right line.
func TestLateErrorRejectsEarlyLine(t *testing.T) {
	var late *workload
	for _, w := range buildWorkloads() {
		if w.name == "LateError 10,000" {
			late = w
			break
		}
	}
	if late == nil {
		t.Fatal("LateError 10,000 workload missing")
	}
	wantLine := gen.LateErrorLine(late.files[0].Src)
	if wantLine <= 1 {
		t.Fatalf("LateErrorLine = %d, want > 1", wantLine)
	}
	if want := fmt.Sprintf("error[E4001] late10k.chi:%d:24:", wantLine); late.wantErr != want {
		t.Fatalf("wantErr = %q, want %q", late.wantErr, want)
	}
	// LateError(4) uses "    var total: i64 = true", where "true" starts at column 22.
	late4 := gen.LateError(4)
	if got, want := lateErrorPrefix("late4.chi", late4), fmt.Sprintf("error[E4001] late4.chi:%d:22:", gen.LateErrorLine(late4)); got != want {
		t.Fatalf("lateErrorPrefix(late4.chi) = %q, want %q", got, want)
	}
	writeFake := func(msg string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "chidoli")
		script := "#!/bin/sh\necho '" + msg + "' >&2\nexit 1\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	earlyBin := writeFake("error[E4001] late10k.chi:1:1: early")
	earlyFn, err := makeBuildRunner(earlyBin, t.TempDir(), late.files, late.link, late.linkFile, late.wantExit, late.wantErr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := earlyFn(0); err == nil {
		t.Fatal("early E4001 diagnostic on line 1 was accepted, want error")
	}
	wrongColBin := writeFake(fmt.Sprintf("error[E4001] late10k.chi:%d:5: wrong column", wantLine))
	wrongColFn, err := makeBuildRunner(wrongColBin, t.TempDir(), late.files, late.link, late.linkFile, late.wantExit, late.wantErr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongColFn(0); err == nil {
		t.Fatal("wrong column 5 on the right line was accepted, want error")
	}
	lateBin := writeFake(late.wantErr + " type mismatch")
	lateFn, err := makeBuildRunner(lateBin, t.TempDir(), late.files, late.link, late.linkFile, late.wantExit, late.wantErr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lateFn(0); err != nil {
		t.Fatalf("expected late E4001 diagnostic at %s to be accepted, got %v", late.wantErr, err)
	}
}

// TestCompileErrorForbidsCC checks D26 (2): items 2a and 2b pass a stand-in CC
// that leaves a marker and fail if the compiler invokes CC on a compile-error path.
func TestCompileErrorForbidsCC(t *testing.T) {
	t.Setenv("CC", "/usr/bin/true")
	lateSrc := gen.LateError(1000)
	cases := []struct {
		name    string
		file    string
		src     []byte
		wantErr string
	}{
		{"2a lexical error", "lex.chi", []byte(lexicalErrorSrc), "error[E1006] lex.chi:1:1:"},
		{"2b late error", "late.chi", lateSrc, lateErrorPrefix("late.chi", lateSrc)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			callsCC := filepath.Join(t.TempDir(), "chidoli")
			script := fmt.Sprintf("#!/bin/sh\n\"$CC\" --version >/dev/null 2>&1 || true\necho '%s err' >&2\nexit 1\n", tc.wantErr)
			if err := os.WriteFile(callsCC, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			fn, err := makeBuildRunner(callsCC, t.TempDir(), []gen.File{{Name: tc.file, Src: tc.src}}, nil, "", 1, tc.wantErr)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fn(0); err == nil {
				t.Fatalf("%s: compiler that called CC was accepted, want error", tc.name)
			}

			noCC := filepath.Join(t.TempDir(), "chidoli")
			okScript := fmt.Sprintf("#!/bin/sh\necho '%s err' >&2\nexit 1\n", tc.wantErr)
			if err := os.WriteFile(noCC, []byte(okScript), 0o755); err != nil {
				t.Fatal(err)
			}
			okFn, err := makeBuildRunner(noCC, t.TempDir(), []gen.File{{Name: tc.file, Src: tc.src}}, nil, "", 1, tc.wantErr)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := okFn(0); err != nil {
				t.Fatalf("%s: compiler that did not call CC failed: %v", tc.name, err)
			}
		})
	}
}

// TestCompileErrorForbidsOutput checks 12.2 and D26 (2): after a build that
// has to fail (2a or 2b), an output file at exePath is an error, including an
// empty file or a dangling symbolic link.
func TestCompileErrorForbidsOutput(t *testing.T) {
	lateSrc := gen.LateError(1000)
	cases := []struct {
		name    string
		file    string
		src     []byte
		wantErr string
	}{
		{"2a lexical error", "lex.chi", []byte(lexicalErrorSrc), "error[E1006] lex.chi:1:1:"},
		{"2b late error", "late.chi", lateSrc, lateErrorPrefix("late.chi", lateSrc)},
	}
	const parseOut = `out=
prev=
for a in "$@"; do
    if [ "$prev" = -o ]; then out=$a; fi
    prev=$a
done`
	for _, tc := range cases {
		for _, kind := range []struct {
			name string
			cmd  string
		}{
			{"empty file", `: > "$out"`},
			{"dangling symlink", `ln -s nonexistent "$out"`},
		} {
			t.Run(tc.name+"/"+kind.name, func(t *testing.T) {
				bin := filepath.Join(t.TempDir(), "chidoli")
				script := fmt.Sprintf("#!/bin/sh\n%s\n%s\necho '%s err' >&2\nexit 1\n", parseOut, kind.cmd, tc.wantErr)
				if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
				fn, err := makeBuildRunner(bin, t.TempDir(), []gen.File{{Name: tc.file, Src: tc.src}}, nil, "", 1, tc.wantErr)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := fn(0); err == nil {
					t.Fatalf("%s (%s): output left by failing build was accepted, want error", tc.name, kind.name)
				}
			})
		}
	}
}

// TestWorkloadBuildTargets checks which workloads are built and timed, under
// which item and target, and how each must exit, using literal D26 figures.
func TestWorkloadBuildTargets(t *testing.T) {
	if target1LinesPerSec != 200000 {
		t.Errorf("target1LinesPerSec = %d, want 200000", target1LinesPerSec)
	}
	if target2a != 20*time.Millisecond {
		t.Errorf("target2a = %v, want 20ms", target2a)
	}
	if target4Ratio != 25.0 {
		t.Errorf("target4Ratio = %v, want 25", target4Ratio)
	}
	if target4Linear != 1.2 {
		t.Errorf("target4Linear = %v, want 1.2", target4Linear)
	}
	if target5Warm != time.Second {
		t.Errorf("target5Warm = %v, want 1s", target5Warm)
	}

	type timed struct {
		label    string
		target   time.Duration
		wantExit int
		wantErr  string
		link     bool
		linkFile string
		files    int
	}
	want := map[string]timed{
		"LateError 10,000":   {"2b: 10,000-line late error", 100 * time.Millisecond, 1, lateErrorPrefix("late10k.chi", gen.LateError(10000)), false, "", 1},
		"Appendix A":         {"3: Build Appendix A", 0, 0, "", false, "", 1},
		"Appendix B":         {"3: Build Appendix B", 0, 0, "", false, "", 1},
		"Appendix C":         {"3: Build Appendix C", 0, 0, "", true, "", 1},
		"Appendix D":         {"3: Build Appendix D", 0, 0, "", false, "", 1},
		"Appendix E":         {"3: Build Appendix E", 0, 0, "", false, "", 1},
		"Appendix F":         {"3: Build Appendix F", 0, 0, "", true, "level.c", 3},
		"Appendix G":         {"3: Build Appendix G", 0, 0, "", false, "", 1},
		"Appendices H and I": {"3: Build Appendices H and I", 300 * time.Millisecond, 0, "", true, "screen.c", 4},
		"Program 1,000":      {"3: Build 1,000 lines", 500 * time.Millisecond, 0, "", false, "", 1},
		"Program 5,000":      {"3: Build 5,000 lines", 0, 0, "", false, "", 1},
		"Program 10,000":     {"3: Build 10,000 lines", 5 * time.Second, 0, "", false, "", 1},
		"LongFunction 300":   {"3: Build LongFunction 300", 0, 0, "", false, "", 1},
		"LongFunction 3,000": {"3: Build LongFunction 3,000", 0, 0, "", false, "", 1},
		"Modules 10,000":     {"3: Build Modules 10,000", 0, 0, "", true, "vault.c", 3},
		"Lanes 1,000":        {"3: Build Lanes 1,000", 0, 0, "", false, "", 1},
	}
	got := map[string]timed{}
	for _, w := range buildWorkloads() {
		if w.buildLabel == "" {
			if w.buildTarget != 0 || w.wantExit != 0 || w.wantErr != "" {
				t.Errorf("%s: no build label but target %v, exit %d, error %q", w.name, w.buildTarget, w.wantExit, w.wantErr)
			}
			continue
		}
		got[w.name] = timed{w.buildLabel, w.buildTarget, w.wantExit, w.wantErr, w.link != nil, w.linkFile, len(w.files)}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("timed builds:\n got %+v\nwant %+v", got, want)
	}
}

// TestBuiltWorkloads checks that the build loop of the report reaches every
// workload with a build label, including recorded-only builds that bind no
// target, and none without one.
func TestBuiltWorkloads(t *testing.T) {
	var got []string
	for _, w := range builtWorkloads(buildWorkloads()) {
		got = append(got, w.name)
	}
	want := []string{
		"LateError 10,000", "Appendix A", "Appendix B", "Appendix C", "Appendix D", "Appendix E", "Appendix F", "Appendix G", "Appendices H and I",
		"Program 1,000", "Program 5,000", "Program 10,000", "LongFunction 300", "LongFunction 3,000", "Modules 10,000", "Lanes 1,000",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("built workloads = %q, want %q", got, want)
	}

	// Selection follows the labels, not positions, and keeps the order given.
	ws := buildWorkloads()
	byName := map[string]*workload{}
	for _, w := range ws {
		byName[w.name] = w
	}
	order := []string{"Program 50,000", "Program 10,000", "Lanes 1,000", "Modules 10,000", "LongFunction 300", "Appendix B", "Program 5,000",
		"LateError 10,000", "LongFunction 3,000", "Appendices H and I", "Appendix G", "Appendix F", "Appendix E", "Appendix D", "Appendix C", "Program 1,000", "Appendix A"}
	if len(order) != len(ws) {
		t.Fatalf("%d workloads in the reordered list, want %d", len(order), len(ws))
	}
	reordered := make([]*workload, len(order))
	for i, name := range order {
		if reordered[i] = byName[name]; reordered[i] == nil {
			t.Fatalf("no workload %q", name)
		}
	}
	got = nil
	for _, w := range builtWorkloads(reordered) {
		got = append(got, w.name)
	}
	want = []string{"Program 10,000", "Lanes 1,000", "Modules 10,000", "LongFunction 300", "Appendix B", "Program 5,000",
		"LateError 10,000", "LongFunction 3,000", "Appendices H and I", "Appendix G", "Appendix F", "Appendix E", "Appendix D", "Appendix C", "Program 1,000", "Appendix A"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("built workloads of the reordered list = %q, want %q", got, want)
	}

	// Untimed workloads are skipped whether first, between or after timed ones.
	got = nil
	for _, w := range builtWorkloads([]*workload{byName["Program 50,000"], byName["Program 5,000"], byName["Program 50,000"], byName["LongFunction 300"], byName["Program 50,000"]}) {
		got = append(got, w.name)
	}
	want = []string{"Program 5,000", "LongFunction 300"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("built workloads with untimed around timed = %q, want %q", got, want)
	}
}

func TestCLinearityExactBoundary(t *testing.T) {
	smallSrc := make([]byte, 36535)
	largeSrc := make([]byte, 179853)
	exact := []*workload{
		{name: "small", group: "prog", files: []gen.File{{Name: "s.chi", Src: smallSrc}}, netC: 5 * len(smallSrc)},
		{name: "large", group: "prog", files: []gen.File{{Name: "l.chi", Src: largeSrc}}, netC: 6 * len(largeSrc)},
	}
	maxLin, over, undef := maxCLinearity(exact)
	if undef {
		t.Fatalf("exact 1.2 growth: unexpected undef=true")
	}
	if status, missed, _ := cLinearityOutcome(over, false); status != "pass" || missed {
		t.Fatalf("exact 1.2 growth (maxLin=%.17g): got status=%q missed=%v, want pass/false", maxLin, status, missed)
	}

	overLimit := []*workload{
		{name: "small", group: "prog", files: []gen.File{{Name: "s.chi", Src: smallSrc}}, netC: 5 * len(smallSrc)},
		{name: "large", group: "prog", files: []gen.File{{Name: "l.chi", Src: largeSrc}}, netC: 6*len(largeSrc) + 1},
	}
	maxLinOver, over2, undef2 := maxCLinearity(overLimit)
	if undef2 {
		t.Fatalf("one byte over 1.2: unexpected undef=true")
	}
	if status, missed, _ := cLinearityOutcome(over2, false); status != "miss" || !missed {
		t.Fatalf("one byte over 1.2 (maxLin=%.17g): got status=%q missed=%v, want miss/true", maxLinOver, status, missed)
	}

	zeroSmall := []*workload{
		{name: "small", group: "prog", files: []gen.File{{Name: "s.chi", Src: smallSrc}}, netC: 0},
		{name: "large", group: "prog", files: []gen.File{{Name: "l.chi", Src: largeSrc}}, netC: 100},
	}
	maxLinZero, overZero, undefZero := maxCLinearity(zeroSmall)
	if !overZero || !undefZero {
		t.Fatalf("zero small netC: got over=%v undef=%v, want true/true", overZero, undefZero)
	}
	if got := cLinearityDisplay(maxLinZero, undefZero); got != "undefined" {
		t.Fatalf("cLinearityDisplay(%.3f, true) = %q, want %q", maxLinZero, got, "undefined")
	}
}

func TestSummarizeDurationsPreservesFraction(t *testing.T) {
	s := summarizeDurations([]time.Duration{20_000_000, 20_000_001})
	if s.med != 20_000_000.5 {
		t.Fatalf("median of 20,000,000 ns and 20,000,001 ns = %v, want 20000000.5", s.med)
	}
	if s.iqr != 0.5 {
		t.Fatalf("iqr of 20,000,000 ns and 20,000,001 ns = %v, want 0.5", s.iqr)
	}
	if status, missed := judgeDuration(s, target2a, 1, 1); status != "miss" || !missed {
		t.Fatalf("judgeDuration(%+v, 20ms) = (%q, %v), want (miss, true)", s, status, missed)
	}
	if got := fmtDurNS(s.med); got != "20.0ms" {
		t.Fatalf("fmtDurNS(%v) = %q, want 20.0ms (rounded only for display)", s.med, got)
	}
}

// TestBuildOutputValidation checks 12.2, 12.3, D26 (3, 4): earlier outputs are
// removed before each measured run, and a successful run requires a new,
// non-empty executable and (for --emit-c) a non-empty regular C file.
func TestBuildOutputValidation(t *testing.T) {
	writeStandIn := func(t *testing.T, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "chidoli")
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	src := []gen.File{{Name: "p.chi", Src: []byte("fn main() {}\n")}}

	// Parses -o and --emit-c from args into $out and $cfile.
	const parseArgs = `out=
cfile=
prev=
for a in "$@"; do
    if [ "$prev" = -o ]; then out=$a; fi
    if [ "$prev" = --emit-c ]; then cfile=$a; fi
    prev=$a
done`

	noopBin := writeStandIn(t, "exit 0")
	emptyExeBin := writeStandIn(t, parseArgs+"\n: > \"$out\"\nchmod +x \"$out\"\n")
	nonExecBin := writeStandIn(t, parseArgs+"\nprintf 'x' > \"$out\"\nchmod 0644 \"$out\"\n")
	exeOnlyBin := writeStandIn(t, parseArgs+"\nprintf '#!/bin/sh\\n' > \"$out\"\nchmod +x \"$out\"\n")
	emptyCBin := writeStandIn(t, parseArgs+"\nprintf '#!/bin/sh\\n' > \"$out\"\nchmod +x \"$out\"\n: > \"$cfile\"\n")
	dirCBin := writeStandIn(t, parseArgs+"\nprintf '#!/bin/sh\\n' > \"$out\"\nchmod +x \"$out\"\nmkdir -p \"$cfile\"\n")
	goodBin := writeStandIn(t, parseArgs+"\nprintf '#!/bin/sh\\n' > \"$out\"\nchmod +x \"$out\"\nif [ -n \"$cfile\" ]; then printf 'int main(void){return 0;}\\n' > \"$cfile\"; fi\n")

	t.Run("build missing executable", func(t *testing.T) {
		fn, err := makeBuildRunner(noopBin, t.TempDir(), src, nil, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fn(0); err == nil {
			t.Fatal("missing executable was accepted, want error")
		}
	})

	t.Run("build empty executable", func(t *testing.T) {
		fn, err := makeBuildRunner(emptyExeBin, t.TempDir(), src, nil, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fn(0); err == nil {
			t.Fatal("empty executable was accepted, want error")
		}
	})

	t.Run("build non-executable output", func(t *testing.T) {
		fn, err := makeBuildRunner(nonExecBin, t.TempDir(), src, nil, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fn(0); err == nil {
			t.Fatal("non-executable output was accepted, want error")
		}
	})

	t.Run("build output not executable by owner (0645)", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can execute mode 0645")
		}
		otherExecBin := writeStandIn(t, parseArgs+"\nprintf '#!/bin/sh\\n' > \"$out\"\nchmod 0645 \"$out\"\n")
		fn, err := makeBuildRunner(otherExecBin, t.TempDir(), src, nil, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fn(0); err == nil {
			t.Fatal("mode 0645 output was accepted, want error")
		}
	})

	t.Run("build stale executable removed before run", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "p.out"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		fn, err := makeBuildRunner(noopBin, dir, src, nil, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fn(0); err == nil {
			t.Fatal("stale executable hid missing output, want error")
		}
	})

	t.Run("emit-c missing executable", func(t *testing.T) {
		cOnlyBin := writeStandIn(t, parseArgs+"\nprintf 'int main(void){return 0;}\\n' > \"$cfile\"\n")
		if _, err := emitCSize(cOnlyBin, t.TempDir(), src, nil, ""); err == nil {
			t.Fatal("emitCSize accepted missing executable, want error")
		}
	})

	t.Run("emit-c missing C file", func(t *testing.T) {
		if _, err := emitCSize(exeOnlyBin, t.TempDir(), src, nil, ""); err == nil {
			t.Fatal("emitCSize accepted missing C file, want error")
		}
	})

	t.Run("emit-c empty C file", func(t *testing.T) {
		if _, err := emitCSize(emptyCBin, t.TempDir(), src, nil, ""); err == nil {
			t.Fatal("emitCSize accepted empty C file, want error")
		}
	})

	t.Run("emit-c non-regular C file", func(t *testing.T) {
		if _, err := emitCSize(dirCBin, t.TempDir(), src, nil, ""); err == nil {
			t.Fatal("emitCSize accepted directory as C file, want error")
		}
	})

	t.Run("emit-c stale C file removed before run", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "p.c"), []byte("stale\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := emitCSize(exeOnlyBin, dir, src, nil, ""); err == nil {
			t.Fatal("stale C file hid missing --emit-c output, want error")
		}
	})

	t.Run("emit-c stale executable removed before run", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "p.out"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cOnlyBin := writeStandIn(t, parseArgs+"\nprintf 'int main(void){return 0;}\\n' > \"$cfile\"\n")
		if _, err := emitCSize(cOnlyBin, dir, src, nil, ""); err == nil {
			t.Fatal("stale executable hid missing -o output in emitCSize, want error")
		}
	})

	t.Run("build symlink executable", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "real.out")
		if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		symBin := writeStandIn(t, parseArgs+"\nln -s "+shellQuote(target)+" \"$out\"\n")
		fn, err := makeBuildRunner(symBin, t.TempDir(), src, nil, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fn(0); err == nil {
			t.Fatal("symlink executable was accepted, want error")
		}
	})

	t.Run("emit-c symlink C file", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "real.c")
		if err := os.WriteFile(target, []byte("int main(void){return 0;}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		symCBin := writeStandIn(t, parseArgs+"\nprintf '#!/bin/sh\\n' > \"$out\"\nchmod +x \"$out\"\nln -s "+shellQuote(target)+" \"$cfile\"\n")
		if _, err := emitCSize(symCBin, t.TempDir(), src, nil, ""); err == nil {
			t.Fatal("emitCSize accepted symlink C file, want error")
		}
	})

	t.Run("valid outputs succeed", func(t *testing.T) {
		dir := t.TempDir()
		fn, err := makeBuildRunner(goodBin, dir, src, nil, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fn(0); err != nil {
			t.Fatalf("makeBuildRunner with valid executable: %v", err)
		}
		sz, err := emitCSize(goodBin, dir, src, nil, "")
		if err != nil {
			t.Fatalf("emitCSize with valid outputs: %v", err)
		}
		if want := len("int main(void){return 0;}\n"); sz != want {
			t.Fatalf("emitCSize = %d, want %d", sz, want)
		}
	})
}
