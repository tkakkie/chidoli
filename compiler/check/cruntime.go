package check

const cRuntime = cWriteStart + "chd_fd == STDOUT_FILENO" + cWriteEnd
const cWriteStart = `
#define _POSIX_C_SOURCE 200809L
#define _DEFAULT_SOURCE 1
#define _DARWIN_C_SOURCE 1
#include <errno.h>
#include <inttypes.h>
#include <math.h>
#include <pthread.h>
#include <signal.h>
#include <stdalign.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/uio.h>
#include <time.h>
#include <unistd.h>

#ifndef __has_feature
#define __has_feature(x) 0
#endif
#if defined(__SANITIZE_ADDRESS__) || __has_feature(address_sanitizer)
#define CHD_ASAN 1
#else
#define CHD_ASAN 0
#endif

#define chd_stringify_raw(x) #x
#define chd_stringify(x) chd_stringify_raw(x)

static uint64_t chd_used;

typedef struct { const uint8_t *p; int64_t len; } chd_str;
_Static_assert(sizeof(chd_str) == 16 && _Alignof(chd_str) == 8, "layout of chd_str");

typedef struct { uint8_t *base; int64_t cap, used; } chd_arena;
typedef struct { int64_t chd_open, chd_top; } chd_arena_mark;
static uint8_t *chd_region;
static int64_t chd_open, chd_top;
#if !CHD_ASAN
static _Atomic uintptr_t chd_region_low, chd_region_high;
#endif

static void chd_write(int chd_fd, const char *chd_text, size_t chd_size) {
    while (chd_size != 0) {
        ssize_t chd_n = write(chd_fd, chd_text, chd_size);
        if (chd_n > 0) {
            chd_text += chd_n;
            chd_size -= (size_t)chd_n;
        } else if (chd_n == 0 || errno != EINTR) {
            if (`
const cWriteEnd = `) _Exit(103);
            return;
        }
    }
}

static _Noreturn void chd_stop(const char *chd_code, int chd_line, int chd_column,
                              const char *chd_message) {
    char chd_buffer[80];
    int chd_n = snprintf(chd_buffer, sizeof chd_buffer, "stop[%s] ", chd_code);
    chd_write(STDERR_FILENO, chd_buffer, (size_t)chd_n);
    chd_write(STDERR_FILENO, chd_path, sizeof chd_path - 1);
    chd_n = snprintf(chd_buffer, sizeof chd_buffer, ":%d:%d: ", chd_line, chd_column);
    chd_write(STDERR_FILENO, chd_buffer, (size_t)chd_n);
    chd_write(STDERR_FILENO, chd_message, strlen(chd_message));
    chd_write(STDERR_FILENO, "\n", 1);
    _Exit(101);
}

static _Noreturn void chd_fail(const char *chd_message) {
    chd_write(STDERR_FILENO, chd_message, strlen(chd_message));
    _Exit(3);
}

#define CHD_ARENA_BUDGET (INT64_C(1) << 30)
#define CHD_REGION_SIZE (CHD_ARENA_BUDGET + (INT64_C(24) << 20))

static __attribute__((noinline)) chd_arena chd_begin_arena(int64_t chd_cap, int chd_line, int chd_column) {
    if (chd_cap < 0)
        chd_stop("R0501", chd_line, chd_column, "negative arena capacity");
    if (chd_cap > CHD_ARENA_BUDGET - chd_open)
        chd_stop("R0502", chd_line, chd_column, "arena budget exceeded");
    if (chd_region == NULL) {
        int chd_flags = MAP_PRIVATE | MAP_ANON;
#ifdef __linux__
        chd_flags |= MAP_NORESERVE;
#endif
        void *chd_mapping = mmap(NULL, CHD_REGION_SIZE, PROT_READ | PROT_WRITE, chd_flags, -1, 0);
        if (chd_mapping == MAP_FAILED) _Exit(104);
        chd_region = chd_mapping;
#if !CHD_ASAN
        atomic_store_explicit(&chd_region_low, (uintptr_t)chd_region, memory_order_relaxed);
        atomic_store_explicit(&chd_region_high, (uintptr_t)(chd_region + CHD_REGION_SIZE), memory_order_relaxed);
#endif
    }
    int64_t chd_start = (chd_top + 7) & ~INT64_C(7);
    chd_open += chd_cap;
    chd_top = chd_start + chd_cap;
    return (chd_arena){chd_region + chd_start, chd_cap, 0};
}

static __attribute__((noinline)) void *chd_alloc(chd_arena *chd_a, int64_t chd_n,
        int64_t chd_size, int64_t chd_align, int chd_line, int chd_column) {
    if (chd_n < 0)
        chd_stop("R0501", chd_line, chd_column, "negative allocation count");
    int64_t chd_start = (chd_a->used + chd_align - 1) & -chd_align;
    if (chd_start > chd_a->cap || chd_n > (chd_a->cap - chd_start) / chd_size)
        chd_stop("R0503", chd_line, chd_column, "allocation exceeds arena capacity");
    chd_a->used = chd_start + chd_n * chd_size;
    return chd_a->base + chd_start;
}

#define CHD_PRINT_INT(chd_type, chd_suffix, chd_wide, chd_format) \
    static void chd_print_##chd_suffix(chd_type chd_value) { \
        char chd_buffer[32]; \
        int chd_n = snprintf(chd_buffer, sizeof chd_buffer, chd_format "\n", (chd_wide)chd_value); \
        chd_write(STDOUT_FILENO, chd_buffer, (size_t)chd_n); \
    }

CHD_PRINT_INT(int8_t, i8, int64_t, "%" PRId64)
CHD_PRINT_INT(int16_t, i16, int64_t, "%" PRId64)
CHD_PRINT_INT(int32_t, i32, int64_t, "%" PRId64)
CHD_PRINT_INT(int64_t, i64, int64_t, "%" PRId64)
CHD_PRINT_INT(uint8_t, u8, uint64_t, "%" PRIu64)
CHD_PRINT_INT(uint16_t, u16, uint64_t, "%" PRIu64)
CHD_PRINT_INT(uint32_t, u32, uint64_t, "%" PRIu64)
CHD_PRINT_INT(uint64_t, u64, uint64_t, "%" PRIu64)
#undef CHD_PRINT_INT

static void chd_print_bool(bool chd_value) {
    if (chd_value) chd_write(STDOUT_FILENO, "true\n", 5);
    else chd_write(STDOUT_FILENO, "false\n", 6);
}

static __attribute__((noinline)) void chd_print_str(chd_str chd_value) {
    uint8_t chd_lf = '\n';
    struct iovec chd_parts[2] = {
        {(void *)chd_value.p, (size_t)chd_value.len},
        {&chd_lf, 1}
    };
    struct iovec *chd_part = chd_parts + (chd_value.len == 0);
    while (chd_part != chd_parts + 2) {
        ssize_t chd_n = writev(STDOUT_FILENO, chd_part, (int)(chd_parts + 2 - chd_part));
        if (chd_n < 0 && errno == EINTR) continue;
        if (chd_n <= 0) _Exit(103);
        if ((size_t)chd_n > chd_part->iov_len) return; // Also wrote the line feed.
        if ((size_t)chd_n == chd_part->iov_len) {
            ++chd_part;
        } else {
            chd_part->iov_base = (uint8_t *)chd_part->iov_base + chd_n;
            chd_part->iov_len -= (size_t)chd_n;
        }
    }
}

static __attribute__((noinline)) bool chd_is_utf8(const uint8_t *chd_bytes, int64_t chd_len) {
    while (chd_len != 0) {
        uint32_t chd_value = *chd_bytes++;
        --chd_len;
        if (chd_value < 0x80) continue;
        int chd_tail;
        uint32_t chd_min;
        if (chd_value >= 0xc2 && chd_value <= 0xdf) {
            chd_tail = 1;
            chd_min = 0x80;
            chd_value &= 0x1f;
        } else if (chd_value >= 0xe0 && chd_value <= 0xef) {
            chd_tail = 2;
            chd_min = 0x800;
            chd_value &= 0x0f;
        } else if (chd_value >= 0xf0 && chd_value <= 0xf4) {
            chd_tail = 3;
            chd_min = 0x10000;
            chd_value &= 0x07;
        } else {
            return false;
        }
        if (chd_len < chd_tail) return false;
        chd_len -= chd_tail;
        while (chd_tail-- != 0) {
            uint8_t chd_byte = *chd_bytes++;
            if (chd_byte < 0x80 || chd_byte > 0xbf) return false;
            chd_value = (chd_value << 6) | (chd_byte & 0x3f);
        }
        if (chd_value < chd_min || chd_value > 0x10ffff ||
            (chd_value >= 0xd800 && chd_value <= 0xdfff)) return false;
    }
    return true;
}

static void chd_print_float(double chd_value, const char *chd_format) {
    if (isnan(chd_value)) chd_write(STDOUT_FILENO, "nan\n", 4);
    else if (isinf(chd_value)) {
        if (signbit(chd_value)) chd_write(STDOUT_FILENO, "-inf\n", 5);
        else chd_write(STDOUT_FILENO, "inf\n", 4);
    } else if (chd_value == 0.0 && signbit(chd_value)) {
        chd_write(STDOUT_FILENO, "-0\n", 3);
    } else {
        char chd_buffer[64];
        int chd_n = snprintf(chd_buffer, sizeof chd_buffer, chd_format, chd_value);
        chd_write(STDOUT_FILENO, chd_buffer, (size_t)chd_n);
    }
}

static void chd_print_f32(float chd_value) { chd_print_float((double)chd_value, "%.9g\n"); }
static void chd_print_f64(double chd_value) { chd_print_float(chd_value, "%.17g\n"); }

static int64_t chd_clock_ns(void) {
#if CHD_VIRTUAL_CLOCK
    static uint64_t chd_time;
    uint64_t chd_now = chd_time;
    chd_time += 1000;
    return (int64_t)chd_now;
#else
    struct timespec chd_time;
    if (clock_gettime(CLOCK_MONOTONIC, &chd_time) != 0)
        chd_fail("internal error: could not read monotonic clock\n");
    return (int64_t)((uint64_t)chd_time.tv_sec * UINT64_C(1000000000) +
                     (uint64_t)chd_time.tv_nsec);
#endif
}

// On macOS UBSan otherwise aborts instead of using its configured exit code.
const char *__ubsan_default_options(void) { return "halt_on_error=1:exitcode=102:abort_on_error=0"; }
`

const cEntry = cStart + cReturn + "int main(void) {" + cSignals + cStackSetup
const cStart = `
#line 1 "<chidoli runtime>"

#if !CHD_ASAN
static _Atomic uintptr_t chd_guard_low, chd_guard_high;
static alignas(max_align_t) unsigned char chd_altstack[64 * 1024];

static void chd_signal_handler(int chd_sig, siginfo_t *chd_info, void *chd_context) {
    (void)chd_sig;
    (void)chd_context;
    uintptr_t chd_address = (uintptr_t)chd_info->si_addr;
    uintptr_t chd_region_start = atomic_load_explicit(&chd_region_low, memory_order_relaxed);
    uintptr_t chd_region_end = atomic_load_explicit(&chd_region_high, memory_order_relaxed);
    if (chd_region_start <= chd_address && chd_address < chd_region_end) _exit(104);
    uintptr_t chd_low = atomic_load_explicit(&chd_guard_low, memory_order_relaxed);
    uintptr_t chd_high = atomic_load_explicit(&chd_guard_high, memory_order_relaxed);
    ssize_t chd_written;
    if (chd_low <= chd_address && chd_address < chd_high) {
        static const char chd_message[] = "internal error: stack overflow\n";
        chd_written = write(STDERR_FILENO, chd_message, sizeof chd_message - 1);
    } else {
        static const char chd_message[] = "internal error: unexpected signal\n";
        chd_written = write(STDERR_FILENO, chd_message, sizeof chd_message - 1);
    }
    // The diagnostic is best effort. Exit even if the write fails.
    (void)chd_written;
    _exit(3);
}

static void chd_setup_handler(void) {
    stack_t chd_alternate = {.ss_sp = chd_altstack, .ss_size = sizeof chd_altstack};
    struct sigaction chd_action = {0};
    chd_action.sa_sigaction = chd_signal_handler;
    chd_action.sa_flags = SA_SIGINFO | SA_ONSTACK;
    if (sigemptyset(&chd_action.sa_mask) != 0 || sigaltstack(&chd_alternate, NULL) != 0 ||
        sigaction(SIGSEGV, &chd_action, NULL) != 0 || sigaction(SIGBUS, &chd_action, NULL) != 0)
        chd_fail("internal error: could not install stack signal handler\n");
}
#endif

static void *chd_start(void *chd_unused) {
    (void)chd_unused;
#if !CHD_ASAN
    chd_setup_handler();
#endif
    chd_init_globals();
    chd_used = CHD_MAIN_COST;
    chdu_main();
`
const cReturn = `    return NULL;
}

`
const cSignals = `
    if (signal(SIGPIPE, SIG_IGN) == SIG_ERR || signal(SIGXFSZ, SIG_IGN) == SIG_ERR)
        chd_fail("internal error: could not ignore output signals\n");
`
const cStackSetup = `#ifdef __APPLE__
    size_t chd_guard_size = (size_t)64 << 20;
#else
    long chd_page = sysconf(_SC_PAGESIZE);
    if (chd_page <= 0) chd_fail("internal error: could not read page size\n");
    size_t chd_guard_size = (size_t)chd_page;
#endif

#if defined(__APPLE__) && !CHD_ASAN
    size_t chd_total = (size_t)328 << 20;
    if (pthread_get_stacksize_np(pthread_self()) != chd_total)
        chd_fail("internal error: unexpected main stack size\n");
    uintptr_t chd_top_address = (uintptr_t)pthread_get_stackaddr_np(pthread_self());
    char *chd_mapping = (char *)(chd_top_address - chd_total);
    if (mprotect(chd_mapping, chd_guard_size, PROT_NONE) != 0)
        chd_fail("internal error: could not protect program stack\n");
#else
#if CHD_ASAN
    size_t chd_stack_size = (size_t)8 << 30;
#else
    size_t chd_stack_size = (size_t)264 << 20;
#endif
    size_t chd_mapping_size = chd_guard_size + chd_stack_size;
    char *chd_mapping = mmap(NULL, chd_mapping_size, PROT_NONE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (chd_mapping == MAP_FAILED ||
        mprotect(chd_mapping + chd_guard_size, chd_stack_size, PROT_READ | PROT_WRITE) != 0)
        chd_fail("internal error: could not allocate program stack\n");
#endif

#if !CHD_ASAN
    if (!atomic_is_lock_free(&chd_guard_low) || !atomic_is_lock_free(&chd_guard_high) ||
        !atomic_is_lock_free(&chd_region_low) || !atomic_is_lock_free(&chd_region_high))
        chd_fail("internal error: signal address atomics are not lock-free\n");
    atomic_store_explicit(&chd_guard_low, (uintptr_t)chd_mapping, memory_order_relaxed);
    atomic_store_explicit(&chd_guard_high, (uintptr_t)(chd_mapping + chd_guard_size), memory_order_relaxed);
#endif

#if defined(__APPLE__) && !CHD_ASAN
    chd_start(NULL);
#else
    pthread_t chd_thread;
    pthread_attr_t chd_attr;
    if (pthread_attr_init(&chd_attr) != 0 ||
        pthread_attr_setstack(&chd_attr, chd_mapping + chd_guard_size, chd_stack_size) != 0 ||
        pthread_create(&chd_thread, &chd_attr, chd_start, NULL) != 0)
        chd_fail("internal error: could not start program thread\n");
    int chd_destroyed = pthread_attr_destroy(&chd_attr);
    (void)chd_destroyed;
    if (pthread_join(chd_thread, NULL) != 0)
        chd_fail("internal error: could not join program thread\n");
    int chd_unmapped = munmap(chd_mapping, chd_mapping_size);
    (void)chd_unmapped;
#endif
    return 0;
}
`
