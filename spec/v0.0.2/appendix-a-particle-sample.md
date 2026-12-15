# Appendix A. Particle sample

The v0.0.1 sample. It must compile and run.

```text
struct Particle {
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
```

`step` is unused; unused variables are allowed in v0.0.1.
