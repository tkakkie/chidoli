#include "common.h"

#define COUNT 64000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define SLOT_FREE_BIT ((uint32_t)0x80000000u)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

static int64_t chd_open = 0;
static uint32_t chd_pool_count = 0;

typedef struct {
    double x, y, z, w;
    double vx, vy, vz, vw;
    double ax, ay, az, aw;
    double tx, ty, tz, tw;
    double s0, s1, s2, s3, s4, s5, s6, s7;
    int64_t id, state, ticks, score;
} Agent;

typedef struct {
    uint32_t id;
    uint32_t slot;
    uint32_t gen;
} chd_handle;

typedef struct {
    uint32_t gen;
    uint32_t row;
    uint32_t owner;
} chd_slot;

typedef struct {
    Agent *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
} AgentPool;

typedef struct {
    uint32_t tag;
    Agent val;
} OptAgent;

typedef struct {
    chd_handle *p;
    int64_t len;
} HandleSlice;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static AgentPool pool_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(chd_slot)) stop_now();
    int64_t r = align_up(s + n * (int64_t)sizeof(chd_slot), 8);
    if (r > a->cap || n > (a->cap - r) / (int64_t)sizeof(Agent)) stop_now();
    if (chd_pool_count >= UINT32_MAX) stop_now();
    a->used = r + n * (int64_t)sizeof(Agent);
    chd_pool_count += 1;
    AgentPool p;
    p.rows = (Agent *)(a->base + r);
    p.slots = (chd_slot *)(a->base + s);
    p.len = 0;
    p.cap = (uint32_t)n;
    p.id = chd_pool_count;
    p.free = SLOT_NONE;
    p.fresh = 0;
    return p;
}

static chd_handle pool_insert(AgentPool *p, Agent v) {
    uint32_t s;
    if (p->free != SLOT_NONE) {
        s = p->free;
        uint32_t next = p->slots[s].row;
        p->free = (next == SLOT_NONE) ? SLOT_NONE : (next & ~SLOT_FREE_BIT);
    } else if (p->fresh < p->cap) {
        s = p->fresh;
        p->fresh += 1;
        p->slots[s].gen = 1;
    } else {
        stop_now();
    }
    uint32_t r = p->len;
    p->rows[r] = v;
    p->slots[s].row = r;
    p->slots[r].owner = s;
    p->len = r + 1;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static inline OptAgent pool_get(const AgentPool *p, chd_handle h) {
    OptAgent out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    out.tag = 1;
    out.val = p->rows[e.row];
    return out;
}

static inline OptAgent pool_set(AgentPool *p, chd_handle h, Agent v) {
    OptAgent out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    out.tag = 1;
    out.val = p->rows[e.row];
    p->rows[e.row] = v;
    return out;
}

static HandleSlice alloc_zeroed_handles(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(chd_handle));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(chd_handle)) stop_now();
    a->used = start + n * (int64_t)sizeof(chd_handle);
    chd_handle *p = (chd_handle *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(chd_handle));
    HandleSlice s = {p, n};
    return s;
}

static void *bench_main(void *arg) {
    (void)arg;
    int64_t cap_bytes = chk_add_i64(chk_mul_i64(COUNT, 248), 1024);
    if (cap_bytes < 0 || cap_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
    uint8_t *buf = (uint8_t *)malloc((size_t)cap_bytes);
    if (buf == NULL) _Exit(104);
    chd_open += cap_bytes;
    Arena mem = {buf, cap_bytes, 0};

    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    double total = 0.0;

    AgentPool pool = pool_alloc(&mem, COUNT);
    HandleSlice handles = alloc_zeroed_handles(&mem, COUNT);
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < COUNT; i++) {
        double f = (double)chk_add_i64(chk_add_i64(chk_mul_i64(i, 17) % 1000, 1), bias) * 0.05;
        double v = (double)chk_add_i64(chk_sub_i64(i % 11, 5), bias) * 0.1;
        Agent a = {
            f, f * 0.5, f * 0.25, 1.0,
            v, v * 0.5, v * 0.25, 0.01,
            0.02, -0.01, 0.005, 0.0,
            f + 1.0, f + 2.0, f + 3.0, 1.0,
            f * 0.1, f * 0.2, f * 0.3, f * 0.4,
            f * 0.5, f * 0.6, f * 0.7, f * 0.8,
            chk_add_i64(chk_add_i64(i, 1), bias),
            chk_add_i64(chk_add_i64(i % 7, 1), bias),
            bias,
            chk_add_i64(i % 19, bias)
        };
        handles.p[chk_idx(i, handles.len)] = pool_insert(&pool, a);
    }

    int64_t rng = chk_add_i64(246813579, bias);
    int64_t sh = chk_sub_i64(COUNT, 1);
    while (sh > 0) {
        rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
        int64_t j = chk_rem_i64(rng, chk_add_i64(sh, 1));
        chd_handle tmp = handles.p[chk_idx(sh, handles.len)];
        handles.p[chk_idx(sh, handles.len)] = handles.p[chk_idx(j, handles.len)];
        handles.p[chk_idx(j, handles.len)] = tmp;
        sh = chk_sub_i64(sh, 1);
    }

    const double dt = 0.016;
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        double acc = 0.0;
        for (int64_t i = 0; i < handles.len; i++) {
            OptAgent res = pool_get(&pool, handles.p[chk_idx(i, handles.len)]);
            if (res.tag == 1) {
                Agent updated = res.val;
                updated.x += updated.vx * dt;
                updated.y += updated.vy * dt;
                updated.z += updated.vz * dt;
                updated.s0 += updated.x * 0.001;
                updated.ticks = chk_add_i64(updated.ticks, 1);
                updated.score = chk_add_i64(updated.score, updated.state);
                OptAgent prev = pool_set(&pool, handles.p[chk_idx(i, handles.len)], updated);
                if (prev.tag == 1) {
                    acc += prev.val.s0;
                }
            }
        }
        total += acc;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t r = 0; r < (int64_t)pool.len; r++) {
        Agent a = pool.rows[chk_idx(r, (int64_t)pool.len)];
        total += a.x + a.y + a.z + a.w +
                 a.vx + a.vy + a.vz + a.vw +
                 a.ax + a.ay + a.az + a.aw +
                 a.tx + a.ty + a.tz + a.tw +
                 a.s0 + a.s1 + a.s2 + a.s3 +
                 a.s4 + a.s5 + a.s6 + a.s7 +
                 (double)a.id + (double)a.state + (double)a.ticks + (double)a.score;
    }

    chd_open -= cap_bytes;
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    printf("%.17g\n", total);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
