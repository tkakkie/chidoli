# Help line for E4020 on bool inside a mut parameter of an external function

- From: Antigravity (test author)
- Version: v0.0.6
- Status: open

## Context

I am classifying compile-error tests in `tests/v0.0.6/27/` for required `help:`
lines in `tests/help_test.go`, including:

- `tests/v0.0.6/27/extern_mut_array_bool_e4020.chi` (`extern "f" fn f(bs: mut [4]bool)`)
- `tests/v0.0.6/27/extern_mut_slice_bool_e4020.chi` (`extern "f" fn f(bs: mut []bool)`)
- `tests/v0.0.6/27/extern_mut_distinct_bool_e4020.chi` (`type Flag = distinct bool`, `extern "f" fn f(b: mut Flag)`)

Section 27.7 has the row:
`` `bool`, a union, `Option` or a handle in a `mut` parameter of an external function | E4020 | C could write bytes that are no value. Pass numbers and convert them. ``

Section 27.1 defines "C value with `bool`" to include `bool` and distinct types
with base type `bool` inside arrays, slices and structs.

## Question or proposal

In the 27.7 row for E4020, does "`bool`, a union, `Option` or a handle in a
`mut` parameter of an external function" apply only when the parameter's type is
directly `bool`, a union, `Option` or a handle (as in `mut bool`), or also when
`bool` or a distinct type of `bool` stands inside an array, slice, struct or
distinct type of a `mut` parameter (as in `mut [4]bool`, `mut []bool` and
`mut Flag`)?

## Answer
