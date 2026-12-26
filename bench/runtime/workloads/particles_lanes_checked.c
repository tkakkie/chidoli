#include "common.h"

#define COUNT 500003
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
/* Rule 11.3: main = 256 base + (140 + 8*M) locals + (966 + 8*M) exprs/mode-args = 1362 + 16*M, M = MEASURED_FRAMES */
#define COST_MAIN ((int64_t)(1362 + 16 * MEASURED_FRAMES))
/* Rule 11.3: advance_axis = 256 base + 36 params + 112 locals + 671 exprs = 1075 */
#define COST_ADVANCE_AXIS ((int64_t)1075)
/* Rule 11.3: bounce_lanes = 256 base + 80 params + 537 locals + 2352 exprs = 3225 */
#define COST_BOUNCE_LANES ((int64_t)3225)

static int64_t chd_used = 0;

typedef float f32v4 __attribute__((vector_size(16)));
typedef int32_t i32v4 __attribute__((vector_size(16)));

typedef struct {
    float e[4];
} chd_f32x4;

typedef struct {
    float e[8];
} chd_f32x8;

typedef struct {
    int32_t e[4];
} chd_boolx4;

typedef struct {
    int32_t e[8];
} chd_boolx8;

typedef struct {
    float x;
    float y;
    float r;
} Post;

typedef struct {
    float *p;
    int64_t len;
} F32Slice;

typedef struct {
    const Post *p;
    int64_t len;
} PostSlice;

typedef struct {
    unsigned char *p;
    int64_t len;
} DotCols;

typedef struct {
    unsigned char *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static inline DotCols alloc_zeroed_dots(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    if (n == 0) {
        DotCols empty = {NULL, 0};
        return empty;
    }
    int64_t start = align_up(a->used, (int64_t)_Alignof(float));
    int64_t elem_size = 4 * (int64_t)sizeof(float);
    if (start > a->cap || n > (a->cap - start) / elem_size) stop_now();
    int64_t size = n * elem_size;
    a->used = start + size;
    unsigned char *p = a->base + start;
    memset(p, 0, (size_t)size);
    DotCols cols = {p, n};
    return cols;
}

static inline chd_f32x4 f32x4_filled(float x) {
    chd_f32x4 r = {{x, x, x, x}};
    return r;
}

static inline chd_f32x8 f32x8_filled(float x) {
    chd_f32x8 r = {{x, x, x, x, x, x, x, x}};
    return r;
}

static inline chd_f32x4 load4_chk(F32Slice s, int64_t i) {
    if (i < 0 || s.len < 4 || (uint64_t)i > (uint64_t)(s.len - 4)) stop_now();
    chd_f32x4 r;
    memcpy(r.e, s.p + i, 4 * sizeof(float));
    return r;
}

static inline void store4_chk(F32Slice s, int64_t i, chd_f32x4 v) {
    if (i < 0 || s.len < 4 || (uint64_t)i > (uint64_t)(s.len - 4)) stop_now();
    memcpy(s.p + i, v.e, 4 * sizeof(float));
}

static inline chd_f32x8 load8_chk(F32Slice s, int64_t i) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    chd_f32x8 r;
    memcpy(r.e, s.p + i, 8 * sizeof(float));
    return r;
}

static inline void store8_chk(F32Slice s, int64_t i, chd_f32x8 v) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    memcpy(s.p + i, v.e, 8 * sizeof(float));
}

static inline chd_f32x4 f32x4_add(chd_f32x4 a, chd_f32x4 b) {
    f32v4 va, vb, vr;
    memcpy(&va, a.e, 16);
    memcpy(&vb, b.e, 16);
    vr = va + vb;
    chd_f32x4 r;
    memcpy(r.e, &vr, 16);
    return r;
}

static inline chd_f32x4 f32x4_sub(chd_f32x4 a, chd_f32x4 b) {
    f32v4 va, vb, vr;
    memcpy(&va, a.e, 16);
    memcpy(&vb, b.e, 16);
    vr = va - vb;
    chd_f32x4 r;
    memcpy(r.e, &vr, 16);
    return r;
}

static inline chd_f32x4 f32x4_mul(chd_f32x4 a, chd_f32x4 b) {
    f32v4 va, vb, vr;
    memcpy(&va, a.e, 16);
    memcpy(&vb, b.e, 16);
    vr = va * vb;
    chd_f32x4 r;
    memcpy(r.e, &vr, 16);
    return r;
}

static inline chd_f32x4 f32x4_neg(chd_f32x4 a) {
    f32v4 va, vr;
    memcpy(&va, a.e, 16);
    vr = -va;
    chd_f32x4 r;
    memcpy(r.e, &vr, 16);
    return r;
}

static inline chd_boolx4 f32x4_lt(chd_f32x4 a, chd_f32x4 b) {
    f32v4 va, vb;
    memcpy(&va, a.e, 16);
    memcpy(&vb, b.e, 16);
    i32v4 vr = va < vb;
    chd_boolx4 r;
    memcpy(r.e, &vr, 16);
    return r;
}

static inline chd_boolx4 boolx4_or(chd_boolx4 a, chd_boolx4 b) {
    i32v4 va, vb, vr;
    memcpy(&va, a.e, 16);
    memcpy(&vb, b.e, 16);
    vr = va | vb;
    chd_boolx4 r;
    memcpy(r.e, &vr, 16);
    return r;
}

static inline chd_f32x4 f32x4_select(chd_boolx4 m, chd_f32x4 a, chd_f32x4 b) {
    i32v4 vm, va, vb, vr;
    memcpy(&vm, m.e, 16);
    memcpy(&va, a.e, 16);
    memcpy(&vb, b.e, 16);
    vr = (vm & va) | (~vm & vb);
    chd_f32x4 r;
    memcpy(r.e, &vr, 16);
    return r;
}

static inline chd_f32x8 f32x8_add(chd_f32x8 a, chd_f32x8 b) {
    f32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 + b0;
    r1 = a1 + b1;
    chd_f32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_f32x8 f32x8_sub(chd_f32x8 a, chd_f32x8 b) {
    f32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 - b0;
    r1 = a1 - b1;
    chd_f32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_f32x8 f32x8_mul(chd_f32x8 a, chd_f32x8 b) {
    f32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 * b0;
    r1 = a1 * b1;
    chd_f32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_f32x8 f32x8_neg(chd_f32x8 a) {
    f32v4 a0, a1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    r0 = -a0;
    r1 = -a1;
    chd_f32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_boolx8 f32x8_lt(chd_f32x8 a, chd_f32x8 b) {
    f32v4 a0, a1, b0, b1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    i32v4 r0 = a0 < b0;
    i32v4 r1 = a1 < b1;
    chd_boolx8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_boolx8 boolx8_or(chd_boolx8 a, chd_boolx8 b) {
    i32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 | b0;
    r1 = a1 | b1;
    chd_boolx8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_f32x8 f32x8_select(chd_boolx8 m, chd_f32x8 a, chd_f32x8 b) {
    i32v4 m0, m1, a0, a1, b0, b1, r0, r1;
    memcpy(&m0, m.e, 16);
    memcpy(&m1, m.e + 4, 16);
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = (m0 & a0) | (~m0 & b0);
    r1 = (m1 & a1) | (~m1 & b1);
    chd_f32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static void advance_axis(F32Slice pos, F32Slice vel, float dt) {
    chd_f32x8 step8 = f32x8_filled(dt);
    chd_f32x4 step4 = f32x4_filled(dt);
    int64_t eight_end = pos.len - pos.len / 4;
    int64_t i = 0;
    while (i <= eight_end - 8) {
        chd_f32x8 next = f32x8_add(load8_chk(pos, i), f32x8_mul(load8_chk(vel, i), step8));
        store8_chk(pos, i, next);
        i = chk_add_i64(i, 8);
    }
    while (i <= pos.len - 4) {
        chd_f32x4 next = f32x4_add(load4_chk(pos, i), f32x4_mul(load4_chk(vel, i), step4));
        store4_chk(pos, i, next);
        i = chk_add_i64(i, 4);
    }
    while (i < pos.len) {
        pos.p[chk_idx(i, pos.len)] += vel.p[chk_idx(i, vel.len)] * dt;
        i = chk_add_i64(i, 1);
    }
}

static void bounce_lanes(F32Slice xs, F32Slice ys, F32Slice vxs, F32Slice vys, PostSlice posts) {
    int64_t eight_end = xs.len - xs.len / 4;
    int64_t i = 0;
    while (i <= eight_end - 8) {
        chd_f32x8 x = load8_chk(xs, i);
        chd_f32x8 y = load8_chk(ys, i);
        chd_f32x8 vx = load8_chk(vxs, i);
        chd_f32x8 vy = load8_chk(vys, i);
        chd_boolx8 hit = {{0, 0, 0, 0, 0, 0, 0, 0}};
        for (int64_t k = 0; k < posts.len; k++) {
            chd_f32x8 px = f32x8_filled(posts.p[k].x);
            chd_f32x8 py = f32x8_filled(posts.p[k].y);
            chd_f32x8 rr = f32x8_filled(posts.p[k].r * posts.p[k].r);
            chd_f32x8 dx = f32x8_sub(x, px);
            chd_f32x8 dy = f32x8_sub(y, py);
            hit = boolx8_or(hit, f32x8_lt(f32x8_add(f32x8_mul(dx, dx), f32x8_mul(dy, dy)), rr));
        }
        store8_chk(vxs, i, f32x8_select(hit, f32x8_neg(vx), vx));
        store8_chk(vys, i, f32x8_select(hit, f32x8_neg(vy), vy));
        i = chk_add_i64(i, 8);
    }
    while (i <= xs.len - 4) {
        chd_f32x4 x = load4_chk(xs, i);
        chd_f32x4 y = load4_chk(ys, i);
        chd_f32x4 vx = load4_chk(vxs, i);
        chd_f32x4 vy = load4_chk(vys, i);
        chd_boolx4 hit = {{0, 0, 0, 0}};
        for (int64_t k = 0; k < posts.len; k++) {
            chd_f32x4 px = f32x4_filled(posts.p[k].x);
            chd_f32x4 py = f32x4_filled(posts.p[k].y);
            chd_f32x4 rr = f32x4_filled(posts.p[k].r * posts.p[k].r);
            chd_f32x4 dx = f32x4_sub(x, px);
            chd_f32x4 dy = f32x4_sub(y, py);
            hit = boolx4_or(hit, f32x4_lt(f32x4_add(f32x4_mul(dx, dx), f32x4_mul(dy, dy)), rr));
        }
        store4_chk(vxs, i, f32x4_select(hit, f32x4_neg(vx), vx));
        store4_chk(vys, i, f32x4_select(hit, f32x4_neg(vy), vy));
        i = chk_add_i64(i, 4);
    }
    while (i < xs.len) {
        float x = xs.p[chk_idx(i, xs.len)];
        float y = ys.p[chk_idx(i, ys.len)];
        int hit = 0;
        for (int64_t k = 0; k < posts.len; k++) {
            float dx = x - posts.p[k].x;
            float dy = y - posts.p[k].y;
            hit = hit || (dx * dx + dy * dy < posts.p[k].r * posts.p[k].r);
        }
        if (hit) {
            vxs.p[chk_idx(i, vxs.len)] = -vxs.p[chk_idx(i, vxs.len)];
            vys.p[chk_idx(i, vys.len)] = -vys.p[chk_idx(i, vys.len)];
        }
        i = chk_add_i64(i, 1);
    }
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    const Post posts_arr[2] = {
        {4.0f, 2.0f, 3.0f},
        {12.0f, 6.0f, 4.0f},
    };
    PostSlice posts = {posts_arr, 2};

    int64_t cap_bytes = COUNT * 16 + 128;
    unsigned char *buf = (unsigned char *)calloc(1u, (size_t)cap_bytes);
    if (buf == NULL) {
        stop_now();
    }
    Arena mem = {buf, cap_bytes, 0};
    DotCols ps = alloc_zeroed_dots(&mem, COUNT);

    float *x_c = NULL;
    float *y_c = NULL;
    float *vx_c = NULL;
    float *vy_c = NULL;
    if (ps.len > 0) {
        x_c = (float *)(void *)(ps.p + 0);
        y_c = (float *)(void *)(ps.p + ps.len * (int64_t)sizeof(float));
        vx_c = (float *)(void *)(ps.p + ps.len * 2 * (int64_t)sizeof(float));
        vy_c = (float *)(void *)(ps.p + ps.len * 3 * (int64_t)sizeof(float));
    }

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < ps.len; i++) {
        x_c[i] = (float)(i % 16 + bias) * 1.0f;
        y_c[i] = (float)(i % 16 + bias) * 0.5f;
        vx_c[i] = (float)(i % 7 + 1 + bias) * 0.5f;
        vy_c[i] = (float)(i % 5 + 1 + bias) * 0.25f;
    }

    F32Slice xs = {x_c, ps.len};
    F32Slice ys = {y_c, ps.len};
    F32Slice vxs = {vx_c, ps.len};
    F32Slice vys = {vy_c, ps.len};

    const float dt = 0.016f;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        if (chd_used + COST_ADVANCE_AXIS > CHD_BUDGET) stop_now();
        chd_used += COST_ADVANCE_AXIS;
        advance_axis(xs, vxs, dt);
        chd_used -= COST_ADVANCE_AXIS;
        if (chd_used + COST_ADVANCE_AXIS > CHD_BUDGET) stop_now();
        chd_used += COST_ADVANCE_AXIS;
        advance_axis(ys, vys, dt);
        chd_used -= COST_ADVANCE_AXIS;
        if (chd_used + COST_BOUNCE_LANES > CHD_BUDGET) stop_now();
        chd_used += COST_BOUNCE_LANES;
        bounce_lanes(xs, ys, vxs, vys, posts);
        chd_used -= COST_BOUNCE_LANES;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    double sum = 0.0;
    for (int64_t i = 0; i < ps.len; i++) {
        sum += (double)x_c[i] + (double)y_c[i] * 2.0 +
               (double)vx_c[i] * 4.0 + (double)vy_c[i] * 8.0;
    }
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
