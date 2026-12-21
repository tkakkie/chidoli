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
        bodies[chk_idx(i, COUNT)].x = (float)chk_add_i64(chk_rem_i64(chk_mul_i64(i, 37), 1000), bias) * 0.04f;
        bodies[chk_idx(i, COUNT)].y = (float)chk_add_i64(chk_rem_i64(chk_mul_i64(i, 73), 1000), bias) * 0.04f;
        bodies[chk_idx(i, COUNT)].vx = (float)chk_add_i64(chk_sub_i64(chk_rem_i64(i, 21), 10), bias) * 0.15f;
        bodies[chk_idx(i, COUNT)].vy = (float)chk_add_i64(chk_sub_i64(chk_rem_i64(i, 19), 9), bias) * 0.15f;
        bodies[chk_idx(i, COUNT)].r = (float)chk_add_i64(chk_add_i64(chk_rem_i64(i, 5), 1), bias) * 0.35f;
    }

    const float dt = 0.016f, bound = 40.0f;
    int64_t total_hits = 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        for (int64_t i = 0; i < COUNT; i++) {
            bodies[chk_idx(i, COUNT)].x += bodies[chk_idx(i, COUNT)].vx * dt;
            bodies[chk_idx(i, COUNT)].y += bodies[chk_idx(i, COUNT)].vy * dt;
            if (bodies[chk_idx(i, COUNT)].x < 0.0f || bodies[chk_idx(i, COUNT)].x > bound) {
                bodies[chk_idx(i, COUNT)].vx = -bodies[chk_idx(i, COUNT)].vx;
            }
            if (bodies[chk_idx(i, COUNT)].y < 0.0f || bodies[chk_idx(i, COUNT)].y > bound) {
                bodies[chk_idx(i, COUNT)].vy = -bodies[chk_idx(i, COUNT)].vy;
            }
        }
        int64_t hits = 0;
        for (int64_t i = 0; i < COUNT; i++) {
            float ax = bodies[chk_idx(i, COUNT)].x;
            float ay = bodies[chk_idx(i, COUNT)].y;
            float ar = bodies[chk_idx(i, COUNT)].r;
            int64_t j0 = chk_add_i64(i, 1);
            for (int64_t j = j0; j < COUNT; j++) {
                float dx = ax - bodies[chk_idx(j, COUNT)].x;
                float dy = ay - bodies[chk_idx(j, COUNT)].y;
                float dist_sq = dx * dx + dy * dy;
                float rad = ar + bodies[chk_idx(j, COUNT)].r;
                if (dist_sq < rad * rad) {
                    hits = chk_add_i64(hits, 1);
                }
            }
        }
        total_hits = chk_add_i64(total_hits, hits);
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    double sum = (double)total_hits;
    for (int64_t i = 0; i < COUNT; i++) {
        int64_t idx = chk_idx(i, COUNT);
        sum += (double)bodies[idx].x + (double)bodies[idx].y + (double)bodies[idx].vx +
               (double)bodies[idx].vy + (double)bodies[idx].r;
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
