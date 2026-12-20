# 20. Pools

The types of pools and handles are in 5.17, their operations in 10.10.

**20.1** Rows. The only field of a pool `b` is `rows`, its elements in row order (5.17); any
other field, `len` included, is E4005. `b.rows` is a place rooted where `b`
is (9.2, 6.20), with no type of its own, written only in these three ways:

- `b.rows[i]`, the element at row `i`, a place of type `E` for `b: Pool[E]`
  (6.12);
- `b.rows.len`, the number of its elements, an `i64`, read as `a.len` is;
- the whole argument for a parameter `ref []T` or `mut []T` (6.20), possibly
  in parentheses for `ref`; if `E` is not `T`, that is E4001 at the argument.

Any other use of `b.rows` is error **E4029**, at `rows`, except as an
argument whose expected type is unknown (13.3), such as one of a call with
E3001, E4007 or E4021, which has no error of its own.

Accepted, with `bodies: Pool[Body]` and `fn age_all(rows: mut []Body)`:
`bodies.rows[0].life`, `bodies.rows.len`, `age_all(mut bodies.rows)`.
Rejected: `bodies.len` (E4005); `let r = bodies.rows`, `print(bodies.rows)`,
`bodies.rows.cap` and `for i in 0..bodies.rows {` (E4029); `total(bodies.rows)`
with `fn total(xs: ref []i64)` (E4001).

**20.2** Literals of pool structs. A struct literal of a pool struct (5.9) stands only as the whole
initializer of a `let` or `var` declaration, possibly in parentheses;
anywhere else, as an argument, an operand or with a field or element
selected from it, it is error **E4030**, at its name. Its pool fields are
`alloc_pool` calls, since nothing else has a pool type without being a place
(9.6).

Accepted, with `World` a pool struct with the fields `enemies: Pool[Enemy]`
and `score: i64`:
`var world = World{enemies: alloc_pool(mut storage, 256), score: 0}`.
Rejected (E4030): `print(World{enemies: alloc_pool(mut storage, 4), score: 0}.score)`,
`inspect(World{enemies: alloc_pool(mut storage, 4), score: 0})` with
`fn inspect(world: ref World)`.

**20.3** Typing. The table of 6.2 goes on:

| Context | How operands are typed |
| --- | --- |
| `insert(mut p, v)`, `set(mut p, h, v)` | `v` gets the element type `E` of `p: Pool[E]` |
| `h` in `get(p, h)`, `set(mut p, h, v)` and `remove(mut p, h)` | `h` gets `Handle[E]` for `p: Pool[E]` |
| The pool argument of `insert`, `get`, `set`, `remove` and `handle_at` | No expected type; one that is not a pool is E4001, and the other arguments then have an unknown expected type (13.3) |

`n` in `alloc_pool` expects `i64` and the `i` of `handle_at` is an index
(6.2).
