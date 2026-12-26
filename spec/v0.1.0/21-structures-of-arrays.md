# 21. Structures of arrays

The syntax is in 3.22.

**21.1** Types. `soa [N]T` is a **column array**: `N` elements of type `T`,
stored as one column for each field of `T` (21.2). `soa []T` is a **column
slice**: a fixed number of such elements, stored elsewhere. `T` is a struct that
is a value type (5.9), `Vec2`, `Vec3` and `Vec4` included; any other `T` is
error **E4020**, at its first token.

A column array is a value type and a column slice a view type (5.9). What this
specification says of arrays and `[N]T` holds for column arrays too, and what it
says of slices and `[]T` for column slices too, except where this section says
otherwise. So a column array is an explicit-copy type (5.7), `.len` is an
`i64` (6.11), and an index out of bounds stops with R0201 (6.12).

`soa [N]T` and `[N]T` are different types, and so are `soa []T` and `[]T`. Two
column arrays have the same type only if they have the same length and the same
element type, two column slices only if they have the same element type (5.8).

Accepted, with `Tile` a struct and `n: i64`: `var tiles: soa [64]Tile = zeroed()`,
`var free: soa []Tile = alloc_zeroed(mut a, n)`, a struct field
`tiles: soa [64]Tile`, `fn make() -> soa [4]Tile {`, `[4]soa [8]Tile`,
`Option[soa [2]Tile]`.
Rejected (E4020): `var a: soa [4]i32 = zeroed()` (at `i32`), `soa [4][8]Tile`
(at the second `[`), `soa [4]Shape` with a union `Shape`, `soa [4]World` with a
pool struct `World`.
Rejected (E4001): `let b: [4]Tile = a` with `a: soa [4]Tile`.

**21.2** Columns. A column array has one **column** for each field that `T`
declares, in the order of the declaration. The column of a field `f: F` holds the
`f` of all elements, from element 0 on, one directly after the other. A field that
is itself a struct, a vector, a union or an array stays whole in its column.

`soa [N]T` has the size and the alignment (5.5) of a struct whose fields are `[N]F`, one for
each field `f: F` of `T`, in the same order, and the column of `f` has the offset and the size
of that field `[N]F`. The depth of `soa [N]T`
is that of `[N]T`, and 5.6 applies to it; E4012 is at the `[`.

The elements of a column slice of `n` elements, `n` above 0, have the layout of
`soa [n]T`; a column slice of no elements has none (21.6). So no two columns, and no two elements in a column, share a byte.

With

```text
struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}
```

`[3]Tile` has the size 36. `soa [3]Tile` has the size 28 and the alignment 4: the
column `kind` is at the offset 0, `height` at 4 and `links` at 16. `soa [0]Tile` has the size 3 and the alignment 1, and each of its columns the
size 1, as `[0]F` has.

Accepted, with this `Tile`: the type `soa [1864135]Tile`, whose size is exactly 16,777,216, the limit of 5.6.
Rejected (E4012, at the `[`): `soa [1864136]Tile`, and `[1864135]Tile`, which has 12 bytes for each element.

**21.3** Elements. If `ps` is a place of a column type, `ps[i]` and `ps[i].f` are
places (9.2) of the type `T` and of the type of the field `f`. The index is
evaluated and checked once, as in 6.12 and 6.18, before any column is read or
written.

- Reading or writing `ps[i].f`, or a part of it, touches only the column `f`.
- Using `ps[i]` as a value reads its field in every column. If `T` is an
  explicit-copy type, that is E6001 without `copy`, as for any other place (9.3).
- `ps[i] = e` evaluates `e` completely and then writes the field of element `i`
  in every column. So `ps[i] = copy(ps[j])`, or `ps[i] = ps[j]` if `T` is no
  explicit-copy type, stores the element `j` as it was before the statement, also
  when `i` and `j` are equal.

`ps.f` names a column as a whole, which only 21.10 allows; every other use of it is
E4005. `ps.len` is the number of elements, also if `T` has a field `len`.

Accepted, prints `7`, `2` and `7`:

```text
struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    var tiles: soa [3]Tile = zeroed()
    tiles[1].kind = 7
    tiles[1].links[0] = 2
    tiles[2] = copy(tiles[1])
    print(tiles[2].kind)
    print(tiles[2].links[0])
    let first = copy(tiles[1])
    tiles[1].kind = 0
    print(first.kind)
}
```

Rejected, in that `main`: `let t = tiles[1]` (E6001), `let k = tiles.kind` (E4005).
Stops with R0201 at the `[`: `tiles[tiles.len] = make()` with
`fn make() -> Tile`, before `make` is called (6.18).

**21.4** Borrowing. A parameter with a mode names one piece of memory (6.20).

- **An element is not one piece.** An argument for a parameter with a mode
  that is a place whose last step, parentheses aside, is an index into a column
  array or a column slice is error **E5012**, at the first token of the argument
  (after `mut` if it stands there). This does not depend on the number of fields of
  `T` or on the length. It is reported only for an argument without
  E4001, E4021 and E5003.
- **A field of an element is one piece**, and so is every part of it. `ps[i].f`,
  `ps[i].f.g` and `ps[i].f[j]` are borrowed like any other place, unless the last
  of these steps is itself an index into a column array.
- **An element that is not in a place** (6.13), such as `make()[0]` with
  `fn make() -> soa [4]Tile`, is a value, which 6.20 keeps for a `ref` parameter.

**Exclusivity.** 8.7 applies to column arrays and column slices as it stands. A
column is reached by a field step, so while `ps[i].f` is passed as `mut`:

- a place that begins with `ps[j].g`, for another field `g`, does not overlap it,
  whatever `i` and `j` are; the two lie in different columns and share no byte
  (21.2);
- `ps[j].f`, `ps[j]`, `ps` and `ps.len` do overlap it (**E5009**), whatever `i`
  and `j` are.

Accepted, with `ps` a `var` of a column type whose elements have the fields
`pos` and `vel`, both of a struct `Pair` with the field `x: f32`, with
`fn push(v: mut Pair, by: ref Pair)` and `fn nudge(x: mut f32)`:
`push(mut ps[i].pos, ps[i].vel)`, `push(mut ps[i].pos, ps[j].vel)`,
`nudge(mut ps[i].pos.x)`.
Rejected (E5009, at the `mut`): `push(mut ps[i].pos, ps[j].pos)`.
Rejected (E5012, at `ps`), with `fn stop(p: mut Particle)` and
`fn show(p: ref Particle)` for the element type `Particle`: `stop(mut ps[i])`,
`show(ps[i])`, `show((ps[i]))`.

**Escape.** A column slice is a view type, so every rule that keeps a slice from
outliving its elements holds for it. It is no result of a function, field, payload,
element or type argument (**E4020**, 5.10); it gets its value where it is declared
(**E4022**, 7.1); it is never assigned as a whole (**E5003**, 7.3) and never
copied (**E6003**, 9.6). Its elements are in an arena, which closes after every
name declared in its block has gone (7.9), or in the argument that a parameter
borrows, which lives until the call returns (6.20). So:

- a column slice is never used after its elements are gone;
- if two names that can be used at the same point refer to the same element,
  neither of them can write it: each is a `ref` parameter or a global constant;
- a value read from an element shares nothing with it, and may go anywhere.

Rejected, with `Tile` of 21.2: `fn make(a: mut Arena) -> soa []Tile {`, a struct
field `tiles: soa []Tile`, `fn f(tiles: soa []Tile) {` and `List[soa []Tile]`
(E4020, at the `soa` of the column slice); `var tiles: soa []Tile` alone (E4022);
`let other = tiles` (E6003) and `tiles = more` (E5003), with `tiles` and `more`
two `var`s of the type `soa []Tile`.

**21.5** Making and passing.

- The whole argument for a parameter `ref soa []T` or `mut soa []T` may also be a
  place of type `soa [N]T`, possibly in parentheses for `ref`. The parameter is
  then a column slice of all its elements. None of the other arguments that 6.20
  allows for `[]T` is allowed here: a place of type `[N]T` or `List[T]` and an
  array literal are E4001, and the rows of a pool or map are E4029 at `rows`, `keys` or `values`, as any
  other use of them (20.1, 25.2). A place of type `soa [N]T` or
  `soa []T` is E4001 for a parameter `ref []T` or `mut []T`; one column of it is passed as 21.10 says.
- `zeroed()` and `filled(v)`, with `v: T`, take an expected type `soa [N]T`.
- There is no literal of a column type. An array literal with such an expected
  type, empty or not, `[]` of 7.2 included, is E4001 at its `[`: a wrong shape
  (13.3), as in 6.16 for a type that is no array type, so no element is checked
  against `T`.
- `alloc_zeroed` and `alloc_filled`, with `v: T`, take an expected type `soa []T`
  (21.6). A list and a pool store whole elements one after the other, also those of a type
  `soa [N]T`, so `alloc_list` and `alloc_pool` with the expected type `soa []T` are E4001 (10.2).

Accepted, prints `4` and `2.5`:

```text
struct Cell {
    heat: f32
    kind: u8
}

fn warm(cells: mut soa []Cell, by: f32) {
    for i in 0..cells.len {
        cells[i].heat += by
    }
}

fn main() {
    var cells: soa [4]Cell = filled(Cell{heat: 1.0, kind: 3})
    warm(mut cells, 1.5)
    print(cells.len)
    print(cells[3].heat)
}
```

Rejected (E4001), in that `main`: `warm(mut plain, 1.5)` with
`var plain: [4]Cell = zeroed()`, `print(total(cells))` with `fn total(cells: ref []Cell) -> f32`,
and `let two: soa [2]Cell = [cells[0], cells[1]]` (at the `[`).

**21.6** Allocation. For an expected type `soa []T`, 10.5 holds with these two
numbers in step 2: the start is `used` rounded up to a multiple of the alignment of
`T`, and the end is the start plus the size of `soa [n]T` (21.2). The size is exact,
and 5.6 does not limit it. If `n` is 0, start and end are both `used` as it is: unlike
for `[]T`, a request for no elements takes no byte, also none for the alignment, and never stops.

Accepted, with `Tile` of 21.2: `arena a(28) {` and in it
`var tiles: soa []Tile = alloc_zeroed(mut a, 3)`. Stops with R0503 at
`alloc_zeroed`: the same with `arena a(27) {`. With `n` = 0 it needs no space, also
in an arena that is full.

**21.7** Help texts. These rows belong to the table of 13.5:

| Trigger | Code | Help |
| --- | --- | --- |
| What is E2001 by 3.22 | E2001 | `soa` stands before an array or slice type: `soa [N]T` or `soa []T`. |
| An element type after `soa [N]` or `soa []` that 21.1 does not allow | E4020 | Only an array or slice of structs that are values can be stored by column. |
| An argument that is E5012 by 21.4 | E5012 | An element of a column array or column slice is no single piece of memory. Pass the fields that are needed, `f(mut a[i].x)`, or read the element with `let` or `var`, with `copy` if its type needs it, pass that and write it back. |
| A column array or column slice of `T` for `[N]T` or `[]T`, or a `[N]T`, `[]T` or `List[T]` for `soa [N]T` or `soa []T` | E4001 | The two layouts are different types. Declare both with the same one, or copy the elements in a loop. |
| `ps.f.len`, `ps.f[i]` (21.10) | E4005 | A column is only an argument for a slice. Write `ps.len` for the length and `ps[i].f` for an element. |
| `ps.f` in any other place that is E4005 by 21.10 | E4005 | A column can only be passed: `total(ps.f)`, or `fill(mut ps.f)`. Write `ps[i].f` for one element. |
| `ps.len` as the argument for a slice, if the elements have a field `len` | E4001 | `ps.len` is the number of elements. Rename the field `len` to pass its column. |

The two rows with E4005 hold only if `f` is a field of the element type and `ps` a place of a column type. The fourth row is about values that have a type. An array literal that is E4001 by 21.5 has none, and needs no help line.

**21.8** Translation to C. This continues 14. `T` has the fields `f1: F1` to `fm: Fm`
with the C types `C1` to `Cm` that they have as fields (14.16); so a field `[2]u8` gives the column `uint8_t chdu_f1[N][2]`.

| Chidoli | C |
| --- | --- |
| `soa [N]T`, N > 0 | `typedef struct { C1 chdu_f1[N]; ... Cm chdu_fm[N]; } chd_soa_<k>;` one typedef per distinct type |
| `soa [0]T` | `typedef struct { char unused[m]; } chd_soa_<k>;` every index stops |
| `soa []T` | `typedef struct { unsigned char *p; int64_t len; } chd_cols_<k>;` one typedef per distinct element type, where `p` is the address of the first byte of the first column |

The C asserts the sizes and alignments as 14.3 says (16 and 8 for a column slice), and with
`offsetof` the offset of every column of a `soa [N]T` with N > 0 (21.2).

- **Columns of a slice.** In `int64_t`, the offset of the first column is 0, and that
  of each other one `j` is the offset of the column `j - 1` plus `len` times `sizeof` of the C type of
  the column `j - 1`, rounded up to a multiple of `_Alignof` of the C type of the column `j`. The size
  of the elements is the end of the last column, rounded up to a multiple of the alignment of `T`. Element `i` of the column `j` is
  `((Cj *)(void *)(p + offset))[i]`. The C may compute an offset once and use it again,
  because the `len` of a slice never changes. For a slice without elements no offset is computed and no column is addressed.
- **`ps[i].f`**: evaluate and check `i` as 14.5 says for `a[i]`, then use the element of the one
  column: `a.chdu_f[i]`, or as above for a slice.
- **`ps[i]` as a value**: after the check, copy each field from its column into a temporary of
  the C type of `T`. **`ps[i] = e`**: after the check, evaluate `e` into such a temporary,
  then copy each of its fields into its column. The C never makes a pointer into a column
  as if it were a whole element; a `ref` argument that is an element not in a place (21.4)
  is the address of such a temporary, as 14.14 says for other values.
- **`soa [N]T` as the argument of a parameter `soa []T`**: `{p, N}` with the address of the
  struct as `p`, or a null pointer for `N` = 0. As in 14.14, `const` is cast away where the struct is `const`.
  The parameter struct holds a column slice itself, as it holds a slice.
- **`zeroed()`** sets all bytes of the struct to zero, **`copy`** is a C assignment, and
  **`filled(v)`** evaluates `v` once into a temporary and copies each of its fields into every element of its column.
- **`alloc_zeroed`, `alloc_filled`**: check that `n` is not negative (R0501). If `n` is 0, leave `a->used` as it is and
  make `{p, 0}` with a null pointer as `p`; nothing stops (21.6). Otherwise `start` is `a->used` rounded up
  to a multiple of `_Alignof` of the C type of `T`. Stop with R0503 if `start > a->cap` or `n > a->cap - start`: every
  element takes at least one byte. Now `n` is at most 2^30, and the size of `T` is at most 2^24 (5.6), so
  the size of `soa [n]T`, computed in `int64_t` from the offsets above and rounded up to a multiple of the alignment of `T`, does not
  overflow. Stop with R0503 if it is larger than `a->cap - start`. Then set `a->used` to
  `start` plus this size, and write every column: all bytes zero, or the fields of `v` from its temporary.

The accepted and stopping examples of 21.3 to 21.6 apply to this translation.

**21.9** Loops over column slices in C. This continues 14.5. A range loop `for i in s..e` may be in the C twice if

- its body contains no other loop, and
- its body has a place `ps[i]` or `ps[i].f`, where `ps` is the name of a column slice declared outside the
  loop, and assigns nothing to `ps` itself. Each such `ps` is a **slice of the loop**.

After `s` and `e` are evaluated, the C tests once whether `s >= 0` and, for every slice of the loop, `e <= ps.len`.
If all of this holds, the **first copy** runs, which leaves out the check of `i` in `ps[i]` for the slices of the loop: there
it cannot fail. Otherwise the **second copy** runs, which has exactly the checks that 14.5 asks for: all but those that 30 proves needless. The two differ in nothing
else, so every stop comes at the same point with the same position. Making two copies does not change the list of 12.10.

Iterations are **independent** if all of these hold:

1. The loop has one slice `ps`, and the type of its elements is a **plain type**: a number type, `bool`, a vector type, a distinct type of a
   plain type, or a struct whose fields all have plain types. No other type is one.
2. The body has no call but conversions and no `break`, `continue`, `return` or `?`, and its first copy contains no check of a stop, not
   even one that can never fail.
3. The body assigns only to `ps[i]`, to places that begin with it, and to variables that it declares or places in them.
4. The body reads only the places that 3 names (so of `ps` only the element `i`), `i`, `ps.len`, global constants of a number type or `bool`, and names of a number type, `bool` or a
   vector type that are not parameters with a mode.

Only then, and only if it has at most 32 parameters, may the C have a **loop function** for the loop: a `static inline __attribute__((always_inline))` function that returns nothing and
holds the loop of the first copy. The first copy calls it, in one place and only if `s < e`, and has no loop itself.

- Its parameters are the values of `s` and `e`, the values of `ps.len` and of the names of 4 declared outside the loop, other than global constants, as far as the body reads them, and for each column that the body uses (`ps[i]` as a whole uses all of them) the address
  of its element 0 (21.8), of the type `Cj *restrict`.
- It reads and writes the elements of `ps` only through the parameters of their columns, field by field where the body uses `ps[i]` as a whole. It has no other way to them.
- Every temporary that an iteration writes is declared inside the body.
- It is inlined in every C that has it, so it has no stack report (11.8). A C without the first copy does not have it.

No two columns share a byte (21.2), so what `restrict` says is true in every program. The C has no other `restrict`, and it has no `#pragma` for a loop. It
claims nothing more about dependencies between accesses.

Accepted, may have a loop function, for `ps: mut soa []P` and `dt: f32`, where `P` has the fields `pos: Vec2` and `vel: Vec2`:

```text
for i in 0..n {
    ps[i].vel.y += dt
    ps[i].pos += ps[i].vel * dt
}
```

The second statement reads the `vel.y` that the first one wrote. With `n` greater than `ps.len` it stops with R0201 at the `[` of the first `ps[i]` evaluated for `i = ps.len`, after changing every element before it.
Accepted, but never with a loop function: the body `sum += ps[i].pos.x` for a `var sum: f32` declared before the loop (3), and the body
`ps[i].pos = ps[i - 1].pos` (2 and 4).

**21.10** Columns as arguments. If `ps` is a place of a column type whose elements have a field `f: F` other than `len`, `ps.f` names the column of `f`. It is a place rooted where
`ps` is (9.2, 6.20), with no type of its own, and is written in one way only: as the whole argument for a parameter `ref []F` or `mut []F` of a function, a built-in or an external
function (whose parameters have only the types of 27.1), possibly in parentheses for `ref`. The parameter is then a slice of the elements of the column: its length is `ps.len` when the argument is evaluated, and its element `i` is `ps[i].f`.

- **Its type.** For a parameter `ref []G` or `mut []G` with another type `G` it is E4001, at the first token of the argument (after `mut`). In step 4 of 24.4, for a parameter that is written `ref []G` or `mut []G`, and for no other, it is taken as a slice of `F` first.
- **`mut`.** For a parameter `mut []G`, 6.20 holds: `ps` is rooted in a `var` local or a `mut` parameter, otherwise E5003. A column is one piece of memory, so 21.4 never gives E5012 for it. As for any argument with a mode, `ps` must be initialized (8.1).
- **Exclusivity.** The path of `ps.f` (8.7) is the path of `ps`, an index step and the field step `f`: that of `ps[i].f`. So while it is passed as `mut`, it overlaps
  `ps`, `ps.len`, `ps[j]`, `ps[j].f` with every part of it, `ps.f` once more, and every place that contains `ps` (E5009). It overlaps no `ps[j].g` and no `ps.g` for another field `g`: they share no byte (21.2).
  A column that is passed as `ref` is a place used in the statement with the same path.
- **Escape.** The parameter is a slice like any other, and lives until the call returns. What 21.4 says of names for the same element holds for its elements too.
- **`len`.** `ps.len` is always the number of elements. So the column of a field `len` cannot be passed: `total(ps.len)` is E4001, as for any `i64`, and `mut ps.len` for a `mut` parameter E5008 alone (3.14).
- **Every other use** of `ps.f` is **E4005**, at `f`: as a value, as a target, with `.len`, a field or an index after it, as an argument for a parameter of any other kind of type, `ref soa []T` included.
  It never also gives E5003, nor E5008 for a `.len` after it. Where its expected type is unknown (13.3), as in an argument with E4021 or of a function that does not exist, it has no error of its own.
- **No column.** On a value of a column type that is no place, every name but `len` is E4005 at the name, and on any column type a name other than `len` that is no field of `T`, a swizzle included; both also where the expected type is unknown.
- **Constant contexts.** There `ps.f` is E7002 at the `.`, like any field access, and nothing above applies (6.9).

A field that is itself an array or a column array is one element of the slice. For a field `cells: soa [8]Cell` of the elements of `ps`, `ps.cells` is an argument for `ref []soa [8]Cell`, `ps[i].cells.heat` with
`heat: f32` in `Cell` one for `ref []f32`, and `ps.cells.heat` is E4005 at `cells`.

Accepted, prints `6`, `2`, `9` and `3`:

```text
struct Dot {
    x: f32
    vx: f32
}

fn total(xs: ref []f32) -> f32 {
    var sum: f32 = 0.0
    for i in 0..xs.len {
        sum += xs[i]
    }
    return sum
}

fn add(xs: mut []f32, by: ref []f32) {
    for i in 0..xs.len {
        xs[i] += by[i]
    }
}

fn step(ps: mut soa []Dot) {
    add(mut ps.x, ps.vx)
}

fn main() {
    var ps: soa [3]Dot = filled(Dot{x: 2.0, vx: 1.0})
    print(total(ps.x))
    print(ps[2].x)
    step(mut ps)
    print(total((ps.x)))
    print(ps.len)
}
```

Rejected, in that `main`: `add(mut ps.x, ps.x)` and `scale(mut ps.x, ps[0].x)` with `fn scale(xs: mut []f32, by: f32)` (E5009 at the `mut`), `add(ps.x, ps.vx)` (E4021), `count(ps.x)` with
`fn count(xs: ref []i64)` (E4001 at `ps`), `let xs = ps.x`, `print(ps.x)`, `print(ps.x.len)`, `ps.x[0] = 1.0` and `print(total(make().x))` with `fn make() -> soa [3]Dot` (E4005 at `x`), `print(total(ps.y))` (E4005 at `y`),
and `add(mut fixed.x, ps.vx)` after `let fixed = copy(ps)` (E5003 at `fixed`).
Accepted there: `store4(mut wide.x, 0, load4(wide.vx, 0))` with `var wide: soa [4]Dot = zeroed()`.

In C, after the indices in `ps` are checked (6.21), the slice is `{p, N}` for a `soa [N]T` with N > 0, where `p` is the address of element 0 of the member `chdu_f`, and `{p, len}` for a column slice with `len` above 0, where `p` is the
address of element 0 of the column (21.8), each cast to the pointer type of the slice (14.16; `const` is cast away as in 14.14). Without elements it is `{0, 0}` with a null pointer, and no offset is computed. An external function gets the two parts as from any slice (27.2).
