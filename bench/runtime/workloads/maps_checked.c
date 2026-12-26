#include "common.h"

#define COUNT 100000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
/* Rule 11.3: main = 256 base + (328 + 8*MEASURED_FRAMES) locals/arena + (1772 + 8*MEASURED_FRAMES) exprs/mode-args = 2356 + 16*MEASURED_FRAMES */
#define COST_MAIN ((int64_t)(2356 + 16 * MEASURED_FRAMES))
/* Rule 11.3: lookup_pass = 256 base + 40 params + 8 result + 40 locals/payload + 220 exprs/mode-args = 564 */
#define COST_LOOKUP_PASS ((int64_t)564)
/* Rule 11.3: replace_pass = 256 base + 56 params + 8 result + 52 locals/payload + 245 exprs/mode-args = 617 */
#define COST_REPLACE_PASS ((int64_t)617)
/* Rule 11.3: churn_pass = 256 base + 56 params + 8 result + 92 locals/payload + 401 exprs/mode-args = 813 */
#define COST_CHURN_PASS ((int64_t)813)
/* Rule 11.3: decay_values = 256 base + 24 params + 8 result + 24 locals + 104 exprs = 416 */
#define COST_DECAY_VALUES ((int64_t)416)

#define CHD_ARENA_BUDGET ((int64_t)1073741824)

static int64_t chd_used = 0;
static int64_t chd_open = 0;

typedef struct {
    uint32_t *table;
    int32_t *keys;
    int64_t *values;
    int64_t len;
    int64_t cap;
    uint32_t mask;
} I32I64Map;

typedef struct {
    uint32_t tag;
    int64_t val;
} OptI64;

typedef struct {
    int32_t *p;
    int64_t len;
} I32Slice;

typedef struct {
    int64_t *p;
    int64_t len;
} I64Slice;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t chk_rem_zero_i64(int64_t a, int64_t b) {
    if (b == 0) stop_now();
    return a % b;
}

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

/* Non-affine 32-bit bijection so consecutive ids produce hash collisions. */
static inline int32_t mix_key(uint32_t id) {
    uint32_t x = id * 0x9E3779B1u;
    x ^= x >> 15;
    x *= 0x85EBCA77u;
    x ^= x >> 13;
    return (int32_t)x;
}

static inline uint32_t hash_i32(int32_t k) {
    return (uint32_t)k * 2654435761u;
}

static inline uint64_t map_buckets(int64_t n) {
    if (n <= 0) return 0;
    uint64_t target = (uint64_t)n * 2u;
    uint64_t b = 1u;
    while (b < target) b <<= 1;
    return b;
}

static I32I64Map map_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    if (n > a->cap / 8) stop_now();
    uint64_t b = map_buckets(n);
    int64_t t_start = align_up(a->used, 4);
    if (t_start > a->cap || (int64_t)b > (a->cap - t_start) / 4) stop_now();
    int64_t t_end = t_start + (int64_t)b * 4;
    int64_t k_start = align_up(t_end, (int64_t)_Alignof(int32_t));
    if (k_start > a->cap || n > (a->cap - k_start) / (int64_t)sizeof(int32_t)) stop_now();
    int64_t k_end = k_start + n * (int64_t)sizeof(int32_t);
    int64_t v_start = align_up(k_end, (int64_t)_Alignof(int64_t));
    if (v_start > a->cap || n > (a->cap - v_start) / (int64_t)sizeof(int64_t)) stop_now();
    int64_t v_end = v_start + n * (int64_t)sizeof(int64_t);
    a->used = v_end;
    uint32_t *table = (uint32_t *)(a->base + t_start);
    if (b > 0) memset(table, 0, (size_t)b * sizeof(uint32_t));
    I32I64Map m;
    m.table = table;
    m.keys = (int32_t *)(a->base + k_start);
    m.values = (int64_t *)(a->base + v_start);
    m.len = 0;
    m.cap = n;
    m.mask = b > 0 ? (uint32_t)(b - 1u) : 0u;
    return m;
}

static inline OptI64 map_get(const I32I64Map *m, int32_t k) {
    OptI64 out;
    if (m->len == 0) {
        out.tag = 0;
        return out;
    }
    uint32_t mask = m->mask;
    uint32_t slot = hash_i32(k) & mask;
    for (;;) {
        uint32_t entry = m->table[slot];
        if (entry == 0) {
            out.tag = 0;
            return out;
        }
        uint32_t row = entry - 1u;
        if (m->keys[row] == k) {
            out.tag = 1;
            out.val = m->values[row];
            return out;
        }
        slot = (slot + 1u) & mask;
    }
}

static inline OptI64 map_put(I32I64Map *m, int32_t k, int64_t v) {
    OptI64 out;
    if (m->cap == 0) stop_now();
    uint32_t mask = m->mask;
    uint32_t slot = hash_i32(k) & mask;
    for (;;) {
        uint32_t entry = m->table[slot];
        if (entry == 0) {
            if (m->len >= m->cap) stop_now();
            uint32_t row = (uint32_t)m->len;
            m->keys[row] = k;
            m->values[row] = v;
            m->table[slot] = row + 1u;
            m->len = (int64_t)(row + 1u);
            out.tag = 0;
            return out;
        }
        uint32_t row = entry - 1u;
        if (m->keys[row] == k) {
            out.tag = 1;
            out.val = m->values[row];
            m->values[row] = v;
            return out;
        }
        slot = (slot + 1u) & mask;
    }
}

static inline OptI64 map_remove(I32I64Map *m, int32_t k) {
    OptI64 out;
    if (m->len == 0) {
        out.tag = 0;
        return out;
    }
    uint32_t mask = m->mask;
    uint32_t slot = hash_i32(k) & mask;
    uint32_t row;
    for (;;) {
        uint32_t entry = m->table[slot];
        if (entry == 0) {
            out.tag = 0;
            return out;
        }
        row = entry - 1u;
        if (m->keys[row] == k) {
            break;
        }
        slot = (slot + 1u) & mask;
    }
    out.tag = 1;
    out.val = m->values[row];

    uint32_t hole = slot;
    uint32_t cur = (hole + 1u) & mask;
    for (;;) {
        uint32_t entry = m->table[cur];
        if (entry == 0) break;
        uint32_t home = hash_i32(m->keys[entry - 1u]) & mask;
        if (((hole - home) & mask) < ((cur - home) & mask)) {
            m->table[hole] = entry;
            hole = cur;
        }
        cur = (cur + 1u) & mask;
    }
    m->table[hole] = 0;

    uint32_t last = (uint32_t)(m->len - 1);
    m->len = (int64_t)last;
    if (row != last) {
        int32_t moved_key = m->keys[last];
        m->keys[row] = moved_key;
        m->values[row] = m->values[last];
        uint32_t ms = hash_i32(moved_key) & mask;
        while (m->table[ms] != last + 1u) {
            ms = (ms + 1u) & mask;
        }
        m->table[ms] = row + 1u;
    }
    return out;
}

static I32Slice alloc_zeroed_i32(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(int32_t));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(int32_t)) stop_now();
    a->used = start + n * (int64_t)sizeof(int32_t);
    int32_t *p = (int32_t *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(int32_t));
    I32Slice s = {p, n};
    return s;
}

static int64_t lookup_pass(const I32I64Map *m, I32Slice lookup_keys, int64_t frame) {
    uint64_t acc = 0;
    int64_t found = 0;
    int64_t absent = 0;
    for (int64_t i = 0; i < lookup_keys.len; i++) {
        OptI64 res = map_get(m, lookup_keys.p[i]);
        if (res.tag == 1) {
            acc = acc * 31u + (uint64_t)res.val;
            found = chk_add_i64(found, 1);
        } else {
            acc = acc * 31u + (uint64_t)frame;
            absent = chk_add_i64(absent, 1);
        }
    }
    return (int64_t)(acc + ((uint64_t)found - (uint64_t)absent));
}

static int64_t replace_pass(I32I64Map *m, I32Slice live_keys, int64_t offset, int64_t batch, int64_t frame) {
    uint64_t replaced = 0;
    int64_t n = live_keys.len;
    if (n == 0) return 0;
    for (int64_t k = 0; k < batch; k++) {
        int64_t pos = chk_rem_zero_i64(chk_add_i64(offset, k), n);
        int32_t key = live_keys.p[chk_idx(pos, live_keys.len)];
        int64_t next_val = (int64_t)((uint64_t)(int64_t)key * 7u + (uint64_t)chk_add_i64(frame, k));
        OptI64 res = map_put(m, key, next_val);
        if (res.tag == 1) {
            replaced += (uint64_t)res.val;
        }
    }
    return (int64_t)replaced;
}

static int64_t churn_pass(I32I64Map *m, I32Slice live_keys, int64_t offset, int64_t batch, int64_t frame) {
    uint64_t removed_sum = 0;
    int64_t n = live_keys.len;
    if (n == 0) return 0;
    for (int64_t k = 0; k < batch; k++) {
        int64_t pos = chk_rem_zero_i64(chk_add_i64(offset, k), n);
        OptI64 res = map_remove(m, live_keys.p[chk_idx(pos, live_keys.len)]);
        if (res.tag == 1) {
            removed_sum += (uint64_t)res.val;
        }
    }
    for (int64_t k = 0; k < batch; k++) {
        int64_t rev = chk_sub_i64(chk_sub_i64(batch, 1), k);
        int64_t pos = chk_rem_zero_i64(chk_add_i64(offset, rev), n);
        int32_t key = live_keys.p[chk_idx(pos, live_keys.len)];
        int64_t val = (int64_t)(removed_sum + ((uint64_t)(int64_t)key * 3u + (uint64_t)chk_add_i64(frame, k)));
        (void)map_put(m, key, val);
    }
    return (int64_t)removed_sum;
}

static int64_t decay_values(I64Slice values, int64_t delta) {
    uint64_t acc = 0;
    for (int64_t i = 0; i < values.len; i++) {
        int64_t v = (int64_t)((uint64_t)values.p[i] + (uint64_t)delta);
        values.p[i] = v;
        acc += (uint64_t)v;
    }
    return (int64_t)acc;
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    int64_t cap_bytes = COUNT * 36 + 1024;
    if (cap_bytes < 0 || cap_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
    uint8_t *buf = (uint8_t *)malloc((size_t)cap_bytes);
    if (buf == NULL) _Exit(104);
    chd_open += cap_bytes;
    Arena mem = {buf, cap_bytes, 0};

    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    int64_t checksum = 0;

    I32I64Map m = map_alloc(&mem, COUNT);
    I32Slice live_keys = alloc_zeroed_i32(&mem, COUNT);
    I32Slice lookup_keys = alloc_zeroed_i32(&mem, COUNT);
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    uint32_t key_bias = (uint32_t)bias;
    for (int64_t i = 0; i < COUNT; i++) {
        uint32_t id = (uint32_t)i + key_bias;
        int32_t key = mix_key(id);
        int64_t val = (i * 17) % 1000 + 1 + bias;
        (void)map_put(&m, key, val);
        live_keys.p[chk_idx(i, live_keys.len)] = key;
        if (i % 4 == 0) {
            uint32_t miss_id = (uint32_t)(COUNT + i) + key_bias;
            lookup_keys.p[chk_idx(i, lookup_keys.len)] = mix_key(miss_id);
        } else {
            lookup_keys.p[chk_idx(i, lookup_keys.len)] = key;
        }
    }

    int64_t rng = 123456789 + bias;
    int64_t sh = COUNT - 1;
    while (sh > 0) {
        rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
        int64_t j = chk_rem_i64(rng, chk_add_i64(sh, 1));
        int32_t tmp = lookup_keys.p[chk_idx(sh, lookup_keys.len)];
        lookup_keys.p[chk_idx(sh, lookup_keys.len)] = lookup_keys.p[chk_idx(j, lookup_keys.len)];
        lookup_keys.p[chk_idx(j, lookup_keys.len)] = tmp;
        sh = chk_sub_i64(sh, 1);
    }
    sh = COUNT - 1;
    while (sh > 0) {
        rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
        int64_t j = chk_rem_i64(rng, chk_add_i64(sh, 1));
        int32_t tmp = live_keys.p[chk_idx(sh, live_keys.len)];
        live_keys.p[chk_idx(sh, live_keys.len)] = live_keys.p[chk_idx(j, live_keys.len)];
        live_keys.p[chk_idx(j, live_keys.len)] = tmp;
        sh = chk_sub_i64(sh, 1);
    }

    int64_t batch = COUNT >= 10 ? COUNT / 10 : (COUNT > 0 ? 1 : 0);
    uint64_t frame_acc = 0;
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t offset = 0;
        int64_t replace_offset = 0;
        if (COUNT > 0) {
            offset = (frame * batch) % COUNT;
            replace_offset = chk_add_i64(offset, batch) % COUNT;
        }
        int64_t delta = (frame % 5) - 2;
        int64_t t0 = clock_ns();
        if (chd_used + COST_LOOKUP_PASS > CHD_BUDGET) stop_now();
        chd_used += COST_LOOKUP_PASS;
        int64_t a = lookup_pass(&m, lookup_keys, frame);
        chd_used -= COST_LOOKUP_PASS;

        if (chd_used + COST_REPLACE_PASS > CHD_BUDGET) stop_now();
        chd_used += COST_REPLACE_PASS;
        int64_t b = replace_pass(&m, live_keys, replace_offset, batch, frame);
        chd_used -= COST_REPLACE_PASS;

        if (chd_used + COST_CHURN_PASS > CHD_BUDGET) stop_now();
        chd_used += COST_CHURN_PASS;
        int64_t c = churn_pass(&m, live_keys, offset, batch, frame);
        chd_used -= COST_CHURN_PASS;

        I64Slice vals = {m.values, m.len};
        if (chd_used + COST_DECAY_VALUES > CHD_BUDGET) stop_now();
        chd_used += COST_DECAY_VALUES;
        int64_t d = decay_values(vals, delta);
        chd_used -= COST_DECAY_VALUES;

        frame_acc = frame_acc * 31u + (((uint64_t)a + (uint64_t)b) + ((uint64_t)c + (uint64_t)d));
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    uint64_t row_digest = 0;
    for (int64_t i = 0; i < m.len; i++) {
        int32_t k = m.keys[chk_idx(i, m.len)];
        int64_t v = m.values[chk_idx(i, m.len)];
        row_digest = row_digest * 131u + (uint64_t)(int64_t)k;
        row_digest = row_digest * 131u + (uint64_t)v;
    }
    checksum = (int64_t)(frame_acc + row_digest);

    chd_open -= cap_bytes;
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRId64 "\n", checksum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
