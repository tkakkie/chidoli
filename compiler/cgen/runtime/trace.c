static const char chd_header[] = CHD_RECORD_HEADER;

static char chd_text[4096];
static size_t chd_len;
#define chd_add(...) do { \
    int n = snprintf(chd_text + chd_len, sizeof chd_text - chd_len, __VA_ARGS__); \
    if (n < 0 || (size_t)n >= sizeof chd_text - chd_len) _Exit(103); \
    chd_len += (size_t)n; \
} while (0)
static void chd_put_bool(bool v) { chd_add(" %s", v ? "true" : "false"); }
#define CHD_PUT_INT(bits) \
static void chd_put_i##bits(int##bits##_t v) { chd_add(" %" PRId64, (int64_t)v); } \
static void chd_put_u##bits(uint##bits##_t v) { chd_add(" %" PRIu64, (uint64_t)v); }
CHD_PUT_INT(8)
CHD_PUT_INT(16)
CHD_PUT_INT(32)
CHD_PUT_INT(64)
static void chd_put_f32(float v) {
    uint32_t bits;
    memcpy(&bits, &v, sizeof bits);
    if (isnan(v)) chd_add(" nan");
    else chd_add(" 0x%08" PRIx32, bits);
}
static void chd_put_f64(double v) {
    uint64_t bits;
    memcpy(&bits, &v, sizeof bits);
    if (isnan(v)) chd_add(" nan");
    else chd_add(" 0x%016" PRIx64, bits);
}
