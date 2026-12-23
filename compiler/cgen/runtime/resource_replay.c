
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

static fpos_t chd_outputs;
static void chd_save_outputs(void) {
    if (fgetpos(chd_record, &chd_outputs) != 0) _Exit(103);
}
static void chd_rewind_outputs(void) {
    if (fsetpos(chd_record, &chd_outputs) != 0) _Exit(103);
}

static void chd_restore_leaf(const unsigned char *p, const chd_value_layout *layout) {
    unsigned char bytes[8];
    for (size_t j = 0; j < layout->size; ++j) {
        unsigned hi = chd_digit();
        bytes[j] = (unsigned char)(16 * hi + chd_digit());
    }
    if (chd_float_leaf(layout) && !chd_canonical(bytes, layout->size)) chd_bad_call();
    if (!p) return;
    // Establish the number's effective type even in storage from an arena.
#define CHD_RESTORE(suffix, T) case CHD_HEX_##suffix: { \
        T value; \
        memcpy(&value, bytes, sizeof value); \
        memcpy((void *)p, &value, sizeof value); \
        break; \
    }
    switch (layout->scalar) {
    CHD_RESTORE(i8, int8_t)
    CHD_RESTORE(i16, int16_t)
    CHD_RESTORE(i32, int32_t)
    CHD_RESTORE(i64, int64_t)
    CHD_RESTORE(u8, uint8_t)
    CHD_RESTORE(u16, uint16_t)
    CHD_RESTORE(u32, uint32_t)
    CHD_RESTORE(u64, uint64_t)
    CHD_RESTORE(f32, float)
    CHD_RESTORE(f64, double)
    case CHD_HEX_bool: // No mut C value contains bool.
        chd_bad_call();
    }
#undef CHD_RESTORE
}

static void chd_check_leaf(const unsigned char *p, const chd_value_layout *layout) {
    (void)p;
    chd_restore_leaf(NULL, layout);
}

static void chd_read_value(void *p, const chd_value_layout *type, bool restore) {
    chd_walk_value(p, type, restore ? chd_restore_leaf : chd_check_leaf);
}
