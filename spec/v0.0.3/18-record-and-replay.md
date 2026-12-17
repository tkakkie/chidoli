# 18. Recording and replaying a run

**18.1** `chidoli run game.chi --record bug.rec` runs the program as without the option and writes into the file what comes from
outside: the results of `clock_ns()` (10.4) and of external functions (10.9). `chidoli run game.chi --replay bug.rec` runs the program
with these values and calls no external function.

- `--record` and `--replay` together, and `--replay` with `--virtual-clock`, are usage errors (12.3).
- The file of `--record` is created, or emptied if it exists, before the program starts. If that is not possible, or if it is the same file
  (12.2) as the source or a file of `--link`, that is a usage error.
- With `--replay`, files of `--link` may be given, so that the rest of the command can stay as it is. They are checked as in 12.8 but not linked, and
  external functions are not looked for.

**18.2** The record. It is a text file. Every line ends with LF, and its parts are separated by one space:

```text
chidoli-record v0.0.3
program <hash>
clock <value>
call <name> <argument> ... = <result>
```

The first two lines stand once, at the start; `<hash>` is the SHA-256 of the bytes of the source file in 64 lower-case hexadecimal
digits. After them follows one line for each call, in the order of the calls: `clock` for `clock_ns()` with the value it returned, and `call` for an external function
with its name in C (4.8), its arguments in order, `=` and its result. Without a result, the line ends after the `=`.

| Type | Written as |
| --- | --- |
| Integers | Decimal, with `-` for negative values |
| `bool` | `true` or `false` |
| `f32`, `f64` | The bits of the value as `0x` and 8 or 16 lower-case hexadecimal digits; `nan` for every NaN |

**18.3** When it is written. The first two lines are in the file before `main` starts. Of a `call` line, everything up to and with the `=` is in the file before the function is
called, and the rest before the program goes on after it; a `clock` line is there before the program goes on. "In the file" means given to the
operating system. So after a stop, a crash of C code or an interruption from outside, the record has every call up to that point, and its
last line has no LF if a call did not return. If the record cannot be written, the program ends at once as in 12.4 if standard output
cannot be written, with exit code **103**.

**18.4** Replay. At each call of `clock_ns()` or of an external function, after its arguments are evaluated, the program takes the next line of the record.

- The line must be of the same function, with the same arguments, and complete, with a result of the type of
  the call. Then the call gives the recorded result. Arguments are the same if they are written in the same way: every
  NaN equals every other, and `-0.0` differs from `0.0`.
- Otherwise, or if there is no line left, the program stops with **R0601** at the call.
- If `main` returns from its first call (12.1) and lines are left, the program stops with **R0602**.

Before the program starts, the file is checked: one that cannot be read, has another first line, or has a line that is not in the form of 18.2 is a usage
error. Only its last line may be incomplete. A record of another version of Chidoli is therefore refused.

A hash that differs from that of the source is no error, so that a corrected program can be tried with an old record. But if
such a replay stops with R0601 or R0602, the message (13.2) says that the program is not the one that was recorded.

**18.5** What a replay reproduces. If the external functions keep to 10.9, a replay of a run of the same program gives
the same output of `print`, the same exit code and the same stop, in the compiler and in the interpreter (12.5). This leaves out runs that ended with the exit codes 103 and 104,
from outside, or in an external function; a replay of the last one stops with R0601 at that call. What external functions write or show themselves does not
appear in a replay.

Accepted; `--record a.rec` prints `3` and `1.5` and writes the record below, with the hash of this program. `--replay a.rec` prints the same:

```text
extern "abs" fn absolute(x: i32) -> i32

extern "sqrt" fn root(x: f64) -> f64

fn main() {
    print(absolute(-3))
    print(root(2.25))
}
```

```text
chidoli-record v0.0.3
program <hash>
call abs -3 = 3
call sqrt 0x4002000000000000 = 0x3ff8000000000000
```

With this record, the program with `absolute(-4)` stops with R0601 at `absolute` on line 6, before it prints anything, and the one without
its last `print` prints `3` and stops with R0602 at `main`.
