# Syntax of v0.1.0

v0.1.0 brings a top-down 2D action game that spawns, deletes, updates and draws
([`roadmap.md`](roadmap.md)). Features come only from code that real samples
repeat (D14), so the game was written first, in v0.0.7. This page says what that
showed and brings **one new form, the byte literal**, as confirmed in
[#925](https://github.com/tkakkie/chidoli/pull/925). The game does not need it. Error codes belong to the
specification.

## What the trial showed

The trial has four modules with 489 lines of Chidoli and one C file: a room read
from a string, a player who walks and shoots, enemies that wander, hunt and are
stunned, shots, a list of commands that spawn and delete, and a score on the
screen. Every update runs under `@noalloc`. It needed no new form: it compiles,
runs 321 frames, and a recorded run gives the same output in the interpreter.

These shapes came up three or more times, in the game or in the samples of the
specification:

| Shape | In the game | In earlier samples |
| --- | ---: | --- |
| A result that is named and not used, such as `let gone = remove(mut p, h)` | 6 | 5 in the level sample, 3 in the bodies sample |
| A byte written as its number, such as `if b == 35 {` | 5 | 5 in the room sample, 2 in the level sample |
| A `match` that asks for one case and uses no payload | 3 | 3 in the bodies sample |

D14 asks two things of a new form: that code repeats, and that the form replaces
an old one or takes away what is repeated. Only the second shape gets a form
here. What repeats there is the way from a character to its number and
back, for whoever writes, reads or checks the line. It does not
replace numbers, though; the maintainer decided that this is enough for D14. Why the other two shapes get none is said [below](#not-in-v010).

## The byte literal in one program

It counts what stands in a room, builds a line of text and reads a number back.
It prints `16`, `9`, `50` and `210`.

```text
struct Count {
    walls: i64
    nests: i64
}

// Counts what stands in the room, or gives the first byte that is wrong.
fn read_room(text: ref str) -> Result[Count, u8] {
    var count = Count{walls: 0, nests: 0}
    for i in 0..text.len {
        let b = text[i]
        if b == '#' {
            count.walls += 1
        } else if b == 'N' {
            count.nests += 1
        } else if b != '.' {
            return Err(b)
        }
    }
    return Ok(count)
}

fn append_text(out: mut List[u8], text: ref str) {
    for i in 0..text.len {
        append(mut out, text[i])
    }
}

// Appends the digits of a number that is not negative.
fn append_number(out: mut List[u8], number: i64) {
    var digits: [20]u8 = zeroed()
    var count: i64 = 0
    var rest = number
    for {
        digits[count] = '0' + u8(rest % 10)
        count += 1
        rest = rest / 10
        if rest == 0 {
            break
        }
    }
    for i in 0..count {
        append(mut out, digits[count - 1 - i])
    }
}

// Reads the number from all digits in the text.
fn read_number(text: ref []u8) -> i64 {
    var number: i64 = 0
    for i in 0..text.len {
        if text[i] >= '0' and text[i] <= '9' {
            number = number * 10 + i64(text[i] - '0')
        }
    }
    return number
}

fn main() {
    match read_room("#######.N..##...N#######") {
        Ok(count) {
            arena storage(1024) {
                var line: List[u8] = alloc_list(mut storage, 32)
                append_text(mut line, "NESTS ")
                append_number(mut line, count.nests * 105)
                print(count.walls)
                print(line.len)
                print(line[6])
                print(read_number(line))
            }
        }
        Err(b) {
            print(b)
        }
    }
}
```

## The form

`'#'` is the byte of one character: the `u8` 35. It says what `text[i]` is
compared with, where a number has to be looked up in a table. In v0.0.7 the only
other way is to index a string, `"#"[0]`.

| Written as | Value |
| --- | --- |
| `'A'`, `'0'`, `' '`, `'"'` | The byte of the character: any from 0x20 to 0x7E except `'` and `\` |
| `'\n'`, `'\t'`, `'\\'`, `'\''` | Line feed, tab, `\` and `'`; there are no other escapes |

- **It is one token** and holds exactly one byte; the closing `'` stands on the same
  line. Inside it, no character has another meaning: `';'` and `'#'` are fine. `''`, `'ab'` and `'é'` are errors; the last one
  has two bytes in UTF-8, and the help says to write a string (it is an error in
  v0.0.7 too, for the character itself). There is no
  type for a character: text stays UTF-8 bytes (D17).
- **Its type is always `u8`.** It takes no other type from its place, as a number
  does. So `let n: i64 = '0'` is an error, `i64(b - '0')` is the value of a
  digit, and with `type Key = distinct u8` one writes `Key('w')`. In a call of a
  generic function it counts as an argument with a type of its own, not as an
  open one (24.4 of v0.0.7): `value_or(Some(1), 'A')` gives a `u8`.
- Otherwise it is a value as any other `u8`: `print('A')` prints `65`, sums are
  checked for overflow, `'0'..'9'` leaves out the `9`, and it may be used in a
  global constant such as `let wall = '#'`.
- **Each byte literal has one spelling.** `'"'` has no `\`, and `'\"'` is an error. There is no
  `\u{...}`: a byte without a character, such as 0 or 200, stays a number.
- A number remains right for a `u8` that is no character, such as a color. The
  compiler cannot tell the two apart, so it does not object to `b == 35`.
- A line may end with a byte literal, as with a string. The formatter does not
  change what is inside.

Today a `'` outside a string or a comment is an error (E1003), so no program
that compiles changes its meaning. No word becomes a keyword and no name is
taken.

## Not in v0.1.0

- **Text from a number.** The score needs it once. The program above has it as
  an ordinary function of 16 lines. A built-in would have to settle signs,
  fractions and widths, which one sample does not show. Asked again when more samples
  write that function.
- **Dropping a result without a name**, the most frequent shape. A call whose
  result is not used is an error, so the program binds it. `let gone = remove(mut p, h)` is one line and
  says what is dropped. A word for it, such as `drop remove(mut p, h)`, would
  save the name but no line, and a bare call would hide a stale handle.
- **A short question for one case**, such as `if tile == Tile.Wall` or
  `is_none(body.parent)`. It would save several lines each time. But the `match` is
  what makes the compiler ask, when a kind of tile is added, whether one can
  walk through it. For `Option`, which never gets a case, that reason does not hold; three
  places in one sample are few, and a function such as `is_root` gives the question a name.
- **A global constant of the type `str`.** The trial wanted one, for the room. It
  is written as an argument instead.
- **Bytes from values** ([`roadmap.md`](roadmap.md) says "around v0.1.0"), such as
  for a saved game. The game saves nothing. It comes with the first
  sample that does; its layout, and what a later version of the program may read,
  have to be designed then.
- **`bool` in a struct that C writes.** The input uses `i32` instead: C could
  write a value that is neither `true` nor `false`.
- **Another way to update through a handle** (D16). Reading, changing and
  setting an enemy is written once in the game, when it is hit.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `'#'` | `"#"[0]`, as today | No constant expression, so no global constant; `"é"[0]` silently gives half of a character, and `""[0]` stops at run time |
| `'#'` | `byte("#")` | A call that takes only a literal of one character; a new kind of argument |
| `'#'` | A string of one byte where a `u8` is expected, `b == "#"` | The type of a string would depend on its place, and `==` on strings means something else to a reader |
| `'#'` | Names in the program, `let wall: u8 = 35` | Works today, and still needs the table to write and to check |
| Always `u8` | A type from its place, as for numbers | `let n: i64 = '7'` would be 55 where a reader may expect 7 |
| `u8` only | A type for characters | Text is bytes (D17), and no sample looks at a character beyond ASCII |

## The sample

The game of the trial, tidied, becomes the sample of v0.1.0. Its C file draws into
memory instead of a window, takes its input from a script, and returns a checksum
of every picture. So the tests can compare every frame on every machine, and no
library has to be installed. The C file can also write pictures to files. A
window needs only another C file with the same six functions.
