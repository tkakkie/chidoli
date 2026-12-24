package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Rules 10.10 and 20.4. Exercise slot state and pool IDs directly so their
// limits can be reached without performing billions of operations.
func TestPoolRuntime(t *testing.T) {
	const source = `fn main() {
    arena frame(64) {
        var p: Pool[u8] = alloc_pool(mut frame, 1)
        let h = insert(mut p, 1)
    }
}
`
	dir := t.TempDir()
	cFile := filepath.Join(dir, "pool.c")
	_, path := buildProgram(t, source, "--emit-c", cFile)
	emitted, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	const harness = `
#undef main
CHD_DEFINE_POOL(test_pool, uint8_t, uint8_t)

static void test_lazy(void) {
    enum { cap = 100000 };
    unsigned char *base = malloc(cap * (sizeof(chd_slot) + 1));
    if (!base) abort();
    memset(base, 0xa5, cap * (sizeof(chd_slot) + 1));
    chd_arena arena = {base, cap * (sizeof(chd_slot) + 1), 0};
    test_pool p = test_pool_alloc(&arena, cap, 1, 1);
    uint8_t value = 7, out = 0;
    chd_handle first = test_pool_insert(&p, &value, 1, 1);
    if (first.slot != 0 || first.gen != 1) abort();
    for (size_t i = sizeof(chd_slot); i < cap * sizeof(chd_slot); ++i) {
        if (base[i] != 0xa5) abort();
    }
    // The first never-taken slot is stale even if its memory looks occupied.
    p.slots[p.fresh] = (chd_slot){1, 0, 0};
    chd_handle forged = {p.id, p.fresh, 1};
    if (test_pool_get(&p, forged, &out)) abort();
    if (test_pool_set(&p, forged, &out, &value)) abort();
    if (test_pool_remove(&p, forged, &out) || p.len != 1) abort();
    free(base);
}

static void test_slots(chd_arena *arena, bool retire) {
    test_pool p = test_pool_alloc(arena, 4, 1, 1);
    uint8_t value = 7, out;
    chd_handle first = test_pool_insert(&p, &value, 1, 1);
    chd_handle second = test_pool_insert(&p, &value, 1, 1);
    if (first.slot != 0 || second.slot != 1 || first.gen != 1 || second.gen != 1) abort();
    if (retire) {
        p.slots[first.slot].gen = first.gen = UINT32_MAX - 1;
        if (!test_pool_remove(&p, first, &out)) abort();
        if (p.slots[first.slot].gen != UINT32_MAX) abort();
        if (!chd_handle_equal(test_pool_handle_at(&p, 0, 1, 1), second)) abort();
        chd_handle next = test_pool_insert(&p, &value, 1, 1);
        if (next.slot != 2 || next.gen != 1 || test_pool_get(&p, first, &out)) abort();
    } else {
        if (!test_pool_remove(&p, first, &out) || !test_pool_remove(&p, second, &out)) abort();
        chd_handle newest = test_pool_insert(&p, &value, 1, 1);
        chd_handle oldest = test_pool_insert(&p, &value, 1, 1);
        chd_handle fresh = test_pool_insert(&p, &value, 1, 1);
        if (newest.slot != 1 || oldest.slot != 0 || fresh.slot != 2) abort();
        if (newest.gen != 2 || oldest.gen != 2 || fresh.gen != 1) abort();
    }
}

int main(int argc, char **argv) {
    if (argc != 2) abort();
    const char *mode = argv[1];
    void *base = malloc(64);
    if (!base) abort();
    chd_arena arena = {base, 64, 0};
    if (strcmp(mode, "lazy") == 0) {
        test_lazy();
    } else if (strcmp(mode, "retire") == 0 || strcmp(mode, "reuse") == 0) {
        test_slots(&arena, strcmp(mode, "retire") == 0);
    } else if (strcmp(mode, "exact") == 0) {
        arena.used = 1;
        arena.cap = 25;
        test_pool p = test_pool_alloc(&arena, 1, 7, 3);
        if ((uint8_t *)p.slots != arena.base + 8 || p.rows != arena.base + 24 || arena.used != 25)
            abort();
    } else {
        chd_pools_made = UINT32_MAX - 1;
        arena.used = 1;
        test_pool last = test_pool_alloc(&arena, 0, 1, 1);
        if (last.id != UINT32_MAX || (uint8_t *)last.slots != arena.base + 8 ||
            last.rows != arena.base + 8 || arena.used != 8) abort();
        if (strcmp(mode, "negative") == 0)
            test_pool_alloc(&arena, -1, 7, 3);
        else if (strcmp(mode, "slots") == 0)
            test_pool_alloc(&arena, 6, 7, 3);
        else if (strcmp(mode, "rows") == 0) {
            // The slots end at byte 20 and the aligned row needs byte 24.
            arena.used = 1;
            arena.cap = 24;
            test_pool_alloc(&arena, 1, 7, 3);
        } else if (strcmp(mode, "id") == 0)
            test_pool_alloc(&arena, 1, 7, 3);
        else
            abort();
    }
    free(base);
    return 0;
}
`
	testFile(t, cFile, "#define main chd_test_program\n"+string(emitted)+harness, 0600)
	exe := filepath.Join(dir, "instrumented")
	var stderr bytes.Buffer
	if _, err := interrupts(nil).compileC(compilerName(), cFile, exe, true, &stderr); err != nil {
		t.Fatalf("pool runtime build: %v\n%s", err, &stderr)
	}
	for _, tc := range []struct{ mode, stop, message string }{
		{"lazy", "", ""}, {"retire", "", ""}, {"reuse", "", ""}, {"exact", "", ""},
		{"negative", "R0501", "negative allocation count"},
		{"slots", "R0503", "allocation exceeds arena capacity"},
		{"rows", "R0503", "allocation exceeds arena capacity"},
		{"id", "R0507", "no pool id left"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			out, err := exec.Command(exe, tc.mode).CombinedOutput()
			if tc.stop == "" {
				if err != nil || len(out) != 0 {
					t.Fatalf("run = %v, output = %q, want silent success", err, out)
				}
				return
			}
			checkExit(t, err, 101)
			if want := "stop[" + tc.stop + "] " + path + ":7:3: " + tc.message + "\n"; string(out) != want {
				t.Fatalf("output = %q, want %q", out, want)
			}
		})
	}
}
