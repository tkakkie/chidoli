
// Each occupied table place stores its row plus one. The arena budget
// bounds both the power of two and every row index well below UINT32_MAX.
_Static_assert(CHD_ARENA_BUDGET <= INT32_MAX, "map indices fit in uint32_t");

static inline uint32_t chd_map_places(int64_t cap) {
    if (cap == 0) return 0;
    int64_t places = 2 * cap - 1;
    places |= places >> 1;
    places |= places >> 2;
    places |= places >> 4;
    places |= places >> 8;
    places |= places >> 16;
    return (uint32_t)(places + 1);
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

#define CHD_MAP_EQUAL(a, b) ((a) == (b))
#define CHD_MAP_HANDLE_HASH(k) \
    chd_map_mix(chd_map_integer_hash(((uint64_t)(k).id << 32) | (k).slot) ^ (k).gen)

// Hashing and row access are typed. Value pointers refer to the caller's
// temporaries. The arena and the probing code need no extra storage per row.
#define CHD_DEFINE_MAP(M, K, V, HASH, EQUAL) \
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
    static inline uint32_t M##_find(const M *m, K key, uint32_t mask) { \
        uint32_t slot = HASH(key) & mask; \
        while (m->table[slot] != 0 && !EQUAL(m->keys[m->table[slot] - 1], key)) \
            slot = (slot + 1) & mask; \
        return slot; \
    } \
    static inline uint32_t M##_get(const M *m, K key, V *out) { \
        if (m->len == 0) return 0; \
        uint32_t row = m->table[M##_find(m, key, chd_map_places(m->cap) - 1)]; \
        if (row == 0) return 0; \
        __builtin_memcpy(out, &m->values[row - 1], sizeof(V)); \
        return 1; \
    } \
    static inline uint32_t M##_put(M *m, K key, V *out, const V *value, int line, int column) { \
        if (m->cap == 0) chd_stop("R0508", line, column, "map is full"); \
        uint32_t slot = M##_find(m, key, chd_map_places(m->cap) - 1); \
        uint32_t row = m->table[slot]; \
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
    static uint32_t M##_remove(M *m, K key, V *out) { \
        if (m->len == 0) return 0; \
        uint32_t places = chd_map_places(m->cap), mask = places - 1; \
        uint32_t hole = M##_find(m, key, mask); \
        if (m->table[hole] == 0) return 0; \
        uint32_t row = m->table[hole] - 1; \
        __builtin_memcpy(out, &m->values[row], sizeof(V)); \
        /* Shift only entries whose probe path crosses the hole. */ \
        for (uint32_t slot = (hole + 1) & mask; m->table[slot] != 0; slot = (slot + 1) & mask) { \
            uint32_t home = HASH(m->keys[m->table[slot] - 1]) & mask; \
            if (((hole + places - home) & mask) < ((slot + places - home) & mask)) { \
                m->table[hole] = m->table[slot]; \
                hole = slot; \
            } \
        } \
        m->table[hole] = 0; \
        uint32_t last = (uint32_t)--m->len; \
        if (row != last) { \
            K moved = m->keys[last]; \
            m->table[M##_find(m, moved, mask)] = row + 1; \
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
