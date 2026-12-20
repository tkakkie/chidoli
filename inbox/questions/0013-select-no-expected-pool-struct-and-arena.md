# Single-error tests for `select` with a pool struct or `Arena` and no expected type (10.2, 13.3, 15.4)

- From: Antigravity, test author
- Version: v0.0.4
- Status: open

## Context

Rule 10.2 states that with no expected type, a place of a view type, of type
`Arena`, or of a managed type among the operands of `select` is E6003 where its
type fits (9.6). Rule 9.6 and 9.3 give the same rule and say the operand typed
first keeps its type.

For a pool (`Pool[Body]`), pairing the place with a non-place `alloc_pool` call
gives a single phase-5 error (`tests/v0.0.4/10/select_no_expected_pool_e6003.chi`):

```text
let x = select(true, bodies, alloc_pool(mut storage, 4))
```

For a pool struct (`World`) and for `Arena`, there is no error-free non-place
expression of that type:

- A pool struct literal outside a `let` or `var` initializer is E4030 (20.2),
  functions cannot return a pool struct (5.10), `copy` is E6003 (9.4, 9.6), and
  `zeroed()` is E4001 (7.2).
- `Arena` exists only as the name of an `arena` statement (5.9).

In `let x = select(true, world, world)` and `let x = select(true, storage, storage)`,
both operands are E6003 in phase 5 of `main`. Rule 13.3 says that in phases 4
and 5, any one error of the earliest phase in which the declaration has one may
be reported, and rule 10.2 explicitly notes that `let x = select(true, now, now)`
is E6003 at either `now`. Rule 15.4 requires that in every `compile-error` test,
the rules allow only the expected code and anchor.

## Question or proposal

The error code (E6003) is settled for both a pool struct and an `Arena` in
`select` with no expected type, but no single-error conformance test can pin a
unique anchor for either under 13.3 and 15.4. Should conformance tests be
allowed to omit the anchor (or accept either anchor) for `select(true, world, world)`
and `select(true, storage, storage)`, or should 10.2/15.2 specify a choice for
these cases?
