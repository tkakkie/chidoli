#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct level_File;
struct level_File *level_open(const uint8_t *path, int64_t path_len_);
int64_t level_read(struct level_File *file, uint8_t *out, int64_t out_len_);
void level_close(struct level_File *file);
#endif
