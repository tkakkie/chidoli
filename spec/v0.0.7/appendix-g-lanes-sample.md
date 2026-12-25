# Appendix G. Lanes sample

The v0.0.7 sample. It must compile and run, and `chidoli fmt --check` must accept it. Dots move in columns among round posts and turn around where they hit one. The
update, a search, a count and a sum are written once for one dot at a time and once for eight, and give the same results here, also the sum: every `x` is a
multiple of 0.25 and every partial sum at most 129, so each addition is exact in any order. Every function but `show` and `main` takes no memory. It prints `129` twice, `8` twice, `11` twice and `true`.

```text
struct Dot {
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

// Adds in another order than `total`, so in general it rounds differently.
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
```
