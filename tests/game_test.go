package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	// Expected output and frame count from spec/v0.1.0/appendix-h-game-sample.md.
	gameWantStdout = "4\n321\n50\n0\n27\n3458353707\n"
	gameWantFrames = 321
	gameNoScreen   = "4\nno screen\n"
)

var gameFuncNames = []string{
	"screen_open",
	"screen_draw",
	"screen_text",
	"screen_show",
	"screen_input",
	"screen_close",
}

func loadGameSample(t *testing.T) (files map[string]string, appHText string) {
	t.Helper()
	ver := currentVersion()
	appHPath := filepath.Join("..", "spec", ver, "appendix-h-game-sample.md")
	appIPath := filepath.Join("..", "spec", ver, "appendix-i-game-sample-screen.md")

	rawH, err := os.ReadFile(appHPath)
	if err != nil {
		t.Fatalf("reading %s: %v", appHPath, err)
	}
	appHText = string(rawH)

	hBlocks := extractMarkdownBlocks(t, appHPath)
	iBlocks := extractMarkdownBlocks(t, appIPath)
	files = map[string]string{
		"level.chi": hBlocks["level.chi"],
		"game.chi":  hBlocks["game.chi"],
		"draw.chi":  iBlocks["draw.chi"],
		"main.chi":  iBlocks["main.chi"],
		"screen.c":  iBlocks["screen.c"],
	}
	for _, name := range []string{"level.chi", "game.chi", "draw.chi", "main.chi", "screen.c"} {
		if files[name] == "" {
			t.Fatalf("missing code block for %s in %s / %s", name, appHPath, appIPath)
		}
	}
	return files, appHText
}

func checkPPMFrame(path string, data []byte) error {
	nl := bytes.IndexByte(data, '\n')
	if nl < 0 {
		return fmt.Errorf("%s: missing PPM header newline", path)
	}
	fields := strings.Fields(string(data[:nl]))
	if len(fields) != 4 || fields[0] != "P6" || fields[3] != "255" {
		return fmt.Errorf("%s: invalid PPM header %q", path, string(data[:nl]))
	}
	w, errW := strconv.Atoi(fields[1])
	h, errH := strconv.Atoi(fields[2])
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return fmt.Errorf("%s: invalid PPM dimensions %q", path, string(data[:nl]))
	}
	wantSize := (nl + 1) + w*h*3
	if len(data) != wantSize {
		return fmt.Errorf("%s: size %d does not match header %dx%d (want %d)", path, len(data), w, h, wantSize)
	}
	return nil
}

// TestGameSample tests the v0.1.0 game sample from Appendices H and I:
//   - extracts the five files by name, checks fmt --check and check --c-header prefix
//   - checks expected output numbers match the Appendix H prose
//   - builds and runs with --link screen.c, with --sanitize, and records/replays
//   - checks strict C11 at -O0/-O2/-O3 and C23 compatibility
//   - checks @noalloc marks and that injecting alloc_list into update fails with E5018
//   - checks screen_open returning NULL prints 4 and no screen
//   - checks CHIDOLI_FRAMES writes every tenth picture as a valid P6 PPM file
func TestGameSample(t *testing.T) {
	r, listed, recVer := setupCHeaderTest(t)
	files, appHText := loadGameSample(t)
	want := testHeader{kind: expectRun, stdout: gameWantStdout}

	stage := func(t *testing.T) (string, string, string) {
		t.Helper()
		dir := t.TempDir()
		for name, src := range files {
			writeCLIFile(t, filepath.Join(dir, name), src)
		}
		return dir, "main.chi", "screen.c"
	}

	t.Run("appendix_expected_numbers", func(t *testing.T) {
		t.Parallel()
		for _, line := range strings.Split(strings.TrimSuffix(gameWantStdout, "\n"), "\n") {
			if !strings.Contains(appHText, "`"+line+"`") {
				t.Errorf("Appendix H no longer names expected output %q", line)
			}
		}
		if !strings.Contains(appHText, "`no screen`") {
			t.Errorf("Appendix H no longer names %q", "no screen")
		}
	})

	dir, _, _ := stage(t)
	for _, name := range []string{"level.chi", "game.chi", "draw.chi", "main.chi"} {
		fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", name)
		checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", name))
	}

	hdrRes := r.execCmd(dir, r.bin, "check", "--c-header", "main.chi")
	checkCHeaderResult(t, r, listed, r.checkExecOK(hdrRes, 0, "check --c-header", nil))
	if hdrRes.stderr != "" {
		checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", hdrRes.stderr))
	}
	if !strings.HasSuffix(hdrRes.stdout, "#endif\n") {
		checkCHeaderResult(t, r, listed, fmt.Errorf("expected header to end with #endif\\n, got %q", hdrRes.stdout))
	}
	if !strings.HasPrefix(files["screen.c"], hdrRes.stdout) {
		checkCHeaderResult(t, r, listed, fmt.Errorf("Appendix I screen.c does not start with check --c-header output:\ngot:\n%s", hdrRes.stdout))
	}

	t.Run("build_run_and_record_replay", func(t *testing.T) {
		t.Parallel()
		gdir, _, _ := stage(t)

		exePath := filepath.Join(gdir, "game")
		buildRes := r.execCmd(gdir, r.bin, "build", "main.chi", "--link", "screen.c", "-o", exePath, "--virtual-clock")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(buildRes, "build --link", "main.chi"))
		runExeRes := r.execCmd(gdir, exePath)
		checkCHeaderResult(t, r, listed, r.checkRuntime(runExeRes, "main.chi", want))

		runSanRes := r.execCmd(gdir, r.bin, "run", "main.chi", "--link", "screen.c", "--virtual-clock", "--sanitize")
		checkCHeaderResult(t, r, listed, r.checkRuntime(runSanRes, "main.chi", want))

		if r.sanitize != sanitizeAddress {
			recRes := r.recordRun(gdir, "main.chi", "--link", "screen.c")
			checkCHeaderResult(t, r, listed, r.checkRuntime(recRes, "main.chi", want))
			for _, rp := range r.replayersFor(recVer) {
				repRes := r.replay(rp, gdir, "main.chi", recordName)
				if err := r.checkRuntime(repRes, "main.chi", want); err != nil {
					checkCHeaderResult(t, r, listed, fmt.Errorf("%s --replay: %w", rp.name, err))
				}
			}
		}
	})

	t.Run("strict_c11_opt_levels", func(t *testing.T) {
		t.Parallel()
		checkStrictC11OptLevels(t, r, listed, stage, want)
	})

	t.Run("c23_compatibility", func(t *testing.T) {
		t.Parallel()
		checkC23Compatibility(t, r, listed, stage, hdrRes.stdout, gameFuncNames, nil)
	})

	t.Run("noalloc_check", func(t *testing.T) {
		t.Parallel()
		if !strings.Contains(files["game.chi"], "@noalloc\npub fn update(") {
			t.Fatal("game.chi is missing @noalloc mark on pub fn update")
		}
		for _, mark := range []string{
			"@noalloc\nextern \"screen_draw\"",
			"@noalloc\nextern \"screen_text\"",
			"@noalloc\nextern \"screen_show\"",
			"@noalloc\npub fn frame(",
		} {
			if !strings.Contains(files["draw.chi"], mark) {
				t.Fatalf("draw.chi is missing %q", mark)
			}
		}

		gdir, _, _ := stage(t)
		okRes := r.execCmd(gdir, r.bin, "check", "main.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(okRes, 0, "check main.chi", nil))

		const (
			oldUpdate = "@noalloc\npub fn update(world: mut World, room: ref level.Room, input: Input, commands: mut List[Command]) {\n    clear(mut commands)\n"
			newUpdate = "@noalloc\npub fn update(world: mut World, room: ref level.Room, input: Input, commands: mut List[Command]) {\n    clear(mut commands)\n    arena tmp(64) {\n        var extra: List[i64] = alloc_list(mut tmp, 1)\n    }\n"
		)
		mutGame := strings.Replace(files["game.chi"], oldUpdate, newUpdate, 1)
		if mutGame == files["game.chi"] {
			t.Fatal("failed to locate update body in game.chi for E5018 mutation")
		}
		writeCLIFile(t, filepath.Join(gdir, "game.chi"), mutGame)
		badRes := r.execCmd(gdir, r.bin, "check", "main.chi")
		if err := r.checkExecOK(badRes, 1, "check mutated game.chi", nil); err != nil {
			checkCHeaderResult(t, r, listed, err)
		}
		if !strings.Contains(badRes.stderr, "E5018") {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected E5018 on stderr, got %q", badRes.stderr))
		}
	})

	t.Run("no_screen", func(t *testing.T) {
		t.Parallel()
		const (
			oldOpen = "    if (width <= 0 || height <= 0 || width > INT32_MAX / height) return NULL;\n"
			newOpen = "    (void)width; (void)height; return NULL;\n"
		)
		mutC := strings.Replace(files["screen.c"], oldOpen, newOpen, 1)
		if mutC == files["screen.c"] {
			t.Fatal("failed to locate screen_open guard line in screen.c")
		}
		gdir, _, _ := stage(t)
		writeCLIFile(t, filepath.Join(gdir, "screen.c"), mutC)
		res := r.execCmd(gdir, r.bin, "run", "main.chi", "--link", "screen.c", "--virtual-clock")
		checkCHeaderResult(t, r, listed, r.checkRuntime(res, "main.chi", testHeader{kind: expectRun, stdout: gameNoScreen}))
	})

	t.Run("frames_ppm", func(t *testing.T) {
		t.Parallel()
		gdir, _, _ := stage(t)
		exePath := filepath.Join(gdir, "game")
		buildRes := r.execCmd(gdir, r.bin, "build", "main.chi", "--link", "screen.c", "-o", exePath, "--virtual-clock")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(buildRes, "build --link", "main.chi"))

		framesDir := t.TempDir()
		runRes := r.execCmdEnv(gdir, []string{"CHIDOLI_FRAMES=" + framesDir}, exePath)
		checkCHeaderResult(t, r, listed, r.checkRuntime(runRes, "main.chi", want))

		entries, err := os.ReadDir(framesDir)
		if err != nil {
			t.Fatalf("reading frames dir: %v", err)
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		sort.Strings(names)

		wantCount := (gameWantFrames-1)/10 + 1
		if len(names) != wantCount {
			t.Fatalf("got %d frame files, want %d: %v", len(names), wantCount, names)
		}
		for i, name := range names {
			wantName := fmt.Sprintf("%04d.ppm", i*10)
			if name != wantName {
				t.Errorf("frame[%d]: got %q, want %q", i, name, wantName)
			}
			fullPath := filepath.Join(framesDir, name)
			data, err := os.ReadFile(fullPath)
			if err != nil {
				t.Fatalf("reading %s: %v", fullPath, err)
			}
			if err := checkPPMFrame(name, data); err != nil {
				t.Error(err)
			}
		}
	})
}
