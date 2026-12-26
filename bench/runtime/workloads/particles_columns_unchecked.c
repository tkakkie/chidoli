#include "common.h"

#define COUNT 1000000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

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
    if (n == 0) {
        ParticleCols empty = {NULL, 0};
        return empty;
    }
    int64_t start = align_up(a->used, (int64_t)_Alignof(Particle));
    ParticleOffsets o = particle_offsets(n);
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
    int64_t field_end = ps.len - tail * 2;
    int64_t whole_end = ps.len - tail;

    for (int64_t i = 0; i < field_end; i++) {
        Vec2 prod = vec2_mul_f32(vel_c[i], dt);
        pos_c[i] = vec2_add(pos_c[i], prod);
    }
    for (int64_t i = field_end; i < whole_end; i++) {
        Particle p = {pos_c[i], vel_c[i], mass_c[i], kind_c[i], tag_c[i]};
        Vec2 prod = vec2_mul_f32(p.vel, dt);
        p.pos = vec2_add(p.pos, prod);
        pos_c[i] = p.pos;
        vel_c[i] = p.vel;
        mass_c[i] = p.mass;
        kind_c[i] = p.kind;
        tag_c[i] = p.tag;
    }
    for (int64_t i = whole_end; i < ps.len; i++) {
        step_one(&pos_c[i], &vel_c[i], dt);
    }
}

static void *bench_main(void *arg) {
    (void)arg;
    int64_t cap_bytes = COUNT * 32 + 128;
    unsigned char *buf = (unsigned char *)calloc(1u, (size_t)cap_bytes);
    if (buf == NULL) {
        stop_now();
    }
    Arena mem = {buf, cap_bytes, 0};
    ParticleCols ps = alloc_zeroed_particles(&mem, COUNT);

    Vec2 *pos_c = NULL;
    Vec2 *vel_c = NULL;
    float *mass_c = NULL;
    uint8_t *kind_c = NULL;
    int64_t *tag_c = NULL;
    if (ps.len > 0) {
        ParticleOffsets o = particle_offsets(ps.len);
        pos_c = (Vec2 *)(void *)(ps.p + o.pos);
        vel_c = (Vec2 *)(void *)(ps.p + o.vel);
        mass_c = (float *)(void *)(ps.p + o.mass);
        kind_c = (uint8_t *)(void *)(ps.p + o.kind);
        tag_c = (int64_t *)(void *)(ps.p + o.tag);
    }

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < ps.len; i++) {
        Particle p;
        p.pos.x = (float)(i + bias) * 0.25f;
        p.pos.y = (float)(i + bias) * 0.125f;
        p.vel.x = (float)(i % 1024 + bias) * 0.5f + 0.1f;
        p.vel.y = (float)(i % 512 + bias) * 0.25f + 1.0f;
        p.mass = 1.0f;
        p.kind = (uint8_t)(i % 4);
        p.tag = i;
        pos_c[i] = p.pos;
        vel_c[i] = p.vel;
        mass_c[i] = p.mass;
        kind_c[i] = p.kind;
        tag_c[i] = p.tag;
    }

    const float dt = 0.016f;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        step_columns(ps, dt);
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
    }

    double sum = 0.0;
    for (int64_t i = 0; i < ps.len; i++) {
        if (mass_c[i] != 1.0f || kind_c[i] != (uint8_t)(i % 4) || tag_c[i] != i) {
            stop_now();
        }
        sum += (double)pos_c[i].x + (double)pos_c[i].y * 2.0 + (double)vel_c[i].x * 4.0 + (double)vel_c[i].y * 8.0;
    }
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%.17g\n", sum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
