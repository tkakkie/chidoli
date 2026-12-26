# 30. Checks that are proved needless

**30.1** Ranges. Each expression of an integer type (5.1), or of a distinct type of one (5.15), has a **range** `[l, h]`: two whole numbers, for which every value that the expression can give lies from `l` to `h`.
The compiler finds it from the program alone, after names are resolved (4.3), by this table. In it, `[al, ah]` and `[bl, bh]` are the ranges of `a` and `b`, each already cut to its own type as below. The arithmetic of the table and of 30.2 has no limit of size.
The **range of the type** goes from its smallest value to its largest. A distinct type has here the signedness, the bit width and the range of its base type.

| Expression | Range |
| --- | --- |
| An integer literal, with its folded sign (6.3), a byte literal (31), or the name of a global constant | From its value to its value |
| The name of a `let` local whose declaration has an initializer | That of the initializer |
| The loop variable `i` of `for i in a..b` | `[al, bh - 1]` |
| `x.len`, if it is a number of elements or bytes (6.11, 20.1, 21.3, 25.2) and no field of a struct | `[N, N]` for an array type or column array type of the length `N`, otherwise `[0, 9223372036854775807]` |
| `a + b`, `a - b`, `-a` | `[al + bl, ah + bh]`, `[al - bh, ah - bl]`, `[-ah, -al]` |
| `a * b` | From the smallest to the largest of `al * bl`, `al * bh`, `ah * bl`, `ah * bh` |
| `a / b`, if `bl > 0` or `bh < 0` | From the smallest to the largest of the four quotients of `al`, `ah` by `bl`, `bh`, each truncated toward zero |
| `a % b`, if `bl > 0` or `bh < 0` | With `m` the larger one of the absolute values of `bl` and `bh`, less 1: from 0 if `al >= 0`, otherwise from the larger one of `-m` and `al`; to 0 if `ah <= 0`, otherwise to the smaller one of `m` and `ah` |
| `a & b` | `[0, h]` with `h` the smaller one of `ah`, if `al >= 0`, and `bh`, if `bl >= 0`; with neither, that of the type |
| `a >> b` | From the smallest to the largest of the four numbers `v / 2^n`, rounded toward negative infinity, for `v` = `al`, `ah` and `n` = `bl`, `bh`, also where `n` is the bit width or more: then it is -1 for a negative `v` and 0 for another one |
| A conversion of an integer to an integer type (6.14), or from or to a distinct type (5.15) | That of its argument |
| `select(c, a, b)` with a `bool` first | From the smaller one of `al` and `bl` to the larger one of `ah` and `bh` |
| Any other expression, such as a parameter, a `var`, a field, an element, a call, or a `let` that is assigned later | That of the type |

- What the table gives is then cut to the range of the type, since a value outside of it does not come about: the program stops before. If nothing is left, or if `l > h`, as for the variable of a loop that never runs, the range is that of the type.
- Parentheses change nothing. The operand on the left of an `op=` is a place, so it has the range of its type.
- A name keeps its range everywhere in its scope. No condition of an `if`, a `for` or an `assert` around an expression changes a range.

**30.2** Checks that are left out. In the C and in the list of 12.10, these checks do not exist:

1. R0101 of `a + b`, `a - b`, `a * b` and `-a`, if the range in the table, before it is cut, lies in the range of the type; and of `a << b` if `bh` is less than the bit width, `bl` is not negative, and `al * 2^bl`, `al * 2^bh`, `ah * 2^bl` and `ah * 2^bh` lie in it.
2. R0102 of `a / b` and `a % b`, if `bl > 0` or `bh < 0`.
3. R0101 of `a / b` and `a % b` with a signed type, if `al` is greater than its smallest value, or if -1 is not from `bl` to `bh`.
4. R0103 of `a << b`, `a >> b` and `wrapping_shl(a, b)`, if `bh` is less than the bit width.
5. R0104 of a conversion of an integer to an integer type, if the range of the argument lies in that of the type.
6. R0201 of `x[i]`, if `x` has an array type, a column array type, a lanes or a mask type with `N` elements or lanes, and the range of `i` lies from 0 to `N - 1`; also if `N` is above 0 and `i` is the loop variable
   of a `for i in a..b` around it with `al >= 0` and `bh <= N`, even if the loop never runs.
7. R0201 of `x[i]`, if `x` is the name of a slice, a column slice, a list or a string, `i` is the loop variable of a `for i in a..x.len` around it, of the same `x`, with `al >= 0`, and, if `x` is a list, the body of this `for` has no `mut` argument that is this `x`.

For an operator, the same holds for its `op=`. Parentheses around any part change nothing. Leaving a check out changes nothing that a program does, since it can never fail.
In a generic function the ranges are the same for every use, since no expression of the type of a type parameter has one.

Accepted, `chidoli check --checks a.chi` writes only `a.chi:13:16: bounds check`:

```text
let width: i64 = 16
let height: i64 = 8

fn main() {
    var tiles: [width * height]i32 = zeroed()
    for y in 0..height {
        for x in 0..width {
            tiles[y * width + x] = i32(x) + 1
        }
    }
    let k = clock_ns() % 128
    print(tiles[k & 127])
    print(tiles[k])
}
```

`y * width + x` is at most 7 * 16 + 15, the last index. `k` lies from -127 to 127, so `tiles[k]` keeps its check, and `k & 127` lies from 0 to 127.
With `let k = clock_ns()` the list is the same: `k & 127` never is negative or above 127, whatever `k` is.

Every other check stays, and stops as sections 6 and 11 and their examples say. Stops (R0201 at the `[` in line 4), since a `var` has the range of its type:

```text
fn main() {
    let a: [4]i32 = zeroed()
    var i = 4
    print(a[i])
}
```
