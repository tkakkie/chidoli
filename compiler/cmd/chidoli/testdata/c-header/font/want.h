#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct Font;
struct Vec2 {
    float x;
    float y;
};
struct Mark {
    struct Vec2 at;
    uint8_t long_[2];
};
struct Font *font_open(const uint8_t *path, int64_t path_len_);
void font_draw(const struct Font *font, const struct Mark *marks, int64_t marks_len_, float scale);
void font_close(struct Font *font);
#endif
