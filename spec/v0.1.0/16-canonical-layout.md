# 16. Canonical layout

**16.1** There is one canonical layout for Chidoli source. It is applied by
the official formatter, `chidoli fmt`, and nothing changes it: there are no
settings. The compiler does
not reject code that differs from the canonical layout only in ways sections
2 and 3 allow. Every limit holds for the text as it is, whatever its layout. Samples, tests and generated code use it.

**16.2** Rules. Whatever none of them asks to change stays as it is in the file:
every line break, every blank line, and the place of every comment among the
tokens and other comments, on a line of its own or at the end of one.

| Item | Canonical form |
| --- | --- |
| Line endings | LF. A file with a token or a comment ends with exactly one newline; any other file has no bytes. No line ends with a space, a blank line has no characters, and there is no tab outside comments |
| Indentation | 4 spaces per block level, never tabs. A continuation line (2.12) is indented 4 more spaces than the line that starts the innermost statement, top-level declaration, struct field, case, arm or element of a multi-line list it belongs to; the first line of each element of a multi-line list is indented 4 more spaces than the line with the opening bracket (its other lines are continuation lines), and the closing bracket is back at that line's indentation, which comes before the other rules. A line with only a comment is indented like the next line with code, or 4 more spaces if that line starts with `}`, `)` or `]`; with no code after it, not at all |
| Block braces | For blocks and the bodies of a struct, a union and a `match`: `{` at the end of the line, after one space. A non-empty body's `}` on its own line, except `} else {` and `} else if c {`. A body with no statements, fields, cases, arms or comments is `{}`; a body with only comments is laid out like a non-empty one. A comment between the `{` and the `}`, also one on the line of the `{`, is in the body |
| Blank lines | Between two consecutive top-level declarations, also when comments stand there, only the first blank line is kept; if there is none, one is added after the earlier declaration's last line, unless both are global `let`s or both imports. Anywhere else, several in a row become one, one stays, and none is added. None at the start of the file, directly after a line whose last token is `{`, `(`, `[` or `@noalloc` (a comment may follow it), or directly before a line whose first token is `}`, `)` or `]` |
| Spaces | These apply between two tokens on the same line; a line never ends with a space. One space on each side of binary operators, `and`, `or`, `=`, `op=` and `->`. None around `..` (`0..n`) and `.`. One space after `,` and `:`, none before them. None just inside `( )`, `[ ]` and the `{ }` of a struct literal. None before `?`, and after it as after a name. None between a name and the `(` of a call, conversion, payload (`Circle(f32)`, `Shape.Circle(r) {`), function declaration (`fn f()`; with type parameters, none between their `]` and the `(` either: `fn f[T](x: ref T)`) or `arena` statement (`arena frame(64) {`) or the `{` of a struct literal. None after unary `-` and `~`. Wherever removing a space would make two tokens lex differently, one space is kept (`- -1`, never `--1`; `1 .foo`, never `1.foo`); one after `not`. One space after a keyword other than `true` and `false` when a token follows it on the same line, and one before `in`, `else` and the `fn` of an external function; the rules for `,`, `)` and `]` above take precedence. None between `]` and the element type in `[N]T` and `[]T`, nor before the `[` of an index (`a[i]`) or of `List[T]`, `Option[T]`, `Result[T, E]`, `Pool[T]`, `Map[K, V]`, `Handle[T]`, type parameters and type arguments |
| Lists | A list (3.11) on one line has no final `,`. In a list that spans lines, each element starts on its own line, and there is a final `,` |
| Comments | Spaces at the end of a comment are removed, but not tabs. If anything is then left after `//` and it does not start with a space, one is inserted. The text is otherwise kept as written, with any further spaces at its start. An end-of-line comment stays after the token it follows, separated from it by two spaces |
| Literals and names | Kept exactly as written |

Accepted by `fmt --check` (16.4), with continued declarations and lines with
only a comment:

```text
struct Point {
    x:
        // Metres.
        i32
    // No other field.
}

fn
    main() {
    let a = 1 +
        2
    print(a)
}
```

Accepted too:

```text
union Shape {
    Circle(f32)
    Nothing
}

extern "draw" fn draw(size: f32)

fn show(shape: Option[Shape]) -> Option[f32] {
    defer print("shown")
    match shape? {
        Shape.Circle(r) {
            draw(r)
            return Some(r)
        }
        Shape.Nothing {}
    }
    return None
}

fn main() {}
```

Rejected: in this file `Circle (f32)`, `shape ?`, `match shape?{` or `Option [f32]`. Rejected: the first file with `i32` indented by 4 or by 12 spaces, or with
`main` not indented, with a blank first line, or with a tab after a `}`.

**16.3** Guarantees of `chidoli fmt`:

- It accepts only files with no error of phases 1 to 3 of 13.3 (limits, lexical and
  syntax errors); otherwise it reports the error as the compiler would and
  changes nothing.
- If its output would break a limit of 12.6 that the input meets, it
  reports **E9001** for that limit, anchored at line 1, column 1, with
  exit code 1, and changes nothing.
- Meaning is preserved: the token sequence, including the `NL` tokens of
  2.12, and the text of every comment are the same before and after, except
  that a final `,` is removed from a list written on one line, and except the
  space after `//` and trailing spaces in comments.
- It is idempotent: formatting its own output changes nothing.
- It never joins or splits lines of code, except to put the elements of a
  multi-line list each on its own line and to join a body `{` … `}` with no
  statements, fields, cases, arms or comments into
  `{}`.

Take a file of 1,048,570 lines `//x` followed by a line `fn main() {}`, all
ending in LF: 4,194,293 bytes, within 4 MiB. Rejected (E9001 at line 1,
column 1, exit code 1, the file unchanged): formatting puts a space after
each `//`, so the output would have 5,242,863 bytes. Accepted: the same
file with all but one `//x` line removed; only that line changes, to
`// x`.

**16.4** `chidoli fmt <file.chi>` replaces the contents of the file with its
canonical layout. For a file that already has it, it writes nothing, needs no
permission to write and exits with code 0. Otherwise it writes the new
contents to a new file in the same directory, with the permission bits, owner and group of the old one,
and then gives it the old one's name. If `fmt` may not write to the old file itself, or any step
fails (setting the owner or group included), the exit code is 2, the old file stays as it was and the new file, if it
was made, is removed again. Entries of an access control list that the new file
takes from its directory, other than those its permission bits stand for, are removed as one of
these steps, before anything is written to it, so the file that gets the old one's name has none. If the path is a
symbolic link, all this is about the file it leads to, and the link stays. Other hard
links to the old file keep its old contents. If the old file has an access
control list entry other than those its permission bits stand for, `fmt` does
not replace it: the exit code is 2 and the file stays as it was. The entries
are counted, not their effect, so one that grants only what the permission
bits already grant counts too. On Linux these are all entries of the access
list except those of the owner, the owning group and other, so a mask entry
counts; on macOS, every entry of the extended list. A file on a system or file system
without access control lists has none.

`chidoli fmt --check <file.chi>` writes to no file. It exits with code 0 if the
file has the canonical layout, byte for byte. If not, it exits with code 1 and
writes one line to standard error, with the line of the file that holds the first byte
that differs, or its last line if the file is only too short:

```text
layout <path>:<line>: <message>
```

`<path>` and `<line>` are as in 13.1, and the same file gives the same line every time.

Both report the errors of 16.3 in the same way. Other errors of the program, such as
a wrong type, are not looked for.

For a file `a.chi` with the lines `fn main() {`, `  print(1)` and `}`: `fmt --check`
writes `layout a.chi:2: ` and a message, and exits with code 1; `fmt` changes the
second line to `    print(1)`, and after that both exit with code 0 and change
nothing.
If `a.chi` also has an access control list entry that denies some other user
reading it, `fmt` exits with code 2 and changes nothing, and `fmt --check`
still exits with code 1; once the file has the canonical layout, `fmt` exits
with code 0 with the entry in place.
If instead only the directory of `a.chi` has an entry that new files in it take,
`fmt` changes the file and exits with code 0, and `a.chi` still has no such entry.
