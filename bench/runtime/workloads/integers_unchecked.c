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
        a[i] = (i % 97) + 1 + bias;
        b[i] = (i % 89) + 1 + bias;
    }

    int64_t total = 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        int64_t acc = 0;
        for (int64_t i = 0; i < COUNT; i++) {
            acc += a[i] * b[i] + a[i];
        }
        a[frame % COUNT] = (acc % 97) + 1;
        b[frame % COUNT] = (acc % 89) + 1;
        total += acc % 1000003;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
    }

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    int64_t sum = total;
    for (int64_t i = 0; i < COUNT; i++) {
        sum += a[i] + b[i];
    }
    printf("%" PRId64 "\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
