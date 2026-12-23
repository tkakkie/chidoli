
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

typedef struct chd__value_layout chd_value_layout;
typedef struct { size_t offset; const chd_value_layout *type; } chd_value_field;
struct chd__value_layout {
    size_t size, count;
    enum {
        CHD_HEX_bool, CHD_HEX_i8, CHD_HEX_i16, CHD_HEX_i32, CHD_HEX_i64,
        CHD_HEX_u8, CHD_HEX_u16, CHD_HEX_u32, CHD_HEX_u64, CHD_HEX_f32, CHD_HEX_f64
    } scalar;
    const chd_value_layout *element;
    const chd_value_field *fields;
};

static bool chd_float_leaf(const chd_value_layout *type) {
    return type->scalar == CHD_HEX_f32 || type->scalar == CHD_HEX_f64;
}

typedef void (*chd_leaf)(const void *, size_t, const chd_value_layout *);

static void chd_walk_value(const void *data, size_t offset, const chd_value_layout *type, chd_leaf visit) {
    if (type->element) {
        for (size_t i = 0; i < type->count; ++i)
            chd_walk_value(data, offset + i * type->element->size, type->element, visit);
    } else if (type->fields) {
        for (size_t i = 0; i < type->count; ++i)
            chd_walk_value(data, offset + type->fields[i].offset, type->fields[i].type, visit);
    } else {
        visit(data, offset, type);
    }
}

static void chd_put_leaf(const void *data, size_t offset, const chd_value_layout *type) {
    static const char hex[] = "0123456789abcdef";
    const unsigned char *v = (const unsigned char *)data + offset;
    unsigned char boolean;
    if (type->scalar == CHD_HEX_bool) {
        boolean = *(const bool *)v;
        v = &boolean;
    } else if (chd_float_leaf(type) && !chd_canonical(v, type->size)) {
        v = type->size == 4 ? chd_nan32 : chd_nan64;
    }
    for (size_t j = 0; j < type->size; ++j) {
        if (chd_len + 2 > sizeof chd_text) chd_part();
        chd_text[chd_len++] = hex[v[j] >> 4];
        chd_text[chd_len++] = hex[v[j] & 15];
    }
}

static void chd_put_value(const void *p, const chd_value_layout *type) {
    chd_walk_value(p, 0, type, chd_put_leaf);
}
