# Appendix B. Flocking sample

The v0.0.2 sample. It must compile and run, and `chidoli fmt --check` must
accept it.

```text
struct Boid {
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

// Fills `near` with the indices of the boids close to the boid `me`. Boids do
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

// Reads the flock in `now` and writes the next one to `next`.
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
```
