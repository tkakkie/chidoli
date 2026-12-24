// C functions for tests/cvalues_test.go (rules 15.5, 15.7, 15.8, 27.1-27.6).
// Includes no header of the program: declares every struct with the tags and
// names of 27.6 before any system header other than <stdbool.h> and <stdint.h>.
#include <stdbool.h>
#include <stdint.h>

struct Pair {
    int32_t a;
    int32_t b;
};

struct Padded {
    uint8_t tag;
    uint32_t n;
};

struct Inner {
    uint8_t lo;
    int16_t hi;
};

struct Outer {
    struct Inner first;
    uint16_t arr[2];
    struct Inner items[2];
};

struct Vec2 {
    float x;
    float y;
};

struct Vec3 {
    float x;
    float y;
    float z;
};

struct Vec4 {
    float x;
    float y;
    float z;
    float w;
};

struct struct_NULL {
    int32_t errno_;
    int32_t st_mtime;
    uint16_t long_;
    int8_t int8_t_;
    uint8_t atomic_x__;
};

struct FILE;

struct Item;

struct S {
    uint16_t a;
    uint16_t b;
};

struct chdu_S {
    int32_t v;
};

struct Mix {
    bool on;
    float a;
    bool off;
    double b;
    bool flags[2];
};

struct NanHolder {
    int32_t tag;
    float f;
    double d;
};

struct Wide {
    int64_t a;
    uint64_t b;
    double c;
};

struct LibFields {
    int32_t printf;
    double sqrt;
};

struct struct_EOF {
    int32_t v;
};

struct struct_SIGINT {
    int32_t v;
};

struct modres_Res;

struct Slot;

#include <math.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static void cv_fail(const char *msg) {
    fprintf(stderr, "cvalues.c: %s\n", msg);
    abort();
}

static void cv_check_u32_bits_f32(float v, uint32_t want, const char *name) {
    uint32_t got = 0;
    memcpy(&got, &v, sizeof(got));
    if (got != want) {
        fprintf(stderr, "cvalues.c: %s: got 0x%08x want 0x%08x\n", name, got, want);
        abort();
    }
}

static void cv_check_u64_bits_f64(double v, uint64_t want, const char *name) {
    uint64_t got = 0;
    memcpy(&got, &v, sizeof(got));
    if (got != want) {
        fprintf(stderr, "cvalues.c: %s: got 0x%016llx want 0x%016llx\n",
            name, (unsigned long long)got, (unsigned long long)want);
        abort();
    }
}

static float cv_f32_from_bits(uint32_t bits) {
    float v = 0.0f;
    memcpy(&v, &bits, sizeof(v));
    return v;
}

static double cv_f64_from_bits(uint64_t bits) {
    double v = 0.0;
    memcpy(&v, &bits, sizeof(v));
    return v;
}

// --- ref T and mut T for every integer type ---

void cv_ref_mut_i8(const int8_t *r, int8_t *m) {
    if (*r != INT8_MIN) cv_fail("ref i8 != MIN");
    if (*m != INT8_MAX) cv_fail("mut i8 != MAX");
    *m = INT8_MIN;
}

void cv_ref_mut_i16(const int16_t *r, int16_t *m) {
    if (*r != INT16_MIN) cv_fail("ref i16 != MIN");
    if (*m != INT16_MAX) cv_fail("mut i16 != MAX");
    *m = INT16_MIN;
}

void cv_ref_mut_i32(const int32_t *r, int32_t *m) {
    if (*r != INT32_MIN) cv_fail("ref i32 != MIN");
    if (*m != INT32_MAX) cv_fail("mut i32 != MAX");
    *m = INT32_MIN;
}

void cv_ref_mut_i64(const int64_t *r, int64_t *m) {
    if (*r != INT64_MIN) cv_fail("ref i64 != MIN");
    if (*m != INT64_MAX) cv_fail("mut i64 != MAX");
    *m = INT64_MIN;
}

void cv_ref_mut_u8(const uint8_t *r, uint8_t *m) {
    if (*r != 0) cv_fail("ref u8 != 0");
    if (*m != UINT8_MAX) cv_fail("mut u8 != MAX");
    *m = 0;
}

void cv_ref_mut_u16(const uint16_t *r, uint16_t *m) {
    if (*r != 0) cv_fail("ref u16 != 0");
    if (*m != UINT16_MAX) cv_fail("mut u16 != MAX");
    *m = 0;
}

void cv_ref_mut_u32(const uint32_t *r, uint32_t *m) {
    if (*r != 0) cv_fail("ref u32 != 0");
    if (*m != UINT32_MAX) cv_fail("mut u32 != MAX");
    *m = 0;
}

void cv_ref_mut_u64(const uint64_t *r, uint64_t *m) {
    if (*r != 0) cv_fail("ref u64 != 0");
    if (*m != UINT64_MAX) cv_fail("mut u64 != MAX");
    *m = 0;
}

// --- ref T and mut T for f32 and f64 ---

void cv_ref_mut_f32(const float *r, uint32_t want_r, float *m, uint32_t want_m, uint32_t out_m) {
    cv_check_u32_bits_f32(*r, want_r, "ref f32");
    cv_check_u32_bits_f32(*m, want_m, "mut f32 in");
    *m = cv_f32_from_bits(out_m);
}

void cv_ref_mut_f64(const double *r, uint64_t want_r, double *m, uint64_t want_m, uint64_t out_m) {
    cv_check_u64_bits_f64(*r, want_r, "ref f64");
    cv_check_u64_bits_f64(*m, want_m, "mut f64 in");
    *m = cv_f64_from_bits(out_m);
}

// --- ref bool ---

int32_t cv_ref_bool(const bool *a, const bool *b) {
    if (!*a) cv_fail("ref bool a != true");
    if (*b) cv_fail("ref bool b != false");
    return (*a ? 1 : 0) + (*b ? 2 : 0);
}

// --- distinct types and temporaries ---

void cv_distinct(const float *meters, int32_t *count, const bool *flag) {
    cv_check_u32_bits_f32(*meters, 0x40200000u, "distinct meters");
    if (*count != 7) cv_fail("distinct count != 7");
    if (!*flag) cv_fail("distinct flag != true");
    *count = 42;
}

int32_t cv_ref_temp(const int32_t *x, const struct Pair *p) {
    if (*x != 30) cv_fail("temp x != 30");
    if (p->a != 3 || p->b != 4) cv_fail("temp pair != {3,4}");
    return *x + p->a + p->b;
}

// --- slices of numbers, structs, arrays, and ref str ---

void cv_slice_nums(const int32_t *ri, int64_t ri_len, int32_t *mi, int64_t mi_len,
                   const float *rf, int64_t rf_len, float *mf, int64_t mf_len) {
    if (ri_len != 2 || mi_len != 2 || rf_len != 2 || mf_len != 2) cv_fail("slice_nums len");
    if (ri[0] != 10 || ri[1] != -20) cv_fail("slice_nums ri");
    if (mi[0] != 1 || mi[1] != 2) cv_fail("slice_nums mi");
    cv_check_u32_bits_f32(rf[0], 0x3f800000u, "rf[0]");
    cv_check_u32_bits_f32(rf[1], 0xc0000000u, "rf[1]");
    cv_check_u32_bits_f32(mf[0], 0x3f000000u, "mf[0]");
    cv_check_u32_bits_f32(mf[1], 0x80000000u, "mf[1]");
    mi[0] = -100;
    mi[1] = 200;
    mf[0] = -1.5f;
    mf[1] = 3.0f;
}

void cv_slice_structs_arrays(const struct Pair *rp, int64_t rp_len,
                             struct Pair *mp, int64_t mp_len,
                             const int16_t (*ra)[2], int64_t ra_len,
                             int16_t (*ma)[2], int64_t ma_len) {
    if (rp_len != 2 || mp_len != 2 || ra_len != 2 || ma_len != 2) cv_fail("slice_sa len");
    if (rp[0].a != 1 || rp[0].b != 2 || rp[1].a != 3 || rp[1].b != 4) cv_fail("rp");
    if (mp[0].a != 5 || mp[0].b != 6 || mp[1].a != 7 || mp[1].b != 8) cv_fail("mp");
    if (ra[0][0] != -1 || ra[0][1] != 2 || ra[1][0] != -3 || ra[1][1] != 4) cv_fail("ra");
    if (ma[0][0] != 10 || ma[0][1] != 20 || ma[1][0] != 30 || ma[1][1] != 40) cv_fail("ma");
    mp[0].a = 9;
    mp[0].b = 10;
    mp[1].a = 11;
    mp[1].b = 12;
    ma[0][0] = -10;
    ma[0][1] = -20;
    ma[1][0] = -30;
    ma[1][1] = -40;
}

int64_t cv_ref_str(const uint8_t *s, int64_t s_len) {
    const uint8_t want[] = { 'h', 'i', ' ', 0xc2, 0xb1 }; // "hi ±"
    if (s_len != (int64_t)sizeof(want)) cv_fail("ref_str len");
    if (memcmp(s, want, sizeof(want)) != 0) cv_fail("ref_str bytes");
    return s_len;
}

void cv_empty(const int32_t *ri, int64_t ri_len,
              int32_t *mi, int64_t mi_len,
              const struct Pair *rp, int64_t rp_len,
              const int16_t (*ra)[2], int64_t ra_len,
              const uint8_t *s, int64_t s_len) {
    (void)ri;
    (void)mi;
    (void)rp;
    (void)ra;
    (void)s;
    if (ri_len != 0 || mi_len != 0 || rp_len != 0 || ra_len != 0 || s_len != 0) {
        cv_fail("empty len != 0");
    }
}

// --- padding, nested structs/arrays, Vec2/Vec3/Vec4 ---

void cv_padding(const struct Padded *r, struct Padded *m) {
    if (r->tag != 0xab || r->n != 0x12345678u) cv_fail("Padded ref");
    if (m->tag != 0x01 || m->n != 0x02030405u) cv_fail("Padded mut in");
    m->tag = 0xcd;
    m->n = 0x89abcdefu;
}

void cv_nested(const struct Outer *r, struct Outer *m) {
    if (r->first.lo != 1 || r->first.hi != -2) cv_fail("Outer r.first");
    if (r->arr[0] != 3 || r->arr[1] != 4) cv_fail("Outer r.arr");
    if (r->items[0].lo != 5 || r->items[0].hi != -6 ||
        r->items[1].lo != 7 || r->items[1].hi != -8) cv_fail("Outer r.items");
    if (m->first.lo != 21 || m->first.hi != -22) cv_fail("Outer m.first");
    if (m->arr[0] != 23 || m->arr[1] != 24) cv_fail("Outer m.arr");
    if (m->items[0].lo != 25 || m->items[0].hi != -26 ||
        m->items[1].lo != 27 || m->items[1].hi != -28) cv_fail("Outer m.items");
    m->first.lo = 9;
    m->first.hi = -10;
    m->arr[0] = 11;
    m->arr[1] = 12;
    m->items[0].lo = 13;
    m->items[0].hi = -14;
    m->items[1].lo = 15;
    m->items[1].hi = -16;
}

void cv_vectors(const struct Vec2 *r2, struct Vec2 *m2,
                const struct Vec3 *r3, struct Vec3 *m3,
                const struct Vec4 *r4, struct Vec4 *m4) {
    cv_check_u32_bits_f32(r2->x, 0x3f800000u, "r2.x");
    cv_check_u32_bits_f32(r2->y, 0x40000000u, "r2.y");
    cv_check_u32_bits_f32(r3->x, 0x3f800000u, "r3.x");
    cv_check_u32_bits_f32(r3->y, 0x40000000u, "r3.y");
    cv_check_u32_bits_f32(r3->z, 0x40400000u, "r3.z");
    cv_check_u32_bits_f32(r4->x, 0x3f800000u, "r4.x");
    cv_check_u32_bits_f32(r4->y, 0x40000000u, "r4.y");
    cv_check_u32_bits_f32(r4->z, 0x40400000u, "r4.z");
    cv_check_u32_bits_f32(r4->w, 0x40800000u, "r4.w");
    cv_check_u32_bits_f32(m2->x, 0x41a00000u, "m2.x");
    cv_check_u32_bits_f32(m2->y, 0x41a80000u, "m2.y");
    cv_check_u32_bits_f32(m3->x, 0x41b00000u, "m3.x");
    cv_check_u32_bits_f32(m3->y, 0x41b80000u, "m3.y");
    cv_check_u32_bits_f32(m3->z, 0x41c00000u, "m3.z");
    cv_check_u32_bits_f32(m4->x, 0x41c80000u, "m4.x");
    cv_check_u32_bits_f32(m4->y, 0x41d00000u, "m4.y");
    cv_check_u32_bits_f32(m4->z, 0x41d80000u, "m4.z");
    cv_check_u32_bits_f32(m4->w, 0x41e00000u, "m4.w");
    m2->x = 5.0f;
    m2->y = 6.0f;
    m3->x = 7.0f;
    m3->y = 8.0f;
    m3->z = 9.0f;
    m4->x = 10.0f;
    m4->y = 11.0f;
    m4->z = 12.0f;
    m4->w = 13.0f;
}

// --- all 256 bit patterns of u8 and i8 ---

void cv_all_u8(uint8_t *out, int64_t len) {
    if (len != 256) cv_fail("all_u8 len");
    for (int i = 0; i < 256; i++) {
        uint8_t want = (uint8_t)((i % 255) + 1);
        if (out[i] != want) cv_fail("all_u8 in");
        out[i] = (uint8_t)i;
    }
}

void cv_all_i8(int8_t *out, int64_t len) {
    if (len != 256) cv_fail("all_i8 len");
    for (int i = 0; i < 256; i++) {
        int raw = (i % 255) + 1;
        int8_t want = (int8_t)(raw <= 127 ? raw : raw - 256);
        if (out[i] != want) cv_fail("all_i8 in");
        uint8_t b = (uint8_t)i;
        int8_t v = 0;
        memcpy(&v, &b, sizeof(v));
        out[i] = v;
    }
}

// --- NaN with another bit pattern, -0.0, +inf, -inf written to mut f32 / f64 ---

void cv_special_f32(float *nan_out, float *neg0_out, float *pinf_out, float *ninf_out) {
    cv_check_u32_bits_f32(*nan_out, 0x3fa00000u, "special_f32 nan_out in");
    cv_check_u32_bits_f32(*neg0_out, 0xc0200000u, "special_f32 neg0_out in");
    cv_check_u32_bits_f32(*pinf_out, 0x40700000u, "special_f32 pinf_out in");
    cv_check_u32_bits_f32(*ninf_out, 0xc0900000u, "special_f32 ninf_out in");
    *nan_out = cv_f32_from_bits(0x7fc01234u);
    *neg0_out = cv_f32_from_bits(0x80000000u);
    *pinf_out = cv_f32_from_bits(0x7f800000u);
    *ninf_out = cv_f32_from_bits(0xff800000u);
}

void cv_special_f64(double *nan_out, double *neg0_out, double *pinf_out, double *ninf_out) {
    cv_check_u64_bits_f64(*nan_out, 0x4015000000000000ULL, "special_f64 nan_out in");
    cv_check_u64_bits_f64(*neg0_out, 0xc01a000000000000ULL, "special_f64 neg0_out in");
    cv_check_u64_bits_f64(*pinf_out, 0x401f000000000000ULL, "special_f64 pinf_out in");
    cv_check_u64_bits_f64(*ninf_out, 0xc021000000000000ULL, "special_f64 ninf_out in");
    *nan_out = cv_f64_from_bits(0x7ff8123456789abcULL);
    *neg0_out = cv_f64_from_bits(0x8000000000000000ULL);
    *pinf_out = cv_f64_from_bits(0x7ff0000000000000ULL);
    *ninf_out = cv_f64_from_bits(0xfff0000000000000ULL);
}

void cv_check_special_refs(const float *r32, const double *r64,
                           const float *ninf32, const double *ninf64) {
    if (!isnan(*r32)) cv_fail("ref f32 not nan");
    if (!isnan(*r64)) cv_fail("ref f64 not nan");
    cv_check_u32_bits_f32(*ninf32, 0xff800000u, "ref ninf32");
    cv_check_u64_bits_f64(*ninf64, 0xfff0000000000000ULL, "ref ninf64");
}

void cv_special_nested(float *sl, int64_t sl_len,
                       double (*arr)[2],
                       struct NanHolder *h) {
    if (sl_len != 2) cv_fail("special_nested sl_len");
    cv_check_u32_bits_f32(sl[0], 0x3f800000u, "sl[0] in");
    cv_check_u32_bits_f32(sl[1], 0x40000000u, "sl[1] in");
    cv_check_u64_bits_f64((*arr)[0], 0x4008000000000000ULL, "arr[0] in");
    cv_check_u64_bits_f64((*arr)[1], 0x4010000000000000ULL, "arr[1] in");
    if (h->tag != 7) cv_fail("h.tag in");
    cv_check_u32_bits_f32(h->f, 0x40a00000u, "h.f in");
    cv_check_u64_bits_f64(h->d, 0x4018000000000000ULL, "h.d in");
    sl[0] = 9.0f;
    sl[1] = cv_f32_from_bits(0x7fc01234u);
    (*arr)[0] = 10.0;
    (*arr)[1] = cv_f64_from_bits(0x7ff8123456789abcULL);
    h->tag = 8;
    h->f = cv_f32_from_bits(0x7fc05678u);
    h->d = cv_f64_from_bits(0x7ff89abcdef01234ULL);
}

void cv_check_special_nested_refs(const struct NanHolder *h,
                                  const float *sl, int64_t sl_len,
                                  const double (*arr)[2]) {
    if (h->tag != 8) cv_fail("ref h.tag");
    if (!isnan(h->f)) cv_fail("ref h.f not nan");
    if (!isnan(h->d)) cv_fail("ref h.d not nan");
    if (sl_len != 2) cv_fail("check_special_nested_refs sl_len");
    cv_check_u32_bits_f32(sl[0], 0x41100000u, "ref sl[0]");
    if (!isnan(sl[1])) cv_fail("ref sl[1] not nan");
    cv_check_u64_bits_f64((*arr)[0], 0x4024000000000000ULL, "ref arr[0]");
    if (!isnan((*arr)[1])) cv_fail("ref arr[1] not nan");
}

// --- arrays (14.16) passed from various places ---

void cv_mut_arr2(int32_t (*a)[2]) {
    if ((*a)[0] != 1 || (*a)[1] != 2) cv_fail("mut_arr2 in");
    (*a)[0] = 10;
    (*a)[1] = 20;
}

int32_t cv_ref_arr2(const int32_t (*a)[2]) {
    if ((*a)[0] != 1 || (*a)[1] != 2) cv_fail("ref_arr2 in");
    return (*a)[0] + (*a)[1];
}

// --- C words, headers, system names, atomic / atomic_len ---

struct FILE {
    int id;
};

static struct FILE cv_file_storage = { 1 };

struct FILE *cv_file_open(void) {
    return &cv_file_storage;
}

int64_t cv_cwords(const struct FILE *f, const struct struct_NULL *n,
                  const uint8_t *atomic, int64_t atomic_len_, int64_t atomic_len__) {
    if (f != &cv_file_storage) cv_fail("FILE pointer");
    if (n->errno_ != 11 || n->st_mtime != 22 || n->long_ != 33 ||
        n->int8_t_ != -4 || n->atomic_x__ != 55) {
        cv_fail("struct_NULL fields");
    }
    if (atomic_len_ != 2 || atomic[0] != 'o' || atomic[1] != 'k') cv_fail("atomic str");
    if (atomic_len__ != 99) cv_fail("atomic_len");
    return n->errno_ + n->st_mtime + n->long_ + n->int8_t_ + n->atomic_x__ + atomic_len_ + atomic_len__;
}

void cv_file_close(struct FILE *f) {
    if (f != &cv_file_storage) cv_fail("FILE close pointer");
}

// --- resource function returning None ---

struct Item {
    int id;
};

struct Item *cv_open_none(void) {
    return NULL;
}

void cv_close_none(struct Item *h) {
    (void)h;
    cv_fail("close_none should not be called");
}

// --- struct S of module chdu next to struct S of main ---

int64_t cv_two_s(const struct S *main_s, const struct chdu_S *mod_s) {
    if (main_s->a != 1 || main_s->b != 2) cv_fail("main S");
    if (mod_s->v != 300) cv_fail("chdu S");
    return main_s->a + main_s->b + mod_s->v;
}

// --- bool inside a value ---

void cv_bool_mix(const struct Mix *m,
                 const bool *bs, int64_t bs_len,
                 const float *fs, int64_t fs_len) {
    if (!m->on || m->off) cv_fail("Mix bools");
    if (!isnan(m->a)) cv_fail("Mix.a not nan");
    if (!isnan(m->b)) cv_fail("Mix.b not nan");
    if (m->flags[0] || !m->flags[1]) cv_fail("Mix.flags");
    if (bs_len != 4 || !bs[0] || bs[1] || !bs[2] || bs[3]) cv_fail("Mix bs");
    if (fs_len != 2 || !isnan(fs[0])) cv_fail("Mix fs[0]");
    cv_check_u32_bits_f32(fs[1], 0x80000000u, "Mix fs[1]");
}

// --- order after '=' ---

int32_t cv_order_out(int32_t *a, int32_t *b) {
    if (*a != 1 || *b != 2) cv_fail("order_out in");
    *a = 11;
    *b = 22;
    return 33;
}

// --- resource numbers (two open, none, reuse pointer, mut R) ---

struct Slot {
    int id;
};

static struct Slot cv_slots[2] = { { 1 }, { 2 } };
static int cv_slot_step = 0;

struct Slot *cv_slot_open(void) {
    int s = cv_slot_step++;
    if (s == 0) return &cv_slots[0];
    if (s == 1) return NULL;
    if (s == 2) return &cv_slots[1];
    if (s == 3) return &cv_slots[0];
    return NULL;
}

void cv_slot_touch(struct Slot *s, int32_t want_id) {
    if (s->id != want_id) cv_fail("slot_touch id");
    s->id = want_id + 10;
}

void cv_slot_close(struct Slot *s) {
    if (s != &cv_slots[0] && s != &cv_slots[1]) cv_fail("slot_close ptr");
}

// --- arrays as slices and empty array ---

void cv_mut_slice_i32(int32_t *a, int64_t len) {
    if (len != 2 || a[0] != 10 || a[1] != 20) cv_fail("mut_slice_i32 in");
    a[0] = 30;
    a[1] = 40;
}

int32_t cv_ref_slice_i32(const int32_t *a, int64_t len) {
    if (len != 2 || a[0] != 1 || a[1] != 2) cv_fail("ref_slice_i32 in");
    return a[0] + a[1];
}

int32_t cv_ref_empty_i32(const int32_t *a, int64_t len) {
    (void)a;
    if (len != 0) cv_fail("ref_empty_i32 len");
    return 7;
}

// --- extra types: literals, const ref, 2D array, mut [2]Pair, slices, Wide, LibFields, EOF/SIGINT ---

void cv_more_types(const int32_t *lit, int64_t lit_len,
                   const int32_t *cst,
                   const int16_t (*mat)[2][3],
                   struct Pair (*mp)[2],
                   const int16_t *s_i16, int64_t s_i16_len,
                   const uint16_t *s_u16, int64_t s_u16_len,
                   const uint32_t *s_u32, int64_t s_u32_len,
                   const int64_t *s_i64, int64_t s_i64_len,
                   const uint64_t *s_u64, int64_t s_u64_len,
                   const double *s_f64, int64_t s_f64_len,
                   const struct Wide *w,
                   const struct LibFields *lf,
                   const struct struct_EOF *eof_s,
                   const struct struct_SIGINT *sig_s) {
    if (lit_len != 2 || lit[0] != 10 || lit[1] != 20) cv_fail("lit");
    if (*cst != 77) cv_fail("cst");
    if ((*mat)[0][0] != 1 || (*mat)[0][1] != 2 || (*mat)[0][2] != 3 ||
        (*mat)[1][0] != -4 || (*mat)[1][1] != -5 || (*mat)[1][2] != -6) cv_fail("mat");
    if ((*mp)[0].a != 1 || (*mp)[0].b != 2 || (*mp)[1].a != 3 || (*mp)[1].b != 4) cv_fail("mp in");
    (*mp)[0].a = 5;
    (*mp)[0].b = 6;
    (*mp)[1].a = 7;
    (*mp)[1].b = 8;
    if (s_i16_len != 2 || s_i16[0] != -10 || s_i16[1] != 20) cv_fail("s_i16");
    if (s_u16_len != 2 || s_u16[0] != 100 || s_u16[1] != 65535) cv_fail("s_u16");
    if (s_u32_len != 2 || s_u32[0] != 1000 || s_u32[1] != 4294967295u) cv_fail("s_u32");
    if (s_i64_len != 2 || s_i64[0] != -10000 || s_i64[1] != 20000) cv_fail("s_i64");
    if (s_u64_len != 2 || s_u64[0] != 30000 || s_u64[1] != UINT64_MAX) cv_fail("s_u64");
    if (s_f64_len != 2) cv_fail("s_f64 len");
    cv_check_u64_bits_f64(s_f64[0], 0x3ff8000000000000ULL, "s_f64[0]");
    cv_check_u64_bits_f64(s_f64[1], 0xc004000000000000ULL, "s_f64[1]");
    if (w->a != -99 || w->b != 88) cv_fail("Wide ints");
    cv_check_u64_bits_f64(w->c, 0x400c000000000000ULL, "Wide.c");
    if (lf->printf != 123) cv_fail("LibFields.printf");
    cv_check_u64_bits_f64(lf->sqrt, 0x4012000000000000ULL, "LibFields.sqrt");
    if (eof_s->v != -1 || sig_s->v != 2) cv_fail("EOF/SIGINT");
}

// --- resource declared in a module and used from main ---

struct modres_Res {
    int v;
};

static struct modres_Res cv_modres_storage = { 55 };

struct modres_Res *cv_modres_open(void) {
    return &cv_modres_storage;
}

int32_t cv_modres_read(const struct modres_Res *h) {
    if (h != &cv_modres_storage) cv_fail("modres_read ptr");
    return h->v;
}

void cv_modres_close(struct modres_Res *h) {
    if (h != &cv_modres_storage) cv_fail("modres_close ptr");
}
