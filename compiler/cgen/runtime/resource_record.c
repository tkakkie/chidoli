
/* Only live pointers are keys. Forget a moved pointer before the call
   that can free it, even when that call returns the same address. */
typedef struct chd__entry {
    const void *pointer;
    int64_t number;
    struct chd__entry *next;
} chd_entry;
static chd_entry **chd_table;
static size_t chd_slots, chd_count;
static int64_t chd_number;

static inline size_t chd_bucket(const void *p) {
    uintptr_t x = (uintptr_t)p;
    return (x ^ (x >> 12) ^ (x >> 5)) & (chd_slots - 1);
}

static void chd_opened(const void *p) {
    if (!p) { chd_add(" none"); return; }
    if (chd_count == chd_slots) {
        size_t old = chd_slots;
        if (old > SIZE_MAX / 2 / sizeof *chd_table) _Exit(103);
        chd_slots = old ? old * 2 : 16;
        chd_entry **table = malloc(chd_slots * sizeof *table);
        if (!table) _Exit(103);
        for (size_t i = 0; i < chd_slots; ++i) table[i] = NULL;
        for (size_t i = 0; i < old; ++i) {
            for (chd_entry *e = chd_table[i], *next; e; e = next) {
                next = e->next;
                size_t j = chd_bucket(e->pointer);
                e->next = table[j];
                table[j] = e;
            }
        }
        free(chd_table);
        chd_table = table;
    }
    size_t i = chd_bucket(p);
    chd_entry *e = malloc(sizeof *e);
    if (!e || chd_number == INT64_MAX) _Exit(103);
    *e = (chd_entry){p, ++chd_number, chd_table[i]};
    chd_table[i] = e;
    ++chd_count;
    chd_add(" #%" PRId64, e->number);
}

static void chd_put_resource(const void *p, bool move) {
    chd_entry **link = &chd_table[chd_bucket(p)];
    while (*link && (*link)->pointer != p) link = &(*link)->next;
    chd_entry *e = *link;
    if (!e) _Exit(103);
    chd_add(" #%" PRId64, e->number);
    if (move) { *link = e->next; free(e); --chd_count; }
}
