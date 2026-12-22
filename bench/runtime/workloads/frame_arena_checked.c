#define _DEFAULT_SOURCE
#define _DARWIN_C_SOURCE
#include "common.h"
#include <sys/mman.h>

#define COUNT 400000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define CHD_ARENA_REGION ((size_t)(1073741824ULL + 24ULL * 1024ULL * 1024ULL))

static uint8_t *chd_region = NULL;
static int64_t chd_open = 0;
static int64_t chd_top = 0;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

typedef struct {
    float *p;
    int64_t len;
} F32Slice;

typedef struct {
    int64_t *p;
    int64_t len;
} I64Slice;

typedef struct {
    float *p;
    int64_t len;
    int64_t cap;
} F32List;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static void ensure_region(void) {
    if (chd_region != NULL) return;
    int flags = MAP_PRIVATE;
#if defined(MAP_ANONYMOUS)
    flags |= MAP_ANONYMOUS;
#elif defined(MAP_ANON)
    flags |= MAP_ANON;
#else
#error "anonymous mmap flag (MAP_ANONYMOUS or MAP_ANON) is not defined"
#endif
#ifdef MAP_NORESERVE
    flags |= MAP_NORESERVE;
#endif
    void *p = mmap(NULL, CHD_ARENA_REGION, PROT_READ | PROT_WRITE, flags, -1, 0);
    if (p == MAP_FAILED) _Exit(104);
    chd_region = (uint8_t *)p;
}

static inline F32Slice alloc_zeroed_f32(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(float));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(float)) stop_now();
    a->used = start + n * (int64_t)sizeof(float);
    float *p = (float *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(float));
    F32Slice s = {p, n};
    return s;
}

static inline F32Slice alloc_filled_f32(Arena *a, int64_t n, float v) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(float));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(float)) stop_now();
    a->used = start + n * (int64_t)sizeof(float);
    float *p = (float *)(a->base + start);
    for (int64_t i = 0; i < n; i++) {
        p[i] = v;
    }
    F32Slice s = {p, n};
    return s;
}

static inline I64Slice alloc_zeroed_i64(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(int64_t));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(int64_t)) stop_now();
    a->used = start + n * (int64_t)sizeof(int64_t);
    int64_t *p = (int64_t *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(int64_t));
    I64Slice s = {p, n};
    return s;
}

static inline F32List alloc_list_f32(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(float));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(float)) stop_now();
    a->used = start + n * (int64_t)sizeof(float);
    float *p = (float *)(a->base + start);
    F32List l = {p, 0, n};
    return l;
}

static inline void list_append_f32(F32List *l, float v) {
    if (l->len == l->cap) stop_now();
    l->p[l->len] = v;
    l->len += 1;
}

static void *bench_main(void *arg) {
    (void)arg;
    int64_t cap_bytes = chk_add_i64(chk_mul_i64(COUNT, 20), 1024);
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    double total = 0.0;

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        float base = (float)chk_add_i64(chk_add_i64(frame % 100, 1), bias) * 0.1f;
        int64_t t0 = clock_ns();
        if (cap_bytes < 0 || cap_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
        ensure_region();
        int64_t saved_open = chd_open;
        int64_t saved_top = chd_top;
        int64_t aligned_top = align_up(chd_top, 8);
        Arena scratch = {chd_region + aligned_top, cap_bytes, 0};
        chd_open = saved_open + cap_bytes;
        chd_top = aligned_top + cap_bytes;

        F32Slice a = alloc_zeroed_f32(&scratch, COUNT);
        F32Slice b = alloc_filled_f32(&scratch, COUNT, base);
        I64Slice idx = alloc_zeroed_i64(&scratch, COUNT);
        F32List out = alloc_list_f32(&scratch, COUNT);
        for (int64_t i = 0; i < COUNT; i++) {
            float v = b.p[chk_idx(i, b.len)] + (float)(i % 256) * 0.01f;
            a.p[chk_idx(i, a.len)] += v;
            idx.p[chk_idx(i, idx.len)] = chk_add_i64(chk_mul_i64(i, 3), 1) % COUNT;
            list_append_f32(&out, v);
        }
        double frame_sum = 0.0;
        for (int64_t i = 0; i < out.len; i++) {
            int64_t k = idx.p[chk_idx(i, idx.len)];
            frame_sum += (double)(out.p[chk_idx(i, out.len)] + a.p[chk_idx(k, a.len)]);
        }
        total += frame_sum;

        chd_open = saved_open;
        chd_top = saved_top;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    printf("%.17g\n", total);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
