# Errors, handles and data layout

## Errors and fault isolation

Failures come in two kinds, and there are no exceptions. Recoverable failures
are propagated with `Result` / `Option` and `?`. Rule violations (out of
bounds, overflow, out of capacity, failed assertions) stop the program.

### Typing of `?`

`?` can only be used on an expression of the same kind as the enclosing
function's return type, with the same error type. Converting between `Option`
and `Result`, or between `Result`s with different error types, requires an
explicit conversion function. The code then records which error a lookup
failure is reported as.

```text
let enemy = ok_or(get(enemies, h), GameError.EnemyNotFound)?
```

### Writes survive a failure

Returning early with `?` does not undo earlier writes. Recovery of the form
"discard the failed phase and keep last frame's state" only works if the
writes went somewhere that can be discarded. The approach is chosen per kind
of processing:

| Processing | Approach |
| --- | --- |
| Bulk updates such as particles | Check up front that nothing can fail, then update in place |
| Spawning and deleting | Queue in a command buffer, validate, apply at the phase boundary |
| Processing that needs the previous state, such as physics | Write the next state to a separate buffer, swap on success |
| Loading assets and save data | Validate in a temporary arena, copy to the persistent side on success |

The idea is to **stop failures at phase boundaries**, not to isolate
processes and copy messages. Passing large arrays around by copy is not the
design.

### Rules from the start

- Global mutable state is forbidden. Immutable constants may be global. Phase
  functions receive the data and arenas they need as parameters.
- Files and GPU resources have explicit release functions and `defer`.
- `defer f(x)` registers a call for the block it stands in and runs the calls
  in reverse order on exit. Its arguments are evaluated at exit, not at
  registration. Whether the block is left by `return`, `?`, `break` or
  `continue`, the registered calls of exactly the blocks being left run.
- When leaving a block, its registered calls run first; then, if it is the
  block of an `arena`, that arena ends. A stop runs no registered call
  (v0.0.4, 7.12).
- Memory the GPU is still reading is not reused until completion is
  confirmed.

`return`, `break`, `continue` and `?` cannot appear inside `defer`, because
they would override an early return or error propagation already in
progress. Since v0.0.6, a resource that a `defer` names
cannot be moved by anything after it in the block; the `defer` itself may move
it, when the block is left (26.6).

A variable read by `defer` must be initialized at the point of registration.

### Frame-time jitter

Even without a GC, reallocation, page faults and lock contention cause
variation. Frame memory is allocated up front and reused. Since v0.0.7 the
mark `@noalloc` before a function forbids taking memory from the system or an
arena, in it and in everything it calls. For a C function the mark is a promise
that nothing checks, and the guarantee for its callers holds only if it is kept.
Not counted are the stack and what the runtime, the C library and the operating
system need for `print`, `clock_ns`, a stop, `--record` and `--replay` (29.2 to
29.5).

## Handles and pools

Relationships that span frames are stored as handles and validated by the
pool on every use.

```text
struct Handle[T] {
    pool: u32
    index: u32
    generation: u32
}
```

A handle is a pool id, index and generation, 32 bits each, 12 bytes in
total. The pool id prevents silently returning an element of a different pool
of the same type (for example idle enemies and active enemies). Compressing to
8 bytes will be considered after measurement. Pool ids are issued by an
internal runtime counter and never reused; this counter is the one exception
to the ban on global mutable state.

Pool ids start at 1, and 0 is always invalid. An all-zero handle always fails
to resolve, so types containing handles can be zero-initialized. For the same
reason, the "none" case of `Option` uses tag 0.

Running out of pool ids stops the program instead of wrapping.

Elements are accessed in exactly three ways. No function returns a
reference.

| Use | Written as | Meaning |
| --- | --- | --- |
| Read | `get(pool, h)` | Returns a copy as `Option[T]`. Changing it does not change the pool |
| Write back | `set(mut pool, h, value)` | Replaces the element and gives the old one as `Option[T]`; `None` for a stale handle |
| Bulk processing | Iterate the rows directly | No generation check |

```text
var enemy = ok_or(get(enemies, h), GameError.EnemyNotFound)?
enemy.hp -= 10
let old = ok_or(set(mut enemies, h, enemy), GameError.EnemyNotFound)?
```

`get` counts as an explicit copy, so it works for elements containing
fixed-size arrays. `set` gives the element it replaced as `Option[T]`, `None`
for a stale handle (the syntax of v0.0.4).

A stale handle is a normal event, not a rule violation, and does not stop
the program. This approach has two costs: changing one field copies the whole
element twice, and if the same element changes through another path after
being read, the write-back overwrites it. The latter does not corrupt memory,
but it is a hard-to-find logic bug.

`with_mut`, which borrows an element exclusively for a block, is not in the
first versions. The decision is made after the v0.0.4 sample: it is added if
handle-based updates exceed 5% of frame time, or if a single overwrite
accident occurs (numbers are provisional). If added, it validates the handle
at the start, forbids deletion and relocation in the same pool inside the
block, and the borrow cannot leave the block.

Bulk processing passes the pool's rows directly to a function that takes a
slice. As with fixed-size arrays, the borrow lasts for the call, and `set` or
deletion on the same pool is rejected during it by the exclusivity rules.
Heavy work such as particle updates and collision uses this path, with no
copies.

```text
fn update_all(enemies: mut []Enemy, dt: f32) {
    for i in 0..enemies.len {
        enemies[i].x += enemies[i].vx * dt
    }
}

update_all(mut enemy_pool.rows, dt)
```

| Problem | Approach |
| --- | --- |
| Reusing a slot after deletion | Check the in-use flag and the generation |
| Generation wrap-around | A slot that reaches the maximum is retired, never reused. With 32 bits, reusing one slot 60 times a second takes about two years |
| Deleting while iterating | The recommended way is a command buffer, applied at the phase boundary. A range `for` whose end reads `p.rows.len` rejects, in its whole body, `insert` and `remove` on `p` and passing `p` or a place that contains it as `mut`. A loop of another shape may still remove: it then skips an element or stops at a checked index, never unsafely (`syntax-v0.0.4-rules.md`) |
| Holes left by deletion | Separate the slot table from the data; fill the hole with the last element |
| Changing iteration order | Where reproducibility matters, order is explicit |
| Another pool of the same type | Compare the pool id. A destroyed and recreated pool never revives an old id |

When the last element is moved, every column, the row-to-slot reverse index,
and the slot table entry of the moved element are updated.

### Skipping generation checks

If deletion only happens at phase boundaries, a row index validated once in a
phase can be reused within it. This is left as room for the compiler to skip
checks. Checks happen every time at first; work on this starts only if
measurement shows a problem. A candidate form is `resolve(pool, h)` returning
a row index, constrained like a view type because a row index can point to a
different element after a deletion.

### Parent and child

Hierarchies are expressed with a handle to the parent. What happens to
children when the parent is deleted (cascade or orphan) is decided by writing
a sample in the version that introduces pools and command buffers.
Self-references and cyclic parents are included in the tests.

## Structure of arrays

Before adding dedicated syntax, structure-of-arrays layouts are tried with
several plain arrays, measuring both a pass that uses only position and
velocity and a pass that uses every field.

```text
var particles: soa [100000]Particle = zeroed()

for i in 0..particles.len {
    particles[i].x += particles[i].vx * dt
}
```

Indexing in an SoA array looks the same as in a normal array,
`particles[i].x`. Changing the layout changes types, not the way an element is
written, and there is still only one way to write it.

Passing a whole SoA element by `ref` or `mut` is not allowed at first: its
fields live in separate arrays, which would need a temporary copy and a
write-back. The forms, and the result of the trial, are in
[`syntax-v0.0.5.md`](syntax-v0.0.5.md).

## Saving and converting state

Data contains no pointers, so values can be written out as bytes and read
back. Handles are integers too, and after reading back, the generation check
applies when they are used; but restoring the state of a pool itself (its
slot generations and pool id) could revive stale handles, so that part needs
its own design (level 1 below). Levels 1 and 2 are not in v0.0.4 (1.2).
There are three levels:

| Level | Use | Method | Language addition |
| --- | --- | --- | --- |
| 1 | Rollback, replay, save states (same executable) | Copy pools and arenas wholesale into a region of the same capacity. Waits for its own design: copying or restoring slot generations and pool ids could let the old handle of a removed element find a new one, which is why copying a whole pool is not in v0.0.4 (#421) | Built-in duplicate operation |
| 2 | Networking, save data between the same version | Built-ins that turn values into bytes. Byte order and field order are fixed by the spec; reading back validates and returns `Result` | `to_bytes` and `from_bytes` |
| 3 | Save data across versions, editor property panels | A compiler command emits per-type read/write functions as ordinary source code | None (a tool) |

Level 3 is not a language feature so that generated code stays readable and
the usual checks and errors still apply. A compile-time facility that walks
types to build code would be used like macros, so Chidoli does not have one.
