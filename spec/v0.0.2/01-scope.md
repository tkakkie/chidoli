# 1. Scope

### 1.1 Included in v0.0.1

Primitive types, functions, value structs, fixed-size arrays, global
immutable constants, `if`, `for`, `break`, `continue`, `return`, assertions,
bounds checks, initialization checks, checked integer arithmetic, explicit
`copy`, the built-ins listed in section 10, single-file programs, and C
output.

### 1.2 Not included

The following do not exist in v0.0.1. Using a word reserved for them is error
**E1004** (examples in 2.5); other uses fail as ordinary syntax or name
errors.

| Feature | Comes in |
| --- | --- |
| Argument modes `ref` and `mut` | v0.0.2 |
| Slices, arenas, lists, strings and string literals | v0.0.2 |
| Tagged unions, `match`, distinct types, `Option`, `Result`, `?`, `defer` | v0.0.3 |
| Checked and saturating arithmetic functions | v0.0.3 |
| FFI | v0.0.3 |
| Pools and handles | v0.0.4 |
| SoA, math types | v0.0.5 |
| Modules, imports, visibility, generics, multiple files | v0.0.6 |
| Function values and function pointer types | not scheduled |
| Global mutable variables, method syntax, closures, macros | never |
| Equality on structs and arrays, multiple return values | not scheduled |

### 1.3 Platforms

v0.0.1 supports Linux and macOS on x86-64 and AArch64, built with Clang or
GCC. On all four, bytes have 8 bits, `float` and `double` are IEEE 754
binary32 and binary64, and the type layout of section 5.5 holds. Other
platforms are out of scope.

### 1.4 Syntax of later versions

The syntax of later features is already fixed in
[`docs/design/syntax.md`](../../docs/design/syntax.md): type arguments in square
brackets (`Option[T]`, `Result[T, E]`), slices `[]T`, argument modes written
at the call site (`f(mut p)`), and an exhaustive `match`. None of it is part
of v0.0.1. A v0.0.1 implementation must not accept any of it. The words
`ref`, `mut`, `match`, `Option` and `Result` are reserved (2.5).
