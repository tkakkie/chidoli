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
are avoided. The grammar is fixed formally in the v0.0.1 specification. The
forms that v0.0.2 to v0.0.7 add, and the one proposed for v0.1.0, are in [`syntax-v0.0.2.md`](syntax-v0.0.2.md),
[`syntax-v0.0.3.md`](syntax-v0.0.3.md), [`syntax-v0.0.4.md`](syntax-v0.0.4.md),
[`syntax-v0.0.5.md`](syntax-v0.0.5.md), [`syntax-v0.0.6.md`](syntax-v0.0.6.md),
[`syntax-v0.0.7.md`](syntax-v0.0.7.md) and [`syntax-v0.1.0.md`](syntax-v0.1.0.md).

The maintainer confirmed this syntax on 2026-12-13 (decision D24). The
priorities are: easy for AI to write, fix and review; easy for people to
read; one uniform way to write each thing; few implicit behaviors; mistakes
caught early by the compiler; simple parsing; knowledge of common languages
carries over.

The table states the decision for the whole language. The column "From" says
when each part becomes available. Fixing the syntax of a later feature does
not pull that feature into an earlier version.

| Item | Decision | Reason | From |
| --- | --- | --- | --- |
| Declarations | Always start with a keyword (`fn`, `struct`, `let`, `var`). Global constants are top-level `let`. No `:=`, `let mut`, `const` or `static` | Simple parsing and easy searching | v0.0.1 |
| Variables | `let` is immutable, `var` is mutable | No confusion with `=`; connects to "only `var` can be passed as `mut`" | v0.0.1 |
| Type position | `name: Type`, after the name; results as `-> Type`, omitted when there is none | Same order as `p: mut Player` | v0.0.1 |
| Type inference | Only from the initializer of `let` or `var`. Parameters and result types are always written; a declaration without an initializer writes its type | A function's first line tells how to use it | v0.0.1 |
| Arrays and slices | `[100]Player`, `[]Player` | Reads left to right | Arrays v0.0.1, slices v0.0.2 |
| Type arguments | `Option[T]`, `Result[T, E]` with square brackets; never angle brackets | `<` is ambiguous with comparison | v0.0.2 (`List`), v0.0.3 (`Option`, `Result`), v0.0.4 (`Pool`, `Handle`), v0.0.6 (generics) |
| Calls | Only `f(x)`, and `level.load(x)` for a function of the module `level`. No method syntax `x.f()`. Only `mut` and, for a resource, `move` are written at the call site: `f(mut p)`; an argument for a `ref` parameter has no mark, and `f(ref x)` is an error (E2010) | One shape for calls; what a call may change is visible | v0.0.1; modes v0.0.2, `move` v0.0.6 |
| Blocks | Braces are mandatory, even for one statement. Indentation has no meaning | No variation | v0.0.1 |
| Block layout | A non-empty block or struct body never fits on one line: a newline after `{`, each statement or field on its own line, `}` on its own line. Empty `{}` is allowed. Only `} else {` and `} else if c {` | Edits and diffs touch whole lines; one shape | v0.0.1 |
| Statement ends | Newlines only. A semicolon is an error, never optional. A line that ends with an operator or `,` continues; a statement may not start with an operator; a multi-line list puts `,` after every element | One rule decides where a statement ends | v0.0.1 |
| Loops | Only `for` (range, condition, infinite) | No separate `while` or `loop` | v0.0.1 |
| Branches | `if`, `else if`, `else`; later `match`, which must be exhaustive. No ternary and no `if` expression. `select` evaluates every argument | One way to branch | `if` v0.0.1, `match` v0.0.3 |
| Logic | `and`, `or`, `not`, short-circuiting. `&&`, `\|\|` and `!` are errors. Bitwise operators stay symbols | More readable than symbols; no `&` versus `&&` mix-ups | v0.0.1 |
| Struct literals | Every field named, in declaration order; no omission, duplicates or positional fields. May be written on one line | No ordering mistakes | v0.0.1 |
| Redeclaring a name | Forbidden: a local may not reuse a visible local, parameter, top-level or predeclared name. Sibling blocks may reuse names | A name always means one variable | v0.0.1 |
| Ranges | Only `a..b` (end excluded). No `..=` | No inclusive/exclusive pair | v0.0.1 |
| Naming | Functions, variables, constants, parameters and fields in `snake_case`, user types in `PascalCase`; violations are compile errors. Built-in names keep their spelling | The compiler enforces it, not a convention | v0.0.1 |
| Comments | Only `//` to the end of the line. `/* */` is an error | One kind of comment; a comment never changes where a statement ends | v0.0.1 |
| Conversions | Never implicit. Explicit `T(x)`, such as `f32(x)`. A literal takes its type from context, which is not a conversion | No hidden changes of value | v0.0.1 |
| Copies | Types containing arrays are copied only with `copy(x)`; a `copy` that is not needed is an error | The cost of a large copy is visible | v0.0.1 |
| Returning | `return x` is required to return a value; no implicit return of the last expression. A function without a result may end by reaching its end | One way to return | v0.0.1 |
| Formatting | One official formatter with no options (`--check` only compares); 4-space indentation; idempotent and meaning-preserving. The rules are in section 16 of the v0.0.1 specification | No per-project dialects; generated code looks like written code | Rules v0.0.1, `chidoli fmt` v0.0.2 |

### Symbols

- Kept: `?`, compound assignment such as `+=`, arithmetic, comparison and
  bitwise operators.
- Not provided: `++` and `--`, `&&` `||` `!`, `;`, `/* */`, `..=`, the
  ternary operator, shortcuts like `?.` and `??`, user-defined operators.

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
"There is no method syntax. Write `update(mut p)`." (from v0.0.2, when
argument modes exist; in v0.0.1 the help says `update(p)`). Every compile error has a
unique code and an exact location, and the specification lists the help text
for each common habit from other languages. A one-page summary for agents
lives in [`spec/v0.0.1-quick-reference.md`](../../spec/v0.0.1-quick-reference.md).

Features that add a second way to write something are considered with care,
even when they look convenient.

## Math types

`Vec2`, `Vec3` and `Vec4` are built-in types from v0.0.5, with arithmetic
operators and read-only swizzles such as `v.xyz`
([syntax of v0.0.5](syntax-v0.0.5.md)). Matrices and quaternions come later,
when a sample needs them: each needs decisions of its own, such as the order
of rows and columns and what `*` means, and making one from an angle needs
sine and cosine with the same result everywhere. There are no user-defined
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
text and bytes are specified before FFI. Every value type has its natural
alignment; an alignment chosen by the program is asked about again when a C
library needs one or a measurement shows a gain. The reproducibility guarantee
also states its scope: random numbers, iteration order, and the order in which
parallel results are applied.
