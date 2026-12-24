#include "common.h"

#define COUNT 1000000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
/* Rule 11.3: main = 256 base + (116 + 8*MEASURED_FRAMES) locals/arena + (812 + 8*MEASURED_FRAMES) exprs/mode-args = 1184 + 16*MEASURED_FRAMES */
#define COST_MAIN ((int64_t)(1184 + 16 * MEASURED_FRAMES))
/* Rule 11.3: step_columns = 256 base + 20 params + 80 locals + 324 exprs/mode-args = 680 */
#define COST_STEP_COLUMNS ((int64_t)680)
/* Rule 11.3: step_one = 256 base + 36 params + 20 exprs = 312 */
#define COST_STEP_ONE ((int64_t)312)

static int64_t chd_used = 0;

typedef struct {
    float x;
    float y;
} Vec2;

typedef struct {
    Vec2 pos;
    Vec2 vel;
    float mass;
    uint8_t kind;
    int64_t tag;
} Particle;

typedef struct {
    unsigned char *p;
    int64_t len;
} ParticleCols;

typedef struct {
    unsigned char *base;
    int64_t cap;
    int64_t used;
} Arena;

typedef struct {
    int64_t pos;
    int64_t vel;
    int64_t mass;
    int64_t kind;
    int64_t tag;
    int64_t size;
} ParticleOffsets;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static inline ParticleOffsets particle_offsets(int64_t n) {
    ParticleOffsets o;
    o.pos = 0;
    o.vel = align_up(o.pos + n * (int64_t)sizeof(Vec2), (int64_t)_Alignof(Vec2));
    o.mass = align_up(o.vel + n * (int64_t)sizeof(Vec2), (int64_t)_Alignof(float));
    o.kind = align_up(o.mass + n * (int64_t)sizeof(float), (int64_t)_Alignof(uint8_t));
    o.tag = align_up(o.kind + n * (int64_t)sizeof(uint8_t), (int64_t)_Alignof(int64_t));
    o.size = align_up(o.tag + n * (int64_t)sizeof(int64_t), (int64_t)_Alignof(Particle));
    return o;
}

static inline ParticleCols alloc_zeroed_particles(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    if (n == 0) {
        ParticleCols empty = {NULL, 0};
        return empty;
    }
    int64_t start = align_up(a->used, (int64_t)_Alignof(Particle));
    if (start > a->cap || n > a->cap - start) stop_now();
    ParticleOffsets o = particle_offsets(n);
    if (o.size > a->cap - start) stop_now();
    a->used = start + o.size;
    unsigned char *p = a->base + start;
    memset(p, 0, (size_t)o.size);
    ParticleCols cols = {p, n};
    return cols;
}

static inline Vec2 vec2_mul_f32(Vec2 a, float s) {
    Vec2 r = {a.x * s, a.y * s};
    return r;
}

static inline Vec2 vec2_add(Vec2 a, Vec2 b) {
    Vec2 r = {a.x + b.x, a.y + b.y};
    return r;
}

static void step_one(Vec2 *pos, const Vec2 *vel, float dt) {
    Vec2 prod = vec2_mul_f32(*vel, dt);
    *pos = vec2_add(*pos, prod);
}

static void step_columns(ParticleCols ps, float dt) {
    if (ps.len == 0) {
        return;
    }
    ParticleOffsets o = particle_offsets(ps.len);
    Vec2 *pos_c = (Vec2 *)(void *)(ps.p + o.pos);
    Vec2 *vel_c = (Vec2 *)(void *)(ps.p + o.vel);
    float *mass_c = (float *)(void *)(ps.p + o.mass);
    uint8_t *kind_c = (uint8_t *)(void *)(ps.p + o.kind);
    int64_t *tag_c = (int64_t *)(void *)(ps.p + o.tag);

    int64_t tail = ps.len / 16;
    int64_t field_end = chk_sub_i64(ps.len, chk_mul_i64(tail, 2));
    int64_t whole_end = chk_sub_i64(ps.len, tail);

    for (int64_t i = 0; i < field_end; i++) {
        int64_t i_pos = chk_idx(i, ps.len);
        int64_t i_vel = chk_idx(i, ps.len);
        Vec2 prod = vec2_mul_f32(vel_c[i_vel], dt);
        pos_c[i_pos] = vec2_add(pos_c[i_pos], prod);
    }
    for (int64_t i = field_end; i < whole_end; i++) {
        int64_t r = chk_idx(i, ps.len);
        Particle p = {pos_c[r], vel_c[r], mass_c[r], kind_c[r], tag_c[r]};
        Vec2 prod = vec2_mul_f32(p.vel, dt);
        p.pos = vec2_add(p.pos, prod);
        int64_t w = chk_idx(i, ps.len);
        pos_c[w] = p.pos;
        vel_c[w] = p.vel;
        mass_c[w] = p.mass;
        kind_c[w] = p.kind;
        tag_c[w] = p.tag;
    }
    for (int64_t i = whole_end; i < ps.len; i++) {
        int64_t i_pos = chk_idx(i, ps.len);
        int64_t i_vel = chk_idx(i, ps.len);
        if (chd_used + COST_STEP_ONE > CHD_BUDGET) {
            stop_now();
        }
        chd_used += COST_STEP_ONE;
        step_one(&pos_c[i_pos], &vel_c[i_vel], dt);
        chd_used -= COST_STEP_ONE;
    }
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    int64_t cap_bytes = chk_add_i64(chk_mul_i64(COUNT, 32), 128);
    unsigned char *buf = (unsigned char *)calloc(1u, (size_t)cap_bytes);
    if (buf == NULL) {
        stop_now();
    }
    Arena mem = {buf, cap_bytes, 0};
    ParticleCols ps = alloc_zeroed_particles(&mem, COUNT);

    ParticleOffsets o = particle_offsets(ps.len);
    Vec2 *pos_c = (Vec2 *)(void *)(ps.p + o.pos);
    Vec2 *vel_c = (Vec2 *)(void *)(ps.p + o.vel);
    float *mass_c = (float *)(void *)(ps.p + o.mass);
    uint8_t *kind_c = (uint8_t *)(void *)(ps.p + o.kind);
    int64_t *tag_c = (int64_t *)(void *)(ps.p + o.tag);

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < ps.len; i++) {
        int64_t w = chk_idx(i, ps.len);
        Particle p;
        p.pos.x = (float)chk_add_i64(i, bias) * 0.25f;
        p.pos.y = (float)chk_add_i64(i, bias) * 0.125f;
        p.vel.x = (float)chk_add_i64(chk_rem_i64(i, 1024), bias) * 0.5f + 0.1f;
        p.vel.y = (float)chk_add_i64(chk_rem_i64(i, 512), bias) * 0.25f + 1.0f;
        p.mass = 1.0f;
        int64_t k = chk_rem_i64(i, 4);
        if (k < 0 || k > 255) stop_now();
        p.kind = (uint8_t)k;
        p.tag = i;
        pos_c[w] = p.pos;
        vel_c[w] = p.vel;
        mass_c[w] = p.mass;
        kind_c[w] = p.kind;
        tag_c[w] = p.tag;
    }

    const float dt = 0.016f;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        if (chd_used + COST_STEP_COLUMNS > CHD_BUDGET) {
            stop_now();
        }
        chd_used += COST_STEP_COLUMNS;
        step_columns(ps, dt);
        chd_used -= COST_STEP_COLUMNS;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(chk_sub_i64(frame, WARMUP_FRAMES), MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    double sum = 0.0;
    for (int64_t i = 0; i < ps.len; i++) {
        if (mass_c[chk_idx(i, ps.len)] != 1.0f ||
            kind_c[chk_idx(i, ps.len)] != (uint8_t)chk_rem_i64(i, 4) ||
            tag_c[chk_idx(i, ps.len)] != i) {
            stop_now();
        }
        double px = (double)pos_c[chk_idx(i, ps.len)].x;
        double py = (double)pos_c[chk_idx(i, ps.len)].y;
        double vx = (double)vel_c[chk_idx(i, ps.len)].x;
        double vy = (double)vel_c[chk_idx(i, ps.len)].y;
        sum += px + py + vx + vy;
    }
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[chk_idx(frame, MEASURED_FRAMES)]);
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
