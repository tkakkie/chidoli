# 5. Types

**5.1** Primitive types:

| Type | Values |
| --- | --- |
| `i8` `i16` `i32` `i64` | Two's complement signed integers of 8, 16, 32, 64 bits |
| `u8` `u16` `u32` `u64` | Unsigned integers of 8, 16, 32, 64 bits |
| `f32` `f64` | IEEE 754 binary32 and binary64 |
| `bool` | `true`, `false` |

**5.2** A struct declares named fields, at least one. A struct with no fields
is error **E4013**. Field names within a struct must be distinct (**E3002**).
A field with E3002 is not a field of the struct: its type is still
checked, but it takes no part in anything about the struct, which sees
only the fields without E3002: containment (5.4), size and layout (5.5),
explicit copies (5.7), whether it is a pool struct (5.9), literals (6.15) and field access.

Accepted: `Point` in 8.2. Rejected: `struct Empty {}` (E4013), and (E3002,
at the second `x`):

```text
struct Duplicate {
    x: i32
    x: i32
}

fn main() {}
```

**5.3** `[N]T` is an array of `N` elements of type `T`. `N` must be a constant
expression (6.9; otherwise **E7002**) whose evaluation does not stop
(otherwise **E7001**), of integer type with a value from 0 to 2^31 − 1
(otherwise **E4010**). `[4][3]f32` is an array of 4 elements of type `[3]f32`.
A length with such an error leaves the array's size unknown (13.3), so
`[2147483648]u8` is E4010 only, not also E4012.

Accepted: `[0]i32`, `[size * 2]u8` with a global `let size: i64 = 8`.
Rejected: `[-1]i32` (E4010), `[true]i32` (E4010), `[1 / 0]i32` (E7001), `[1 / 0 == 0]i32`
(E4010 and E7001, 13.3), `[clock_ns()]i32` (E7002),
`var a: [n]i32` after `let n = 4` in the same function (E7002 at `n`, see
6.9).

**5.4** A struct or union may not contain itself, directly or through fields,
payloads, array elements and the types in `Option` and `Result`: error **E4011**. (A cycle that passes through a global constant is
E7003, see 6.10.) A handle does not contain its element (5.17), so a field
of type `Handle[Body]` or `Option[Handle[Body]]` in `Body` makes no such
cycle.

Accepted:

```text
struct Parent {
    children: [4]Child
}

struct Child {
    age: i32
}

fn main() {}
```

Rejected (E4011, at `Parent`):

```text
struct Parent {
    child: Child
}

struct Child {
    parent: Parent
}

fn main() {}
```

**5.5** Layout. Every implementation computes sizes and alignments the same
way:

| Type | Size | Alignment |
| --- | --- | --- |
| `i8` `u8` `bool` | 1 | 1 |
| `i16` `u16` | 2 | 2 |
| `i32` `u32` `f32` | 4 | 4 |
| `i64` `u64` `f64` | 8 | 8 |
| `[N]T`, N > 0 | N × size(T) | align(T) |
| `[0]T` | 1 | 1 |
| struct | see below | largest field alignment |
| `soa [N]T` | see 21.2 | see 21.2 |
| union, `Option[T]`, `Result[T, E]` | see below | the larger of 4 and the largest payload alignment |
| distinct type | as the type after `distinct` | the same |
| `Handle[T]` | 12 | 4 |
| `f32x4`, `boolx4` | 16 | 4 |
| `f32x8`, `boolx8` | 32 | 4 |

A struct's fields are placed in declaration order; each field starts at the
smallest offset at or after the end of the previous field that is a multiple
of its alignment. The struct's size is the end of its last field rounded up
to a multiple of its alignment.

A union starts with its **tag**, 4 bytes that hold the number of the case: 0 for
the first one declared, then 1, and so on. The payload of every case starts at
the smallest offset from 4 on that is a multiple of the largest payload
alignment. The union's size is that offset plus the largest payload size, or 4
if no case has a payload, rounded up to a multiple of its alignment. `Option[T]`
is laid out as a union with the cases `None` and `Some(T)`, `Result[T, E]` as one
with `Ok(T)` and `Err(E)`, in this order.

So `Option[u8]` has the size 8 and the alignment 4, and `Option[f64]` 16 and 8.

A handle is three `u32` values in this order: the pool id, the slot and the
generation (5.17). Its size and alignment do not depend on `T`.

**5.6** Size and depth limits. A value type (5.9) whose size exceeds 16 MiB (16,777,216
bytes), or whose depth exceeds 1,000, is error **E4012**. The depth of a primitive type
or a distinct type is 0, that of an array type one more than the depth of its element type, and
that of a struct, a union, an `Option` or a `Result` one more than the largest depth among the types of its fields
or payloads (1 for a union without payloads). A handle type has the depth 0 and the size 12; for lanes and masks see 28.1.
A pool struct (5.9) is checked as a value type too, with each field of a pool
type counted with the size 40, the alignment 8 and the depth 0 (5.11).
The other types have no such limit, but the element type of a slice, list or pool does, and so do the types in a map, as
value types.

The error is reported only for the innermost such type, at the anchor of 13.3: a struct
whose field type is already too large or too deep is not E4012 itself. The type an array literal gets
without an expected type (6.16) is checked too, at the literal's `[`, and so is the type that `Some` or `ok_or` gets without one (5.14), at that name, and the `Option[E]` that `get`, `set`, `remove` and `put` give, at their name. For generic functions and types see 24.6 too. Size computations must not overflow: an implementation stops
computing as soon as an intermediate size exceeds 16 MiB and reports E4012.

Accepted: `[16777216]u8`, `[4194304]f32`. Rejected (E4012): `[16777217]u8`,
and `[2][8388609]u8` (at the first `[`; the element type is small enough).

Accepted: 1,000 structs `S1` to `S1000`, where `S1` has one field of type `i32` and each
other one a field of the type before it. Rejected (E4012): with them, a struct `S1001`
with a field of type `S1000` (at its name), `[1]S1000` (at the `[`), and `let a = Some(s)` with `s: S1000` (at `Some`). A
parameter of type `ref []S1000` is accepted.

**5.7** Explicit-copy types. A value type (5.9) is an **explicit-copy type** if it is an
array type, a type parameter (24.2), a struct with a field of an explicit-copy type, or a union, `Option`
or `Result` if the payload of any of its cases has one. The type alone decides, not
the case that a value has. A handle type is never one, whatever its `T`, and no
other type is one. Copying rules
are in section 9.

**5.8** Two types are the same only if they are the same declaration (structs, unions, distinct types, resources; 23.9) with the same type arguments (24.2), have the same name
(primitives, lanes and mask types, `str`, `Arena` and the type parameters of one declaration), are both arrays with the same length and the same element
type, are both slices, both lists, both pools or both handles with the same element type, are both maps with the same key and value types, or are both `Option` or both `Result` with
the same types in the brackets. There are no implicit conversions between any two types.

**5.9** Kinds of types. The primitive types, structs other than pool structs, arrays, unions, distinct types, type parameters (24.2), lanes and mask types (28.1), `Handle[T]`, and `Option[T]` and `Result[T, E]` with value types in the brackets, are **value
types**. Slices, lists, maps and `str` are **view types**: a value of one refers to
elements stored elsewhere: in an arena (10.5), in a string literal (5.12) or, during
a call, in an array (6.20).

- `[]T` is a slice: a fixed number of elements of type `T`.
- `List[T]` is a list: a fixed capacity, and a length from 0 to that capacity.
  Its elements are the first ones, as many as its length.

- `Map[K, V]` is a map: a fixed capacity, and from 0 to that many values, each found by a key (25).
- `soa []T` is a column slice: a slice whose elements are stored by column (21.1).
- `str` is a string: a fixed number of bytes that are always valid UTF-8
  (5.12) and never change.

`Pool[T]` is a pool: a fixed capacity, and from 0 to that many elements of
type `T`, each reached by a handle (5.17). A struct with a field of a pool
type is a **pool struct**. Pools and pool structs are **managed types**:
they are never copied, assigned or returned. Each pool lives as long as the
arena it was taken from (10.10), so a pool struct, whose pools may come from
several arenas, cannot outlive any of them.

**Resource types** are `resource` declarations and `Option` and `Result` of them (26.1). They are none of the kinds above and never copied, and settle no type parameter (24.4).

`Arena` is none of these kinds: a value of it exists only as the name of an `arena`
statement (7.9) and is passed on as `mut`.

**5.10** Where a type may stand. The table is about the types other than resource types; where those may stand, 26.1 says alone:

| Position | Types allowed |
| --- | --- |
| Element of an array, slice or list; payload of a union; `T` and `E` in `Option[T]` and `Result[T, E]`; `T` in `Pool[T]` and `Handle[T]`; `V` in `Map[K, V]` (for `K` see 25.1); result of a function; global constant; parameter without a mode | Value types |
| Struct field | Value types and pools |
| After `distinct` | Primitive types |
| Parameter or result of an external function | See 27.1 |
| `let` or `var` in a function | Value types, view types and managed types |
| Parameter with `ref` | Value types, view types and managed types |
| Parameter with `mut` | Value types, slices, lists, maps, `Arena` and managed types |

Any other type written there is error **E4020**, reported at the first token of
that type. An array literal whose type is not written is checked in 6.16.

Accepted: `fn total(scores: ref []i32) -> i32 {`, `fn load(a: mut Arena) {`,
`fn heal(health: mut i32) {`, `var rows: [][3]f32 = alloc_zeroed(mut a, 8)`.
Rejected (E4020): `fn total(scores: []i32) {`, `fn f(a: ref Arena) {`,
`fn f(s: mut str) {`, `fn make() -> List[i32] {`, a struct field
`near: List[i64]`, and `var grid: [][]i32 = alloc_zeroed(mut a, 8)` at the
second `[`.

Accepted, with `World` a pool struct: `fn plan(bodies: ref Pool[Body]) {`,
`fn spawn(world: mut World) {`, a struct field `enemies: Pool[Enemy]`, a
struct field `target: Handle[Enemy]`.
Rejected (E4020): `fn f(bodies: Pool[Body]) {`, `fn make() -> Pool[Body] {`,
`var p: Pool[List[i32]] = alloc_pool(mut a, 4)` at `List`, a field
`worlds: Pool[World]` at `World`, a field `world: World`, and
`var o: Option[World]` at `World`.

**5.11** A view type and a managed type have a size of their own, used by 11.3 and 14.3
only, and for a pool struct also by 5.6 and 12.11: 16 bytes for `[]T`, `soa []T` and `str`, 24 for `List[T]`, 40 for
`Pool[T]` and `Map[K, V]`, and for a pool struct the size of 5.5 with each field of a pool
type counted with the size 40 and the alignment 8. The
elements are not part of it.

**5.12** Strings. A `str` is the value of a string literal (2.14), whose bytes exist
for the whole run of the program, or of `copy_string` (10.7), whose bytes are in an
arena. A string literal has the type `str`, whatever its expected type; it is not a place,
and not a constant expression (**E7002** in a constant context, at the
literal).

A sequence of bytes is **valid UTF-8** if it is zero or more encoded characters,
one after the other, each of one of these forms:

| Bytes | Code points |
| --- | --- |
| 00–7F | 0–7F |
| C2–DF, 80–BF | 80–7FF |
| E0, A0–BF, 80–BF | 800–FFF |
| E1–EC or EE–EF, 80–BF, 80–BF | 1000–CFFF, E000–FFFF |
| ED, 80–9F, 80–BF | D000–D7FF |
| F0, 90–BF, 80–BF, 80–BF | 10000–3FFFF |
| F1–F3, 80–BF, 80–BF, 80–BF | 40000–FFFFF |
| F4, 80–8F, 80–BF, 80–BF | 100000–10FFFF |

Accepted: `let title = "flock"`, `let size = "±".len` (which is `2`).
Rejected: `let title = "flock"` at top level (E7002), `let n: i32 = "1"`
(E4001).

**5.13** Unions. A value of a union has exactly one of its cases, and the payload
of that case if it has one. A union has at least one case (**E4013**), and the
names of its cases are distinct (**E3002**). A case with E3002 is not a case of
the union, as for a field in 5.2.

A value is written as a `case_value` (3.6): the union, `.` and the case, then, if
the case has a payload, the payload's value in parentheses. A name after the `.`
that is no case of the union is error **E4005**. A case with a
payload takes parentheses with exactly one value, and a case without one takes no
parentheses, not even empty ones; otherwise error **E4007**, a wrong shape (13.3). The payload's
value is evaluated and has the payload's type (**E4001**).

The payload is read with `match` only (7.10); unions, `Option`, `Result` and distinct types have no
fields, so `shape.radius` is E4005 (6.11). No operator applies to unions, `==` included (E4002).

Accepted, with `Shape` of 3.17: `let a = Shape.Circle(2.0)`, `let b = Shape.Nothing`.
Rejected: `Shape.Square` (E4005), `Shape.Circle`, `Shape.Circle(1.0, 2.0)` and
`Shape.Nothing()` (E4007), `Shape.Circle(true)` (E4001), `union Empty {}`
(E4013), `Text(str)` as a case (E4020).

**5.14** `Option[T]` and `Result[T, E]`. An `Option[T]` is `None` or has a `T`, a
`Result[T, E]` has a `T` or an error of type `E`. Their values are written with
predeclared names alone (2.6):

| Value | Its type |
| --- | --- |
| `Some(x)` | The expected `Option[T]`, where `x` expects `T`; without an expected type, `Option` of the type of `x` |
| `None` | The expected `Option[T]` |
| `Ok(x)` | The expected `Result[T, E]`, where `x` expects `T` |
| `Err(x)` | The expected `Result[T, E]`, where `x` expects `E` |
| `ok_or(o, e)` | The expected `Result[T, E]`, where `o` expects `Option[T]` and `e` expects `E`; without an expected type, `Result[T, E]`, where `o` has the type `Option[T]` and `e` the type `E` |

`None`, `Ok` and `Err` without an expected type are error **E4009**, and each of the
five with an expected type of another kind is error **E4001**, both at the
name and both wrong shapes (13.3). Without an expected type, an `o` whose type is
not an `Option` is E4001 at `o`; this is no wrong shape, because it needs the type
of `o`. `Some`, `Ok` and `Err` take one argument and `ok_or` two (**E4007**).
`None` is a value and not a call.

A type in the brackets is always a value type (or `T` a resource, 26.3), also when nothing writes it: if the type of `x` in
`Some(x)` or of `e` in `ok_or(o, e)`, typed without an expected type, is another
one, that is error **E4020** at `Some` or `ok_or`. A place of such a type has no E6003 (9.6) then, as in 6.16. So no slice, list or string gets into an
`Option` or a `Result`.

`ok_or(o, e)` evaluates `o`, then `e`, and gives `Ok(v)` if `o` is `Some(v)`, otherwise
`Err(e)`.

Accepted: `let a = Some(1)` (an `Option[i64]`), `let b: Option[u8] = Some(1)`,
`let c: Option[u8] = None`, `return Err(MapError.MissingNumber)` in a function with
the result `Result[i64, MapError]`.
Rejected: `let a = None` and `let a = Ok(1)` (E4009), `let a: i64 = Some(1)`
(E4001 at `Some`), `let a: Option[i64] = 1` (E4001 at `1`), `let a = None()`
(E3005), `let a: Option[i64] = Some()` (E4007), `let a = Some("x")` and
`let a = ok_or(o, "x")` with `o: Option[i64]` (E4020).

**5.15** Distinct types. `type Meters = distinct f32` makes a type with the values
of `f32`, its **base type**, that is the same as no other type. The base type is
a primitive type (5.10).

- `Meters(x)` makes a `Meters` of a value `x` with the expected type `f32`; `f32(m)`
  gives the value of a `Meters` `m` back. Both take one argument (**E4007**) and
  never stop. This holds for the base type `bool` too, so `bool(f)` is accepted if the
  base type of `f` is `bool`. A `Meters` converts to nothing else: `i32(m)` is error
  **E4014**, as in 6.14.
- The operators of 6.4 and the `wrapping_`, `checked_` and `saturating_` functions treat an operand of type `Meters` as an `f32`
  in their checks and their arithmetic, and give a `Meters` where they would give
  the type of that operand, an `Option[Meters]` where they would give an `Option` of it; comparisons give a `bool`. So `==` applies to two values of one distinct
  type with the base type `bool`, and `b << 2` has the type of `b`. The two operands of a
  pair must still have the same type (6.2), `and`, `or` and `not` take only `bool`, and a
  shift amount is never of a distinct type (E4015).
- In 6.1 to 6.3, a distinct type with a numeric base type is a numeric type. A
  literal expression can take it exactly if it can take the base type, with the
  same checks of its kind, sign and range and the same rounding; its type is the
  distinct type. With `type Count = distinct u8`, `let n: Count = 3` is accepted,
  `let n: Count = 300` is E4004, `let n: Count = -1` E4002 and `let n: Count = 1.0`
  E4001.
- Everywhere else a `Meters` is not an `f32`, nor a distinct type with an integer base type an
  integer type: not as an index (E4006), a bound of a range `for`, an argument of
  `print` (E4001), or a condition (E4003).

Accepted: `let d: Meters = 1.5`, `let e = d * 2.0` (a `Meters`), `let ok = d < e`,
`print(f32(d))`.
Rejected, with `type Pixels = distinct f32` and `p: Pixels`: `d + p` (E4001 at
`p`), `let x: f32 = d` (E4001), `Meters(p)` (E4001), `f64(d)` (E4014), `print(d)` (E4001), `wrapping_add(d, d)` and
`checked_add(d, d)` (E4001 at the first `d`, as with an `f32`),
`type Grid = distinct [4]i32` (E4020).

**5.16** Contexts of the new expressions. The table of 6.2 goes on:

| Context | How operands are typed |
| --- | --- |
| Payload of a `case_value` | Expected type is the payload's type |
| Arguments of `Some`, `Ok`, `Err` and `ok_or` | As 5.14 says |
| `Meters(x)` with a distinct type | `x` expects the base type |
| The expression after `match` and before `?` | No expected type |
| `saturating_add`/`_sub`/`_mul(a, b)` | `a` and `b` are a pair with the expected type of the whole |
| `checked_add`/`_sub`/`_mul`/`_div`/`_rem(a, b)` | `a` and `b` are a pair; with the expected type `Option[T]` of the whole, `T` is expected for both, and with an unknown one (13.3) both have an unknown expected type |
| Argument of an external function | As that of a user function (6.2, 6.20, 26.2) |

What 6.2 says about a pair in `wrapping_add` holds for these functions too.

In a constant expression (6.9) a `case_value`, `Some`, `None`, `Ok`, `Err` and
the conversions of 5.15 are allowed too, if their parts are; `ok_or` is not (E7002), and a call of `None`, with any number of arguments, is E3005 as anywhere else.
The zero value of a union, for `zeroed()` and `alloc_zeroed`, is its first
declared case, with the zero value of the payload if it has one. So the zero value of an `Option` is `None`, and that of
a `Result[T, E]` is `Ok` with the zero value of `T`. The zero value of a distinct type is that of its base type,
and that of a handle the handle whose three parts are 0 (5.17).

Accepted: `let start: Option[i64] = None`, `let unit = Meters(1.0)` and
`let item = Some(1)` at top level. Rejected there: `let r: Result[i64, i64] = ok_or(start, 1)`
(E7002 at `ok_or`).

**5.17** Pools and handles. A pool has a **pool id**, a capacity and as many
**slots** as its capacity, numbered from 0. Its elements are its **rows**, numbered
from 0 in row order; each element is held by one slot. Each slot has a
**generation**, a `u32` from 1 on. A `Handle[T]` holds a pool id, the number
of a slot and a generation (5.5). It **finds** an element of a pool when its
pool id is that of the pool, its slot is one of the pool's slots, the slot
holds an element, and its generation is that of the slot; otherwise it is
**stale** for that pool. How pool ids, slots and generations are given out is
in 10.10. No pool has the pool id 0, so the zero value of a handle, all three
parts 0, finds nothing.

A handle has no fields: `h.slot` is E4005 (6.11). Two handles of the same
type can be compared with `==` and `!=`, which compare all three parts (6.4).
`T` is a value type (5.10), so a handle may stand anywhere a value type may,
also in the type of its own element and in cycles (5.4).

Accepted, with a struct `Body` and `h: Handle[Body]`:
`let none: Handle[Body] = zeroed()`, `h == none`,
`let o: Option[Handle[Body]] = None`, and:

```text
struct Body {
    life: i64
    parent: Option[Handle[Body]]
}

fn main() {}
```

Rejected: `h.slot` (E4005), `h < none` (E4002), `h == 0` (E4001 at `0`),
`var g: Handle[List[i32]]` (E4020 at `List`).
