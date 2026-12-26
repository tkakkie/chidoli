
static FILE *chd_record;
static bool chd_changed;
static int chd_line, chd_column;
static inline void chd_location(int line, int column) {
    chd_line = line;
    chd_column = column;
}
// Only one thread at a time reads: main before it starts the program, then the program.
static int chd_next(void) {
    int c = getc_unlocked(chd_record);
    if (c == EOF && ferror(chd_record)) _Exit(103);
    return c;
}
static void chd_begin(const char *path) {
    chd_record = fopen(path, "rb");
    if (!chd_record) _Exit(103);
    for (size_t i = 0; i < sizeof chd_header - 1; ++i) {
        int c = chd_next();
        if (c == EOF) _Exit(103);
        if (c != chd_header[i]) chd_changed = true;
    }
}
static _Noreturn void chd_mismatch(const char *code, int line, int column, const char *message) {
    chd_stop(code, line, column, chd_changed ? "program is not the one that was recorded" : message);
}
static _Noreturn void chd_bad_call(void) {
    chd_mismatch("R0601", chd_line, chd_column, "call differs from record");
}
static void chd_part(void) {
    for (size_t i = 0; i < chd_len; ++i)
        if (chd_next() != chd_text[i]) chd_bad_call();
    chd_len = 0;
}
// Only complete lines have been validated. Read one result word, leaving a space
// for any following mut outputs. Otherwise require LF before decoding.
static const char *chd_value(void) {
    if (chd_next() != ' ') chd_bad_call();
    for (size_t i = 0; i <= 20; ++i) {
        int c = chd_next();
        if (c == EOF) chd_bad_call();
/* CHD_MORE_RESULTS */if (c == ' ') chd_bad_call();
        if (c == '\n') { chd_text[i] = 0; return chd_text; }
        chd_text[i] = (char)c;
    }
    chd_bad_call();
}
static bool chd_get_bool(void) {
    const char *s = chd_value();
    if (!strcmp(s, "true")) return true;
    if (!strcmp(s, "false")) return false;
    chd_bad_call();
}
#define CHD_GET_INT(bits) \
static int##bits##_t chd_get_i##bits(void) { \
    const char *s = chd_value(); char *end; errno = 0; \
    intmax_t v = strtoimax(s, &end, 10); \
    if (errno || *end || v < INT##bits##_MIN || v > INT##bits##_MAX) chd_bad_call(); \
    return (int##bits##_t)v; \
} \
static uint##bits##_t chd_get_u##bits(void) { \
    const char *s = chd_value(); char *end; errno = 0; \
    uintmax_t v = strtoumax(s, &end, 10); \
    if (errno || *s == '-' || *end || v > UINT##bits##_MAX) chd_bad_call(); \
    return (uint##bits##_t)v; \
}
CHD_GET_INT(8)
CHD_GET_INT(16)
CHD_GET_INT(32)
CHD_GET_INT(64)
#define CHD_GET_FLOAT(bits, type) \
static type chd_get_f##bits(void) { \
    const char *s = chd_value(); \
    if (!strcmp(s, "nan")) return NAN; \
    if (s[1] != 'x' || strlen(s) != 2 + bits/4) chd_bad_call(); \
    uint##bits##_t u = (uint##bits##_t)strtoumax(s, NULL, 16); \
    type v; memcpy(&v, &u, sizeof v); return v; \
}
CHD_GET_FLOAT(32, float)
CHD_GET_FLOAT(64, double)
static int64_t chd_trace_clock(int line, int column) {
    chd_location(line, column);
    chd_add("clock");
    chd_part();
    return chd_get_i64();
}
