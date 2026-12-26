# 11. Run-time stops

**11.1** A stop ends the program immediately. The implementation flushes
everything already written to standard output, writes one line to standard
error (13.2), and exits with code **101**. No further code runs.

**11.2** Stop codes and where they are reported:

| Code | Cause | Location reported |
| --- | --- | --- |
| R0101 | Integer overflow (`+ - *`, unary `-`, `/` or `%` of MIN by -1, `<<`, the operation of `op=`) | The operator token (`+`, `+=`, ...) |
| R0102 | Integer division or remainder by zero | The operator token |
| R0103 | Shift amount ≥ bit width | The operator token, or the name `wrapping_shl` |
| R0104 | Conversion out of range, or NaN/infinity to integer | The type name of the conversion |
| R0201 | Index out of bounds | The `[` token, or the name `handle_at`, `load4`, `load8`, `store4` or `store8` |
| R0301 | Assertion failed | The name `assert` |
| R0401 | Stack budget exceeded | The callee's name at the call |
| R0501 | Negative capacity or count of elements (7.9, 10.5, 10.10, 25.4) | `arena`, or the name of the built-in |
| R0502 | Arena budget exceeded (11.6) | `arena` |
| R0503 | A request does not fit in the arena (10.5, 10.7, 10.10, 21.6, 25.4) | The name of the built-in |
| R0504 | `append` to a full list (10.6) | The name `append` |
| R0505 | Bytes that are not valid UTF-8 (10.7) | The name `copy_string` |
| R0506 | `insert` into a pool with no free slot (10.10) | The name `insert` |
| R0507 | No pool id left (10.10) | The name `alloc_pool` |
| R0508 | `put` of a new key into a full map (25.3) | The name `put` |
| R0601 | A call that differs from the record (18.4) | The name of the function at the call, or the name `clock_ns` |
| R0602 | A record that is not used up (18.4) | The name `main` in its declaration |

**11.3** Stack budget. Each function `f` has a **frame cost**, computed from
the source:

```text
cost(f) = 256
        + sum of sizes of f's parameter types, 16 for a parameter with `ref` or `mut`
        + size of f's result type (0 if none)
        + sum of sizes of the types of every let, var, loop variable and
          payload name declared anywhere in f, and 24 for every arena statement
        + sum of sizes of the types of every expression in f, except
          assignment targets, the operand of copy, and a place that is the
          receiver of .field, .len or [index] (index expressions always
          count, in these too)
        + 16 for every argument of a parameter with `ref` or `mut`, of built-ins
          too (10.1); a place there adds nothing else but its index
          expressions
```

Sizes are those of 5.5 and 5.11. A call with no result type, of a user or external function or
of a built-in such as `print` or `append`, adds 0; its arguments count as
usual.
Expressions inside a type written in `f`, such as the length in
`let a: [4194304]i32`, are evaluated at compile time (6.9) and add nothing.
The cost is computed on the source as written: every other
expression occurrence counts, even where an implementation stores nothing
extra. For example, `var a: [4]i32 = zeroed()` adds 16 for `a` and 16 for
`zeroed()`, `x + 1` adds the sizes of `x`, `1` and `x + 1`, `p.x` adds only
the size of `p.x`, a literal with a folded `-` (6.3) is one expression,
`place = e` and `place op= e` count the expressions in `place`'s indices
and in `e` only,
and
`make_grid()[0][0]` adds the sizes of `make_grid()`, `make_grid()[0]`,
`make_grid()[0][0]` and the two `0` literals (8 bytes each, `i64`). Every temporary that can live across a call is
counted, so no expression can make a real frame much larger than its cost. Parentheses do not form separate expressions:
`((f()))` counts once. The program has a stack budget of 64 MiB
(67,108,864 bytes) and a counter `used`, starting at 0. Before `main` runs,
`used` becomes `cost(main)`. At every call of a user function `g`, after the
arguments are evaluated: if `used + cost(g)` exceeds the budget, the program
stops with **R0401**; otherwise `used` grows by `cost(g)` for the duration of
the call and shrinks again when it returns. Built-in and external functions have no cost.

Accepted:

```text
fn down(n: i64) {
    if n > 0 {
        down(n - 1)
    }
}

fn main() {
    down(1000)
}
```

Here cost(main) = 256 + 8 = 264 and cost(down) = 256 + 8 (`n`) + 17
(`n > 0`) + 24 (`n - 1`) = 305. Stops (R0401) at `down` on line 3 if `main`
calls `down(1000000)` instead: 220,028 calls fit (67,108,804 bytes); the
220,029th would make 67,109,109.

**11.4** Because of 11.3, exactly where a deep recursion stops is the same in
every conforming implementation, which reaches the budget before its real
stack runs out (11.8). There is no tail-call elimination: every call
counts, also one that the C compiler inlines: the check and the counting of 11.3 stay in the C.

**11.5** A function whose own cost exceeds the budget can never run and is
error **E4019**.

Rejected (E4019): each `let` and each `zeroed()` adds 16 MiB, so the cost
is 64 MiB plus at least 256:

```text
fn big() {
    let a: [4194304]i32 = zeroed()
    let b: [4194304]i32 = zeroed()
}
```

Accepted: the same function without `b`.

**11.6** Arena budget. The capacities of all arenas open at the same time, in
the whole program, are at most 1 GiB (1,073,741,824 bytes) together. An
`arena` statement whose capacity would make the sum larger stops the program
with **R0502**. The sum is exact, as in 10.5, and 11.3 does not count it.

Accepted: `arena a(1073741824) {}`. Stops with R0502 at `arena`:
`arena a(1073741825) {}`.

**11.7** If the operating system refuses the memory of an arena that 11.6 allows, when the arena opens or at
any later use of its memory, the
program ends at once with exit code **104** and writes nothing more. A system that
ends the program itself instead is outside this specification. Both
depend on the machine and are outside the agreement of 12.5.

**11.8** The check of the frames, which the compiler makes in every build, unless it takes a stored result (12.9), with the sizes that the C compiler reports (`-fstack-usage`).

1. The reports of a Chidoli function `f` are those with its name in C, and those with this name followed by a `.` and more, which are copies and pieces that the C compiler makes. `f` **passes**
   if there is a report with its name, each of its reports is `static` or `dynamic,bounded` (a maximum), and the sum of their sizes, each with 16 bytes added, is at most 4 × `cost(f)`. The 16 bytes cover
   what a call uses outside the reported frame, such as the return address on x86-64, with 16-byte alignment.
2. Every other report is one of the runtime, of the functions of 19.2, of the functions for columns or of `main`; if its name is none of theirs, with or without a `.` and more, the build fails.
   The functions for columns are those that the compiler makes to read, write or fill whole elements of columns or to compute the size of columns (21.8). The reports of each, found by its name as in 1,
   are `static` or `dynamic,bounded`, and the sum of their sizes, each with 16 bytes added, is at most 4 KiB; if not, the build fails.
3. Every compilation of the C has the same flags. If there are Chidoli functions **to inline**, it is first compiled with these marked
   `inline __attribute__((always_inline))` as well. If the C compiler succeeds and gives no diagnostic, every Chidoli function passes, and all of 2 and
   19.2 holds, this is the result. If not, the build does not fail here, and nothing of this compilation is kept or reported.
   The C without these marks is compiled at most three times. If a Chidoli function does not pass the first time, all of them are marked `__attribute__((noinline))`. If one does not pass then, each one that did
   not is also marked not to be optimized (`optnone` for Clang, `optimize("O0")` for GCC), and has in the C only the second copy of each loop that 21.9 allows twice. If one still does not pass, the build fails. The other functions keep their marks throughout, and
   `--emit-c` writes the C of the first of these three times, whether or not it was compiled. This check covers only what this build makes, not what someone else compiles from that file.

The functions to inline of item 3 are chosen one after the other, from those that call no Chidoli function upward. Places are counted in the C of this compilation, so in both copies of a loop that is twice in it (21.9). A function `f` other than `main` is one if all of these hold:

- The C calls `f` in exactly one place. Or it does so in exactly two, these come from two different calls in the program and not from one, as the two copies of a loop do, and `f` is small: at most 100 tokens in its
  declaration as it is written, from its first token, which may be `@noalloc` or `pub`, to its last `}`, counted without `NL` as in 12.6, and in those of the functions to inline that it calls, once for each place in its C that calls one, with what these add in the same way.
- Every Chidoli function that the C of `f` calls is itself one to inline. So none is on a cycle of calls.
- `f` fits into each function `g` whose C calls it. `need(g)` is `cost(g)` and the `need` of each different function to inline chosen so far that the C of `g` calls. With `need(f)` added, `need(g)` is at most 2 × `cost(g)`.

The functions wait in a queue, and the first one in it is looked at next. At the start it holds those whose C calls no Chidoli function, in the order of the bytes of their names in C. When a function is chosen, each function whose C calls it and for which
the second condition now holds goes to the end, several of these in the order of their definitions in the C. That order, and the numbers in the names of 24.9, are left to the compiler; they are the same each time it translates the same program.
This choice changes only how fast a program and its build are, never what the program does.

A build that fails here exits with code 3, an internal error. That is a compiler bug, never a conforming result for a program within the limits of 12.6. The C of `--link` is no part of this check.

So the budget is always reached before the real stack ends. At each moment, every frame of a report of 1 belongs to a call that has not returned and whose cost is in `used`: a call that is inlined has no
frame of its own, and what it needs is in the reported frame around it. The frames of one call, several if the C compiler has taken pieces out of the function, are together at most the sum in 1, since a frame that comes again belongs to another call.
So all these frames together take at most four times `used`, and that is at most four times the budget, 256 MiB. The runtime, the functions for columns, the C library and external functions have the 8 MiB of 14.7 beside it. A function for columns calls no Chidoli function, no external function and no other one for columns, so only one of them runs at a time, never during an external call, with at most 4 KiB for all its pieces. A function that is merged with
an equal one would be measured with the wrong cost; the flags of 14.9 prevent that, and it would have no report of its own.
Two more of these flags keep the C compiler from making other functions: `-fno-partial-inlining` for GCC, and `-mno-outline` for Clang, which for AArch64 would move equal pieces of several functions into functions with names of its own.
With `-mllvm -hotcoldsplit-threshold=1000000` Apple's Clang should not make a piece of its own for each stop of a function. Each piece adds to the sum in 1, so many of them can make a function fail the first time. The check does not rely on this flag.
