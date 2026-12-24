#ifdef __clang__
/* Clang may leave a loop as it is in spite of its pragma (21.9). */
#pragma clang diagnostic ignored "-Wpass-failed"
#endif
typedef struct { const uint8_t *p; int64_t len; } chd_str;
_Static_assert(sizeof(chd_str) == 16 && _Alignof(chd_str) == 8, "layout of chd_str");

typedef struct { uint8_t *base; int64_t cap, used; } chd_arena;
typedef struct { int64_t chd_open, chd_top; } chd_arena_mark;

#define CHD_ARENA_BUDGET (INT64_C(1) << 30)

static uint64_t chd_used;
static int64_t chd_open, chd_top;
static _Noreturn void chd_stop(const char *, int, int, const char *);
static chd_arena chd_begin_arena(int64_t, int, int);
static void *chd_alloc(chd_arena *, int64_t, int64_t, int64_t, int, int);
static void *chd_alloc_zeroed(chd_arena *, int64_t, int64_t, int64_t, int, int);
static bool chd_is_utf8(const uint8_t *, int64_t);
static uint8_t *chd_copy_string(chd_arena *, const uint8_t *, int64_t, int, int);
static inline int64_t chd_clock_ns(void);
static void chd_print_str(chd_str);
static void chd_print_bool(bool);
static void chd_print_f32(float);
static void chd_print_f64(double);
#define CHD_PRINT_DECL(bits) \
    static void chd_print_i##bits(int##bits##_t); \
    static void chd_print_u##bits(uint##bits##_t);
CHD_PRINT_DECL(8)
CHD_PRINT_DECL(16)
CHD_PRINT_DECL(32)
CHD_PRINT_DECL(64)
#undef CHD_PRINT_DECL
