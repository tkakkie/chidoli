# 12. Programs, commands and output

**12.1** A program is one `.chi` file. Execution starts with a call of `main`. When
that first call returns (and nothing is left of a record, 18.4), standard output is flushed and the program exits
with code **0**. Later calls of `main` are ordinary.

**12.2** Commands:

| Command | Meaning |
| --- | --- |
| `chidoli build <file.chi> [-o <exe>] [--emit-c <file.c>] [--link <file>]... [--sanitize] [--virtual-clock] [--no-cache]` | Compiles to an executable. Default output: the file name without `.chi`, in the current directory. `--emit-c` also writes the generated C. `--link` adds a file with external functions (12.8). `--sanitize` builds with sanitizers (14.10). `--virtual-clock` selects the virtual clock (10.4). `--no-cache` builds without stored results (12.9) |
| `chidoli run <file.chi> [--link <file>]... [--sanitize] [--virtual-clock] [--no-cache] [--record <file>] [--replay <file>]` | Builds into a temporary directory and runs the program, passing through its standard output, standard error and exit code. `--record` and `--replay` are in section 18 |
| `chidoli check [--checks] [--layout] <file.chi>` | Reports the compile errors that `build` would, or lists the copies (12.7), with `--checks` also the checks that remain (12.10) and with `--layout` also the layout of types (12.11). Builds nothing |
| `chidoli fmt [--check] <file.chi>` | Writes the canonical layout into the file. With `--check`, only says whether the file has it (16.4) |

A `<file.chi>` path whose last component is not one or more characters
followed by `.chi` is a usage error (12.3). Options and the file may come
in any order after the command; each option but `--link` may be given at most once, and
each only with a command that lists it.
`-o`, `--emit-c`, `--link`, `--record` and `--replay` take the next argument as their value, whatever it is
(`-o --sanitize` writes a file named `--sanitize`); there are no `=` forms.
Every other argument that starts with `-` is an option (`--emit-c=out.c`
and `-app.chi` are unknown options; write `./-app.chi`). A repeated option other than
`--link`, an unknown option, an option without its value, no file or more than one file is a
usage error (exit code 2). So is a build where any two of the source, the
executable (the default one included) and the C file would be the same
file, or one of the two outputs and a file of `--link`: the same existing file, or the same path once resolved as the system
would open it. A path is resolved from the left, starting at the current
directory unless it is absolute: `.` is skipped, a component that is a
symbolic link (also one whose target does not exist) is replaced by its
target, and `..` then goes to the parent of what was resolved so far; a
loop of symbolic links is itself a usage error. Then each output that does
not exist yet is created empty; if any such two are now the same file
(the same device and file number), as `-o out --emit-c OUT` can be where
the file system ignores letter case, that is a usage error too. A file
created empty here is removed again if the build then ends with any
error before writing it. This is all found before anything is written.
The default output is named after the path's last component.

Two builds overlap if each starts before the other has ended. Overlapping
builds share an output if, at any moment from the start of the later one until
both have ended, the executable or the C file of one and the executable or the
C file of the other are the same file in the sense above; they then share it
for good, even if one of them replaces it. For builds that share an output it is not specified whether that
output exists afterwards and what it holds, nor whether one of them ends with
exit code 2 because another removed, replaced or wrote it. Everything else
holds for them too: when a build ends with exit code 0, each of its outputs
that it does not share is there and complete, and no build changes its source
or any other file that is neither one of its outputs nor a stored result (12.9). The caller must not name a
file as an output of one build that is, in the same sense, the source or a file of `--link` of an
overlapping one, or any other path that compiling and linking those files reads or looks for: no build detects this, and it writes the file like any output.
Apart from that, overlapping builds that share no output do not affect each
other.

The C compiler is `clang`, or the value of the environment variable `CC` if
set and not empty (used for the GCC cross-check). `CC` names one executable, as a path or
as a name looked up in `PATH`; it is not split at spaces, so it carries no
flags. The C that `--emit-c` writes is one file that includes the runtime
and compiles on its own with the flags of 14.9; linking it needs the files of `--link` too.

**12.3** Compiler exit codes: **0** success; **1** compile error (13.1), or a
layout that `fmt --check` finds wrong (16.4);
**2** usage error (bad arguments, unreadable file, an output file or
directory that cannot be created or written, standard output that `check`
cannot write, C compiler failure);
**3** internal compiler error. Any input, valid or not, must produce one of
these within the limits of 12.6; the compiler never crashes, hangs, or exits
otherwise. This covers `chidoli build`, `check`, `fmt` and the build step of `chidoli run`;
once `run` has built the program, it exits as the program does (12.1, 11.1, 11.7,
12.4, 14.10, 18.3), and a program may run forever. If the built program cannot be
started, `run` exits with code 2.

**12.4** `print` formats:

| Type | Format |
| --- | --- |
| Integers | Decimal, with `-` for negative values |
| `bool` | `true` or `false` |
| `str` | Its bytes, unchanged; a line feed or a zero byte in it too |
| `f32` | As C `printf("%.9g")` of the value converted to `double` |
| `f64` | As C `printf("%.17g")` |
| NaN (any sign or payload) | `nan` |
| Positive / negative infinity | `inf` / `-inf` |
| Negative zero | `-0` |

Each `print` writes its text followed by `\n`, and delivers that line to
standard output before it returns, in both implementations (12.5): no output
is held back, so a program that runs forever has delivered every line it
printed. If standard output cannot be written, for any reason other than an
interruption (which is retried), such as a full device or a pipe whose
reader has closed it, the program ends at once with exit code **103** and
writes nothing more; a failed write to standard error is ignored. Whether a
standard output that is already closed when a program or a command starts (`>&-` in a
shell) counts as one that cannot be written, here and in 12.3, is up to each implementation. Both
implementations ignore the signals such failures raise (`SIGPIPE`,
`SIGXFSZ`), and offer each line to standard output whole, in one write,
retrying only the part not yet written.

**12.5** Implementations and agreement.

- The **compiler** implements every rule in this document.
- The **reference interpreter** (`interp <file.chi> [--virtual-clock] [--replay <file>]`) must
  run every program the compiler accepts, without `--replay` up to the first call of an external function: instead of that call,
  after its arguments are evaluated, it writes a message to standard error and exits with code 2. Its file and options follow
  12.2 (the `.chi` name, order, repeated or unknown options, no file or
  more than one); a path with a byte below 0x20 (13.1) and an unreadable file (12.3)
  are usage errors too, and a usage error exits with code 2 before the
  program runs. It need not detect compile errors;
  its behavior on a program the compiler rejects is unspecified.
- For an accepted program run with `--virtual-clock` that calls no external function in this run, whether it declares some or not, the two must agree
  exactly on: the exit code, standard output, and the first line of standard
  error (stop code, path, line and column). The message text after the column
  may differ.
- A run that calls external functions is compared by its record. For every accepted program and every record, also if the program calls only `clock_ns()` or nothing from outside, the two must agree exactly on
  the same things when both run with `--replay` of the same record (section 18). This includes a record that ends too early, has lines left or does not fit a call (R0601, R0602), and one that 18.4 refuses before the program
  starts, with exit code 2 from both.
- Without `--replay`, such a run with `--virtual-clock` agrees up to the first call of an external function: what the interpreter has written to standard output by then is
  what the compiled program has written when it calls the function.
- Outside the agreement is only what an external function itself does, with its side effects. That the compiled program passes it the right arguments
  and takes its result rightly is tested on its own (15.7).
- Without `--virtual-clock` and without `--replay`, results that depend on `clock_ns()` values may
  differ.
- With or without it, whether and where a program ends with exit code 103
  (12.4, 18.3, 19.5) or 104 (11.7) depends on the machine, and so does what it has written
  by then. Nothing else may differ.

**12.6** Implementation limits. Exceeding any of these is error **E9001**
(compiler exit code 1), reported at the first token, or byte for the file
size, that exceeds the limit:

| Limit | Value | Checked |
| --- | --- | --- |
| Source file size | 4 MiB | Before lexing |
| Tokens in a file, not counting `NL` and the end of the file | 1,000,000 | Lexically, over the whole file |
| Identifier length | 255 characters | Lexically, over the whole file |
| Brackets `(`, `[`, `{` open at the same time | 256 | Lexically, over the whole file |
| Fields in a struct, cases in a union, arms in a `match`, parameters of a function, elements in an array literal | 65,536 each | While parsing |
| Parameters of an external function | 127 | While parsing |
| Unary operators (`-`, `~`, `not`) applied directly one to another | 256 | While parsing |
| Total size of the types of all global constants | 64 MiB | With the declarations (13.3 phase 4), at the name of the first constant in the file that makes the total exceed it |
| Columns of all column array types together | 262,144 | After all other checks (13.3 phase 7), at the word `soa` where the file first names the type that makes the total exceed it |

The three limits checked lexically are checked on the tokens the lexer of
section 2 produces when it goes on past lexical errors (13.3 phase 1):

- Comments, whitespace and newlines are as in 2.2 and 2.12; `NL` is not
  counted. Letters and digits below mean ASCII `A`–`Z`, `a`–`z` and
  `0`–`9`.
- A byte or character that is an E1001 error in 2.1, other than `_`,
  produces no token and is skipped like a space: it ends any token before
  it, and the characters on its two sides never join into one token. It is
  one byte for a byte that does not begin a valid UTF-8 character,
  otherwise the whole character (a byte order mark, a disallowed character,
  a CR not followed by LF).
- Every number, valid or not, is one token. It starts where a token starts,
  at a digit or at a `.` followed by a digit, and runs over every following
  letter, digit and `_`, every `.` that is not part of `..` or `..=`, and a `+` or
  `-` directly after an `e` or `E` unless the number starts with `0x`. So
  `123abc`, `1.foo`, `1.e5`, `1.`, `1.2.3`, `1.0e-2x` and `0x1G` are one
  token each, while `0..n` is `0`, `..`, `n` and `0x1e-3` is `0x1e`, `-`,
  `3`.
- A string literal, valid or not, is one token. It runs from its opening `"`
  to its closing one (2.14), or to the end of the line if there is none;
  nothing in it is another token, a comment or a bracket, and a byte or
  character in it that is an E1001 error does not end it.
- A `_` where a token starts begins one token that runs over the letters,
  digits and `_` that follow (`_` alone is one token). It counts toward the
  identifier length limit like an identifier.
- A character sequence of 2.10, a `&` that is E1003 by 2.10, a reserved
  word of 2.5, `;` and `/*` are one token each. After `/*` scanning goes on
  with the next character.

Each `(`, `[` and `{` adds one to the number of open brackets and each `)`,
`]` and `}` subtracts one, whatever kind of bracket is open; a closing
bracket when none is open leaves the number at zero. The bracket limit is
exceeded at the opening bracket that makes the number 257. So `))` followed
by 257 `(` is E9001 at the last `(`, and `(]` followed by 256 `(` is not.

The unary limit counts a run of prefix `-`, `~` and `not` tokens with no
other token between them, wherever they bind (3.8); it is exceeded at the
257th token of the run.

Each column array type `soa [N]T` that the file names, in any position, counts once (5.8), with one column for each field that `T`
declares, also if `N` is 0. The types count in the order of the positions where the file first names them.
Column slice types do not count.

Accepted: an identifier of 255 characters. Rejected (E9001, at its first
character): an identifier of 256 characters. With a struct `Wide` of 65,536 fields, accepted: a program that names `soa [1]Wide`,
`soa [2]Wide`, `soa [3]Wide` and `soa [4]Wide`, each as often as it likes. Rejected: one that then names `soa [5]Wide` (E9001, at the
first `soa` of this type).

With these limits, constant evaluation, type sizes and frame costs are
computed in time and memory linear in the source size. The compiler's own
resource use (excluding the C compiler) must stay below 1 GiB of memory and
60 seconds for any input within the limits. A record (18) has no limit of its own: checking and copying it takes memory that does not grow with
its size and time linear in it, which comes on top of the 60 seconds, for the compiler and the interpreter.

**12.7** `chidoli check` looks for the errors of all phases of 13.3. It has no
output files, so the checks of 12.2 on those do not apply, and it neither runs nor needs a C
compiler. If the
program has an error, it writes the same diagnostics as `build` and exits with code
1. Otherwise it writes one line to standard output for every call of `copy` in the
file, global constants and functions that are never called included, in the order of
their positions, and exits with code 0:

```text
<path>:<line>:<column>: copy of <n> bytes
```

The position is that of the name `copy`, `<path>` is as in 13.1, and `<n>` is the
size of the type copied (5.5).

Accepted, `chidoli check a.chi` writes `a.chi:3:13: copy of 16 bytes`:

```text
fn main() {
    let a: [4]i32 = [1, 2, 3, 4]
    let b = copy(a)
    print(b[0])
}
```

Rejected: the same program with `copy(a[0])` (E6002), with exit code 1 and nothing on standard
output.

**12.8** `--link <file>` of `build` and `run` adds a file to the program, in which external functions
(10.9) are looked for. It may be given several times. The end of the path says what the file is:

| End | File |
| --- | --- |
| `.c` | C source, compiled by the same C compiler (12.2) with the flags of 14.9, and with `--sanitize` those of 14.10 |
| `.o` | An object file |
| `.a`, `.so`, `.dylib`, `.tbd` | A library |

Any other end is a usage error (12.3), and so is a path that is not a regular file or cannot be read;
both are found before the source is checked. The path is never taken as an option of the C compiler, also when it starts
with `-`. The files are linked in the order in which they are given, after the program and before the
C library. If the C compiler rejects a file or the program cannot be linked, as when a declared external function is not
found or two files define the same one, that is a C compiler failure (exit code 2).

`check` has no `--link`: it does not look for the external functions.

Accepted: `chidoli run game.chi --link draw.c --link libraylib.a`. Usage errors: `--link draw.cpp`, `--link` without a file, and
`-o draw.o --link draw.o`.

**12.9** Stored results. `build` and `run` may keep what the C compiler made and use it again in a later build.
Apart from the time it takes, a build that uses a stored result cannot be told from one that does not: the diagnostics,
every output, `--emit-c` included, the exit code and the program are the same.

- Section 13 is checked, and the C made, every time. Only the C compiler, the linker and the check of frames (14.7) can be
  left out, and only a build that ends with exit code 0 stores a result.
- A result is used only if everything that it depends on is the same as when it was made: the C; the version of Chidoli; the
  options; the target; the system and its version; the C compiler, the linker and the other programs that they run; the variables of the
  environment that these read; the files of `--link`; and every other file that compiling and linking read, such as headers and
  libraries, or looked for and did not find. If the compiler cannot tell one of these for a build, or the build depends on anything else,
  such as the time through `__TIME__` in a file of `--link`, it uses and stores nothing for it.
  If one of them changes while the build runs, the build stores nothing.
- The files of `--link` and the files that they include are compared by their contents. Programs, and files that belong to the
  system or to the C compiler, may instead be compared by path, device, file number, size and both times that the system keeps: of the last change
  of the contents and of the last change of the file's status, which no program can set. A result for which one of these times is less than 10 seconds before the start
  of its build is not stored, so a later change shows in them. This takes for granted that the clock of the system is not set back so that a changed file gets
  exactly its old times again; whoever sets it back, or changes such files without the system noticing, deletes the stored results
  afterwards, when no build is running, and before the next build without `--no-cache`.
- With `--no-cache` a build uses and stores nothing.

Stored results are kept in `chidoli` in the directory that the variable `XDG_CACHE_HOME` names by an absolute path, otherwise in
`$HOME/Library/Caches/chidoli` on macOS and `$HOME/.cache/chidoli` on Linux. The compiler creates this directory for its user
alone. It uses neither this directory nor anything in it that belongs to another user, that others can write to or that is a symbolic link.
It stores a copy that it made for itself before the outputs were written, and other builds can use it only after the build has succeeded. An output (12.2) or a file of `--record` (18.1) whose path, resolved as in 12.2, is that of this directory or lies in it
is a usage error (12.3), whether or not the directory exists, also with `--no-cache` and if the compiler stores no results. So neither an output nor a record takes the place of a stored result. If the path of the directory cannot be resolved, as with a loop of symbolic links in it, nothing is refused for it, and nothing is stored or used. Together the results take at most 1 GiB; those not used for the longest time
are removed first. A stored result that is not exactly what was stored, as when something wrote to it through a hard link, is not used. If results cannot be found, read or stored for
any reason, the build goes on without them and reports nothing.

Any number of builds may use the stored results at the same time, and an output is always a file of its own, never a link to a stored one.

**12.10** Remaining checks. `chidoli check --checks` lists, besides the copies of 12.7, the checks that the C contains for a
program without errors, in the same form and all together in the order of their positions:

| Stop | Line after the position |
| --- | --- |
| R0101 | `overflow check` |
| R0102 | `zero check` |
| R0103 | `shift check` |
| R0104 | `conversion check` |
| R0201 | `bounds check` |

There is one line for each place in the file and each code with which the program can stop there (11.2), whatever the number of tests in the C;
for two codes at one place the lower one comes first. The position is that of the stop. Functions that are never called count; expressions in a constant
context (6.9) do not, because they are evaluated at compile time. Other stops are not listed.

Some checks do not exist, because of the types alone: R0101 for `/` and `%` of unsigned types and for `>>`, and
R0104 for a conversion to a float type or to an integer type that has every value of the other one. These are all. The compiler also proves the following, and leaves these
checks out of the C and the list. A **known number** is here an integer literal, with its folded sign (6.3), or the name of a global constant of an integer type (5.1); the name of a constant of a distinct type (5.15) is none.

1. R0201 in `a[k]`, if `a` has an array type of length `N` and `k` is a known number from 0 to `N - 1`.
2. R0201 in `a[i]`, if `i` is the loop variable of a `for i in k..e` around it, `k` is a known number that is not negative, and
   - `a` has an array type of a length `N` greater than 0, and `e` is a known number that is at most `N`, or the `.len` of an expression with an array type of a length of at most `N`; or
   - `a` is the name of a slice, list or string, `e` is `a.len`, and if `a` is a list, the body of the `for` has no `mut` argument that is `a`.
3. For `a / k` and `a % k`, also as `/=` and `%=`, with a known number `k`: R0102 if `k` is not 0, and R0101 if `k` is not -1.
4. R0103 for a shift, `<<=`, `>>=` and `wrapping_shl` included, by a known number less than the bit width.

Parentheses around these parts change nothing. No other check is left out of the C or the list, even if it can never fail. What the C compiler removes
afterwards is something else: the list shows the checks in the C, not those in the machine code.

Accepted, `chidoli check --checks a.chi` writes `a.chi:5:13: overflow check` and `a.chi:8:12: bounds check`:

```text
fn main() {
    let a: [4]i32 = [1, 2, 3, 4]
    var sum: i32 = 0
    for i in 0..a.len {
        sum += a[i]
    }
    let k = clock_ns() % 4
    print(a[k] / 2)
    print(a[3])
}
```

Rejected: `chidoli build --checks a.chi` (a usage error, 12.2).

**12.11** Layout. `chidoli check --layout` lists, besides the copies of 12.7 and with `--checks` the checks of
12.10, the layout (5.5, 21.2) of every struct and every union that the program declares, and of every column array
type `soa [N]T` that it names, in any position. For each type there is a line for the type and then one for each of its fields,
cases or columns, in the order of the declaration:

```text
<path>:<line>:<column>: struct <name>: size <n>, alignment <n>, padding <n>
<path>:<line>:<column>:   field <name>: offset <n>, size <n>
<path>:<line>:<column>: union <name>: size <n>, alignment <n>, padding <n>
<path>:<line>:<column>:   case <name>: offset <n>, size <n>
<path>:<line>:<column>:   case <name>: no payload
<path>:<line>:<column>: soa [<N>]<name>: size <n>, alignment <n>, padding <n>
<path>:<line>:<column>:   column <name>: offset <n>, size <n>
```

- The position of a struct, a union, a field or a case is that of its name in the declaration. That of a column
  array type and of all its columns is the word `soa` where the file names the type first; the same type (5.8) is listed once. `<N>` is
  its length as a decimal number and `<name>` the name of `T`.
- Offsets and sizes are in bytes, `<path>` is as in 13.1. The offset of a payload is counted from the start of the union.
- The padding is the size of the type without the sizes of its fields or columns, for a union without the 4 bytes of the tag and
  the size of the largest payload, 0 if no case has one. Padding inside the type of a field is not counted again.
- In a struct that holds pools, a pool counts with the size 40 and the alignment 8 (5.11).

The lines of one type stand together. These groups, and the lines of 12.7 and 12.10, are in the order of the position of their first line.
Predeclared types, `Option` and `Result` have no group of their own, but a column array type
whose element type is predeclared, such as `soa [4]Vec2`, has one. A program without errors that declares no struct and no
union and names no column array type has no such lines.

Accepted, `chidoli check --layout a.chi` writes the lines after the program:

```text
struct Tile {
    kind: u8
    height: f32
}

union Shape {
    Circle(f64)
    Nothing
}

fn main() {
    let tiles: soa [3]Tile = zeroed()
    print(tiles.len)
}
```

```text
a.chi:1:8: struct Tile: size 8, alignment 4, padding 3
a.chi:2:5:   field kind: offset 0, size 1
a.chi:3:5:   field height: offset 4, size 4
a.chi:6:7: union Shape: size 16, alignment 8, padding 4
a.chi:7:5:   case Circle: offset 8, size 8
a.chi:8:5:   case Nothing: no payload
a.chi:12:16: soa [3]Tile: size 16, alignment 4, padding 1
a.chi:12:16:   column kind: offset 0, size 3
a.chi:12:16:   column height: offset 4, size 12
```

Rejected: `chidoli build --layout a.chi` (a usage error, 12.2).
