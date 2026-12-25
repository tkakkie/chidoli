#include "common.h"

#define COUNT 2000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

typedef struct {
    float x, y, vx, vy, r;
} Body;

static void *bench_main(void *arg) {
    (void)arg;
    Body bodies[COUNT];
    memset(bodies, 0, sizeof(bodies));
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < COUNT; i++) {
        bodies[i].x = (float)((i * 37) % 1000 + bias) * 0.04f;
        bodies[i].y = (float)((i * 73) % 1000 + bias) * 0.04f;
        bodies[i].vx = (float)((i % 21) - 10 + bias) * 0.15f;
        bodies[i].vy = (float)((i % 19) - 9 + bias) * 0.15f;
        bodies[i].r = (float)((i % 5) + 1 + bias) * 0.35f;
    }

    const float dt = 0.016f, bound = 40.0f;
    int64_t total_hits = 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        for (int64_t i = 0; i < COUNT; i++) {
            bodies[i].x += bodies[i].vx * dt;
            bodies[i].y += bodies[i].vy * dt;
            if (bodies[i].x < 0.0f || bodies[i].x > bound) {
                bodies[i].vx = -bodies[i].vx;
            }
            if (bodies[i].y < 0.0f || bodies[i].y > bound) {
                bodies[i].vy = -bodies[i].vy;
            }
        }
        int64_t hits = 0;
        for (int64_t i = 0; i < COUNT; i++) {
            float ax = bodies[i].x;
            float ay = bodies[i].y;
            float ar = bodies[i].r;
            for (int64_t j = i + 1; j < COUNT; j++) {
                float dx = ax - bodies[j].x;
                float dy = ay - bodies[j].y;
                float dist_sq = dx * dx + dy * dy;
                float rad = ar + bodies[j].r;
                if (dist_sq < rad * rad) {
                    hits = chk_add_i64(hits, 1);
                }
            }
        }
        total_hits = chk_add_i64(total_hits, hits);
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    double sum = (double)total_hits;
    for (int64_t i = 0; i < COUNT; i++) {
        sum += (double)bodies[i].x + (double)bodies[i].y + (double)bodies[i].vx +
               (double)bodies[i].vy + (double)bodies[i].r;
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
