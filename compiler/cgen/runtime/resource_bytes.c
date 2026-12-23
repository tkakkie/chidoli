
/* The target is little endian. Inspect NaNs as bits, without loading
   a possibly signaling value into a floating-point register. */
static const unsigned char chd_nan32[] = {0, 0, 192, 127};
static const unsigned char chd_nan64[] = {0, 0, 0, 0, 0, 0, 248, 127};
static bool chd_canonical(const unsigned char *p, size_t width) {
    if (width == 4) {
        uint32_t u;
        memcpy(&u, p, 4);
        return (u & UINT32_C(0x7fffffff)) <= UINT32_C(0x7f800000) || u == UINT32_C(0x7fc00000);
    }
    uint64_t u;
    memcpy(&u, p, 8);
    return (u & UINT64_C(0x7fffffffffffffff)) <= UINT64_C(0x7ff0000000000000) || u == UINT64_C(0x7ff8000000000000);
}
static void chd_put_bytes(const void *p, int64_t len, size_t width, bool floating) {
    static const char hex[] = "0123456789abcdef";
    chd_add(" x");
    for (int64_t i = 0; i < len; ++i) {
        const unsigned char *v = (const unsigned char *)p + (size_t)i * width;
        if (floating && !chd_canonical(v, width)) v = width == 4 ? chd_nan32 : chd_nan64;
        for (size_t j = 0; j < width; ++j) {
            if (chd_len + 2 > sizeof chd_text) chd_part();
            chd_text[chd_len++] = hex[v[j] >> 4];
            chd_text[chd_len++] = hex[v[j] & 15];
        }
    }
    chd_part();
}
