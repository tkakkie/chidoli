# Roadmap and verification plan

## Versions

Features whose safety cannot yet be checked are not released in that version.

| Version | Contents | Done when |
| --- | --- | --- |
| v0.0.1 | Primitive types, functions, value structs, fixed-size arrays, branches, loops, assertions, bounds checks, initialization checks, checked integer arithmetic, copy rules, built-in print / timing / `select`, C output | A particle update over a fixed-size array runs inside one function; out-of-bounds access and uninitialized reads are prevented |
| v0.0.2 | The official formatter `chidoli fmt` (first), slices, arenas, fixed-capacity lists (`List[T]`, the first built-in type argument), string views, argument modes, exclusivity checks, depth checks, the commands `fmt --check` and `check` | Escaping temporaries and conflicting mutable borrows are rejected |
| v0.0.3 | Tagged unions, `match`, distinct types, built-in `Option` / `Result`, `?`, `defer`, checked and saturating arithmetic, minimal FFI (calling C functions that take only value types), and the [additions](additions-v0.0.3.md): several errors at once, reuse of builds, a list of checks, record and replay | Statements after a failing `?` do not run; missing `match` cases and mixed-up distinct types are rejected; a sample can draw to the screen |
| v0.0.4 | Pools, handles, `get` and `set`, free lists, command buffers. [Checked index types](additions-v0.0.3.md#3-checked-index-types) are not included: they wait for a sample that passes indices of fixed-size arrays between functions, and the SoA of v0.0.5 is the next candidate (#276) | Old handles become stale after slot reuse; deleting parents and children can be written safely |
| v0.0.5 | Structures of arrays (`soa [N]T`, `soa []T`), the vectors `Vec2`, `Vec3` and `Vec4` with `dot`, `cross` and `sqrt`, layout control by the order of fields, `soa` and `check --layout` ([syntax](syntax-v0.0.5.md)). Not included: an alignment chosen by the program (see v0.0.7); matrices and quaternions, which come when a sample needs them; SoA lists; SoA pools, since no sample or benchmark shows yet what they would gain, asked again when one does; checked index types, since the sample has no place where indices of fixed-size arrays pass between functions and could be mixed up, asked again when a sample has such a place (#276, #584, #661) | The same computation can be compared in AoS and SoA |
| v0.0.6 | Modules, generics, `Map[K, V]`, FFI with pointers and resources, resource types and moves ([syntax](syntax-v0.0.6.md)). The cost of calling small functions is looked at too, together with rule 14.7 and the safety of the stack (#659); without a sound argument for that safety nothing changes, and #659 is closed with the reason | One implementation is reused across pools of different types; use-after-free and double free are rejected |
| v0.0.7 | SIMD with lanes of `f32`, columns of a `soa` as arguments, optimization (#112), `@noalloc` ([syntax](syntax-v0.0.7.md)). Not included: lanes of `f64` and of integers, which wait until a sample needs them, those of integers also for an answer to overflow; an alignment chosen by the program, asked again when a C library needs one or a measurement shows a gain; a function in which a remaining check is an error, which waits for checked index types (#276) | Unintended allocation during an update is detected |
| v0.1.0 | A small 2D game or simulation | Spawn, delete, update and draw work end to end |

Reasons for the order:

- `Option` and `Result` come before handles, which need them to report a
  failed lookup.
- Moves wait for the same version as FFI. While arenas free in bulk, every
  value type can be copied; moves are needed only once files and GPU
  resources appear.
- Built-in `Result`, slices and `Handle` are represented with type arguments
  inside the type checker from the start, so nothing is rebuilt when generics
  arrive.

v0.0.6 is split internally and verified in the order modules, generics,
resource types and moves, FFI. A fixed-capacity built-in map comes with them.

`List[T]` takes its type argument in v0.0.2 (D27). This moves no other type argument: `Option` and
`Result` stay in v0.0.3 and generics in v0.0.6.

The formatter comes first in v0.0.2 so that agents write in one layout as
early as possible; its rules are already fixed in the v0.0.1 specification,
so v0.0.1 samples and tests use them before the tool exists.

Whole-pool duplication is not in v0.0.4: it waits for a design that keeps a
removed element's old handle from finding a new element, planned no later than
the version that needs rollback or save states. Value-to-bytes built-ins come
around
v0.1.0, and generated read/write functions when cross-version data is needed.
After v0.1.0, samples move to non-game subjects such as order matching and
audio effects.

### Samples per version

| Version | Sample | Notes |
| --- | --- | --- |
| v0.0.1 | Particle simulation | Output and timing are compiler built-ins |
| v0.0.2 | Flocking (boids) | Measures how inconvenient the no-view-return and no-double-`mut` rules are |
| v0.0.3 | Parsing a map definition from an embedded string | File reading comes after FFI, so input is embedded |
| v0.0.4 | Spawning and deleting objects | Includes deleting parents and children |
| v0.0.5 | AoS versus SoA performance | Same computation in both layouts |
| v0.0.6 | Loading a level from a file | Three modules; one generic function removes rows from two pools |
| v0.0.7 | Particles in columns among round obstacles | An update marked `@noalloc`; a search, a count and a sum, each with lanes and without |
| v0.1.0 | Top-down 2D action game | Drawing goes through v0.0.3's minimal FFI |

## Compiler architecture

The compiler is written in Go. Lexing is hand-written; statements use
recursive descent and expressions use Pratt parsing. After name resolution
and type checking, initialization and borrows are checked on the syntax tree,
with a table of facts beside it (D11). There is no separate intermediate
representation for now:

- Whether one is needed is judged again before moves are implemented in v0.0.6.
- One may be proposed earlier if a concrete need is confirmed, such as safety
  checks that grow complicated or repeat work.
- The design must not prevent introducing a separate representation or an LLVM
  backend later.

The first backend emits C and builds it with Clang. To avoid undefined
behavior on the C side, argument evaluation order is fixed with temporaries,
and tests confirm that integer arithmetic, bounds, aliasing and alignment
behave as the language specifies. Emitting LLVM IR directly is considered
only when needed.

Integer arithmetic is emitted with Clang's checked builtins such as
`__builtin_add_overflow`. Emitting a plain `a + b` and checking afterwards
lets the optimizer delete the check. Clang always gets
`-fwrapv -fno-strict-aliasing`. In tests the undefined behavior sanitizer
(UBSan) is enabled while running the conformance suite.

Because the compiler is written by agents, three extra checks are added:

- A linter for non-exhaustive switches runs in CI. Go does not reject a
  switch that misses a newly added node kind, so every switch must stop on an
  unexpected kind.
- The generated C is built with both Clang and GCC and the results compared.
  A difference signals undefined behavior.
- A reference interpreter written only from the specification runs the same
  programs, and its results are compared with the compiler's.

To match the interpreter, fused multiply-add contraction is disabled
(`-ffp-contract=off`). A stop flushes output and exits with a fixed exit
code. The sanitizer uses a different exit code, so it is distinguishable from
a rule-violation stop.

The generated C carries `#line` directives for the original source, so
existing debuggers and profilers work at source locations.

## Conformance tests

Rules are pinned by pass/fail tests, written before the compiler. A few
examples of what they cover:

| Version | Case | Expected |
| --- | --- | --- |
| v0.0.1 | Read a value after a branch that initialized it on one side only | Compile error |
| v0.0.1 | Assign twice to a `let` | Compile error |
| v0.0.1 | Index 0 of a zero-length array | Stop before the access |
| v0.0.1 | Add 1 to the maximum integer at run time | Stop |
| v0.0.1 | Divide the minimum signed integer by -1 | Stop before the operation |
| v0.0.1 | Implicitly copy a struct containing a fixed-size array | Compile error |
| v0.0.1 | Copy the same struct with `copy` | Success |
| v0.0.1 | Write method syntax `p.update()` | Compile error with a fix suggestion |
| v0.0.1 | Use a function name that breaks the naming rule | Compile error |
| v0.0.1 | Write `;`, `&&`, `++`, `/* */` or `while` | Compile error with a fix suggestion |
| v0.0.1 | Write a non-empty block on one line, or `else` on a new line | Compile error |
| v0.0.1 | Break an expression before an operator, or end a multi-line list without `,` | Compile error |
| v0.0.1 | Write a value as the last line instead of `return` | Compile error |
| v0.0.2 | Update an array with `mut`, then render it with `ref` | Success |
| v0.0.2 | Pass two arrays allocated separately from one arena as `mut` together | Success |
| v0.0.2 | Return a local arena's slice, or assign it to an outer variable | Compile error |
| v0.0.2 | Store a slice in a struct field | Compile error |
| v0.0.2 | Pass the same variable as `mut` and `ref` | Compile error |
| v0.0.2 | Pass `arr[i]` and `arr[j]` as `mut` together | Compile error |
| v0.0.2 | Copy a view to another variable, or take a sub-slice | Compile error suggesting an index range |
| v0.0.2 | Append to a list beyond capacity | Stop |
| v0.0.3 | `?` propagates a failure mid-function | Returns; later statements do not run |
| v0.0.3 | Forget one tag in `match` | Compile error |
| v0.0.3 | Several `defer`s and an early exit by `?` | Each runs once, in reverse order |
| v0.0.4 | `get` with a deleted handle | Lookup fails; never returns another element |
| v0.0.4 | Pass a handle to a different pool of the same type | Lookup fails |
| v0.0.4 | Use an old handle after a pool is destroyed and recreated | Lookup fails |
| v0.0.4 | Look up an element moved from the end by a deletion, with its original handle | Same element |

"Success" rows exist to catch rules so strict that they reject ordinary
code. The full lists live in each version's specification.

## Performance

Figures against two baselines, set again after measuring v0.0.1. D19
gives the rule: which figure binds, and when a workload meets one.

| Baseline | What it shows | Figure |
| --- | --- | --- |
| Hand-written C with the same checks | Quality of this compiler's translation | Within 1.05x, required to accept a version |
| C without checks | The price of the safety policy | Within 1.1x for float-heavy, 1.5x for mixed and 1.5x for integer-heavy code; goals, reported at each acceptance |

Overflow checks prevent auto-vectorization, so loops that keep adding
integers are the worst case. Floating-point math and `for` counters are not
checked. Three workloads are measured:

1. Particle update (float-heavy). Starting at one million particles; AoS and
   SoA, spawn/delete rate and arena reuse are measured separately.
2. Integer aggregation (worst case).
3. Mixed work, such as collision.

Inputs are non-zero and supplied at run time, and a checksum of every element
is verified outside the timed region, so the optimizer cannot delete the
computation. From v0.0.4: random handle lookups, mass spawn and delete,
`get`/`set` of large structs, and frame arena allocation and reuse.

If integer-heavy code misses its goal, as v0.0.1 does, checks are still not
removed. More places are proven check-free, and if that is not enough a
wrapping integer type is added, built on the same mechanism as distinct
types:

```text
type Hash = wrapping u32
```

- Record inputs, results, data layout, whether safety checks are on, and
  optimization settings. State any differences that cannot be aligned.
- Frame time: mean, median, P95, P99, P99.9 and max. Also allocation count
  and peak memory.
- CI measures every run. A 5% slowdown triggers a re-run; a reproduced 10%
  slowdown fails the build.
- Warm-up and measured frame counts are fixed. Lines of code are kept for
  reference; compile time has its own targets (D26).

### Compile time

The D26 targets and how they are measured: [compile-time.md](compile-time.md).
