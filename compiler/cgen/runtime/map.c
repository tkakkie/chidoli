
// Each occupied table place stores its row plus one. The arena budget
// bounds both the power of two and every row index well below UINT32_MAX.
_Static_assert(CHD_ARENA_BUDGET <= INT32_MAX, "map indices fit in uint32_t");

// For a positive capacity, 2 * cap - 1 fits in uint32_t and is nonzero.
static inline unsigned chd_map_shift(int64_t cap) {
    return (unsigned)__builtin_clz((uint32_t)(2 * cap - 1));
}

static inline uint32_t chd_map_places(int64_t cap) {
    return cap == 0 ? 0 : (UINT32_MAX >> chd_map_shift(cap)) + 1;
}

static void chd_map_alloc(chd_arena *arena, int64_t n,
                          int64_t key_size, int64_t key_align,
                          int64_t value_size, int64_t value_align,
                          uint32_t **table, void **keys, void **values,
                          int line, int column) {
    if (n < 0)
        chd_stop("R0501", line, column, "negative allocation count");
    if (n > arena->cap / 8)
        chd_stop("R0503", line, column, "allocation exceeds arena capacity");
    // Reserve in a copy until all three aligned ranges fit. chd_reserve
    // divides before multiplying and rounds even when the count is zero.
    chd_arena next = *arena;
    chd_allocation slots = chd_reserve(&next, chd_map_places(n), 4, 4, line, column);
    chd_allocation k = chd_reserve(&next, n, key_size, key_align, line, column);
    chd_allocation v = chd_reserve(&next, n, value_size, value_align, line, column);
    arena->used = next.used;
    *table = NULL;
    *keys = *values = NULL;
    if (n != 0) {
        *table = slots.p;
        *keys = k.p;
        *values = v.p;
        memset(slots.p, 0, slots.bytes);
    }
}

static inline uint32_t chd_map_mix(uint32_t x) {
    x = (uint32_t)((uint64_t)(x ^ (x >> 16)) * UINT32_C(0x85ebca6b));
    x = (uint32_t)((uint64_t)(x ^ (x >> 13)) * UINT32_C(0xc2b2ae35));
    return x ^ (x >> 16);
}

static inline uint32_t chd_map_integer_hash(uint64_t k) {
    return chd_map_mix((uint32_t)k ^ chd_map_mix((uint32_t)(k >> 32)));
}

static inline uint32_t chd_map_short_home(uint32_t k, unsigned shift) {
    // Both factors depend on the key: with a constant factor, keys in equal steps
    // (rows of coordinates, multiples) stay nearly linear and pile up. The constants
    // had the shortest probes of many tried on such families of keys.
    // A limit that remains: in about 1% of the possible starts, a long run of
    // consecutive keys from a large start averages more than 3 probes.
    return ((k ^ UINT32_C(0x83348e50)) * (k ^ UINT32_C(0xea583743))) >> shift;
}

#define CHD_MAP_EQUAL(a, b) ((a) == (b))
#define CHD_MAP_INTEGER_HOME(k, shift) (chd_map_integer_hash(k) & (UINT32_MAX >> (shift)))
#define CHD_MAP_HANDLE_HOME(k, shift) \
    (chd_map_mix(chd_map_integer_hash(((uint64_t)(k).id << 32) | (k).slot) ^ (k).gen) & \
     (UINT32_MAX >> (shift)))

// Hashing and row access are typed. Value pointers refer to the caller's
// temporaries. The arena and the probing code need no extra storage per row.
// Inline removal so loops can keep the map header and table mask in registers.
#define CHD_DEFINE_MAP(M, K, V, HOME, EQUAL) \
    typedef struct { uint32_t *table; K *keys; V *values; int64_t len, cap; } M; \
    static M M##_alloc(chd_arena *arena, int64_t n, int line, int column) { \
        M m; \
        void *keys, *values; \
        chd_map_alloc(arena, n, sizeof(K), _Alignof(K), sizeof(V), _Alignof(V), \
                      &m.table, &keys, &values, line, column); \
        m.keys = keys; \
        m.values = values; \
        m.len = 0; \
        m.cap = n; \
        return m; \
    } \
    static inline uint32_t M##_find(const M *m, K key, uint32_t mask, uint32_t *position) { \
        uint32_t slot = *position; \
        uint32_t row = m->table[slot]; \
        while (row != 0 && !EQUAL(m->keys[row - 1], key)) { \
            slot = (slot + 1) & mask; \
            row = m->table[slot]; \
        } \
        *position = slot; \
        return row; \
    } \
    static inline uint32_t M##_get(const M *m, K key, V *out) { \
        if (m->cap == 0) return 0; \
        unsigned shift = chd_map_shift(m->cap); \
        uint32_t slot = HOME(key, shift); \
        uint32_t row = M##_find(m, key, UINT32_MAX >> shift, &slot); \
        if (row == 0) return 0; \
        __builtin_memcpy(out, &m->values[row - 1], sizeof(V)); \
        return 1; \
    } \
    static inline uint32_t M##_put(M *m, K key, V *out, const V *value, int line, int column) { \
        if (m->cap == 0) chd_stop("R0508", line, column, "map is full"); \
        unsigned shift = chd_map_shift(m->cap); \
        uint32_t slot = HOME(key, shift); \
        uint32_t row = M##_find(m, key, UINT32_MAX >> shift, &slot); \
        uint32_t found = row != 0; \
        if (found) { \
            __builtin_memcpy(out, &m->values[row - 1], sizeof(V)); \
        } else { \
            if (m->len == m->cap) chd_stop("R0508", line, column, "map is full"); \
            m->keys[m->len] = key; \
            row = (uint32_t)++m->len; \
            m->table[slot] = row; \
        } \
        __builtin_memcpy(&m->values[row - 1], value, sizeof(V)); \
        return found; \
    } \
    static inline __attribute__((always_inline)) uint32_t M##_remove(M *m, K key, V *out) { \
        if (m->len == 0) return 0; \
        unsigned shift = chd_map_shift(m->cap); \
        uint32_t mask = UINT32_MAX >> shift; \
        uint32_t hole = HOME(key, shift); \
        uint32_t entry = M##_find(m, key, mask, &hole); \
        if (entry == 0) return 0; \
        uint32_t row = entry - 1; \
        __builtin_memcpy(out, &m->values[row], sizeof(V)); \
        /* Shift only entries whose probe path crosses the hole. */ \
        for (uint32_t slot = (hole + 1) & mask; m->table[slot] != 0; slot = (slot + 1) & mask) { \
            uint32_t home = HOME(m->keys[m->table[slot] - 1], shift); \
            if (((hole - home) & mask) < ((slot - home) & mask)) { \
                m->table[hole] = m->table[slot]; \
                hole = slot; \
            } \
        } \
        m->table[hole] = 0; \
        uint32_t last = (uint32_t)--m->len; \
        if (row != last) { \
            K moved = m->keys[last]; \
            /* The row index identifies the entry without reading candidate keys. */ \
            uint32_t slot = HOME(moved, shift); \
            while (m->table[slot] != last + 1) slot = (slot + 1) & mask; \
            m->table[slot] = row + 1; \
            m->keys[row] = moved; \
            __builtin_memcpy(&m->values[row], &m->values[last], sizeof(V)); \
        } \
        return 1; \
    } \
    static inline void M##_clear(M *m) { \
        if (m->len != 0) { \
            __builtin_memset(m->table, 0, sizeof(*m->table) * chd_map_places(m->cap)); \
            m->len = 0; \
        } \
    }
