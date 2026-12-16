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
explicit copies (5.7), literals (6.15) and field access.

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

**5.4** A struct may not contain itself, directly or through arrays or other
structs: error **E4011**. (A cycle that passes through a global constant is
E7003, see 6.10.)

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

A struct's fields are placed in declaration order; each field starts at the
smallest offset at or after the end of the previous field that is a multiple
of its alignment. The struct's size is the end of its last field rounded up
to a multiple of its alignment.

**5.6** Size and depth limits. A value type (5.9) whose size exceeds 16 MiB (16,777,216
bytes), or whose depth exceeds 1,000, is error **E4012**. The depth of a primitive type
is 0, that of an array type one more than the depth of its element type, and
that of a struct one more than the largest depth among the types of its fields.
The other types have no such limit, but the element type of a slice or list does, as a
value type.

The error is reported only for the innermost such type, at the anchor of 13.3: a struct
whose field type is already too large or too deep is not E4012 itself. The type an array literal gets
without an expected type (6.16) is checked too, at the literal's `[`. Size computations must not overflow: an implementation stops
computing as soon as an intermediate size exceeds 16 MiB and reports E4012.

Accepted: `[16777216]u8`, `[4194304]f32`. Rejected (E4012): `[16777217]u8`,
and `[2][8388609]u8` (at the first `[`; the element type is small enough).

Accepted: 1,000 structs `S1` to `S1000`, where `S1` has one field of type `i32` and each
other one a field of the type before it. Rejected (E4012): with them, a struct `S1001`
with a field of type `S1000` (at its name), and `[1]S1000` (at the `[`). A
parameter of type `ref []S1000` is accepted.

**5.7** Explicit-copy types. A type is an **explicit-copy type** if it is an
array type, or a struct with a field of an explicit-copy type. Copying rules
are in section 9.

**5.8** Two types are the same only if they have the same name (structs,
primitives, `str` and `Arena`), are both arrays with the same length and the same element
type, or are both slices or both lists with the same element type. There are no implicit conversions between any two types.

**5.9** Kinds of types. The primitive types, structs and arrays are **value
types**. Slices, lists and `str` are **view types**: a value of one refers to
elements stored elsewhere: in an arena (10.5), in a string literal (5.12) or, during
a call, in an array (6.20).

- `[]T` is a slice: a fixed number of elements of type `T`.
- `List[T]` is a list: a fixed capacity, and a length from 0 to that capacity.
  Its elements are the first ones, as many as its length.

- `str` is a string: a fixed number of bytes that are always valid UTF-8
  (5.12) and never change.

`Arena` is neither kind: a value of it exists only as the name of an `arena`
statement (7.9) and is passed on as `mut`.

**5.10** Where a type may stand:

| Position | Types allowed |
| --- | --- |
| Element of an array, slice or list; struct field; result of a function; global constant; parameter without a mode | Value types |
| `let` or `var` in a function | Value types and view types |
| Parameter with `ref` | Value types and view types |
| Parameter with `mut` | Value types, slices, lists and `Arena` |

Any other type written there is error **E4020**, reported at the first token of
that type. An array literal whose type is not written is checked in 6.16.

Accepted: `fn total(scores: ref []i32) -> i32 {`, `fn load(a: mut Arena) {`,
`fn heal(health: mut i32) {`, `var rows: [][3]f32 = alloc_zeroed(mut a, 8)`.
Rejected (E4020): `fn total(scores: []i32) {`, `fn f(a: ref Arena) {`,
`fn f(s: mut str) {`, `fn make() -> List[i32] {`, a struct field
`near: List[i64]`, and `var grid: [][]i32 = alloc_zeroed(mut a, 8)` at the
second `[`.

**5.11** A view type has a size of its own, used
by 11.3 only: 16 bytes for `[]T` and `str`, 24 for `List[T]`. The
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
