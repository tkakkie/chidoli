# 1. Scope

## 1.1 Included in v0.0.2

Everything v0.0.1 has: primitive types, functions, value structs, fixed-size
arrays, global immutable constants, `if`, `for`, `break`, `continue`,
`return`, assertions, bounds checks, initialization checks, checked integer
arithmetic, explicit `copy`, the built-ins listed in section 10, single-file
programs, and C output.

New in v0.0.2: the argument modes `ref` and `mut`, arenas, slices, lists,
strings and string literals, the official formatter (`chidoli fmt`), and
checking a program without building it (`chidoli check`).

## 1.2 Not included

The following do not exist in v0.0.2. Using a word reserved for them is error
**E1004** (examples in 2.5); other uses fail as ordinary syntax, name or type
errors.

| Feature | Comes in |
| --- | --- |
| Tagged unions, `match`, distinct types, `Option`, `Result`, `?`, `defer` | v0.0.3 |
| Checked and saturating arithmetic functions | v0.0.3 |
| FFI | v0.0.3 |
| Pools and handles | v0.0.4 |
| SoA, math types | v0.0.5 |
| Modules, imports, visibility, generics, multiple files | v0.0.6 |
| Parts of a slice (`a[1..3]`), removing one element of a list | not scheduled |
| Returning a slice, list or string from a function; slices, lists and strings in struct fields, or as elements of arrays, slices and lists | not scheduled |
| Comparing or joining strings, literals of a single byte or character | not scheduled |
| Function values and function pointer types | not scheduled |
| Equality on structs and arrays, multiple return values | not scheduled |
| Global mutable variables, method syntax, closures, macros | never |

## 1.3 Platforms

v0.0.2 supports Linux and macOS on x86-64 and AArch64, built with Clang or
GCC. On all four, bytes have 8 bits, `float` and `double` are IEEE 754
binary32 and binary64, and the type layout of section 5.5 holds. Other
platforms are out of scope.

## 1.4 Syntax of later versions

The syntax of later features is already fixed in
[`docs/design/syntax.md`](../../docs/design/syntax.md): `Option[T]` and
`Result[T, E]` with square brackets, and an exhaustive `match`. None of it is
part of v0.0.2, and a v0.0.2 implementation must not accept any of it. The
words `match`, `Option` and `Result` are reserved (2.5). `List` is the only
type with a type argument (3.15).
