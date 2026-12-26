# 2. Source text and tokens

**2.1** A source file is UTF-8 text with the extension `.chi`. A line ends
with LF or CRLF; the CRLF pair counts as one newline. Only comments and
string literals (2.14) may contain non-ASCII characters. Each of these is
error **E1001**:

- anywhere, including comments and string literals: bytes that are not valid
  UTF-8; a CR not followed by LF; an ASCII control character (0x00–0x1F and
  0x7F) other than tab, LF and the CR of a CRLF;
- outside comments: a byte order mark (including at the start of the file
  and in a string literal);
- outside comments and string literals: any other non-ASCII character;
- in a string or byte literal: a tab (write `\t`).

Spaces and tabs are whitespace, and LF and CRLF end a line (2.12). Every
other ASCII character outside comments, string and byte literals begins a token of
2.3–2.9, 2.14 or 31.1 or is covered by 2.3 (`_`), 2.10 or 2.11, so no further case
is needed. Where 2.7 or 2.8 give a more specific
code for the same characters (a `_` inside a number, as in `1_`), that code
is reported instead of E1001.

Accepted: `let a = 3 * 4  // 3 × 4`, `print("3 × 4")`.
Rejected: `let a = 3 × 4` (E1001).

**2.2** Comments start with `//` and run to the end of the line. There are no
block comments: `/*` outside comments, string and byte literals is error
**E1006**. Inside a string or byte literal `//` starts no comment. Inside a comment
only the checks of 2.1 that say "anywhere" apply; nothing else is recognized,
so `// /* ; && mut` is an ordinary comment. A comment is not a token and never
changes where statements end (2.12).

Accepted: `let n = 1  // /* not a block comment`, `print("a // b /* c")`.
Rejected: `let n = 1 /* one */` (E1006).

**2.3** Identifiers match `[A-Za-z][A-Za-z0-9_]*`. An identifier that begins
with `_`, including `_` alone, is error **E1001**.

Accepted: `let x_1 = 0`, `struct Tile2`.
Rejected: `let _x = 0` (E1001).

**2.4** Keywords:

```text
fn struct let var if else for in break continue return and or not true false
ref mut arena match type distinct defer union extern soa resource move import pub
```

**2.5** Words reserved for later versions or deliberately absent. Using any
of them as a token is error **E1004**, with the help text from section 13.5
where one is listed:

```text
enum module
while loop do switch case null nil self impl trait const static
```

Accepted: `let nil_count = 0`, `struct Module`.
Rejected: `while x > 0 {` (E1004), `const size = 4` (E1004).

**2.6** Predeclared names. These are not keywords, but cannot be used as the
name of a function, struct, union, distinct type, resource, global constant, module (23.4), parameter,
local, loop variable, payload or arena (**E3002**). The names of fields and of
the cases of a union are exempt (4.1):

```text
i8 i16 i32 i64 u8 u16 u32 u64 f32 f64 bool str Arena List
Option Result Some None Ok Err ok_or Pool Handle Vec2 Vec3 Vec4
print assert select copy zeroed filled clock_ns
wrapping_add wrapping_sub wrapping_mul wrapping_neg wrapping_shl
checked_add checked_sub checked_mul checked_div checked_rem
saturating_add saturating_sub saturating_mul
alloc_zeroed alloc_filled alloc_list append clear copy_string is_utf8
alloc_pool insert get set remove handle_at
Map alloc_map put
dot cross sqrt
f32x4 f32x8 boolx4 boolx8 load4 load8 store4 store8
any_of all_of count_of
```

Accepted: `let print_count = 0`, a struct field `dot: bool`, a case
`None` of a union.
Rejected: `let print = 1` (E3002), `fn append() {}` (E3002),
`struct List {` (E3002), `let get = 0` (E3002), `struct Pool {` (E3002),
`struct Vec2 {` (E3002), `fn dot() {}` (E3002).

**2.7** Integer literals: decimal (`0`, `42`), hexadecimal (`0x1F`), binary
(`0b1010`). Hex digits may be upper or lower case; prefixes are lower case.
`_` may appear only between two digits (`1_000_000`; `1__2`, `1_` and `0x_1`
are E1002). A decimal literal with more than one digit cannot start with `0`
(`01` is E1002). A prefix with no digits (`0x`), a
digit outside the base (`0b2`), and a literal immediately followed by a
letter, digit or `_` that is not part of it (`123abc`, `0x1G`) are error
**E1002**. A literal whose value exceeds 2^64 − 1 is error **E1007**.

Accepted: `let n = 1_000`, `let m: u64 = 0xFFFF_FFFF_FFFF_FFFF`.
Rejected: `let n = 1_` (E1002), `let m: u64 = 0x1_0000_0000_0000_0000`
(E1007).

**2.8** Float literals: decimal digits, `.`, decimal digits, optionally
followed by an exponent `e` or `E`, an optional sign, and decimal digits
(`1.0`, `0.016`, `6.02e23`, `1.5e-3`). Digits are required on both sides of
the `.` and after the exponent marker. The digits before the `.` follow the
leading-zero and `_` rules of 2.7, not its range (`01.0` is E1002); `_`
may appear between two digits in
any part (`1_000.5`). `1.`, `.5`, `1e5`, `1.0e` and
hexadecimal floats are error **E1002**, as is a float literal immediately
followed by a letter, digit or `_` that is not part of it. After the digits
of a number, the longest match of 2.9 applies: `..=` is E1003 (2.10), `..` is the range token (`0..n` is `0`, `..`, `n`); a single `.`
followed by a digit continues a float literal; a single `.` followed by
anything else is E1002 (`1.`, `1.foo`, `1.e5`). A number runs as far as
12.6 says, so `1.2.3` and `0b1.0` are one number each and E1002 at their
first character (13.3), and only a number that is valid as a whole is
checked against 2^64 − 1 (E1007).

Accepted: `let dt = 0.016`, `let big = 6.02e23`.
Rejected: `let dt = .016` (E1002), `let big = 6e23` (E1002).

**2.9** Operators and punctuation:

```text
+  -  *  /  %  &  |  ^  ~  <<  >>
== != <  <= >  >=
=  += -= *= /= %= &= |= ^= <<= >>=
(  )  [  ]  {  }  ,  :  .  ..  ->  ?
```

The lexer always takes the longest token that matches, including the
sequences of 2.10 (`<<=` before `<<` before `<`; `..=` before `..` before `.`;
`--` before `-`; `?.` and `??` before `?`). So `a--b` is error E1003 (`--`); write `a - -b`.

Accepted: `let d = a - -b`, `x <<= 1`.
Rejected: `let d = a--b` (E1003).

**2.10** These character sequences are error **E1003**, with the help text
from section 13.5 where one is listed: `&&`, `||`, `!` (not followed by `=`), `++`, `--`, `:=`,
`..=`, `?.`, `??`, `@` (except in the mark `@noalloc`, 29.1), `$`, `#`, `` ` ``, and `\` outside a string or byte literal. Inside a
string or byte literal (31.1) none of them is an error of this rule. A `&` is also error **E1003**
when the token before it (counting the `NL` of 2.12) is not an identifier, a
literal, `true`, `false`, `)`, `]`, `}` or `?`, or when there is no token before it — that is, when it cannot be the binary
operator, as in `f(&x)` or `f(&mut x)`. This is a lexical error, so it is
reported before the `mut` that follows it.

Accepted: `if a != b and not c {`, `let m = x & 0xFF`,
`let m = read()? & 0xFF`.
Rejected: `if a && b {` (E1003), `f(&x)` (E1003), `let n = find(a)?.len` (E1003
at the `?.`; give the value a name first).

**2.11** `;` is error **E1005**, wherever it appears outside a comment, string or byte literal.
Statements are separated by newlines only; there is no optional semicolon.

Accepted: `let x = 1  // a ; in a comment is allowed`.
Rejected: `let x = 1;` (E1005).

**2.12** Automatic terminators. When the lexer reaches a newline or the end
of the file, it inserts a terminator token `NL` if the last token on the
line is one of: an identifier, an integer, float, string or byte literal, `true`, `false`,
`break`, `continue`, `return`, `)`, `]`, `}`, `?`, `@noalloc`. A comment at the end of a line
is ignored: the last token before it decides. Lines that are blank or contain
only a comment insert nothing. The file need not end with a newline.

Consequences:

- A line that ends with a binary operator, `and`, `or`, `not`, `=`, an `op=`,
  `,`, `(`, `[` or `{` continues on the next line.
- A line that ends with a complete operand inserts `NL`. A statement or
  top-level declaration that then starts with a token of 3.11 case 1 is
  E2007. A line that continues a statement may start with `-`, `~` or
  `not`.
- Inside parentheses, brackets and struct-literal braces, a line that ends
  with one of the tokens above inserts `NL`, which is E2007 (3.11). So break
  such a line after `(`, `[`, `{`, `,`, `:` or an operator. A list whose closing bracket is on a later line
  than its opening bracket puts `,` after every element, including the last
  (3.11).
- `{` must be on the same line as the construct that opens it, and `else` on
  the same line as the preceding `}` (3.3, 3.10).

Accepted:

```text
let total = a +  // the comment does not end the line's statement
    b
let p = Point{
    x: 0.0,
    y: 0.0,
}
```

Rejected (E2007, the first line is a complete statement):

```text
let total = a
    + b
```

Rejected (E2003, `else` on its own line):

```text
if x > 0 {
    print(1)
}
else {
    print(2)
}
```

**2.13** If a file has several lexical errors, the first one in the file is
reported.

**2.14** String literals. A string literal starts with `"` and ends at the
next `"` on the same line. Between them, every character stands for itself
except `\`, which starts one of these escapes:

| Escape | Stands for |
| --- | --- |
| `\n` | LF, the byte 0x0A |
| `\t` | Tab, the byte 0x09 |
| `\\` | `\` |
| `\"` | `"`; it does not end the literal |
| `\u{H}` | The character with the code point H: one to six hexadecimal digits, in upper or lower case, at most 10FFFF and not a surrogate (D800–DFFF) |

The value of the literal is the UTF-8 encoding of these characters, with no
other change: nothing is normalized and no zero byte is added at the end, so
it is always valid UTF-8. A literal may be empty (`""`) and may contain
`\u{0}`.

Each of these is error **E1008**:

- The line or the file ends before the closing `"`. Reported at the opening
  `"`. To find the closing `"`, a `\` and a `"` or `\` directly after it are
  passed together, so `"a\"` is not closed and `"a\\"` is.
- A `\` in a closed literal that starts none of the escapes above.
  Reported at that `\`.

Accepted: `print("tab:\t\u{1F600}")`, `print("± 0.5")`.
Rejected: `print("flock)` (E1008 at the `"`), `print("\d")`,
`print("\u{D800}")` and `print("\u{110000}")` (E1008 at the `\`).
