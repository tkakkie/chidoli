# Syntax of v0.0.3

[`syntax.md`](syntax.md) fixes the direction: `match` is exhaustive, only
branches on the case and names the payload; type arguments stand in square
brackets; conversions are written out. This page fixes the forms it leaves
open, so that the specification of v0.0.3 can be written. Rules and error
codes belong to the specification. The options of the commands and the
checked index types are described in
[`additions-v0.0.3.md`](additions-v0.0.3.md).

## The main forms in one program

It reads a map from a string and draws it.

```text
union Tile {
    Floor
    Wall
    Door(i64)
}

union MapError {
    UnknownByte(u8)
    MissingNumber
}

type Pixels = distinct i32

let tile_size: Pixels = 16

extern "draw_tile" fn draw_tile(x: i32, y: i32, color: i32)

fn digit(b: u8) -> Option[i64] {
    if b < 48 or b > 57 {
        return None
    }
    return Some(i64(b) - 48)
}

// Reads the tile at `at`. A door is `D` and the digit of its key.
fn read_tile(text: ref str, at: i64) -> Result[Tile, MapError] {
    let b = text[at]
    if b == 46 {
        return Ok(Tile.Floor)
    }
    if b == 35 {
        return Ok(Tile.Wall)
    }
    if b != 68 {
        return Err(MapError.UnknownByte(b))
    }
    if at + 1 == text.len {
        return Err(MapError.MissingNumber)
    }
    let key = ok_or(digit(text[at + 1]), MapError.MissingNumber)?
    return Ok(Tile.Door(key))
}

fn width_of(tile: Tile) -> i64 {
    match tile {
        Tile.Floor {
            return 1
        }
        Tile.Wall {
            return 1
        }
        Tile.Door(key) {
            return 2
        }
    }
}

// Draws the tiles and returns how many there are.
fn draw_map(text: ref str) -> Result[i64, MapError] {
    defer print("map done")
    var at: i64 = 0
    var count: i64 = 0
    for at < text.len {
        let tile = read_tile(text, at)?
        let x = Pixels(i32(count)) * tile_size
        match tile {
            Tile.Floor {}
            Tile.Wall {
                draw_tile(i32(x), 0, 1)
            }
            Tile.Door(key) {
                draw_tile(i32(x), 0, 2 + i32(key))
            }
        }
        at += width_of(tile)
        count += 1
    }
    return Ok(count)
}

fn main() {
    match draw_map("#..D3.#") {
        Ok(count) {
            print(count)
        }
        Err(error) {
            match error {
                MapError.UnknownByte(b) {
                    print(b)
                }
                MapError.MissingNumber {
                    print("missing number")
                }
            }
        }
    }
}
```

## The forms

### 1. Tagged unions

```text
union Shape {
    Circle(f32)
    Box(Size)
    Nothing
}

let a = Shape.Circle(2.0)
let b = Shape.Nothing
```

- `union`, a name, and one case on each line. Cases are written in
  `PascalCase`. There is at least one case.
- A case has no payload or exactly one, whose type stands in parentheses. For
  several values the payload is a struct, as for results (D10).
- A payload is a value type ([`safety.md`](safety.md)), as are the types in
  `Option[T]`, `Result[T, E]` and `distinct`: no slice, list, string or arena,
  at any depth. So none of them can carry a view out of its arena.
- A value is always written with the name of its union. `Shape.Circle(2.0)` is
  not method syntax: a name that starts with an upper-case letter is a type.

### 2. `match`

- The keyword `match`, the expression to look at, and a block with one arm for
  each case: a pattern and a block. Arms are in any order, but every case appears exactly once.
  There is no arm for "all others", so a new case is an error wherever it is
  not handled yet.
- **A pattern looks like the value it matches**: `Shape.Circle(r)`,
  `Shape.Nothing`, `Some(x)`, `None`. A payload is always named. The name is a
  new one, as from `let`.
- `match` is a statement and has no value. As with `if`, a `let` can be
  assigned or a value returned in every arm.
- Rule 3.6 extends to the line of `match`: as after `if`, a struct literal in
  it stands inside `( )` or `[ ]`.

**The payload is a value, never a reference into the matched place** (#210).
Its name can be read but not changed, and an arm may give the matched variable
a new value without touching it. The expression after `match` is used as a
value, as after `let x =`, so the copy rules hold: a place (a variable or
global constant, with any fields or indices after it) whose type contains a
fixed-size array needs `match copy(shape) {`, whichever case it has; the result
of a call needs no `copy`. The same holds for what stands before `?`, in a
constructor such as `Some(x)`, and in `ok_or`. To change what a variable holds,
give it a new value, as in `shape = Shape.Circle(r * 2.0)`; `r` stays as it is.

### 3. `Option` and `Result`

- The types are `Option[T]` and `Result[T, E]`. Their values are `Some(x)`,
  `None`, `Ok(x)` and `Err(e)`, without a type name before them. What a value
  does not say itself comes from the context, as for `zeroed()`:

```text
let nothing: Option[i64] = None
```

- `?` stands after an expression: `let tile = read_tile(text, at)?`. It binds
  as tightly as `.field` and `[index]`, so `a + b?` means `a + (b?)`, and a
  statement can end with it at the end of a line. An operand is complete after
  it, also for the rules on `&` (2.10) and on line ends (2.12). `?.` and `??`
  stay errors: give the value a name first. What `?` does is in [`runtime.md`](runtime.md).
- `Some`, `None`, `Ok`, `Err` and `ok_or` are predeclared names, as `List` and
  `print` are: no type, function or variable can have them. A case can, because
  it is always written with its union: `Key.None`.
- `ok_or(option, error)` makes a `Result` of an `Option`. Every other
  conversion is written with `match`.

### 4. Distinct types

- `type Meters = distinct f32`, only outside functions. `type` without
  `distinct` is an error: a second name for the same type would be a synonym.
- `Meters(x)` takes an `f32`, the type after `distinct`, and `f32(m)` gives it
  back. Any other number is converted to that type first:
  `Pixels(i32(count))`.
- Arithmetic works on two values of the same distinct type and gives that
  type; comparisons give a `bool`. Shifts keep their rule for the count.
- A literal takes a distinct type from its context, as it does every other
  numeric type: `let d: Meters = 1.5` and `d * 2.0`.

### 5. `defer`

`defer` stands before a call: `defer print("map done")`. The call, its
arguments included, is evaluated when the block is left. For more than one
call, write a function or several `defer`s. What it reads must have a value
where the `defer` stands, and `?` cannot appear in it ([`runtime.md`](runtime.md),
"Rules from the start").

### 6. External functions

- `extern "InitWindow" fn init_window(width: i32, height: i32)` stands outside
  functions and has no body. The string is the name in C. It is always
  written, also when both names are the same.
- Parameters and results are numbers and `bool`. Structs follow with the
  other FFI in v0.0.6.
- It is called like every other function. `extern` is the one mark of the
  border where Chidoli's guarantees end.
- `--link <file>` of `build` and `run` adds a C source file, an object file or
  a library, and may be repeated.

### 7. Arithmetic

`checked_add`, `checked_sub`, `checked_mul`, `checked_div` and `checked_rem`
return an `Option`; `saturating_add`, `saturating_sub` and `saturating_mul`
stay at the nearest limit. All take two integers of the same type, as
`wrapping_add` does (D8).

### 8. Options of the commands

The additions name `run --record <file>`, `run --replay <file>` and
`check --checks`. Building without the reuse of earlier results is
`--no-cache`, for `build` and `run`.

## Not in v0.0.3

An arm for all other cases, conditions in arms, patterns inside patterns,
comparing unions with `==`, a `Result` without a value, and strings as
parameters or results of C functions. Samples decide which of them come (D14). The checked index types
belong to v0.0.3, but their syntax is confirmed separately.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `union Shape {` | `enum Shape {` | A case can hold data; `enum` suggests numbers |
| `Shape.Circle(r) {` as an arm | `case Circle(r):`, `Circle(r) => ...` | A second way to write a case, and a new symbol or a block without braces |
| No arm for all others | `else {` | It hides cases that are added later |
| The payload as a value | A name for the place itself | Giving the variable another case inside the arm would change what the name means |
| `Some(x)`, `Ok(x)` | `Option.Some(x)`, `Result.Ok(x)` | They are written very often; the price is four more predeclared names |
| A literal takes a distinct type | Only `Meters(1.5)` | An exception to the rule for literals |
| `defer` before a call | `defer {` and a block | Two ways to write one call |
| The C name always as a string | Only when the names differ | Two ways to write one thing; C names often break the naming rules |
| `--link <file>` | Separate options for sources, objects and libraries | One option is enough; the ending says what the file is |
