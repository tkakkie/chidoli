#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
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
#endif

#include <stdlib.h>

struct Screen {
    int32_t width;
    int32_t height;
    uint32_t *pixels;
};

struct Screen *sprites_open(int32_t width, int32_t height) {
    if (width <= 0 || height <= 0 || width > INT32_MAX / height) {
        return NULL;
    }
    struct Screen *s = malloc(sizeof *s);
    if (!s) {
        return NULL;
    }
    s->width = width;
    s->height = height;
    s->pixels = calloc((size_t)width * (size_t)height, sizeof(uint32_t));
    if (!s->pixels) {
        free(s);
        return NULL;
    }
    return s;
}

static inline void sprites_put(struct Screen *s, int64_t x, int64_t y, uint32_t color) {
    if (x >= 0 && y >= 0 && x < s->width && y < s->height) {
        s->pixels[y * s->width + x] = color;
    }
}

void sprites_draw(struct Screen *screen, const struct Rect *rects, int64_t rects_len_) {
    for (int64_t i = 0; i < rects_len_; i++) {
        struct Rect r = rects[i];
        for (int32_t dy = 0; dy < r.height; dy++) {
            for (int32_t dx = 0; dx < r.width; dx++) {
                sprites_put(screen, (int64_t)r.x + dx, (int64_t)r.y + dy, r.color);
            }
        }
    }
}

uint32_t sprites_hash(const struct Screen *screen) {
    uint32_t h = 2166136261u;
    int32_t n = screen->width * screen->height;
    for (int32_t i = 0; i < n; i++) {
        h = (h ^ screen->pixels[i]) * 16777619u;
    }
    return h;
}

void sprites_close(struct Screen *screen) {
    free(screen->pixels);
    free(screen);
}
