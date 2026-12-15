#include "common.h"

#define COUNT 1000000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

static void *bench_main(void *arg) {
    (void)arg;
    float xs[COUNT], ys[COUNT], vxs[COUNT], vys[COUNT];
    memset(xs, 0, sizeof(xs));
    memset(ys, 0, sizeof(ys));
    memset(vxs, 0, sizeof(vxs));
    memset(vys, 0, sizeof(vys));
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < COUNT; i++) {
        xs[chk_idx(i, COUNT)] = (float)chk_add_i64(i, bias) * 0.25f;
        ys[chk_idx(i, COUNT)] = (float)chk_add_i64(i, bias) * 0.125f;
        vxs[chk_idx(i, COUNT)] = (float)chk_add_i64(chk_rem_i64(i, 1024), bias) * 0.5f + 0.1f;
        vys[chk_idx(i, COUNT)] = (float)chk_add_i64(chk_rem_i64(i, 512), bias) * 0.25f + 1.0f;
    }

    const float dt = 0.016f;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        for (int64_t i = 0; i < COUNT; i++) {
            xs[chk_idx(i, COUNT)] += vxs[chk_idx(i, COUNT)] * dt;
            ys[chk_idx(i, COUNT)] += vys[chk_idx(i, COUNT)] * dt;
        }
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    double sum = 0.0;
    for (int64_t i = 0; i < COUNT; i++) {
        sum += (double)xs[chk_idx(i, COUNT)] + (double)ys[chk_idx(i, COUNT)] +
               (double)vxs[chk_idx(i, COUNT)] + (double)vys[chk_idx(i, COUNT)];
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
