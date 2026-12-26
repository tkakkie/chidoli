# 28. Lanes and masks

**28.1** Types. These four types are predeclared:

| Type | A value is | Size | Alignment |
| --- | --- | --- | --- |
| `f32x4`, `f32x8` | 4 or 8 `f32` | 16, 32 | 4 |
| `boolx4`, `boolx8` | 4 or 8 `bool` | 16, 32 | 4 |

The first two are the **lanes types**, the other two the **mask types**. The values that a value of one holds are its
**lanes**, numbered from 0. `f32x4` and `boolx4` **belong together**, as `f32x8` and `boolx8` do: they have as many lanes.

They are value types (5.9) of the depth 0 (5.6), no explicit-copy types (5.7), and may stand wherever a value type may
(5.10). None of them is a primitive type, a struct or an array. So none stands after `distinct`, as a key of a map (25.1),
as the element of a column array or slice (21.1) or, at any depth, in the type of an external function (27.1): all E4020. They have
no fields, `len` included (E4005), no conversion (E4014 for `f32(v)`, E3005 for `f32x8(x)`) and no `print` (E4001).

`zeroed()` gives lanes that are all `0.0`, or `false`. `filled(x)` with an expected lanes or mask type is accepted too: `x`
expects `f32` or `bool`, is evaluated once, and is the value of every lane; such an expected type is no wrong shape (13.3). Both are allowed in constant expressions (6.9).
There is no literal of lanes, and a single number becomes one only by `filled`.

Accepted: `let step: f32x8 = filled(dt)` with `dt: f32`, `var sums: f32x4 = zeroed()`, `let none: boolx8 = zeroed()`,
`sums = other` with `other: f32x4`, the types `[4]f32x8`, `List[f32x4]` and `Option[boolx4]`, a struct field `speed: f32x8`,
`fn blend(a: f32x4, b: f32x4) -> f32x4 {`, and `let half: f32x8 = filled(0.5)` at top level.
Rejected: `let v = filled(1.0)` (E4009), `let v: f32x8 = 1.0` (E4001 at `1.0`), `let v: f32x8 = filled(1)` (E4001 at `1`),
`let v: f32x4 = w` with `w: f32x8` (E4001 at `w`), `v.x` and `v.len` (E4005), `copy(v)` (E6002), `print(v)` (E4001),
`type Speed = distinct f32x4` and `Map[f32x4, i64]` (E4020 at `f32x4`), `struct f32x4 {` (E3002).

**28.2** Operators. With `a` and `b` of one lanes type `L`, `m` and `n` of one mask type `M`, and `K` the mask type that belongs
to `L`, these operators are defined in addition to those of 6.4 and 22.3:

| Written as | Result | Each lane is |
| --- | --- | --- |
| `a + b`, `a - b`, `a * b`, `a / b`, `-a` | `L` | The operation on the lanes with the same number |
| `a == b`, `a != b`, `a < b`, `a <= b`, `a > b`, `a >= b` | `K` | The comparison of the lanes with the same number |
| `m & n`, `m \| n` | `M` | `true` if both lanes, or at least one, are `true` |
| `~m` | `M` | `true` if the lane of `m` is `false` |

Each lane is one operation of 22.1, so none stops, a comparison with a NaN gives what it gives for one `f32`, and the result
is the same on every platform, however many lanes its machine computes at once. An implementation never fuses the operations
of a lane, and never regroups them.

`a += b`, `a -= b`, `a *= b`, `a /= b`, `m &= n` and `m |= n` follow 7.3 and 6.18. The place is evaluated once, and its old
value is read as a whole before any lane is written. The operators are allowed in constant expressions.

The operands are typed as 6.2 says, or 22.4 beside a vector, with no exception for a single number: the two operands of `+`, `-`, `*`, `/`, `&`, `|` and of a comparison are a pair, and the expected type of the whole
is expected for both operands of such a pair, but not in a comparison. Every other operator follows 6.4 as it stands: two operands of a pair with different types are E4001. Its table has no lanes and no
masks: `%` and `^` on either, arithmetic and comparisons on masks, `&`, `|` and `~` on lanes, and `and`, `or` and `not` on
either are **E4002**. So is a shift, `<<=` and `>>=` included, whose left operand is of such a type; as its right operand, that type is E4015. A mask is no condition (E4003, 7.5).

Accepted, prints `5`, `-1.5` and `inf`:

```text
fn main() {
    let a: f32x4 = filled(2.0)
    var b: f32x4 = filled(1.5)
    print((a * b + a)[0])
    b *= filled(-1.0)
    print(b[3])
    b = a / zeroed()
    print(b[1])
}
```

Rejected, with `v, w: f32x8`, `u: f32x4`, `x: f32` and `m: boolx8`: `v * 2.0` and `2.0 * v` (E4001 at `2.0`), `v * x` (E4001 at `x`),
`x * v` (E4001 at `v`), `v + u` (E4001 at `u`), `v < filled(1.0)` (E4009 at `filled`), `v += 1.0` (E4001 at `1.0`),
`v % w`, `v << 1`, `v & w`, `m == m`, `m + m` and `m ^ m` (E4002 at the operator), `m and m` (E4002), `if v < w {` (E4003).

**28.3** One lane. `v[k]` with `v` of a lanes or mask type is the value of the lane `k`, an `f32` or a `bool`. What 6.12 and 6.2 say of an
array with as many elements as `v` has lanes holds for it: any integer type may be the index, `i64` is the default, another type is
E4006 at the `[`, and an index out of bounds stops with **R0201** at the `[`. 30.2 holds for it too.

A lane is a value and not a place, also when `v` is a place:

- An assignment target or a `mut` argument whose chain contains the index of a lane is error **E5008**, at its first token.
  It is found and treated like one that contains a swizzle (22.6).
- As an argument for a `ref` parameter it is a value that is kept until the call returns (6.20).
- The place that it uses (8.7) is `v`, as for a swizzle, and `v` must be initialized (8.1).
- In a constant expression it is E7002 at the `[`, like any index (6.9).

Accepted, prints `10`: the loop adds the lanes in the order that it shows, and its index needs no check.

```text
fn main() {
    let xs: [4]f32 = [1.0, 2.0, 3.0, 4.0]
    let v = load4(xs, 0)
    var sum: f32 = 0.0
    for k in 0..4 {
        sum += v[k]
    }
    print(sum)
}
```

Stops with R0201 at the `[`: `print(v[4])` in that `main`.
Rejected, with `var v: f32x4`, `s` a struct with a field `v: f32x4` and `fn raise(x: mut f32)`: `v[0] = 1.0` and `raise(mut v[0])` (E5008 at `v`),
`s.v[0] += 1.0` (E5008 at `s`), `v[1.0]` (E4001 at `1.0`), `v[true]` (E4006), `v[0].x` (E4005).

**28.4** Loads and stores. These built-ins (10.1) join those of sections 10, 22 and 25. `N` is 4 for `load4` and `store4`, and 8 for
`load8` and `store8`:

| Built-in | Signature | Meaning |
| --- | --- | --- |
| `load4(xs, i)`, `load8(xs, i)` | `xs`: `ref []f32`, `i`: any integer type → `f32x4`, `f32x8` | The lane `k` is `xs[i + k]`, for each `k` from 0 to `N - 1` |
| `store4(mut xs, i, v)`, `store8(mut xs, i, v)` | `xs`: `mut []f32`, `i`: any integer type, `v`: `f32x4`, `f32x8` | Writes the lane `k` of `v` to `xs[i + k]`, for each `k` from 0 to `N - 1` |

- The arguments are evaluated in order (6.17). Then there is **one check** for all lanes: if `i < 0` or `i + N > xs.len`, as mathematical
  numbers, so that no `i` of any type overflows, the program stops with **R0201**, reported at the name of the built-in,
  before any element is read or written. `i` need not be a multiple of `N`.
- `xs` is an argument for a slice parameter (6.20): an array, a list, the rows of a pool or map, or a column (21.10) may be
  given too, and for a load an array literal. `i` is an index as the one of `handle_at` is (6.2), with the default `i64`; one that is not of an integer
  type is E4001. `v` expects the lanes type.
- An element of a type that is not `f32` itself does not fit: `xs` of the type `[]Meters` or `[]Vec4` is E4001.
- A store has no result. It is used as `append` is: as a call statement (7.4, 7.12), and E4017 as a value. A load as a statement is
  E4017.
- `xs` of a store is passed as `mut`, so 8.7 holds: `store8(mut xs, i, load8(xs, i) + v)` is E5009. The program binds the new value with
  `let` first.
- The check is a `bounds check` in the list of 12.10, at the name. The compiler never leaves it out.

Accepted, prints `2`, `6` and `0.5`:

```text
fn main() {
    var xs: [6]f32 = [1.0, 2.0, 3.0, 4.0, 5.0, 6.0]
    let v = load4(xs, 1)
    print(v[0])
    let twice = v + v
    store4(mut xs, 2, twice)
    print(xs[3])
    store4(mut xs, 0, filled(0.5))
    print(xs[3])
}
```

Stops with R0201 at the name, in that `main`: `let w = load4(xs, 3)`, the same with `load8(xs, 0)` and `load4(xs, -1)`, and `store4(mut xs, 9223372036854775807, v)`,
which writes nothing.
Rejected, in that `main`, the loads after `let w =`: `load4(xs)` (E4007), `load4(xs, 0.5)` (E4001 at `0.5`), `load4(xs, true)` (E4001 at `true`), `load4(1.0, 0)` (E4001 at `1.0`),
`store8(mut xs, 0, v)` (E4001 at `v`), `store4(xs, 0, v)` (E4021), `let s = store4(mut xs, 0, v)` and `load4(xs, 0)` alone as a statement (E4017).

**28.5** Functions of lanes and masks.

| Built-in | Signature | Meaning |
| --- | --- | --- |
| `sqrt(v)` | `v`: a lanes type; the result has the type of `v` | The square root of each lane, as 22.5 says for one `f32` |
| `any_of(m)`, `all_of(m)` | `m`: a mask type → `bool` | Whether at least one lane is `true`; whether every lane is `true` |
| `count_of(m)` | `m`: a mask type → `i64` | How many lanes are `true` |
| `select(m, a, b)` | `m`: a mask type; `a`, `b`: the same type, a lanes or mask type with as many lanes as `m`; the result has that type | Evaluates `m`, `a`, `b` in order. Each lane is the one of `a` where the lane of `m` is `true`, otherwise the one of `b` |

- The argument of `any_of`, `all_of` and `count_of` has no expected type; one that is not a mask is E4001 at it.
- The argument of `sqrt` is typed as in 22.5; only a type that is neither `f32`, `f64` nor a lanes type is E4001.
- **The first argument chooses the form of `select`.** It expects `bool`, as 6.2 says, and where 6.2 checks that an operand has this
  expected type, an operand whose own type is a mask type passes too. So `select(m & n, a, b)` and `select(~m, a, b)` are accepted, and
  `select(zeroed(), 1, 2)` still has a `bool`. If the first argument is then a `bool`, the call is that of 10.1, which takes lanes and masks as
  any other value type. If it is a mask, the call is that of the table.
- `a` and `b` are a pair with the expected type of the whole (6.2), and 10.2 holds for them, in both forms and also if the first argument has an error or an unknown type. The type of the call is that of the pair, also if that of the first argument is unknown; only an error in an argument makes it unknown, as 13.3 says. With a mask, if they are a pair without an error and
  their type is no lanes or mask type with as many lanes as `m`, that is E4001 at the operand typed first.
- Both `a` and `b` are always evaluated (10.3), so a `select` does not guard a load that is out of bounds.
- As for the other built-ins, a wrong number of arguments is E4007, an unused result E4017 (7.4), and a call in a constant expression
  E7002 (6.9).

`select(a < b, a, b)` gives the smaller number of each lane, and the one of `b` where the two are equal or one of them is NaN.

Accepted, prints `true`, `false`, `2`, `3` and `-4`:

```text
fn main() {
    let xs: [4]f32 = [1.0, -2.0, 3.0, -4.0]
    let v = load4(xs, 0)
    let zero: f32x4 = zeroed()
    let below = v < zero
    print(any_of(below))
    print(all_of(below))
    print(count_of(below))
    print(select(below, -v, v)[2])
    print(select(true, v, -v)[3])
}
```

Rejected, with `v: f32x8`, `u: f32x4`, `m: boolx8` and `n: boolx4`: `select(m, v, u)` (E4001 at `u`), `select(n, v, v)` (E4001 at the first `v`),
`select(m, 1.0, 2.0)` (E4001 at `1.0`), `select(v, v, v)` (E4001 at the first `v`), `select(m & n, v, v)` (E4001 at `n`), `select(m, v, filled(0.0))` without an
expected type (E4009 at `filled`), `any_of(v)` and `any_of(true)` (E4001 at the argument), `assert(m)` (E4001 at `m`), `count_of(m)` as a statement (E4017).

**28.6** Translation to C. This continues 14.

| Chidoli | C |
| --- | --- |
| `f32x4`, `f32x8` | `typedef struct { float e[4]; } chd_f32x4;` and the same with `e[8]` as `chd_f32x8` |
| `boolx4`, `boolx8` | `typedef struct { int32_t e[4]; } chd_boolx4;` and the same with `e[8]` as `chd_boolx8`. A lane is 0 for `false` and -1 for `true`, and never another number |

- The C asserts the sizes and the alignments of 28.1, as 14.3 says, for each of these types that it uses. Each is stored in this form everywhere: in variables, elements, fields, parameters and results. A parameter without a mode is read through the pointer at each use, as a struct is (14.7).
- An operator, `sqrt`, `select` and `filled` evaluate their operands into temporaries (14.6) and then compute every lane into a temporary that holds the
  result. For `op=` the result is stored after all its lanes are computed. The C may compute four lanes at once, in a local type
  `float` or `int32_t` with `__attribute__((vector_size(16)))`, which Clang and GCC define on every platform of 1.3 and whose operators work lane by
  lane. A type with 8 lanes is then two of these, and the values go between this form and the stored one through `memcpy`. No address of a value of such a type is
  made from another address. So only the local variables of such a type have a larger alignment than 4, which the C compiler gives them; what is stored, loaded or written needs 4. No other form of vectors, no option for a certain processor and
  no function of a processor's own header is used.
- `select` with a mask is not `c ? a : b` (14.5): each lane of the result is `m.e[k] != 0 ? a.e[k] : b.e[k]`, computed from the temporaries, or the same through `&`, `|` and `~` on the bits.
- `sqrt` is `sqrtf` of each lane. A comparison of two `float` or a `bool` gives 0 or 1 in C, so a lane that is made from one, `c`, is `-(int32_t)c`, also for `filled`; a comparison of
  the local vectors gives 0 or -1 itself. On such lanes, `~` and `&` and `|` are the operators of C on `int32_t`.
- `v[k]` is checked as 14.5 says for an array with as many elements, then `e[k]`, for a mask compared with 0.
- A load or a store evaluates its arguments into temporaries. Then it stops with R0201 if `i` is negative, `len < N`, or `i > len - N`, compared as
  unsigned 64-bit numbers after the sign check, as 14.5 does; so nothing overflows, and the address is made only after the check. Then it copies `4 * N` bytes with one or two calls of
  `memcpy` between the elements from `i` on and the lanes.
- `any_of`, `all_of` and `count_of` read every lane. `zeroed()` sets all bytes to zero.
- Helpers of the C for this section are functions of the runtime (11.8), marked `static inline __attribute__((always_inline))`.

With the flags of 14.9, C does what 22.1 asks for these types too. The accepted and stopping examples of 28.1 to 28.5 apply to this translation.

**28.7** Help texts, beside 13.5. A row of this table goes before those of 13.5.

| Trigger | Code | Help |
| --- | --- | --- |
| `+`, `-`, `*`, `/`, their `op=` or a comparison has `f32x4` or `f32x8` on one side and an `f32` or a number literal on the other (`v * 2.0`, `x < v`, `v += 2.0`) | E4001 | Spread the number first: `let all: f32x8 = filled(x)`, with the type of the other operand (`f32x4` or `f32x8`). An integer literal needs a fraction there: `2.0` for `2`. |
| `f32x8(...)` or `f32x4(...)` | E3005 | Write `let v: f32x8 = filled(x)`, or load the lanes with `load8(xs, i)`. |
| `boolx8(...)` or `boolx4(...)` | E3005 | Write `let m: boolx8 = filled(x)`, or compare lanes. |
| `filled` or `zeroed` beside lanes in a comparison | E4009 | A comparison does not give its operands a type. Bind the value first: `let limit: f32x8 = filled(x)`. |
| A mask as a condition or as the argument of `assert`, or as an operand of `and`, `or` or `not` | E4003, E4001, E4002 | A mask has a `bool` for each lane. Ask `any_of(m)` or `all_of(m)`; join masks with `&`, `\|` and `~`. |
| A target or `mut` argument whose chain contains the index of a lane (28.3) | E5008 | A lane is a value. Write the numbers into an array and load it, or choose lanes with `select`. |
