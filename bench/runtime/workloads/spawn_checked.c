#include "common.h"

#define COUNT 160000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define SLOT_FREE_BIT ((uint32_t)0x80000000u)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

static int64_t chd_open = 0;
static uint32_t chd_pool_count = 0;

typedef struct {
    float x;
    float y;
    float vx;
    float vy;
    int64_t hp;
} Entity;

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
    Entity *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
} EntityPool;

typedef struct {
    uint32_t tag;
    Entity val;
} OptEntity;

typedef struct {
    chd_handle *p;
    int64_t len;
} HandleSlice;

typedef struct {
    int64_t *p;
    int64_t len;
} I64Slice;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static EntityPool pool_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(chd_slot)) stop_now();
    int64_t r = align_up(s + n * (int64_t)sizeof(chd_slot), 8);
    if (r > a->cap || n > (a->cap - r) / (int64_t)sizeof(Entity)) stop_now();
    if (chd_pool_count >= UINT32_MAX) stop_now();
    a->used = r + n * (int64_t)sizeof(Entity);
    chd_pool_count += 1;
    EntityPool p;
    p.rows = (Entity *)(a->base + r);
    p.slots = (chd_slot *)(a->base + s);
    p.len = 0;
    p.cap = (uint32_t)n;
    p.id = chd_pool_count;
    p.free = SLOT_NONE;
    p.fresh = 0;
    return p;
}

static inline chd_handle pool_insert(EntityPool *p, Entity v) {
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

static inline OptEntity pool_remove(EntityPool *p, chd_handle h) {
    OptEntity out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    uint32_t r = e.row;
    uint32_t last = p->len - 1;
    out.tag = 1;
    out.val = p->rows[r];
    if (r != last) {
        p->rows[r] = p->rows[last];
        uint32_t moved_slot = p->slots[last].owner;
        p->slots[moved_slot].row = r;
        p->slots[r].owner = moved_slot;
    }
    p->len = last;
    uint32_t next_gen = e.gen + 1;
    p->slots[h.slot].gen = next_gen;
    if (next_gen == UINT32_MAX) {
        p->slots[h.slot].row = SLOT_NONE;
    } else {
        p->slots[h.slot].row = p->free | SLOT_FREE_BIT;
        p->free = h.slot;
    }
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

static I64Slice alloc_zeroed_i64(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(int64_t));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(int64_t)) stop_now();
    a->used = start + n * (int64_t)sizeof(int64_t);
    int64_t *p = (int64_t *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(int64_t));
    I64Slice s = {p, n};
    return s;
}

static void *bench_main(void *arg) {
    (void)arg;
    int64_t cap_bytes = chk_add_i64(chk_mul_i64(COUNT, 56), 1024);
    if (cap_bytes < 0 || cap_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
    uint8_t *buf = (uint8_t *)malloc((size_t)cap_bytes);
    if (buf == NULL) _Exit(104);
    chd_open += cap_bytes;
    Arena mem = {buf, cap_bytes, 0};

    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    double sum = 0.0;

    EntityPool pool = pool_alloc(&mem, COUNT);
    HandleSlice handles = alloc_zeroed_handles(&mem, COUNT);
    I64Slice perm = alloc_zeroed_i64(&mem, COUNT);
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < COUNT; i++) {
        float f = (float)chk_add_i64(chk_add_i64(chk_mul_i64(i, 13) % 1000, 1), bias) * 0.04f;
        Entity e;
        e.x = f;
        e.y = f * 0.5f;
        e.vx = (float)chk_add_i64(chk_sub_i64(i % 9, 4), bias) * 0.1f;
        e.vy = (float)chk_add_i64(chk_sub_i64(i % 7, 3), bias) * 0.1f;
        e.hp = chk_add_i64(chk_add_i64(i % 50, 10), bias);
        handles.p[chk_idx(i, handles.len)] = pool_insert(&pool, e);
        perm.p[chk_idx(i, perm.len)] = i;
    }

    int64_t rng = chk_add_i64(987654321, bias);
    int64_t sh = chk_sub_i64(COUNT, 1);
    while (sh > 0) {
        rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
        int64_t j = chk_rem_i64(rng, chk_add_i64(sh, 1));
        int64_t tmp = perm.p[chk_idx(sh, perm.len)];
        perm.p[chk_idx(sh, perm.len)] = perm.p[chk_idx(j, perm.len)];
        perm.p[chk_idx(j, perm.len)] = tmp;
        sh = chk_sub_i64(sh, 1);
    }

    int64_t batch = COUNT / 4;
    const float dt = 0.016f;
    int64_t total_removed = 0;
    double total_removed_pos = 0.0;
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t offset = chk_mul_i64(frame, batch) % COUNT;
        int64_t t0 = clock_ns();
        int64_t removed_hp = 0;
        double removed_pos = 0.0;
        for (int64_t k = 0; k < batch; k++) {
            int64_t pos = chk_add_i64(offset, k) % COUNT;
            int64_t idx = perm.p[chk_idx(pos, perm.len)];
            OptEntity res = pool_remove(&pool, handles.p[chk_idx(idx, handles.len)]);
            if (res.tag == 1) {
                removed_hp = chk_add_i64(removed_hp, res.val.hp);
                removed_pos += (double)(res.val.x + res.val.y);
            }
        }
        int64_t base_hp = chk_add_i64(removed_hp % 100, 10);
        for (int64_t k = 0; k < batch; k++) {
            int64_t rev = chk_sub_i64(chk_sub_i64(batch, 1), k);
            int64_t pos = chk_add_i64(offset, rev) % COUNT;
            int64_t idx = perm.p[chk_idx(pos, perm.len)];
            float f = (float)(chk_add_i64(idx, frame) % 1000) * 0.05f;
            Entity e;
            e.x = f;
            e.y = f * 0.5f;
            e.vx = 0.25f;
            e.vy = -0.125f;
            e.hp = chk_add_i64(base_hp, k % 17);
            handles.p[chk_idx(idx, handles.len)] = pool_insert(&pool, e);
        }
        for (int64_t i = 0; i < (int64_t)pool.len; i++) {
            int64_t ri = chk_idx(i, (int64_t)pool.len);
            pool.rows[ri].x += pool.rows[ri].vx * dt;
            pool.rows[ri].y += pool.rows[ri].vy * dt;
            pool.rows[ri].hp = chk_add_i64(pool.rows[ri].hp, 1);
        }
        total_removed = chk_add_i64(total_removed, removed_hp);
        total_removed_pos += removed_pos;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    sum = (double)total_removed + total_removed_pos;
    for (int64_t i = 0; i < (int64_t)pool.len; i++) {
        Entity e = pool.rows[chk_idx(i, (int64_t)pool.len)];
        sum += (double)e.x + (double)e.y + (double)e.vx + (double)e.vy + (double)e.hp;
    }

    chd_open -= cap_bytes;
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
