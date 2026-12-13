# Syntax and style

## One way to write it

There are never two ways to write the same meaning. This applies to
**synonyms**, not to **abstractions**.

| Kind | What it is | Examples | Treatment |
| --- | --- | --- | --- |
| Synonym | Another way to write the same thing | `while`, ternary operator, `++`, method syntax | Not provided |
| Abstraction | Without it, the same code must be repeated | `?`, generics, `match` | Provided |

Verbosity is judged by whether it tells the reader something. The `mut` at
the call site, an explicit `copy`, and handling a stale handle all carry
information. Repeating the same code for different types carries none and
hides the one line that differs.

After each version's samples are written, code shapes that appear three or
more times are counted. Features are considered in order of frequency, and
only additions that fully replace an old way of writing, or abstractions
that remove repetition, are accepted. In v0.0.4 the first thing counted is
the handle update pattern (`get`, change, `set`).

## Syntax

The syntax stays close to familiar languages, so that a line can be
understood by reading only the lines near it. When an AI meets unfamiliar
syntax, it fills the gap with the habits of familiar languages, so new symbols
are avoided. The grammar is fixed formally in the v0.0.1 specification.

| Item | Decision | Reason |
| --- | --- | --- |
| Declarations | Always start with a keyword (`fn`, `struct`, `let`, `var`) | Simple parsing and easy searching |
| Variables | `let` is immutable, `var` is mutable. No `:=` | No confusion with `=`; connects to "only `var` can be passed as `mut`" |
| Type position | `name: Type`, after the name | Same order as `p: mut Player` |
| Type inference | Only from the right side of `let x = expr`. Parameters and return types are always written | A function's first line tells how to use it |
| Arrays and slices | `[100]Player`, `[]Player` | Reads left to right |
| Type arguments | `Option[T]` with square brackets | `<` is ambiguous with comparison |
| Calls | Only `f(x)`. No method syntax `x.f()` | One shape for calls |
| Blocks | Braces are mandatory, even for one statement | No variation |
| Loops | Only `for` (range, condition, infinite) | No separate `while` or `loop` |
| Branches | Only `if` and `match`. No ternary | `match` must be exhaustive |
| Logic | `and`, `or`, `not` | More readable than symbols; no `&` versus `&&` mix-ups |
| Struct literals | Field names are mandatory | No ordering mistakes |
| Redeclaring a name | Forbidden | A name always means one variable |
| Ranges | Only `0..n` (end excluded) | No inclusive/exclusive pair |
| Naming | Functions and variables in `snake_case`, types in `PascalCase`; violations are compile errors | The compiler enforces it, not a convention |

### Symbols

- Kept: `?`, compound assignment such as `+=`, arithmetic, comparison and
  bitwise operators.
- Not provided: `++` and `--`, the ternary operator, shortcuts like `?.` and
  `??`, user-defined operators.

## Ideas taken from functional programming

Safety and data representation are taken; ways of composing functions are
not. Besides `Option`, `Result`, tagged unions, exhaustive `match` and
immutable-by-default `let`, there are two more:

| Feature | Description |
| --- | --- |
| Distinct types | Same representation, different type. Mixing up units or ids is a compile error, with no run-time cost |
| Value selection | Built-in `select(cond, a, b)` chooses a value without making `if` an expression |

```text
type Meters = distinct f32
type Pixels = distinct f32

let speed = select(boosted, 10.0, 4.0)
```

Like any function, `select` evaluates all arguments before choosing.
`select(i < arr.len, arr[i], 0)` evaluates `arr[i]` even when the condition
is false, and stops. Use `if` to evaluate only one side.

Detecting pure functions and optimizing based on purity is not done before
v0.0.7: a function that prints, reads the clock or may stop cannot be elided
even if it has no `mut` parameters.

`match` only branches on the tag and names the payload. There are no nested
or guarded patterns. Since `let` can be assigned exactly once, assigning in
both branches also selects a value.

Not provided:

| Feature | Why |
| --- | --- |
| Closures | Captured borrows escape the function and reopen the hole that was closed to avoid lifetime annotations |
| Higher-order helpers such as `map` and `filter` | A second way to write `for`, and they allocate intermediate arrays implicitly |
| `if` as an expression, implicit return of the last expression | A second way to write `return` |
| Persistent immutable data structures | The opposite of updating in place for cache efficiency |
| Macros, compile-time type walking that builds code | Each project grows its own dialect and code stops meaning what it says. This is about keeping one way to write code, not about safety |

How constraints on generic type parameters (such as "numeric only") are
written is decided after the v0.0.6 samples.

## Error messages

Errors say how to fix the code. Agents bring habits from other languages and
write `p.update()` or `&mut p`, so the compiler answers with, for example,
"There is no method syntax. Write `update(mut p)`."

## Math types

`Vec2`, `Vec3`, `Vec4`, matrices and quaternions are built-in types with
arithmetic operators and swizzles such as `v.xyz`. There are no user-defined
operators.

## Features that stay

Paired with the list of removed features, the list of kept ones is fixed too:

- Function pointers (capturing no environment). Closed sets are tagged
  unions; open extension points such as plugins are tables of function
  pointers. A function pointer always points to a valid function; wrap it in
  `Option` to allow none.
- Module visibility, public or private.
- One kind of marker for the FFI boundary, the only place that leaves the
  safety checks.
- `defer`.
- An official formatter with no options, and the commands `fmt`, `build`,
  `run`, `test`, `check` and `bench`.

## Preparing for parallelism

There is no hurry for dedicated read/write declarations. With global mutable
state forbidden and phase functions receiving data through `ref` and `mut`
parameters, argument modes already are read/write declarations. Parallel
execution can be added later as "run phases whose `mut` sets do not overlap
at the same time".

Two phases that touch the same data run concurrently only if both use `ref`.
Code that touches external state through FFI or function pointers is excluded
from automatic parallelization, since argument modes cannot describe its
effects.

## Before talking to the outside world

Floating-point reproducibility, alignment, and the distinction between UTF-8
text and bytes are specified before FFI. The reproducibility guarantee also
states its scope: random numbers, iteration order, and the order in which
parallel results are applied.
