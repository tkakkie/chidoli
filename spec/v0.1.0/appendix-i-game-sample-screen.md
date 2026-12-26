# Appendix I. Game sample: the screen

The other files of the program of [Appendix H](appendix-h-game-sample.md). The C file draws into memory and takes its input from a script, so that every run is the
same. If the environment variable `CHIDOLI_FRAMES` names a directory, it also writes every tenth picture there. A window needs another C file with the same six
functions, and nothing else.

`draw.chi`:

```text
import game
import level

pub struct Rect {
    x: i32
    y: i32
    width: i32
    height: i32
    color: u32
}

pub resource Screen

extern "screen_open" fn open_screen(width: i32, height: i32) -> Option[Screen]

@noalloc
extern "screen_draw" fn draw_rects(screen: mut Screen, rects: ref []Rect)

@noalloc
extern "screen_text" fn draw_text(screen: mut Screen, text: ref []u8, x: i32, y: i32)

@noalloc
extern "screen_show" fn show(screen: mut Screen) -> u32

extern "screen_input" fn read_input(screen: mut Screen, input: mut game.Input) -> i32

extern "screen_close" fn close_screen(screen: move Screen)

pub fn open(width: i32, height: i32) -> Option[Screen] {
    return open_screen(width, height)
}

pub fn close(screen: move Screen) {
    close_screen(move screen)
}

// Reads the input of this frame; false when the player leaves the game.
pub fn poll(screen: mut Screen, input: mut game.Input) -> bool {
    return read_input(mut screen, mut input) != 0
}

fn append_text(out: mut List[u8], text: ref str) {
    for i in 0..text.len {
        append(mut out, text[i])
    }
}

// `rest` is never positive, because the smallest `i64` has no positive counterpart.
fn append_number(out: mut List[u8], number: i64) {
    var digits: [20]u8 = zeroed()
    var count: i64 = 0
    var rest = number
    if rest < 0 {
        append(mut out, '-')
    } else {
        rest = -rest
    }
    for {
        digits[count] = '0' + u8(-(rest % 10))
        count += 1
        rest = rest / 10
        if rest == 0 {
            break
        }
    }
    for i in 0..count {
        append(mut out, digits[count - 1 - i])
    }
}

fn square(at: Vec2, half: f32, color: u32) -> Rect {
    let size = i32(half * 2.0)
    return Rect{x: i32(at.x - half), y: i32(at.y - half), width: size, height: size, color: color}
}

fn enemy_color(mood: game.Mood) -> u32 {
    match mood {
        game.Mood.Wander(step) {
            return 0xc08040
        }
        game.Mood.Hunt {
            return 0xe04040
        }
        game.Mood.Stunned(left) {
            return 0xffffff
        }
    }
}

@noalloc
pub fn frame(screen: mut Screen, world: ref game.World, room: ref level.Room, rects: mut List[Rect], text: mut List[u8]) -> u32 {
    clear(mut rects)
    for i in 0..room.tiles.len {
        let x = i32(i % level.room_width) * 8
        let y = i32(i / level.room_width) * 8
        match room.tiles[i] {
            level.Tile.Floor {
                append(mut rects, Rect{x: x, y: y, width: 8, height: 8, color: 0x202028})
            }
            level.Tile.Wall {
                append(mut rects, Rect{x: x, y: y, width: 8, height: 8, color: 0x606070})
            }
            level.Tile.Nest {
                append(mut rects, Rect{x: x, y: y, width: 8, height: 8, color: 0x402020})
            }
        }
    }
    for i in 0..world.enemies.rows.len {
        append(mut rects, square(world.enemies.rows[i].at, 3.0, enemy_color(world.enemies.rows[i].mood)))
    }
    for i in 0..world.shots.rows.len {
        append(mut rects, square(world.shots.rows[i].at, 1.0, 0xffff80))
    }
    append(mut rects, square(world.player.at, 3.0, 0x40c0ff))
    draw_rects(mut screen, rects)
    clear(mut text)
    append_text(mut text, "SCORE ")
    append_number(mut text, world.score)
    append_text(mut text, "  LIFE ")
    append_number(mut text, world.player.health)
    draw_text(mut screen, text, 2, 2)
    return show(mut screen)
}
```

`main.chi`:

```text
import draw
import game
import level

fn play(screen: mut draw.Screen, room: ref level.Room) {
    arena storage(1048576) {
        var world = game.World{
            player: game.Player{at: Vec2{x: 80.0, y: 48.0}, facing: Vec2{x: 1.0, y: 0.0}, health: 20, cooldown: 0},
            enemies: alloc_pool(mut storage, game.max_enemies),
            shots: alloc_pool(mut storage, game.max_shots),
            random: 2463534242,
            score: 0,
            frame: 0,
        }
        var commands: List[game.Command] = alloc_list(mut storage, game.max_commands)
        var rects: List[draw.Rect] = alloc_list(mut storage, 1024)
        var text: List[u8] = alloc_list(mut storage, 64)
        var input: game.Input = zeroed()
        var pictures: u32 = 0
        for world.player.health > 0 and draw.poll(mut screen, mut input) {
            game.update(mut world, room, input, mut commands)
            let picture = draw.frame(mut screen, world, room, mut rects, mut text)
            pictures = wrapping_mul(pictures, 16777619) ^ picture
        }
        print(world.frame)
        print(world.score)
        print(world.player.health)
        print(world.enemies.rows.len)
        print(pictures)
    }
}

fn main() {
    var room: level.Room = zeroed()
    match level.read("#####################..................##.N..............N.##..................##....####..####....##....#........#....##....#........#....##....####..####....##..................##.N..............N.##..................#####################", mut room) {
        Ok(nests) {
            print(nests)
        }
        Err(error) {
            match error {
                level.LevelError.UnknownByte(b) {
                    print(b)
                }
                level.LevelError.WrongSize(size) {
                    print(size)
                }
            }
            return
        }
    }
    match draw.open(160, 96) {
        Some(opened) {
            var screen = move opened
            defer draw.close(move screen)
            play(mut screen, room)
        }
        None {
            print("no screen")
        }
    }
}
```

`screen.c`, which begins with the text that `chidoli check --c-header main.chi` writes:

```c
#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct draw_Screen;
struct draw_Rect {
    int32_t x;
    int32_t y;
    int32_t width;
    int32_t height;
    uint32_t color;
};
struct game_Input {
    int32_t dx;
    int32_t dy;
    int32_t fire;
};
struct draw_Screen *screen_open(int32_t width, int32_t height);
void screen_draw(struct draw_Screen *screen, const struct draw_Rect *rects, int64_t rects_len_);
void screen_text(struct draw_Screen *screen, const uint8_t *text, int64_t text_len_, int32_t x, int32_t y);
uint32_t screen_show(struct draw_Screen *screen);
int32_t screen_input(struct draw_Screen *screen, struct game_Input *input);
void screen_close(struct draw_Screen *screen);
#endif

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// Draws into memory. Every tenth picture goes to a file if CHIDOLI_FRAMES names a directory.
struct draw_Screen { int32_t width, height, frame, saved; uint32_t *pixels; };

struct draw_Screen *screen_open(int32_t width, int32_t height) {
    if (width <= 0 || height <= 0 || width > INT32_MAX / height) return NULL;
    struct draw_Screen *s = malloc(sizeof *s);
    if (!s) return NULL;
    s->width = width; s->height = height; s->frame = 0; s->saved = 0;
    s->pixels = calloc((size_t)width * (size_t)height, 4);
    if (!s->pixels) { free(s); return NULL; }
    return s;
}
static void put(struct draw_Screen *s, int64_t x, int64_t y, uint32_t c) {
    if (x >= 0 && y >= 0 && x < s->width && y < s->height) s->pixels[y * s->width + x] = c;
}
void screen_draw(struct draw_Screen *s, const struct draw_Rect *r, int64_t n) {
    for (int64_t i = 0; i < n; i++)
        for (int32_t y = 0; y < r[i].height; y++)
            for (int32_t x = 0; x < r[i].width; x++) put(s, (int64_t)r[i].x + x, (int64_t)r[i].y + y, r[i].color);
}
// 3 by 5 dots for each letter; a row is three bits.
static uint16_t glyph(uint8_t c) {
    static const uint16_t digits[10] = {075557, 026227, 071747, 071717, 055711, 074717, 074757, 071111, 075757, 075717};
    if (c >= '0' && c <= '9') return digits[c - '0'];
    switch (c) {
    case 'S': return 074717; case 'C': return 074447; case 'O': return 075557; case 'R': return 076565;
    case 'E': return 074747; case 'L': return 044447; case 'I': return 072227; case 'F': return 074744;
    default: return 0;
    }
}
void screen_text(struct draw_Screen *s, const uint8_t *t, int64_t n, int32_t x, int32_t y) {
    for (int64_t i = 0; i < n && x + i * 4 < s->width; i++)
        for (int b = 0; b < 15; b++)
            if (glyph(t[i]) >> (14 - b) & 1) put(s, x + i * 4 + b % 3, (int64_t)y + b / 3, 0xffffff);
}
uint32_t screen_show(struct draw_Screen *s) {
    uint32_t h = 2166136261u;
    for (int32_t i = 0; i < s->width * s->height; i++) h = (h ^ s->pixels[i]) * 16777619u;
    s->frame++;
    return h;
}
// Writes the last picture if it is a tenth one. A file takes memory, which the drawing functions promise not to do, so this waits for the next input.
static void save(struct draw_Screen *s) {
    const char *dir = getenv("CHIDOLI_FRAMES");
    if (!dir || !*dir || s->saved == s->frame || (s->frame - 1) % 10 != 0) return;
    s->saved = s->frame;
    char name[512];
    int n = snprintf(name, sizeof name, "%s/%04d.ppm", dir, (int)(s->frame - 1));
    if (n < 0 || (size_t)n >= sizeof name) return;
    FILE *f = fopen(name, "wb");
    if (!f) return;
    fprintf(f, "P6 %d %d 255\n", (int)s->width, (int)s->height);
    for (int32_t i = 0; i < s->width * s->height; i++) {
        uint32_t p = s->pixels[i];
        fputc(p >> 16 & 255, f); fputc(p >> 8 & 255, f); fputc(p & 255, f);
    }
    fclose(f);
}
// A script instead of a keyboard: 1200 frames.
int32_t screen_input(struct draw_Screen *s, struct game_Input *in) {
    static const int8_t d[8][2] = {{1, 0}, {0, 1}, {-1, 0}, {-1, 0}, {0, -1}, {1, -1}, {1, 0}, {0, 1}};
    save(s);
    if (s->frame >= 1200) return 0;
    in->dx = d[s->frame / 15 % 8][0]; in->dy = d[s->frame / 15 % 8][1]; in->fire = 1;
    return 1;
}
void screen_close(struct draw_Screen *s) { save(s); free(s->pixels); free(s); }
```
