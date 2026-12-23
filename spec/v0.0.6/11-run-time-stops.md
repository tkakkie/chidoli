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
| R0201 | Index out of bounds | The `[` token, or the name `handle_at` |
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
stack runs out (14.7). There is no tail-call elimination: every call
counts, also one that the C compiler inlines: the check and the counting of 11.3 stay in the C.

The real stack is enough for this reason. At each moment, each C frame of a Chidoli function belongs to one call that has not returned, and no such call has two frames.
A call that is inlined has none: what it needs is in the frame around it. Each frame, with what is inlined in it, is checked against the cost of its own function alone (14.7),
so it takes at most four times what its call has added to `used`. The sum of these costs never exceeds the budget, so the sum of the frames never exceeds four times
the budget. A piece that the C compiler takes out of a function under a longer name would be a second frame of the same call. GCC makes none that returns and is called (`-fno-partial-inlining`, 14.9); the others only
end the program: they call no Chidoli function, so at most one is on the stack, above all other frames, in the 8 MiB that 14.7 leaves.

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
