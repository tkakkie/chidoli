#include "common.h"

#define COUNT 500000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

static void *bench_main(void *arg) {
    (void)arg;
    int64_t a[COUNT], b[COUNT];
    memset(a, 0, sizeof(a));
    memset(b, 0, sizeof(b));
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < COUNT; i++) {
        a[chk_idx(i, COUNT)] = chk_add_i64(chk_add_i64(chk_rem_i64(i, 97), 1), bias);
        b[chk_idx(i, COUNT)] = chk_add_i64(chk_add_i64(chk_rem_i64(i, 89), 1), bias);
    }

    int64_t total = 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        int64_t acc = 0;
        for (int64_t i = 0; i < COUNT; i++) {
            int64_t av = a[chk_idx(i, COUNT)];
            int64_t bv = b[chk_idx(i, COUNT)];
            acc = chk_add_i64(acc, chk_add_i64(chk_mul_i64(av, bv), a[chk_idx(i, COUNT)]));
        }
        a[chk_idx(chk_rem_i64(frame, COUNT), COUNT)] = chk_add_i64(chk_rem_i64(acc, 97), 1);
        b[chk_idx(chk_rem_i64(frame, COUNT), COUNT)] = chk_add_i64(chk_rem_i64(acc, 89), 1);
        total = chk_add_i64(total, chk_rem_i64(acc, 1000003));
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    int64_t sum = total;
    for (int64_t i = 0; i < COUNT; i++) {
        sum = chk_add_i64(sum, chk_add_i64(a[chk_idx(i, COUNT)], b[chk_idx(i, COUNT)]));
    }
    printf("%" PRId64 "\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
