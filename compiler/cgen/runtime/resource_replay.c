
static uint64_t chd_number;
static uint64_t chd_opened(void) {
    const char *s = chd_value();
    if (!strcmp(s, "none")) return 0;
    if (*s != '#' || strtoumax(s + 1, NULL, 10) != ++chd_number) chd_bad_call();
    return chd_number;
}
static void chd_put_resource(uint64_t number, bool move) {
    (void)move;
    chd_add(" #%" PRIu64, number);
}
static unsigned chd_digit(void) {
    int c = chd_next();
    if (c >= '0' && c <= '9') return (unsigned)(c - '0');
    if (c >= 'a' && c <= 'f') return (unsigned)(c - 'a' + 10);
    chd_bad_call();
}
static void chd_get_number(void *out, size_t width, bool floating) {
    unsigned char *bytes = out;
    for (size_t j = 0; j < width; ++j) {
        unsigned hi = chd_digit();
        bytes[j] = (unsigned char)(16 * hi + chd_digit());
    }
    if (floating && !chd_canonical(bytes, width)) chd_bad_call();
}
/* A copy into arena storage must come from a declared number (27.5). */
#define CHD_GET_BYTES(type, p, len, floating) do { \
    if (chd_next() != ' ' || chd_next() != 'x') chd_bad_call(); \
    for (int64_t i = 0; i < (len); ++i) { \
        type value; \
        chd_get_number(&value, sizeof value, floating); \
        memcpy(&(p)[i], &value, sizeof value); \
    } \
} while (0)
