# 20. Pools

The types of pools and handles are in 5.17, their operations in 10.10, the checks of loops over their rows in 8.8.

**20.1** Rows. The only field of a pool `b` is `rows`, its elements in row order (5.17); any
other field, `len` included, is E4005. `b.rows` is a place rooted where `b`
is (9.2, 6.20), with no type of its own, written only in these three ways:

- `b.rows[i]`, the element at row `i`, a place of type `E` for `b: Pool[E]`
  (6.12);
- `b.rows.len`, the number of its elements, an `i64`, read as `a.len` is;
- the whole argument for a parameter `ref []T` or `mut []T` (6.20), possibly
  in parentheses for `ref`; if `E` is not `T`, that is E4001 at the argument.

Parentheses change nothing (3.9): `(b.rows)[i]` is `b.rows[i]` and
`(b.rows).len` is `b.rows.len`, except in assignment targets (3.7) and after
`mut` (3.14), where parentheses are E5008. Any other use of `b.rows` is error **E4029**, at `rows`, except where its
expected type is unknown (13.3), such as an argument of a call with
E3001, E4007 or E4021, or the value of a `return` in a function without a result
(7.8: `return bodies.rows` in `main` is E4016 only), which has no error of its own.

Accepted, with `bodies: Pool[Body]` and `fn age_all(rows: mut []Body)`:
`bodies.rows[0].life`, `bodies.rows.len`, `age_all(mut bodies.rows)`,
`(bodies.rows)[0].life`, `(bodies.rows).len`.
Rejected: `bodies.len` (E4005); `let r = bodies.rows`, `print(bodies.rows)`,
`bodies.rows.cap` and `for i in 0..bodies.rows {` (E4029); `total(bodies.rows)`
with `fn total(xs: ref []i64)` (E4001).

**20.2** Literals of pool structs. A struct literal of a pool struct (5.9) stands only as the whole
initializer of a `let` or `var` declaration in a function, possibly in parentheses;
anywhere else, as an argument, an operand, the initializer of a global constant or with a field or element
selected from it, it is error **E4030**, at its name, and its fields are
still checked as 6.15 says. Its pool fields are
`alloc_pool` calls, since nothing else has a pool type without being a place
(9.6).

Accepted, with `World` a pool struct with the fields `enemies: Pool[Enemy]`
and `score: i64`:
`var world = World{enemies: alloc_pool(mut storage, 256), score: 0}`.
Rejected (E4030): `print(World{enemies: alloc_pool(mut storage, 4), score: 0}.score)`,
`inspect(World{enemies: alloc_pool(mut storage, 4), score: 0})` with
`fn inspect(world: ref World)`, and at top level
`let world = World{enemies: alloc_pool(mut storage, 4), score: 0}` (also E7002 at
`alloc_pool`, 6.9).

**20.3** Typing. The table of 6.2 goes on:

| Context | How operands are typed |
| --- | --- |
| `insert(mut p, v)`, `set(mut p, h, v)` | `v` gets the element type `E` of `p: Pool[E]` |
| `h` in `get(p, h)`, `set(mut p, h, v)` and `remove(mut p, h)` | `h` gets `Handle[E]` for `p: Pool[E]` |
| The pool argument of `insert`, `get`, `set`, `remove` and `handle_at` | No expected type; one that is not a pool (for `get` and `remove`, nor a map, 25.3) is E4001, and `v` and `h` then have an unknown expected type (13.3) |

`n` in `alloc_pool` expects `i64` and the `i` of `handle_at` is an index
(6.2), whatever its pool argument.

Accepted, with `p: Pool[i64]`, `h: Handle[i64]` and `n: i64`:
`let found = get(p, h)`. Rejected: `let found = get(n, h)` (E4001, at `n`).

**20.4** Translation to C. The runtime keeps a `uint32_t` number of the pools made, 0 at
the start. In a pool, `rows` is the address of its row 0, `len` the number of
its elements, `cap` its capacity and `id` its pool id; `slots` is the address
of its slot table, `cap` entries of the struct `chd_slot` of 12 bytes and
alignment 4, which the runtime uses, with `free` and `fresh`, to keep the
generation of each slot, whether it holds an element and in which row, the
slot of each row, which slots are free in the order of 10.10, and which are
retired. Pools never share entries, and the generated code reads none of them
itself.

- `alloc_pool(mut a, n)`: evaluate the arguments into temporaries; check that
  `n` is not negative (R0501). In `int64_t` temporaries, without changing the
  arena: `s` is `a->used` rounded up to a multiple of 8; stop with R0503 if
  `s > a->cap` or `n > (a->cap - s) / 12`; `r` is `s + n * 12` rounded up to a
  multiple of 8; stop with R0503 if `r > a->cap` or
  `n > (a->cap - r) / sizeof(T)`. Then check that the number of pools made is
  less than 4,294,967,295 (R0507). Only then set `a->used` to
  `r + n * sizeof(T)`, add 1 to the number of pools made, and give the pool
  `{(T *)(a->base + r), (chd_slot *)(a->base + s), 0, n, number, ...}` with
  every slot free, never used and of the generation 1. Because of the checks,
  nothing here overflows, and since an arena has at most 1 GiB (11.6), `n` and
  every slot and row number fit in a `uint32_t`.
- `insert`, `get`, `set`, `remove` and `handle_at` evaluate their arguments
  into temporaries in order, the pool to a pointer, and then call a function
  of the runtime that does what 10.10 says, with `chd_stop` for R0506 and
  R0201. An element is moved with plain C assignment (arrays: 14.16).

The example of 10.10 applies to this translation.
