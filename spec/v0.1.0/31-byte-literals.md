# 31. Byte literals

**31.1** A **byte literal** is one byte between two `'`. It is one token (`byte_lit` in section 3), and its value is that byte:

| Between the `'` | Value |
| --- | --- |
| A character from 0x20 to 0x7E except `'` and `\` | The byte of the character: `'A'` is 65, `'#'` is 35, `' '` is 32, `'"'` is 34 |
| `\n` | 10 |
| `\t` | 9 |
| `\\` | 92 |
| `\'` | 39; it does not end the literal |

There are no other escapes, so each byte literal has exactly one spelling. A byte that is no such character, as 0 or 200, is
written as a number.

A byte literal starts at a `'` outside comments and string literals and ends at the next `'` on the same line. To find that one, a `\` and
a `'` or `\` directly after it are passed together. If there is none, the literal runs to the end of the line. Inside of it, nothing is
another token, a comment, a string literal or a bracket.

Each of these is error **E1009**:

- The line or the file ends before the closing `'`. Reported at the opening `'`: `'\'` is not closed.
- A `\` in a closed literal that starts none of the escapes above. Reported at the first such `\`.
- A closed literal without such a `\` that holds nothing or more than one of the characters and escapes above. Reported at the opening `'`.

A closed literal with a byte or character in it that is E1001 (2.1) has that error, and none of the last two.

Accepted: `let wall = '#'`, `if b == '\'' {`, `let c = ';'  // no E1005`.
Rejected: `let b = ''` and `let b = 'ab'` (E1009 at the first `'`), `let b = 'a` (E1009 at the `'`), `let b = '\"'` and
`let b = '\u{41}'` (E1009 at the `\`), `let b = 'é'` (E1001 at the `é`).

**31.2** A byte literal has the type `u8`, whatever its expected type. It is not a number literal (2.7, 2.8). So it is part of no
literal expression (6.1), no `-` folds into it (6.3), it has a type of its own where 6.2 and 6.14 speak of numbers, and only a
conversion that is written converts it. In a pair it is a typed partner, from which a number gets its type, and where another type is required it is **E4001**, at the literal, as any other
value of the type `u8` (6.2). In a call of a generic function it is an argument that is not open (24.4).

With `b: u8` and `type Key = distinct u8`, accepted: `b - '0'`, `'0' + 9` (the `9` is a `u8`), `i64(b - '0')`, `i64('0')`, `~'a'` (158), `Key('w')`,
`for c in 'a'..'z' {` (without the `z`), `a['A']` for an array `a` of 128 elements, `print('A')` (it prints `65`), and
`let x = value_or(Some(1), 'A')` with `fn value_or[T](option: Option[T], other: T) -> T` (`T` is `u8`).
Rejected: `let n: i64 = '0'` (E4001 at the `'0'`), `let k: Key = 'w'` (E4001 at the `'w'`), `'0' + 300` (E4004 at `300`),
`-'a'` (E4002 at the `-`), `u8('0')` (E4014), `b == "#"` (E4001 at `"#"`).

**31.3** Everything else that this specification says of a value of the type `u8` holds for a byte literal. In particular:

- It is not a place. It is a constant expression (6.9), so it may stand in a global constant and in the length of an array, and the arithmetic with it stops as
  any other (6.5): `'z' + 134` is R0101 at run time and E7001 in a constant context.
- Its range (30.1) goes from its value to its value.
- In C it is its value, as an integer literal of the type `u8` is (14).
- `chidoli fmt` keeps it as written (16.2).

Accepted: `let wall = '#'` and `let after_z: u8 = 'z' + 1` at top level, `var seen: ['~' + 1]bool = zeroed()`.
Rejected: `let sum = 'z' + 134` at top level (E7001).

**31.4** The code and the help texts of this section:

| Code | Rule | Meaning |
| --- | --- | --- |
| E1009 | 31.1 | Malformed byte literal |

| Trigger | Code | Help |
| --- | --- | --- |
| A closed literal without a wrong escape that holds more than one character or escape | E1009 | A byte literal holds one byte. Write a string as `"..."`. |
| `''` | E1009 | A byte literal holds one byte. The empty string is `""`. |
| A literal that is not closed | E1009 | Close it with `'` on the same line. A `'` itself is `'\''`. |
| A `\` in a closed byte literal that starts no escape | E1009 | The escapes are `\n`, `\t`, `\\` and `\'`. Write `'"'` for `"`, and a number for any other byte. |
| A character that is not ASCII, other than a byte order mark, in a closed byte literal | E1001 | It has more than one byte in UTF-8. Write a string, such as `"é"`. |
