# Appendix E. Columns sample

The v0.0.5 sample. It must compile and run, and `chidoli fmt --check` must
accept it. The same particles move in an array of structs and in a column
array, with the same functions written once for each layout, and give the same
results. `soa [4]Particle` takes 68 bytes against 80 for `[4]Particle`, because
`alive` needs no padding in its column (21.2, 12.11). It prints `true`, `1.125`,
`true`, `1.875`, `0.375` and `2`.

```text
struct Particle {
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
```
