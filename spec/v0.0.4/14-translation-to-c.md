# 14. Translation to C

The compiler emits one C11 file. These rules are binding: they keep the
generated C free of undefined behavior.

**14.1** Allowed assumptions. The C may rely on behavior that Clang and GCC
define on the platforms of 1.3: two's complement integers, conversion of
out-of-range values to signed types wraps, `>>` on negative signed values is
arithmetic, IEEE 754 `float` and `double` (so a conversion to a floating
type rounds to nearest and overflows to infinity, as in C11 Annex F, and a
floating-point division by zero gives the IEEE 754 infinity or NaN,
whatever the signs), `FLT_EVAL_METHOD == 0`, and the layout of 5.5. It must
not rely on anything else the C standard leaves undefined. (`--sanitize`
does not check floating-point division by zero, 14.10.)

**14.2** Names. Every user identifier — functions, structs, unions, distinct types, fields, global
constants, parameters, locals, loop variables, payload names and arenas — is emitted with the prefix
`chdu_` (`chdu_update`, `chdu_Particle`, `chdu_int`), so no user name can collide with a C
keyword, a C library name, a runtime name or a temporary. Runtime identifiers use the prefix `chd_`.
Temporaries use `chdt_<n>`. (A plain `u_` prefix would collide with system
typedefs such as `u_int` and `u_char`.) External functions are in 19.1. Every function and object that the C defines is
`static`, except `main` and what the sanitizers look up by name (14.10), so no name clashes with one in a file of `--link`.

**14.3** Types:

| Chidoli | C |
| --- | --- |
| `i8` … `i64`, `u8` … `u64` | `int8_t` … `int64_t`, `uint8_t` … `uint64_t` |
| `f32`, `f64` | `float`, `double` |
| `bool` | `bool` (`<stdbool.h>`) |
| `struct S` | `typedef struct chdu_S { ... } chdu_S;` with fields in declaration order |
| `[N]T`, N > 0 | `typedef struct { T e[N]; } chd_arr_<k>;` one typedef per distinct array type |
| `[0]T` | `typedef struct { char unused; } chd_arr_<k>;` every index stops |
| `union U` | `typedef struct { uint32_t tag; union { T1 e1; T2 e2; ... } u; } chdu_U;` where `tag` is the number of the case (5.5) and `u` has a member `e<n>` for every case `n` with a payload; without any payload there is no `u` |
| `Option[T]`, `Result[T, E]` | The same for the cases of 5.5, as `chd_opt_<k>` and `chd_res_<k>`, one typedef per distinct type |
| A distinct type | The C type of its base type |
| `[]T` | `typedef struct { T *p; int64_t len; } chd_slice_<k>;` one typedef per distinct element type |
| `List[T]` | `typedef struct { T *p; int64_t len; int64_t cap; } chd_list_<k>;` one typedef per distinct element type |
| `str` | `typedef struct { const uint8_t *p; int64_t len; } chd_str;` |
| `Arena` | `chd_arena`, a struct of the runtime: the address `base` of its first byte and the `int64_t` numbers `cap` and `used` (14.13) |
| `Handle[T]` | `chd_handle`, one struct of the runtime for every `T`: the `uint32_t` members `id`, `slot` and `gen`, in this order (5.5) |
| `Pool[T]` | `typedef struct { T *rows; chd_slot *slots; uint32_t len; uint32_t cap; uint32_t id; uint32_t free; uint32_t fresh; } chd_pool_<k>;` one typedef per distinct element type, where `chd_slot` is a struct of the runtime of 12 bytes (14.16) |

For every struct, union, `Option`, `Result`, array, slice, list and string type, the C contains
`_Static_assert(sizeof(X) == size && _Alignof(X) == align, "...")` with the
values from 5.5, and for slices, lists and strings the size of 5.11 and the alignment 8.

With `let a: [0]i32 = []`: accepted, `print(a.len)` prints `0`; stops with R0201 at
the `[`, `print(a[0])`.

**14.4** Integer promotion. C promotes types narrower than `int` before
arithmetic. The generated C never applies `+ - * << ~` to a promoted narrow
type in a way that can overflow `int`. Wrapping operations, left shifts and `~` are
computed in `uint64_t` and then converted to the target type, which keeps the
low bits (14.1). Checked operations use the `__builtin_*_overflow` functions,
which check against the type of the result variable.

**14.5** Operations. The stops below are those of sections 6, 10 and 11,
and their examples there (accepted and stopping) apply to this
translation. The checks that 12.10 leaves out are not in the C.

| Chidoli | C |
| --- | --- |
| `a + b`, `a - b`, `a * b` (integers) | `__builtin_add_overflow` / `_sub_` / `_mul_` into a temporary of the operand type; on overflow `chd_stop(R0101, ...)` |
| unary `-a` (signed) | `__builtin_sub_overflow(0, a, &t)` into a temporary of the operand type; on overflow `chd_stop(R0101, ...)` at the `-` |
| `a / b`, `a % b` (integers) | Check `b == 0` (R0102), then for signed types `a == MIN && b == -1` (R0101), then C `/` or `%` |
| `a << b` | Check `b < width` (R0103), then use `(int)b` as the shift amount below. Compute `r` as `(uint64_t)a << (int)b` converted to the operand type. For unsigned types, check `(uint64_t)a >> (width - (int)b)` is 0 when `b > 0`; for signed types check that `r >> (int)b == a` (arithmetic). Either failure is R0101 |
| `a >> b` | Check `b < width` (R0103); C `>>` on the operand type, with the amount `(int)b` (an `i64` shifted by a `u64` stays signed) |
| `&`, `\|`, `^` | C operators, result converted to the operand type |
| `~a` | `~(uint64_t)a` converted to the operand type |
| Comparisons | C operators |
| Float `+ - * /`, unary `-` | C operators on `float`/`double` |
| `and`, `or`, `not` | Lowered to `if` and a forward `goto` that preserve short-circuiting, with no C block around the right operand; `!` for `not` |
| `for cond { body }` | `for (;;) { if (!cond) break; body }`, so C may not assume the loop ends (C11 6.8.5p6) |
| `a[i]` | Evaluate `i` into a temporary; for signed `i` check `i < 0`; check `i >= N` (comparing as unsigned 64-bit after the sign check); R0201; then `a.e[i]`. For `[0]T`, stop with R0201 after evaluating `i`, with no element access |
| `a[i]` on a slice, list or string | As above, with the `len` of the struct for `N`; then `a.p[i]`. For a list `len` is its length, not its capacity |
| `a.len` on a slice, list or string | Evaluate `a` as 6.11 says, then read `len` |
| `a.len` on an array | Evaluate `a` as 6.11 says, with every call, check and stop in it in order (14.6), but without reading a stored value when `a` is a place; then the constant `(int64_t)N`. So `print([1 / 0].len)` stops with R0102 |
| Integer → integer conversion | Range check against the target's limits (R0104), then a C cast |
| Float → integer conversion | `t = trunc(x)` (or `truncf`); check `!isnan(t)` and `lo <= t && t < hi`, where `lo` is −2^(w−1) for signed and 0 for unsigned targets and `hi` is 2^(w−1) or 2^w — both exactly representable in the float type; R0104 otherwise; then cast `t` |
| Integer → float, `f64` → `f32`, `f32` → `f64` | C cast |
| `wrapping_add` / `_sub` / `_mul` / `_neg` | Compute in `uint64_t`, convert to the operand type |
| `wrapping_shl(a, n)` | Check `n < width` (R0103); `(uint64_t)a << (int)n` converted to the operand type |
| `checked_add` / `_sub` / `_mul` | The same `__builtin_*_overflow` into a temporary; `None` on overflow, otherwise `Some` of it |
| `checked_div`, `checked_rem` | The checks of `/` and `%`; `None` where one fails, otherwise `Some` of C `/` or `%` |
| `saturating_add` / `_sub` / `_mul` | The same `__builtin_*_overflow`. On overflow the result is, for unsigned types, 0 for `_sub` and the maximum for the others; for signed types the minimum if `a < 0` (for `_mul`, if exactly one of `a` and `b` is negative), otherwise the maximum |
| `Shape.Circle(x)`, `Some(x)`, `Ok(x)`, `Err(x)`, `None` | Evaluate `x`, if the case has a payload, into a temporary, then set `tag` and, for a payload, the member of the case |
| `ok_or(o, e)` | Evaluate `o` and `e` into temporaries, then build `Ok` or `Err` by the `tag` of `o` |
| `Meters(x)`, `f32(m)` for a distinct type | The value itself |
| `match e { ... }` | Evaluate `e` into a temporary, then `goto` the label of a `switch` on its `tag` that comes after the arms and has only a `goto` for each case, to the label of the arm of that case, the last one as `default`. Before the arms, a label whose only statement is a `goto` to the end. Each arm is a C block with a label of its own, which first copies the member of its case, if the case has a payload, into a `const` local and ends with a `goto` back to the label before the arms. So a C `break` or `continue` in an arm belongs to the loop around the `match`, and the C of the `match` itself has only two forward `goto`s, whatever the number of its arms |
| `e?` | Evaluate `e` into a temporary. For `None` or `Err`, build the value that the function returns in a temporary and leave as 14.15 says; otherwise read the member of `Some` or `Ok` |
| A call of an external function | 19.2 |
| `select(c, a, b)` | Evaluate `c`, `a`, `b` into temporaries in order, then `c ? a : b` |
| `zeroed()` | For an integer `0`, for a float `0.0`, for `bool` `false`; for any other type a temporary whose bytes are all set to zero with `memset` (the first case has the tag 0, 5.5). A global constant may instead keep the zero bytes that C gives an object of static storage without an initializer |
| `filled(v)` | Evaluate `v` once into a temporary (also when `N` is 0), then copy it into each element |
| `copy(x)` | Plain C assignment |
| `alloc_zeroed`, `alloc_filled`, `alloc_list` | Evaluate the arguments into temporaries, then allocate as 14.13 says, which gives the address `p`. For a slice write every element (all bytes zero, or `v` from its temporary); the result is `{p, n}`. For a list write nothing; the result is `{p, 0, n}` |
| A string literal | `{p, n}`, where `p` is the address of the first element of a `static const uint8_t` array with its `n` bytes, or a null pointer if `n` is 0. Equal literals may share one array |
| `is_utf8(b)` | A function of the runtime that reads the bytes of `b` as 5.12 says |
| `copy_string(mut a, b)` | Evaluate the arguments; check the bytes with the same function (R0505); allocate `b.len` elements of `uint8_t` as 14.13 says; copy the bytes (none if `b.len` is 0). The result is `{p, b.len}` |
| `append(mut l, v)` | Evaluate `l` to a pointer and `v` into a temporary; check `l->len == l->cap` (R0504); then `l->p[l->len] = v` and add 1 to `l->len` |
| `h == g`, `h != g` on handles | Evaluate both into temporaries, then compare `id`, `slot` and `gen`; equal when all three are |
| `alloc_pool`, `insert`, `get`, `set`, `remove`, `handle_at` | 14.16 |
| `b.rows[i]` | As `a[i]` on a list, with `b.len` for its length and `b.rows` for its elements |
| `b.rows.len` | Evaluate `b` as 6.11 says, then `(int64_t)b.len` |
| `b.rows` as the argument of `ref []T` or `mut []T` | The slice `{b.rows, (int64_t)b.len}` |
| `clear(mut l)` | `l->len = 0` |
| `print(x)` | `chd_print_<type>(x)` (14.8) |
| `assert(c)` | `if (!c) chd_stop(R0301, ...)` |
| `clock_ns()` | `clock_gettime(CLOCK_MONOTONIC)` converted to nanoseconds, or the virtual clock (10.4) |

For any program within the limits of 12.6, the C never has more than 256 brackets of
one kind (`{`, `(` or `[`) open at the same time, which Clang and GCC accept
without a flag. The braces of C initializers count too. So a check and its stop open no C block of
their own, an `else if` is not nested in the `else` before it, and the mark of an arena
is set by assignments.

**14.6** Evaluation order. Every subexpression that calls a function, can
stop, or reads a value that an earlier subexpression could change is
evaluated into a temporary in the order of 6.17 and 6.18. The generated C
never relies on the order in which C evaluates operands or arguments.

**14.7** Calls and the stack. Every call of a user function is emitted as:
evaluate the arguments into temporaries; check
`chd_used + COST_g > CHD_BUDGET` and stop with R0401 if so; add `COST_g` to
`chd_used`; call; subtract `COST_g`. `COST_g` is the constant from 11.3. The
check happens in the caller, before the callee's C frame exists. The
examples of 11.3 (one accepted, one stopping with R0401) apply.

The real C stack is bounded by a check the build enforces, so the budget is
always reached first (11.4):

- Each Chidoli function is emitted as one C function marked
  `__attribute__((noinline))`. The C compiler runs with `-fstack-usage`;
  the compiler reads the frame size it reports for each such function and
  fails the build (exit code 3, an internal error) if a frame is neither
  `static` nor `dynamic,bounded` (a maximum), or if its size plus 16
  bytes is larger than four times the function's frame cost (11.3). The 16
  bytes cover what a call uses outside the reported frame, such as the
  return address on x86-64, with 16-byte alignment. Since calls are admitted
  only while the costs fit the budget, Chidoli calls use at most four times
  the budget, 256 MiB, return addresses included. A failed check is a compiler bug (15.6),
  never a conforming result for a program within the limits of 12.6.
- A Chidoli function with parameters takes one C parameter: a pointer to a
  `const` C struct of its parameters, in order. The caller builds that
  struct in its own frame from the argument temporaries (14.6), passes its
  address, and keeps it until the call returns. On entry the callee copies
  each member that is an integer, a float, a pointer (14.14), a slice or a
  string into a `const` local of the same type and uses that from then on, so
  that C can see that no write through another pointer changes it; it reads
  a `bool`, a struct, a union, an `Option`, a `Result` or an array that is passed by value through the pointer
  at each use. A distinct type is treated as its base type. The members for
  parameters with a mode are those of 14.14. So arguments never use the C argument area, whose
  size the C calling convention sets, not the frame cost (with 4,096 `i8`
  parameters it would hold 4,096 slots of 8 bytes on x86-64).
- `int main(void)` runs `chdu_main` on a stack of 256 MiB plus 8 MiB for
  the runtime, the C library and external functions called from the deepest frame, with a guard
  region below it, and then returns 0 (every `print` has already written its line, 14.8).
  - On Linux this is the stack of a new thread, which `main` waits for. The guard region is one page, with stack-clash protection (14.9).
  - On macOS it is the stack of the main thread, because functions that open windows may be called only there. The linker sets its size to 328 MiB
    (14.9). `main` checks that it has this size, or exits with code 3, and takes all access from its lowest 64 MiB with `mprotect`: they are the guard region.
- C sibling-call optimization is disabled (14.9), so C frames match Chidoli
  calls one to one.
- A `SIGSEGV`/`SIGBUS` handler on an alternate signal stack writes, with the
  `write` system call, `internal error: stack overflow` if the fault address
  is in the guard region (compared with its bounds as `uintptr_t` values,
  stored before `chdu_main` starts in `_Atomic uintptr_t` objects that the
  runtime checks are lock-free (otherwise it exits with code 3 at start) and
  that the handler reads with
  `atomic_load_explicit`), and otherwise `internal error: unexpected signal`, to
  standard error, and exits with code 3 through `_exit`. Either is a
  compiler bug, never R0401. But if the fault address is in the region of the
  arenas (14.13), whose bounds are stored and compared in the same way (both 0
  until it is reserved), the system has refused memory: the handler writes nothing and calls
  `_exit(104)` (11.7). The handler reads no other runtime state.
- `--sanitize` (14.10) keeps the frame check and this handler. The
  AddressSanitizer build of the development CI is not a compiler option: it
  compiles the C from `--emit-c` itself, with the flags of 14.9 and
  `-fsanitize=address`, so no frame check runs. AddressSanitizer changes
  frames and handles signals itself, so the runtime installs no handler
  when compiled with it (`__SANITIZE_ADDRESS__` is defined, or Clang's
  `__has_feature(address_sanitizer)` is true), and the tests that stop
  with R0401 are not run in that build. Its frames are larger and not
  bounded by the check above, so there `chdu_main` runs on a new thread on both systems (tests of functions that need the main thread are not run in that build), with a stack of
  8 GiB (address space; only touched pages are used); a stack overflow in
  that build is a fault of the CI build, not a compiler bug.

**14.8** Runtime. Standard output is written with the `write` system call,
not through C `stdio`. Each `print` formats its line and writes it before it
returns (12.4): one `write` of the whole line (for a `str` one
`writev` of its bytes and the line feed), then, after a short write,
the same call for the rest (for a `str` a `writev` again, starting after the bytes already
written), and after `EINTR` the same call again, until every byte
is written; any other failure calls `_Exit(103)`. The runtime holds no
output between calls. It ignores `SIGPIPE` and `SIGXFSZ`, set before
`chdu_main` runs, so a closed pipe or a file size limit is such a failure. `chd_stop(code, line, column, message)`
writes the line from 13.2 to standard error and calls `_Exit(101)`. Floating-point
printing uses `snprintf` with `%.9g` (f32, converted to `double`) or `%.17g`
(f64), after handling NaN, infinity and negative zero as in 12.4.

**14.9** C compiler flags, always:

```text
-std=c11 -O2 -fwrapv -fno-strict-aliasing -ffp-contract=off
-fno-optimize-sibling-calls -fno-finite-loops -fstack-usage -pthread -lm
```

On x86-64, `-mno-red-zone` is added, so no function uses stack below the
stack pointer outside its reported frame (14.7). On AArch64 macOS, a
function that calls no other may use up to 128 bytes below the stack
pointer; this never adds up across calls and fits in the 8 MiB of 14.7. On macOS, `-Wl,-stack_size,0x14800000`
is added for the linker, except with AddressSanitizer.
On Linux,
`-fstack-clash-protection` is added. The C compiler of macOS
ignores it, so there the guard region of 14.7 is larger instead.

No fast-math flags are ever used.

**14.10** Sanitizers. `--sanitize` adds
`-fsanitize=undefined,float-cast-overflow -fno-sanitize-recover=all`, and the
runtime defines `__ubsan_default_options` to return
`halt_on_error=1:exitcode=102:abort_on_error=0`, so a detected problem exits with code
**102**, distinct from a stop. The development CI additionally builds the
conformance suite with AddressSanitizer (14.7). Passing the sanitizers is evidence,
not proof, that the generated C has no undefined behavior.

**14.11** The conformance suite runs with Clang, with GCC, and with
`--sanitize`. Any difference in output, standard error's whole first line
(message included) or exit code between them, or any exit code 102, is a compiler bug,
except what 12.5 leaves to the machine (exit codes 103 and 104).

**14.12** Source positions. The C contains `#line <n> "<path>"` directives so
that debuggers and profilers show Chidoli source lines. The path is written
as a C string literal: `\` and `"` are escaped with `\`, and `?` and every
byte below 0x20 or above 0x7E are written as three-digit octal escapes (so
no trigraph can form).

**14.13** Arenas. All arenas share one region of memory. The runtime reserves it
once, when the first arena opens, with one `mmap` call that is private,
anonymous, readable and writable (on Linux also `MAP_NORESERVE`), and never
moves, grows or releases it. If the call fails, the program calls
`_Exit(104)` (11.7). The region has 1 GiB + 24 MiB. The runtime keeps two
`int64_t` numbers, both 0 at the start: `chd_open`, the sum of the capacities of the open
arenas (11.6), and `chd_top`, the first free byte of the region.

- `arena name(capacity) {`: evaluate the capacity into a temporary; check that it is
  not negative (R0501) and at most 1 GiB − `chd_open` (R0502). Only then, if
  there is no region yet, reserve it. `base` is the
  region's address plus `chd_top` rounded up to a multiple of 8, `cap` is the
  capacity and `used` is 0. Add the capacity to `chd_open` and set `chd_top`
  to the byte after the arena.
- On every way out of the block (its end, and each `break`, `continue`, `return` and `?`
  that leaves it, after the returned value is in a temporary and the registered calls have run, 14.15), set
  `chd_open` and `chd_top` back to their values before the statement.
- Allocation of `n` elements of type `T` in the arena `a`: check that `n` is not
  negative (R0501). `start` is `a->used` rounded up to a multiple of
  `_Alignof(T)`. If `start > a->cap` or `n > (a->cap - start) / sizeof(T)`, in
  `int64_t`, stop with R0503. Set `a->used` to `start + n * sizeof(T)`; the elements are at
  `(T *)(a->base + start)`. Because of the check, nothing here overflows.

Arenas close in the reverse of the order they open in, so the open ones never overlap.
Rounding `chd_top` loses at most 7 bytes for each open arena. Each costs at
least 24 bytes of the stack budget (11.3), so at most 2,796,202 are open and they
lose less than 24 MiB: the region is always large enough. The examples of 7.9, 10.5
and 11.6 (accepted and stopping) apply to this translation.

**14.14** Parameters with a mode. The parameter struct of 14.7 holds:

| Parameter | Member |
| --- | --- |
| `ref []T`, `mut []T`, `ref str` | The slice or string struct itself |
| `ref T`, for any other `T` | `const T *` |
| `mut T`, for any other `T` (`List[E]` and `Arena` included) | `T *` |

The pointer is the address of the argument's place, taken after its indices
are checked (6.21), or of the temporary that holds the argument's value when it
is not a place. That temporary, like the parameter struct, lives until the call
returns. Every use of a parameter held as a pointer goes through that pointer, so a list's
`len` is read anew after every call that could change it; a slice is used as the struct
itself.

For an array passed as a slice, `p` is the address of `e[0]` and `len` is `N`;
for a `[0]T`, `p` is a null pointer, which is never used, because
every index stops. For a list, `p` and `len` are the list's. A slice of no elements
is valid with any `p`.

Accepted: `print(total([]))` in 6.20, which prints `0`. Stops with R0201 at the `[` of
`scores[0]`: that call, with `print(scores[0])` as the first line of `total`.

The `p` of a slice is not `const`. So where the array is `const` in C, as
what a parameter or a global constant holds can be, the address of `e[0]` is cast
to a pointer to the element type without `const`. Nothing is
written through it, because such an argument is only for `ref` (6.20) and a `ref` slice
is never written (8.3). Likewise the `p` of a string is cast to `void *` for `writev`
(14.8), which only reads. `const` is cast away nowhere else. The C never uses
`restrict`, and no pointer to a Chidoli value is compared with another one, or
subtracted from it.

**14.15** Leaving blocks. The call of a `defer` is in the C once, at the end of the C of its block, after the calls of all later `defer`s of the block.
Because a `defer` stands directly in its block, the source tells at every place which calls are registered. So a way out (the end of the
block, `break`, `continue`, `return` or `?`) stores in one `int` variable of the function where it goes on, and jumps to the call that was registered last at its place.
After the calls of the block and the end of its arena (14.13), the C goes on in the same way in the next block that is left, and at last
at the target. Where more than one target is possible, a `switch` on the variable has only a `goto` for each, also for the end of a loop and its next iteration. Nothing in a registered call changes the variable or the temporary with the returned value. A block without a `defer` around a way out needs
none of this. So the size of the C stays linear in the source, however many ways out and `defer`s a block has.

The examples of 7.10 to 7.12 apply to this translation.

**14.16** Pools. The runtime keeps a `uint32_t` number of the pools made, 0 at
the start. In a pool, `rows` is the address of its row 0, `len` the number of
its elements, `cap` its capacity and `id` its pool id; `slots` is the address
of its slot table, `cap` entries of the struct `chd_slot` of 12 bytes and
alignment 4, which the runtime uses, with `free` and `fresh`, to keep the
generation of each slot, whether it holds an element and in which row, the
slot of each row, which slots are free in the order of 10.10, and which are
retired. Pools never share entries, and the generated code reads none of them
itself.

- `alloc_pool(mut a, n)`: evaluate the arguments into temporaries; check that
  `n` is not negative (R0501). In `int64_t` temporaries, without changing the
  arena: `s` is `a->used` rounded up to a multiple of 8; stop with R0503 if
  `s > a->cap` or `n > (a->cap - s) / 12`; `r` is `s + n * 12` rounded up to a
  multiple of 8; stop with R0503 if `r > a->cap` or
  `n > (a->cap - r) / sizeof(T)`. Then check that the number of pools made is
  less than 4,294,967,295 (R0507). Only then set `a->used` to
  `r + n * sizeof(T)`, add 1 to the number of pools made, and give the pool
  `{(T *)(a->base + r), (chd_slot *)(a->base + s), 0, n, number, ...}` with
  every slot free, never used and of the generation 1. Because of the checks,
  nothing here overflows, and since an arena has at most 1 GiB (11.6), `n` and
  every slot and row number fit in a `uint32_t`.
- `insert`, `get`, `set`, `remove` and `handle_at` evaluate their arguments
  into temporaries in order, the pool to a pointer, and then call a function
  of the runtime that does what 10.10 says, with `chd_stop` for R0506 and
  R0201. An element is moved with plain C assignment.

The example of 10.10 applies to this translation.

