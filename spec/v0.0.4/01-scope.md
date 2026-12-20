# 1. Scope

## 1.1 Included in v0.0.3

Everything v0.0.2 has: primitive types, functions, value structs, fixed-size
arrays, global immutable constants, `if`, `for`, `break`, `continue`,
`return`, assertions, bounds checks, initialization checks, checked integer
arithmetic, explicit `copy`, the argument modes `ref` and `mut`, arenas,
slices, lists, strings, the built-ins listed in section 10, single-file
programs, the formatter (`chidoli fmt`), checking without building
(`chidoli check`), and C output.

New in v0.0.3: tagged unions and `match`, `Option[T]` and `Result[T, E]` with
`?`, distinct types, `defer`, checked and saturating arithmetic functions, C
functions that take and return only numbers and `bool`, several errors in one
report, the reuse of build results, a list of the checks that remain, and
recording and replaying a run.

## 1.2 Not included

The following do not exist in v0.0.3. Using a word reserved for them is error
**E1004** (examples in 2.5); other uses fail as ordinary syntax, name or type
errors.

| Feature | Comes in |
| --- | --- |
| Pools and handles | v0.0.4 |
| Types for the index of one array, with a range that is checked once | decided in v0.0.4 |
| SoA, math types | v0.0.5 |
| Modules, imports, visibility, generics, multiple files | v0.0.6 |
| Structs, strings and pointers as parameters or results of C functions | v0.0.6 |
| An arm of `match` for all other cases, conditions in arms, patterns inside patterns | not scheduled |
| A `Result` that carries no value on success | not scheduled |
| Parts of a slice (`a[1..3]`), removing one element of a list | not scheduled |
| Returning a slice, list or string from a function; slices, lists and strings in struct fields, or as elements of arrays, slices and lists | not scheduled |
| Comparing or joining strings, literals of a single byte or character | not scheduled |
| Function values and function pointer types | not scheduled |
| Equality on structs, arrays and unions, multiple return values | not scheduled |
| Global mutable variables, method syntax, closures, macros | never |

## 1.3 Platforms

v0.0.3 supports Linux and macOS on x86-64 and AArch64, built with Clang or
GCC. On all four, bytes have 8 bits, `float` and `double` are IEEE 754
binary32 and binary64, and the type layout of section 5.5 holds. Other
platforms are out of scope.

## 1.4 Syntax of later versions

The direction of the syntax of later features is fixed in
[`docs/design/syntax.md`](../../docs/design/syntax.md). None of it is part of
v0.0.3, and a v0.0.3 implementation must not accept any of it. `List`,
`Option` and `Result` are the only types with type arguments (3.15).
