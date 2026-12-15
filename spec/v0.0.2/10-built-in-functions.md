# 10. Built-in functions

**10.1** The built-ins are:

| Built-in | Signature | Meaning |
| --- | --- | --- |
| `print(x)` | `x`: any primitive type | Writes `x` and a newline to standard output (12.4) |
| `assert(c)` | `c: bool` | Stops with **R0301** if `c` is `false` |
| `select(c, a, b)` | `c: bool`; `a`, `b`: same type `T` | Evaluates `c`, `a`, `b` in order, then returns `a` if `c` is `true`, else `b` |
| `copy(x)` | see 9.4 | A copy of `x` |
| `zeroed()` | expected type `T` | A value of `T` with every integer `0`, every float `+0.0`, every `bool` `false` |
| `filled(v)` | expected type `[N]E`, `v: E` | Evaluates `v` once, also when `N` is 0, then returns an array whose every element is `v` |
| `clock_ns()` | → `i64` | Nanoseconds from a monotonic clock (10.4) |
| `wrapping_add(a, b)`, `wrapping_sub(a, b)`, `wrapping_mul(a, b)` | `a`, `b`: same integer type `T` → `T` | The mathematical result modulo 2^bits, as a `T`; never stops |
| `wrapping_neg(a)` | integer `T` → `T` | `0 - a` modulo 2^bits; never stops |
| `wrapping_shl(a, n)` | integer `T`, unsigned `n` → `T` | `a × 2^n` modulo 2^bits; stops with **R0103** if `n` ≥ bit width |

Accepted: `assert(1 < 2)`, `print(wrapping_shl(x, 7))` with `x: u8`.
Stops (R0301): `assert(1 > 2)`. Stops (R0103): `print(wrapping_shl(x, 8))`
with `x: u8`.

**10.2** Wrong argument counts are error **E4007** on every
built-in and conversion call that is checked (a discarded one is only E4017,
7.4); the call then gives no other shape or argument-type error (its
arguments are still checked, and E4017 of 7.4 still applies, 13.3), so
`zeroed(4)` is E4007, not E4009; wrong argument types of a built-in are
error **E4001** (of a conversion, E4014, 6.14), except that a shift amount of `wrapping_shl` that is not an
unsigned integer is error **E4015**, as for `<<`. `zeroed()` or `filled(...)`
with no expected type is error **E4009**. `filled` with an expected type that is not an array is error
**E4001**.

Accepted: `wrapping_add(a, 1)` with `a: u8`, `let z: [4]i32 = filled(0)`.
Rejected: `print(1, 2)` (E4007), `wrapping_add(a, b)` with `a: u8` and
`b: i32` (E4001), `wrapping_shl(a, n)` with `n: i32` (E4015),
`let z = zeroed()` (E4009), `let z: i32 = filled(0)` (E4001).

**10.3** `select` evaluates all its arguments. Accepted, prints `1`:
`print(select(true, 1, 2))`. Accepted, and stops with R0201:

```text
fn main() {
    let a: [2]i32 = [1, 2]
    let i: i64 = 5
    print(select(i < a.len, a[i], 0))
}
```

**10.4** Clock. By default `clock_ns()` reads a monotonic clock with an
arbitrary origin; its values, and any output that depends on them, are not
reproducible. When the program is built or run with `--virtual-clock`
(12.2), the n-th call to `clock_ns()` (counting from 0) returns `n × 1000`
(modulo 2^64, as an `i64`; it never stops), so the program is fully deterministic. The compiler and the interpreter
implement the virtual clock identically.
