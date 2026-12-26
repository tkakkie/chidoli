# 7. Statements

**7.1** `let name: T = e`, `let name = e`, `let name: T` declare an immutable
local. `var` declares a mutable local in the same three forms. Without an
initializer, the type is required; `let x` or `var x` alone is error
**E4009**. With both, `e` must have type `T` (**E4001**).

Accepted: `let a: i32 = 1`, `var b = 2.0`, `var c: bool`.
Rejected: `var x` (E4009), `let y: i64 = true` (E4001).

A local of a view type, a managed type (5.9) or a resource type (26.3) gets its value where it is declared, and keeps
it: one declared without an initializer is error **E4022**.

Accepted: `var hits: List[i32] = alloc_list(mut a, 8)`,
`var bodies: Pool[Body] = alloc_pool(mut a, 8)`.
Rejected: `var hits: List[i32]` (E4022 at `hits`), `var bodies: Pool[Body]`
(E4022 at `bodies`).

**7.2** `zeroed()`, `filled(...)` and `[]` are typed with the expected type
they are given, required or default (6.2): `zeroed()` takes any value type
(5.9; otherwise **E4001**),
`filled(...)` needs a type that 10.2 allows, and `[]` an array type of length 0
(6.16). Without an expected type they have no type and cannot initialize an
untyped declaration (**E4009**).

Accepted: `let a: [4]i32 = zeroed()`, `var b: [3]f32 = filled(1.0)`.
Rejected (E4009): `let a = zeroed()`, `var b = filled(1.0)`. Rejected (E4001
at `zeroed`): `var xs: []i32 = zeroed()`.

**7.3** Assignment. `place = e` is allowed when the place is rooted in a `var`
local or a `mut` parameter (the variable itself, or any field or element of it), or when the place
is exactly the name of a `let` declared without an initializer (this
initializes it, see 8.4). `place op= e` is allowed only when the place is
rooted in a `var` local or a `mut` parameter. A place of a view type, of type
`Arena`, of a managed type or of a resource type (26.3) is never assigned, only the elements of a slice, list,
pool (`b.rows[i]`) or map (`m.values[i]`) and the fields of a pool struct whose type is not a pool are; an element of a
`str` never changes, so it is neither assigned nor passed as `mut` (6.20). Every
other assignment is error **E5003** (see 8.3), except that a target, or a `mut` argument for a `mut` parameter (6.20), that is only a name in the wrong role (4.6), such as that of a function, a type or a module, is E3005 instead;
the expected type of its `e` is then unknown (13.3), also for `op=`.
In `place = e`, `e` must have the place's type (**E4001**). In `place op= e`
other than `<<=` and `>>=`, `place` and `e` are a pair (6.2), so a type
mismatch is E4001 at `e` and the operator is not checked (`b += 1` with
`b: bool` is E4001 at `1`). `place op= e` means `place = place op e` evaluated per 6.18, and requires the
operator to be valid for the types (6.4).

Accepted: `a[0] += 1` where `a` is a `var`, `n = 5` where `n` is a `let n: i32`
not yet assigned. Rejected (E5003): `a[0] = 1` where `a` is a `let` with an
initializer, `n += 1` where `n` is a `let` declared without one, and
`now = next` where both are a `var` slice with an initializer, and
`bodies = alloc_pool(mut a, 4)` where `bodies` is a `var` pool.
Rejected (E4001, at `true`): `x = true` where `x` is a `var x: i32`.

**7.4** A call statement must call a function with no result type, or `print`,
`assert`, `append`, `clear`, `store4` or `store8`. Any other call statement — of a function that returns a value,
a conversion (`bool(...)` included) or another built-in — is error
**E4017**, and the call is not
checked further, not its arguments nor their count (10.2), so `zeroed()`
and `zeroed(4)` alone are E4017, not E4009 or E4007, and `one(unknown)` with
`fn one() -> i32` is E4017 at `one`. Using a call to a function with no result type, `print`,
`assert`, `append`, `clear`, `store4` or `store8` as a value (`let x = print(1)`, `if noop() {`) is also **E4017**.

Accepted:

```text
fn noop() {}

fn one() -> i32 {
    return 1
}

fn main() {
    noop()
    print(one())
}
```

Rejected (E4017): `one()` and `i32(1)` as statements in that `main`.

**7.5** `if` conditions and condition-`for` conditions must have type `bool`;
otherwise error **E4003**, also when the condition is a literal (`if 1 {`).
There is no truthiness. An operand of `and`, `or` or `not` that is not `bool`
is E4002 (6.4); `assert` with a non-`bool` argument is E4001.

At run time, `if` evaluates its condition once and runs its block if it is
`true`; otherwise it goes on to the `else if` (whose condition is evaluated
only then) or runs the `else` block, if any. So after `if true {`, the
condition of an `} else if f() {` is never evaluated and `f` never runs.
A condition-`for` evaluates its condition before each
iteration.

Accepted: `if n != 0 {}`, `for i < 10 {}` with `n` and `i` integers.
Rejected (E4003): `if n {}` with `n: i32`, `for 1 {}`.

**7.6** `for` has three forms:

- `for i in a..b {}` — `a` and `b` are evaluated once, in that order, and
  must have the same integer type (**E4001**). The body runs with `i = a,
  a+1, ..., b-1`; if `a >= b`, not at all. `i` is immutable, and its type is
  the bounds' type. Incrementing `i` never stops.
- `for cond {}` — runs while `cond` is `true`, checking before each
  iteration.
- `for {}` — runs until a `break`, a `return` or a `?` that leaves the function (7.11).

`..` exists only in the range `for`.

Accepted: `for i in 0..n {}` with `n: u8` (the `0` is `u8`), `for i in 0..a.len {}`.
Rejected (E4001): `for i in m..n {}` with `m: i32` and `n: i64`,
`for i in 0.0..1.0 {}`.

**7.7** `break` and `continue` apply to the innermost `for`. `break` goes
to the statement after that `for`. `continue` ends the current iteration:
a range `for` goes on with the next value of `i` (or ends after `b-1`), a
condition `for` checks its condition again, and `for {}` runs its body
again. Section 8 uses these same paths. Outside a `for`
they are error **E5007**.

Accepted:

```text
fn main() {
    for {
        if true {
            break
        }
    }
}
```

Rejected (E5007, at `break`):

```text
fn main() {
    if true {
        break
    }
}
```

The same holds with `continue` in place of `break`.

**7.8** In a function with a result type every `return` has a value, and in
one without none does; violations are error **E4016**. `e` must have the
result type (**E4001**); in a function without a result type, `e` gets an
unknown expected type (13.3), so `return zeroed()` in `main` is E4016 only. Whether the end of the body can be reached is
decided by 8.5 alone, so a body that is only `for {}` needs no `return`. A function with a result type returns only through `return e` and `?` (7.11);
there is no implicit return of a last expression (3.12). In a function
without a result type, a bare `return` ends the call, and reaching the end of
the body also ends it.

Accepted:

```text
fn sign(x: i32) -> i32 {
    if x < 0 {
        return -1
    }
    return 1
}
```

Rejected: a bare `return` in `sign` (E4016), `return 1` in `main` (E4016),
`return 1.5` in `sign` (E4001).

**7.9** `arena name(capacity) {}` opens an arena, runs the block once, and closes the
arena when the block is left, whether at its end or by `break`, `continue`, `return` or
`?`, after the registered calls of the block (7.12). `capacity` is evaluated once, as an
`i64` (**E4001**), and is the number of bytes the arena has. A negative one stops the program
with **R0501**; 11.6 limits the capacities of all open arenas together. Each time the
statement runs, the arena starts empty.

Accepted, prints `4` twice:

```text
fn main() {
    for i in 0..2 {
        arena frame(64) {
            let row: []f32 = alloc_zeroed(mut frame, 4)
            print(row.len)
        }
    }
}
```

Rejected: `arena frame(1.5) {` (E4001). Stops with R0501 at `arena`:
`arena frame(0 - 1) {`.

**7.10** `match e {}` evaluates `e` once and runs the block of the arm for the case
it has. `e` has no expected type and is used as a value (9.3). Its type must be a
union, an `Option` or a `Result`; otherwise error **E4023**, at the first token of
`e`.

- The case in a pattern is written as in a value: for a union `Shape` with the
  name of the union, as in `Shape.Circle`, for an `Option` as `Some` or `None`, and
  for a `Result` as `Ok` or `Err`. Anything else is error
  **E4024**, at the first token of the pattern. A name after `Shape.` that is no
  case of `Shape` is error **E4005**.
- A name for the payload stands in a pattern exactly if the case has a payload;
  otherwise error **E4007**, at the name of the case.
- Every case has exactly one arm, in any order. A second arm for a case is error **E4025**, at
  the first token of its pattern. A case without an arm is error **E4026**, at the
  `match`; it is reported only if no pattern of the `match` has E4024 or
  E4005.
- A pattern with E4024 or E4005 is not checked for E4007 and E4025, and the type
  of its payload name is unknown (13.3), as is that of a name with E4007.

The name of the payload is a new local (4.3, 4.4) with the type and the value of the payload, like a
`let` with an initializer: it cannot be assigned (8.3), and nothing that the arm
does to a variable named in `e` changes it. If the type of `e` is unknown (13.3) or `e` has
E4023, the patterns are not checked and the types of the payload names are unknown.

Accepted, prints `2.5` and `0`, with `Shape` of 3.17:

```text
fn show(shape: Shape) {
    match shape {
        Shape.Nothing {
            print(0)
        }
        Shape.Circle(r) {
            print(r)
        }
    }
}

fn main() {
    show(Shape.Circle(2.5))
    show(Shape.Nothing)
}
```

Rejected, in `show`: the same without the arm for `Shape.Nothing` (E4026 at
`match`), with a second arm `Shape.Circle(q) {}` (E4025), with `Circle(r) {` or
`Some(r) {` (E4024), with `Shape.Circle {` (E4007), and `r = 1.0` in the arm of
`Shape.Circle(r)` (E5003). Rejected: `match 1 {}` (E4023).

**7.11** `e?` takes the value out of an `Option` or a `Result`, or leaves the function.
`e` is evaluated and used as a value (9.3), with no expected type; its type must be an
`Option[T]` or a `Result[T, E]`, otherwise error **E4027** at the `?`, and the type of `e?` is `T`. If `e` is `Some(v)` or `Ok(v)`, the value of
`e?` is `v`. If it is `None`, the function returns a `None` of its own result type, and if it is `Err(x)`, an
`Err(x)` of its own result type, as by `return`: nothing else of the statement is evaluated, and
what was already evaluated or written stays as it is.

The function must therefore have the result type `Option[U]` for an `Option`, with any `U`, and
`Result[U, E]` for a `Result[T, E]`, with any `U` and the same `E`; otherwise error **E4028**
at the `?`. It is checked only if `e` is an `Option` or a `Result`. If the type of `e` is unknown (13.3), neither code
applies; then, and after E4027 or E4028, the type of `e?` is unknown. `main` has no result, so every `?` on an
`Option` or `Result` there is E4028. Nothing is converted: `ok_or` makes a `Result` of an `Option`
first. A `?` in a constant context is **E7002** at the `?` and is not checked further; its `e` is checked as usual.

Accepted, prints `3`, `1` and `0`:

```text
fn half(n: i64) -> Option[i64] {
    if n % 2 != 0 {
        return None
    }
    return Some(n / 2)
}

fn quarter(n: i64) -> Option[i64] {
    let h = half(n)?
    print(h)
    return half(h)
}

fn main() {
    match quarter(6) {
        Some(q) {
            print(q)
        }
        None {
            print(1)
        }
    }
    match quarter(5) {
        Some(q) {
            print(q)
        }
        None {
            print(0)
        }
    }
}
```

Rejected: `let n = 1?` (E4027), `half(4)?` as the value of a `let` in `main` (E4028),
and `half(4)?` in a function with the result `Result[i64, i64]` (E4028).

**7.12** `defer f(x)` puts off a call until the block it stands in is left. The
call is checked like a call statement in its place (7.4). A `?` in any part of its arguments that is checked is error **E5010** at the
`?` and is not checked for 7.11; its `e` is checked as usual.

When the statement runs, it evaluates nothing and registers the call for
this run of the innermost block around it. When that block is left, at its end or by `break`,
`continue`, `return` or `?`, its registered calls run, the last one registered
first; each evaluates its arguments only then. A body of a `for` is left at the
end of each iteration. If several blocks are left at once, the inner one's calls
run before the outer one's. The order on leaving is:

1. The value that the function will return is made: that of `return e` (7.8), or
   the `None` or `Err(x)` of 7.11. It has the result type of the function.
2. For each block from the inside out: its registered calls, then the end of the arena
   if it is the block of an `arena`.
3. The function returns that value, which no registered call can change.

At the end of a block and after a `break`, a `continue` or a `return` without a value, only step 2 applies, to the blocks that are left.

A stop (section 11) runs no registered call.

Accepted, prints `1`, `3`, `2` and `9`:

```text
fn work() -> i64 {
    var n: i64 = 1
    defer print(n)
    defer print(3)
    print(n)
    n = 2
    return n + 7
}

fn main() {
    print(work())
}
```

Rejected: `defer half(4)` (E4017), `defer print(half(4)?)` in a function with the
result `Option[i64]` (E5010).
