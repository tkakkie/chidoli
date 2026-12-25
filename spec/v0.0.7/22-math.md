# 22. Floating-point arithmetic and vectors

**22.1** Floating-point results. For the same operands, every floating-point
operation gives the same result on every platform of 1.3, with every C compiler
that builds the program, with every option of 12.2, in both implementations and
in constant expressions (6.9). In particular:

1. **One rounding.** The result of `+`, `-`, `*`, `/` and `sqrt`, of a conversion to
   `f32` or `f64` (6.14) and of a float literal (6.3) is the exact mathematical
   result, rounded once to the nearest value of the result type, ties to even, as
   IEEE 754 defines it for binary32 (`f32`) and binary64 (`f64`). No result has
   more precision or range than its type, also not on the way into the next operation.
2. **As written.** Each operation of the source is carried out by itself, on the
   operands that 3.8 and the parentheses give it, in the order of 6.17. Two
   operations are never fused into one with a single rounding, and none is
   regrouped, left out or replaced, except where the result is the same for all
   operands, those of rules 3 to 5 included. So `(a + b) + c` is not `a + (b + c)`,
   `a * b + c` rounds twice, `x / 3.0` is not `x * (1.0 / 3.0)`, `x + 0.0` is not `x`
   (it is `0.0` for `-0.0`), and `x * 0.0` and `x - x` are not `0.0` (they can be NaN).
3. **Signed zeros and subnormals.** Both zeros exist, and an exact sum or
   difference of zero is `0.0`, but `-0.0` for `-0.0 + -0.0` and `-0.0 - 0.0`.
   A product or quotient that is not NaN, including one that is zero or an infinity, is
   negative if exactly one of its operands has a negative sign, and positive otherwise: `-0.0 * 2.0`
   and `0.0 / -2.0` are `-0.0`, and so is `1.0 / -inf`. A result other than zero
   that rounds to zero keeps the sign of the exact result, and a conversion
   between `f32` and `f64` keeps the sign of a zero. A float literal with a folded
   sign (6.3) is negative, also when it rounds to zero: `-0.0` is `-0.0`. An integer
   converted to `f32` or `f64` (6.14) is `0.0` for `0`. Unary `-` changes the sign
   and nothing else, so `-x` is not `0.0 - x`. Subnormal values are kept, as
   operands and as results; none is replaced by zero.
4. **No stops.** A result is an infinity with its sign if the exact result,
   rounded as in rule 1 but with no limit on the exponent, is larger in magnitude
   than the largest finite value of its type; one that rounds to that value is
   that value. A
   number other than zero, or an infinity, divided by a zero is an infinity, whose sign is negative if
   exactly one of the two has a negative sign. The results without a
   value are NaN: `0.0 / 0.0`, an infinity divided by an infinity, zero times an infinity,
   the difference of two infinities of the same sign (or the sum of two of
   different signs), and `sqrt` of a number or an infinity below zero.
5. **NaN.** An operation of rule 1 with a NaN operand gives NaN. Every comparison with a NaN is
   `false`, except `!=`, which is `true`. The sign and the other bits of a NaN are not
   specified, and nothing in the language depends on them: `print` writes `nan` (12.4), a conversion
   to an integer type stops with R0104 (6.14) and a record holds `nan` (18.2). Only a C function
   (10.9) can see them.
6. **Comparison.** `0.0 == -0.0` is `true`. Otherwise values compare by their
   mathematical values, an infinity being larger or smaller than every number.

A program cannot change the rounding or any other part of the floating-point
environment that 10.9 names, and a C function must not. The flags that C keeps of
earlier exceptions, such as an inexact result, are no part of it: any operation may set them, and what they
hold when a C function is called is not specified.

Accepted, prints `0.300000012`, `inf`, `-0`, `nan` and `false`:

```text
fn main() {
    let a: f32 = 0.1
    let b: f32 = 0.2
    let zero = 0.0
    let none = zero / zero
    print(a + b)
    print(1.0 / zero)
    print(-zero)
    print(none)
    print(none == none)
}
```

Stops with R0104 at `i64`, since the root is NaN (6.14): `print(i64(sqrt(-1.0)))`.

Accepted, prints `0` and `false`: the product is rounded before the subtraction,
and the two sums are grouped as they are written.

```text
fn main() {
    let x = 1.1
    let square = x * x
    print(x * x - square)
    let a = 0.1
    let b = 0.2
    let c = 0.3
    print((a + b) + c == a + (b + c))
}
```

**22.2** Vector types. `Vec2`, `Vec3` and `Vec4` are predeclared structs with the
fields `x` and `y`, `x`, `y` and `z`, and `x`, `y`, `z` and `w`, in this order, all
of the type `f32`. They follow every rule for a struct with these fields: the sizes
8, 12 and 16 with the alignment 4 (5.5), the literal `Vec2{x: 1.0, y: 0.0}` (6.15),
fields that are places, copies without `copy` (9.1), no `==` (E4002) and no `print`
(E4001). This section calls them **vectors**, and adds operators, functions and
swizzles.

Accepted: `let up = Vec2{x: 0.0, y: 1.0}`, `up.y`, `var v: Vec3 = zeroed()`,
`v.z = 1.0`, a struct field `pos: Vec2`.
Rejected: `Vec2(0.0, 1.0)` (E3005), `Vec2{x: 1.0}` (E4008), `up == up`
(E4002), `print(up)` (E4001), `struct Vec2 {` (E3002).

**22.3** Vector operators. With `a` and `b` of the same vector type `V` and `s` of the type
`f32`, these operators are defined in addition to those of 6.4:

| Written as | Result, of the type `V` |
| --- | --- |
| `a + b`, `a - b` | Each component is the sum or difference of the two components |
| `-a` | Each component with its sign changed |
| `a * s`, `s * a` | Each component is the component of `a` times `s` |
| `a / s` | Each component is the component of `a` divided by `s` |

Each component is one operation of 22.1; a division is never a multiplication by
`1.0 / s`. `a * s`, `s * a` and `a / s` are exceptions to the rule of 6.4 that both
operands have the same type, and `a *= s` and `a /= s` to the pair of 7.3. `a += b`, `a -= b`, `a *= s` and `a /= s` follow 7.3 and 6.18. The place is
evaluated once, and its old value is read as a whole before any component is written.

Every other operator with a vector operand follows 6.4 as it stands: the two
operands of a pair of different types are E4001 (6.2); each operand of `and`
and `or`, and the left operand of `<<` and `>>`, is checked on its own; and since
its table has no vectors, the operator is otherwise error **E4002**, at the
operator, except a vector to the right of `<<` or `>>`, which is E4015. `a * b` and `a / b` for two vectors, of the same type or
not, and `s / a` are E4002 only, as 22.4 says.

The operators are allowed in constant expressions (6.9).

Accepted, prints `4`, `-1` and `0.5`:

```text
fn main() {
    let a = Vec2{x: 1.0, y: 2.0}
    var b = a * 3.0 + Vec2{x: 1.0, y: -7.0}
    print(b.x)
    print(b.y)
    b /= 8.0
    print(b.x)
}
```

Rejected, with `a, b: Vec2` and `c: Vec3`: `a * b`, `a * c`, `a / b`, `1.0 / a`, `a *= b` and `a < b`
(E4002, at the operator); `a + c` and `a == c` (E4001 at `c`); `a + 1.0` (E4001 at `1.0`).

**22.4** Typing of the operators. `+`, `-` and unary `-` follow 6.2. `*` and `/`
follow it too, in its single pass and in the order of its pairs, with these
changes:

- An expected vector type of the whole is not passed on to the operands. It is
  checked against the result instead: E4001 at the first token of the whole
  expression, unless an operand has an error or an unknown type (13.3). Any
  other expected type is passed on, and checked at the operands, as 6.2 says.
- When the operand typed first (6.2) is a vector without an error, and it is not
  the right operand of `/`, the other operand is typed by itself, not as its
  partner (step 1 of 6.1 does not apply), with the required expected type `f32`,
  whatever the expected type of the whole is. A literal expression takes this
  type too. A vector that is E4001 against a required expected type (6.2) leaves
  the other operand an unknown expected type (13.3).
- When the operand typed second is a vector and the first is not, a first operand
  with an error or an unknown type gives no further error (13.3). Otherwise, for
  `*` (for `/` see the next point), the first must be an `f32`, or that is E4001 at it; it was typed before the vector
  was seen, and nothing is inferred backwards. Only if the first is an `f32`
  without an error, and the expected type of the whole is required and is no
  vector type, the vector is then E4001 at its first token,
  as an operand typed second that differs from it.
- A vector typed second after a vector, and a vector as the right operand of `/`,
  are E4002 at the operator. Such a vector is not checked against its expected type, neither
  the `f32` above nor that of the whole. This is about the operand itself,
  parentheses aside: a part of it to which 6.2 or 22.5 passes the expected type is
  checked, and if that part is E4001, as `b` in `a * -b`, the operand has an error.
  If either operand has an error, there is no E4002 (13.3). An operand not typed
  yet when the E4002 is found has an unknown expected type, so `1 / a` is E4002 only.

In `a *= s` and `a /= s`, the place `a` is the operand typed first. A place `s` whose
type is not a vector type makes no vector operator: `s *= a` and `s /= a` are E4001 at `a` (7.3).

Accepted, with `a: Vec2` and `s: f32`: `a * 2.0`, `-0.5 * a`, `a / sqrt(2.0)`, `s * a`,
`let v: Vec2 = s * a`.
Rejected: `a * 2` (E4001 at `2`), `a * n` and `n * a` with `n: f64` (E4001 at `n`),
`sqrt(2.0) * a` (E4001 at `sqrt`: it is typed first, with no expected type, and is an `f64`;
write `a * sqrt(2.0)`), `let v: Vec2 = zeroed() * 2.0` (E4009 at `zeroed`),
`let v: Vec3 = a * 2.0` and `let v: Vec2 = s * s` (E4001 at the first token after `=`),
`let v: Vec2 = s * 1` (E4001 at `1` only), `let x: f32 = s * a` and
`let x: i32 = 2.0 * a` (E4001 at `a`), `let x: i32 = s * a` (E4001 at `s` only).
Rejected, also with `b: Vec2`: `a * -b`, `a * (b + b)` and `a * sqrt(b)` (E4001 at the first `b` only),
`let x: f32 = a * b` (E4001 at `a` only), `true / a`, `let x: f32 = 1.0 / a` and
`let x: f32 = s / a` (E4002 only), `let x: f32 = 1.0 / -a` (E4001 at `a` only).

**22.5** Functions. These built-ins (10.1) join those of section 10:

| Built-in | Signature | Meaning |
| --- | --- | --- |
| `dot(a, b)` | `a`, `b`: the same vector type → `f32` | `a.x * b.x + a.y * b.y`, then `+ a.z * b.z`, then `+ a.w * b.w`, as far as the type has these fields, evaluated as this expression is (3.8) |
| `cross(a, b)` | `a`, `b`: `Vec3` → `Vec3` | The vector with `x` = `a.y * b.z - a.z * b.y`, `y` = `a.z * b.x - a.x * b.z` and `z` = `a.x * b.y - a.y * b.x`, each evaluated as this expression is |
| `sqrt(x)` | `x`: `f32` or `f64`; the result has the type of `x` | The square root, rounded as 22.1 says. `sqrt(-0.0)` is `-0.0`, the root of `inf` is `inf`, and for any other `x` below zero the result is NaN |

- `a` and `b` of `dot` are a pair with no expected type (6.2): two operands of different types are E4001 at the
  one typed second (6.2), and two of one type that is no vector type are E4001 at the left one.
- `a` and `b` of `cross` expect `Vec3`.
- `x` of `sqrt` gets the expected type of the whole, and with none it is typed as 6.1 says. If `x` is then
  neither an `f32` nor an `f64`, nor of a lanes type (28.5), also if it is of a distinct type (5.15), that is E4001 at `x`.
- As for the other built-ins, a wrong number of arguments is E4007, an unused result
  E4017 (7.4), and a call in a constant expression E7002 (6.9).

Accepted, prints `11`, `1` and `1.41421354`:

```text
fn main() {
    let a = Vec2{x: 1.0, y: 2.0}
    let b = Vec2{x: 3.0, y: 4.0}
    print(dot(a, b))
    let up = cross(Vec3{x: 1.0, y: 0.0, z: 0.0}, Vec3{x: 0.0, y: 1.0, z: 0.0})
    print(up.z)
    let root: f32 = sqrt(2.0)
    print(root)
}
```

Rejected, in that `main`: `dot(a, up)` (E4001 at `up`), `dot(1.0, 2.0)` (E4001 at
`1.0`), `cross(a, b)` (E4001 at `a`), `sqrt(4)` (E4001 at `4`), `sqrt(a.x, a.y)`
(E4007).

**22.6** Swizzles. If `v` has a vector type, `v.s` with a name `s` of two to four
letters, each the name of a field of `v`, is a **swizzle**: a `Vec2`, `Vec3` or
`Vec4` by the number of letters, whose components are the fields that the letters name,
in this order. A letter may be repeated. `v` is evaluated once.

A name after the `.` that is neither a field nor such a sequence is E4005 (6.11).
A struct that the program declares has no swizzles, only fields.

A swizzle is a value and not a place, also when `v` is a place:

- An assignment target or a `mut` argument whose chain contains a swizzle is
  error **E5008**, at its first token. It is found and treated like one that contains
  `.len` (3.7, 3.14).
- As an argument for a `ref` parameter it is a value that is kept until the call
  returns (6.20).
- The place that it uses (8.7) is `v`, as for `.len`, and `v` must be initialized (8.1).
- In a constant expression it is E7002, like a field access (6.9).
- In the cost of 11.3 it counts as an expression of its own type, and a place `v`
  before it as the receiver of a `.field`.

Accepted, prints `2`, `1` and `3`:

```text
fn main() {
    let v = Vec3{x: 1.0, y: 2.0, z: 3.0}
    let w = v.yx
    print(w.x)
    print(w.y)
    print(v.zzz.y)
}
```

Rejected, with `var v: Vec3`, `a: Vec2` and `fn turn(v: mut Vec2)`: `a.xz` and
`v.xyzxy` (E4005 at the name), `v.xy = a`, `v.xy.x = 1.0` and `turn(mut v.xy)` (E5008 at `v`), and
`push(mut v.x, v.yz)` (E5009) with `fn push(x: mut f32, by: Vec2)`; `show(mut v.xy)` with
`fn show(x: Vec2)` (E4021 only, 6.20).

**22.7** Help texts. These rows belong to the table of 13.5:

| Trigger | Code | Help |
| --- | --- | --- |
| `a * b` with two vectors of the same type | E4002 | Write `dot(a, b)` for the dot product, or multiply the components one by one. |
| `a / b` or `s / b` with a vector `b` | E4002 | Divide the components one by one. |
| `Vec2(1.0, 0.0)`, and the same with `Vec3` or `Vec4` | E3005 | Name the components: `Vec2{x: 1.0, y: 0.0}`. |
| A target or `mut` argument whose chain contains a swizzle (22.6) | E5008 | A swizzle is a value. Assign the fields one by one. |

**22.8** Translation to C. This continues 14.

- `Vec2`, `Vec3` and `Vec4` are `struct Vec2`, `struct Vec3` and `struct Vec4` in every program (27.5), with
  `float` members `x`, `y`, `z` and `w` as far as the type has them, and with the assertions of 14.3.
- A vector operator evaluates its operands into temporaries (14.6), then computes each component with one
  C operator on `float`, from `x` on, into a temporary that holds the result. For `op=` the
  result is stored after all its components are computed.
- `dot` and `cross` evaluate `a` and `b` into temporaries, then compute the expressions of 22.5 with C
  operators on `float`, grouped as they are there.
- `sqrt` is `sqrtf` for `f32` and `sqrt` for `f64`, from `<math.h>`. On the platforms of 1.3 both give
  the nearest value.
- A swizzle evaluates `v` as 6.11 says and copies the members that it names.
- A float literal or a constant is written so that C gets exactly the value of 6.3 and 6.9, with the
  type `float` for an `f32`. So it is rounded once.

With the flags of 14.9, C does what 22.1 asks: `-ffp-contract=off` forbids fused operations, `FLT_EVAL_METHOD == 0`
(14.1) means no extra precision, and no flag lets the C compiler regroup operations, ignore NaN, infinities or the sign of zero, or
treat subnormal values as zero. The generated C and the runtime never change the floating-point environment (22.1),
and use no `#pragma` and no attribute that would allow any of this. The one exception is the `#pragma` of 21.9 under its conditions, with which every result is still that of 22.1.
The accepted examples of 22.1 to 22.6 apply to this translation.
