# Syntax of v0.0.5

v0.0.5 brings structures of arrays (SoA), math types and layout control
([`roadmap.md`](roadmap.md)). [`runtime.md`](runtime.md) and
[`syntax.md`](syntax.md) fix the direction: an SoA array is indexed like any
other, and math types are built in, with operators and swizzles. This page
fixes the forms they leave open. Rules and error codes belong to the
specification of v0.0.5.

## The trial with plain arrays

`runtime.md` asks for it before any syntax is added. 200,000 elements of 16
`f32` fields, once as an array of structs and once as 16 arrays written by
hand, on the reference machine, compiler of v0.0.4, median of 350 frames,
range over three runs:

| Pass | Array of structs | 16 arrays |
| --- | ---: | ---: |
| Reads 4 fields and writes 2 of them | 119 to 121 µs | 29 to 33 µs |
| Reads all 16 fields and writes 8 of them | 285 to 286 µs | 163 to 186 µs |

The layout is worth having. The hand-written form pays for it with 16
declarations, and with 16 parameters for a function that takes the particles.
This is one trial, not a benchmark; the sample of v0.0.5 measures the feature.

## The main forms in one program

The same computation in both layouts. It prints `1029`, `0`, `32`, `-18`, `5`
and `true`.

```text
struct Particle {
    pos: Vec2
    vel: Vec2
    mass: f32
    life: i32
}

let count: i64 = 1000

fn make(i: i64) -> Particle {
    return Particle{
        pos: Vec2{x: f32(i), y: 0.0},
        vel: Vec2{x: 1.0, y: f32(i % 3)},
        mass: 2.0,
        life: 10,
    }
}

fn bounce(v: mut Vec2) {
    v.y = -v.y
}

fn energy(p: Particle) -> f32 {
    return p.mass * dot(p.vel, p.vel) * 0.5
}

fn move_rows(ps: mut []Particle, dt: f32) {
    for i in 0..ps.len {
        ps[i].pos += ps[i].vel * dt
        if ps[i].pos.y > 20.0 {
            bounce(mut ps[i].vel)
        }
    }
}

fn move_columns(ps: mut soa []Particle, dt: f32) {
    for i in 0..ps.len {
        ps[i].pos += ps[i].vel * dt
        if ps[i].pos.y > 20.0 {
            bounce(mut ps[i].vel)
        }
    }
}

fn main() {
    var rows: [count]Particle = zeroed()
    var columns: soa [count]Particle = zeroed()
    for i in 0..count {
        rows[i] = make(i)
        columns[i] = make(i)
    }
    for frame in 0..60 {
        move_rows(mut rows, 0.5)
        move_columns(mut columns, 0.5)
    }
    let last = columns[count - 1]
    print(last.pos.x)
    print(last.pos.y)
    let p = columns[2]
    print(p.pos.x)
    print(p.pos.y)
    print(energy(p))
    var same = true
    for i in 0..count {
        let gap = rows[i].pos - columns[i].pos
        if dot(gap, gap) != 0.0 {
            same = false
        }
    }
    print(same)
}
```

## The forms

### 1. Structures of arrays

`soa` stands before an array or a slice type whose element is a struct that is
a value type, so never one that holds a pool:

| Written as | What it is |
| --- | --- |
| `soa [N]T` | A fixed-size array of `N` elements, stored as one column for each field of `T`. It is a value type and may stand wherever `[N]T` may, also as a struct field |
| `soa []T` | A view of such elements, wherever `[]T` may stand: a parameter `ps: ref soa []T` or `ps: mut soa []T`, or a variable that `alloc_zeroed` or `alloc_filled` fills from an arena |

- **Columns.** Each field that `T` itself declares is one column. A field that
  is a struct, a `Vec2` or an array stays whole inside its column, so
  `ps[i].vel` lies in one piece in memory.
- **Layout.** `soa [N]T` has the layout of a struct with one field `[N]F` for
  each field `F` of `T`, in the same order. So its layout is as fixed as every
  other one, and for `N` above 0 it is never larger than `[N]T`.
  For `n` elements, `alloc_zeroed` and `alloc_filled` take the bytes of
  `soa [n]T` from the arena, at its alignment, and none for `n` = 0.
- **Fields of an element.** `ps[i].vel` is a place, as in an ordinary array:
  read, assigned, and passed as `ref` or `mut`. The rules about two uses of
  one array in a statement stay as they are.
- **Whole elements.** `ps[i]` is a place too, with one limit: it cannot be
  passed as `ref` or `mut`, since it does not lie in one piece. The error says
  to pass the fields that are needed, or to read the element, change it and
  write it back. Everything else is as for an element of `[]T`: reading it
  gathers the fields (`let p = ps[i]`, `energy(ps[i])`), `ps[i] = p` writes
  every column, `vs[i] += v` works on a `soa []Vec2`, and `copy` is needed
  exactly where it is needed there.
- **Never converted.** `soa [N]T` and `[N]T` are different types, and so are
  `soa []T` and `[]T`. A `soa [N]T` goes to a `soa []T` parameter as a borrow,
  as an array goes to a slice. Going from one layout to the other is a loop.
- `.len`, `zeroed()`, `filled(v)`, `copy(ps)` and `for i in 0..ps.len` work as
  for arrays and slices. There is no literal: `[a, b]` is an ordinary array.

Changing the layout changes the types, at the declaration and in the
parameters. A function body changes only where it passes a whole element by
reference, fills the array with a literal, or assigns or copies a whole array
to one of the other layout. A function that serves both
layouts is written twice, as the sample does. That is the cost of choosing the
layout at compile time and seeing it in the type.

### 2. Math types

`Vec2`, `Vec3` and `Vec4` are predeclared structs of `f32` fields: `x`, `y`,
then `z`, then `w`. They follow every rule for structs: size 8, 12 and 16
bytes, alignment 4, the literal `Vec2{x: 1.0, y: 0.0}`, fields that are
places, plain copies. In addition:

| Written as | Result |
| --- | --- |
| `a + b`, `a - b`, `-a` | The same vector type, each component by itself |
| `v * s`, `s * v`, `v / s` with `s: f32` | The same vector type, each component by itself |
| `v += w`, `v -= w`, `v *= s`, `v /= s` | As for numbers |
| `v.xy`, `v.zyx`, `v.xxxx` | A **swizzle**: 2 to 4 of the letters `x`, `y`, `z`, `w` that `v` has, in any order, also repeated. The value is a `Vec2`, `Vec3` or `Vec4` |
| `dot(a, b)` | `f32`; the products are added from `x` on |
| `cross(a, b)` | `Vec3`, for two `Vec3` |
| `sqrt(x)` | `f32` or `f64`, as `x`, which gets the expected type of the whole: `let s: f32 = sqrt(2.0)`. The nearest value, as IEEE 754 defines it. For an `x` below zero the result is NaN, and the program does not stop |

- The number in `v * s`, `s * v`, `v / s`, `v *= s` and `v /= s` has the
  expected type `f32`: `v * 2.0`, `v * -0.5` and `v / sqrt(2.0)` work, and
  `v * 2` is an error, as `let s: f32 = 2` is. The vector must have its type
  without help: an expected vector type is not passed on to the operands of
  `*` and `/`, so `let v: Vec2 = zeroed() * 2.0` is an error, as every
  `zeroed()` without a type is.
- `a * b` of two vectors is an error, since it could mean the dot product or a
  product by components; the help names `dot`. So is `a / b`, whose help says
  to divide the components.
- A swizzle is a value, not a place: `v.xy = w` and `f(mut v.xy)` are errors.
  Fields are assigned one by one.
- Vectors have no `==`, like every struct.
- There is no `length` and no `normalize`: they are `sqrt(dot(v, v))` and
  `v / sqrt(dot(v, v))`, and a program may give them a name of its own.
- Each operation rounds as the scalar code would, in a fixed order and without
  fused operations, so results are the same everywhere.

`Vec2`, `Vec3`, `Vec4`, `dot`, `cross` and `sqrt` become predeclared names,
so a type, function or variable that declares one of them is an error. A
program that declares its own `Vec2` removes or renames it. `soa` is reserved already.

### 3. Layout control

The layout of every type is fixed by the specification, in declaration order,
so the order of the fields already controls it. `soa` is the second control.
What is missing is a way to see the result:

```text
chidoli check --layout particles.chi
```

lists each struct and union that the program declares and each `soa [N]T` that
it names, with its size, alignment, the offset of each field or column, and the
bytes lost to padding. In a struct that holds pools, a pool counts with the
size that the specification gives it. Predeclared types and each `Option` or
`Result` show only as fields of these.
Like `--checks`, it changes nothing in the program. The exact text belongs to
the specification.

## Not in v0.0.5

- **SoA pools and lists** (`soa Pool[T]`, `soa List[T]`). A pool would move
  one element in every column on `remove`, and its rows would be a `soa []T`.
  The forms above leave room for both. Pools are asked about again with the
  figures of the sample (#584).
- **A column as a slice** (`ps.vel` as a `[]Vec2`). It would clash with a
  field named `len`, and no sample needs it yet.
- **An alignment** chosen by the program (`struct Lane align(16) {`). It could
  already change padding and access times, but the planned sample, the same
  computation in both layouts, shows no need for one. It is asked about again
  when SIMD (v0.0.7) or FFI with pointers (v0.0.6) is designed. What `syntax.md` asks for
  before FFI, that alignment is specified, holds since v0.0.1: every value
  type has its natural alignment. A packed layout is not planned.
- **Matrices and quaternions.** `syntax.md` lists them as math types. A
  rotation needs sine and cosine, whose results differ between C libraries
  and would break "same input, same result". They need functions of
  Chidoli's own, and a sample that uses them.
- **Checked index types** ([additions](additions-v0.0.3.md#3-checked-index-types)):
  the sample of v0.0.5 counts where indices of fixed-size arrays pass between
  functions and could be mixed up, and the maintainer is asked then (#584). The
  program above settles nothing: it passes `i` to `make`, which uses it only as
  a number, and has one kind of index.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `soa [N]T`, on the array | `soa struct Particle`, on the element type | One type could not be compared in both layouts, and a single `Particle` has no columns |
| One column for each declared field | Columns for the innermost numbers | `ps[i].vel` would have no address and could not be passed as `mut` |
| `ps[i]` is not passed by reference | A hidden copy before the call and back after it | A cost that the code does not show |
| `Vec2{x: 1.0, y: 0.0}` | `Vec2(1.0, 0.0)` or `vec2(1.0, 0.0)` | A second form of literal, without the names; it is shorter, so the sample counts how often it would help |
| No `a * b` of two vectors | It multiplies by components | Easily read as the dot product; nothing would catch the mistake |
| Swizzles are read only | `v.xy = w` | `v.xx = w` has no meaning, and a swizzle would need its own rules as a borrow |
| `f32` vectors only | `f64` and integer vectors too | Three names become nine; generics come in v0.0.6 |
