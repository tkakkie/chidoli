# Appendix H. Game sample: the game

The v0.1.0 sample, a small game of four modules and one C file in one directory: `level.chi` and `game.chi` here, `draw.chi`, `main.chi` and `screen.c` in
[Appendix I](appendix-i-game-sample-screen.md). `chidoli build main.chi --link screen.c` must compile it with the C file at the end, and `chidoli fmt --check` must
accept each file. The player walks and shoots, enemies come out of nests, wander, hunt and are stunned, and what spawns and deletes is collected in a list of commands
that is applied at the end of each update. Neither the update nor the drawing takes new memory (29).

If the C function `screen_open` gets its memory, the program prints `4` (the nests), `321` (the frames until the player has no health), `50` (the score), `0` (the health), `27` (the enemies) and `3458353707`, a
number made from every picture. Otherwise it prints `4` and `no screen`.

`level.chi`:

```text
// The room: walls, floor and the places where enemies appear.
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

// Whether a square around `at` touches a wall.
pub fn is_blocked(room: ref Room, at: Vec2, half: f32) -> bool {
    return is_wall(room, Vec2{x: at.x - half, y: at.y - half}) or
        is_wall(room, Vec2{x: at.x + half, y: at.y - half}) or
        is_wall(room, Vec2{x: at.x - half, y: at.y + half}) or
        is_wall(room, Vec2{x: at.x + half, y: at.y + half})
}
```

`game.chi`:

```text
import level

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
```
