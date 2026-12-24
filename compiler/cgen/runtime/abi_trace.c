
static int64_t chd_trace_clock(int, int);
static void chd_literal(const char *);
static void chd_part(void);
#if CHD_ABI_REPLAY
static inline void chd_location(int, int);
static int chd_next(void);
static _Noreturn void chd_bad_call(void);
#define CHD_TRACE_DECL(suffix, type) \
    static void chd_put_##suffix(type); \
    static type chd_get_##suffix(void);
#else
#define CHD_TRACE_DECL(suffix, type) static void chd_put_##suffix(type);
#endif
#define CHD_TRACE_INT(bits) \
    CHD_TRACE_DECL(i##bits, int##bits##_t) \
    CHD_TRACE_DECL(u##bits, uint##bits##_t)
CHD_TRACE_DECL(bool, bool)
CHD_TRACE_DECL(f32, float)
CHD_TRACE_DECL(f64, double)
CHD_TRACE_INT(8)
CHD_TRACE_INT(16)
CHD_TRACE_INT(32)
CHD_TRACE_INT(64)
#undef CHD_TRACE_INT
#undef CHD_TRACE_DECL
