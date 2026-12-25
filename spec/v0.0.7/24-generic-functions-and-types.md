# 24. Generic functions and types

**24.1** Declarations. A function, a struct and a union can have **type parameters**, in brackets after its name; it is
then **generic**. In its declaration, also in the body of a function, a type parameter is a name of a type. It is written as a
type name (4.1, **E3004**), in an expression it is in the wrong role (E3005) as the name of a struct is, and it is no predeclared name (2.6; then E3002 alone, as in 4.1), no top-level declaration of the file (4.2) and no other type parameter of
the declaration (**E3002**, at the type parameter). There are at most 64 of them; the 65th is error **E9001** in phase 3 (13.3), as for the parsing limits of 12.6.

Every type parameter of a function stands in the type of one of its parameters, in brackets too; otherwise error **E4031**, at the
type parameter. One with E3002 binds no name (4.4) and has no E4031. `main` has no type parameters: with them it is E3006 (4.7), and they have no E4031.

Accepted:

```text
struct Pair[A, B] {
    first: A
    second: B
}

union Tree[T] {
    Leaf
    Node(T)
}

fn swap[A, B](p: ref Pair[A, B]) -> Pair[B, A] {
    return Pair{first: copy(p.second), second: copy(p.first)}
}

fn main() {
    let p = swap(Pair{first: 1, second: true})
    assert(p.first)
    print(p.second)
}
```

Rejected: `fn make[T]() -> Option[T] {` (E4031 at `T`), `struct Box[t] {` (E3004), `struct Box[T, T] {`, `struct Box[i32] {` and `fn f[T, T](x: T) {` (E3002),
`struct Box[] {` (E2001 at `]`), `type Id[T] = distinct i64` and `extern "f" fn f[T](x: i64)` (E2001 at the `[`).

**24.2** Types. The name of a generic struct or union in a type has as many **type arguments** in brackets as it has type parameters;
the name of a type that is not generic has none; for `List`, `Option` and the like see 3.15. Otherwise error **E4032**, at the name. A type argument is a value type
(**E4020**). Two such types are the same if they have the same declaration and the same type arguments. What another section says of a struct
or a union, its size (5.5) and whether it is an explicit-copy type (5.7) for example, holds for the declaration with the type arguments
in the place of the type parameters.

A type parameter is a value type and an explicit-copy type; it is not known to be a struct, so `soa []T` is E4020 (21.1). Of what kind a type with a type parameter
in it is, follows from 5.9 and 21.1 as for any other. Whether it is an explicit-copy type follows from 5.7: `Option[T]` and `Pair[i32, T]` are, `Handle[T]` is not.

A type **contains** a type parameter if it is one, or if one of the types in it that 5.4 counts does; for 5.4, a
type argument is in a type if the declaration contains its type parameter.

Accepted: `let p: Pair[i32, f32] = Pair{first: 1, second: 2.0}`, `var bodies: Pool[Pair[u8, u8]] = alloc_pool(mut a, 4)`,
`let o: Option[Tree[i64]] = None`.
Rejected: `let p: Pair = q`, `let p: Pair[i32] = q` and, with a struct `Point`, `let p: Point[i32] = q` (E4032 at the name),
`fn f(p: ref Pair[str, i32]) {` (E4020 at `str`).

**24.3** The body. A generic declaration is checked once, where it stands, for all types alike. A type parameter is a type different
from every other, of which nothing is known. So a value of it can be stored, passed, returned, put into a list, a pool or, as a value, a map and copied with
`copy`, and that is all: every other use is the error that a value of a wrong type has there, such as E4002 for an operator, `==` too,
E4001 for `print`, E4005 for a field, E4014 for a conversion.

`zeroed()` whose expected type is a value type that contains a type parameter, and `alloc_zeroed` whose element type does, are error **E4020**, at their name.

Accepted, prints `3` and `9`:

```text
fn value_or[T](o: Option[T], other: T) -> T {
    match copy(o) {
        Some(v) {
            return copy(v)
        }
        None {
            return copy(other)
        }
    }
}

fn main() {
    let none: Option[u8] = None
    print(value_or(none, 3))
    print(value_or(Some(9), 1))
}
```

Rejected in a function with the type parameter `T`, `a, b: T` and `o: Option[T]`: `let c = a` and `match o {` (E6001), `a == b` (E4002), `print(a)` (E4001), `a.x`
(E4005), `var t: [4]T = zeroed()` (E4020).

**24.4** Type arguments of a call, a literal and a case are never written; they follow from the values. In a call of a
generic function:

1. An argument is **open** if it is a literal expression (6.1), `true`, `false`, a string literal, `None`, `Some(x)` with an open `x`, or an array literal with only open
   elements, `[]` too, possibly in parentheses.
2. The arguments are typed in this order: those that are not open; those that are open and contain neither `None` nor `[]`; the others.
   Each time, from left to right.
3. An argument whose parameter type has only settled type parameters, or none, is checked against that type, with the settled types in it,
   as in 6.2, 6.19, 6.20 and 21.5.
4. Any other argument is typed without an expected type. The parameter type is laid over the type of the argument: where
   a type parameter of the called function stands that is not settled, what is found there **settles** it; where a settled one stands, its type must be found, in which nothing is settled any more, also if the function calls itself and the names are the same; everything else must be the same, and what is found in several places for one of them too. If not, that is
   **E4001** at the argument. For a slice parameter, exactly the arguments that 6.20 and 21.5 allow
   for it are taken as a slice or a column slice of their elements first. All else that these rules, 6.21, 8.3 and 21.4 say of an argument holds for each one.
5. The result has the result type with the settled types in it.

A type that would settle a type parameter and is no value type is error **E4020** at the first token of the argument, after a `mut`; it has no E6003 then (as in 5.14). An argument with
an error, or with an unknown type (13.3), settles nothing: all type parameters in its parameter type that were not settled before it are unknown from then on. An argument whose parameter type has an unknown one
gets an unknown expected type and is not laid over; the others in its parameter type that are not settled become unknown too. These steps
settle types alone: values are evaluated from left to right (6.17), and the expected type of a call never settles anything.

Accepted, with `b: u8`, `o: Option[u8]` and `value_or` of 24.3: `value_or(o, 1)` and `value_or(Some(1), b)` (a `u8` each),
`value_or(None, 1)` (an `i64`), `value_or(None, b)`.
Rejected: `value_or(None, None)` (E4009 at the first `None`), `value_or(o, true)` (E4001 at `true`), `value_or(b, b)` (E4001 at the first
`b`), `let n: i32 = value_or(Some(1), 2)` (E4001 at `value_or`), `value_or(o, "x")` (E4001 at `"x"`), and `keep("x")` with
`fn keep[T](v: T) -> T` (E4020 at `"x"`).

**24.5** Literals and cases. A struct literal and a `case_value` are written with the name alone: `Pair{first: a, second: b}`,
`Tree.Node(1)`. With an expected type that is a type of this declaration, its type arguments are taken. With another expected type,
that is error **E4001** at the name, a wrong shape (13.3). With none, its fields or its payload settle the type parameters as the arguments of a
call for parameters without a mode do. A type parameter that neither the fields nor the payload of this case name is error **E4009**, at the name, a wrong shape too. One that is unknown
after an error in them gives no error of its own. With an unknown expected type, the whole and the expected types of its parts are unknown. A pattern has no type arguments either: `Tree.Node(v)` stands for that case of the type after `match`.

Accepted: `let a = Tree.Node(1)` (a `Tree[i64]`), `let b: Tree[u8] = Tree.Leaf`.
Rejected: `let a = Tree.Leaf` (E4009 at `Tree`), `let a: i64 = Tree.Leaf` (E4001 at `Tree`),
`let a: Pair[u8, u8] = Pair{first: 1, second: true}` (E4001 at `true`).

**24.6** Uses. A generic function or type with type arguments in which no type parameter stands anywhere, not in a `Handle` or in an argument that is not stored either, is a **use** of it.

- A place **names** a generic declaration if it is the name of that declaration in a call, a type, a struct literal or a `case_value`, there the name of the union. The type
  arguments are those that are written there or follow from 24.4 and 24.5. Nothing else names one: no pattern, and no expression or declaration whose type is not written.
- A use **leads to** the uses that are named in its declaration, head and body, when its type arguments are put in, to those that stand anywhere in its type arguments, stored or not, and to
  all that these lead to.
- A program has the uses that are named outside generic declarations, also in functions that are never called, and all that these lead to. The **origin** of a use is the first place
  outside generic declarations, in the order of the program (23.3), that names it or a use that leads to it.

So in `Pair[Box[u8], Box[i32]]` the place `Pair` leads to both uses of `Box`, and is before their own names. `Holder.Single(1)` names `Holder`, not `Single`. The body `let p = copy(saved)` with a global constant `saved: Pair[i64, i64]` names
nothing: that type is named where `saved` is declared.

Limits are checked where they are settled:

- A type is checked for 5.6 at the place that writes it or gives it, as it is there: with what follows from the values at that place (24.4, 24.5), but before types are put into the generic
  declaration around it. These places write or give one: a type that is written; a call of a generic function, which gives the types of its parameters and its result, with the settled types in them; a struct literal or `case_value` of a
  generic struct or union, with an expected type too; an array literal without an expected type (6.16) or for a slice parameter (6.20); and `Some`, `ok_or` and the calls of `get`, `set`, `remove` and `put` of 5.6. Nothing else in the body of a function is checked: a field, an element, a name
  in a pattern, `?` or `copy`, for example, only passes a type on. With a type, each type that stands in it, at any depth, is checked too, each on its
  own: every type argument, also of the built-in types of 3.15, and every element type of an array, a slice or a column type, whatever the length. The types of its fields and payloads do not stand in it; they only count for its size and depth.
- One in which no type parameter stands is checked there as always, in phase 4 or 5, inside a generic declaration too, whether that has uses or not. The error E4012 for a type that a call gives, whatever its kind, is at the
  name of the function, once for the call; for a generic struct or union, at its name in the type, the literal or the `case_value`, also when it is too large or too deep only because a field or payload already is with these type arguments.
- One in which a type parameter stands there is checked for each use of the declaration around it, in phase 7 (13.3), with the type arguments put in, and an error E4012 is reported at the origin. The types of the fields and payloads of a
  generic struct or union are checked for each use of it in the same way, and so is that struct or union itself, whatever its fields are: without uses it is not too large. The cost of the frame of a function (E4019) is, in a generic function, always checked for the uses alone, in phase 7 and at the origin too.
- The uses of a program are limited: for each use, the tokens of its declaration count, from `fn`, `struct` or `union` to its last `}`, so without a `pub`, and without `NL` as in 12.6; together they are at most 1,000,000; and a use, written as in 24.8, has at most 4,096 bytes. Otherwise error
  **E9001** in phase 7, at the first origin, in the order of the program, whose uses, together with those of all origins before it, exceed a limit. No use is looked for after that.
- A generic type in which no type parameter stands can also be written or given (as above) in a generic declaration that the program has no use of. It is no use of the program, but such types, with all that they lead to,
  have the same limits, all of them together and apart from the uses of the program: E9001 in phase 7, at the first place, in the order of the program, whose types, together with those of all such places before it, exceed a limit. No such type is looked for after that. In the order of the errors of phase 7 below, that place counts as an origin.
  Nothing else is checked in phase 7 for these types: the types of their fields and payloads are not checked for 5.6 on their own, as those of a use of the program are.
- What the bodies of functions make of generic declarations is limited too, in every function, whether that is generic, has uses or is called or not. All tokens of the following together are at most 1,000,000, each declaration written as it is, without `NL` as in 12.6:
  - for each generic function and each different list of type arguments that calls settle for it (24.4), the tokens of its head: from `fn` to its last token before the `{`;
  - for each generic struct or union and each different list of type arguments with which a place looks into it, the tokens of its declaration, counted as for a use above. These places look into one: a struct literal and a `case_value` of it, with an expected type too; the name of a field after a value of it,
    also one that is an element of a column array or column slice (21.3), and the name `f` of a column `ps.f` that is an argument for a parameter `ref []G` or `mut []G` (21.10), if it has that field; and the word `match` before a value of it. Nothing else does.

  A list can have type parameters of the function around the place in it, and those of two functions are never the same. A list with an unknown type (13.3) in it is different from every other one, so it counts again at each such place; where there is no list, after a wrong shape or with an unknown expected type for a literal or a `case_value`, nothing counts.
- Otherwise error **E9001** in phase 5, at the first place that exceeds this limit together with all places before it: at the name of the function in a call, at the name of the struct or union in a literal or a `case_value`, at the name of the field, at the word `match`. The places are taken in the order of the program, but one in an argument or a part of another one, in the
  value before a field or in the value after `match`, comes before that one. The arguments or parts of this place have been checked by then, with their errors, and its result is unknown: the type of the call, the literal, the `case_value` or the field, or the types of the names in the patterns of the `match`. From then on, in the order of 24.4, these types are unknown at every place of these kinds, and so are the types of
  the parameters and the expected types of the parts, also for the arguments and parts that a place around this one has not begun to check, and whether its list was counted before or not; an argument or part with this place in it keeps its expected type; so no second place has an error for this limit. All else is checked as always, such as the cases of a `match`.
- Finding the size or the depth of a type can take more types than a limit allows. So in a program that exceeds one, an E4012 for a type with a generic struct or union in it, and an E4019 for a function with a value of such a type, can be left out, as if there were none; E9001 is still due.
- A column array type in which a type parameter stands counts for 12.6, and is listed by 12.11, only for the uses, once for each type that results. The place of each
  column array type, for both, is the first of these in the order of the program: every `soa` that names it without a type parameter, also in a generic declaration, whether that has uses or not; and the origin of every use that gives it by putting a type for a
  type parameter in a column array type. Several at one place are in the order in which they are written in full, compared by bytes: `soa [4]level.Cell[i32]`, with the length, and with `T` written in the way in which the limit above writes a use.

Of the errors of phase 7 one is reported: E4033 (24.7) before all others; then the one whose origin comes first, at one origin E9001 before E4012 before E4019; then the column limit.

Accepted: a generic function that nothing calls, whose body has no error by 24.3 to 24.7. Rejected, with `fn pair[T](v: ref T) -> [2]T` whose body is
`return [copy(v), copy(v)]` and `var big: [9000000]u8 = zeroed()`: `let two = pair(big)` (E4012 at `pair`), also in a generic function that nothing calls, since `[2][9000000]u8` has no type parameter in it.
Accepted in such a function, and rejected outside generic declarations (E4012 at `hide`, in phase 7): `hide(big)`, with `fn hide[T](v: ref T)` whose body is `let two = pair(v)`; the `[2]T` there is checked only for the uses of `hide`.
With `fn both[A, B](a: ref A, b: ref B) -> Option[Result[[2]A, B]]`, `both(big, v)` with a `v` of the type parameter `T` is E4012 at `both` in such a function too: `T` stands in the result, but not in its `[2][9000000]u8`. A result `[0][2]A` is E4012 there as well.
Accepted, with `struct Mixed[A, B]` that has the fields `data: [2]A` and `other: B`: `fn length[T](m: ref Mixed[[9000000]u8, T])` that has no uses, with `print(m.data.len)`: `T` stands in the type of `m`, and `m.data` is no place that gives a type. With `let o = Some(copy(m.data))` in it, it is E4012 at `Some`. No use of it is accepted.
With `struct Two[A, B]` that has only a field `n: u8`, and functions `f1[T](v: ref T)`, `f2[T](v: ref T)` and so on, each with the body `let next: Two[T, T] = Two{n: 0}` and a call of the following one with `next`, the last one with an empty body:
`f1(b)` with `b: u8` is accepted with eight of them, and with ten it is E9001 at that `f1`, since a use then has more than 4,096 bytes.
With the same `Two` and `fn both[T](v: ref T) -> Two[T, T]`, whose head has 18 tokens and whose body is `return zeroed()`, a function `fn chain[T](a0: ref T)` that has no uses, with the body `let a1 = both(a0)`, `let a2 = both(a1)` and so on: accepted with 55,555 such lines (999,990 tokens), and with one more it is E9001 at the `both` of the last one, in phase 5. In a function
after this `chain`, `let y: i32 = both(b)` with `b: u8` has no E4001 then.
With `struct Link[T]` that has only a field `h: Handle[[2]T]`, whose declaration has 16 tokens, and `fn wrap[T](v: ref T) -> Link[T]`, whose head has 16 too, with the same body, a function `fn links[T](a0: ref Link[T])` that has no uses, with the body `let a1 = wrap(a0.h)`, `let a2 = wrap(a1.h)` and so on: accepted with 31,250 such lines (1,000,000 tokens), and with one more it is
E9001 at the `h` of the last one, in phase 5. With `wrap(a0)`, `wrap(a1)` and so on, 62,500 lines are accepted: nothing looks into `Link`. The body `return Link{h: h}`, with an `h` of the right type, would add 16 tokens, once.
Rejected, with `union S0[T]` that has the cases `A(S1[[1]T])` and `B(S1[[0]T])`, `S1` with the same cases of `S2`, and so on to `S39`, and `struct S40[T]` that has only a field `n: u8`: `struct Un[T]`, which nothing uses, with the field `h: Handle[S0[u8]]` (E9001 at that `S0`).
Accepted, with `struct Box[T]` that has only a field `h: Handle[[2]T]`: the same `Un[T]` with the field `b: Handle[Box[[9000000]u8]]`. In a struct that is not generic, it is E4012 at `Box`, in phase 7.

**24.7** No growing chain. This rule looks at the generic declarations alone, whether they have uses or not, and before the uses are found. Let `A` be a type parameter of the generic declaration `D`, and `B` one of the generic declaration `E`, which may be `D` too. There is an arrow from `A` to `B` if a place in `D` names `E` (24.6) with a type argument for `B` in which `A` stands anywhere: in a `Handle`, or as a type argument that is not stored, too. The arrow **grows** if that argument is not
`A` alone. If a circle of arrows has one that grows, that is error **E4033**: at the name, in its declaration, of the first
declaration, in the order of the program, whose type parameters are in such a circle; once for each group of declarations
connected by such circles. For a circle of types alone it is an error of phase 4, and 17 treats it as it does E4011, so all declarations of the group are doubtful; for one with a function it is of
phase 7, and only the first one is reported.

So each program has finitely many uses, and this is seen without counting them.

Accepted: `fn walk[T](t: ref Tree[T], n: i64)` that calls `walk(t, n - 1)`. Rejected: `fn deep[T](v: T, n: i64)` whose body has
`deep(Some(copy(v)), n - 1)` (E4033 at `deep`), and `struct Chain[T] {` with a field `next: Handle[Chain[Option[T]]]` (E4033 at `Chain`), also with `Tag[T]` for `Option[T]` and `struct Tag[T] {` that has only a field `number: i64`.

**24.8** Lists of `check`. In a generic declaration, what depends on the types is listed for its uses:

- `copy` (12.7), whatever the type: one line with the size of the largest copy of all uses of the declaration around it, and none if it has no use.
- `--checks` (12.10): as for any function, one line for a place, whatever the types and however many uses there are, also if there are none and the C has no such check.
- `--layout` (12.11): a generic struct or union has a group for each use, all at the place of its declaration, in the order of their
  origins, and in one origin in the order in which the types are written in full, compared by bytes. The name is written with its type arguments:
  `Pair[i32, f32]`, also after `soa [<N>]` in the line of a column array type. For the limit of 24.6, a use of a function or type is written in the same way, but its own name too has its module before it if that is not the main one: `level.swap[level.Tile, i32]`. A type in brackets is written on one line in the canonical layout (16.2), so with one space after each `,` and each `soa` and no other, lengths as decimal numbers, and
  a declared type of a module other than the main one with its module: `Pair[soa [2]level.Tile, i32]`.

Accepted, `chidoli check --layout a.chi` with `Pair` declared at line 1 and used as `Pair[u8, u32]` writes
`a.chi:1:8: struct Pair[u8, u32]: size 8, alignment 4, padding 3` and the lines of its two fields.

**24.9** Translation to C. Each use of a function is a C function of its own, and each use of a type a C type; the declaration alone gives
no C. Their C names begin with `chdg_`, followed by a number that is different for each use, then `_` and the name that 14.2, or 23.15 for another module, gives the declaration; no name of an external function begins so (4.8). Everything
that 11 and 14 say of a function, its cost, its checks and its frame, holds for each use.

A stop (13.2) in the body of a generic function is reported there, without its types.

**24.10** Codes and help texts, beside 13.4 and 13.5. The anchors are in the rules, which go before 13.3.

| Code | Rule | Meaning |
| --- | --- | --- |
| E4031 | 24.1 | Type parameter that the parameters do not have |
| E4032 | 24.2 | Wrong number of type arguments |
| E4033 | 24.7 | Generic declarations that need ever new types |

| Trigger | Code | Help |
| --- | --- | --- |
| `(` directly after the `]` of an index, as in `f[i32](x)` | E2001 | A call has no types in brackets; they follow from the arguments. |
| An operator, `print` or a field for a value whose type is a type parameter | E4002, E4001, E4005 | The function must hold for every `T`, so it can only store, pass, return and copy a `T`. |
| `zeroed()` for a value type, or `alloc_zeroed` for an element type, with a type parameter | E4020 | There is no zero of every `T`. Use a value that you have: `filled(copy(v))` for an array, `alloc_filled` for a slice; or `None` for an `Option`. |
