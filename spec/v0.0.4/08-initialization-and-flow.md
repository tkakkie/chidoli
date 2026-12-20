# 8. Initialization, flow and borrows

Paths in this section run through the function's control flow. Conditions are
never evaluated at compile time: both branches of every `if` are possible
(even `if true`), as is the right operand of every `and` and `or` (even
in `false and x`, which reads `x`), and the body of a range or condition `for` may run zero or
more times. A condition-less `for` is left only through `break`, `return` or `?`.
A `match` runs exactly one of its arms, and each is possible. `return` ends a path. At a `?` one path goes on and one leaves the function. Calls, including `assert`, do not end paths. The paths
of a local start at its declaration: each time the declaration runs, the
local starts again unassigned, so a `let` declared inside a `for` body may
be assigned once in each iteration.

**8.1** Definite initialization. Reading a local variable (as a whole, or one
of its fields or elements) requires that every path from its declaration to
the read assigns it. Otherwise error **E5001**. `x op= e` reads `x`, and so
does passing a place rooted in `x` to a parameter with a mode (6.20), `mut`
included: a call never initializes its argument. What the call of a `defer` reads counts as
read where the `defer` stands. Where the call runs, nothing is checked again: a
variable stays initialized.

Rejected (E5001):

```text
fn main() {
    var x: i32
    if clock_ns() > 0 {
        x = 1
    }
    print(x)
}
```

Rejected (E5001, compound assignment reads `x`):

```text
fn main() {
    var x: i32
    x += 1
}
```

Rejected (E5001 at `x`, a `mut` argument must already have a value):

```text
fn reset(x: mut i32) {
    x = 0
}

fn main() {
    var x: i32
    reset(mut x)
}
```

Accepted:

```text
fn main() {
    let x: i32
    if clock_ns() > 0 {
        x = 1
    } else {
        x = 2
    }
    print(x)
}
```

**8.2** Whole initialization. A variable is initialized only as a whole.
Assigning to a field or element of a variable that is not definitely
initialized is error **E5004**. An `op=` there also reads it, so it is
E5001, the lower code at the same anchor (13.3): `a[0] += 1` after
`var a: [2]i32`.

Rejected (E5004):

```text
struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    p.x = 1.0
}
```

Accepted:

```text
struct Point {
    x: f32
    y: f32
}

fn main() {
    var p: Point
    p = Point{x: 0.0, y: 0.0}
    p.x = 1.0
}
```

**8.3** Immutability. These are error **E5003**: assigning to a parameter that is
not `mut`, a loop variable, a payload name (7.10) or a global constant; assigning to a `let` that has an
initializer; any `op=` on a `let`; assigning to a field or element of a
parameter that is not `mut`, loop variable, payload name, global constant or `let` (so the
elements of a slice or list declared with `let` never change); passing such a
parameter, loop variable, payload name, global constant or `let`, or a field or element of
one, as `mut` (6.20). Assigning to a slice, list, string, arena, pool or pool struct as a whole, or
to an element of a `str`, is E5003 too (7.3), whatever it is rooted in.

Accepted: `x = 1` where `x` is a `var`, or a `let x: i32` not yet assigned.
Rejected (E5003): `n = 0` where `n` is a parameter without a mode or with `ref`, `i += 1` in the body of
`for i in 0..3 {`, `g = 1` where `g` is a global constant, `p.x = 1.0` where
`p` is such a parameter.

**8.4** Single assignment of `let`. A `let` declared without an initializer
is assigned with plain `=` only. It must not be assigned twice on any path
(**E5002**). An assignment to such a `let` inside a `for` body, when the `let`
is declared outside that `for`, is error **E5002** even if the loop body runs
once, even with a `break` or `return` after it.

Rejected (E5002):

```text
fn main() {
    let x: i32
    x = 1
    x = 2
    print(x)
}
```

Rejected (E5002, assigned in a loop):

```text
fn main() {
    let x: i32
    for i in 0..1 {
        x = 1
    }
}
```

Accepted: the last example of 8.1, which assigns `x` once on each path.

**8.5** Missing return. In a function with a result type, the end of the body
must be unreachable; otherwise error **E5005**.

Accepted:

```text
fn pick(c: bool) -> i32 {
    if c {
        return 1
    } else {
        return 2
    }
}
```

Rejected (E5005, at the last `}`):

```text
fn main() {}

fn pick(c: bool) -> i32 {
    if c {
        return 1
    }
}
```

**8.6** Unreachable code. A statement that no path reaches — for example one
after `return`, `break` or `continue` in the same block, after an `if`/`else`
or a `match` whose every branch or arm leaves the block, or after a `for {}` with no `break` — is error
**E5006**. An unreachable statement is not checked for 8.1, 8.2 or 8.4.

Accepted:

```text
fn main() {
    for {
        break
    }
    print(1)
}
```

Rejected (E5006, at `print`):

```text
fn main() {
    for {}
    print(1)
}
```

The same `main` with `return` in place of `for {}` is also E5006 at `print`.

**8.7** Exclusive borrows. While a place is passed as `mut`, nothing else in
the same statement may use it:

- The places **used** in a statement are all places (9.2) written anywhere in
  it, each taken as long as it goes: a place that another one continues with
  `.field` or `[index]` is part of that one and does not count by itself. A
  place inside an index is never part of the place outside it, and is itself
  taken as long as it goes. Parentheses change nothing
  (3.9): `(p).armor` is the place `p.armor`. The length `a.len` of an array,
  slice, list or string is not a place (6.11), so there the place is `a`.
- For `if`, `for`, `arena` and `match`, only the condition, the bounds, the capacity or
  the expression belong to the statement, not the blocks, and an `else if` is a statement of
  its own.
- The **path** of a place is its name followed by its `.field` and `[index]`
  steps. Two paths **overlap** if they begin with the same name and the steps
  of one are the first steps of the other, or all of them. Two field steps are
  equal if they name the same field; two index steps are always equal, whatever
  the indices are.

If the path of a `mut` argument overlaps the path of any other place used in
the statement, one in the argument's own indices included, that is error
**E5009**, reported at the `mut`. An unreachable statement (8.6) is checked too.

To use a value of the place in the same statement, bind it with `let` first.

Accepted:

```text
struct Player {
    health: i32
    armor: i32
}

fn hit(health: mut i32, armor: ref i32) {
    health -= 10 - armor
}

fn swap(v: mut []i32, i: i64, j: i64) {
    let old = v[i]
    v[i] = v[j]
    v[j] = old
}

fn main() {
    var p = Player{health: 100, armor: 2}
    hit(mut p.health, p.armor)
    var v: [3]i32 = [1, 2, 3]
    swap(mut v, 0, 2)
    let last = v.len - 1
    hit(mut v[last], p.armor)
    hit(mut p.health, v[(p).armor])
}
```

Rejected (E5009, at the first `mut`), in that `main` with
`var n: i32 = 1` and `fn take(n: mut i32) -> i32`:

- `hit(mut p.health, p.health)`, `hit(mut p.health, v[p.health])` and
  `hit(mut v[0], v[1])`
- `hit(mut v[v.len - 1], 1)`
- `swap(mut v, i64(v[0]), 1)`
- `n = take(mut n)`, `let a = [take(mut n), n]` and
  `let x = v[n] + take(mut n)`
- `pair(mut v[0], mut v[1])` with `fn pair(a: mut i32, b: mut i32)`
- `if take(mut n) > 0 and n < 5 {}`
