// Package gen generates deterministic Chidoli programs for benchmarks.
package gen

import (
	"bytes"
	"fmt"
	"strings"
)

// Stats describes the size of a generated Chidoli program.
// Lines counts lines that are neither blank nor comments.
// Tokens is an approximate count of non-newline tokens per section 12.6.
type Stats struct {
	Lines  int
	Bytes  int
	Tokens int
}

// File is one source file of a multi-file Chidoli program.
type File struct {
	Name string
	Src  []byte
}

type rng struct{ state uint64 }

func newRNG(seed uint64) *rng {
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	return &rng{state: seed}
}

func (r *rng) intn(n int) int {
	x := r.state
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	r.state = x
	return int(x % uint64(n))
}

const preamble = `struct Spot {
    x: f32
    y: f32
}

struct Cell {
    pos: Spot
    mass: i64
    tag: i32
}

struct Acc {
    sum: i64
    energy: f32
}

let stride: i64 = 4
let scale_f: f32 = 0.25
`

const preambleLines = 15

const appendixASource = `struct Particle {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

let count: i64 = 1000

fn main() {
    var particles: [count]Particle = zeroed()
    for i in 0..particles.len {
        particles[i].vx = f32(i) * 0.5
        particles[i].vy = 1.0
    }

    let dt: f32 = 0.016
    let start = clock_ns()
    for step in 0..100 {
        for i in 0..particles.len {
            particles[i].x += particles[i].vx * dt
            particles[i].y += particles[i].vy * dt
        }
    }
    let elapsed = clock_ns() - start

    print(particles[999].x)
    assert(elapsed >= 0)
}
`

// AppendixA returns the Appendix A particle sample kept from v0.0.1 in
// canonical layout (stack arrays only; no slices, lists, arenas, or strings).
func AppendixA() []byte { return []byte(appendixASource) }

const appendixBSource = `struct Boid {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

let boid_count: i64 = 200
let world_size: f32 = 100.0
let max_speed: f32 = 8.0

fn clamp(v: f32) -> f32 {
    if v > max_speed {
        return max_speed
    } else if v < -max_speed {
        return -max_speed
    }
    return v
}

// The world has no edges: what leaves on one side comes back on the other.
fn wrap(v: f32) -> f32 {
    if v < 0.0 {
        return v + world_size
    } else if v >= world_size {
        return v - world_size
    }
    return v
}

fn scatter(boids: mut []Boid) {
    for i in 0..boids.len {
        boids[i] = Boid{
            x: f32(i % 20) * 5.0,
            y: f32(i / 20) * 10.0,
            vx: f32(i % 7) - 3.0,
            vy: f32(i % 5) - 2.0,
        }
    }
}

// Fills ` + "`near`" + ` with the indices of the boids close to the boid ` + "`me`" + `. Boids do
// not see each other across the edges.
fn find_near(boids: ref []Boid, me: i64, near: mut List[i64]) {
    clear(mut near)
    for i in 0..boids.len {
        let dx = boids[i].x - boids[me].x
        let dy = boids[i].y - boids[me].y
        if i != me and dx * dx + dy * dy < 100.0 {
            append(mut near, i)
        }
    }
}

// Cohesion, alignment and separation.
fn steer(b: mut Boid, boids: ref []Boid, near: ref List[i64], dt: f32) {
    if near.len == 0 {
        return
    }
    var sum: Boid = zeroed()
    var push_x: f32 = 0.0
    var push_y: f32 = 0.0
    for k in 0..near.len {
        let other = boids[near[k]]
        sum.x += other.x
        sum.y += other.y
        sum.vx += other.vx
        sum.vy += other.vy
        push_x += b.x - other.x
        push_y += b.y - other.y
    }
    let n = f32(near.len)
    let ax = (sum.x / n - b.x) * 0.5 + (sum.vx / n - b.vx) + push_x * 0.1
    let ay = (sum.y / n - b.y) * 0.5 + (sum.vy / n - b.vy) + push_y * 0.1
    b.vx = clamp(b.vx + ax * dt)
    b.vy = clamp(b.vy + ay * dt)
}

// Reads the flock in ` + "`now`" + ` and writes the next one to ` + "`next`" + `.
fn step(now: ref []Boid, next: mut []Boid, near: mut List[i64], dt: f32) {
    for i in 0..now.len {
        find_near(now, i, mut near)
        next[i] = now[i]
        steer(mut next[i], now, near, dt)
        next[i].x = wrap(next[i].x + next[i].vx * dt)
        next[i].y = wrap(next[i].y + next[i].vy * dt)
    }
}

fn report(title: ref str, boids: ref []Boid) {
    var vx: f32 = 0.0
    var vy: f32 = 0.0
    for i in 0..boids.len {
        vx += boids[i].vx
        vy += boids[i].vy
    }
    print(title)
    print(vx / f32(boids.len))
    print(vy / f32(boids.len))
}

fn main() {
    // Two flocks of 16 bytes and one index of 8 bytes for each boid.
    arena world(boid_count * 40) {
        var now: []Boid = alloc_zeroed(mut world, boid_count)
        var next: []Boid = alloc_zeroed(mut world, boid_count)
        var near: List[i64] = alloc_list(mut world, boid_count)
        scatter(mut now)
        report("mean velocity at the start", now)

        let start = clock_ns()
        for pair in 0..50 {
            step(now, mut next, mut near, 0.016)
            step(next, mut now, mut near, 0.016)
        }
        let elapsed = clock_ns() - start

        report("mean velocity after 100 steps", now)
        assert(elapsed >= 0)
    }
}
`

// AppendixB returns the Appendix B flocking sample of v0.0.2 in canonical
// layout.
func AppendixB() []byte { return []byte(appendixBSource) }

const appendixCSource = `union Tile {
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

// Reads the tile at ` + "`" + `at` + "`" + `. A door is ` + "`" + `D` + "`" + ` and the digit of its key.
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
`

// AppendixC returns the Appendix C room sample of v0.0.3 in canonical layout.
// It needs AppendixCLink, given with --link, to build.
func AppendixC() []byte { return []byte(appendixCSource) }

const appendixCLinkSource = `#include <stdint.h>

void draw_tile(int32_t x, int32_t y, int32_t color) {
    (void)x;
    (void)y;
    (void)color;
}
`

// AppendixCLink returns the C file of Appendix C that defines draw_tile.
func AppendixCLink() []byte { return []byte(appendixCLinkSource) }

const appendixDSource = `struct Body {
    x: i64
    life: i64
    parent: Option[Handle[Body]]
}

union Command {
    Spawn(Body)
    Remove(Handle[Body])
}

let capacity: i64 = 64

fn age_all(rows: mut []Body) {
    for i in 0..rows.len {
        rows[i].life -= 1
    }
}

fn is_root(body: Body) -> bool {
    match body.parent {
        Some(p) {
            return false
        }
        None {
            return true
        }
    }
}

fn parent_gone(bodies: ref Pool[Body], body: Body) -> bool {
    match body.parent {
        Some(p) {
            match get(bodies, p) {
                Some(parent) {
                    return false
                }
                None {
                    return true
                }
            }
        }
        None {
            return false
        }
    }
}

// Queues the removal of each body whose life ran out or whose parent is
// gone. A root body sheds a piece when its life reaches 4.
fn plan(bodies: ref Pool[Body], commands: mut List[Command]) {
    for i in 0..bodies.rows.len {
        let body = bodies.rows[i]
        if body.life <= 0 or parent_gone(bodies, body) {
            append(mut commands, Command.Remove(handle_at(bodies, i)))
        } else if body.life == 4 and is_root(body) {
            append(mut commands, Command.Spawn(Body{x: body.x, life: 2, parent: None}))
        }
    }
}

// Applies the commands at the end of a frame; returns how many bodies went.
fn apply(bodies: mut Pool[Body], commands: ref List[Command]) -> i64 {
    var removed: i64 = 0
    for i in 0..commands.len {
        match commands[i] {
            Command.Spawn(body) {
                let piece = insert(mut bodies, body)
            }
            Command.Remove(h) {
                match remove(mut bodies, h) {
                    Some(body) {
                        removed += 1
                    }
                    None {}
                }
            }
        }
    }
    return removed
}

fn main() {
    arena world(65536) {
        var bodies: Pool[Body] = alloc_pool(mut world, capacity)
        let ship = insert(mut bodies, Body{x: 0, life: 3, parent: None})
        let gun = insert(mut bodies, Body{x: 1, life: 9, parent: Some(ship)})
        let sight = insert(mut bodies, Body{x: 2, life: 9, parent: Some(gun)})
        let rock = insert(mut bodies, Body{x: 5, life: 9, parent: None})
        for frame in 0..6 {
            arena memory(8192) {
                var commands: List[Command] = alloc_list(mut memory, capacity)
                age_all(mut bodies.rows)
                plan(bodies, mut commands)
                print(apply(mut bodies, commands))
            }
        }
        print(bodies.rows.len)
        match get(bodies, ship) {
            Some(body) {
                print(body.life)
            }
            None {
                print("the ship is gone")
            }
        }
    }
}
`

// AppendixD returns the Appendix D bodies sample of v0.0.4 in canonical layout.
func AppendixD() []byte { return []byte(appendixDSource) }

const appendixESource = `struct Particle {
    pos: Vec2
    vel: Vec2
    alive: bool
}

fn step_rows(ps: mut []Particle, dt: f32) {
    for i in 0..ps.len {
        if ps[i].alive {
            ps[i].pos += ps[i].vel * dt
        }
    }
}

fn step_columns(ps: mut soa []Particle, dt: f32) {
    for i in 0..ps.len {
        if ps[i].alive {
            ps[i].pos += ps[i].vel * dt
        }
    }
}

fn energy_rows(ps: ref []Particle) -> f32 {
    var sum: f32 = 0.0
    for i in 0..ps.len {
        sum += dot(ps[i].vel, ps[i].vel)
    }
    return sum
}

fn energy_columns(ps: ref soa []Particle) -> f32 {
    var sum: f32 = 0.0
    for i in 0..ps.len {
        sum += dot(ps[i].vel, ps[i].vel)
    }
    return sum
}

fn make(i: i64) -> Particle {
    let f = f32(i)
    return Particle{pos: Vec2{x: f, y: 0.0}, vel: Vec2{x: 0.5, y: f * 0.25}, alive: i != 2}
}

fn main() {
    var rows: [4]Particle = zeroed()
    var columns: soa [4]Particle = zeroed()
    for i in 0..rows.len {
        rows[i] = make(i)
        columns[i] = make(i)
    }
    for step in 0..3 {
        step_rows(mut rows, 0.5)
        step_columns(mut columns, 0.5)
    }
    print(rows[3].pos.x == columns[3].pos.x)
    print(columns[3].pos.y)
    print(energy_rows(rows) == energy_columns(columns))
    print(energy_columns(columns))
    let far = columns[1].pos.yx
    print(far.x)
    print(columns[2].pos.x)
}
`

// AppendixE returns the Appendix E columns sample of v0.0.5 in canonical layout.
func AppendixE() []byte { return []byte(appendixESource) }

const appendixFLevelSource = `pub union LoadError {
    NotFound
    TooLong
}

resource File

extern "level_open" fn open_file(path: ref str) -> Option[File]

extern "level_read" fn read_file(file: mut File, out: mut []u8) -> i64

extern "level_close" fn close_file(file: move File)

// Reads the file into ` + "`" + `out` + "`" + ` and returns how many bytes it has.
pub fn load(path: ref str, out: mut []u8) -> Result[i64, LoadError] {
    var file = ok_or(open_file(path), LoadError.NotFound)?
    defer close_file(move file)
    let count = read_file(mut file, mut out)
    if count >= out.len {
        return Err(LoadError.TooLong)
    }
    return Ok(count)
}
`

const appendixFPoolsSource = `// Removes each row whose mark in ` + "`" + `keep` + "`" + ` is false, from the last to the first.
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
`

const appendixFMainSource = `import level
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
`

const appendixFLinkSource = `#ifndef CHIDOLI_HEADER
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
`

// AppendixF returns the Appendix F level sample of v0.0.6 in canonical layout.
// The first file is the entry module (main.chi), followed by its sibling
// modules. It needs AppendixFLink, given with --link, to build.
func AppendixF() []File {
	return []File{
		{Name: "main.chi", Src: []byte(appendixFMainSource)},
		{Name: "level.chi", Src: []byte(appendixFLevelSource)},
		{Name: "pools.chi", Src: []byte(appendixFPoolsSource)},
	}
}

// AppendixFLink returns the C file of Appendix F (level.c).
func AppendixFLink() []byte { return []byte(appendixFLinkSource) }

const appendixGSource = `struct Dot {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

struct Post {
    x: f32
    y: f32
    r: f32
}

// Whether a dot at (x, y) is inside the post.
@noalloc
fn inside(p: ref Post, x: f32, y: f32) -> bool {
    let dx = x - p.x
    let dy = y - p.y
    return dx * dx + dy * dy < p.r * p.r
}

// The same for eight dots at once.
@noalloc
fn inside8(p: ref Post, x: f32x8, y: f32x8) -> boolx8 {
    let px: f32x8 = filled(p.x)
    let py: f32x8 = filled(p.y)
    let rr: f32x8 = filled(p.r * p.r)
    let dx = x - px
    let dy = y - py
    return dx * dx + dy * dy < rr
}

// Moves every dot and turns those around that are inside a post then.
@noalloc
fn update(ps: mut soa []Dot, posts: ref []Post, dt: f32) {
    for i in 0..ps.len {
        ps[i].x += ps[i].vx * dt
        ps[i].y += ps[i].vy * dt
        var hit = false
        for k in 0..posts.len {
            hit = hit or inside(posts[k], ps[i].x, ps[i].y)
        }
        if hit {
            ps[i].vx = -ps[i].vx
            ps[i].vy = -ps[i].vy
        }
    }
}

// The same, eight dots at a time. The caller gives a number of dots that is a
// multiple of 8, or the last ones do not move.
@noalloc
fn update8(ps: mut soa []Dot, posts: ref []Post, dt: f32) {
    let step: f32x8 = filled(dt)
    var i: i64 = 0
    for i <= ps.len - 8 {
        let vx = load8(ps.vx, i)
        let vy = load8(ps.vy, i)
        let x = load8(ps.x, i) + vx * step
        let y = load8(ps.y, i) + vy * step
        var hit: boolx8 = zeroed()
        for k in 0..posts.len {
            hit |= inside8(posts[k], x, y)
        }
        store8(mut ps.x, i, x)
        store8(mut ps.y, i, y)
        store8(mut ps.vx, i, select(hit, -vx, vx))
        store8(mut ps.vy, i, select(hit, -vy, vy))
        i += 8
    }
}

// The number of the first dot inside the post.
@noalloc
fn first_inside(ps: ref soa []Dot, post: ref Post) -> Option[i64] {
    for i in 0..ps.len {
        if inside(post, ps[i].x, ps[i].y) {
            return Some(i)
        }
    }
    return None
}

@noalloc
fn first_inside8(xs: ref []f32, ys: ref []f32, post: ref Post) -> Option[i64] {
    var i: i64 = 0
    for i <= xs.len - 8 {
        let hit = inside8(post, load8(xs, i), load8(ys, i))
        if any_of(hit) {
            for k in 0..8 {
                if hit[k] {
                    return Some(i + k)
                }
            }
        }
        i += 8
    }
    for i < xs.len {
        if inside(post, xs[i], ys[i]) {
            return Some(i)
        }
        i += 1
    }
    return None
}

// How many dots are to the right of the line.
@noalloc
fn count_right(xs: ref []f32, line: f32) -> i64 {
    var n: i64 = 0
    for i in 0..xs.len {
        if xs[i] > line {
            n += 1
        }
    }
    return n
}

@noalloc
fn count_right8(xs: ref []f32, line: f32) -> i64 {
    let lines: f32x8 = filled(line)
    var n: i64 = 0
    var i: i64 = 0
    for i <= xs.len - 8 {
        n += count_of(load8(xs, i) > lines)
        i += 8
    }
    for i < xs.len {
        if xs[i] > line {
            n += 1
        }
        i += 1
    }
    return n
}

@noalloc
fn total(xs: ref []f32) -> f32 {
    var sum: f32 = 0.0
    for i in 0..xs.len {
        sum += xs[i]
    }
    return sum
}

// Adds in another order than ` + "`" + `total` + "`" + `, so in general it rounds differently.
@noalloc
fn total8(xs: ref []f32) -> f32 {
    var sums: f32x8 = zeroed()
    var i: i64 = 0
    for i <= xs.len - 8 {
        sums += load8(xs, i)
        i += 8
    }
    var sum: f32 = 0.0
    for k in 0..8 {
        sum += sums[k]
    }
    for i < xs.len {
        sum += xs[i]
        i += 1
    }
    return sum
}

fn show(found: Option[i64]) {
    match found {
        Some(i) {
            print(i)
        }
        None {
            print("none")
        }
    }
}

fn main() {
    let posts: [2]Post = [
        Post{x: 4.0, y: 0.0, r: 1.0},
        Post{x: 12.0, y: 1.0, r: 2.0},
    ]
    arena storage(4096) {
        var a: soa []Dot = alloc_zeroed(mut storage, 16)
        var b: soa []Dot = alloc_zeroed(mut storage, 16)
        for i in 0..a.len {
            a[i] = Dot{x: f32(i), y: 0.0, vx: 1.0, vy: 0.5}
            b[i] = a[i]
        }
        for frame in 0..4 {
            update(mut a, posts, 0.25)
            update8(mut b, posts, 0.25)
        }
        print(total(a.x))
        print(total8(b.x))
        print(count_right(a.x, 8.0))
        print(count_right8(b.x, 8.0))
        show(first_inside(a, posts[1]))
        show(first_inside8(b.x, b.y, posts[1]))
        var same = true
        for i in 0..a.len {
            same = same and a[i].x == b[i].x and a[i].y == b[i].y
            same = same and a[i].vx == b[i].vx and a[i].vy == b[i].vy
        }
        print(same)
    }
}
`

// AppendixG returns the Appendix G lanes sample of v0.0.7 in canonical layout.
func AppendixG() []byte { return []byte(appendixGSource) }

const appendixHLevelSource = `// The room: walls, floor and the places where enemies appear.
pub union Tile {
    Floor
    Wall
    Nest
}

pub union LevelError {
    UnknownByte(u8)
    WrongSize(i64)
}

pub struct Room {
    tiles: [room_width * room_height]Tile
}

pub let room_width: i64 = 20

pub let room_height: i64 = 12

pub let tile_size: f32 = 8.0

fn tile_of(b: u8) -> Result[Tile, LevelError] {
    if b == '.' {
        return Ok(Tile.Floor)
    }
    if b == '#' {
        return Ok(Tile.Wall)
    }
    if b == 'N' {
        return Ok(Tile.Nest)
    }
    return Err(LevelError.UnknownByte(b))
}

pub fn read(text: ref str, room: mut Room) -> Result[i64, LevelError] {
    if text.len != room.tiles.len {
        return Err(LevelError.WrongSize(text.len))
    }
    var nests: i64 = 0
    for i in 0..text.len {
        let tile = tile_of(text[i])?
        room.tiles[i] = tile
        match tile {
            Tile.Floor {}
            Tile.Wall {}
            Tile.Nest {
                nests += 1
            }
        }
    }
    return Ok(nests)
}

pub fn is_wall(room: ref Room, at: Vec2) -> bool {
    if at.x < 0.0 or at.y < 0.0 {
        return true
    }
    let column = i64(at.x / tile_size)
    let row = i64(at.y / tile_size)
    if column >= room_width or row >= room_height {
        return true
    }
    match room.tiles[row * room_width + column] {
        Tile.Floor {
            return false
        }
        Tile.Wall {
            return true
        }
        Tile.Nest {
            return false
        }
    }
}

// Whether a square around ` + "`" + `at` + "`" + ` touches a wall.
pub fn is_blocked(room: ref Room, at: Vec2, half: f32) -> bool {
    return is_wall(room, Vec2{x: at.x - half, y: at.y - half}) or
        is_wall(room, Vec2{x: at.x + half, y: at.y - half}) or
        is_wall(room, Vec2{x: at.x - half, y: at.y + half}) or
        is_wall(room, Vec2{x: at.x + half, y: at.y + half})
}
`

const appendixHGameSource = `import level

pub union Mood {
    Wander(Vec2)
    Hunt
    Stunned(i64)
}

pub struct Player {
    at: Vec2
    facing: Vec2
    health: i64
    cooldown: i64
}

pub struct Enemy {
    at: Vec2
    mood: Mood
    health: i64
}

pub struct Shot {
    at: Vec2
    speed: Vec2
    life: i64
    target: Option[Handle[Enemy]]
}

pub struct World {
    player: Player
    enemies: Pool[Enemy]
    shots: Pool[Shot]
    random: u32
    score: i64
    frame: i64
}

pub struct Input {
    dx: i32
    dy: i32
    fire: i32
}

pub union Command {
    SpawnEnemy(Enemy)
    SpawnShot(Shot)
    RemoveEnemy(Handle[Enemy])
    RemoveShot(Handle[Shot])
    Hit(Handle[Enemy])
}

pub let max_enemies: i64 = 64

pub let max_shots: i64 = 128

pub let max_commands: i64 = 512

let half: f32 = 3.0

// The next random number (xorshift).
fn next_random(state: mut u32) -> u32 {
    state = state ^ wrapping_shl(state, 13)
    state = state ^ (state >> 17)
    state = state ^ wrapping_shl(state, 5)
    return state
}

fn unit(v: Vec2) -> Vec2 {
    let length = sqrt(dot(v, v))
    if length == 0.0 {
        return v
    }
    return v / length
}

fn near(a: Vec2, b: Vec2, r: f32) -> bool {
    let d = a - b
    return dot(d, d) < r * r
}

// Moves along each axis on its own, so that one slides along walls.
fn slide(room: ref level.Room, at: mut Vec2, step: Vec2) {
    let across = Vec2{x: at.x + step.x, y: at.y}
    if not level.is_blocked(room, across, half) {
        at = across
    }
    let along = Vec2{x: at.x, y: at.y + step.y}
    if not level.is_blocked(room, along, half) {
        at = along
    }
}

fn move_player(player: mut Player, room: ref level.Room, input: Input, commands: mut List[Command]) {
    let wish = Vec2{x: f32(input.dx), y: f32(input.dy)}
    if input.dx != 0 or input.dy != 0 {
        player.facing = unit(wish)
        slide(room, mut player.at, player.facing * 1.5)
    }
    if player.cooldown > 0 {
        player.cooldown -= 1
    } else if input.fire != 0 {
        player.cooldown = 6
        append(mut commands, Command.SpawnShot(Shot{at: player.at, speed: player.facing * 3.0, life: 40, target: None}))
    }
}

fn think(enemy: mut Enemy, room: ref level.Room, player: Player, random: mut u32) {
    match enemy.mood {
        Mood.Wander(step) {
            slide(room, mut enemy.at, step)
            if near(enemy.at, player.at, 48.0) {
                enemy.mood = Mood.Hunt
            } else if next_random(mut random) % 32 == 0 {
                enemy.mood = Mood.Wander(Vec2{x: step.y, y: -step.x})
            }
        }
        Mood.Hunt {
            let step = unit(player.at - enemy.at) * 0.7
            slide(room, mut enemy.at, step)
        }
        Mood.Stunned(left) {
            if left == 0 {
                enemy.mood = Mood.Hunt
            } else {
                enemy.mood = Mood.Stunned(left - 1)
            }
        }
    }
}

fn move_enemies(world: mut World, room: ref level.Room) {
    let player = world.player
    for i in 0..world.enemies.rows.len {
        think(mut world.enemies.rows[i], room, player, mut world.random)
        if near(world.enemies.rows[i].at, player.at, 5.0) and world.frame % 10 == 0 and world.player.health > 0 {
            world.player.health -= 1
        }
    }
}

fn move_shots(world: mut World, room: ref level.Room, commands: mut List[Command]) {
    for i in 0..world.shots.rows.len {
        world.shots.rows[i].at += world.shots.rows[i].speed
        world.shots.rows[i].life -= 1
        let shot = world.shots.rows[i]
        var done = shot.life <= 0 or level.is_wall(room, shot.at)
        for e in 0..world.enemies.rows.len {
            if not done and near(world.enemies.rows[e].at, shot.at, 5.0) {
                append(mut commands, Command.Hit(handle_at(world.enemies, e)))
                done = true
            }
        }
        if done {
            append(mut commands, Command.RemoveShot(handle_at(world.shots, i)))
        }
    }
}

fn spawn(world: mut World, room: ref level.Room, commands: mut List[Command]) {
    if world.frame % 20 != 0 or world.enemies.rows.len >= 24 {
        return
    }
    for i in 0..room.tiles.len {
        match room.tiles[i] {
            level.Tile.Floor {}
            level.Tile.Wall {}
            level.Tile.Nest {
                let x = (f32(i % level.room_width) + 0.5) * level.tile_size
                let y = (f32(i / level.room_width) + 0.5) * level.tile_size
                let step: f32 = select(next_random(mut world.random) % 2 == 0, 0.5, -0.5)
                append(mut commands, Command.SpawnEnemy(Enemy{at: Vec2{x: x, y: y}, mood: Mood.Wander(Vec2{x: step, y: 0.0}), health: 2}))
            }
        }
    }
}

fn hit(world: mut World, h: Handle[Enemy]) {
    match get(world.enemies, h) {
        Some(found) {
            var enemy = found
            enemy.health -= 1
            enemy.mood = Mood.Stunned(8)
            if enemy.health <= 0 {
                let gone = remove(mut world.enemies, h)
                world.score += 10
            } else {
                let old = set(mut world.enemies, h, enemy)
            }
        }
        None {}
    }
}

fn apply(world: mut World, commands: ref List[Command]) {
    for i in 0..commands.len {
        match commands[i] {
            Command.SpawnEnemy(enemy) {
                let h = insert(mut world.enemies, enemy)
            }
            Command.SpawnShot(shot) {
                let h = insert(mut world.shots, shot)
            }
            Command.RemoveEnemy(h) {
                let gone = remove(mut world.enemies, h)
            }
            Command.RemoveShot(h) {
                let gone = remove(mut world.shots, h)
            }
            Command.Hit(h) {
                hit(mut world, h)
            }
        }
    }
}

@noalloc
pub fn update(world: mut World, room: ref level.Room, input: Input, commands: mut List[Command]) {
    clear(mut commands)
    move_player(mut world.player, room, input, mut commands)
    move_enemies(mut world, room)
    move_shots(mut world, room, mut commands)
    spawn(mut world, room, mut commands)
    apply(mut world, commands)
    world.frame += 1
}
`

const appendixHDrawSource = `import game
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

// ` + "`" + `rest` + "`" + ` is never positive, because the smallest ` + "`" + `i64` + "`" + ` has no positive counterpart.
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
`

const appendixHMainSource = `import draw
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
`

const appendixHLinkSource = `#ifndef CHIDOLI_HEADER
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
`

// AppendixH returns the Appendices H and I game sample of v0.1.0 in canonical
// layout. The first file is the entry module (main.chi), followed by its
// sibling modules. It needs AppendixHLink, given with --link, to build.
func AppendixH() []File {
	return []File{
		{Name: "main.chi", Src: []byte(appendixHMainSource)},
		{Name: "level.chi", Src: []byte(appendixHLevelSource)},
		{Name: "game.chi", Src: []byte(appendixHGameSource)},
		{Name: "draw.chi", Src: []byte(appendixHDrawSource)},
	}
}

// AppendixHLink returns the C file of Appendix I (screen.c).
func AppendixHLink() []byte { return []byte(appendixHLinkSource) }

// Program returns a valid Chidoli program in canonical layout with exactly
// lines non-blank, non-comment lines.
func Program(lines int) []byte {
	if lines < 4 {
		lines = 4
	}
	r := newRNG(uint64(lines)*0x517cc1b727220a95 ^ 0x243f6a8885a308d3)
	var b bytes.Buffer
	if lines < preambleLines+20 {
		emitMain(&b, nil, lines)
		return b.Bytes()
	}

	b.WriteString(preamble)
	rem := lines - preambleLines
	if rem < 44 {
		b.WriteByte('\n')
		emitMain(&b, nil, rem)
		return b.Bytes()
	}

	var roots, leafPool []string
	fnIdx := 0
	for rem > 50 {
		if len(roots) >= 16 && rem-24 >= 20 {
			take := min(len(roots), 20)
			cLines := max(take+6, 20)
			if rem-cLines >= 20 {
				name := fmt.Sprintf("combine_%d", fnIdx)
				fnIdx++
				b.WriteByte('\n')
				emitCombiner(&b, "", name, roots[:take], cLines, r)
				roots = append(roots[take:], name)
				rem -= cLines
				continue
			}
		}
		avail := rem - 24
		if avail < 20 {
			break
		}
		target := 22 + r.intn(25)
		if avail <= 50 {
			target = avail
		} else if avail < 70 {
			target = avail / 2
		} else if avail-target < 20 {
			target = avail - 20
		}
		name := fmt.Sprintf("work_%d", fnIdx)
		fnIdx++
		b.WriteByte('\n')
		emitWorker(&b, name, target, leafPool, r)
		roots = append(roots, name)
		if len(leafPool) < 12 {
			leafPool = append(leafPool, name)
		}
		rem -= target
	}

	b.WriteByte('\n')
	emitMain(&b, roots, rem)
	return b.Bytes()
}

// LongFunction returns a valid Chidoli program in canonical layout whose
// largest function has exactly lines non-blank, non-comment lines.
func LongFunction(lines int) []byte {
	if lines < 8 {
		lines = 8
	}
	r := newRNG(uint64(lines)*0x9e3779b97f4a7c15 ^ 0x13198a2e03707344)
	var b bytes.Buffer
	b.WriteString(preamble)
	b.WriteByte('\n')
	emitWorker(&b, "long_work", lines, nil, r)
	b.WriteString("\nfn main() {\n    let res = long_work(17)\n    print(res)\n}\n")
	return b.Bytes()
}

// LateError returns Program(lines) with a single type error in its last
// function (main), preserving the exact non-blank line count.
func LateError(lines int) []byte {
	s := string(Program(lines))
	idx := strings.LastIndex(s, "    print(")
	if idx < 1 || s[idx-1] != '\n' {
		return []byte(s)
	}
	prevStart := strings.LastIndexByte(s[:idx-1], '\n') + 1
	replacement := "    let bad_val: i32 = true"
	if s[prevStart:idx-1] == "    var total: i64 = 1" {
		replacement = "    var total: i64 = true"
	}
	return []byte(s[:prevStart] + replacement + s[idx-1:])
}

// LateErrorLine returns the 1-based line number of the type error injected by
// LateError, or 0 if src does not contain it.
func LateErrorLine(src []byte) int {
	for i, line := range strings.Split(string(src), "\n") {
		if line == "    let bad_val: i32 = true" || line == "    var total: i64 = true" {
			return i + 1
		}
	}
	return 0
}

func emitMain(b *bytes.Buffer, roots []string, target int) {
	b.WriteString("fn main() {\n    var total: i64 = 1\n")
	rem := target - 4
	maxCalls := max(min(len(roots), rem-1), 0)
	for i := 0; i < maxCalls; i++ {
		fmt.Fprintf(b, "    total = wrapping_add(total, %s(%d))\n", roots[i], i+3)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "    total = wrapping_add(total, %d)\n", (i%17)+1)
	}
	b.WriteString("    print(total)\n}\n")
}

func emitCombiner(b *bytes.Buffer, vis, name string, callees []string, target int, r *rng) {
	fmt.Fprintf(b, "%sfn %s(seed: i64) -> i64 {\n    var acc: i64 = seed & 1023\n", vis, name)
	rem := target - 4
	for i, fn := range callees {
		if rem <= 0 {
			break
		}
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %s(((seed & 511) + %d) & 255))\n", fn, 1+r.intn(31)+i)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %d)\n", 1+r.intn(19))
	}
	b.WriteString("    return acc\n}\n")
}

func emitWorker(b *bytes.Buffer, name string, target int, leafPool []string, r *rng) {
	fmt.Fprintf(b, "fn %s(seed: i64) -> i64 {\n", name)
	b.WriteString("    var acc: i64 = seed & 511\n")
	b.WriteString("    var fsum: f32 = f32(acc) * scale_f\n")
	b.WriteString("    var arr: [stride]i64 = zeroed()\n")
	b.WriteString("    var cell = Cell{pos: Spot{x: fsum, y: 1.0}, mass: acc + 1, tag: 1}\n")
	rem := target - 8
	for id := 1; rem > 0; id++ {
		rem -= emitChunk(b, rem, id, leafPool, r)
	}
	b.WriteString("    let out = Acc{sum: wrapping_add(acc, cell.mass), energy: fsum}\n")
	b.WriteString("    return wrapping_add(out.sum, i64(cell.tag))\n}\n")
}

func emitChunk(b *bytes.Buffer, rem, id int, leafPool []string, r *rng) int {
	k := 1 + r.intn(29)
	switch r.intn(8) {
	case 0:
		if rem >= 5 {
			fmt.Fprintf(b, "    for idx%d in 0..arr.len {\n", id)
			fmt.Fprintf(b, "        arr[idx%d] = wrapping_add(acc, idx%d * %d + %d)\n", id, id, 1+r.intn(7), k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, arr[idx%d] & 255)\n", id)
			fmt.Fprintf(b, "        fsum += f32(idx%d) * 0.125\n    }\n", id)
			return 5
		}
	case 1:
		if rem >= 7 {
			fmt.Fprintf(b, "    if (acc & %d) == 0 {\n", (1<<uint(1+r.intn(3)))-1)
			fmt.Fprintf(b, "        cell.pos.x += fsum * 0.0625\n")
			fmt.Fprintf(b, "        cell.mass = wrapping_add(cell.mass, %d)\n    } else {\n", k)
			fmt.Fprintf(b, "        cell.pos.y += 0.5\n")
			fmt.Fprintf(b, "        acc = wrapping_sub(acc, %d)\n    }\n", k)
			return 7
		}
	case 2:
		if rem >= 5 {
			fmt.Fprintf(b, "    var k%d: i64 = 0\n    for k%d < 3 {\n", id, id)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, k%d + %d)\n", id, k)
			fmt.Fprintf(b, "        k%d += 1\n    }\n", id)
			return 5
		}
	case 3:
		if rem >= 3 {
			fmt.Fprintf(b, "    let tmp%d: i64 = select((acc & 1) == 0, acc & 127, %d)\n", id, k)
			fmt.Fprintf(b, "    arr[%d] = wrapping_mul(tmp%d, %d)\n", r.intn(4), id, 1+r.intn(5))
			fmt.Fprintf(b, "    acc = wrapping_add(acc, arr[%d] & 511)\n", r.intn(4))
			return 3
		}
	case 4:
		if rem >= 2 && len(leafPool) > 0 {
			callee := leafPool[r.intn(len(leafPool))]
			fmt.Fprintf(b, "    let c%d = %s(((acc & 511) + %d) & 63)\n", id, callee, k)
			fmt.Fprintf(b, "    acc = wrapping_add(acc, c%d & 255)\n", id)
			return 2
		}
	case 5:
		if rem >= 2 {
			b.WriteString("    cell.pos = Spot{x: cell.pos.x * 0.5 + 0.25, y: cell.pos.y * 0.5 + 0.125}\n")
			b.WriteString("    fsum = fsum * 0.5 + cell.pos.x\n")
			return 2
		}
	case 6:
		fmt.Fprintf(b, "    cell.tag = wrapping_add(cell.tag, %d)\n", 1+r.intn(13))
		return 1
	}
	fmt.Fprintf(b, "    acc = wrapping_add(acc, %d)\n", k)
	return 1
}

// Measure returns the non-blank/non-comment line count, byte size, and
// approximate non-newline token count of src.
func Measure(src []byte) Stats {
	st := Stats{Bytes: len(src)}
	for _, line := range bytes.Split(src, []byte{'\n'}) {
		if t := bytes.TrimSpace(line); len(t) > 0 && !bytes.HasPrefix(t, []byte("//")) {
			st.Lines++
		}
	}
	for i, n := 0, len(src); i < n; {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		st.Tokens++
		if c == '"' {
			// A string literal is one token (2.14); \" and \\ pass together.
			for i++; i < n && src[i] != '\n'; i++ {
				if src[i] == '\\' && i+1 < n && (src[i+1] == '"' || src[i+1] == '\\') {
					i++
					continue
				}
				if src[i] == '"' {
					i++
					break
				}
			}
		} else if c == '@' && i+len("@noalloc") <= n && string(src[i:i+len("@noalloc")]) == "@noalloc" && (i+len("@noalloc") == n || !isIdent(src[i+len("@noalloc")], false)) {
			// 29.1: @noalloc is one token when not followed by A-Z, a-z, 0-9 or _.
			i += len("@noalloc")
		} else if isIdent(c, true) {
			for i++; i < n && isIdent(src[i], false); i++ {
			}
		} else if c >= '0' && c <= '9' {
			for i++; i < n && (isIdent(src[i], false) || (src[i] == '.' && !(i+1 < n && src[i+1] == '.'))); i++ {
			}
		} else if i+2 < n && (string(src[i:i+3]) == "<<=" || string(src[i:i+3]) == ">>=") {
			i += 3
		} else if i+1 < n && strings.Contains(" -> .. == != <= >= += -= *= /= %= &= |= ^= << >> ", " "+string(src[i:i+2])+" ") {
			i += 2
		} else {
			i++
		}
	}
	return st
}

// MeasureFiles returns the combined Stats across all files of a multi-file program.
func MeasureFiles(files []File) Stats {
	var total Stats
	for _, f := range files {
		st := Measure(f.Src)
		total.Lines += st.Lines
		total.Bytes += st.Bytes
		total.Tokens += st.Tokens
	}
	return total
}

func isIdent(c byte, start bool) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (!start && c >= '0' && c <= '9')
}
