# 16. Canonical layout

**16.1** There is one canonical layout for chidoli source. It is applied by
the official formatter, `chidoli fmt`, which is the first item of v0.0.2 and
has no options. v0.0.1 implementations do not provide `fmt`, and the compiler does
not reject code that differs from the canonical layout only in ways sections
2 and 3 allow. Samples, tests and generated code use it.

**16.2** Rules:

| Item | Canonical form |
| --- | --- |
| Line endings | LF. The file ends with exactly one newline. No trailing spaces |
| Indentation | 4 spaces per block level, never tabs. A continuation line (2.12) is indented 4 more spaces than the line that starts the statement, or the list element it belongs to; each element line of a multi-line list is indented 4 more spaces than the line with the opening bracket, and the closing bracket is back at that line's indentation |
| Block braces | For blocks and struct bodies: `{` at the end of the line, after one space. A non-empty body's `}` on its own line, except `} else {` and `} else if c {`. A body with no statements, fields or comments is `{}`; a body with only comments is laid out like a non-empty one |
| Blank lines | Between two consecutive top-level declarations, also when comments stand there, only the first blank line is kept; if there is none, one is added after the earlier declaration's last line, unless both are global `let`s. At most one anywhere else. None right after `{` or right before `}` |
| Spaces | These apply between two tokens on the same line; a line never ends with a space. One space on each side of binary operators, `and`, `or`, `=`, `op=` and `->`. None around `..` (`0..n`) and `.`. One space after `,` and `:`, none before them. None just inside `( )`, `[ ]` and the `{ }` of a struct literal. None between a function or type name and the `(` of a call, conversion or function declaration (`fn f()`) or the `{` of a struct literal. None after unary `-` and `~`. Wherever removing a space would make two tokens lex differently, one space is kept (`- -1`, never `--1`; `1 .foo`, never `1.foo`); one after `not`. One space after a keyword other than `true` and `false` when a token follows it on the same line, and one before `in` and `else`; the rules for `,`, `)` and `]` above take precedence. None between `]` and the element type in `[N]T`, nor before the `[` of an index (`a[i]`) |
| Lists | A list on one line has no final `,`. In a list that spans lines, each element starts on its own line, and there is a final `,` |
| Comments | `//` followed by one space unless the comment is empty (a space is inserted if missing). Trailing spaces are removed. An end-of-line comment is separated from code by two spaces. Comment text is otherwise kept as written |
| Literals and names | Kept exactly as written |

**16.3** Guarantees of `chidoli fmt`:

- It accepts only files with no lexical or syntax error; otherwise it reports
  the error as the compiler would and changes nothing.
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
  statements, fields or comments into
  `{}`.

Take a file of 1,048,570 lines `//x` followed by a line `fn main() {}`, all
ending in LF: 4,194,293 bytes, within 4 MiB. Rejected (E9001 at line 1,
column 1, exit code 1, the file unchanged): formatting puts a space after
each `//`, so the output would have 5,242,863 bytes. Accepted: the same
file with all but one `//x` line removed; only that line changes, to
`// x`.
