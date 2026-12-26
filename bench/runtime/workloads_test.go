package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/bench/benchutil"
)

func compileC(t *testing.T, dir, name string, src []byte, objects ...string) string {
	t.Helper()
	srcPath := filepath.Join(dir, name+".c")
	binPath := filepath.Join(dir, name)
	if err := os.WriteFile(srcPath, src, 0o644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-I", dir}, cFlags...)
	args = append(args, "-o", binPath, srcPath)
	args = append(args, objects...)
	if out, err := exec.Command(benchutil.CCompiler(), args...).CombinedOutput(); err != nil {
		t.Fatalf("compile %s: %v\n%s", name, err, out)
	}
	return binPath
}

func runCExitCode(t *testing.T, bin string) int {
	t.Helper()
	cmd := exec.Command(bin)
	err := cmd.Run()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	t.Fatalf("run %s: %v", filepath.Base(bin), err)
	return -1
}

func runCChecksum(t *testing.T, dir, name string, src []byte, wantFrames int, objects ...string) string {
	t.Helper()
	bin := compileC(t, dir, name, src, objects...)
	_, sum, _, err := runBinary(bin, wantFrames)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func readPatchedWorkloadC(t *testing.T, file string, count, warmup, measured int) []byte {
	t.Helper()
	raw, err := workloadFS.ReadFile("workloads/" + file)
	if err != nil {
		t.Fatal(err)
	}
	src, err := patchSource(raw, true, count, warmup, measured)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// TestCheckedCBudgetBoundaries checks rules 11.3 and 11.4 for every timed
// helper in the checked C baselines: the budget check must pass when the
// remaining budget equals the helper's exact rule-11.3 cost and stop with
// exit code 101 when one byte less remains.
func TestCheckedCBudgetBoundaries(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}

	t.Run("particles_columns/step_one", func(t *testing.T) {
		// Rule 11.3: step_one = 312 bytes.
		const wantCost = 312
		patched := readPatchedWorkloadC(t, "particles_columns_checked.c", 16, 0, 1)
		incPath := filepath.Join(dir, "pc_inc.c")
		if err := os.WriteFile(incPath, patched, 0o644); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				driver := fmt.Sprintf(`#define main old_main
#include %q
#undef main

_Static_assert(COST_MAIN == 1232 + 16 * MEASURED_FRAMES, "COST_MAIN");
_Static_assert(COST_STEP_COLUMNS == 680, "COST_STEP_COLUMNS");
_Static_assert(COST_STEP_ONE == 312, "COST_STEP_ONE");

int main(void) {
    unsigned char *buf = (unsigned char *)calloc(1u, 1024u);
    if (buf == NULL) return 2;
    Arena a = {buf, 1024, 0};
    ParticleCols ps = alloc_zeroed_particles(&a, 16);
    chd_used = CHD_BUDGET - %d;
    step_columns(ps, 1.0f);
    if (chd_used != CHD_BUDGET - %d) return 3;
    free(buf);
    return 0;
}
`, incPath, tc.avail, tc.avail)
				bin := compileC(t, dir, "step_one_"+tc.name, []byte(driver))
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})

	t.Run("particles_columns/step_columns", func(t *testing.T) {
		// Rule 11.3: step_columns = 680 bytes. COUNT=4 gives tail=0 so
		// step_one is not called, isolating step_columns's own check.
		const wantCost = 680
		base := readPatchedWorkloadC(t, "particles_columns_checked.c", 4, 0, 1)
		const target = "    chd_used = COST_MAIN;\n"
		if !bytes.Contains(base, []byte(target)) {
			t.Fatalf("particles_columns_checked.c: %q not found", target)
		}
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := bytes.Replace(base, []byte(target),
					[]byte(fmt.Sprintf("    chd_used = CHD_BUDGET - %d;\n", tc.avail)), 1)
				bin := compileC(t, dir, "step_columns_"+tc.name, src)
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})

	t.Run("handles/lookup_pass", func(t *testing.T) {
		// Rule 11.3: lookup_pass = 668 bytes.
		const wantCost = 668
		base := readPatchedWorkloadC(t, "handles_checked.c", 16, 0, 1)
		base = append(base, []byte(`
_Static_assert(COST_MAIN == 2269 + 16 * MEASURED_FRAMES, "COST_MAIN");
_Static_assert(COST_LOOKUP_PASS == 668, "COST_LOOKUP_PASS");
`)...)
		const target = "    chd_used = COST_MAIN;\n"
		if !bytes.Contains(base, []byte(target)) {
			t.Fatalf("handles_checked.c: %q not found", target)
		}
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := bytes.Replace(base, []byte(target),
					[]byte(fmt.Sprintf("    chd_used = CHD_BUDGET - %d;\n", tc.avail)), 1)
				bin := compileC(t, dir, "lookup_pass_"+tc.name, src)
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})

	t.Run("slices/axpy", func(t *testing.T) {
		// Rule 11.3: axpy = 344 bytes. Return right after axpy so smooth3
		// (453 bytes) does not run and mask axpy's smaller boundary.
		const wantCost = 344
		base := readPatchedWorkloadC(t, "slices_checked.c", 16, 0, 1)
		base = append(base, []byte(`
_Static_assert(COST_MAIN == 998 + 16 * MEASURED_FRAMES, "COST_MAIN");
_Static_assert(COST_AXPY == 344, "COST_AXPY");
_Static_assert(COST_SMOOTH3 == 453, "COST_SMOOTH3");
`)...)
		const targetUsed = "    chd_used = COST_MAIN;\n"
		const targetAfterAxpy = "        chd_used -= COST_AXPY;\n"
		if !bytes.Contains(base, []byte(targetUsed)) || !bytes.Contains(base, []byte(targetAfterAxpy)) {
			t.Fatal("slices_checked.c: expected markers not found")
		}
		base = bytes.Replace(base, []byte(targetAfterAxpy),
			[]byte(targetAfterAxpy+"        free(buf); return NULL;\n"), 1)
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := bytes.Replace(base, []byte(targetUsed),
					[]byte(fmt.Sprintf("    chd_used = CHD_BUDGET - %d;\n", tc.avail)), 1)
				bin := compileC(t, dir, "axpy_"+tc.name, src)
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})

	t.Run("slices/smooth3", func(t *testing.T) {
		// Rule 11.3: smooth3 = 453 bytes. axpy (344 bytes) passes first and
		// restores chd_used, so smooth3 is tested at its exact boundary.
		const wantCost = 453
		base := readPatchedWorkloadC(t, "slices_checked.c", 16, 0, 1)
		const targetUsed = "    chd_used = COST_MAIN;\n"
		if !bytes.Contains(base, []byte(targetUsed)) {
			t.Fatalf("slices_checked.c: %q not found", targetUsed)
		}
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := bytes.Replace(base, []byte(targetUsed),
					[]byte(fmt.Sprintf("    chd_used = CHD_BUDGET - %d;\n", tc.avail)), 1)
				bin := compileC(t, dir, "smooth3_"+tc.name, src)
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})

	t.Run("particles_lanes/advance_axis", func(t *testing.T) {
		// Rule 11.3: advance_axis = 1075 bytes. Return right after the first
		// advance_axis call so bounce_lanes (3225 bytes) does not mask it.
		const wantCost = 1075
		base := readPatchedWorkloadC(t, "particles_lanes_checked.c", 16, 0, 1)
		base = append(base, []byte(`
_Static_assert(COST_MAIN == 1362 + 16 * MEASURED_FRAMES, "COST_MAIN");
_Static_assert(COST_ADVANCE_AXIS == 1075, "COST_ADVANCE_AXIS");
_Static_assert(COST_BOUNCE_LANES == 3225, "COST_BOUNCE_LANES");
`)...)
		const targetUsed = "    chd_used = COST_MAIN;\n"
		const targetAfter = "        chd_used -= COST_ADVANCE_AXIS;\n"
		if !bytes.Contains(base, []byte(targetUsed)) || !bytes.Contains(base, []byte(targetAfter)) {
			t.Fatal("particles_lanes_checked.c: expected markers not found")
		}
		base = bytes.Replace(base, []byte(targetAfter),
			[]byte(targetAfter+"        free(buf); return NULL;\n"), 1)
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := bytes.Replace(base, []byte(targetUsed),
					[]byte(fmt.Sprintf("    chd_used = CHD_BUDGET - %d;\n", tc.avail)), 1)
				bin := compileC(t, dir, "advance_axis_"+tc.name, src)
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})

	t.Run("particles_lanes/advance_axis_second", func(t *testing.T) {
		// Rule 11.3: advance_axis = 1075 bytes. Set the remaining budget right
		// before the second advance_axis check and return right after that call.
		const wantCost = 1075
		base := readPatchedWorkloadC(t, "particles_lanes_checked.c", 16, 0, 1)
		const targetBefore = "        advance_axis(xs, vxs, dt);\n        chd_used -= COST_ADVANCE_AXIS;\n"
		const targetAfter = "        advance_axis(ys, vys, dt);\n        chd_used -= COST_ADVANCE_AXIS;\n"
		if !bytes.Contains(base, []byte(targetBefore)) || !bytes.Contains(base, []byte(targetAfter)) {
			t.Fatal("particles_lanes_checked.c: expected markers not found")
		}
		base = bytes.Replace(base, []byte(targetAfter),
			[]byte(targetAfter+"        free(buf); return NULL;\n"), 1)
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := bytes.Replace(base, []byte(targetBefore),
					[]byte(targetBefore+fmt.Sprintf("        chd_used = CHD_BUDGET - %d;\n", tc.avail)), 1)
				bin := compileC(t, dir, "advance_axis_second_"+tc.name, src)
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})

	t.Run("particles_lanes/bounce_lanes", func(t *testing.T) {
		// Rule 11.3: bounce_lanes = 3225 bytes. advance_axis (1075 bytes)
		// passes first and restores chd_used, so bounce_lanes is tested at
		// its exact boundary.
		const wantCost = 3225
		base := readPatchedWorkloadC(t, "particles_lanes_checked.c", 16, 0, 1)
		const targetUsed = "    chd_used = COST_MAIN;\n"
		if !bytes.Contains(base, []byte(targetUsed)) {
			t.Fatalf("particles_lanes_checked.c: %q not found", targetUsed)
		}
		for _, tc := range []struct {
			name     string
			avail    int64
			wantExit int
		}{
			{"exact", wantCost, 0},
			{"one_short", wantCost - 1, 101},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := bytes.Replace(base, []byte(targetUsed),
					[]byte(fmt.Sprintf("    chd_used = CHD_BUDGET - %d;\n", tc.avail)), 1)
				bin := compileC(t, dir, "bounce_lanes_"+tc.name, src)
				if got := runCExitCode(t, bin); got != tc.wantExit {
					t.Fatalf("avail=%d: exit code = %d, want %d", tc.avail, got, tc.wantExit)
				}
			})
		}
	})
}

// TestParticlesColumnsDetectsColumnCorruption checks E3-4 (rules 21.3, 21.8):
// corrupting mass, kind, or tag during whole-element assignment must fail.
func TestParticlesColumnsDetectsColumnCorruption(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "particles_columns_checked.c", 64, 2, 5)
	if got := runCExitCode(t, compileC(t, dir, "pc_ok", base)); got != 0 {
		t.Fatalf("unmutated particles_columns_checked exited %d, want 0", got)
	}
	for _, tc := range []struct {
		name string
		old  string
		mut  string
	}{
		{"mass", "        mass_c[w] = p.mass;\n", "        mass_c[w] = 0.0f;\n"},
		{"kind", "        kind_c[w] = p.kind;\n", "        kind_c[w] = 99;\n"},
		{"tag", "        tag_c[w] = p.tag;\n", "        tag_c[w] = -1;\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !bytes.Contains(base, []byte(tc.old)) {
				t.Fatalf("particles_columns_checked.c: %q not found", tc.old)
			}
			mutSrc := bytes.Replace(base, []byte(tc.old), []byte(tc.mut), 1)
			bin := compileC(t, dir, "pc_mut_"+tc.name, mutSrc)
			if got := runCExitCode(t, bin); got != 101 {
				t.Fatalf("corrupted %s exited %d, want 101", tc.name, got)
			}
		})
	}
}

// TestSpawnUsesRemovedPositions checks E3-6 (rules 7.3, 20.1): skipping
// position updates on earlier frames must change the checksum.
func TestSpawnUsesRemovedPositions(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "spawn_checked.c", 64, 2, 5)
	const oldX = "            pool.rows[chk_idx(i, (int64_t)pool.len)].x += pool.rows[chk_idx(i, (int64_t)pool.len)].vx * dt;\n"
	const oldY = "            pool.rows[chk_idx(i, (int64_t)pool.len)].y += pool.rows[chk_idx(i, (int64_t)pool.len)].vy * dt;\n"
	if !bytes.Contains(base, []byte(oldX)) || !bytes.Contains(base, []byte(oldY)) {
		t.Fatal("spawn_checked.c: position update lines not found")
	}
	mut := bytes.Replace(base, []byte(oldX), []byte("            if (frame >= 3) "+strings.TrimLeft(oldX, " ")), 1)
	mut = bytes.Replace(mut, []byte(oldY), []byte("            if (frame >= 3) "+strings.TrimLeft(oldY, " ")), 1)

	origSum := runCChecksum(t, dir, "spawn_orig", base, 5)
	mutSum := runCChecksum(t, dir, "spawn_mut", mut, 5)
	if origSum == mutSum {
		t.Fatalf("spawn checksum %s unchanged when early position updates are skipped", origSum)
	}
}

// TestHandlesDependsOnShuffle checks E3-7: skipping the Fisher-Yates shuffle
// of lookup handles must change the checksum.
func TestHandlesDependsOnShuffle(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "handles_checked.c", 64, 2, 5)
	const oldLoop = "    while (i > 0) {\n"
	if !bytes.Contains(base, []byte(oldLoop)) {
		t.Fatalf("handles_checked.c: %q not found", oldLoop)
	}
	mut := bytes.Replace(base, []byte(oldLoop), []byte("    while (0) {\n"), 1)

	origSum := runCChecksum(t, dir, "handles_orig", base, 5)
	mutSum := runCChecksum(t, dir, "handles_mut", mut, 5)
	if origSum == mutSum {
		t.Fatalf("handles checksum %s unchanged when shuffle is skipped", origSum)
	}
}

// TestHandlesTimedPassDependsOnOrder checks R-E3: reading handles in another
// order during the timed pass must change the checksum even though
// order_digest still sees the original shuffled order.
func TestHandlesTimedPassDependsOnOrder(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "handles_checked.c", 64, 2, 5)
	origSum := runCChecksum(t, dir, "handles_order_orig", base, 5)

	t.Run("reversed", func(t *testing.T) {
		const oldGet = "        OptItem res = pool_get(pool, order.p[i]);\n"
		const revGet = "        OptItem res = pool_get(pool, order.p[chk_idx(order.len - 1 - i, order.len)]);\n"
		if !bytes.Contains(base, []byte(oldGet)) {
			t.Fatalf("handles_checked.c: %q not found", oldGet)
		}
		mut := bytes.Replace(base, []byte(oldGet), []byte(revGet), 1)
		mutSum := runCChecksum(t, dir, "handles_order_rev", mut, 5)
		if origSum == mutSum {
			t.Fatalf("handles checksum %s unchanged when lookup_pass reads handles in reverse order", origSum)
		}
	})

	t.Run("slot_order", func(t *testing.T) {
		const frameLoop = "    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {\n"
		const callLine = "        total += lookup_pass(&pool, order, scale);\n"
		const rowsLoop = "    for (int64_t r = 0; r < (int64_t)pool.len; r++) {\n"
		if !bytes.Contains(base, []byte(frameLoop)) || !bytes.Contains(base, []byte(callLine)) || !bytes.Contains(base, []byte(rowsLoop)) {
			t.Fatal("handles_checked.c: expected markers not found")
		}
		prep := `    chd_handle *sorted_p = (chd_handle *)malloc((size_t)order.len * sizeof(chd_handle));
    if (sorted_p == NULL) _Exit(104);
    memcpy(sorted_p, order.p, (size_t)order.len * sizeof(chd_handle));
    for (int64_t a = 1; a < order.len; a++) {
        chd_handle key = sorted_p[a];
        int64_t b = a - 1;
        while (b >= 0 && sorted_p[b].slot > key.slot) {
            sorted_p[b + 1] = sorted_p[b];
            b--;
        }
        sorted_p[b + 1] = key;
    }
    HandleSlice timed_order = {sorted_p, order.len};
` + frameLoop
		mut := bytes.Replace(base, []byte(frameLoop), []byte(prep), 1)
		mut = bytes.Replace(mut, []byte(callLine), []byte("        total += lookup_pass(&pool, timed_order, scale);\n"), 1)
		mut = bytes.Replace(mut, []byte(rowsLoop), []byte("    free(sorted_p);\n"+rowsLoop), 1)
		mutSum := runCChecksum(t, dir, "handles_order_mem", mut, 5)
		if origSum == mutSum {
			t.Fatalf("handles checksum %s unchanged when lookup_pass reads handles in slot order", origSum)
		}
	})
}

// TestParticlesSoADetectsTruncatedTail checks E3-8 (rule 7.6): at sizes that
// are not multiples of 4 or 8 (85, and 5 below 8), dropping the tail of the
// update loop must change the checksum.
func TestParticlesSoADetectsTruncatedTail(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	const oldLoop = "        for (int64_t i = 0; i < COUNT; i++) {\n"
	const mutLoop = "        for (int64_t i = 0; i < COUNT - COUNT % 4; i++) {\n"
	for _, count := range []int{85, 5} {
		t.Run(fmt.Sprintf("count=%d", count), func(t *testing.T) {
			base := readPatchedWorkloadC(t, "particles_soa_checked.c", count, 2, 5)
			if !bytes.Contains(base, []byte(oldLoop)) {
				t.Fatalf("particles_soa_checked.c: %q not found", oldLoop)
			}
			mut := bytes.Replace(base, []byte(oldLoop), []byte(mutLoop), 1)
			origSum := runCChecksum(t, dir, fmt.Sprintf("soa_orig_%d", count), base, 5)
			mutSum := runCChecksum(t, dir, fmt.Sprintf("soa_mut_%d", count), mut, 5)
			if origSum == mutSum {
				t.Fatalf("particles_soa count=%d checksum %s unchanged when loop tail is dropped", count, origSum)
			}
		})
	}
}

// TestCheckedCCosts compares the stack costs written in the checked C with
// those the compiler works out for the same functions (11.3).
func TestCheckedCCosts(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the compiler")
	}
	root, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	bin, err := benchutil.BuildCompiler(root, dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, functions := range map[string][]string{
		"particles_columns": {"main", "step_columns", "step_one"},
		"particles_lanes":   {"main", "advance_axis", "bounce_lanes"},
		"handles":           {"main", "lookup_pass"},
		"slices":            {"main", "axpy", "smooth3"},
		"sprites":           {"main", "run", "update_sprites", "draw_sprites", "is_wall"},
		"maps":              {"main", "lookup_pass", "replace_pass", "churn_pass", "decay_values"},
	} {
		var linkFile string
		for _, w := range defaultWorkloads {
			if w.name == name {
				linkFile = w.linkFile
				break
			}
		}
		linkPath, linkObj, err := prepareLinkFile(benchutil.CCompiler(), dir, linkFile)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		raw, err := workloadFS.ReadFile("workloads/" + name + ".chi")
		if err != nil {
			t.Fatal(err)
		}
		src, err := patchSource(raw, false, 16, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		path, cPath := filepath.Join(dir, name+".chi"), filepath.Join(dir, name+".c")
		if err := os.WriteFile(path, src, 0o644); err != nil {
			t.Fatal(err)
		}
		args := append(chidoliBuildArgs(path, filepath.Join(dir, name)), "--emit-c", cPath)
		if linkPath != "" {
			args = append(args, "--link", linkPath)
		}
		if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
		c, err := os.ReadFile(cPath)
		if err != nil {
			t.Fatal(err)
		}
		checked := readPatchedWorkloadC(t, name+"_checked.c", 16, 0, 1000)
		for _, f := range functions {
			m := regexp.MustCompile(`chd_cost_` + f + ` = (\d+)`).FindSubmatch(c)
			if m == nil {
				t.Fatalf("%s: no cost of %s in the generated C", name, f)
			}
			checked = fmt.Appendf(checked, "_Static_assert(COST_%s == %s, \"cost of %s\");\n", strings.ToUpper(f), m[1], f)
		}
		var objects []string
		if linkObj != "" {
			objects = append(objects, linkObj)
		}
		compileC(t, dir, name+"_costs", checked, objects...)
	}
}

// TestColumnChecksInEveryVersion corrupts each unchanged column in the
// whole-element write of the Chidoli program and of the unchecked C.
func TestColumnChecksInEveryVersion(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	src := readPatchedWorkloadC(t, "particles_columns_unchecked.c", 64, 2, 5)
	columns := []struct{ name, wrong string }{{"mass", "2.0"}, {"kind", "9"}, {"tag", "-1"}}
	for _, c := range columns {
		store := fmt.Sprintf("        %s_c[i] = p.%s;\n", c.name, c.name)
		if !bytes.Contains(src, []byte(store)) {
			t.Fatalf("no %q", store)
		}
		wrong := fmt.Sprintf("        %s_c[i] = %s;\n", c.name, c.wrong)
		// The first store is the one in step_columns, the second sets the start.
		bin := compileC(t, dir, "unchecked_"+c.name, bytes.Replace(src, []byte(store), []byte(wrong), 1))
		if got := runCExitCode(t, bin); got != 101 {
			t.Errorf("unchecked C with a wrong %s exited %d, want 101", c.name, got)
		}
	}
	if testing.Short() {
		return
	}
	root, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	compiler, err := benchutil.BuildCompiler(root, dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := workloadFS.ReadFile("workloads/particles_columns.chi")
	if err != nil {
		t.Fatal(err)
	}
	if src, err = patchSource(raw, false, 64, 2, 5); err != nil {
		t.Fatal(err)
	}
	const assign = "        ps[i] = p\n"
	if bytes.Count(src, []byte(assign)) != 1 {
		t.Fatalf("no single %q", assign)
	}
	for _, c := range columns {
		path, exe := filepath.Join(dir, c.name+".chi"), filepath.Join(dir, c.name)
		wrong := fmt.Sprintf("        p.%s = %s\n%s", c.name, c.wrong, assign)
		if err := os.WriteFile(path, bytes.Replace(src, []byte(assign), []byte(wrong), 1), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(compiler, chidoliBuildArgs(path, exe)...).CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}
		if got := runCExitCode(t, exe); got != 101 {
			t.Errorf("Chidoli program with a wrong %s exited %d, want 101", c.name, got)
		}
	}
}

// TestLargeStructsDependsOnOrder checks E3-7 (D19): skipping the shuffle or
// visiting handles in slot order during the timed loop must change the checksum.
func TestLargeStructsDependsOnOrder(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "large_structs_checked.c", 64, 2, 5)
	origSum := runCChecksum(t, dir, "ls_orig", base, 5)

	t.Run("skip_shuffle", func(t *testing.T) {
		const oldLoop = "    while (sh > 0) {\n"
		if !bytes.Contains(base, []byte(oldLoop)) {
			t.Fatalf("large_structs_checked.c: %q not found", oldLoop)
		}
		mut := bytes.Replace(base, []byte(oldLoop), []byte("    while (0) {\n"), 1)
		mutSum := runCChecksum(t, dir, "ls_no_shuffle", mut, 5)
		if origSum == mutSum {
			t.Fatalf("large_structs checksum %s unchanged when shuffle is skipped", origSum)
		}
	})

	t.Run("slot_order", func(t *testing.T) {
		const frameLoop = "    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {\n"
		const getLine = "            OptAgent res = pool_get(&pool, handles.p[i]);\n"
		const setLine = "                OptAgent prev = pool_set(&pool, handles.p[i], updated);\n"
		const rowsLoop = "    for (int64_t r = 0; r < (int64_t)pool.len; r++) {\n"
		if !bytes.Contains(base, []byte(frameLoop)) || !bytes.Contains(base, []byte(getLine)) ||
			!bytes.Contains(base, []byte(setLine)) || !bytes.Contains(base, []byte(rowsLoop)) {
			t.Fatal("large_structs_checked.c: expected markers not found")
		}
		prep := `    chd_handle *sorted_p = (chd_handle *)malloc((size_t)handles.len * sizeof(chd_handle));
    if (sorted_p == NULL) _Exit(104);
    memcpy(sorted_p, handles.p, (size_t)handles.len * sizeof(chd_handle));
    for (int64_t a = 1; a < handles.len; a++) {
        chd_handle key = sorted_p[a];
        int64_t b = a - 1;
        while (b >= 0 && sorted_p[b].slot > key.slot) {
            sorted_p[b + 1] = sorted_p[b];
            b--;
        }
        sorted_p[b + 1] = key;
    }
    HandleSlice timed_handles = {sorted_p, handles.len};
` + frameLoop
		mut := bytes.Replace(base, []byte(frameLoop), []byte(prep), 1)
		mut = bytes.Replace(mut, []byte(getLine), []byte("            OptAgent res = pool_get(&pool, timed_handles.p[i]);\n"), 1)
		mut = bytes.Replace(mut, []byte(setLine), []byte("                OptAgent prev = pool_set(&pool, timed_handles.p[i], updated);\n"), 1)
		mut = bytes.Replace(mut, []byte(rowsLoop), []byte("    free(sorted_p);\n"+rowsLoop), 1)
		mutSum := runCChecksum(t, dir, "ls_slot_order", mut, 5)
		if origSum == mutSum {
			t.Fatalf("large_structs checksum %s unchanged when timed loop visits handles in slot order", origSum)
		}
	})
}

// TestParticlesColumnsDetectsSwappedComponents checks E3-8 (rules 21.3, 21.8):
// exchanging components when a whole element is written must change the checksum.
func TestParticlesColumnsDetectsSwappedComponents(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "particles_columns_checked.c", 64, 2, 5)
	origSum := runCChecksum(t, dir, "pc_swap_orig", base, 5)
	const oldWrite = "        pos_c[w] = p.pos;\n        vel_c[w] = p.vel;\n"
	if !bytes.Contains(base, []byte(oldWrite)) {
		t.Fatalf("particles_columns_checked.c: %q not found", oldWrite)
	}
	for _, tc := range []struct {
		name string
		mut  string
	}{
		{"pos_and_vel", "        pos_c[w] = p.vel;\n        vel_c[w] = p.pos;\n"},
		{"pos_x_and_y", "        pos_c[w] = (Vec2){p.pos.y, p.pos.x};\n        vel_c[w] = p.vel;\n"},
		{"vel_x_and_y", "        pos_c[w] = p.pos;\n        vel_c[w] = (Vec2){p.vel.y, p.vel.x};\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mut := bytes.Replace(base, []byte(oldWrite), []byte(tc.mut), 1)
			mutSum := runCChecksum(t, dir, "pc_swap_"+tc.name, mut, 5)
			if origSum == mutSum {
				t.Fatalf("particles_columns checksum %s unchanged when %s are swapped", origSum, tc.name)
			}
		})
	}
}

// TestParticlesLanesDependsOnMasksAndRest checks E3-5 (D19, 28): disabling the
// mask select or dropping the scalar rest must change the checksum.
func TestParticlesLanesDependsOnMasksAndRest(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base85 := readPatchedWorkloadC(t, "particles_lanes_checked.c", 85, 2, 5)
	orig85 := runCChecksum(t, dir, "pl_orig_85", base85, 5)

	for _, tc := range []struct {
		name string
		old  string
		mut  string
	}{
		{
			"mask8",
			"        store8_chk(vxs, i, f32x8_select(hit, f32x8_neg(vx), vx));\n",
			"        store8_chk(vxs, i, vx);\n",
		},
		{
			"mask4",
			"        store4_chk(vxs, i, f32x4_select(hit, f32x4_neg(vx), vx));\n",
			"        store4_chk(vxs, i, vx);\n",
		},
		{
			"mask8_y",
			"        store8_chk(vys, i, f32x8_select(hit, f32x8_neg(vy), vy));\n",
			"        store8_chk(vys, i, vy);\n",
		},
		{
			"mask4_y",
			"        store4_chk(vys, i, f32x4_select(hit, f32x4_neg(vy), vy));\n",
			"        store4_chk(vys, i, vy);\n",
		},
		{
			"scalar_rest_advance",
			"    while (i < pos.len) {\n",
			"    while (0) {\n",
		},
		{
			"scalar_rest_bounce",
			"    while (i < xs.len) {\n",
			"    while (0) {\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !bytes.Contains(base85, []byte(tc.old)) {
				t.Fatalf("particles_lanes_checked.c: %q not found", tc.old)
			}
			mut := bytes.Replace(base85, []byte(tc.old), []byte(tc.mut), 1)
			mutSum := runCChecksum(t, dir, "pl_mut_"+tc.name, mut, 5)
			if orig85 == mutSum {
				t.Fatalf("particles_lanes count=85 checksum %s unchanged for mutation %s", orig85, tc.name)
			}
		})
	}
}

// TestParticlesLanesCheckedLoadStoreEdges checks load4_chk, load8_chk,
// store4_chk, and store8_chk in particles_lanes_checked.c at their bounds:
// on a slice of N+2 elements, indices 0 and len-N succeed with the right
// values, while len-N+1, -1, and a slice of N-1 elements stop with exit 101.
func TestParticlesLanesCheckedLoadStoreEdges(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	patched := readPatchedWorkloadC(t, "particles_lanes_checked.c", 16, 0, 1)
	incPath := filepath.Join(dir, "pl_inc.c")
	if err := os.WriteFile(incPath, patched, 0o644); err != nil {
		t.Fatal(err)
	}
	driver := fmt.Sprintf(`#define main old_main
#include %q
#undef main

static int check_load4(int64_t len, int64_t idx) {
    float buf[6] = {10.0f, 11.0f, 12.0f, 13.0f, 14.0f, 15.0f};
    F32Slice s = {buf, len};
    chd_f32x4 v = load4_chk(s, idx);
    for (int k = 0; k < 4; k++) {
        if (v.e[k] != buf[idx + k]) return 2;
    }
    return 0;
}

static int check_store4(int64_t len, int64_t idx) {
    float buf[6] = {10.0f, 11.0f, 12.0f, 13.0f, 14.0f, 15.0f};
    F32Slice s = {buf, len};
    chd_f32x4 v = {{100.0f, 101.0f, 102.0f, 103.0f}};
    store4_chk(s, idx, v);
    for (int64_t k = 0; k < len; k++) {
        float want = (k >= idx && k < idx + 4) ? (100.0f + (float)(k - idx)) : (10.0f + (float)k);
        if (buf[k] != want) return 2;
    }
    return 0;
}

static int check_load8(int64_t len, int64_t idx) {
    float buf[10] = {10.0f, 11.0f, 12.0f, 13.0f, 14.0f, 15.0f, 16.0f, 17.0f, 18.0f, 19.0f};
    F32Slice s = {buf, len};
    chd_f32x8 v = load8_chk(s, idx);
    for (int k = 0; k < 8; k++) {
        if (v.e[k] != buf[idx + k]) return 2;
    }
    return 0;
}

static int check_store8(int64_t len, int64_t idx) {
    float buf[10] = {10.0f, 11.0f, 12.0f, 13.0f, 14.0f, 15.0f, 16.0f, 17.0f, 18.0f, 19.0f};
    F32Slice s = {buf, len};
    chd_f32x8 v = {{100.0f, 101.0f, 102.0f, 103.0f, 104.0f, 105.0f, 106.0f, 107.0f}};
    store8_chk(s, idx, v);
    for (int64_t k = 0; k < len; k++) {
        float want = (k >= idx && k < idx + 8) ? (100.0f + (float)(k - idx)) : (10.0f + (float)k);
        if (buf[k] != want) return 2;
    }
    return 0;
}

int main(int argc, char **argv) {
    if (argc != 4) return 3;
    int64_t len = strtoll(argv[2], NULL, 10);
    int64_t idx = strtoll(argv[3], NULL, 10);
    if (strcmp(argv[1], "load4") == 0) return check_load4(len, idx);
    if (strcmp(argv[1], "store4") == 0) return check_store4(len, idx);
    if (strcmp(argv[1], "load8") == 0) return check_load8(len, idx);
    if (strcmp(argv[1], "store8") == 0) return check_store8(len, idx);
    return 4;
}
`, incPath)
	bin := compileC(t, dir, "lanes_edges", []byte(driver))
	runCase := func(op string, sliceLen, idx int) int {
		cmd := exec.Command(bin, op, fmt.Sprintf("%d", sliceLen), fmt.Sprintf("%d", idx))
		err := cmd.Run()
		if err == nil {
			return 0
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		t.Fatalf("run %s len=%d idx=%d: %v", op, sliceLen, idx, err)
		return -1
	}
	for _, op := range []struct {
		name string
		n    int
	}{
		{"load4", 4},
		{"store4", 4},
		{"load8", 8},
		{"store8", 8},
	} {
		sliceLen := op.n + 2
		for _, tc := range []struct {
			name     string
			len      int
			idx      int
			wantExit int
		}{
			{"at_0", sliceLen, 0, 0},
			{"at_len_minus_N", sliceLen, sliceLen - op.n, 0},
			{"at_len_minus_N_plus_1", sliceLen, sliceLen - op.n + 1, 101},
			{"at_neg_1", sliceLen, -1, 101},
			{"short_slice", op.n - 1, 0, 101},
		} {
			t.Run(fmt.Sprintf("%s/%s", op.name, tc.name), func(t *testing.T) {
				if got := runCase(op.name, tc.len, tc.idx); got != tc.wantExit {
					t.Fatalf("%s(len=%d, idx=%d): exit code = %d, want %d", op.name, tc.len, tc.idx, got, tc.wantExit)
				}
			})
		}
	}
}

// TestSpritesBudgetBoundaries does the same as TestCheckedCBudgetBoundaries for
// each call in the timed loop of sprites. The budget is set right before the
// check, and what follows the call needs less or does not run.
func TestSpritesBudgetBoundaries(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	_, object, err := prepareLinkFile(benchutil.CCompiler(), dir, "sprites_draw.c")
	if err != nil {
		t.Fatal(err)
	}
	const (
		updateCheck = "        if (chd_used + COST_UPDATE_SPRITES > CHD_BUDGET) stop_now();\n"
		drawCheck   = "        if (chd_used + COST_DRAW_SPRITES > CHD_BUDGET) stop_now();\n"
		firstWall   = "        bool wall_x = is_wall(room, nx, cur_y);\n        chd_used -= COST_IS_WALL;\n"
		beforeY     = "        int32_t cur_x = sprites->rows[chk_idx(i, (int64_t)sprites->len)].x;\n"
	)
	for _, tc := range []struct {
		name          string
		count         int
		cost          int
		before, after string // the budget is set before the one or after the other
		leave         string // update_sprites returns after this
	}{
		{name: "update_sprites", count: 0, cost: 583, before: updateCheck},
		{name: "draw_sprites", count: 1, cost: 488, before: drawCheck},
		{name: "is_wall_x", count: 1, cost: 583 + 440, before: updateCheck, leave: firstWall},
		{name: "is_wall_y", count: 1, cost: 440, after: beforeY},
	} {
		base := readPatchedWorkloadC(t, "sprites_checked.c", tc.count, 0, 1)
		for _, marker := range []string{tc.before, tc.after, tc.leave} {
			if marker != "" && bytes.Count(base, []byte(marker)) != 1 {
				t.Fatalf("sprites_checked.c: no single %q", marker)
			}
		}
		if tc.leave != "" {
			base = bytes.Replace(base, []byte(tc.leave), []byte(tc.leave+"        return;\n"), 1)
		}
		for short, wantExit := range []int{0, 101} {
			set := fmt.Sprintf("        chd_used = CHD_BUDGET - %d;\n", tc.cost-short)
			src := bytes.Replace(base, []byte(tc.before+tc.after), []byte(tc.after+set+tc.before), 1)
			bin := compileC(t, dir, fmt.Sprintf("%s_%d", tc.name, short), src, object)
			if got := runCExitCode(t, bin); got != wantExit {
				t.Errorf("%s, %d bytes short: exit code = %d, want %d", tc.name, short, got, wantExit)
			}
		}
	}
}

// TestSpritesChecksumNoticesFaults changes one part of the timed work at a
// time: each change must give another checksum.
func TestSpritesChecksumNoticesFaults(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	_, object, err := prepareLinkFile(benchutil.CCompiler(), dir, "sprites_draw.c")
	if err != nil {
		t.Fatal(err)
	}
	const row = "sprites->rows[chk_idx(i, (int64_t)sprites->len)]"
	for _, tc := range []struct {
		name     string
		count    int
		old, new string
	}{
		{"no_bounce_x", 64, "chk_neg_i32(" + row + ".vx)", row + ".vx"},
		{"no_bounce_y", 64, "chk_neg_i32(" + row + ".vy)", row + ".vy"},
		{"no_move_x", 64, row + ".x = nx;", ";"},
		{"no_move_y", 64, row + ".y = ny;", ";"},
		{"no_timer_step", 64, "chk_sub_i32(" + row + ".timer, 1)", row + ".timer"},
		{"timer_reset_to_14", 64, row + ".timer = 15;", row + ".timer = 14;"},
		{"no_colour_change", 64, row + ".color ^ 0x00102030u", row + ".color"},
		{"last_not_drawn", 64, "sprites_draw(screen, rects->p, rects->len);", "sprites_draw(screen, rects->p, rects->len - 1);"},
		// Only sprites at the same place show the order: many are needed.
		{"reverse_order", 2000, "        Sprite s = " + row + ";", "        Sprite s = sprites->rows[(int64_t)sprites->len - 1 - i];"},
	} {
		base := readPatchedWorkloadC(t, "sprites_checked.c", tc.count, 2, 5)
		if bytes.Count(base, []byte(tc.old)) != 1 {
			t.Fatalf("sprites_checked.c: no single %q", tc.old)
		}
		right := runCChecksum(t, dir, tc.name+"_right", base, 5, object)
		wrong := runCChecksum(t, dir, tc.name, bytes.Replace(base, []byte(tc.old), []byte(tc.new), 1), 5, object)
		if right == wrong {
			t.Errorf("%s: the checksum stays %s", tc.name, right)
		}
	}
}

// TestSpritesArenaBudget checks the budget of the arena of each frame (14.13)
// at its limit and one byte short.
func TestSpritesArenaBudget(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	_, object, err := prepareLinkFile(benchutil.CCompiler(), dir, "sprites_draw.c")
	if err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "sprites_checked.c", 1, 0, 1)
	const check = "        if (frame_bytes < 0 || frame_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();\n"
	if bytes.Count(base, []byte(check)) != 1 {
		t.Fatalf("sprites_checked.c: no single %q", check)
	}
	for short, wantExit := range []int{0, 101} {
		set := fmt.Sprintf("        chd_open = CHD_ARENA_BUDGET - frame_bytes + %d;\n", short)
		src := bytes.Replace(base, []byte(check), []byte(set+check), 1)
		bin := compileC(t, dir, fmt.Sprintf("arena_%d", short), src, object)
		if got := runCExitCode(t, bin); got != wantExit {
			t.Errorf("%d bytes short: exit code = %d, want %d", short, got, wantExit)
		}
	}
}

// TestParticlesLanesAllocOverflow checks that alloc_zeroed_dots refuses a
// count whose byte size would overflow int64 (1 << 60).
func TestParticlesLanesAllocOverflow(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	patched := readPatchedWorkloadC(t, "particles_lanes_checked.c", 16, 0, 1)
	incPath := filepath.Join(dir, "pl_alloc_inc.c")
	if err := os.WriteFile(incPath, patched, 0o644); err != nil {
		t.Fatal(err)
	}
	driver := fmt.Sprintf(`#define main old_main
#include %q
#undef main

int main(void) {
    unsigned char buf[128];
    Arena a = {buf, (int64_t)sizeof(buf), 0};
    (void)alloc_zeroed_dots(&a, (int64_t)1 << 60);
    return 0;
}
`, incPath)
	bin := compileC(t, dir, "lanes_alloc_overflow", []byte(driver))
	if got := runCExitCode(t, bin); got != 101 {
		t.Fatalf("alloc_zeroed_dots(1<<60) exited %d, want 101", got)
	}
}

// TestZeroCountColumnLaneBaselines checks that the column and lane C baselines
// run under UBSan and print checksum 0 when COUNT is 0.
func TestZeroCountColumnLaneBaselines(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"particles_columns_checked.c",
		"particles_columns_unchecked.c",
		"particles_lanes_checked.c",
		"particles_lanes_unchecked.c",
	} {
		t.Run(name, func(t *testing.T) {
			src := readPatchedWorkloadC(t, name, 0, 1, 2)
			srcPath := filepath.Join(dir, name)
			binPath := filepath.Join(dir, strings.TrimSuffix(name, ".c")+"_ubsan")
			if err := os.WriteFile(srcPath, src, 0o644); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"-I", dir, "-fsanitize=undefined", "-fno-sanitize-recover=all"}, cFlags...)
			args = append(args, "-o", binPath, srcPath)
			if out, err := exec.Command(benchutil.CCompiler(), args...).CombinedOutput(); err != nil {
				t.Fatalf("compile %s with UBSan: %v\n%s", name, err, out)
			}
			if _, sum, _, err := runBinary(binPath, 2); err != nil {
				t.Fatalf("run %s (COUNT=0, UBSan): %v", name, err)
			} else if sum != "0" {
				t.Fatalf("%s (COUNT=0): checksum = %q, want 0", name, sum)
			}
		})
	}
}

// TestMapsBudgetBoundaries checks rule 11.3 stack-budget boundaries for each
// timed helper in maps_checked.c at its exact cost and one byte short.
func TestMapsBudgetBoundaries(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		cost   int
		before string
	}{
		{name: "lookup_pass", cost: 564, before: "        if (chd_used + COST_LOOKUP_PASS > CHD_BUDGET) stop_now();\n"},
		{name: "replace_pass", cost: 617, before: "        if (chd_used + COST_REPLACE_PASS > CHD_BUDGET) stop_now();\n"},
		{name: "churn_pass", cost: 813, before: "        if (chd_used + COST_CHURN_PASS > CHD_BUDGET) stop_now();\n"},
		{name: "decay_values", cost: 416, before: "        if (chd_used + COST_DECAY_VALUES > CHD_BUDGET) stop_now();\n"},
	} {
		base := readPatchedWorkloadC(t, "maps_checked.c", 16, 0, 1)
		if bytes.Count(base, []byte(tc.before)) != 1 {
			t.Fatalf("maps_checked.c: no single %q", tc.before)
		}
		for short, wantExit := range []int{0, 101} {
			set := fmt.Sprintf("        chd_used = CHD_BUDGET - %d;\n", tc.cost-short)
			src := bytes.Replace(base, []byte(tc.before), []byte(set+tc.before), 1)
			if short == 0 {
				// For the exact-fit case, reset chd_used after the helper returns
				// so subsequent helpers with larger costs do not trip the budget.
				resetMarker := "        chd_used -= COST_" + strings.ToUpper(tc.name) + ";\n"
				if bytes.Count(src, []byte(resetMarker)) != 1 {
					t.Fatalf("maps_checked.c: no single %q", resetMarker)
				}
				src = bytes.Replace(src, []byte(resetMarker), []byte(resetMarker+"        chd_used = COST_MAIN;\n"), 1)
			}
			bin := compileC(t, dir, fmt.Sprintf("maps_%s_%d", tc.name, short), src)
			if got := runCExitCode(t, bin); got != wantExit {
				t.Errorf("%s, %d bytes short: exit code = %d, want %d", tc.name, short, got, wantExit)
			}
		}
	}
}

// TestMapsChecksumNoticesFaults mutates one part of maps_checked.c at a time:
// each mutation must produce a different checksum.
func TestMapsChecksumNoticesFaults(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	// Ten frames: the deltas of decay_values add up to zero in every five, so a
	// plain sum over the frames would hide a wrong result of its own.
	base := readPatchedWorkloadC(t, "maps_checked.c", 64, 5, 5)
	origSum := runCChecksum(t, dir, "maps_orig", base, 5)
	for _, tc := range []struct {
		name     string
		old, new string
	}{
		{
			"skip_lookup_shuffle",
			"        lookup_keys.p[chk_idx(sh, lookup_keys.len)] = lookup_keys.p[chk_idx(j, lookup_keys.len)];\n        lookup_keys.p[chk_idx(j, lookup_keys.len)] = tmp;",
			"        (void)tmp; (void)j;",
		},
		{
			"replace_keeps_old_value",
			"            m->values[row] = v;\n            return out;",
			"            return out;",
		},
		{
			"remove_leaves_last_value",
			"        m->values[row] = m->values[last];",
			"        ;",
		},
		{
			"reverse_lookup_order",
			"        OptI64 res = map_get(m, lookup_keys.p[i]);",
			"        OptI64 res = map_get(m, lookup_keys.p[lookup_keys.len - 1 - i]);",
		},
		{
			"skip_replace_pass",
			"        int64_t b = replace_pass(&m, live_keys, replace_offset, batch, frame);",
			"        int64_t b = 0;",
		},
		{
			"skip_churn_pass",
			"        int64_t c = churn_pass(&m, live_keys, offset, batch, frame);",
			"        int64_t c = 0;",
		},
		{
			"skip_decay_values",
			"        int64_t d = decay_values(vals, delta);",
			"        int64_t d = 0;",
		},
		{
			"decay_sums_old_values",
			"        acc += (uint64_t)v;",
			"        acc += (uint64_t)v - (uint64_t)delta;",
		},
		{
			"reverse_row_order",
			"        int32_t k = m.keys[chk_idx(i, m.len)];\n        int64_t v = m.values[chk_idx(i, m.len)];",
			"        int32_t k = m.keys[chk_idx(m.len - 1 - i, m.len)];\n        int64_t v = m.values[chk_idx(m.len - 1 - i, m.len)];",
		},
		{
			"corrupt_one_key",
			"        row_digest = row_digest * 131u + (uint64_t)(int64_t)k;",
			"        row_digest = row_digest * 131u + (uint64_t)(int64_t)(i == 0 ? k + 1 : k);",
		},
		{
			"corrupt_one_value",
			"        row_digest = row_digest * 131u + (uint64_t)v;",
			"        row_digest = row_digest * 131u + (uint64_t)(i == 0 ? v + 1 : v);",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if bytes.Count(base, []byte(tc.old)) != 1 {
				t.Fatalf("maps_checked.c: no single %q", tc.old)
			}
			mut := bytes.Replace(base, []byte(tc.old), []byte(tc.new), 1)
			mutSum := runCChecksum(t, dir, "maps_"+tc.name, mut, 5)
			if mutSum == origSum {
				t.Fatalf("%s: checksum stayed %s", tc.name, origSum)
			}
		})
	}
}

// TestMapsHashProbesPerKey checks that the C hash over the keys used by maps
// produces collisions with mean probes per key between 1.2 and 1.5, all live
// keys distinct, and all absent lookup keys absent from the map.
func TestMapsHashProbesPerKey(t *testing.T) {
	var count int
	for _, w := range defaultWorkloads {
		if w.name == "maps" {
			count = w.count
			break
		}
	}
	if count == 0 {
		t.Fatal("maps missing from defaultWorkloads")
	}
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"maps_checked.c", "maps_unchecked.c"} {
		t.Run(file, func(t *testing.T) {
			src := readPatchedWorkloadC(t, file, count, 0, 1)
			const putDecl = "static inline OptI64 map_put("
			putIdx := bytes.Index(src, []byte(putDecl))
			if putIdx < 0 {
				t.Fatalf("%s: missing %q", file, putDecl)
			}
			const probeLine = "        uint32_t entry = m->table[slot];\n"
			relProbe := bytes.Index(src[putIdx:], []byte(probeLine))
			if relProbe < 0 {
				t.Fatalf("%s: missing probe line in map_put", file)
			}
			probePos := putIdx + relProbe
			var buf bytes.Buffer
			buf.Write(src[:putIdx])
			buf.WriteString("static uint64_t test_probes = 0;\n")
			buf.Write(src[putIdx:probePos])
			buf.WriteString("        test_probes++;\n")
			buf.Write(src[probePos:])
			inst := buf.Bytes()

			const rngMarker = "    int64_t rng = 123456789 + bias;\n"
			if bytes.Count(inst, []byte(rngMarker)) != 1 {
				t.Fatalf("%s: no single %q", file, rngMarker)
			}
			report := `    int64_t absent_hits = 0;
    for (int64_t i = 0; i < COUNT; i += 4) {
        if (map_get(&m, lookup_keys.p[i]).tag != 0) absent_hits++;
    }
    printf("%" PRIu64 " %" PRId64 " %" PRId64 "\n", test_probes, m.len, absent_hits);
    free(buf);
    return NULL;
`
			inst = bytes.Replace(inst, []byte(rngMarker), []byte(report+rngMarker), 1)
			bin := compileC(t, dir, strings.TrimSuffix(file, ".c")+"_probes", inst)
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil {
				t.Fatalf("run %s: %v\n%s", file, err, out)
			}
			var probes uint64
			var gotLen, absentHits int64
			if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d %d", &probes, &gotLen, &absentHits); err != nil {
				t.Fatalf("parse output %q: %v", out, err)
			}
			if gotLen != int64(count) {
				t.Fatalf("m.len = %d, want %d (duplicate keys)", gotLen, count)
			}
			if absentHits != 0 {
				t.Fatalf("absent_hits = %d, want 0 (absent key collided with live key)", absentHits)
			}
			probesPerKey := float64(probes) / float64(count)
			if probesPerKey < 1.2 || probesPerKey > 1.5 {
				t.Fatalf("probes per key = %.4f (%d / %d), want in [1.2, 1.5]", probesPerKey, probes, count)
			}
			t.Logf("%s: probes per key = %.4f (%d / %d)", file, probesPerKey, probes, count)
		})
	}
}
