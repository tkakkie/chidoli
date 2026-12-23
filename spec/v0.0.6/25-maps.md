# 25. Maps

**25.1** The type. `Map[K, V]` is a view type (5.9): a map with a fixed capacity, taken from an arena, and from 0 to that many **entries**, each
a key of type `K` with a value of type `V`. No two entries have equal keys, as `==` compares them (6.4, 5.15, 5.17). The entries are
its **rows**, numbered from 0.

`K` is an integer type, `bool`, a handle type, or a distinct type whose base type is an integer type or `bool`; any other type, a type
parameter (24.2) included, is error **E4020**, at its first token. `V` is a value type (**E4020**). A map may stand
where a list may (5.10), and like a list it is never copied, assigned or returned. It is lent as `ref Map[K, V]` or `mut Map[K, V]`, never as a slice: only its rows are (25.2). It has the size 40
for 5.11.

Accepted: `var seen: Map[u8, i64] = alloc_map(mut a, 16)`, `fn count(seen: mut Map[u8, i64], b: u8)`, `Map[Handle[Enemy], [4]f32]`,
`fn first[V](m: ref Map[i64, V]) -> Option[V]`.
Rejected: `Map[f32, i64]` and `Map[str, i64]` (E4020 at the key type), `Map[u8, []i64]` (E4020 at the `[`), a struct field
`seen: Map[u8, i64]`, `fn make() -> Map[u8, i64] {`, `fn f(m: Map[u8, i64])` (E4020 at `Map`), `var m: Map[u8, i64]` (E4022),
`let other = seen` (E6003), `total(seen)` with `fn total(xs: ref []i64) -> i64` (E4001), `fn f[K](m: ref Map[K, i64])` (E4020 at the second `K`).

**25.2** Rows. A map `m` has two fields, `keys` and `values`; any other, `len` included, is E4005. `m.keys[i]` is the key of row `i`, of
type `K`, and `m.values[i]` its value, of type `V`. What this specification says of the rows `b.rows` of a pool holds for both, as for a `Pool[K]` and a `Pool[V]`, with E4029 at `keys` or
`values`: they are written with an index (6.12), with `.len`, which is the number of entries, or as the whole argument for a slice parameter (6.20). For
loops see 25.5. The keys cannot be changed. An argument with `mut` for a parameter that is not `mut`, or without `mut` for one that is, has E4021 alone (6.20). Otherwise, for a target or a `mut` argument
that begins with `m.keys` or `m.values`: with `m.keys.len` or `m.values.len` it is E5008 alone (3.7, 3.14); `m.keys` itself as a target is E4029 alone, as `m.values` is; and any other one that begins with `m.keys`
is error **E5003**, whatever `m` is.

Accepted, with `m: mut Map[u8, i64]`, `fn total(xs: ref []i64) -> i64`, `fn double(xs: mut []i64)` and `fn fill(xs: mut []u8)`: `m.values[0] += 1`,
`print(total(m.values))`, `double(mut m.values)`, `for i in 0..m.keys.len {`.
Rejected: `m.keys[0] = 1` and `fill(mut m.keys)` (E5003 at `m`), `let k = m.keys` (E4029 at `keys`), `m.len` (E4005), `m.values.len = 1`
and `m.keys.len = 1` (E5008 at `m`).

**25.3** Functions, with `a: mut Arena`, `n: i64`, `k: K`, `v: V`, and `m: ref Map[K, V]` for `get`, `m: mut Map[K, V]` for the others.

| Function | Result | Meaning |
| --- | --- | --- |
| `alloc_map(mut a, n)` | `Map[K, V]` | An empty map with the capacity `n`. The type is the expected one, as for `alloc_list` (10.2): E4009 without one, E4001 if it is not a map |
| `put(mut m, k, v)` | `Option[V]` | If `k` is a key of the map, puts `v` in the place of its value and gives `Some` of the old one. If not, adds an entry as the last row and gives `None`; if the map has as many entries as its capacity, it stops with **R0508** instead and changes nothing |
| `get(m, k)` | `Option[V]` | `Some` of a copy of the value of `k`, or `None` |
| `remove(mut m, k)` | `Option[V]` | Removes the entry of `k` and gives `Some` of its value, or `None` |
| `clear(mut m)` | None | Removes all entries. The capacity stays |

If the row `r` that `remove` empties is not the last one, the entry of the last row moves to row `r`. Nothing else changes the order of the rows, and
nothing about it depends on how a key is found. The arguments are evaluated from left to right; what `put` checks comes after that.

`k` has the expected type `K` and `v` the expected type `V`; `v` is a use as a value (E6001 of 9.3). The first argument of `get` and
`remove` is a pool or a map, that of `clear` a list or a map, that of `put` a map, all without an expected type; any other is E4001 at it, and the
other arguments then have an unknown expected type (20.3). For E4012 of an `Option[V]` see 5.6; the name is `put`, `get` or `remove`.

Accepted, prints `2`, `5`, `3`, `99` and `1`:

```text
fn main() {
    arena a(256) {
        var m: Map[u8, i64] = alloc_map(mut a, 3)
        let x = put(mut m, 97, 4)
        let y = put(mut m, 98, 1)
        let z = put(mut m, 97, 5)
        print(m.keys.len)
        print(m.values[0])
        let w = put(mut m, 99, 3)
        let gone = remove(mut m, 97)
        print(m.values[0])
        print(m.keys[0])
        match get(m, 98) {
            Some(n) {
                print(n)
            }
            None {}
        }
    }
}
```

Stops with R0508 at the third `put` of a new key: the same with `alloc_map(mut a, 2)`.
Rejected: `put(mut m, 97, 4)` as a statement (E4017); after `let old = `: `put(m, 97, 4)` (E4021), `put(mut m, 300, 4)` and `get(m, 300)` (E4004), `get(m, "a")` (E4001);
`let m = alloc_map(mut a, 3)` (E4009).

**25.4** Allocation. `alloc_map(mut a, n)` evaluates its arguments and then, in this order:

1. stops with **R0501** if `n` is negative;
2. computes, as exactly as 10.5 does: the number `b` of places of a table, 0 if `n` is 0, otherwise the smallest power of two that is at least 2 × `n`; the
   start of the table, `used` rounded up to a multiple of 4, and its end, that start + 4 × `b`; the start of the keys, that end rounded up to a
   multiple of the alignment of `K`, and their end, + `n` × the size of `K`; the start of the values, that end rounded up to a multiple of the
   alignment of `V`, and their end, + `n` × the size of `V`;
3. stops with **R0503** if that end is greater than the capacity of the arena;
4. sets `used` to it.

Accepted: the program of 25.3 with `arena a(64) {` (the table takes bytes 0 to 31, the keys 32 to 34, the values 40 to 63). Stops with R0503 at
`alloc_map`: the same with `arena a(63) {`.
A capacity of 0 takes no bytes for entries, but all the rounding is done: `alloc_map(mut a, 0)` with a `used` of 1 and the type `Map[u8, i64]` sets it to 8, and stops
with R0503 in an arena of 7 bytes. Stops with R0501: the program of 25.3 with `alloc_map(mut a, -1)`.

**25.5** Borrows. In 8.7, `keys` and `values` are field steps, in `m.keys.len` the place is `m.keys`, and in `m.values.len` it is `m.values`, as 8.7 has it for the rows of a pool. So `mix(mut m.values, m.keys)` with `fn mix(to: mut []i64, from: ref []u8)` is accepted, and
`let old = put(mut m, m.keys[0], 1)` is E5009.

A range `for` whose end reads `m.keys.len` or `m.values.len` for a place `m` of a map type **holds the rows** of `m` in its whole body, as in
8.8. There, these are error **E5011**, at the `mut`: `put`, `remove` or `clear` whose map has the path of `m`, and a `mut` argument with that path in a
call of a function declared in the program. `mut m.values` and `mut m.values[i]` are allowed.

Accepted, in the program of 25.3: `for i in 0..m.keys.len {` with `m.values[i] += 1` in its body.
Rejected (E5011), in that body after `let k = m.keys[i]`: `let old = put(mut m, k, 1)`, `let was = remove(mut m, k)`, `clear(mut m)` and
`count(mut m, k)` with `fn count(m: mut Map[u8, i64], k: u8)`.

**25.6** Translation to C. `Map[K, V]` is
`typedef struct { uint32_t *table; K *keys; V *values; int64_t len; int64_t cap; } chd_map_<k>;`, one typedef for each pair of types, with the
`_Static_assert` of 14.3 for the size 40 and the alignment 8. `alloc_map` computes 25.4 in `int64_t` and divides before it multiplies, as 20.4 does, so that nothing overflows:
after the check for a negative `n` it stops with R0503 if `n > a->cap / 8`, and only then computes `b`. A map has no slots and no number as a pool has. The table, if it has a place, is set to 0 and finds the row of a key: how is left to the compiler, but it depends on nothing but the keys and
the calls, so two runs do the same, and it takes no other memory. Half of its places or more are always free. After `clear` no key is found, and after `remove` the
entry that moved is found in its new row.

`m.keys[i]` and `m.values[i]` are checked and read as `a[i]` on a list (14.5), with `m.len` as the length; both `.len` are `m.len`, and as a slice argument they are `{m.keys, m.len}` and
`{m.values, m.len}`. What 14.5 says of `get`, `remove` and `clear` is for pools and lists alone.

`get`, `put`, `remove` and `clear` evaluate their arguments into temporaries in order, the map to a pointer. The key `k` is compared with the stored keys, as `==` compares them in C; a handle by
its three members (14.5). A map with a mode is a parameter as a list is (14.14).

The examples of 25.3 to 25.5 apply to this translation.

**25.7** Help texts, beside 13.5:

| Trigger | Code | Help |
| --- | --- | --- |
| `Map` without `[` in a type | E2001 | Write the types in square brackets: `Map[K, V]`. |
| A key type that cannot be one | E4020 | A key is an integer, a `bool`, a handle, or a distinct type of an integer or a `bool`. |
| A map copied | E6003 | Pass it with `ref` or `mut`. |
| A map without an initializer | E4022 | Write `var m: Map[K, V] = alloc_map(mut a, n)`. |
| `.len` on a map | E4005 | The number of entries is `m.keys.len`. |
| The map of a loop changed in its body | E5011 | Collect the keys in a list first, or end the loop with a number read before it. |
