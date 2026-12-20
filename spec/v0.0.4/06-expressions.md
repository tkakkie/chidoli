# 6. Expressions

## Typing of expressions and literals

**6.1** Every expression is checked with an optional **expected type** that
comes from its context. A **literal expression** is an expression built only
from numeric literals, unary `-` and `~`, the binary operators
`+ - * / % & | ^`, and parentheses. Number literals have no type of their own; a
literal expression gets its type from, in this order of priority:

1. **A typed partner.** When a literal expression is one operand of a pair
   whose types must match, and the other operand is not a literal expression
   and has a numeric type, it takes the other operand's type. (With a
   non-numeric partner, the next steps apply and, unless the literal is
   itself E4001, the pair is then E4001 (6.2): `1 + p` and `p + 1` with
   `p: Point` are E4001 at `1`.) If the other operand has an error other
   than E6001 or E6003 (whose place keeps its type, 9.3, 9.6) or an unknown type, the
   literal expression is not typed and gives no error (13.3): in
   `let x: u8 = 300 + unknown` only `unknown` is an error. Pairs are listed in 6.2.
2. **The expected type** of its position, if that is a numeric type.
3. **The default:** `f64` if it contains a float literal, otherwise `i64`.

A literal expression gets its type as a whole, from the largest literal
expression it is part of, and passes it down to every literal in it; the
pair order of 6.2 does not apply inside a literal expression. So
`let x = 1 + 2.0` is `f64` and E4001 at `1`. A pair whose enclosing
expression is not a literal expression keeps that order, so in
`print(1 == 2.0)` each side is typed alone, left first, and the pair is
E4001 at `2.0`.

An integer literal can only take an integer type and a float literal only
`f32` or `f64`, or a distinct type of one (5.15); otherwise error **E4001**. Already-typed values are never
converted. A literal expression that is E4001 still has the type it had to take
(so `let x = 1 + 2.0` makes `x` an `f64` for later uses), and like any error
causes no further error in what contains it (13.3): `a[1.0]` and
`x << 1.0` are E4001 at `1.0`, not E4006 or E4015; `let x: u8 = -(1.0)` is
E4001 at `1.0`, not E4002; `if 2.0 + 1 {` is E4001 at `1`, not E4003.

Accepted: `let x: f32 = 0.5`, `a + 1` with `a: u8` (the `1` is `u8`).
Rejected (E4001): `let x: f32 = 1` (write `1.0`), `1 + 2.0`.

**6.2** Expected types and pairs by context:

| Context | How operands are typed |
| --- | --- |
| `let`/`var` initializer with a declared type, global constant with a declared type | Expected type is the declared type |
| Right side of `=` and of `op=` other than `<<=` `>>=` | Expected type is the target's type |
| Right side of `<<=` and `>>=` | Expected type is `u32`, as for the right operand of a shift |
| Argument of a user function, and `b` in `copy_string(mut a, b)` and `is_utf8(b)` | Expected type is the parameter type, except for the kinds of argument that 6.20 adds for a slice parameter |
| `return` value | Expected type is the result type |
| Struct literal field | Expected type is the field type |
| Array literal element | Expected type is the expected element type; with none, the first element is typed without an expected type and its type is expected for the rest. An element of another type is error **E4001** |
| Binary `+ - * / % & \| ^`, comparison operators | The two operands are a pair. The expected type of the whole (not for comparisons) is expected for both |
| Unary `-` `~` | The operand gets the expected type of the whole |
| `<<` `>>` and `wrapping_shl(a, n)` | The left operand gets the expected type of the whole; the right operand is typed separately with expected type `u32` |
| `select(c, a, b)` | `c` expects `bool`; `a` and `b` are a pair with the expected type of the whole |
| `wrapping_add`/`_sub`/`_mul(a, b)` | `a` and `b` are a pair with the expected type of the whole |
| `wrapping_neg(a)` | `a` gets the expected type of the whole |
| Range `for` bounds `a..b` | A pair with no expected type |
| Index `a[i]`, field access `a.f`, `.len`, `i` in `handle_at(p, i)` | `a` has no expected type; `i` expects `i64` |
| Conversion `T(x)` of 6.14, `print(x)`, `copy(x)` | No expected type |
| `filled(v)`, `alloc_filled(mut a, n, v)` | `v` gets the element type of the expected array or slice type |
| `append(mut l, v)` | `v` gets the element type of `l` |
| `insert(mut p, v)`, `set(mut p, h, v)` | `v` gets the element type `E` of `p: Pool[E]` |
| `h` in `get(p, h)`, `set(mut p, h, v)` and `remove(mut p, h)` | `h` gets `Handle[E]` for `p: Pool[E]` |
| The pool argument of `insert`, `get`, `set`, `remove` and `handle_at` | No expected type; one that is not a pool is E4001, and the other arguments then have an unknown expected type (13.3) |
| Capacity of an `arena` statement, `n` in `alloc_zeroed`, `alloc_filled`, `alloc_list` and `alloc_pool` | Expect `i64` |
| Array length `N` in `[N]T` | No expected type (a literal is `i64`) |
| `and` `or` `not`, `if` and `for` conditions, `assert` | Expect `bool` |

Within a pair, the operand that is not a literal expression is typed first
(the left one first if neither or both are literal expressions), then the other. Typing is a single pass from
the outside in: an expected type is passed down, and a partner's type is
passed only to a literal expression. Nothing is inferred backwards, so in
`let x = select(true, zeroed(), 1)` the `zeroed()` is typed first with no expected
type and is E4009.

An expected type is only a **default** for an index `i` in `a[i]` and in `handle_at(p, i)`, for
the right operand of `<<`, `>>` and `wrapping_shl`, for the right side of
`<<=` and `>>=`, for `if` and `for` conditions, and for the operands of
`and`, `or` and `not`: there it is passed only to literal expressions
(6.1), `zeroed()`, `filled(...)` and an empty `[]` (7.2), and the operand
must meet its own requirement instead (6.4, 6.6, 6.12, 7.5, 10.2), so
`a[i + 1]` with `i: u8` is accepted, `if a + 1 {` with `a: i64` is E4003,
and `a[[0]]` is E4006 (`[0]` is `[1]i64`). Everywhere else it is
**required**, and passed down to the operands that get the expected type
of the whole (the table above). A required expected type is checked at the operands
that get it, not through the whole: an operand typed alone or first in its
pair, literal expression or not, is E4001 at it if its type (after 6.1)
differs; the operand typed second is then checked against the first, as
below. A literal expression is one operand here, checked as a whole and
only if it has no error of its own (6.1, 6.3, 6.4: `let x: bool = 5.0 % 2.0`
is E4002 only); its own operators pass nothing down, so
`let x: bool = ~1` is E4001 at `~`, and `let x: bool = 2.0 + 1` is E4001
at `1` only (6.1). So with `a: i64` and `b: bool`,
`let x: i32 = select(true, a, a)`,
`let x: i32 = wrapping_neg(a)` and `let x: i32 = -a` are E4001 at the
first `a`, not at the name of the built-in or the `-`;
`let x: i32 = 1 + a` is E4001 at `a` (and `1` is not typed, 6.1);
`let x: i32 = b + b` is E4001 at the first `b`, not E4002; and
`let x: bool = select(true, 1, 2)` is E4001 at `1`.

When the two operands of a pair have different types, the pair is error
**E4001** at the operand typed second (13.3), and no further requirement on
their type is checked: not the operator table of 6.4, nor the integer type
of range bounds (7.6) or of `wrapping_add`/`_sub`/`_mul` (10.2). When they
have the same type and it does not meet such a requirement, 6.4 gives E4002
at the operator, and range bounds and the `wrapping_*` functions give E4001
at the left operand.

Accepted: `let b: [2]u8 = [1, 255]`, `let c = [x, 1]` with `x: i32` (the `1`
is `i32`). Rejected: `let a = [1, true]` (E4001 at `true`).

**6.3** The value of a literal must be representable in its type; otherwise
error **E4004**. A literal with a folded sign (below) whose type is unsigned
is error **E4002**, as for any unary `-` on an unsigned type (6.4), even when
its value is `-0`; this check comes before E4004. A literal that is E4001
(6.1) is not checked here: `let x: u8 = -1.0` is E4001 at the `-`. A unary `-` whose operand is directly a numeric literal
token (not a parenthesized expression) is part of the literal, whatever
whitespace or comments separate them: `let x: i8 = -128` and
`let x: i8 = - 128` are accepted, `let x: i8 = -(128)` is E4004 because `128`
does not fit `i8`. A float literal is rounded
to the nearest value of its type (ties to even); if the result is infinite,
error **E4004**. Arithmetic between literals is not evaluated at compile time
except in constant contexts (6.9).

Accepted: `let x: u8 = 255`, `let y: f32 = 3.4e38`.
Rejected: `let x: u8 = 256` (E4004), `let x: u8 = -1` (E4002),
`let y: f32 = 1.0e39` (E4004, infinite as an `f32`).

## Operators

**6.4** Both operands of a binary operator (other than `<<` `>>`, `and` and
`or`) must have the same type; otherwise error **E4001**, and the operator
is not checked against the table below (the pair rule of 6.2). Each operand of
`and` and `or` is checked on its own: one that is not `bool` is E4002, so
`true and 1` and `1 and true` are both E4002. Operators apply to these types only;
anything else is error **E4002**, except a right operand of `<<` or `>>`
that is not an unsigned integer, which is E4015 (6.6):

| Operators | Operand types | Result |
| --- | --- | --- |
| `+` `-` `*` `/` | Integer or float | Same type |
| `%` | Integer | Same type |
| unary `-` | Signed integer or float | Same type |
| `&` `\|` `^` | Integer | Same type |
| unary `~` | Integer | Same type |
| `<<` `>>` | Left: integer. Right: unsigned integer | Left type |
| `==` `!=` | Integer, float, `bool` or a handle type (5.17) | `bool` |
| `<` `<=` `>` `>=` | Integer or float | `bool` |
| `and` `or` `not` | `bool` | `bool` |

Accepted: `a + b` and `a < b` with `a, b: i32`, `x << n` with `n: u8`,
`true and not false`.
Rejected: `5.0 % 2.0` (E4002), `-x` where `x: u32` (E4002), `p == q` where
`p` and `q` have the same struct type (E4002), `x << n` where `n: i32` (E4015 — see 6.6).
Rejected (E4001): `a + b` with `a: i32` and `b: i64` (at `b`, 13.3), `p + 1`
with `p: Point` (at `1`, not E4002).

**6.5** Integer arithmetic is exact or stops. `+`, `-`, `*` and unary `-`
stop with **R0101** if the mathematical result is not representable in the
type. `/` and `%` stop with **R0102** if the divisor is zero, and with
**R0101** for the minimum value of a signed type divided by, or taking the
remainder by, `-1`. Division truncates toward zero; the remainder has the
sign of the dividend (`-7 / 2 == -3`, `-7 % 2 == -1`). `~a` flips every bit
of `a` within its type's width.

Accepted: `print(-7 / 2)` prints `-3`. Stops with R0101 at `+`: `print(x + 1)`
with `let x: i8 = 127`. Stops with R0102 at `/`: `print(1 / 0)`.

**6.6** Shifts. The right operand of `<<` and `>>` must have an unsigned
integer type; otherwise error **E4015**. If the shift amount is greater than
or equal to the bit width of the left operand's type, the program stops with
**R0103**. `a << b` is `a × 2^b`, and stops with **R0101** if that is not
representable. `a >> b` is `a ÷ 2^b` rounded toward negative infinity (an
arithmetic shift for signed types). The amount is checked first, so
`x << 8` with `x: u8` stops with R0103, not R0101; the same holds for
`<<=` and `>>=`.

Accepted: `x << 3` (the `3` is `u32`), `x >> n` with `n: u8`.
Rejected (E4015): `x << n` with `n: i32`. Stops, with `let x: u8 = 200`:
`print(x << 1)` (R0101), `print(x << 8)` (R0103).

**6.7** Floating-point arithmetic follows IEEE 754 with round-to-nearest-even,
in the precision of the operand type. Operations are never fused or
reordered. Subnormal values are kept (no flush to zero). Division by zero
produces infinity or NaN and does not stop. `==` on NaN is `false`, `!=` on
NaN is `true`.

**6.8** `and` and `or` evaluate the right operand only if needed.

## Constants

**6.9** Constant contexts are exactly: the initializer of a global constant,
and the length `N` of an array type. In a constant context the expression must
be a **constant expression**: built only from number literals, `true`, `false`, names
of global constants, operators, conversions (6.14), struct literals, array
literals, `zeroed()`, `filled(...)`, and `copy(g)` where `g` is the name of a
global constant, possibly in parentheses (9.4 applies: E6002 if its type is
not an explicit-copy type) (so
`let b: [4]i32 = copy(a)` and `copy((a))` work for a global `a`). Field access, indexing, `.len`, calls to user functions,
`select`, `clock_ns`, `print`, `assert` and the `wrapping_*` functions are not
allowed there (**E7002**, anchored as in 13.3); a call that is
not allowed is not checked further, not its arguments either, so
`let x = print(1)` and `let x = clock_ns(1)` at top level are E7002 at the
name. This holds for every call whose name is neither a primitive type,
`zeroed`, `filled` or `copy` nor allowed by 5.16, whatever the name refers to:
`let x = missing()` is E7002 at `missing` only, not E3001. The base and index of a field access, `.len` or index are checked
as usual (an error there may be reported instead, 13.3); the access itself
is not checked further:
`let x = clock_ns().len` has E7002 at `clock_ns` and at the `.`. A name in a constant expression is resolved as
anywhere else (4.3–4.6); if it names a visible local, arena, parameter or loop
variable, it is not a global constant and is E7002 at the name. The operand
of `copy`, with its parentheses removed, is checked like any constant
expression, but not evaluated, so an error in it is reported as usual
(`copy(a.items)` is E7002 at the `.`, `copy((n))` with a local `n` is E7002
at `n`). An operand
with no such error that is not the name of a global constant is E7002 at
its first token (13.3), not E6002: `copy([1, 2])` is E7002 at the
`[`, and `copy(1 / 0)` is E7002 at the `1`. A constant expression is
evaluated only when none of its parts has an error and nothing it needs
is unknown (13.3). A
requirement of its context, such as the type of an array length (5.3), does
not prevent evaluation. A constant
expression is evaluated at compile time with exactly the run-time semantics,
including left-to-right order and the short-circuiting of `and` and `or`; a
run-time stop during that evaluation is instead error **E7001**.

Everywhere else, expressions are evaluated at run time, even if every operand
is a literal or a global constant. An implementation may fold them in
advance only if output, stops and their order are unchanged.

Rejected (E7001):

```text
let big: i32 = 2147483647
let bigger: i32 = big + 1
```

Accepted, prints `1` and stops with R0102 on line 3:

```text
fn main() {
    print(1)
    print(10 / 0)
}
```

Accepted, `1 / 0` is never evaluated:

```text
let ok: bool = false and 1 / 0 == 0
```

**6.10** A global `let` must have an initializer (**E7002**, also when it has
no type, so `let g` alone at top level is E7002, not E4009). The type may be
omitted; otherwise 7.1 and 7.2 apply as for locals. Global constants
may refer to each other in any order, but not in a cycle. A cycle exists if a
global constant depends on itself, where a global constant depends on every
global constant named as a value in its initializer or in its declared type
(a name expression, as in an array length or the operand of `copy`; not a
type, struct, called or field name), and on every
global constant so named in the array lengths of any struct or union named in its
initializer or type (transitively through all parts named in 5.4). The names are
collected as written, before the initializers are checked and also in parts
that are not checked (6.9), so a cycle is
error **E7003** even when an initializer in it has another error; either
may be reported (13.3). So `let a: a = 1` and `let x = Box{x: 1}` have no
cycle. A
constant or array length that depends on a cycle, directly or not, is not
evaluated, so it gives no E7001, and gets no error that needs the value of
a constant in the cycle, or the type of one declared without a type; an
array type whose length needs such a value is an array of its element type
of unknown length. Other errors are reported as usual (`missing` in
`let x = missing + a`).

Accepted (forward reference):

```text
let total: i64 = half * 2
let half: i64 = 8
```

Rejected (E7003):

```text
let a: i64 = b + 1
let b: i64 = a + 1
```

Rejected (E7003 at `g`, not E4011: `g` depends on `n` through its type):
`struct Grid {` / `cells: [n]u8` / `}`, then `let g: Grid = zeroed()` and
`let n = copy(g)`. With `let n: i64 = 4` it is accepted.

## Places, fields and indexing

**6.11** `s.f` reads field `f` of struct `s`; an unknown field is error
**E4005**. `a.len` on an array, slice, list or string gives its length as an `i64` value
(of a list: its length now, not its capacity; of a string: its bytes); it is not a
place and cannot be assigned (3.7). `a` is evaluated as usual (calls run,
index expressions are evaluated and checked), but no stored value of `a` is
read (of a slice, list or string only its length), also when `a` is itself a field or element: `a.len`, `grid[0].len` and
`b.items.len` do not need the place to be initialized (8.1) and are not a
use of it as a value (9.3). Any field access on a type other than these, structs and pools (below), any field
other than `len` on an array, slice, list or string, and `.len` on a struct without a field `len`
are error **E4005**.

Accepted, with `p` a struct with fields `x` and `y`, and `a: [4]i32`: `p.x`,
`a.len`. Rejected (E4005): `p.z`, `p.len`, `n.len` and `n.x` with `n: i32`,
`a.x`.

The only field of a pool `b` is `rows`, its elements in row order (5.17); any
other field, `len` included, is E4005. `b.rows` is a place rooted where `b`
is (9.2, 6.20), with no type of its own, written only in these three ways:

- `b.rows[i]`, the element at row `i`, a place of type `E` for `b: Pool[E]`
  (6.12);
- `b.rows.len`, the number of its elements, an `i64`, read as `a.len` is;
- the whole argument for a parameter `ref []T` or `mut []T` (6.20), possibly
  in parentheses for `ref`; if `E` is not `T`, that is E4001 at the argument.

Any other use of `b.rows` is error **E4029**, at `rows`, except as an
argument whose expected type is unknown (13.3), such as one of a call with
E3001, E4007 or E4021, which has no error of its own.

Accepted, with `bodies: Pool[Body]` and `fn age_all(rows: mut []Body)`:
`bodies.rows[0].life`, `bodies.rows.len`, `age_all(mut bodies.rows)`.
Rejected: `bodies.len` (E4005); `let r = bodies.rows`, `print(bodies.rows)`,
`bodies.rows.cap` and `for i in 0..bodies.rows {` (E4029); `total(bodies.rows)`
with `fn total(xs: ref []i64)` (E4001).

**6.12** `a[i]` requires `a` to be an array, slice, list or string, or the rows of a pool (6.11) (otherwise **E4006**; an element of a
string is one byte, a `u8`) and `i` to
have an integer type (otherwise **E4006**). If `i < 0` or `i >= a.len`, the
program stops with **R0201** before any element is read or written. This
covers every integer type, including the full range of `u64`.

Accepted: `a[i]` with `a: [4]i32` and `i: u8`. Rejected (E4006): `n[0]` with
`n: i32`, `a[true]`. Rejected (E4001 at the first `[`, the literal is
`[1]i64`, 6.2): `let x: i32 = [1][0]`. Stops with R0201: `print(a[4])` with `a: [4]i32`.

**6.13** Field access and indexing also apply to values that are not places,
such as the result of a call: `make_bag().items[0]`. The result is a value,
not a place.

## Conversions

**6.14** `T(x)`, where `T` is a numeric primitive type, converts `x` to `T`.
It takes exactly one argument (**E4007**). The argument must have a numeric
type different from `T`; otherwise error **E4014**. A literal argument is `i64` or `f64` (6.2).

| From | To | Result |
| --- | --- | --- |
| Integer | Integer | Same value; stops with **R0104** if not representable |
| Integer | Float | Nearest representable value, ties to even |
| Float | Integer | First truncated toward zero; stops with **R0104** if `x` is NaN or infinite, or the truncated value is not representable |
| `f64` | `f32` | Nearest value, ties to even; may become infinite |
| `f32` | `f64` | Exact |

`bool` converts to and from nothing but a distinct type (5.15): `bool(x)`, and `i32(b)` with `b: bool`,
are error **E4014**. Examples: `u8(-0.5)` is `0`;
`i8(-128.5)` is `-128`; `i8(127.9)` is `127`; `i8(128.0)` stops with R0104;
`u64(-1.0)` stops with R0104.

Accepted: `f32(n)` with `n: i64`, `i32(2.5)` (which is `2`).
Rejected: `i64(1)` (E4014, the literal is already `i64`), `f32(1, 2)` (E4007).

## Composite literals

**6.15** A struct literal `Name{f1: e1, f2: e2}` must list every field of the
struct exactly once, in declaration order; otherwise error **E4008**, and
the field expressions are not checked against field types (13.3). Each
field's expression must have the field's type (**E4001**).

Accepted: `Particle{x: 0.0, y: 0.0, vx: 1.0, vy: 1.0}`.
Rejected (E4008): `Particle{y: 0.0, x: 0.0, vx: 1.0, vy: 1.0}`. Rejected
(E4001, at `true`): `Point{x: true, y: 0.0}` with `Point` of 8.2.

A struct literal of a pool struct (5.9) stands only as the whole
initializer of a `let` or `var` declaration, possibly in parentheses;
anywhere else, as an argument, an operand or with a field or element
selected from it, it is error **E4030**, at its name. Its pool fields are
`alloc_pool` calls, since nothing else has a pool type without being a place
(9.6).

Accepted, with `World` a pool struct with the fields `enemies: Pool[Enemy]`
and `score: i64`:
`var world = World{enemies: alloc_pool(mut storage, 256), score: 0}`.
Rejected (E4030): `print(World{enemies: alloc_pool(mut storage, 4), score: 0}.score)`,
`inspect(World{enemies: alloc_pool(mut storage, 4), score: 0})` with
`fn inspect(world: ref World)`.

**6.16** An array literal `[e1, e2, ...]` with an expected array type must
have exactly as many elements as the type's length; otherwise error **E4018**.
With no expected type, its type is `[n]T` where `n` is the element count and
`T` is the first element's type (6.2); an empty `[]` with no expected type is
error **E4009**. If `T` would not be a value type (5.9), that is error **E4020** at
the `[`, and the elements have an unknown expected type (13.3), so `["a"]`, and `[now]` with a slice `now`, have E4020 only. With an expected type that is not an array type, an array
literal, empty or not, is error **E4001** at its `[`. After E4018 or this
E4001 no element is checked against an element type (13.3):
`let x: i32 = [true]` is E4001 at the `[` only.

Accepted: `let a: [3]i32 = [1, 2, 3]`, `let b: [0]i32 = []`, `let c = [1.0, 2.0]`
(`[2]f64`). Rejected: `let a: [3]i32 = [1, 2]` (E4018), `let e = []` (E4009),
`let x: i32 = []` (E4001).

## Evaluation order

**6.17** Expressions are evaluated left to right. For a binary operator, the
left operand is fully evaluated before the right. Call arguments are
evaluated left to right, then the stack check of 11.3 happens, then the call.
`a[i]` evaluates `a`, then `i`, then checks bounds. An operator's or
conversion's check (and its stop) happens after its operands are evaluated.

**6.18** In `place = e` and `place op= e`, the place's indices are handled
left to right first, each one evaluated and bounds-checked before the next is
evaluated (so in `a[5][g()] = h()` with `a: [2][2]i32`, `g` never runs); then
`e` is evaluated, then (for
`op=`) the old value is read and the operation is checked, then the store
happens.

Accepted, prints `1` and stops with R0201 at the `[` on line 4 — the left side
is checked before `f()` would run, so `f` is never called:

```text
fn main() {
    var a: [2]i32 = zeroed()
    print(1)
    a[5] = f()
}

fn f() -> i32 {
    print(2)
    return 0
}
```

Accepted, prints `1`, `2` and `3`: the index is evaluated before the right
side.

```text
fn pick() -> i64 {
    print(1)
    return 0
}

fn value() -> i32 {
    print(2)
    return 3
}

fn main() {
    var a: [1]i32 = zeroed()
    a[pick()] = value()
    print(a[0])
}
```

## Calls

**6.19** A call of a user function must pass exactly as many arguments as the
function has parameters (**E4007**; then no argument is checked against a
parameter, 13.3), and each argument must have the
parameter's type (**E4001**). An argument for a parameter without a mode is
copied into it (9.1, 9.3); 6.20 covers the others. The call's type is the function's result type; a function with no
result type can only be called as a statement (7.4).

With `fn scale(x: f32, k: f32) -> f32`: accepted, `let y = scale(1.0, 2.0)`;
rejected, `let y = scale(1.0)` (E4007) and `let y = scale(d, 2.0)` with
`d: f64` (E4001).

**6.20** Modes. An argument has `mut` exactly when its parameter is `mut`;
otherwise error **E4021**, also for built-ins (10.1) and conversions. An
argument with E4021 has an unknown expected type (13.3) and is not checked for
E5003.

A parameter with a mode is a **borrow**: no element or field is copied.

- **`mut`**: the parameter is another name for the argument's place until the
  call returns, so every write to it changes that place. The place must be
  rooted in a `var` local, a `mut` parameter or the name of an arena;
  otherwise error **E5003**, as for an element of a `str`, whatever its root.
- **`ref`**: the parameter names the argument's value, and cannot be changed
  (8.3). A place is not copied, so it never gives E6001. Any other
  expression is evaluated, and its value is kept until the call returns.

For a parameter `ref []T` or `mut []T`, the whole argument may also be one of
these, possibly in parentheses for `ref`. Any other argument has the expected
type `[]T`.

- A place of type `[N]T` or `List[T]`, or `b.rows` of a pool `b: Pool[T]`.
- For `ref []T`, an array literal. Its expected type is `[n]T`, where `n` is
  the number of its elements, and 5.6 applies to that type at its `[`.

The parameter is then a slice of its elements, and its length is the array's, or
the list's or the pool's number of rows when the argument is evaluated.

Accepted, prints `6`, `9` and `0`:

```text
fn total(scores: ref []i32) -> i32 {
    var sum: i32 = 0
    for i in 0..scores.len {
        sum += scores[i]
    }
    return sum
}

fn raise_first(scores: mut []i32, by: i32) {
    scores[0] += by
}

fn main() {
    var scores: [3]i32 = [1, 2, 3]
    print(total(scores))
    raise_first(mut scores, 3)
    print(total(scores))
    print(total([]))
}
```

Rejected, in that `main`: `raise_first(scores, 3)` and `print(mut scores[0])`
(E4021), `print(total(scores[0]))` (E4001), and `raise_first(mut fixed, 3)` after
`let fixed: [1]i32 = [1]` (E5003).

**6.21** A borrowed place is evaluated in its turn among the arguments (6.17):
its index expressions are evaluated and bounds-checked from left to right, as
in 6.18, and this fixes the place. Its value is not read then.

Accepted, prints `1`, `2` and `3`: `raise(mut a[pick()], value())` in place of
the assignment in the last program of 6.18, where `fn raise(x: mut i32, by: i32)` does
`x += by`. Stops with R0201 at the `[`, before `f` runs: `raise(mut a[5], f())` with
`fn raise(x: mut i32, by: i32)`, `fn f() -> i32` and
`var a: [2]i32 = zeroed()`.
