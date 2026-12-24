
typedef struct { uint32_t id, slot, gen; } chd_handle;
_Static_assert(sizeof(chd_handle) == 12 && _Alignof(chd_handle) == 4, "layout of chd_handle");

static inline bool chd_handle_equal(chd_handle a, chd_handle b) {
    return a.id == b.id && a.slot == b.slot && a.gen == b.gen;
}
