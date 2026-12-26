# 23. Modules

**23.1** Modules. A file is a **module**. The file given to the command is the **main module**; every other one is
reached by an import and has the name that the import gives. `import level`, at the start of a file before every other
declaration, names the file `level.chi` in the directory of the main module: the path given to the command up to and with its
last `/`, or the current directory if it has none. The path of that file, for reading and in every message, is this
directory part as it was given, followed by `level.chi`. If that is the path of the main module, the import names the main module,
which no module may import (23.7).

A **program** is the main module with every module that it reaches, directly or through others. Each module belongs to it once,
however many files import it, and is checked in full, used or not.

Accepted, with `chidoli run game/main.chi`; it prints `7`. `game/main.chi`:

```text
import score

fn main() {
    print(score.total(3, 4))
}
```

`game/score.chi`:

```text
pub fn total(a: i64, b: i64) -> i64 {
    return a + b
}
```

Rejected: `import "score"`, `import game.score`, `import score, level` and `import score as s` (E2001, at the string, the `.`, the
`,` and the `as`), an `import` that stands after a declaration of another kind (E2001 at `import`), and `score.total(3, 4)` in a file without
`import score` (E2002, 3.2).

**23.2** Finding the file. The directory must have an entry whose name is, byte for byte, the name of the module followed by
`.chi`, also where the file system does not tell upper-case from lower-case letters. Otherwise each import of this name is error **E3008**. An entry that is there but is not a file that
can be read, and a directory that cannot be read, are usage errors (12.3). A symbolic link is followed to read the file; two
names are two modules, even if they lead to the same file.

Accepted: `import score` with `score.chi` beside the main module. Rejected: `import score` with only `Score.chi` or
`lib/score.chi` there (E3008 at `score`).

**23.3** The order of a program. The modules of a program have this order: the main module first; then, for each module in this order, the
modules that it imports, in the order of its imports, without those that already have a place. So with `import a` and
`import b` in the main module and `import c` in `a`, the order is main, `a`, `b`, `c`.

- The files are read in this order, each one checked for errors of phases 1 to 3 (13.3) before the next is read. The first
  file that cannot be read, or has such an error, is the only thing reported.
- Where another section orders or compares positions "in the file", or takes the first of something in it, the position is that in the program: first
  by module, then by line and column. This holds for the order of diagnostics (17) and of the lists of `check` (12.7, 12.10, 12.11), for anchors,
  and for the limits of 12.6. What is **visible** in a file is not changed by this.
- Size and tokens (12.6) are counted over the program: its files have at most 4 MiB and 1,000,000 tokens together, and the
  file that makes a total exceed its limit has the error. A program has at most 1,024 modules; **E9001** is reported at the
  name in the first import that names one more, as an error of phase 3 of the file with that import. Counted are the main module, once, and each
  other name that is looked for (23.2, 23.4), whether its file exists or not. The other limits of phases 1 to 3
  hold for each file alone, those of phases 4 and 7 for the program.

Accepted: a program of 1,024 modules. Rejected: one more (E9001). With a syntax error in `a` and in `b` above, only that of `a` is reported.

**23.4** Names of a module. In a file, the name after an `import` is a **module name**, in the whole file. It counts among the top-level
declarations for 4.1 (snake_case, E3003) and for E3002: it is not a predeclared name (2.6), no two imports or other top-level
declarations of the file have the same name (4.2), and no local has it (4.4). An import with E3002 or E3003 is not looked for (23.2),
but its name stays a module name for the grammar (3.23).

A declaration of another module is named by the module name, `.` and its name: `score.total`. This is the only way: its
name alone means nothing in this file, and there is no such form for the declarations of the file itself. Such a pair is a **name** wherever this specification speaks
of the name of a function, type or global constant, that of the union in a `case_value` or a pattern too, not a field access: so `score.limit` is a constant expression (6.9) in
`[score.limit]i32`, and in 30.1 it is the name of a global constant, with its value as the range.

- A pair whose second name is no top-level declaration of that module is error **E3001**.
- A pair in the wrong role is **E3005** (4.6), and so is a module name without a `.` after it.
- Module names and imported modules of another module cannot be reached: with `import a` in `score`, `score.a` is E3001.

In a pattern (7.10) the pair is resolved first. If it has one of these errors or that of 23.5, only this is reported, and the pattern
counts as one with E4024 for the other rules of 7.10, as does one whose pair is doubtful (23.11), without any error of its own. Otherwise the union is compared by its declaration (23.9): a pattern with another
union, and one with a pair for an `Option` or a `Result`, is E4024. Only then is the case looked for.

In a constant expression a call with a pair is looked at first: if the pair names a distinct type, visible or not, the rules here and in 5.15
hold; otherwise the call is E7002 alone (6.9), at the second name, also if nothing has this name or it is private. A call with a doubtful pair (23.11) gives no error of its own, but
its arguments are checked as usual (13.3), whatever the pair would name: with no file `lost.chi`, `let n: i64 = lost.f(missing)` after `import lost` has E3008
at `lost` and E3001 at `missing`.

Fields, cases, payloads and locals have no module: `p.score` is a field, whatever is imported.

Accepted: `let n = score.total(1, 2)`, `let p: shapes.Point = shapes.Point{x: 1, y: 2}`, `match read() {` with an arm
`level.LoadError.NotFound {`. Rejected: `score.sum(1, 2)` (E3001 at `sum`), `total(1, 2)` (E3001), `let s = score` and
`let f = score.total` (E3005 at `score` and `total`), `let score = 1` in a function, `import print`, a second `import score` and `fn score() {}` beside
`import score` (E3002), `import Score` (E3003).

**23.5** Visibility. A declaration with `pub` is **visible** to other modules; one without it is **private**. A pair that names a private
declaration is error **E3010**. In its own file `pub` changes nothing, and it may stand in the main module. The fields of a visible struct and the
cases of a visible union can be used wherever a value of the type is.

A file may have a value of a type that it does not name or import: with `pub fn read() -> level.LoadError` in `io`, a file that imports only
`io` can call it and pass the result on. To write the type or a case it imports `level`.

Accepted: `score.total(1, 2)` with `pub fn total`. Rejected (E3010 at `total`): the same with `fn total`.

**23.6** No private type in what is visible. The types of the fields of a visible struct, of the payloads of a visible union, of the
parameters and the result of a visible function or external function, and of a visible global constant contain no private type.
Otherwise error **E3011**. What counts is the type itself, whether it is written or follows from a value: it, its element types and its types in
brackets, that of a `Handle` too, and so on inwards. A named type met there must be visible; what it contains itself is checked at its own
declaration. A type parameter (24.1) counts as visible, and type arguments that only a use has are not looked at, so a caller may give private types. The length of an array may use a private constant, and the body of a function and the value of a constant may use
anything.

Accepted:

```text
let size = 4

struct Cursor {
    at: i64
}

pub struct Grid {
    cells: [size]i32
}

pub fn first(g: ref Grid) -> i32 {
    let c = Cursor{at: 0}
    return g.cells[c.at]
}

fn main() {}
```

Rejected, with this `Cursor`: `pub fn start() -> Option[Cursor] {` (E3011 at `Option`), `pub struct Page {` with the field
`c: Cursor` (E3011 at that `Cursor`), and `pub let origin = Cursor{at: 0}` and
`pub let start = Some(hidden)` with `let hidden = Cursor{at: 0}` (E3011 at `origin` and `start`).

**23.7** No circle. A module does not import itself, directly or through others; so none imports the main module. Otherwise error **E3009**.
Modules that all reach each other form one circle together, as many of them as there are, with one error: at the name in the first
import, in the order of 23.3, that stands in one of them and names one of them.

Accepted: `a` and `b` both import `c`. Rejected: `import main` in `main.chi` (E3009 at that `main`, and E3002 at the `main` of `fn main`), and `import b` in `a` and `import a` in `b` (E3009 at `b` in `a`, if the main
module imports `a` first).

**23.8** `main`. The rule 4.7 and what 13.3 and 17 say of a missing or wrong `main` are about the main module alone, and about its declarations
other than imports. In any other module, each top-level declaration other than an import that is named `main` is error **E3006**, at that name.

Rejected: `fn main() {}` in `score.chi` (E3006 at that `main`). Accepted: a field `main` there.

**23.9** Types. A type is its declaration: `a.Point` and `b.Point` are two types, however alike, and `a.Point` is the same type in
every file (5.8).

Accepted: in the main module, `b.show(p)` with `p: a.Point`, if `b` imports `a` and has `pub fn show(p: a.Point)`.
Rejected: the same if `b` declares its own `Point` and has `pub fn show(p: Point)` (E4001 at `p`).

**23.10** External functions. Two modules may each declare an external function with the same name in C (4.8), if both have the same types of parameters with the same modes
in the same order and the same result type; otherwise the later one is error **E3007**. Within one file a second declaration
is still E3007. All of them stand for one function in C (10.9, 19).

Accepted: `extern "abs" fn absolute(x: i32) -> i32` in `a` and `extern "abs" fn size_of(n: i32) -> i32` in `b`.
Rejected: `extern "abs" fn size_of(n: i64) -> i64` in `b` (E3007 at the string in `b`).

**23.11** Several errors. In section 17 an import is a declaration. Which names are doubtful is found by 17.2 for each module by itself: if `total` in
`score` is, `score.total` is doubtful in every file that imports `score`, and a `total` of another module is not. A predeclared name is doubtful only in the file
that tries to declare it. Every pair with the module name of an import that has an error is doubtful too, in the file of that import. For this, each import in a circle of 23.7 that names a module of the same
circle has an error, though only one is reported. The circles of 5.4 and 6.10 are found before, through these pairs too: E3009 takes none of
their errors away, and 13.3 and 17.1 choose among those of one declaration as always. A pair with E3001, E3005 or E3010 is unknown (13.3), as a name is.

Rejected. With no file `lost.chi`, the only error is E3008 at `lost`:

```text
import lost

fn main() {
    let n: i32 = lost.count(1, true)
    print(n)
}
```

**23.12** Anchors. In 13.3, 11.2, 24, 29 and the lists of 12, "the name" of what a pair names is its second name, and "the first token" of an
expression, a type, a pattern or a target that begins with a pair is the module name.

| Code | Anchor |
| --- | --- |
| E3008, E3009 | The name in the import |
| E3010 | The second name of the pair |
| E3011 | The first token of the type in the declaration, or the name of a constant without a declared type |

With `pub fn twice(n: i64) -> i64` in `score`: `let a = score.twice(true)` is E4001 at `true`, `let a = score.twice()` is E4007 at `twice`,
`let b: bool = score.twice(1)` is E4001 at `score`, and a stop of the stack budget (R0401) at `score.twice(1)` is at `twice`,
and so is, for a generic `twice`, the origin of its use (24.6).
A stop in the body of `twice` has the path of `score.chi`. Accepted: `let b: i64 = score.twice(1)`.

**23.13** Codes and help texts, beside 13.4 and 13.5:

| Code | Rule | Meaning |
| --- | --- | --- |
| E3006 | 23.8 | `main` outside the main module |
| E3008 | 23.2 | No file for an import |
| E3009 | 23.7 | Modules import each other in a circle |
| E3010 | 23.5 | Private declaration of another module |
| E3011 | 23.6 | Private type in a visible declaration |

| Trigger | Code | Help |
| --- | --- | --- |
| `x.f(...)` with a single identifier `x` where `import x` would have none of the errors E3002 and E3003, after the text of 13.5; not where 13.5 has a text for `.len()` | E2002 | To call a function of the file `x.chi`, write `import x` at the top of this file. |
| `import` followed by anything but a name, or a name followed by `.`, `,` or a name | E2001 | Write one import on each line, with the name of the file without `.chi`: `import level`. |
| `import` after another declaration | E2001 | Imports stand first in the file. |
| No file for an import | E3008 | The path at which the file is expected. |
| A private declaration | E3010 | Write `pub` before its declaration in the other file. |
| A private type in a visible declaration | E3011 | Write `pub` before the declaration of the type, or leave it out here. |

**23.14** Commands. `build`, `run`, `check` and the interpreter take the main module and find the others.

- Where section 12 or 18.1 forbids that an output or a record is the source, this holds for the file of every module. All files are read
  (23.3) before any output or record is created or changed. Then an output or a record that is the file of a module other than
  the main one is a usage error, found before the errors of phase 4.
- The hash of a record (18.2) is the SHA-256 of this text: one line for each module in the order of 23.3, with the SHA-256 of the
  bytes of its file in 64 lower-case hexadecimal digits, for every module but the main one then a space and its name, and an LF.
- `chidoli fmt` works on the one file that it is given and opens no import. So it needs no other file to be there, reports only errors of this
  file, and does not count modules; the limits of 12.6 are those of this file.
- In the lines of 12.11, the element type of a column array is written with its module, unless that is the main one: `soa [8]shapes.Point`.

Accepted: `chidoli fmt main.chi` with `import lost` and no such file. Rejected: `chidoli build main.chi -o score.chi` with
`import score` (a usage error, and `score.chi` is unchanged).

**23.15** Translation to C. The program becomes one C file (14). A top-level declaration `name` of a module `m` other than the main one has the C name
`chdu_m__name`, but for the types of 27.5. No identifier of 4.1 has two `_` in a row, so no two names of 14.2 are the same. An external function is declared once
(19.1), however many modules declare it.

Each place that can stop gives `chd_stop` (14.8) also the path (23.1) of the module in whose text it stands, or a number for it; so the
`<path>` of 13.2 is that of the module with the call, for a stop at a call.

The C and the program do not depend on whether a function stands in one module or another, but for names, paths and positions.
The examples of 23.1 and 23.9 apply to this translation.
