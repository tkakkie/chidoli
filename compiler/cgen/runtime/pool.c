
// An entry maps its slot to a row (or to the next free slot), and
// independently maps its row to a slot. The arena budget bounds all indices
// below the high bit, which marks an entry as unoccupied. Entries at or
// beyond fresh have not been initialized and must not be read.
typedef struct { uint32_t gen, row_or_next, slot_at_row; } chd_slot;
_Static_assert(sizeof(chd_slot) == 12 && _Alignof(chd_slot) == 4, "layout of chd_slot");

#define CHD_POOL_UNUSED UINT32_C(0x80000000)
#define CHD_POOL_END (CHD_POOL_UNUSED - 1)

static uint32_t chd_pools_made;

static void *chd_pool_alloc(chd_arena *arena, int64_t n, int64_t size,
                            chd_slot **slots, uint32_t *id, int line, int column) {
    if (n < 0)
        chd_stop("R0501", line, column, "negative allocation count");
    int64_t s = (arena->used + 7) & ~INT64_C(7);
    if (s > arena->cap || n > (arena->cap - s) / 12)
        chd_stop("R0503", line, column, "allocation exceeds arena capacity");
    int64_t r = (s + n * 12 + 7) & ~INT64_C(7);
    if (r > arena->cap || n > (arena->cap - r) / size)
        chd_stop("R0503", line, column, "allocation exceeds arena capacity");
    if (chd_pools_made == UINT32_MAX)
        chd_stop("R0507", line, column, "no pool id left");
    arena->used = r + n * size;
    *id = ++chd_pools_made;
    *slots = (chd_slot *)(arena->base + s);
    return arena->base + r;
}

static inline uint32_t chd_pool_take(chd_slot *slots, uint32_t cap, uint32_t *free_slot,
                              uint32_t *fresh, uint32_t row, int line, int column) {
    uint32_t slot;
    if (*free_slot != CHD_POOL_END) {
        slot = *free_slot;
        *free_slot = slots[slot].row_or_next & CHD_POOL_END;
    } else {
        if (*fresh == cap)
            chd_stop("R0506", line, column, "insert into full pool");
        slot = (*fresh)++;
        slots[slot].gen = 1;
    }
    slots[slot].row_or_next = row;
    slots[row].slot_at_row = slot;
    return slot;
}

static inline uint32_t chd_pool_find(const chd_slot *slots, uint32_t fresh,
                              uint32_t id, chd_handle handle) {
    if (handle.id != id || handle.slot >= fresh)
        return CHD_POOL_END;
    const chd_slot *slot = &slots[handle.slot];
    if (slot->gen != handle.gen || (slot->row_or_next & CHD_POOL_UNUSED))
        return CHD_POOL_END;
    return slot->row_or_next;
}

static inline void chd_pool_release(chd_slot *slots, uint32_t *free_slot,
                             uint32_t slot, uint32_t row, uint32_t last) {
    if (row != last) {
        uint32_t moved = slots[last].slot_at_row;
        slots[row].slot_at_row = moved;
        slots[moved].row_or_next = row;
    }
    slots[slot].row_or_next = CHD_POOL_UNUSED;
    if (++slots[slot].gen != UINT32_MAX) {
        slots[slot].row_or_next |= *free_slot;
        *free_slot = slot;
    }
}

// Instantiate the typed header and operations. Element arguments and
// results use pointers to caller temporaries, even for large value types.
#define CHD_DEFINE_POOL(P, T) \
    typedef struct { \
        T *rows; chd_slot *slots; uint32_t len, cap, id, free, fresh; \
    } P; \
    static P P##_alloc(chd_arena *arena, int64_t n, int line, int column) { \
        P pool; \
        pool.rows = chd_pool_alloc(arena, n, sizeof(T), &pool.slots, &pool.id, line, column); \
        pool.len = pool.fresh = 0; \
        pool.cap = (uint32_t)n; \
        pool.free = CHD_POOL_END; \
        return pool; \
    } \
    static inline chd_handle P##_insert(P *p, const T *value, int line, int column) { \
        uint32_t slot = chd_pool_take(p->slots, p->cap, &p->free, &p->fresh, p->len, line, column); \
        p->rows[p->len++] = *value; \
        return (chd_handle){p->id, slot, p->slots[slot].gen}; \
    } \
    static inline chd_handle P##_handle_at(const P *p, uint64_t row, int line, int column) { \
        if (row >= p->len) chd_stop("R0201", line, column, "index out of bounds"); \
        uint32_t slot = p->slots[row].slot_at_row; \
        return (chd_handle){p->id, slot, p->slots[slot].gen}; \
    } \
    static inline uint32_t P##_get(const P *p, chd_handle h, T *out) { \
        uint32_t row = chd_pool_find(p->slots, p->fresh, p->id, h); \
        if (row == CHD_POOL_END) return 0; \
        *out = p->rows[row]; \
        return 1; \
    } \
    static inline uint32_t P##_set(P *p, chd_handle h, T *out, const T *value) { \
        uint32_t row = chd_pool_find(p->slots, p->fresh, p->id, h); \
        if (row == CHD_POOL_END) return 0; \
        *out = p->rows[row]; \
        p->rows[row] = *value; \
        return 1; \
    } \
    static inline uint32_t P##_remove(P *p, chd_handle h, T *out) { \
        uint32_t row = chd_pool_find(p->slots, p->fresh, p->id, h); \
        if (row == CHD_POOL_END) return 0; \
        *out = p->rows[row]; \
        uint32_t last = --p->len; \
        if (row != last) p->rows[row] = p->rows[last]; \
        chd_pool_release(p->slots, &p->free, h.slot, row, last); \
        return 1; \
    }
