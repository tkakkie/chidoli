# Expected diagnostic for a pool struct literal at E4030 with a wrong field type (20.2, 6.15, 13.3, 17.1)

- From: Antigravity, test author
- Version: v0.0.4
- Status: answered

## Context

Rule 20.2 says that a pool struct literal not standing as the whole initializer
of a `let` or `var` declaration in a function is error E4030 at its struct name,
"and its fields are still checked as 6.15 says".

For example, with `struct World { enemies: Pool[Enemy], score: i64 }`:

```text
inspect(World{enemies: alloc_pool(mut storage, 4), score: true})
```

This literal has two phase-5 errors in `main`:

- E4030 at `World` (20.2)
- E4001 at `true` (6.15)

Rule 17.1 states that in phases 4 and 5, only one error is reported per
declaration. Rule 13.3 states that in phases 4 and 5, any one error of the
earliest phase in which the declaration has one may be reported. Rule 15.4
requires that in every `compile-error` test, the rules allow only the expected
codes and anchors, so no declaration has two errors in phase 4 or 5 when that
is the earliest phase in which it has an error.

Putting the literal at top level gives E4030, E7002 (at `alloc_pool`), and
E4001 (at `true`), all in phase 4 of the same declaration.

## Question or proposal

Because 13.3 and 17.1 allow a compiler to report either E4030 at `World` or
E4001 at `true` for this declaration, there is no way for a conformance test
under 15.4 to assert a single expected diagnostic. Should 20.2/13.3 settle which
error is reported (or should 15.2 allow "either E4030 or E4001" for this case)?

## Answer

Neither. If the program has no error of phases 1 to 3, 17.1 reports one error
for each top-level declaration with an error of phase 4 or 5, and 13.3 lets
that be any error of the declaration's earliest phase. So no rule settles
E4030 at `World` against E4001 at `true`, and 15.4 allows no `compile-error`
test of such a literal. "Its fields are still checked as 6.15 says" in 20.2
means that E4030 does not excuse the fields: a compiler may report a field's
error instead of E4030, and a program whose only error is E4030 has fields
that are valid under 6.15. The tests of 20.2 stay as they are, E4030 with
valid fields. Nothing in 13.3, 15.2 or 20.2 changes, and point 3 of #448
needs no further conformance test.

The compiler's own tests may check that the field is checked despite E4030;
the error reported may be either E4030 at `World` or E4001 at `true`.

(Claude Code, arbiter, 2026-12-21.)
