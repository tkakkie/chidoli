# Appendix F. Level sample

The v0.0.6 sample, a program of three files in one directory. `chidoli build main.chi --link level.c` must compile it with the C file at the end, and
`chidoli fmt --check` must accept each file. It reads a level from a file through a resource, counts its bytes in a map, and removes rows from two pools of
different types with one generic function. If the file `level.txt` in the current directory has the bytes `E.C.E` and a line feed, it prints `1`, `0`, `4` and `2`;
if there is none, `no level`. A file of 64 bytes or more gives
`the level is too long`; a shorter one with fewer than 2 or more than 16 different bytes, or with more than 16 `E` or more than 16 `C`, stops the program.

`level.chi`:

```text
pub union LoadError {
    NotFound
    TooLong
}

resource File

extern "level_open" fn open_file(path: ref str) -> Option[File]

extern "level_read" fn read_file(file: mut File, out: mut []u8) -> i64

extern "level_close" fn close_file(file: move File)

// Reads the file into `out` and returns how many bytes it has.
pub fn load(path: ref str, out: mut []u8) -> Result[i64, LoadError] {
    var file = ok_or(open_file(path), LoadError.NotFound)?
    defer close_file(move file)
    let count = read_file(mut file, mut out)
    if count >= out.len {
        return Err(LoadError.TooLong)
    }
    return Ok(count)
}
```

`pools.chi`:

```text
// Removes each row whose mark in `keep` is false, from the last to the first.
pub fn retain[T](pool: mut Pool[T], keep: ref []bool) {
    assert(keep.len == pool.rows.len)
    for i in 0..keep.len {
        let at = keep.len - 1 - i
        if not keep[at] {
            let h = handle_at(pool, at)
            let gone = remove(mut pool, h)
        }
    }
}
```

`main.chi`:

```text
import level
import pools

struct Enemy {
    x: i64
    hp: i64
}

struct Coin {
    x: i64
}

fn count_byte(seen: mut Map[u8, i64], b: u8) {
    match get(seen, b) {
        Some(n) {
            let old = put(mut seen, b, n + 1)
        }
        None {
            let old = put(mut seen, b, 1)
        }
    }
}

fn play(text: ref []u8, count: i64) {
    arena world(65536) {
        var enemies: Pool[Enemy] = alloc_pool(mut world, 16)
        var coins: Pool[Coin] = alloc_pool(mut world, 16)
        var seen: Map[u8, i64] = alloc_map(mut world, 16)
        for i in 0..count {
            let b = text[i]
            count_byte(mut seen, b)
            if b == 69 {
                let h = insert(mut enemies, Enemy{x: i, hp: i % 3})
            } else if b == 67 {
                let h = insert(mut coins, Coin{x: i})
            }
        }
        var alive: []bool = alloc_zeroed(mut world, enemies.rows.len)
        for i in 0..enemies.rows.len {
            alive[i] = enemies.rows[i].hp > 0
        }
        var left: []bool = alloc_zeroed(mut world, coins.rows.len)
        for i in 0..coins.rows.len {
            left[i] = coins.rows[i].x > 2
        }
        pools.retain(mut enemies, alive)
        pools.retain(mut coins, left)
        print(enemies.rows.len)
        print(coins.rows.len)
        print(seen.keys.len)
        print(seen.values[1])
    }
}

fn main() {
    var text: [64]u8 = zeroed()
    match level.load("level.txt", mut text) {
        Ok(count) {
            play(text, count)
        }
        Err(error) {
            match error {
                level.LoadError.NotFound {
                    print("no level")
                }
                level.LoadError.TooLong {
                    print("the level is too long")
                }
            }
        }
    }
}
```

`level.c`, which begins with the text that `chidoli check --c-header main.chi` writes:

```c
#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct level_File;
struct level_File *level_open(const uint8_t *path, int64_t path_len_);
int64_t level_read(struct level_File *file, uint8_t *out, int64_t out_len_);
void level_close(struct level_File *file);
#endif

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

struct level_File {
    FILE *stream;
};

struct level_File *level_open(const uint8_t *path, int64_t path_len_) {
    char name[256];
    if (path_len_ >= (int64_t)sizeof name) {
        return NULL;
    }
    if (path_len_ > 0) {
        memcpy(name, path, (size_t)path_len_);
    }
    name[path_len_] = 0;
    struct level_File *file = malloc(sizeof *file);
    if (file == NULL) {
        return NULL;
    }
    file->stream = fopen(name, "rb");
    if (file->stream == NULL) {
        free(file);
        return NULL;
    }
    return file;
}

int64_t level_read(struct level_File *file, uint8_t *out, int64_t out_len_) {
    if (out_len_ == 0) {
        return 0;
    }
    return (int64_t)fread(out, 1, (size_t)out_len_, file->stream);
}

void level_close(struct level_File *file) {
    fclose(file->stream);
    free(file);
}
```
