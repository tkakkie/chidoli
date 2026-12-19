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
                if remove(mut bodies, h) {
                    removed += 1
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
        print(bodies.len)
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

### 2. The operations

| Written as | Result | What it does |
| --- | --- | --- |
| `insert(mut pool, value)` | `Handle[T]` | Adds an element. A full pool stops the program, as `append` does on a full list |
| `get(pool, h)` | `Option[T]` | A copy of the element, or `None` if `h` is stale or of another pool. It counts as an explicit copy, so `T` may contain fixed-size arrays |
| `set(mut pool, h, value)` | `bool` | Replaces the element and gives `true`; gives `false` and changes nothing if `h` is stale |
| `remove(mut pool, h)` | `bool` | Removes the element and gives `true`; gives `false` and changes nothing if `h` is stale. The last row moves into the hole |
| `pool.len` | `i64` | The number of elements |
| `pool.rows` | the rows | The elements themselves, in row order, as a borrow: `pool.rows[i]`, `pool.rows.len`, and as the argument of a `ref []T` or `mut []T` parameter. No generation check |
| `handle_at(pool, i)` | `Handle[T]` | The handle of row `i`; outside `0..pool.len` it stops, as an index does |
| `copy_pool(mut into, from)` | none | Makes `into` hold what `from` holds, rows, slots and generations, for rollback and save states. `into` keeps its own pool id. Pools of different capacities stop the program |

`set` and `remove` give a `bool` because a call that gives a value must use
it (7.4 of v0.0.3), and `Result` has no form without a value. The update
pattern of [`runtime.md`](runtime.md) becomes:

```text
var enemy = ok_or(get(enemies, h), GameError.EnemyNotFound)?
enemy.hp -= 10
if not set(mut enemies, h, enemy) {
    return Err(GameError.EnemyNotFound)
}
```

Between the `get` and the `set` nothing else can change `enemies`, since the
function holds it as `mut`; so the `set` can fail only if this function
removed the element itself.

`Pool`, `Handle`, `alloc_pool`, `insert`, `get`, `set`, `remove`,
`handle_at` and `copy_pool` are predeclared names, as `List` and `append`
are: no type, function or variable can have them.

### 3. Deleting while iterating, and command buffers

While a pool's rows are borrowed (`age_all(mut bodies.rows)`, or a loop over
`bodies.rows` in a function that holds the pool as `ref`), `insert`, `set`,
`remove` and `copy_pool` on it are rejected by the exclusivity rules of
v0.0.2. A command buffer is an ordinary `List` of a `union` the program
declares, as in the sample, applied where no borrow is left. It needs no form
of its own.

### 4. Parents and children

A child holds `Option[Handle[Parent]]`. Whether the deletion of a parent
deletes its children (cascade) or leaves them (orphan) is the program's
choice, not the language's: the sample cascades by finding, in each frame,
the children whose parent handle no longer finds anything. A self-reference
or a cycle of parents is harmless: every handle is checked on use, and a
removed element is never found again.

### 5. Pools in structs

A struct may have a `Pool` field, as [`safety.md`](safety.md) allows from
v0.0.4. Such a struct is itself a managed type: it is made by a struct
literal whose pool fields are `alloc_pool` calls, in a declaration, and is
never copied, returned or assigned. `mut world.bodies` passes one field.

## Not in v0.0.4

`with_mut`, which borrows one element for a block: [`runtime.md`](runtime.md)
adds it only if the measurements of this version call for it. `resolve`,
which skips generation checks within a phase. Iterating a pool's handles
directly (`for h in pool`): `handle_at` with a row loop does it. Growing a
pool. Value-to-bytes built-ins (around v0.1.0).

Checked index types (#276): the sample passes no index of a fixed-size array
between functions, and has no two such indices that could be mixed up, since
relations between elements are handles. Whether they come in v0.0.4 is asked
separately, with those counts.

## Open for the specification

- **Handles after `copy_pool`.** Copying an older state back makes the
  generations of `into` go back too. A handle made after that state was saved,
  and kept somewhere the copy did not reach, can then find an element added
  later in the same slot with the same generation: not unsafe memory, but
  another element, which the roadmap's tests forbid ("never returns another
  element"). The specification either makes every generation of `into` move
  past both pools' generations, so that only handles saved with the state find
  anything, or states the narrower guarantee that holds.
- How the specification reports a pool id or a generation running out: both
  stop the program ([`runtime.md`](runtime.md)); the stop's name and exit
  status follow 11 of v0.0.3.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `set` and `remove` give `bool` | They give `Result` and are used with `?` | `Result` would need a form without a value, which v0.0.3 left out; a second form of `Result` for two functions |
| `set` and `remove` give `bool` | They are statements, like `append` | A stale handle would pass unseen; [`runtime.md`](runtime.md) says `set` fails |
| `remove` gives `bool` | It gives the removed element as `Option[T]` | Most callers drop it, and 7.4 would make each of them name it |
| A full pool stops | `insert` gives `Option[Handle[T]]` | A capacity is fixed on purpose and the program knows it, as for lists; one rule for every container |
| `alloc_pool(mut world, n)` | A `pool name(n) {` block | Pools live across frames inside an arena, and a struct can hold one |
| Command buffers are `List`s | A built-in command buffer type | A list of a union already says every command, and the program chooses what a command is |
| `pool.rows` | `rows(pool)` | A pool's rows read like a list's elements; `.len` and `.rows` are the two names it has |
| `handle_at(pool, i)` | `for h in pool` | A second way to loop; the row index is already there |
| `copy_pool` keeps the pool id of `into` | It takes the id of `from` | Two pools would share an id, and a handle of one would find elements of the other |
