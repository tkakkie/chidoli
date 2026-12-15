#define _POSIX_C_SOURCE 200809L
#include <inttypes.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static _Noreturn void stop_now(void) {
    fflush(stdout);
    _Exit(101);
}

static int64_t clock_ns(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) stop_now();
    return (int64_t)ts.tv_sec * 1000000000LL + (int64_t)ts.tv_nsec;
}

static inline int64_t chk_add_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_add_overflow(a, b, &r)) stop_now();
    return r;
}

static inline int64_t chk_sub_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_sub_overflow(a, b, &r)) stop_now();
    return r;
}

static inline int64_t chk_mul_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_mul_overflow(a, b, &r)) stop_now();
    return r;
}

static inline int64_t chk_rem_i64(int64_t a, int64_t b) {
    if (b == 0 || (a == INT64_MIN && b == -1)) stop_now();
    return a % b;
}

static inline int64_t chk_idx(int64_t i, int64_t n) {
    if (i < 0 || (uint64_t)i >= (uint64_t)n) stop_now();
    return i;
}

static int run_on_stack(void *(*fn)(void *)) {
    pthread_attr_t attr;
    pthread_t th;
    if (pthread_attr_init(&attr) != 0) return 1;
    if (pthread_attr_setstacksize(&attr, 64u * 1024u * 1024u) != 0) return 1;
    if (pthread_create(&th, &attr, fn, NULL) != 0) return 1;
    pthread_attr_destroy(&attr);
    if (pthread_join(th, NULL) != 0) return 1;
    return 0;
}
