# Syntax of v0.0.4

[`runtime.md`](runtime.md) fixes the direction: elements of a pool are reached
by a copy (`get`), a write-back (`set`) or the rows themselves; no function
returns a reference; a stale handle is a normal event, not a stop; deleting
while iterating goes through a command buffer. This page fixes the forms it
leaves open, so that the specification of v0.0.4 can be written. Rules and
error codes belong to the specification.

## The main forms in one program

The sample of v0.0.4 ([`roadmap.md`](roadmap.md), "Samples per version"):
bodies are spawned and deleted, and a body whose parent is gone is deleted
too. It prints `0`, `0`, `1`, `1`, `1`, `0`, `2` and `the ship is gone`.

```text
struct Body {
    x: i64
    life: i64
    parent: Option[Handle[Body]]
}

union Command {
    Spawn(Body)
    Remove(Handle[Body])
}

let capacity: i64 = 64

fn age_all(rows: mut []Body) {
    for i in 0..rows.len {
        rows[i].life -= 1
    }
}

fn is_root(body: Body) -> bool {
    match body.parent {
        Some(p) {
            return false
        }
        None {
            return true
        }
    }
}

fn parent_gone(bodies: ref Pool[Body], body: Body) -> bool {
    match body.parent {
        Some(p) {
            match get(bodies, p) {
                Some(parent) {
                    return false
                }
                None {
                    return true
                }
            }
        }
        None {
            return false
        }
    }
}

// Queues the removal of each body whose life ran out or whose parent is
// gone. A root body sheds a piece when its life reaches 4.
fn plan(bodies: ref Pool[Body], commands: mut List[Command]) {
    for i in 0..bodies.rows.len {
        let body = bodies.rows[i]
        if body.life <= 0 or parent_gone(bodies, body) {
            append(mut commands, Command.Remove(handle_at(bodies, i)))
        } else if body.life == 4 and is_root(body) {
            append(mut commands, Command.Spawn(Body{x: body.x, life: 2, parent: None}))
        }
    }
}

// Applies the commands at the end of a frame; returns how many bodies went.
fn apply(bodies: mut Pool[Body], commands: ref List[Command]) -> i64 {
    var removed: i64 = 0
    for i in 0..commands.len {
        match commands[i] {
            Command.Spawn(body) {
                let piece = insert(mut bodies, body)
            }
            Command.Remove(h) {
                match remove(mut bodies, h) {
                    Some(body) {
                        removed += 1
                    }
                    None {}
                }
            }
        }
    }
    return removed
}

fn main() {
    arena world(65536) {
        var bodies: Pool[Body] = alloc_pool(mut world, capacity)
        let ship = insert(mut bodies, Body{x: 0, life: 3, parent: None})
        let gun = insert(mut bodies, Body{x: 1, life: 9, parent: Some(ship)})
        let sight = insert(mut bodies, Body{x: 2, life: 9, parent: Some(gun)})
        let rock = insert(mut bodies, Body{x: 5, life: 9, parent: None})
        for frame in 0..6 {
            arena memory(8192) {
                var commands: List[Command] = alloc_list(mut memory, capacity)
                age_all(mut bodies.rows)
                plan(bodies, mut commands)
                print(apply(mut bodies, commands))
            }
        }
        print(bodies.rows.len)
        match get(bodies, ship) {
            Some(body) {
                print(body.life)
            }
            None {
                print("the ship is gone")
            }
        }
    }
}
```

The ship's life runs out in frame 2, the gun loses its parent in frame 3 and
the sight in frame 4, all through the same command buffer; the rock sheds a
piece in frame 4. The old handle `ship` then finds nothing.

## The forms

### 1. Pools and handles

- `Pool[T]` is the type of a pool, `Handle[T]` the type of a handle to one of
  its elements. `T` is a value type ([`safety.md`](safety.md)): no view,
  list, arena or pool, at any depth. A handle to the element's own type, as
  in `parent: Option[Handle[Body]]`, is allowed: a handle is a value of fixed
  size.
- `var bodies: Pool[Body] = alloc_pool(mut world, capacity)` takes the room
  for `capacity` elements, with the slot table, from an arena, as
  `alloc_list` does. The pool is empty, gets a pool id that is never used
  again, and lives as long as the arena: it follows the rules of views for
  where it may go.
- A pool is a managed type: it is never copied, returned or assigned. A
  function gets it as `ref Pool[T]` or `mut Pool[T]`, and the call site
  writes `mut` as for an arena.
- A handle is a value type of 12 bytes: pool id, index and generation
  ([`runtime.md`](runtime.md)). An all-zero handle, as from `zeroed()`, never
  finds anything. Two handles of the same type can be compared with `==` and
  `!=`, which compare all three parts; no other operator applies, and a
  handle has no fields that a program can read.
- Running out of pool ids stops the program. A slot whose generation reaches
  the maximum is retired and never used again; `insert` stops only when no
  slot is free.

### 2. The operations

| Written as | Result | What it does |
| --- | --- | --- |
| `insert(mut pool, value)` | `Handle[T]` | Adds an element. A full pool stops the program, as `append` does on a full list |
| `get(pool, h)` | `Option[T]` | A copy of the element, or `None` if `h` is stale or of another pool. It counts as an explicit copy, so `T` may contain fixed-size arrays |
| `set(mut pool, h, value)` | `Option[T]` | Replaces the element and gives the one it replaced; gives `None` and changes nothing if `h` is stale |
| `remove(mut pool, h)` | `Option[T]` | Removes the element and gives it; gives `None` and changes nothing if `h` is stale. The last row moves into the hole |
| `pool.rows` | the rows | The elements themselves, in row order, as a borrow: `pool.rows[i]`, `pool.rows.len` (the number of elements), and as the argument of a `ref []T` or `mut []T` parameter. No generation check |
| `handle_at(pool, i)` | `Handle[T]` | The handle of row `i`; outside `0..pool.rows.len` it stops, as an index does |

A stale handle is a failure the program can recover from, so `set` and
`remove` report it with `Option`, as D7 asks, and work with `ok_or` and `?`.
The update pattern of [`runtime.md`](runtime.md) becomes:

```text
var enemy = ok_or(get(enemies, h), GameError.EnemyNotFound)?
enemy.hp -= 10
let old = ok_or(set(mut enemies, h, enemy), GameError.EnemyNotFound)?
```

In this example nothing between the `get` and the `set` touches `enemies`. A
call in between that takes `enemies` as `mut` may remove the element, and
the `set` gives `None`, or change it, and the `set` overwrites that change:
the cost that [`runtime.md`](runtime.md) names. As with every `Option`, a
program that names the result and never looks at it ignores the failure.

`Pool`, `Handle`, `alloc_pool`, `insert`, `get`, `set`, `remove` and
`handle_at` are predeclared names, as `List` and `append` are: no type,
function or variable can have them.

### 3. Deleting while iterating, and command buffers

While a pool's rows are borrowed as an argument (`age_all(mut bodies.rows)`),
the exclusivity rules of v0.0.2 reject, in that call, any other use of the
pool when either use is `mut`; two `ref` uses may overlap, as
`inspect(bodies.rows, bodies)`. A range `for` whose end is `p.rows.len`
holds the rows of `p` for the whole loop: in its body, `insert` and `remove`
on `p`, and passing `p` as `mut` to a function, which could do either, are
errors; reading and writing `p.rows[i]`, `get`, `set` and `handle_at` are
not, since they move no row.

This rule catches the plain shape, not every loop that removes. A loop whose
end was read into a variable first, or which reaches rows through a
function, can still remove while it walks the rows, and then skips the
element moved into the hole:

```text
let n = p.rows.len
for i in 0..n {
    if i < p.rows.len {
        let h = handle_at(p, i)
        let removed = remove(mut p, h)
    }
}
```

With three elements it removes the first two rows it sees and leaves one
alive. Nothing unsafe happens: every `p.rows[i]` and `handle_at(p, i)` is
checked against the current number of rows, and a handle still finds only
its own element. Rejecting every such loop would also reject a frame loop
that calls `apply(mut bodies, commands)`, as the sample does. So the
guarantee is the narrower one: the direct shape is an error, other shapes are
defined and may skip an element. The decision on this page asks the
maintainer to confirm it.

A command buffer is an ordinary `List` of a `union` the program declares, as
in the sample, applied after the loop. It needs no form of its own.

### 4. Parents and children

A child holds `Option[Handle[Parent]]`. Whether the deletion of a parent
deletes its children (cascade) or leaves them (orphan) is the program's
choice, not the language's: the sample cascades by finding, in each frame,
the children whose parent handle no longer finds anything. A self-reference
or a cycle of parents is harmless: every handle is checked on use, and a
removed element is never found again.

### 5. Pools in structs

A struct may have a `Pool` field, as D4 allows from v0.0.4. Such a struct is
itself a managed type, never copied, returned or assigned. It is made in its
declaration by a struct literal whose pool fields are `alloc_pool` calls:

```text
var world = World{
    enemies: alloc_pool(mut storage, 256),
    bullets: alloc_pool(mut storage, 1024),
}
init_world(mut world)
```

The `alloc_pool` calls of one struct literal may name the same arena; they
take from it one after another, in field order. This is the one exception to
the rule that a statement passes a variable as `mut` only once (8.7 of
v0.0.3). The literal initializes `world`, so 8.1 holds, and
`init_world(mut world)` fills its pools, as D4 says. `mut world.enemies`
passes one field.

## Not in v0.0.4

Whole-pool duplication, which [`roadmap.md`](roadmap.md) places in v0.0.4.
No form found so far keeps the guarantee that a handle never finds another
element: copying one pool's slots into another, or an older state back into
the same pool, can give a slot the generation of an element removed earlier,
so that element's old handle finds the new one. Leaving it out of v0.0.4 is
asked in the decision on this page.

`with_mut`, which borrows one element for a block: [`runtime.md`](runtime.md)
adds it only if the measurements of this version call for it. `resolve`,
which skips generation checks within a phase. Iterating a pool's handles
directly (`for h in pool`): `handle_at` with a row loop does it. Growing a
pool. Value-to-bytes built-ins (around v0.1.0).

Checked index types (#276): the sample passes no index of a fixed-size array
between functions, and has no two such indices that could be mixed up, since
relations between elements are handles. Whether they come in v0.0.4 is asked
separately, with those counts.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `set` and `remove` give `Option[T]` | They give `bool` | D7: a failure the program can recover from is an `Option` or a `Result`; and `?` would not work |
| `set` and `remove` give `Option[T]` | They give a `Result` without a value | v0.0.3 has no such form; a second form of `Result` for two functions |
| `set` and `remove` give `Option[T]` | They are statements, like `append` | A stale handle would pass unseen; [`runtime.md`](runtime.md) says `set` fails |
| A full pool stops | `insert` gives `Option[Handle[T]]` | A capacity is fixed on purpose and the program knows it, as for lists; one rule for every container |
| `alloc_pool(mut world, n)` | A `pool name(n) {` block | Pools live across frames inside an arena, and a struct can hold one |
| Command buffers are `List`s | A built-in command buffer type | A list of a union already says every command, and the program chooses what a command is |
| `pool.rows.len` | `pool.len` as well | Two ways to write the same number |
| A range `for` up to `p.rows.len` holds the rows | A loop form of its own for rows | The range loop already says it |
| Only the direct shape of deleting in a row loop is an error | No loop may remove from a pool whose rows it reads, directly or through a call | A frame loop that calls a function taking the pool as `mut`, as every game loop does, would be an error |
| `handle_at(pool, i)` | `for h in pool` | A second way to loop; the row index is already there |
