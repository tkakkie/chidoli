# Syntax of v0.0.7

v0.0.7 brings SIMD, optimization and `@noalloc` ([`roadmap.md`](roadmap.md)).
Only the first and the last need syntax. This page shows the forms, as confirmed in
[#818](https://github.com/tkakkie/chidoli/pull/818). Their
scope, what is left out and the alternatives not taken are in
[`syntax-v0.0.7-rules.md`](syntax-v0.0.7-rules.md). Error codes belong to the
specification.

## What lanes bring

SIMD means that one instruction works on several numbers. C compilers do this
for simple loops by themselves. In a sum of floating-point numbers they must
keep the order of the additions, and a loop that leaves early they often leave
as it is. The trial: C written by hand as Chidoli would emit it, compiled with
`-O2` and without options for a certain processor, 4,096 elements. The loops
with lanes take eight numbers at once, with one bounds check for each load; the
others have no bounds check, since Chidoli leaves it out there. The search finds
nothing, so it reads every element. Median of 201 measurements, range over three
runs on the reference machine (AArch64) and one run on x86-64:

| Loop | Clang, one by one | Clang, lanes | GCC on x86-64, one by one | GCC on x86-64, lanes |
| --- | ---: | ---: | ---: | ---: |
| Sum of squares | 1,830 to 3,000 ns | 270 to 330 ns | 2,400 ns | 297 ns |
| First circle that is hit | 1,780 to 1,850 ns | 570 ns | 2,444 ns | 603 ns |
| Count of near points | 670 ns | 420 ns | 819 ns | 539 ns |
| Position plus speed | 210 ns | 220 ns | 836 ns | 311 ns |

In this trial lanes made the sum, the search and the count faster with both
compilers, and the last loop only with GCC, 2.7 times. This is one trial, not a
benchmark; the sample of v0.0.7 measures the feature.

## The main forms in one program

It moves 100 points, eight at a time, and counts those near a place. It prints
`129`, `13` and `7950`.

```text
struct Dot {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

let count: i64 = 100

fn advance(ps: mut soa []Dot, dt: f32) {
    let step: f32x8 = filled(dt)
    let blocks = ps.len / 8
    for b in 0..blocks {
        let i = b * 8
        let x = load8(ps.x, i) + load8(ps.vx, i) * step
        let y = load8(ps.y, i) + load8(ps.vy, i) * step
        store8(mut ps.x, i, x)
        store8(mut ps.y, i, y)
    }
    for i in blocks * 8..ps.len {
        ps[i].x += ps[i].vx * dt
        ps[i].y += ps[i].vy * dt
    }
}

fn count_near(ps: ref soa []Dot, mid: Vec2, r: f32) -> i64 {
    let mid_x: f32x8 = filled(mid.x)
    let mid_y: f32x8 = filled(mid.y)
    let limit: f32x8 = filled(r * r)
    let blocks = ps.len / 8
    var near: i64 = 0
    for b in 0..blocks {
        let dx = load8(ps.x, b * 8) - mid_x
        let dy = load8(ps.y, b * 8) - mid_y
        near += count_of(dx * dx + dy * dy < limit)
    }
    for i in blocks * 8..ps.len {
        let dx = ps[i].x - mid.x
        let dy = ps[i].y - mid.y
        if dx * dx + dy * dy < r * r {
            near += 1
        }
    }
    return near
}

fn total(xs: ref []f32) -> f32 {
    var sums: f32x8 = zeroed()
    let blocks = xs.len / 8
    for b in 0..blocks {
        sums += load8(xs, b * 8)
    }
    var sum: f32 = 0.0
    for k in 0..8 {
        sum += sums[k]
    }
    for i in blocks * 8..xs.len {
        sum += xs[i]
    }
    return sum
}

@noalloc
fn update(ps: mut soa []Dot, mid: Vec2) -> i64 {
    advance(mut ps, 0.5)
    return count_near(ps, mid, 20.0)
}

fn main() {
    arena world(4096) {
        var ps: soa []Dot = alloc_zeroed(mut world, count)
        for i in 0..ps.len {
            ps[i] = Dot{x: f32(i), y: f32(i % 10), vx: 1.0, vy: f32(i % 3)}
        }
        var near: i64 = 0
        for frame in 0..60 {
            near = update(mut ps, Vec2{x: 80.0, y: 35.0})
        }
        print(ps[99].x)
        print(near)
        print(total(ps.x))
    }
}
```

## The forms

### 1. Lanes

`f32x4` and `f32x8` are four and eight `f32` values that are computed at once.
Like their masks (2), they are value types, copied without `copy`, and may stand
wherever a value type may. They are no struct, so there is no `soa [N]f32x8`,
no key of a map, and are never passed to C.

| Written as | Result | Meaning |
| --- | --- | --- |
| `let v: f32x8 = filled(x)`, `= zeroed()` | `f32x8` | Every lane is `x`, or 0 |
| `load8(xs, i)` | `f32x8` | The elements `i` to `i + 7` of a `ref []f32` |
| `store8(mut xs, i, v)` | none | Writes the lanes of `v` to the elements `i` to `i + 7` of a `mut []f32` |
| `+`, `-`, `*`, `/`, unary `-`, `sqrt(v)` | `f32x8` | Lane by lane, each rounded as for one `f32` |
| `==`, `!=`, `<`, `<=`, `>`, `>=` | `boolx8` | Lane by lane |
| `v[k]` | `f32` | The value of one lane; it cannot be assigned |

- `load4` and `store4` do the same with `f32x4`.
- **A load or a store has one bounds check.** If an element is outside the
  slice, the program stops before anything is read or written. `i` need not be
  a multiple of eight.
- **Both operands have the same lanes type.** A single number is spread with
  `filled` first. As today, `filled` needs a place that says the type, such as
  `let step: f32x8 = filled(dt)` or the last argument in
  `store8(mut xs, i, filled(0.0))`. An operator does not take the type from its
  other operand, but it passes on the type that the whole expression needs, so
  `v += filled(1.0)` works and `v < filled(1.0)` does not.
- `+=`, `-=`, `*=` and `/=` take lanes of the same type on their right side,
  and no single number.
- There is no literal, and none of the operators mixes `f32x4` with `f32x8`.

### 2. Masks

A comparison of lanes gives a mask, `boolx4` or `boolx8`: one `bool` for each
lane. An `if` takes no mask, so a program says which question it asks:

| Written as | Result | Meaning |
| --- | --- | --- |
| `any_of(m)`, `all_of(m)` | `bool` | Whether at least one, or every, lane is `true` |
| `count_of(m)` | `i64` | How many lanes are `true` |
| `select(m, a, b)` | as `a` | From `a` where `m` is `true`, otherwise from `b`; both are computed before. `a` and `b` are lanes or masks of one type, with as many lanes as `m` |
| `m & n`, `m \| n`, `~m` | as `m` | Lane by lane, for two masks of one type; with `&=` and `\|=` |
| `m[k]` | `bool` | The value of one lane; it cannot be assigned |

`filled` and `zeroed` make masks too. `select(a < b, a, b)` gives the smaller
number of each lane, and `b` where the two are equal or one of them is NaN.
`select` with a `bool` stays as it is, and then chooses between two whole
values.

### 3. Columns as arguments

`load8(ps.x, i)` needs the column `x` of a `soa` as a slice, which v0.0.5 left
out until a sample needs it.

- **`ps.x` is the column of the field `x`**, for a place `ps` of a type
  `soa [N]T` or `soa []T`. It is used in one way only: as the whole argument
  for a parameter `ref []F` or `mut []F`, where `F` is the type of the field.
  It is never in a variable, as `p.rows` of a pool.
- **Two columns are different memory**, so `f(mut ps.x, ps.vx)` is accepted.
  `ps.x` and a place inside that column, such as `ps[i].x`, are not:
  `store8(mut ps.x, i, load8(ps.x, i) + v)` is an error, as for any place that
  is passed as `mut`. The program binds the result with `let` first.
- `ps.len` stays the number of elements. A field called `len` cannot be passed
  as a column; it can be renamed.

### 4. `@noalloc`

```text
@noalloc
fn update(ps: mut soa []Dot, mid: Vec2) -> i64 {
```

- It stands on a line of its own before `fn`, `pub fn` or `extern`.
- **Neither the function nor anything it calls takes memory from the system or
  from an arena.** So none of them has an `arena` block or calls
  `alloc_zeroed`, `alloc_filled`, `alloc_list`, `alloc_pool`, `alloc_map` or
  `copy_string`.
- **It is checked when the program is compiled**, through all calls and
  modules. The functions that are called need no mark; one that has it is
  checked by itself. An error stands at the call in the marked function and
  names the way to the allocation: `update` calls `spawn`, which calls
  `alloc_list`.
- Working in memory that is there already is allowed: `append`, `insert`,
  `put`, `remove`, `set` and `clear`, which never grow anything.
- **An external function** may be called only if its declaration has `@noalloc`
  too. There it is a promise of the C code, which Chidoli cannot check:

```text
@noalloc
extern "mix_audio" fn mix(out: mut []f32) -> i64
```

`@` begins nothing else, and `noalloc` is the only name after it. No word
becomes a keyword. `f32x4`, `f32x8`, `boolx4`, `boolx8`, `load4`, `load8`,
`store4`, `store8`, `any_of`, `all_of` and `count_of` become predeclared names.
