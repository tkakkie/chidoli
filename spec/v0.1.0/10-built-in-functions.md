# 10. Built-in and external functions

**10.1** The built-ins are those in the table below, plus `dot`, `cross` and `sqrt` (22.5), those for maps (25.3) and those for lanes and masks (28.4, 28.5). `get`, `remove` and `clear` have a form for maps too; the type of the first argument chooses the form, as it does for `select` (28.5):

| Built-in | Signature | Meaning |
| --- | --- | --- |
| `print(x)` | `x`: any primitive type, or `ref str` (so a string is borrowed, 6.20) | Writes `x` and a newline to standard output (12.4) |
| `assert(c)` | `c: bool` | Stops with **R0301** if `c` is `false` |
| `select(c, a, b)` | `c: bool`; `a`, `b`: same value type `T` (5.9) | Evaluates `c`, `a`, `b` in order, then returns `a` if `c` is `true`, else `b` |
| `copy(x)` | see 9.4 | A copy of `x` |
| `zeroed()` | expected type `T`, a value type (5.9) | A value of `T` with every integer `0`, every float `+0.0`, every `bool` `false`, and the first case of every union, `Option` and `Result` (5.16) |
| `Some(x)`, `None`, `Ok(x)`, `Err(x)`, `ok_or(o, e)` | see 5.14 | The values of `Option` and `Result` |
| `filled(v)` | expected type `[N]E` or `soa [N]E` (21.5), `v: E`; lanes and masks: 28.1 | Evaluates `v` once, also when `N` is 0, then returns an array whose every element, or lanes of which each, is `v` |
| `alloc_zeroed(mut a, n)` | expected type `[]E` or `soa []E` (21.6); `a: mut Arena`, `n: i64` | A slice of `n` new elements, each the `zeroed()` of `E` (10.5) |
| `alloc_filled(mut a, n, v)` | expected type `[]E` or `soa []E` (21.6); `a: mut Arena`, `n: i64`, `v: E` | Evaluates `v` once, also when `n` is 0, then gives a slice of `n` new elements that are all `v` (10.5) |
| `alloc_list(mut a, n)` | expected type `List[E]`; `a: mut Arena`, `n: i64` | An empty list with the capacity `n` (10.5) |
| `append(mut l, v)` | `l: mut List[E]`, `v: E` | Adds `v` after the last element of `l`; stops with **R0504** if the length of `l` is its capacity (10.6) |
| `clear(mut l)` | `l: mut List[E]` | Sets the length of `l` to 0 (10.6) |
| `alloc_pool(mut a, n)` | expected type `Pool[E]`; `a: mut Arena`, `n: i64` | An empty pool with the capacity `n` (10.10) |
| `insert(mut p, v)` | `p: mut Pool[E]`, `v: E` → `Handle[E]` | Adds `v` as the last row of `p` and gives its handle; stops with **R0506** if no slot is free (10.10) |
| `get(p, h)` | `p: ref Pool[E]`, `h: Handle[E]` → `Option[E]` | A copy of the element `h` finds, or `None` if `h` is stale (10.10) |
| `set(mut p, h, v)` | `p: mut Pool[E]`, `h: Handle[E]`, `v: E` → `Option[E]` | Puts `v` in place of the element `h` finds and gives that element, or gives `None` and changes nothing if `h` is stale (10.10) |
| `remove(mut p, h)` | `p: mut Pool[E]`, `h: Handle[E]` → `Option[E]` | Removes the element `h` finds and gives it, or gives `None` and changes nothing if `h` is stale (10.10) |
| `handle_at(p, i)` | `p: ref Pool[E]`, `i`: any integer type → `Handle[E]` | The handle of the element at row `i`; stops with **R0201** if `i < 0` or `i >= p.rows.len` (10.10) |
| `copy_string(mut a, b)` | `a: mut Arena`, `b: ref []u8` → `str` | A string with the bytes of `b` (10.7) |
| `is_utf8(b)` | `b: ref []u8` → `bool` | Whether the bytes of `b` are valid UTF-8 (5.12) |
| `clock_ns()` | → `i64` | Nanoseconds from a monotonic clock (10.4) |
| `wrapping_add(a, b)`, `wrapping_sub(a, b)`, `wrapping_mul(a, b)` | `a`, `b`: same integer type `T` → `T` | The mathematical result modulo 2^bits, as a `T`; never stops |
| `checked_add(a, b)`, `checked_sub(a, b)`, `checked_mul(a, b)`, `checked_div(a, b)`, `checked_rem(a, b)` | `a`, `b`: same integer type `T` → `Option[T]` | `Some` of the result, or `None` if there is none (10.8) |
| `saturating_add(a, b)`, `saturating_sub(a, b)`, `saturating_mul(a, b)` | `a`, `b`: same integer type `T` → `T` | The result, or the limit of `T` nearest to it (10.8) |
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
error **E4001** (of a conversion of 6.14, E4014; `Meters(x)` follows 5.15), except that a shift amount of `wrapping_shl` that is not an
unsigned integer is error **E4015**, as for `<<`. `zeroed()`, `filled(...)`, `alloc_zeroed(...)`, `alloc_filled(...)`, `alloc_list(...)`, `alloc_pool(...)` or `alloc_map(...)`
with no expected type is error **E4009**. `filled` with an expected type that is neither an array, a column array (21.5) nor a lanes or mask type (28.1) is error
**E4001**, as is `select` with one that is not a value type, and one of the `alloc_`
functions whose expected type is not the kind of view, pool or map it gives. These are wrong
shapes (13.3), anchored at the name of the built-in. With no expected type, a
place of a view type, of type `Arena` or of a managed type among the operands of `select` is E6003 where its type fits
(9.6), also when the other operand has an error: `select(true, nope, s)` with `s: ref []i64` has E3001 at `nope` and E6003 at `s`, of which one is reported (13.3). An operand that is no place has no error for its view type: `let x = select(true, now, now)` is E6003 at either `now`, and `let x = select(true, "a", s)` with `s: str` at `s` only. If neither is a place and both have the same view type, that is E4001 at the operand typed first (6.2):
`let x = select(true, "a", "b")`.

Accepted: `wrapping_add(a, 1)` with `a: u8`, `let z: [4]i32 = filled(0)`.
Rejected: `print(1, 2)` (E4007), `wrapping_add(a, b)` with `a: u8` and
`b: i32` (E4001), `wrapping_shl(a, n)` with `n: i32` (E4015),
`let z = zeroed()` (E4009), `let z: i32 = filled(0)` (E4001),
`let z = alloc_list(mut a, 4)` (E4009),
`let z: List[i32] = alloc_zeroed(mut a, 4)` (E4001).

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
(modulo 2^64, as an `i64`; it never stops), so a program that calls no external function (10.9) is fully deterministic. The compiler and the interpreter
implement the virtual clock identically. With `--replay` it returns the recorded values (section 18).

**10.5** Allocation. An arena has a capacity (7.9) and a number `used`, 0 when it
opens. `alloc_zeroed`, `alloc_filled` and `alloc_list` evaluate all their
arguments and then, in this order:

1. stop with **R0501** if `n` is negative;
2. compute the start, `used` rounded up to a multiple of the alignment of
   `E`, and the end, start + `n` × the size of `E` (5.5; for `soa []E` see 21.6);
3. stop with **R0503** if the end is greater than the capacity;
4. set `used` to the end and write the elements.

The numbers of step 2 are exact, as if integers had no limit, so a request too large for an
`i64` is one that does not fit. A request for no elements follows the same steps. Elements never
move, nothing is freed before the arena closes, and no request takes
space from an earlier one. The unused capacity of a list cannot be read.

Accepted, uses bytes 0 to 2 for `a` and 8 to 15 for `b`:

```text
fn main() {
    arena frame(16) {
        let a: []u8 = alloc_zeroed(mut frame, 3)
        let b: []i64 = alloc_filled(mut frame, 1, 7)
        print(a.len + b[0])
    }
}
```

Stops with R0503 at `alloc_filled`: the same program with `arena frame(15) {`.
Stops with R0501 at `alloc_zeroed`: `alloc_zeroed(mut frame, n)` with
`let n: i64 = -1`. Stops with R0503: the same with
`let n: i64 = 9223372036854775807`, whatever the type of the elements.

**10.6** `append(mut l, v)` evaluates the place `l`, then `v`, and checks the
length last; a stop with R0504 leaves the list as it was. `clear` keeps the capacity.

Accepted, prints `1` and `5`, then stops with R0504 at the last `append`:

```text
fn main() {
    arena frame(64) {
        var hits: List[i32] = alloc_list(mut frame, 1)
        append(mut hits, 4)
        clear(mut hits)
        append(mut hits, 5)
        print(hits.len)
        print(hits[0])
        append(mut hits, 6)
    }
}
```

Rejected: `append(hits, 4)` (E4021), `append(mut hits, 1.5)` (E4001),
`append(mut hits, 4)` after `let hits: List[i32] = alloc_list(mut frame, 1)`
(E5003).

**10.7** `copy_string(mut a, b)` evaluates its arguments, then stops with
**R0505** if the bytes of `b` are not valid UTF-8 (5.12). Otherwise it allocates as
10.5 says, with one element of size and alignment 1 for each byte, and
copies the bytes. So later changes to what `b` borrows do not change the string.

Accepted, prints `Hi`, `2` and `false`:

```text
fn main() {
    arena frame(64) {
        var text: List[u8] = alloc_list(mut frame, 8)
        append(mut text, 72)
        append(mut text, 105)
        let word = copy_string(mut frame, text)
        text[0] = 255
        print(word)
        print(word.len)
        print(is_utf8(text))
    }
}
```

Stops with R0505 at `copy_string`: `let bad = copy_string(mut frame, text)` after
`text[0] = 255`. Stops with R0503 at the `copy_string` of
`word`: the program above with `arena frame(9) {`. Rejected: `is_utf8("Hi")` (E4001, a string is not a slice).

**10.8** Checked and saturating arithmetic. These functions evaluate `a`, then `b`, and never stop.

- `checked_add`, `checked_sub`, `checked_mul`, `checked_div` and `checked_rem` give `Some(r)`, where `r` is
  the value of `a + b`, `a - b`, `a * b`, `a / b` or `a % b`, and `None` where that operator
  would stop (6.5).
- `saturating_add`, `saturating_sub` and `saturating_mul` give the mathematical result if `T` can
  represent it, otherwise the largest value of `T` if the result is larger than that, and the smallest one
  if it is smaller.

A `checked_` function whose expected type is not an `Option` is error **E4001** at its name, a wrong
shape (13.3), as for `Some` (5.14).

Accepted, prints `255`, `-128`, `127`, `7` and `no result`:

```text
fn show(result: Option[i8]) {
    match result {
        Some(value) {
            print(value)
        }
        None {
            print("no result")
        }
    }
}

fn main() {
    let high: u8 = 250
    let low: i8 = -128
    print(saturating_add(high, 10))
    print(saturating_sub(low, 1))
    print(saturating_mul(low, -1))
    show(checked_sub(10, 3))
    show(checked_div(low, -1))
}
```

Accepted: `return Some(checked_add(a, b)? / 2)` in a function with the result `Option[i64]` and `a, b: i64`.
Rejected, with `a: i64`: `let n: i64 = checked_add(a, 1)` (E4001 at `checked_add`),
`let n = saturating_add(a, 1.0)` (E4001 at `1.0`),
`let n = checked_div(1.0, 2.0)` (E4001 at `1.0`), `let n = checked_add(a)` (E4007),
and `let top = saturating_add(1, 2)` at top level (E7002).

**10.9** External functions. A call of an external function (3.21) is checked like a call of a user
function (6.19, 7.4). At run time its arguments are evaluated from left to right, then the C function
is called with them. There is no stack check (11.3).
All calls come from one thread, on macOS the main thread of the process (14.7; not in the AddressSanitizer build of the development CI, which is no option of the compiler).

The declaration stands for a C function with these types, in the order of the parameters:

| Chidoli | C |
| --- | --- |
| `i8` … `i64`, `u8` … `u64` | `int8_t` … `int64_t`, `uint8_t` … `uint64_t` |
| `f32`, `f64` | `float`, `double` |
| `bool` | `bool` (`_Bool`) |
| No result type | `void` |
| Parameters with a mode, resources | See 27.2 |

Every external function that the program declares, called or not, must be found by the linker, in a file of `--link` (12.8) or in what it links into every program, the
C library and its mathematical functions included; otherwise the build fails with exit code 2 (12.3).
The linker looks only for the name.
With `--replay` none is called or looked for: a call gives what was recorded (section 18).

**The guarantees of this specification end at an external function.** The compiler cannot check C
code, so for a run without `--replay` they hold only as long as:

- every external function that it declares, called or not, is a function defined in C, in a file of `--link` or in the C library, with types that C11 (6.2.7) calls compatible with those above and of 27.2, as those of the header (27.6) are, and not with a variable
  number of arguments;
- the C code has no undefined behavior, and needs at most 7 MiB of the stack during a call, of the 8 MiB that 14.7 leaves;
- a call either returns to its caller or ends the process; the exit code is then the one that the C code chose;
- the C code changes what the program does in no other way than by the results of these calls, by what 27.3 allows and by ending the process during one. It leaves
  alone all else that the program depends on: its memory, the floating-point environment
  (rounding, subnormal values) and the locale of its thread, the handling of the signals it uses (12.4, 14.7), what the file
  descriptors 1 and 2 refer to, its exit code when no call ends the process, and the functions of the C library, which it does not replace.

This is about all C code that linking adds, also what runs before `main`, on other threads or when the process ends.

What it writes to standard output or standard error itself is not output of the program in the sense of 11.1, 12.4 and
12.5. If it holds such output back, as C `printf` may, a stop can lose it.

Accepted, prints `3` and `1.5`, without `--link`:

```text
extern "abs" fn absolute(x: i32) -> i32

extern "sqrt" fn root(x: f64) -> f64

fn main() {
    print(absolute(-3))
    print(root(2.25))
}
```

Rejected, in that `main`: `absolute(-3)` as a statement (E4017), `print(absolute(1.0))` (E4001),
`print(absolute())` (E4007), `print(absolute(mut x))` with `var x: i32 = 1` (E4021). Rejected:
`let size = absolute(-3)` at top level (E7002), and
`extern "show" fn show(text: str)` (E4020).

**10.10** Pools. `alloc_pool(mut a, n)` evaluates its arguments and then, in
this order:

1. stops with **R0501** if `n` is negative;
2. computes the start of the slot table, `used` rounded up to a multiple of 8,
   and its end, that start + `n` × 12; then the start of the rows, the end of
   the slot table rounded up to a multiple of 8, and the end, that start + `n`
   × the size of `E` (5.5);
3. stops with **R0503** if the end is greater than the capacity;
4. stops with **R0507** if 4,294,967,295 pools have been made in this run;
5. sets `used` to the end and makes the pool: its pool id is one more than
   that of the pool made before it in this run, or 1 for the first one; its
   capacity is `n`; it has no rows; and each of its `n` slots, numbered from
   0, is free and was never used, with the generation 1.

The numbers of step 2 are exact, as in 10.5. Pool ids are never used again,
also after the arena closes. A pool lives as long as the arena it was taken
from, and nothing else takes space from it.

`insert(mut p, v)` evaluates the place `p`, then `v`, and then takes a slot:
the free slot freed most recently, if there is one, otherwise the free slot
with the lowest number that was never used. If no slot is free, it stops with
**R0506** and changes nothing. Otherwise the slot holds `v` as the new last
row, at the row `p.rows.len` before the call, and the result is the handle
with the pool id of `p`, the number of the slot and its generation.

`get(p, h)`, `set(mut p, h, v)` and `remove(mut p, h)` evaluate their
arguments in order. Each first compares the pool id of `h` with that of `p`,
and reads the slot of `h` only if they are equal. If `h` is stale for `p`
(5.17), each gives `None` and changes nothing. Otherwise:

- `get` gives `Some` of a copy of the element;
- `set` gives `Some` of the element and puts `v` in its place, in the same
  row and slot;
- `remove` gives `Some` of the element and removes it. If its row `r` was not
  the last one, the element of the last row moves to row `r` and keeps its
  slot. The generation of the removed element's slot goes up by 1. If it is now 4,294,967,295,
  the slot is **retired**: it is never free again, and no handle finds
  anything in it. Otherwise the slot is freed.

`handle_at(p, i)` evaluates `p`, then `i`, stops with **R0201** if `i < 0`
or `i >= p.rows.len`, and otherwise gives the handle of the element at row
`i`, as `insert` gave it.

Accepted, prints `2`, `7`, `1` and `9`:

```text
struct Body {
    life: i64
}

fn main() {
    arena world(256) {
        var bodies: Pool[Body] = alloc_pool(mut world, 4)
        let a = insert(mut bodies, Body{life: 7})
        let b = insert(mut bodies, Body{life: 9})
        print(bodies.rows.len)
        match remove(mut bodies, a) {
            Some(body) {
                print(body.life)
            }
            None {}
        }
        print(bodies.rows.len)
        print(bodies.rows[0].life)
        assert(handle_at(bodies, 0) == b)
        match get(bodies, a) {
            Some(body) {
                print(0)
            }
            None {}
        }
    }
}
```

Stops with R0506 at the second `insert`: the same with
`alloc_pool(mut world, 1)`. Stops with R0503 at `alloc_pool`: the same with
`arena world(79) {` (the slot table takes bytes 0 to 47, the rows 48 to 79).
Stops with R0201 at `handle_at`: `handle_at(bodies, 2)` when it has two rows.
Stops with R0507 at `alloc_pool`: `let p: Pool[Body] = alloc_pool(mut world, 0)` run
4,294,967,296 times in one run, as the body of a loop; run one time fewer, it
makes pools with the ids 1 to 4,294,967,295 and does not stop (a pool of
capacity 0 takes no space once `used` is a multiple of 8).
Rejected: `insert(bodies, Body{life: 1})` (E4021), `get(mut bodies, a)`
(E4021), `get(bodies, 1)` (E4001 at `1`), `insert(mut bodies, 1)` (E4001 at
`1`), and `insert(mut bodies, Body{life: 1})` after
`let bodies: Pool[Body] = alloc_pool(mut world, 4)` (E5003).
