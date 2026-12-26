# 18. Recording and replaying a run

**18.1** `chidoli run game.chi --record bug.rec` runs the program as without the option and writes into the file what comes from
outside: the results of `clock_ns()` (10.4) and of external functions (10.9). `chidoli run game.chi --replay bug.rec` runs the program
with these values and calls no external function.

- A byte below 0x20 in the path of `--record` or `--replay` is a usage error (27.4).
- `--record` and `--replay` together, and `--replay` with `--virtual-clock`, are usage errors (12.3).
- The file of `--record` is not the same file (12.2) as the source, a file of `--link`, or what standard output or standard error goes to, and its path is none that 12.9 refuses; otherwise
  that is a usage error.
- The path of `--replay` must be that of a regular file, and so must that of `--record` if it exists; otherwise that is a usage error, found without
  opening the file. With the check, a replay copies the whole file, an incomplete last line included, into a temporary directory and uses the copy, whatever happens to
  the file later; if it cannot be copied, the exit code is 2.
- With `--replay`, files of `--link` may be given, so that the rest of the command can stay as it is. Their ends are checked, and that they are regular
  files that can be read (12.8), but they are neither compiled nor linked, and external functions are not looked for.
- The steps have this order: the checks of options, paths and same files; with `--replay`, the check of the record (18.4); the build; with `--record`, the file is created, or emptied if
  it exists, and a failure there is a usage error; the program starts. So a record that exists stays as it is if the build fails.

**18.2** The record. It is a text file. Every line ends with LF, its parts are separated by exactly one space, and it has no other space or tab:

```text
chidoli-record v0.1.0
program <hash>
clock <value>
call <name> <argument> ... = <result> <written> ...
```

The first two lines stand once, at the start; `<hash>` is made from the bytes of all files of the program (23.14) and has 64 lower-case hexadecimal
digits. After them follows one line for each call, in the order of the calls: `clock` for `clock_ns()` with the value it returned, and `call` for an external function
with its name in C (4.8), its arguments in order, if it has any, `=`, its result, if it has a result type, and what C wrote through `mut` (27.4). If there is nothing after the `=`, the line ends with it.

| Type | Written as |
| --- | --- |
| Integers | Decimal, from -2^63 to 2^64 - 1, with `-` for negative values; no other sign, no `0` before another digit and no `-0` |
| `bool` | `true` or `false` |
| Pointers and resources | See 27.4 |
| `f32`, `f64` | `nan` for every NaN; otherwise the bits of the value, the sign first, as `0x` and 8 or 16 lower-case hexadecimal digits |

**18.3** When it is written. The first two lines are in the file before `main` starts. Of a `call` line, everything up to and with the `=` is in the file before the function is
called, and the rest before the program goes on after it; a `clock` line is there before the program goes on. "In the file" means given to the
operating system. So after a stop, a crash of C code or an interruption from outside, the record has every call up to that point, and what
follows its last LF, if anything, is an **incomplete** line: a call that did not return, or a line that was being written. If the record cannot be written, the program ends at once as in 12.4 if standard output
cannot be written, with exit code **103**.

**18.4** Replay. At each call of `clock_ns()` or of an external function, after its arguments are evaluated, the program takes the next line of the record, an incomplete one included.

- The line must be complete and fit the call. For `clock_ns()` it is a `clock` line with a value of type `i64`. For an external function it is a
  `call` line with the same name, the same arguments, and after the `=` exactly the values that 27.4 asks for.
  Then the call gives the recorded result and writes what C wrote. Arguments are the same if they are written in the same way: every
  NaN equals every other, and `-0.0` differs from `0.0`.
- Otherwise, or if there is no line left, the program stops with **R0601** at the call.
- If `main` returns from its first call (12.1) and lines are left, the program stops with **R0602** (examples of both in 18.5).

The check of the record before the build does not look at the program: a file that cannot be read, that does not begin with the two first lines of 18.2, complete and with a `<hash>` of that form, or that has a later complete line that
is not in one of these forms, is a usage error:

- `clock` and one value;
- `call`, a name that matches `[A-Za-z_][A-Za-z0-9_]*` and has at most 255 characters, any number of values, `=`, and any number of values.

A value here is anything that the table of 18.2 or that of 27.4 writes for some type. Digits after `0x` that are the bits of a NaN are none. Nothing else is checked: not whether the value after `clock` is an `i64`, nor the other
conditions of 4.8 on the name, nor a number of values that no function can have (12.6).
For example, `clock true` and `call main -3 = 3` pass this check, and `call abs -03 = 3` does not. What an incomplete line holds is not checked. A record of another version of Chidoli is
therefore refused, and a well-formed line that does not fit the program is found at its call (R0601).

A hash that differs from that of the program is no error, so that a corrected program can be tried with an old record. But if
such a replay stops with R0601 or R0602, the message (13.2) says that the program is not the one that was recorded.

**18.5** What a replay reproduces. If the external functions keep to 10.9, a replay of a run of the same program gives
the same output of `print`, the same exit code and the same stop as that run. With any accepted program and any record, whether the record is from that program or not, the compiler and the interpreter agree as 12.5 says. This leaves out runs that ended with the exit codes 103 and 104,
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
chidoli-record v0.1.0
program <hash>
call abs -3 = 3
call sqrt 0x4002000000000000 = 0x3ff8000000000000
```

With this record, the program with `absolute(-4)` stops with R0601 at `absolute` on line 6, before it prints anything, and the one without
its last `print` prints `3` and stops with R0602 at `main`.
