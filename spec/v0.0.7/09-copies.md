# 9. Copies

**9.1** Values of value types (5.9) that are not explicit-copy types (5.7) are copied
implicitly wherever they are used as values.

**9.2** A **place** is a local name (4.3) or a global constant, optionally
followed by `.field` and `[index]`, possibly inside parentheses (3.9).
Results of calls, literals and other operations are not places, and neither
is a field or element of something that is not a place (6.13).

**9.3** Using a place of an explicit-copy type as a value — as an initializer,
the right side of `=`, an argument for a parameter without a mode, a `return` value, a struct
literal field, an array literal element, a payload, an argument of `Some`, `Ok`, `Err` or
`ok_or`, the expression after `match` or before `?`, or an argument of `select`,
`filled`, `alloc_filled` (its `v`), `append`, `insert`, `set` or `put` (their `v`) — is error **E6001**, with the help "Write `copy(x)` to copy it."
Parentheses change nothing: `let b = (a)` is E6001 just like `let b = a`.
The operand of `copy` (9.4) is not such a use, nor is a place whose
expected type is unknown (13.3): `let x: i32 = [a]` is E4001 at `[` only,
and `take(a, 0)` with `fn take(x: i32)` is E4007 only. A place whose type does not
fit its position is a type error there, not E6001: `print(a)` with
`a: [2]i32` is E4001. In `select`, the only pair among these positions, the operand typed first fits its
position unless the pair has a required expected type it does not have
(then it is E4001, 6.2), and a place with E6001 keeps its type (13.3). With
`a: [1]i32`, `select(true, 1, a)` has E6001 at `a` and E4001 at `1`, and
`let x: i32 = select(true, a, 1)` is E4001 at `a` only.
Reading through a place to a part that is not an explicit-copy type
(`p.items[0].x`) is allowed.

Rejected (E6001), accepted after the fix:

```text
struct Bag {
    items: [4]i32
}

fn main() {
    let a = Bag{items: [1, 2, 3, 4]}
    let b = a  // E6001
    let c = copy(a)  // accepted
    print(c.items[0])
}
```

Accepted: `let c = copy(a)`, `print(a.items[0])` (an `i32` read through `a`),
`let d = make_bag()` (9.5).

**9.4** `copy(x)` returns a copy of `x`. `x` must be a place of an
explicit-copy type, possibly in parentheses (`copy((a))` is accepted). A
place of a view type, an arena or a managed type is E6003 (9.6). Any
other argument is error **E6002** ("unnecessary copy"), including a value that
is not a place, such as `copy(make_bag())`.

Accepted: `copy(a)`, `copy((a))` and `copy(a.items)` with `a: Bag` (9.3).
Rejected (E6002): `copy(n)` with `n: i32`, `copy(a.items[0])`,
`copy(make_bag())`.

When `x` has an error or an unknown type (13.3), `copy(x)` is not checked
for E6002 and its type is unknown: `let b: [2]i32 = copy(zeroed())` is
E4009 only.

**9.5** Values that are not places — the result of a call, `copy`, a struct or
array literal, `zeroed()`, `filled(...)`, `select(...)`, and fields or
elements of those — are used without `copy`.

**9.6** Views, arenas and managed types (5.9) are never copied. Using a place of a view type,
of type `Arena` or of a managed type as a value is error **E6003**, in the positions of 9.3 and with
its exceptions, and as the operand of `copy`: a place whose type does not fit
has the error of its position (E4001 for `print(now)` with a slice, E4023 after
`match`, E4027 before `?`), and one whose expected type is unknown
has no error. It keeps its type there, as with E6001.
Passing it to a parameter with a mode is not such a use (6.20), nor is reading
an element or the length, nor reading a field of a pool struct whose type is
not a pool.

Two names therefore never refer to the same elements, except through a borrow
(6.20) or in string literals, which never change.

Accepted: `let first = now[0]`, `draw(now)` with `fn draw(boids: ref []Boid)`,
`print(world.score)` with `world` a pool struct with a field `score: i64`.
Rejected (E6003): `let other = now`, `let other: []Boid = copy(now)`, both at
`now`; `copy(world)` and `copy(world.enemies)`, at `world`.
