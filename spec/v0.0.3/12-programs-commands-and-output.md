# 12. Programs, commands and output

**12.1** A program is one `.chi` file. Execution starts with a call of `main`. When
that first call returns, standard output is flushed and the program exits
with code **0**. Later calls of `main` are ordinary.

**12.2** Commands:

| Command | Meaning |
| --- | --- |
| `chidoli build <file.chi> [-o <exe>] [--emit-c <file.c>] [--link <file>]... [--sanitize] [--virtual-clock]` | Compiles to an executable. Default output: the file name without `.chi`, in the current directory. `--emit-c` also writes the generated C. `--link` adds a file with external functions (12.8). `--sanitize` builds with sanitizers (14.10). `--virtual-clock` selects the virtual clock (10.4) |
| `chidoli run <file.chi> [--link <file>]... [--sanitize] [--virtual-clock]` | Builds into a temporary directory and runs the program, passing through its standard output, standard error and exit code |
| `chidoli check <file.chi>` | Reports the compile errors that `build` would, or lists the copies (12.7). Builds nothing |
| `chidoli fmt [--check] <file.chi>` | Writes the canonical layout into the file. With `--check`, only says whether the file has it (16.4) |

A `<file.chi>` path whose last component is not one or more characters
followed by `.chi` is a usage error (12.3). Options and the file may come
in any order after the command; each option but `--link` may be given at most once, and
each only with a command that lists it.
`-o`, `--emit-c` and `--link` take the next argument as their value, whatever it is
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
or any other file that is not one of its outputs. The caller must not name a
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
12.4, 14.10), and a program may run forever. If the built program cannot be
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
- The **reference interpreter** (`interp <file.chi> [--virtual-clock]`) must
  run every program the compiler accepts, up to the first call of an external function: instead of that call,
  after its arguments are evaluated, it writes a message to standard error and exits with code 2. Its file and options follow
  12.2 (the `.chi` name, order, repeated or unknown options, no file or
  more than one); a path with a byte below 0x20 (13.1) and an unreadable file (12.3)
  are usage errors too, and a usage error exits with code 2 before the
  program runs. It need not detect compile errors;
  its behavior on a program the compiler rejects is unspecified.
- For an accepted program that calls no external function in this run, with `--virtual-clock`, the two must agree
  exactly on: the exit code, standard output, and the first line of standard
  error (stop code, path, line and column). The message text after the column
  may differ.
- What an external function does, and everything that depends on it, is outside the agreement.
- Without `--virtual-clock`, results that depend on `clock_ns()` values may
  differ.
- With or without it, whether and where a program ends with exit code 103
  (12.4) or 104 (11.7) depends on the machine, and so does what it has written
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
| Unary operators (`-`, `~`, `not`) applied directly one to another | 256 | While parsing |
| Total size of the types of all global constants | 64 MiB | With the declarations (13.3 phase 4), at the name of the first constant in the file that makes the total exceed it |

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

Accepted: an identifier of 255 characters. Rejected (E9001, at its first
character): an identifier of 256 characters.

With these limits, constant evaluation, type sizes and frame costs are
computed in time and memory linear in the source size. The compiler's own
resource use (excluding the C compiler) must stay below 1 GiB of memory and
60 seconds for any input within the limits.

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
