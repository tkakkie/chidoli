# Safety model

"Memory safe" means that every violation is either a compile error or a
defined failure, and never undefined behavior. The rules in this document are
fixed before implementation.

## Four kinds of types

| Kind | Examples | Copy | Stored in a field | Returned from a function |
| --- | --- | --- | --- | --- |
| Value types | Primitives, value structs, fixed-size arrays, `Handle` | Implicit if it contains no array, explicit (`copy`) if it does | Yes | Yes |
| View types | Slices, string views | No. Sub-slicing is also not allowed | No (not even nested, or inside `Option` or `Result`) | Not in early versions |
| Managed types | `Arena`, `Pool` | No | A `Pool` from v0.0.4 | No |
| Resource types (v0.0.6) | `resource File`, `Option[File]`, `Result[File, E]` | No, only moved | No | Yes |

There is no standalone reference type like `&T`. Borrowing is expressed by
argument modes and by local views.

Managed types are created where they are declared and never returned from a
function. In v0.0.3 the only one is `Arena`, created with its size by an
`arena` block. A function gets an arena only through a `mut` parameter, which
lets it change a value the caller has already initialized: a call never
initializes its argument (8.1 of v0.0.3). From v0.0.4 a function gets a pool,
or a struct that holds one, as `ref` or `mut`.
Structs that contain a `Pool` are allowed from v0.0.4, and such a struct is
itself a managed type: made only as the whole initializer of a declaration, by
a struct literal whose pool fields are `alloc_pool` calls, and never assigned
afterwards, as a pool is not. Neither is ever an element, a payload of a union,
`Option` or `Result`, or, for such a struct, a field (`syntax-v0.0.4-rules.md`).

View types cannot be placed in struct fields, nor in elements of arrays,
lists or pools, nor in the payload of tagged unions.

## Argument modes

| Written as | Meaning | At the call site |
| --- | --- | --- |
| `p: Player` | Copy | Nothing |
| `p: ref Player` | Read-only borrow; many may coexist | Nothing |
| `p: mut Player` | Exclusive mutable borrow | `mut` is written explicitly |
| `f: move File` | Takes a resource over (v0.0.6) | `move` before a variable; nothing before a call or a constructor |

A borrow always ends when the call returns. Fixed-size arrays, and structs,
unions, `Option` and `Result` that contain them, are never copied implicitly:
they require `ref` or an explicit `copy`. Managed types cannot be copied even
explicitly.

A resource is ended exactly once on every path that goes on; the compiler
follows each one through the function (`syntax-v0.0.6-rules.md`). A `move`
counts as a `mut` in the exclusivity rules.

There are no function values and no function pointer types. If they come, their
types include the argument modes, with no conversion between `fn(ref Player)`
and `fn(mut Player)`.

## Exclusivity rules

Because a borrow lives only for the duration of a call, checking is
completed within a single statement (8.7). One exception from v0.0.4: a range
`for` whose end reads `p.rows.len` holds the rows of pool `p` for its whole
body. There, `insert` and `remove` on `p` are errors, and so is passing `p` or a
place that contains it as `mut` to a function declared in the program; `set` on
`p`, reading and writing `p.rows[i]` and passing `mut p.rows` are not (8.8). A
range `for` whose end reads `m.keys.len` or `m.values.len` holds the rows of map
`m`: there, `put`, `remove` and `clear` on `m`, and passing `mut m` to a function
declared in the program, are errors; passing `mut m.values` is not (25.5).

Views come only from allocation, or, for the length of a call, from an argument such as an array, the
rows of a pool or a column (21.10). They can be neither copied nor sub-sliced,
so different local variables refer to different memory; two `ref` parameters
may share it. String literals are the exception: they may
share memory, which is safe because they are read-only. Only variable and field paths need to be
compared.

- The path of a `mut` argument must not overlap the path of any other
  argument in the same call. `ref` arguments may overlap each other.
- Within one statement, a path that overlaps a path passed as `mut` must not
  appear anywhere else in that statement (outer call arguments, indices, the
  left side of an assignment). Different fields of a struct do not overlap;
  indices into the same array are treated as overlapping. Example:
  `foo(list[0], clear(mut list))` is rejected.
  From v0.0.4 the one exception: in the struct literal that initializes a
  struct holding pools, the arena arguments of its `alloc_pool` calls may name
  the same arena, against each other; any other use of that arena in the
  statement is still an error.
- Different fields are allowed: `update(mut player.health, player.stats)`.
- `arr[i]` and `arr[j]` cannot be proven distinct, so they cannot both be
  passed as `mut`. Pass the whole array and the indices instead:
  `collide_pair(mut bodies, i, j)`.
- A function that processes part of an array takes the whole array and an
  index range: `sum(scores, 0, 50)`.
- A fixed-size array can be passed directly to a function that takes a
  slice; the borrow lasts for the call. A list can be passed the same way. It
  cannot be bound to a local
  variable as a slice, because two variables would then refer to the same
  memory.
- Slice parameters are written `ref []T` or `mut []T`. A bare `[]T` would
  mean a copy and is not allowed.
- A name bound with `var` can be mutated through that name; `let` cannot.
  Only `var` variables, `mut` parameters, and their fields and elements, and
  the arena an `arena` block names, can be passed as `mut`. Nothing bound by `let` or received by `ref` can be made
  mutable. A view cannot be reassigned whichever keyword binds it.
- Inside a function, a `mut` parameter can be assumed not to overlap any
  other parameter. `ref` parameters may refer to the same memory.

```text
var players: []Player = alloc_zeroed(mut frame, 100)

swap_teams(mut players, mut players)  // rejected: same variable twice
update_range(mut players, 0, 50)      // allowed: parts are passed as ranges
render(players)

fn update(world: mut World) {
    update_players(mut world.players)  // allowed: a mut parameter can be passed on as mut
}
```

Two things become impossible with this trade-off:

- Splitting one array into disjoint parts and passing them as `mut` at the
  same time. This does not matter for a single thread. Whether to add
  sub-slices will be decided together with parallel execution.
- Passing two elements of the same array as `mut` to another function. Write
  a function that takes the array and two indices, or copy both out, compute,
  and write them back.

## Preventing views from escaping an arena

```text
fn create_players() -> []Player {
    arena temp(65536) {
        var players: []Player = alloc_zeroed(mut temp, 100)
        return players  // rejected: the view outlives temp
    }
}

arena frame(65536) {
    var players: []Player = alloc_zeroed(mut frame, 100)
    initialize(mut players)
    render(players)
}
```

Allocation mutates the arena, so the call site writes `mut`. The same applies
to `set` on a pool.

1. Arenas are created only by blocks. Copying, moving and returning them is
   forbidden; they are only passed downstream with `mut`.
2. Each scope has an integer depth. A view allocated from an arena at depth D
   cannot be assigned to a variable in a scope shallower than D.
   In v0.0.2 a view gets its value in its declaration and is never assigned,
   and the arena must be visible there, so this holds without a check of its own.
3. Views derived from parameters are treated as outliving every local scope.
   The relative lifetimes of parameters are unknown, so moving a view derived
   from one parameter into another parameter is rejected.
4. An `arena` block is a statement and has no value. The return value of a
   function must be a value type or, from v0.0.6, a resource type.
5. Early arenas have fixed capacity and never relocate allocated data. Manual
   reset is not exposed.
6. Running out of capacity stops the program. If the allocation size
   computation overflows, it fails before allocating.
7. There is no allocation function that returns uninitialized memory. Slices
   come only from `alloc_zeroed` and `alloc_filled` (with an initial value);
   `alloc_list` makes an empty list, whose unused capacity cannot be read, and
   `copy_string` makes a complete string.
8. `alloc_zeroed` gives each element the value `zeroed()`. A union is then its
   first case (5.16), whose tag is 0 (5.5), with a zeroed payload if it has one.

Implementation: record the scope depth of each view, and after type checking
look for three things: views in structs, overlapping argument paths, and
assignments to outer scopes. Errors show the offending operation and how to
fix it.

## Lists and strings

There is a built-in list that elements can be appended to. Its capacity is
fixed at allocation and only its length changes. Appending beyond capacity
stops the program. Since it never relocates, it follows the same rules as
views. It is meant for this frame's collision list, command buffers and
similar.

A string is a view of UTF-8 bytes. A string literal is a read-only view valid
for the whole program. To build a string at run time, write bytes into a list
in an arena and use the built-in `copy_string` to copy them into a separate
region. The string does not share memory with the list, so later changes to
the list do not change the string. `copy_string` stops on invalid UTF-8; a
validation-only function exists for checking first. Words are represented as
(position, length) pairs.

## The cost of not returning views

Early versions cannot express "the callee builds a variable-length result in
an arena and returns it". This is common in arena-centric code, so the first
extension candidate is decided in advance: **a returned view may only derive
from the first parameter.** It adds no annotations. It is designed once a
sample must write the same code twice, or copy a result, because of the
restriction (D34).

## Static guarantees versus run-time checks

| What | Detected |
| --- | --- |
| Uninitialized reads, escaping views, conflicting mutable borrows | At compile time |
| Array bounds, integer overflow, arena and list capacity | At run time, by stopping. Kept in release builds; omitted only where proven safe |
| Stale handles | At run time, returned as `Option` |

Integer arithmetic checks for overflow by default. Wrapping, saturating and
checked arithmetic are explicit functions.

The program stops on: out-of-range addition, subtraction, multiplication and
negation; division by zero; division and remainder of the minimum value by
-1; shifts by the bit width or more; out-of-range integer conversions; and
conversion of NaN, infinity or out-of-range floating-point values to
integers. Shift amounts must be unsigned, so a negative shift cannot be
written. Floating-point division by zero does not stop; it produces infinity
or NaN as the standard says.

Stack overflow is also a defined stop. It can come from deep recursion or
large fixed-size local arrays. The generated C must never crash silently. The
v0.0.1 specification makes it deterministic: each function has a frame cost
computed from its source, calls are checked against a fixed stack budget
before the callee's frame exists, and a guard region catches anything the
estimate misses.
