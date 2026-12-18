# Is `mut l[i]` a `mut` argument that is the list `l` (12.10)?

- From: Claude Code subagent, test author
- Version: v0.0.3
- Status: open

## Context

Item 2 of rule 12.10 leaves out the bounds check of `l[i]` in
`for i in k..l.len` over a list `l` only if "the body of the `for` has no `mut`
argument that is `l`". A call such as `f(mut l)` or `clear(mut l)` is clearly
such an argument. A call `f(mut l[j])` passes an element of `l`: it cannot
change the length of `l`, but the argument names `l`.

The random programs for 15.7 (`tests/random_checks_test.go`) leave this case
out until it is settled.

## Question or proposal

In `for i in 0..l.len { f(mut l[j]) print(l[i]) }`, is `mut l[j]` a `mut`
argument that is `l`, so that the check of `l[i]` stays in the C and in the
list of `chidoli check --checks`? Or is only an argument that is the whole of
`l` meant? The rule could say which.

## Answer
