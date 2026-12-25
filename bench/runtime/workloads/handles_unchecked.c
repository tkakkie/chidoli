#include "common.h"

#define COUNT 400000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define SLOT_FREE_BIT ((uint32_t)0x80000000u)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

static uint32_t pool_count = 0;

typedef struct {
    float val;
    float weight;
    int64_t tag;
} Item;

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
    Item *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
} ItemPool;

typedef struct {
    uint32_t tag;
    Item val;
} OptItem;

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

static ItemPool pool_alloc(Arena *a, int64_t n) {
    int64_t s = align_up(a->used, 8);
    int64_t r = align_up(s + n * (int64_t)sizeof(chd_slot), 8);
    a->used = r + n * (int64_t)sizeof(Item);
    pool_count += 1;
    ItemPool p;
    p.rows = (Item *)(a->base + r);
    p.slots = (chd_slot *)(a->base + s);
    p.len = 0;
    p.cap = (uint32_t)n;
    p.id = pool_count;
    p.free = SLOT_NONE;
    p.fresh = 0;
    return p;
}

static chd_handle pool_insert(ItemPool *p, Item v) {
    uint32_t s;
    if (p->free != SLOT_NONE) {
        s = p->free;
        uint32_t next = p->slots[s].row;
        p->free = (next == SLOT_NONE) ? SLOT_NONE : (next & ~SLOT_FREE_BIT);
    } else {
        s = p->fresh;
        p->fresh += 1;
        p->slots[s].gen = 1;
    }
    uint32_t r = p->len;
    p->rows[r] = v;
    p->slots[s].row = r;
    p->slots[r].owner = s;
    p->len = r + 1;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static inline OptItem pool_get(const ItemPool *p, chd_handle h) {
    OptItem out;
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

static OptItem pool_remove(ItemPool *p, chd_handle h) {
    OptItem out;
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
    int64_t start = align_up(a->used, (int64_t)_Alignof(chd_handle));
    a->used = start + n * (int64_t)sizeof(chd_handle);
    chd_handle *p = (chd_handle *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(chd_handle));
    HandleSlice s = {p, n};
    return s;
}

static double lookup_pass(const ItemPool *pool, HandleSlice order, float scale) {
    double acc = 0.0;
    int64_t stale = 0;
    uint64_t mix = 0;
    for (int64_t i = 0; i < order.len; i++) {
        OptItem res = pool_get(pool, order.p[i]);
        if (res.tag == 1) {
            Item item = res.val;
            acc += (double)(item.val * scale + item.weight) + (double)item.tag;
            mix = mix * 31u + (uint64_t)item.tag;
        } else {
            stale += 1;
            acc -= 0.5;
            mix = mix * 31u;
        }
    }
    return acc + (double)stale * 0.25 + (double)((int64_t)mix % 1000003);
}

static void *bench_main(void *arg) {
    (void)arg;
    int64_t cap_bytes = COUNT * 40 + 1024;
    uint8_t *buf = (uint8_t *)malloc((size_t)cap_bytes);
    if (buf == NULL) _Exit(104);
    Arena mem = {buf, cap_bytes, 0};

    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    double total = 0.0;

    ItemPool pool = pool_alloc(&mem, COUNT);
    HandleSlice order = alloc_zeroed_handles(&mem, COUNT);
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < COUNT; i++) {
        Item it;
        it.val = (float)((i * 17) % 1000 + 1 + bias) * 0.25f;
        it.weight = (float)((i % 13) + 1 + bias) * 0.125f;
        it.tag = (i * 31) % 97 + 1 + bias;
        order.p[i] = pool_insert(&pool, it);
    }
    for (int64_t i = 0; i < COUNT; i++) {
        if (i % 4 == 0) {
            (void)pool_remove(&pool, order.p[i]);
        }
    }
    for (int64_t i = 0; i < COUNT; i++) {
        if (i % 8 == 0) {
            Item it;
            it.val = (float)((i * 19) % 1000 + 2 + bias) * 0.5f;
            it.weight = (float)((i % 11) + 1 + bias) * 0.25f;
            it.tag = (i * 29) % 89 + 2 + bias;
            (void)pool_insert(&pool, it);
        }
    }

    int64_t rng = 123456789 + bias;
    int64_t i = COUNT - 1;
    while (i > 0) {
        rng = (rng * 1103515245 + 12345) % 2147483647;
        int64_t j = rng % (i + 1);
        chd_handle tmp = order.p[i];
        order.p[i] = order.p[j];
        order.p[j] = tmp;
        i -= 1;
    }

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        float scale = 1.0f + (float)(frame % 7) * 0.01f;
        int64_t t0 = clock_ns();
        total += lookup_pass(&pool, order, scale);
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
    }

    for (int64_t r = 0; r < (int64_t)pool.len; r++) {
        Item it = pool.rows[r];
        total += (double)it.val + (double)it.weight + (double)it.tag;
    }

    int64_t order_digest = 0;
    for (int64_t k = 0; k < order.len; k++) {
        int64_t v = 0;
        OptItem res = pool_get(&pool, order.p[k]);
        if (res.tag == 1) {
            v = res.val.tag;
        }
        order_digest = (order_digest * 131 + v) % 2147483647;
    }
    total += (double)order_digest;

    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%.17g\n", total);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
