# 1. Scope

## 1.1 Included in v0.1.0

Everything v0.0.7 has: primitive types, functions, value structs, fixed-size
arrays, global immutable constants, `if`, `for`, `break`, `continue`,
`return`, assertions, bounds checks, initialization checks, checked integer
arithmetic, explicit `copy`, the argument modes `ref` and `mut`, arenas,
slices, lists, strings, tagged unions and `match`, `Option[T]` and
`Result[T, E]` with `?`, distinct types, `defer`, pools of elements reached
through generational handles, checked and saturating arithmetic functions, C functions that take and return numbers and
`bool`, the built-ins listed in section 10, several
errors in one report, the reuse of build results, a list of the checks that
remain, recording and replaying a run, the formatter (`chidoli fmt`),
checking without building (`chidoli check`), C output, arrays and slices of
structs that are stored as one column for each field (`soa [N]T`, `soa []T`),
the vector types `Vec2`, `Vec3` and `Vec4` with operators and swizzles, the
built-ins `dot`, `cross` and `sqrt`, a list of the layout of types
(`chidoli check --layout`), programs of several files, with imports and visibility, generic
functions, structs and unions, the map `Map[K, V]`, resource types, whose values
are ended exactly once, and the argument mode `move`, C functions that take
pointers, a list of their declarations in C (`chidoli check --c-header`), lanes of 4 or 8
`f32` that are computed together, their masks, and
loads and stores between them and slices, one column of a column array as the
argument for a slice, the mark `@noalloc` for functions that take no memory,
and checks that the compiler proves needless (30).

New in v0.1.0: byte literals, such as `'#'` for the `u8` 35 (31).

## 1.2 Not included

The following do not exist in v0.1.0. Using a word reserved for them is error
**E1004** (examples in 2.5); other uses fail as ordinary syntax, name or type
errors.

| Feature | Comes in |
| --- | --- |
| Types for the index of one array, with a range that is checked once | reconsidered when a sample passes indices of fixed-size arrays between functions |
| Copying a whole pool, borrowing one element of a pool for a block, growing a pool, skipping the checks of handles within a phase | not scheduled |
| Built-ins that turn values into bytes | with the first sample that saves data |
| Pools and lists stored by column, a column in a variable, passing a whole element of such an array as `ref` or `mut` | not scheduled |
| Matrices, quaternions, vectors of other types than `f32`, sine and cosine | not scheduled |
| An alignment that the program chooses | reconsidered when a C library needs one or a measurement shows a gain |
| Lanes of integers and of `f64`, loads with a mask, swapping lanes | reconsidered when a sample needs them |
| Modules in other directories, packages, the import of single names, a second name for a module | not scheduled |
| Constraints on type parameters | reconsidered when a sample needs them |
| Values as type parameters, type arguments at a call | not scheduled |
| Resources in structs, unions, arrays, slices, lists, pools and maps | not scheduled |
| Structs by value, unions, callbacks and pointers inside structs in C functions | not scheduled |
| An arm of `match` for all other cases, conditions in arms, patterns inside patterns | not scheduled |
| A `Result` that carries no value on success | not scheduled |
| Parts of a slice (`a[1..3]`), removing one element of a list | not scheduled |
| Returning a slice, list, map, string, pool or pool struct from a function; slices, lists, maps, strings and pool structs in struct fields; any of these and pools as elements of arrays, slices, lists, maps and pools (5.10) | not scheduled |
| Comparing or joining strings, a type for characters | not scheduled |
| Function values and function pointer types | not scheduled |
| Equality on structs, arrays and unions, multiple return values | not scheduled |
| Global mutable variables, method syntax, closures, macros | never |

## 1.3 Platforms

v0.1.0 supports Linux and macOS on x86-64 and AArch64, built with Clang or
GCC. On all four, bytes have 8 bits, `float` and `double` are IEEE 754
binary32 and binary64, and the type layout of section 5.5 holds. Other
platforms are out of scope.

## 1.4 Syntax of later versions

The direction of the syntax of later features is fixed in
[`docs/design/syntax.md`](../../docs/design/syntax.md). None of it is part of
v0.1.0, and a v0.1.0 implementation must not accept any of it.
