# Syntax of v0.0.4: the scope of its rules

[`syntax-v0.0.4.md`](syntax-v0.0.4.md) gives the forms of v0.0.4. This page
says how far the rules there reach, where the specification of v0.0.4 must
not guess. Numbers in parentheses are rules of v0.0.3.

## Deleting while walking the rows

- The end of the range `for` holds the rows of `p` when it reads `p.rows.len`
  anywhere: `0..p.rows.len`, `0..(p.rows.len)` and `0..p.rows.len - 1` alike.
- The errors apply in the whole body: nested blocks, `match` arms and `defer`
  included.
- Passing as `mut` a place that contains `p`, such as `world` while
  `world.enemies` is walked, is an error, as passing `p` is. Passing a place
  that does not overlap `p` as `mut`, such as `mut world.bullets`, is not.
- Passing `mut p.rows`, `mut p.rows[i]` or a part of a row is not an error: a
  `mut []T` or `mut T` parameter cannot add or remove rows.
- The limit: a loop of another shape, such as one whose end was read into a
  variable first, may remove while it walks. It then skips the element moved
  into the hole, or stops at a checked index past the end; it never reads
  outside the rows, and a handle finds only its own element.

## Structs that hold pools

- A struct literal with a `Pool` field stands only as the whole initializer
  of a `var` or `let` declaration: not as an argument, not as an operand, not
  with a field selected from it.
- The exception to 8.7 covers only the arena arguments of the literal's
  `alloc_pool` calls, against each other. Any other use of that arena in the
  statement is an error as before: in a capacity
  (`alloc_pool(mut storage, pick(mut storage))`), in another field, or outside
  the literal.
- A struct field is a value type or a `Pool[T]`. A struct that holds a pool is
  never the type of a field, an element, an `Option` or a union payload.
- A pool and a struct that holds one are never explicit-copy types: `copy` of
  either is an error (9.4). A value-type field of such a struct is assigned and
  copied as any place of its type.
- Both are declared only with an initializer (7.1). A `let` pool, like a `let`
  list, stays empty. The size and depth limits of 5.6 apply to a struct that
  holds a pool as to a value type.

## The operations

- `get`, `set` and `remove` give new values: their results need no `copy`.
  The `value` of `insert` and `set` follows section 9, as the value of
  `append` does; `pool.rows[i]` is a place.
- `pool.rows` is written only as `pool.rows[i]`, `pool.rows.len`, or the whole
  argument of a `ref []T` or `mut []T` parameter, so no variable holds the rows
  and their count cannot go stale.
- `get`, `set` and `remove` compare the pool id before they read the slot
  table, so a handle of a larger pool never indexes past it.
- `insert` places the element at row `pool.rows.len`. Which free slot it takes
  is fixed in the specification, the same in the compiler and the interpreter
  (12.5).

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `set` and `remove` give `Option[T]` | They give `bool` | D7: a failure the program can recover from is an `Option` or a `Result`; and `?` would not work |
| `set` and `remove` give `Option[T]` | They give a `Result` without a value | v0.0.3 has no such form; a second form of `Result` for two functions |
| `set` and `remove` give `Option[T]` | They are statements, like `append` | A stale handle would pass unseen; [`runtime.md`](runtime.md) says `set` fails |
| A full pool stops | `insert` gives `Option[Handle[T]]` | Capacities are fixed on purpose, as for lists; one rule for every container |
| `alloc_pool(mut world, n)` | A `pool name(n) {` block | Pools live across frames inside an arena, and a struct can hold one |
| Command buffers are `List`s | A built-in command buffer type | A list of a union already says every command |
| `pool.rows.len` | `pool.len` as well | Two ways to write the same number |
| A range `for` up to `p.rows.len` holds the rows | A loop form of its own for rows | The range loop already says it |
| Only the direct shape of deleting in a row loop is an error | No loop may remove from a pool whose rows it reads, directly or through a call | A frame loop that calls a function taking the pool as `mut`, as every game loop does, would be an error |
| `handle_at(pool, i)` | `for h in pool` | A second way to loop |
