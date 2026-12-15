# 8. Initialization and flow

Paths in this section run through the function's control flow. Conditions are
never evaluated at compile time: both branches of every `if` are possible
(even `if true`), as is the right operand of every `and` and `or` (even
in `false and x`, which reads `x`), and the body of a range or condition `for` may run zero or
more times. A condition-less `for` is left only through `break` or `return`.
`return` ends a path. Calls, including `assert`, do not end paths. The paths
of a local start at its declaration: each time the declaration runs, the
local starts again unassigned, so a `let` declared inside a `for` body may
be assigned once in each iteration.

**8.1** Definite initialization. Reading a local variable (as a whole, or one
of its fields or elements) requires that every path from its declaration to
the read assigns it. Otherwise error **E5001**. `x op= e` reads `x`.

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
not `mut`, a loop variable or a global constant; assigning to a `let` that has an
initializer; any `op=` on a `let`; assigning to a field or element of a
parameter that is not `mut`, loop variable, global constant or `let` (so the
elements of a slice or list declared with `let` never change); passing such a
parameter, loop variable, global constant or `let`, or a field or element of
one, as `mut` (6.20). Assigning to a slice, list, string or arena as a whole, or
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
whose every branch returns, or after a `for {}` with no `break` — is error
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
