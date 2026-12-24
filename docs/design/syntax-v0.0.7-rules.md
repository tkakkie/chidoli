# Syntax of v0.0.7: scope and alternatives

This page belongs to [`syntax-v0.0.7.md`](syntax-v0.0.7.md). It says how far
the rules behind the forms reach, so that the specification can be written.

## Lanes and masks

- **The same result everywhere.** Each lane follows the rules of one `f32`:
  rounded after every operation, no fused operations, comparisons with NaN as
  for `f32`. `f32x8` gives the same on a machine that computes with four lanes
  at once, where the C works in two halves. No program can ask how wide the
  machine is.
- **The order of a sum is written out.** A sum in eight lanes adds in another
  order than a loop over single elements, so it rounds differently. With large
  numbers that cancel each other, the results can be far apart. That
  is why no compiler does it unasked, and why there is no built-in sum over
  lanes: the loop over `v[k]` shows the order.
- **Layout.** `f32x4` has 16 bytes and `f32x8` has 32, in the order of the
  lanes. A mask has the size of the lanes it comes from. All are aligned to 4
  bytes, as `f32`, so a load works at every index and an arena needs no other
  rule. The [trial](syntax-v0.0.7.md#what-lanes-bring) used this alignment.
- **Bounds.** A load or a store of `n` lanes at `i` stops as `xs[i]` does
  (R0201) unless `i >= 0` and `i + n <= xs.len`, compared without overflow. In
  all four built-ins `i` has any integer type and `i64` as the default, as in
  `xs[i]`. So have `v[k]` and `m[k]`, which follow the rules for an index of an
  array with 4 or 8 elements (6.12 of v0.0.6): an index that is outside stops
  the program, also a constant one.
- A lane is a value and no place, of a mask too: it is never assigned or passed
  as `mut`.
- **Types always match in full.** Operators, `select` and the built-ins never
  take `f32x4` beside `f32x8`, or a mask with another number of lanes.
- **`select` is chosen by its first argument.** As today, `bool` is
  the type that it is expected to have, also inside a `select` in that place, so
  `select(zeroed(), 1, 2)` and `select(select(true, zeroed(), false), 1, 2)`
  stay valid. New is only that an argument whose own type is a mask is accepted.
  A mask that would need the type from its place, such as `zeroed()`, is bound
  with `let` first. With a mask the call works lane by lane, on lanes or masks.
  If it is a `bool`, `a` and `b` have any value type as before, lanes and masks
  included, so generic functions keep their meaning. A type is never inferred
  backwards from `a` or `b`.
- `load8` and `store8` are ordinary built-ins: their slice follows the rules
  for arguments, so an array, a list or `p.rows` of a `Pool[f32]` may be given.
- Lanes and masks are not compared as a whole, not printed, no key of a map, no
  operand of `%`, `and`, `or` or `not`, and not passed to C, also not inside a
  struct or an array. `^` is not needed: `!=` compares two lanes, and masks have
  `&`, `|` and `~`.
- A type parameter `T` can be a lanes type, as any value type. The body does
  not know that, so it does not add or load a `T`. With values of the type
  `f32x8` itself a generic function computes like any other.

## Columns as arguments

- The exclusivity rule for one statement (8.7 of v0.0.6) compares paths. The
  path of the column `ps.x` is that of an element's field, `ps[i].x`: the path
  of `ps`, an index step and the field step `x`. So the rule itself needs no
  change. The column overlaps itself, `ps`, `ps.len`, `ps[i]`, `ps[i].x`, what
  lies inside, and everything that contains `ps`, such as `h` for `h.dots.x`;
  it overlaps no other field of the elements.
- `ps.x` is passed as `mut` only where `ps[i].x` could be: `ps` begins with a
  `var` or a `mut` parameter. Of a `let`, a constant, a payload or any other
  parameter it is passed as `ref` only.
- The slice lives until the call returns. A parameter that got it is a slice
  like any other, so nothing new can escape.
- `ps.x.len` and `ps.x[i]` are errors, with a help that names `ps.len` and
  `ps[i].x`: one way to write each.
- A column of any field type is passed the same way, such as `ps.pos` as a
  `ref []Vec2`. If the field is itself a `soa [M]U`, each element of the slice
  is one.
- An external function takes a column as it takes a slice.

## `@noalloc`

- Each call is followed to the declaration that it names, in its own module.
  Chidoli has no function values, so there is always exactly one. Functions
  that call each other in a circle are followed once each.
- The walk ends at a function that has the mark too. That one is checked by
  itself, so one mistake gives one error.
- What counts is what is written, not what runs: an allocation in a branch that
  is never taken is an error too, and so is one in a call registered by
  `defer`.
- A generic function is followed once. What it calls does not depend on `T`.
- `main` may be marked. Two marks on one declaration are an error.
- Stops are allowed: a full list stops the program, as always.
- An external function promises that its C code takes no memory from the system.
  So it may create a resource only if that needs no new memory; it may use one
  and may release one.
- The stack is not meant, whose use has its own limit, nor what the run-time
  part of Chidoli, the C library and the operating system need for `print`,
  `--record` and `--replay`.
- Marking a function is never required. It changes no result and no generated
  code; taking it away never breaks a program that was accepted, except where
  an external function loses its promise.

## Optimization

It needs no syntax. #112 looks for checks that the compiler can prove needless,
measured with the benchmarks of D19. If a type that wraps (D20) turns out to be
needed, its form is proposed then.

## Not in v0.0.7

- **Lanes of integers and of `f64`.** Integer lanes need an answer for
  overflow: the checks of `+` have no cheap form on lanes, and lanes that wrap
  silently would break the rule that only marked code wraps. No sample needs
  them yet.
- **An alignment chosen by the program.** D30 and D31 ask about it again with
  SIMD. The gains of the [trial](syntax-v0.0.7.md#what-lanes-bring) came without
  one. Asked again when a C library needs one or a measurement shows a gain.
- **Loads with a mask, gathering from scattered indices, and swapping lanes.**
  A tail is a loop over single elements.
- **A function in which a remaining check is an error**, which
  [`additions-v0.0.3.md`](additions-v0.0.3.md) planned beside `@noalloc`. It
  depends on what the compiler can prove, so a better compiler would accept
  more programs and the specification would have to fix the proofs. It waits
  for checked index types (#276).
- **Lanes that a loop chooses by itself**, such as a `for` marked as parallel.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `f32x8` | `Lanes[f32, 8]` | A number as a type argument, which generics do not have |
| Fixed widths | The width of the machine | The same program would give different sums on two machines |
| `filled(dt)` first | `v * dt` with one number, as for `Vec4` | For lanes it would be wanted for every operator, comparisons and `select` too: two ways to write each |
| `v[k]` | Fields such as `v.x` | Eight lanes have no names, and a loop has to walk over them |
| `any_of(m)` | An `if` that takes a mask | A reader cannot tell whether one or all lanes count |
| `load8(xs, i)` | `xs[i..i + 8]` | A range in brackets looks like a sub-slice, which Chidoli does not have |
| `ps.x` | `column(ps, x)` | A new kind of argument that is the name of a field |
| `@noalloc` before the function | `noalloc fn` | A keyword for each property that a function may promise |
| The callees need no mark | Every callee is marked too | Each helper would carry the mark, and a library decides for its users |
| `alloc_` calls in an arena are forbidden too | Only `arena` blocks are | An update that fills an arena a little in each frame would run out later, which is what the mark should find |
