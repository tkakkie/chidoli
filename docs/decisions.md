# Decisions

These decisions are fixed. **Agents cannot change this file.** An agent that
wants a change writes a change request in
[`inbox/change-requests/`](../inbox/change-requests/) and continues with other
work; the maintainer accepts or rejects it.

New features are adopted on the basis of real samples and measurements.
Simplicity and consistency of the specification come before adding features.

| # | Topic | Decision | Reason |
| --- | --- | --- | --- |
| D1 | Borrow keywords | No mode means copy, `ref` is a read-only borrow, `mut` is an exclusive mutable borrow. `mut` is also written at the call site | Short, and the same word at declaration and call |
| D2 | Returning views | Forbidden in v0.0.2. Later, allowed only for views derived from the first parameter, tracking origin, permission and lifetime after return | Start with the smallest rule; widen after the boids sample shows the cost |
| D3 | Locking the source array through a view | Not provided. Without view copies and sub-slices it is unnecessary | Introduced together with sub-slices, if ever |
| D4 | Structs holding managed types | From v0.0.4 a struct may contain a `Pool` and is itself a managed type: no copy, no return, created where declared, initialized via `mut` (e.g. `init_world(mut world)`). Storing an `Arena` is considered once lifetime rules settle | Without a world struct holding pools, parameter lists keep growing |
| D5 | `defer` | Evaluated at block exit, run in reverse registration order, for `return`, `break`, `continue` and `?`, before the arena is released. Not guaranteed on a stop | No captured values needed; the borrow checker treats it as statements at exit points |
| D6 | Handle size | 12 bytes: `pool`, `index`, `generation`, each `u32`. 8 bytes considered after measurement | Silently returning another pool's element is hard to find |
| D7 | Stops and recovery | Rule violations stop the process. Recoverable failures use `Option` and `Result`. Recoverable allocation and per-phase recovery come after v0.1.0, and are the top priority before going beyond games | Discarding writes needs to be designed first |
| D8 | Integer arithmetic | Plain operations stop on overflow, also in release builds, except where proven safe. Wrapping, saturating and checked operations are functions such as `wrapping_add(a, b)`, not new operators. Wrapping in v0.0.1; checked (returning `Option`) and saturating in v0.0.3 | Random numbers and hashes need wrapping early; checked needs `Option` |
| D9 | Implicit copies | Types containing fixed-size arrays require explicit `copy`. Managed types cannot be copied. No size threshold, no warnings; `check` lists copy sites and sizes | `get(pool, h)` returns a copy by design, so a size warning would fire on recommended code |
| D10 | Multiple return values | Not provided. Return a struct. Destructuring may be considered later | One way to receive results |
| D11 | Compiler | Written in Go. Hand-written lexer, recursive descent for statements, Pratt parsing for expressions. Safety checks on an own IR. Emits C, built with Clang. The C backend is isolated; LLVM only if needed. No self-hosting or native code generation for now | Leave optimization to the C compiler and focus on the checks |
| D12 | Syntax direction | Close to familiar languages, one way to write things. Declarations start with keywords; `let` immutable, `var` mutable. No method syntax, ternary, `++` or `--`. Finalized in the v0.0.1 specification | Agents fill unfamiliar syntax with familiar habits; choices make output drift |
| D13 | Functional features | Add distinct types and built-in `select`. No purity analysis before v0.0.7. No closures, higher-order helpers or `if` expressions | Take safety and data representation, not function composition |
| D14 | Criterion for adding features | Count code shapes appearing three or more times in each version's samples; consider the most frequent first. Only additions that fully replace an old form, or abstractions that remove repetition | Adding shortcuts side by side breeds dialects |
| D15 | View slicing | No view copies, no sub-slicing. Parts are passed as index ranges. Revisited with parallel execution | Different variables always mean different memory; no origin tracking or locking needed |
| D16 | Updating through handles | Start with `get` and `set`. `with_mut` decided after the v0.0.4 sample | Keeps argument modes as the only form of borrow |
| D17 | Lists and strings | Fixed-capacity, variable-length built-in list in v0.0.2. Strings are views of UTF-8 bytes | Data whose count is unknown in advance needs a place |
| D18 | FFI order | Calling C functions that take only value types moves up to v0.0.3. FFI with pointers and resources stays in v0.0.6 | Samples can be shown on screen early |
| D19 | Performance targets | Within 1.05x of C with the same checks. Against unchecked C, within 1.1x for float-heavy and 1.5x for integer-heavy code. Provisional; re-decided after measuring v0.0.1 | Separates translation quality from the price of the safety policy |
| D20 | Integer-heavy code missing targets | Checks are not removed. Prove more places check-free; if needed, add a wrapping integer type | A build mode must not change what code means; wrapping values are marked by type |
| D21 | License | MIT | Simple and widely understood; no commercial plans |
| D22 | Public content | Everything in the repository is in English. Other programming languages are not named in comparisons or benchmarks; implementation facts (Go, C, Clang, GCC) may be named | Maintainer's policy |
| D23 | Reference interpreter scope | The interpreter runs only programs the compiler accepts. It does not implement compile-time checks; compile-error tests run on the compiler only. Agreement is required on exit code, standard output and the first line of standard error | Keeps the interpreter's cost low; static checks are covered by conformance tests and fuzzing. Matches its role of catching programs that slip past the static checks |
| D24 | Syntax confirmed | The v0.0.1 syntax and the syntax direction of later versions are confirmed as written in `docs/design/syntax.md` and the v0.0.1 specification revision 4: keyword declarations, `name: Type`, `[N]T`, `Option[T]`, `f(x)` only, mandatory braces with multi-line non-empty blocks, `for` only, `if`/`else if`/`else` and a later exhaustive `match`, `and`/`or`/`not`, full struct literals, no shadowing, enforced naming, no semicolons, `++`, block comments or implicit conversions, explicit `copy` and `return`. An option-free formatter with 4-space indentation arrives first in v0.0.2 | Priorities: easy for AI to write, fix and review; readable; uniform; few implicit behaviors; early errors; simple parsing; familiar |
