#include "cheader.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

struct Res {
    int32_t value;
};

static int32_t no_ret_calls = 0;
static int32_t res_close_calls = 0;

static void fail(const char *msg) {
    fprintf(stderr, "cheader.c: %s\n", msg);
    exit(99);
}

int32_t ch_mod_fn(const struct chdu_S *s) {
    if (s->tag != 7 || s->val != -123456) {
        fail("ch_mod_fn unexpected argument");
    }
    return s->val + (int32_t)s->tag;
}

int32_t ch_no_args(void) {
    return 77;
}

void ch_no_ret(int8_t a, int16_t b, int32_t c, int64_t d, uint8_t e, uint16_t f, uint32_t g, uint64_t h, float x, double y, bool ok) {
    if (a != -128 || b != -32768 || c != -2147483647 - 1 || d != -9223372036854775807LL - 1) {
        fail("ch_no_ret signed integer mismatch");
    }
    if (e != 255 || f != 65535 || g != 4294967295U || h != 18446744073709551615ULL) {
        fail("ch_no_ret unsigned integer mismatch");
    }
    if (x != 1.5f || y != -2.25 || !ok) {
        fail("ch_no_ret float or bool mismatch");
    }
    no_ret_calls++;
}

int32_t ch_structs(const struct S *s, struct S *sm, const struct struct_NULL *n, struct struct_EOF *e, const struct Outer *o, struct Inner *im) {
    if (s->head != 9 || s->body != -900) {
        fail("ch_structs s mismatch");
    }
    if (sm->head != 1 || sm->body != 2) {
        fail("ch_structs sm mismatch");
    }
    sm->head = 11;
    sm->body = 22;

    if (n->errno_ != 5 || n->long_ != 3) {
        fail("ch_structs n mismatch");
    }
    if (e->item_t_ != 400 || e->atomic_x__ != -40) {
        fail("ch_structs e mismatch");
    }
    e->item_t_ = 401;
    e->atomic_x__ = 41;

    if (o->inner.tag != 4 || o->inner.vals[0] != 10 || o->inner.vals[1] != -20) {
        fail("ch_structs o.inner mismatch");
    }
    if (o->int_[0][0] != 1.0f || o->int_[0][1] != 2.0f || o->int_[0][2] != 3.0f ||
        o->int_[1][0] != 4.0f || o->int_[1][1] != 5.0f || o->int_[1][2] != 6.0f) {
        fail("ch_structs o.int mismatch");
    }
    if (!o->flag) {
        fail("ch_structs o.flag mismatch");
    }

    if (im->tag != 2 || im->vals[0] != 30 || im->vals[1] != 40) {
        fail("ch_structs im mismatch");
    }
    im->tag = 6;
    im->vals[0] = 31;
    im->vals[1] = 42;

    return n->errno_ + (int32_t)n->long_ + (int32_t)o->int_[1][2];
}

float ch_arrays(const uint32_t (*a)[4], float (*m)[2][3]) {
    if ((*a)[0] != 10 || (*a)[1] != 20 || (*a)[2] != 30 || (*a)[3] != 40) {
        fail("ch_arrays a mismatch");
    }
    if ((*m)[0][0] != 1.0f || (*m)[0][1] != 2.0f || (*m)[0][2] != 3.0f ||
        (*m)[1][0] != 4.0f || (*m)[1][1] != 5.0f || (*m)[1][2] != 6.0f) {
        fail("ch_arrays m mismatch");
    }
    (*m)[0][0] = 11.5f;
    (*m)[0][1] = 12.5f;
    (*m)[0][2] = 13.5f;
    (*m)[1][0] = 14.0f;
    (*m)[1][1] = 15.0f;
    (*m)[1][2] = 16.0f;
    return (float)(*a)[3] + (*m)[0][1];
}

int64_t ch_slices(const int32_t *ns, int64_t ns_len_, uint8_t *nm, int64_t nm_len_, const struct Inner *ss, int64_t ss_len_, float (*am)[3], int64_t am_len_) {
    int64_t total = ns_len_ + nm_len_ + ss_len_ + am_len_;
    if (ns_len_ > 0) {
        if (ns_len_ != 3 || ns[0] != 2 || ns[1] != 4 || ns[2] != 6) {
            fail("ch_slices ns mismatch");
        }
    }
    if (nm_len_ > 0) {
        if (nm_len_ != 2 || nm[0] != 1 || nm[1] != 9) {
            fail("ch_slices nm mismatch");
        }
        nm[0] = 7;
        nm[1] = 8;
    }
    if (ss_len_ > 0) {
        if (ss_len_ != 2 ||
            ss[0].tag != 3 || ss[0].vals[0] != 5 || ss[0].vals[1] != 0 ||
            ss[1].tag != 8 || ss[1].vals[0] != 0 || ss[1].vals[1] != -9) {
            fail("ch_slices ss mismatch");
        }
    }
    if (am_len_ > 0) {
        if (am_len_ != 2 ||
            am[0][0] != 1.0f || am[0][1] != 2.0f || am[0][2] != 3.0f ||
            am[1][0] != 4.0f || am[1][1] != 5.0f || am[1][2] != 6.0f) {
            fail("ch_slices am mismatch");
        }
        am[0][0] = 97.0f;
        am[0][1] = 98.0f;
        am[0][2] = 99.0f;
        am[1][0] = -4.0f;
        am[1][1] = -5.0f;
        am[1][2] = -6.0f;
    }
    return total;
}

int64_t ch_str_names(const uint8_t *atomic, int64_t atomic_len_, int64_t atomic_len__, int32_t errno_, int32_t long_, int32_t item_t_, int32_t int_) {
    if (atomic_len_ > 0) {
        if (atomic_len_ != 2 || atomic[0] != 'h' || atomic[1] != 'i') {
            fail("ch_str_names atomic mismatch");
        }
    }
    if (atomic_len__ != 100 || errno_ != 1 || long_ != 2 || item_t_ != 3 || int_ != 4) {
        fail("ch_str_names scalar mismatch");
    }
    return atomic_len_ + atomic_len__ + errno_ + long_ + item_t_ + int_;
}

float ch_vec_distinct(const struct Vec2 *v2, struct Vec3 *v3, const struct Vec4 *v4, const float *m, float *mm, const bool *fl) {
    if (v2->x != 1.0f || v2->y != 2.0f) {
        fail("ch_vec_distinct v2 mismatch");
    }
    if (v3->x != 3.0f || v3->y != 4.0f || v3->z != 5.0f) {
        fail("ch_vec_distinct v3 mismatch");
    }
    v3->x = 30.0f;
    v3->y = 40.0f;
    v3->z = 50.0f;
    if (v4->x != 6.0f || v4->y != 7.0f || v4->z != 8.0f || v4->w != 9.0f) {
        fail("ch_vec_distinct v4 mismatch");
    }
    if (*m != 1.5f || *mm != 2.5f || *fl) {
        fail("ch_vec_distinct distinct mismatch");
    }
    *mm = 12.5f;
    return v2->x + v4->w + *m;
}

struct Res *ch_res_open(int32_t seed) {
    if (seed == 0) {
        return NULL;
    }
    if (seed != 10) {
        fail("ch_res_open unexpected seed");
    }
    struct Res *r = malloc(sizeof *r);
    if (r == NULL) {
        fail("ch_res_open malloc failed");
    }
    r->value = seed;
    return r;
}

int32_t ch_res_get(const struct Res *r) {
    if (r == NULL || r->value != 10) {
        fail("ch_res_get unexpected value");
    }
    return r->value;
}

int32_t ch_res_add(struct Res *r, int32_t delta) {
    if (r == NULL || r->value != 10 || delta != 5) {
        fail("ch_res_add unexpected argument");
    }
    r->value += delta;
    return r->value;
}

void ch_res_close(struct Res *r) {
    if (r == NULL || r->value != 15) {
        fail("ch_res_close unexpected value");
    }
    res_close_calls++;
    free(r);
}

int32_t ch_no_ret_calls(void) {
    return no_ret_calls;
}

int32_t ch_res_close_calls(void) {
    return res_close_calls;
}
