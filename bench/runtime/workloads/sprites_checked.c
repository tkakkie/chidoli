#include "common.h"
#include <stdbool.h>

#define COUNT 64000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define ROOM_WIDTH 20
#define ROOM_HEIGHT 12
#define ROOM_TILES (ROOM_WIDTH * ROOM_HEIGHT)
#define TILE_SIZE 8
#define SCREEN_WIDTH 160
#define SCREEN_HEIGHT 96

#define CHD_BUDGET ((int64_t)67108864)
#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define COST_IS_WALL ((int64_t)440)
#define COST_UPDATE_SPRITES ((int64_t)583)
#define COST_DRAW_SPRITES ((int64_t)488)
#define COST_RUN ((int64_t)(1896 + 16 * MEASURED_FRAMES))
#define COST_MAIN ((int64_t)2313)

#define SLOT_FREE_BIT ((uint32_t)0x80000000u)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

struct Screen;
struct Rect {
    int32_t x;
    int32_t y;
    int32_t width;
    int32_t height;
    uint32_t color;
};

struct Screen *sprites_open(int32_t width, int32_t height);
void sprites_draw(struct Screen *screen, const struct Rect *rects, int64_t rects_len_);
uint32_t sprites_hash(const struct Screen *screen);
void sprites_close(struct Screen *screen);

typedef struct {
    uint32_t tag;
} Tile;

typedef struct {
    Tile tiles[ROOM_TILES];
} Room;

typedef struct {
    int32_t x;
    int32_t y;
    int32_t vx;
    int32_t vy;
    int32_t timer;
    uint32_t color;
} Sprite;

typedef struct {
    uint32_t id;
    uint32_t slot;
    uint32_t gen;
} chd_handle;

typedef struct {
    uint32_t gen;
    uint32_t row;
    uint32_t owner;
} chd_slot;

typedef struct {
    Sprite *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
} SpritePool;

typedef struct {
    struct Rect *p;
    int64_t len;
    int64_t cap;
} RectList;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static int64_t chd_used = 0;
static int64_t chd_open = 0;
static int64_t chd_top = 0;
static uint32_t chd_pool_count = 0;

static inline int32_t chk_add_i32(int32_t a, int32_t b) {
    int32_t r;
    if (__builtin_add_overflow(a, b, &r)) stop_now();
    return r;
}

static inline int32_t chk_sub_i32(int32_t a, int32_t b) {
    int32_t r;
    if (__builtin_sub_overflow(a, b, &r)) stop_now();
    return r;
}

static inline int32_t chk_neg_i32(int32_t a) {
    return chk_sub_i32(0, a);
}

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static SpritePool pool_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(chd_slot)) stop_now();
    int64_t r = align_up(s + n * (int64_t)sizeof(chd_slot), 8);
    if (r > a->cap || n > (a->cap - r) / (int64_t)sizeof(Sprite)) stop_now();
    if (chd_pool_count >= UINT32_MAX) stop_now();
    a->used = r + n * (int64_t)sizeof(Sprite);
    chd_pool_count += 1;
    SpritePool p;
    p.rows = (Sprite *)(a->base + r);
    p.slots = (chd_slot *)(a->base + s);
    p.len = 0;
    p.cap = (uint32_t)n;
    p.id = chd_pool_count;
    p.free = SLOT_NONE;
    p.fresh = 0;
    return p;
}

static chd_handle pool_insert(SpritePool *p, Sprite v) {
    uint32_t s;
    if (p->free != SLOT_NONE) {
        s = p->free;
        uint32_t next = p->slots[s].row;
        p->free = (next == SLOT_NONE) ? SLOT_NONE : (next & ~SLOT_FREE_BIT);
    } else if (p->fresh < p->cap) {
        s = p->fresh;
        p->fresh += 1;
        p->slots[s].gen = 1;
    } else {
        stop_now();
    }
    uint32_t r = p->len;
    p->rows[r] = v;
    p->slots[s].row = r;
    p->slots[r].owner = s;
    p->len = r + 1;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static RectList list_alloc(Arena *a, int64_t cap) {
    if (cap < 0) stop_now();
    int64_t off = align_up(a->used, 8);
    if (off > a->cap || cap > (a->cap - off) / (int64_t)sizeof(struct Rect)) stop_now();
    a->used = off + cap * (int64_t)sizeof(struct Rect);
    RectList l;
    l.p = (struct Rect *)(a->base + off);
    l.len = 0;
    l.cap = cap;
    return l;
}

static Tile tile_of(uint8_t b) {
    if (b == '#') return (Tile){1};
    if (b == 'N') return (Tile){2};
    return (Tile){0};
}

static void load_room(const char *text, int64_t len, Room *room) {
    if (len != ROOM_TILES) stop_now();
    for (int64_t i = 0; i < len; i++) {
        room->tiles[chk_idx(i, ROOM_TILES)] = tile_of((uint8_t)text[i]);
    }
}

static bool is_wall(const Room *room, int32_t x, int32_t y) {
    if (x < 0 || y < 0) {
        return true;
    }
    int64_t col = (int64_t)(x / TILE_SIZE);
    int64_t row = (int64_t)(y / TILE_SIZE);
    if (col >= ROOM_WIDTH || row >= ROOM_HEIGHT) {
        return true;
    }
    switch (room->tiles[chk_idx(row * ROOM_WIDTH + col, ROOM_TILES)].tag) {
    case 0:
        return false;
    case 1:
        return true;
    default:
        return false;
    }
}

static void update_sprites(SpritePool *sprites, const Room *room) {
    for (int64_t i = 0; i < (int64_t)sprites->len; i++) {
        int32_t nx = chk_add_i32(sprites->rows[chk_idx(i, (int64_t)sprites->len)].x,
                                 sprites->rows[chk_idx(i, (int64_t)sprites->len)].vx);
        int32_t cur_y = sprites->rows[chk_idx(i, (int64_t)sprites->len)].y;
        if (chd_used + COST_IS_WALL > CHD_BUDGET) stop_now();
        chd_used += COST_IS_WALL;
        bool wall_x = is_wall(room, nx, cur_y);
        chd_used -= COST_IS_WALL;
        if (wall_x) {
            sprites->rows[chk_idx(i, (int64_t)sprites->len)].vx =
                chk_neg_i32(sprites->rows[chk_idx(i, (int64_t)sprites->len)].vx);
        } else {
            sprites->rows[chk_idx(i, (int64_t)sprites->len)].x = nx;
        }
        int32_t ny = chk_add_i32(sprites->rows[chk_idx(i, (int64_t)sprites->len)].y,
                                 sprites->rows[chk_idx(i, (int64_t)sprites->len)].vy);
        int32_t cur_x = sprites->rows[chk_idx(i, (int64_t)sprites->len)].x;
        if (chd_used + COST_IS_WALL > CHD_BUDGET) stop_now();
        chd_used += COST_IS_WALL;
        bool wall_y = is_wall(room, cur_x, ny);
        chd_used -= COST_IS_WALL;
        if (wall_y) {
            sprites->rows[chk_idx(i, (int64_t)sprites->len)].vy =
                chk_neg_i32(sprites->rows[chk_idx(i, (int64_t)sprites->len)].vy);
        } else {
            sprites->rows[chk_idx(i, (int64_t)sprites->len)].y = ny;
        }
        if (sprites->rows[chk_idx(i, (int64_t)sprites->len)].timer > 0) {
            sprites->rows[chk_idx(i, (int64_t)sprites->len)].timer =
                chk_sub_i32(sprites->rows[chk_idx(i, (int64_t)sprites->len)].timer, 1);
        } else {
            sprites->rows[chk_idx(i, (int64_t)sprites->len)].timer = 15;
            sprites->rows[chk_idx(i, (int64_t)sprites->len)].color =
                sprites->rows[chk_idx(i, (int64_t)sprites->len)].color ^ 0x00102030u;
        }
    }
}

static void draw_sprites(struct Screen *screen, const SpritePool *sprites, RectList *rects) {
    rects->len = 0;
    for (int64_t i = 0; i < (int64_t)sprites->len; i++) {
        Sprite s = sprites->rows[chk_idx(i, (int64_t)sprites->len)];
        if (rects->len >= rects->cap) stop_now();
        rects->p[rects->len] = (struct Rect){s.x, s.y, 1, 1, s.color};
        rects->len += 1;
    }
    sprites_draw(screen, rects->p, rects->len);
}

static void *bench_main(void *arg) {
    (void)arg;
    static const char room_text[] =
        "####################"
        "#..................#"
        "#.N..............N.#"
        "#..................#"
        "#....####..####....#"
        "#....#........#....#"
        "#....#........#....#"
        "#....####..####....#"
        "#..................#"
        "#.N..............N.#"
        "#..................#"
        "####################";

    chd_used = COST_MAIN;
    Room room;
    memset(&room, 0, sizeof(room));
    load_room(room_text, (int64_t)(sizeof(room_text) - 1), &room);

    struct Screen *screen = sprites_open(SCREEN_WIDTH, SCREEN_HEIGHT);
    if (screen == NULL) stop_now();

    if (chd_used + COST_RUN > CHD_BUDGET) stop_now();
    chd_used += COST_RUN;

    int64_t pool_bytes = (int64_t)COUNT * 40 + 1024;
    int64_t frame_bytes = (int64_t)COUNT * 24 + 1024;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    int64_t checksum = 0;
    int64_t bias = (clock_ns() < 0) ? 1 : 0;

    uint8_t *pool_buf = (uint8_t *)malloc((size_t)pool_bytes);
    uint8_t *frame_buf = (uint8_t *)malloc((size_t)frame_bytes);
    if (pool_buf == NULL || frame_buf == NULL) stop_now();

    if (pool_bytes < 0 || pool_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
    Arena mem = {pool_buf, pool_bytes, 0};
    chd_open += pool_bytes;
    chd_top += pool_bytes;
    SpritePool sprites = pool_alloc(&mem, COUNT);
    uint32_t rng = (uint32_t)(2463534242LL + bias);
    for (int64_t i = 0; i < COUNT; i++) {
        rng = rng ^ (rng << 13);
        rng = rng ^ (rng >> 17);
        rng = rng ^ (rng << 5);
        int32_t x = (int32_t)(16 + (int64_t)(rng % 128u));
        rng = rng ^ (rng << 13);
        rng = rng ^ (rng >> 17);
        rng = rng ^ (rng << 5);
        int32_t y = (int32_t)(16 + (int64_t)(rng % 64u));
        int32_t vx = ((i + bias) % 2 == 0) ? -1 : 1;
        int32_t vy = ((i + bias) % 3 == 0) ? -1 : 1;
        uint32_t color = (uint32_t)(0x204060LL + ((i * 2654435761LL) & 0x00ffffffLL));
        Sprite s = {x, y, vx, vy, (int32_t)((i + bias) % 16), color};
        (void)pool_insert(&sprites, s);
    }

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        if (frame_bytes < 0 || frame_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
        int64_t saved_open = chd_open;
        int64_t saved_top = chd_top;
        Arena frame_mem = {frame_buf, frame_bytes, 0};
        chd_open = saved_open + frame_bytes;
        chd_top = align_up(saved_top, 8) + frame_bytes;
        RectList rects = list_alloc(&frame_mem, COUNT);
        if (chd_used + COST_UPDATE_SPRITES > CHD_BUDGET) stop_now();
        chd_used += COST_UPDATE_SPRITES;
        update_sprites(&sprites, &room);
        chd_used -= COST_UPDATE_SPRITES;
        if (chd_used + COST_DRAW_SPRITES > CHD_BUDGET) stop_now();
        chd_used += COST_DRAW_SPRITES;
        draw_sprites(screen, &sprites, &rects);
        chd_used -= COST_DRAW_SPRITES;
        chd_open = saved_open;
        chd_top = saved_top;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
    }

    for (int64_t i = 0; i < (int64_t)sprites.len; i++) {
        checksum += (int64_t)sprites.rows[chk_idx(i, (int64_t)sprites.len)].x;
        checksum += (int64_t)sprites.rows[chk_idx(i, (int64_t)sprites.len)].y * 2;
        checksum += (int64_t)sprites.rows[chk_idx(i, (int64_t)sprites.len)].vx * 4;
        checksum += (int64_t)sprites.rows[chk_idx(i, (int64_t)sprites.len)].vy * 8;
        checksum += (int64_t)sprites.rows[chk_idx(i, (int64_t)sprites.len)].timer * 16;
        checksum += (int64_t)sprites.rows[chk_idx(i, (int64_t)sprites.len)].color * 32;
    }
    checksum += (int64_t)sprites_hash(screen);

    free(frame_buf);
    free(pool_buf);
    chd_open -= pool_bytes;
    chd_top -= pool_bytes;
    chd_used -= COST_RUN;
    sprites_close(screen);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRId64 "\n", checksum);
    return NULL;
}

int main(void) {
    return run_on_stack(bench_main);
}
