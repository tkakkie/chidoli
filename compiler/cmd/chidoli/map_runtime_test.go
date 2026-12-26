package main

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Rules 25.3, 25.4 and 25.6. Compare every result and the entire row order
// with an independent model. Separate C arrays give ASan a boundary at
// each of the table, keys and values, unlike suballocations in an arena.
func TestMapRuntimeRandomized(t *testing.T) {
	const source = `fn include_runtime(m: ref Map[Handle[u8], i64]) {}

fn main() {}
`
	var c bytes.Buffer
	c.WriteString("#define main chd_test_program\n")
	_, d, err := sourceToC(options{source: "map.chi"}, []byte(source), func() (io.Writer, error) {
		return &c, nil
	})
	if d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	c.WriteString(mapRuntimeHarness)
	dir := t.TempDir()
	sourcePath, exe := filepath.Join(dir, "map.c"), filepath.Join(dir, "map")
	testFile(t, sourcePath, c.String(), 0600)
	args := append(cCompilerFlags(true, unknownCompiler, runtime.GOARCH), "-fsanitize=address", sourcePath, "-o", exe, "-lm")
	if out, err := exec.Command(compilerName(), args...).CombinedOutput(); err != nil {
		t.Fatalf("sanitizer build: %v\n%s", err, out)
	}
	for _, test := range []struct {
		name             string
		capacity, domain int
	}{
		{"signed", 512, 1031},
		{"unsigned", 257, 521},
		{"handle", 257, 521},
		{"handle_generation", 257, 521},
		{"handle_pool_id", 257, 521},
		{"boolean", 2, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			var input, want strings.Builder
			values := make(map[int]int64)
			var rows []int
			step := func(op, key int, value int64) {
				fmt.Fprintf(&input, "%d %d %d\n", op, key, value)
				old, found := values[key]
				switch op {
				case 0: // put
					if !found {
						rows = append(rows, key)
					}
					values[key] = value
				case 1: // get
				case 2: // remove
					if found {
						i := slices.Index(rows, key)
						rows[i] = rows[len(rows)-1]
						rows = rows[:len(rows)-1]
						delete(values, key)
					}
				case 3: // clear
					clear(values)
					rows = rows[:0]
					found, old = false, 0
				default:
					t.Fatalf("unexpected operation %d", op)
				}
				fmt.Fprintf(&want, "%t %d %d", found, old, len(rows))
				for _, row := range rows {
					fmt.Fprintf(&want, " %d=%d", row, values[row])
				}
				want.WriteByte('\n')
			}
			for key := range test.capacity {
				step(0, key, int64(key))
			}
			for key := range test.capacity {
				step(1, key, 0)
			}
			step(0, test.capacity-1, -1) // An update in a full map succeeds.
			step(2, 0, 0)
			step(1, test.capacity-1, 0) // The last row moved.
			step(3, 0, 0)
			rng := rand.New(rand.NewSource(25))
			for range 6000 {
				key, choice := rng.Intn(test.domain), rng.Intn(128)
				_, found := values[key]
				switch {
				case choice == 0:
					step(3, key, 0)
				case choice < 56 && (found || len(values) < test.capacity):
					step(0, key, rng.Int63())
				case choice < 104:
					step(1, key, 0)
				default:
					step(2, key, 0)
				}
			}
			cmd := exec.Command(exe, test.name)
			cmd.Stdin = strings.NewReader(input.String())
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("sanitized runtime: %v\n%s\n%s", err, &stderr, out[max(0, len(out)-2048):])
			}
			if string(out) != want.String() {
				gotLines, wantLines := strings.Split(string(out), "\n"), strings.Split(want.String(), "\n")
				for i := range min(len(gotLines), len(wantLines)) {
					if gotLines[i] != wantLines[i] {
						t.Fatalf("operation %d: got %q, want %q", i+1, gotLines[i], wantLines[i])
					}
				}
				t.Fatalf("got %d output lines, want %d", len(gotLines), len(wantLines))
			}
		})
	}
}

const mapRuntimeHarness = `
#undef main
#include <assert.h>

static unsigned probes;
#define COUNT_EQUAL(a, b) (++probes, (a) == (b))
#define COUNT_HANDLE(a, b) (++probes, chd_handle_equal(a, b))

CHD_DEFINE_MAP(signed_map, int64_t, int64_t, chd_map_integer_hash, COUNT_EQUAL)
CHD_DEFINE_MAP(unsigned_map, uint64_t, int64_t, chd_map_integer_hash, COUNT_EQUAL)
CHD_DEFINE_MAP(handle_map, chd_handle, int64_t, CHD_MAP_HANDLE_HASH, COUNT_HANDLE)
CHD_DEFINE_MAP(boolean_map, bool, int64_t, chd_map_integer_hash, COUNT_EQUAL)

static uint32_t collision_hash(uint8_t key) { (void)key; return 7; }
CHD_DEFINE_MAP(collision_map, uint8_t, int64_t, collision_hash, CHD_MAP_EQUAL)

static void check_zero_and_wrapped_cluster(void) {
    void *base = malloc(72);
    assert(base != NULL);
    chd_arena arena = {base, 8, 1};
    collision_map empty = collision_map_alloc(&arena, 0, 1, 1);
    assert(arena.used == 8 && empty.len == 0 && empty.cap == 0);
    assert(empty.table == NULL && empty.keys == NULL && empty.values == NULL);
    int64_t out;
    assert(!collision_map_get(&empty, 1, &out));
    assert(!collision_map_remove(&empty, 1, &out));
    collision_map_clear(&empty);

    arena.cap = 72;
    arena.used = 0;
    memset(base, 0xa5, 72);
    collision_map m = collision_map_alloc(&arena, 4, 1, 1);
    assert(arena.used == 72);
    for (uint8_t k = 0; k < 4; ++k) {
        int64_t value = 100 + k;
        assert(!collision_map_put(&m, k, &out, &value, 1, 1));
    }
    // All four keys start probing at 7 in an 8-place table.
    assert(collision_map_remove(&m, 1, &out) && out == 101);
    assert(m.len == 3 && m.keys[0] == 0 && m.keys[1] == 3 && m.keys[2] == 2);
    assert(collision_map_get(&m, 0, &out) && out == 100);
    assert(collision_map_get(&m, 2, &out) && out == 102);
    assert(collision_map_get(&m, 3, &out) && out == 103);
    assert(!collision_map_get(&m, 1, &out));
    collision_map_clear(&m);
    for (uint32_t i = 0; i < 8; ++i) assert(m.table[i] == 0);
    assert(m.len == 0 && m.cap == 4);
    free(base);
}

static int64_t signed_key(unsigned i) { return -(int64_t)((uint64_t)i << 20) - 1; }
static unsigned signed_id(int64_t key) { return (uint64_t)(-(key + 1)) >> 20; }
static uint64_t unsigned_key(unsigned i) { return UINT64_MAX - ((uint64_t)i << 32); }
static unsigned unsigned_id(uint64_t key) { return (UINT64_MAX - key) >> 32; }
static chd_handle handle_key(unsigned i) {
    return (chd_handle){1 + i % 2, (i / 4) << 16, 1 + i / 2 % 2};
}
static unsigned handle_id(chd_handle k) {
    return (k.slot >> 16) * 4 + (k.gen - 1) * 2 + (k.id - 1);
}
// Vary one field at a time so omitting it creates a single long probe chain.
static chd_handle handle_generation_key(unsigned i) { return (chd_handle){1, 0, 1 + i}; }
static unsigned handle_generation_id(chd_handle k) { return k.gen - 1; }
static chd_handle handle_pool_key(unsigned i) { return (chd_handle){1 + i, 0, 1}; }
static unsigned handle_pool_id(chd_handle k) { return k.id - 1; }
static bool boolean_key(unsigned i) { return i != 0; }
static unsigned boolean_id(bool key) { return key; }

#define RUN_MAP(M, K, PREFIX, CAP, PLACES, EQUAL) \
    do { \
        uint32_t table[PLACES] = {0}; \
        K keys[CAP]; \
        int64_t values[CAP]; \
        M m = {table, keys, values, 0, CAP}; \
        assert(chd_map_places(CAP) == PLACES); \
        unsigned op, id, total = 0, steps = 0; \
        int64_t value; \
        while (scanf("%u%u%" SCNd64, &op, &id, &value) == 3) { \
            K key = PREFIX##_key(id); \
            int64_t out = 0; \
            uint32_t found = 0; \
            probes = 0; \
            switch (op) { \
            case 0: found = M##_put(&m, key, &out, &value, 1, 1); break; \
            case 1: found = M##_get(&m, key, &out); break; \
            case 2: found = M##_remove(&m, key, &out); break; \
            case 3: M##_clear(&m); break; \
            default: abort(); \
            } \
            assert(probes < 64); \
            total += probes; \
            ++steps; \
            printf("%s %" PRId64 " %" PRId64, found ? "true" : "false", out, m.len); \
            for (int64_t r = 0; r < m.len; ++r) { \
                unsigned row_id = PREFIX##_id(m.keys[r]); \
                assert(EQUAL(PREFIX##_key(row_id), m.keys[r])); \
                printf(" %u=%" PRId64, row_id, m.values[r]); \
            } \
            puts(""); \
        } \
        assert(feof(stdin) && steps != 0 && total < steps * 8); \
    } while (0)

int main(int argc, char **argv) {
    assert(argc == 2);
    // 25.4. The arena budget (14.13) and the allocation precheck
    // admit capacities up to 2^27 to this helper, without allocating.
    assert(chd_map_places(0) == 0);
    assert(chd_map_places(1) == 2);
    assert(chd_map_places(2) == 4);
    assert(chd_map_places(3) == 8);
    assert(chd_map_places(65536) == 131072);
    assert(chd_map_places(65537) == 262144);
    assert(chd_map_places(INT64_C(1) << 26) == (UINT32_C(1) << 27));
    assert(chd_map_places(INT64_C(1) << 27) == (UINT32_C(1) << 28));
    check_zero_and_wrapped_cluster();
    if (strcmp(argv[1], "signed") == 0)
        RUN_MAP(signed_map, int64_t, signed, 512, 1024, CHD_MAP_EQUAL);
    else if (strcmp(argv[1], "unsigned") == 0)
        RUN_MAP(unsigned_map, uint64_t, unsigned, 257, 1024, CHD_MAP_EQUAL);
    else if (strcmp(argv[1], "handle") == 0)
        RUN_MAP(handle_map, chd_handle, handle, 257, 1024, chd_handle_equal);
    else if (strcmp(argv[1], "handle_generation") == 0)
        RUN_MAP(handle_map, chd_handle, handle_generation, 257, 1024, chd_handle_equal);
    else if (strcmp(argv[1], "handle_pool_id") == 0)
        RUN_MAP(handle_map, chd_handle, handle_pool, 257, 1024, chd_handle_equal);
    else if (strcmp(argv[1], "boolean") == 0)
        RUN_MAP(boolean_map, bool, boolean, 2, 4, CHD_MAP_EQUAL);
    else abort();
    return 0;
}
`
