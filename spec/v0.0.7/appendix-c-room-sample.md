# Appendix C. Room sample

The v0.0.3 sample. It must compile and run with a C file that defines `draw_tile`, and
`chidoli fmt --check` must accept it. It reads a room from a string, lets enemies walk and bullets fly, and
draws every frame. It prints `room read`, `8`, `200`, `room read`, `a door without a number`, `room read` and `120`.

```text
union Tile {
    Floor
    Wall
    Door(i64)
}

union GameError {
    UnknownByte(u8)
    MissingNumber
    TooLong
    ScoreTooLarge
}

type Pixels = distinct i32

struct Room {
    tiles: [room_size]Tile
    length: i64
}

struct Enemy {
    at: i64
    step: i64
    health: u8
}

struct Bullet {
    at: i64
    flying: bool
}

let room_size: i64 = 16
let enemy_count: i64 = 3
let bullet_count: i64 = 2
let tile_size: Pixels = 16

extern "draw_tile" fn draw_tile(x: i32, y: i32, color: i32)

fn digit(b: u8) -> Option[i64] {
    if b < 48 or b > 57 {
        return None
    }
    return Some(i64(b) - 48)
}

// Reads the tile at `at`. A door is `D` and the digit of its key.
fn read_tile(text: ref str, at: i64) -> Result[Tile, GameError] {
    let b = text[at]
    if b == 46 {
        return Ok(Tile.Floor)
    }
    if b == 35 {
        return Ok(Tile.Wall)
    }
    if b != 68 {
        return Err(GameError.UnknownByte(b))
    }
    if at + 1 == text.len {
        return Err(GameError.MissingNumber)
    }
    let key = ok_or(digit(text[at + 1]), GameError.MissingNumber)?
    return Ok(Tile.Door(key))
}

fn bytes_of(tile: Tile) -> i64 {
    match tile {
        Tile.Floor {
            return 1
        }
        Tile.Wall {
            return 1
        }
        Tile.Door(key) {
            return 2
        }
    }
}

fn read_room(text: ref str, room: mut Room) -> Result[i64, GameError] {
    defer print("room read")
    var at: i64 = 0
    var count: i64 = 0
    for at < text.len {
        let tile = read_tile(text, at)?
        if count == room.tiles.len {
            return Err(GameError.TooLong)
        }
        room.tiles[count] = tile
        at += bytes_of(tile)
        count += 1
    }
    room.length = count
    return Ok(count)
}

fn is_free(room: ref Room, at: i64) -> bool {
    if at < 0 or at >= room.length {
        return false
    }
    match room.tiles[at] {
        Tile.Floor {
            return true
        }
        Tile.Wall {
            return false
        }
        Tile.Door(key) {
            return key == 0
        }
    }
}

// An enemy turns around where it cannot go on.
fn walk(enemies: mut [enemy_count]Enemy, room: ref Room) {
    for e in 0..enemies.len {
        let next = enemies[e].at + enemies[e].step
        if is_free(room, next) {
            enemies[e].at = next
        } else {
            enemies[e].step = -enemies[e].step
        }
    }
}

fn find_enemy(enemies: ref [enemy_count]Enemy, at: i64) -> Option[i64] {
    for e in 0..enemies.len {
        if enemies[e].health > 0 and enemies[e].at == at {
            return Some(e)
        }
    }
    return None
}

// Moves the bullets and returns how many hit an enemy.
fn fly(bullets: mut [bullet_count]Bullet, enemies: mut [enemy_count]Enemy) -> u32 {
    var hits: u32 = 0
    for b in 0..bullets.len {
        if not bullets[b].flying {
            continue
        }
        bullets[b].at += 1
        match find_enemy(enemies, bullets[b].at) {
            Some(e) {
                enemies[e].health = saturating_sub(enemies[e].health, 30)
                bullets[b].flying = false
                hits += 1
            }
            None {}
        }
    }
    return hits
}

fn left_of(at: i64) -> i32 {
    return i32(Pixels(i32(at)) * tile_size)
}

fn draw(room: ref Room, enemies: ref [enemy_count]Enemy) {
    for i in 0..room.length {
        match room.tiles[i] {
            Tile.Floor {}
            Tile.Wall {
                draw_tile(left_of(i), 0, 1)
            }
            Tile.Door(key) {
                draw_tile(left_of(i), 0, 2 + i32(key))
            }
        }
    }
    for e in 0..enemies.len {
        if enemies[e].health > 0 {
            draw_tile(left_of(enemies[e].at), 0, 20)
        }
    }
}

fn play(text: ref str, frames: i64) -> Result[u32, GameError] {
    var room: Room = zeroed()
    let length = read_room(text, mut room)?
    print(length)
    var enemies: [enemy_count]Enemy = zeroed()
    for e in 0..enemies.len {
        enemies[e] = Enemy{at: e + 2, step: 1, health: 50}
    }
    var bullets: [bullet_count]Bullet = filled(Bullet{at: 0, flying: true})
    var score: u32 = 0
    for frame in 0..frames {
        walk(mut enemies, room)
        let hits = fly(mut bullets, mut enemies)
        score = ok_or(checked_add(score, hits * 100), GameError.ScoreTooLarge)?
        draw(room, enemies)
    }
    return Ok(score)
}

fn report(result: Result[u32, GameError]) {
    match result {
        Ok(score) {
            print(score)
        }
        Err(error) {
            match error {
                GameError.UnknownByte(b) {
                    print(b)
                }
                GameError.MissingNumber {
                    print("a door without a number")
                }
                GameError.TooLong {
                    print("the room is too long")
                }
                GameError.ScoreTooLarge {
                    print("the score is too large")
                }
            }
        }
    }
}

fn main() {
    report(play("#....D3.#", 10))
    report(play("#..D", 10))
    report(play("#.x", 10))
}
```

A C file for it:

```c
#include <stdint.h>

void draw_tile(int32_t x, int32_t y, int32_t color) {
    (void)x;
    (void)y;
    (void)color;
}
```
