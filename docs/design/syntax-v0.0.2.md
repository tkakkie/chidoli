# Syntax of v0.0.2

[`syntax.md`](syntax.md) fixes the direction: slices are `[]T`, argument
modes are written at the call site, type arguments stand in square brackets.
This page fixes the forms it leaves open, so that the specification of v0.0.2
can be written. Rules and error codes belong to the specification; the
safety rules are in [`safety.md`](safety.md).

## The main forms in one program

```text
struct Boid {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

let boid_count: i64 = 200

fn find_near(boids: ref []Boid, me: i64, near: mut List[i64]) {
    clear(mut near)
    for i in 0..boids.len {
        let dx = boids[i].x - boids[me].x
        let dy = boids[i].y - boids[me].y
        if i != me and dx * dx + dy * dy < 25.0 {
            append(mut near, i)
        }
    }
}

fn step(now: ref []Boid, next: mut []Boid, near: mut List[i64]) {
    for i in 0..now.len {
        find_near(now, i, mut near)
        var b = now[i]
        for k in 0..near.len {
            b.vx += (now[near[k]].x - b.x) * 0.01
            b.vy += (now[near[k]].y - b.y) * 0.01
        }
        b.x += b.vx * 0.016
        b.y += b.vy * 0.016
        next[i] = b
    }
}

fn report(title: ref str, boids: ref []Boid) {
    print(title)
    print(boids[0].x)
}

fn main() {
    arena world(16384) {
        var now: []Boid = alloc_zeroed(mut world, boid_count)
        var next: []Boid = alloc_zeroed(mut world, boid_count)
        var near: List[i64] = alloc_list(mut world, boid_count)
        for i in 0..now.len {
            now[i].x = f32(i % 20)
            now[i].y = f32(i / 20)
        }
        for frame in 0..100 {
            step(now, mut next, mut near)
            step(next, mut now, mut near)
        }
        report("first boid", now)
    }
}
```

## The forms

### 1. Argument modes

`ref` and `mut` stand before the type of a parameter. At the call, `mut`
stands before the argument; a `ref` argument has no mark.

```text
fn heal(p: mut Player, amount: i32) {
    p.health += amount
}

fn heal_first(players: mut []Player) {
    heal(mut players[0], 10)
}
```

The argument after `mut` has the shape of an assignment target (rule 3.7 of
v0.0.1): a name, then any number of `.field` and `[index]`, with no
parentheses around any of it.

### 2. Arenas

```text
arena frame(65536) {
    ...
}
```

`arena`, a name, the capacity in bytes in parentheses, and a block. It is a
statement. The capacity is any `i64` expression, evaluated when the block is
entered, so it can depend on a parameter. The name can be passed as `mut`, but
not copied, returned or assigned. A function that allocates takes the arena as
`a: mut Arena`:

```text
fn load(a: mut Arena, count: i64) {
    var rows: []f32 = alloc_filled(mut a, count, 1.0)
    print(rows.len)
}
```

The design so far wrote `arena frame {`, with no place for the capacity,
although capacities are fixed.

### 3. Allocation

```text
var players: []Player = alloc_zeroed(mut frame, 100)
var scores: []i32 = alloc_filled(mut frame, 100, -1)
var hits: List[Hit] = alloc_list(mut frame, 64)
```

The result type comes from the context, as it does for `zeroed()` and
`filled(v)` in v0.0.1. The design so far wrote
`alloc_zeroed(mut frame, Player, 100)`. That would be the only place where a
type is an argument of a call, and a type such as `[4]f32` cannot be read
there without a special case in the grammar.

### 4. Slices and lists

- `[]T` is the type of a slice. A parameter is `ref []T` or `mut []T`, never a
  bare `[]T`.
- `List[T]` is the type of a list, and the first built-in type with a type
  argument; `Option` and `Result` follow in v0.0.3. It has `hits.len`, `hits[i]`, `append(mut hits, h)`
  and `clear(mut hits)`. A parameter is `ref List[T]` or `mut List[T]`.
- An array or a list can be passed to a slice parameter: `total(scores)`,
  `sort(mut scores)`. This is a borrow of its elements for the call, as
  [`safety.md`](safety.md) allows for arrays, and not a conversion (D24): no
  value changes its type, and no slice exists that a variable could hold.

### 5. Strings

- `str` is the type of a string: a read-only view of UTF-8 bytes. It is
  spelled in lower case like the other built-in types that are not
  containers.
- A parameter is `ref str`, like every other view. `mut str` is an error.
- A literal is written `"..."` on one line, with the escapes `\n`, `\t`, `\\`,
  `\"` and `\u{1F600}`. Any other `\` is an error. Characters outside ASCII
  may also be written directly.
- `s.len` is the length in bytes and `s[i]` is a `u8`.
- `copy_string(mut frame, bytes)` makes a string from a slice or list of
  `u8`, and `is_utf8(bytes)` checks them first.
- `print` accepts a string.

### 6. Commands

- `chidoli fmt <file.chi>` rewrites the file in the canonical layout.
  `chidoli fmt --check <file.chi>` changes nothing and exits 1 if the layout
  differs. The formatter keeps having no options (D24, D25): `--check` is a
  second mode, which compares instead of writing, and nothing changes the
  layout.
- `chidoli check <file.chi>` reports every error `build` would, without
  running the C compiler (#23). On a program without errors it lists every
  `copy` with its size, as D9 says.

## Not in v0.0.2

Comparing or joining strings, literals of a single byte, removing one element
of a list, parts of a slice (`a[1..3]`), returning a view from a function, and
views or lists in struct fields. They are errors, and samples decide which of
them come later (D14).

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `arena frame(65536) {` | `arena frame[65536] {` | Brackets mean an element or a type argument |
| `alloc_zeroed(mut frame, 100)` with the type from the context | `alloc_zeroed(mut frame, Player, 100)` | A type as an argument, in this one place |
| `append`, `clear` | `push`, `reset` | `append` says where the element goes; `reset` suggests that memory is freed |
| `str` | `string`, `[]u8` | Shorter; a slice of bytes is not known to be valid UTF-8 |
| `title: ref str` | `title: str` | A type without a mode means a copy everywhere else, and views are never copied |
| No mark when an array is borrowed as a slice | `f(slice(a))` | A second word for something the parameter's type already says |
