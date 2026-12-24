#include "common.h"

#define COUNT 1000000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
/* Rule 11.3: main = 256 base + (132 + 8*MEASURED_FRAMES) locals/arena + (610 + 8*MEASURED_FRAMES) exprs/mode-args = 998 + 16*MEASURED_FRAMES */
#define COST_MAIN ((int64_t)(998 + 16 * MEASURED_FRAMES))
/* Rule 11.3: axpy = 256 base + 36 params + 8 locals + 44 exprs = 344 */
#define COST_AXPY ((int64_t)344)
/* Rule 11.3: smooth3 = 256 base + 32 params + 16 locals + 149 exprs = 453 */
#define COST_SMOOTH3 ((int64_t)453)

static int64_t chd_used = 0;

typedef struct {
    float *ptr;
    int64_t len;
} f32_slice;

static void axpy(f32_slice xs, f32_slice ys, float k) {
    for (int64_t i = 0; i < ys.len; i++) {
        ys.ptr[chk_idx(i, ys.len)] += k * xs.ptr[chk_idx(i, xs.len)];
    }
}

static void smooth3(f32_slice src, f32_slice dst) {
    int64_t n = dst.len;
    if (n <= 2) {
        return;
    }
    int64_t end = chk_sub_i64(n, 1);
    for (int64_t i = 1; i < end; i++) {
        float a = src.ptr[chk_idx(chk_sub_i64(i, 1), src.len)];
        float b = src.ptr[chk_idx(i, src.len)];
        float c = src.ptr[chk_idx(chk_add_i64(i, 1), src.len)];
        dst.ptr[chk_idx(i, dst.len)] = (a + b + c) / 3.0f;
    }
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    float *buf = (float *)calloc((size_t)COUNT * 2u, sizeof(float));
    if (buf == NULL) {
        stop_now();
    }
    f32_slice xs = {buf, COUNT};
    f32_slice ys = {buf + COUNT, COUNT};

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < xs.len; i++) {
        xs.ptr[chk_idx(i, xs.len)] = (float)chk_add_i64(chk_rem_i64(i, 1024), bias) * 0.25f + 0.1f;
        ys.ptr[chk_idx(i, ys.len)] = (float)chk_add_i64(chk_rem_i64(i, 512), bias) * 0.125f;
    }

    // Each frame smooths ys back into xs, which the next frame adds to ys:
    // every frame's result is used.
    const float k = 0.001f;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        if (chd_used + COST_AXPY > CHD_BUDGET) {
            stop_now();
        }
        chd_used += COST_AXPY;
        axpy(xs, ys, k);
        chd_used -= COST_AXPY;
        if (chd_used + COST_SMOOTH3 > CHD_BUDGET) {
            stop_now();
        }
        chd_used += COST_SMOOTH3;
        smooth3(ys, xs);
        chd_used -= COST_SMOOTH3;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    double sum = 0.0;
    for (int64_t i = 0; i < ys.len; i++) {
        sum += (double)ys.ptr[chk_idx(i, ys.len)] + (double)xs.ptr[chk_idx(i, xs.len)];
    }
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
