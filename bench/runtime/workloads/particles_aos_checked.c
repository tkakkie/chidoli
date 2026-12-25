#include "common.h"

#define COUNT 1000000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

typedef struct {
    float x, y, vx, vy;
} Particle;

static void *bench_main(void *arg) {
    (void)arg;
    Particle particles[COUNT];
    memset(particles, 0, sizeof(particles));
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < COUNT; i++) {
        particles[i].x = (float)(i + bias) * 0.25f;
        particles[i].y = (float)(i + bias) * 0.125f;
        particles[i].vx = (float)(i % 1024 + bias) * 0.5f + 0.1f;
        particles[i].vy = (float)(i % 512 + bias) * 0.25f + 1.0f;
    }

    const float dt = 0.016f;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        for (int64_t i = 0; i < COUNT; i++) {
            particles[i].x += particles[i].vx * dt;
            particles[i].y += particles[i].vy * dt;
        }
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    double sum = 0.0;
    for (int64_t i = 0; i < COUNT; i++) {
        sum += (double)particles[i].x + (double)particles[i].y * 2.0 +
               (double)particles[i].vx * 4.0 + (double)particles[i].vy * 8.0;
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
