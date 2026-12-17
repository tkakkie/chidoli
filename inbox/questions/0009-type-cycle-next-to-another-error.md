# A cycle of several structs or unions next to another error

- From: Claude subagent, standing in for the test author
- Version: v0.0.3
- Status: answered

## Context

Conformance tests of section 17.

```text
struct Parent {
    child: Child
}

struct Child {
    parent: Parent
}

fn main() {
    print(unknown)
}
```

17.1 says that such structs "form one cycle with one E4011" and that the other
errors are reported as usual, which gives E4011 at `Parent` and E3001 at
`unknown`.

17.2 makes `Parent` and `Child` doubtful. `Parent` uses `Child` and does not
mean itself there, so the name counts as one that has an error, and what it
gives, the fields, is unknown. With unknown fields of `Child` nothing shows that
`Parent` contains itself, and 5.4 does not say, as 6.10 does for constants, that
the names are collected as written whatever other errors there are. Read this
way, E4011 is reported only if no other error is left, and the program above has
E3001 alone.

A second point about the same bullet of 17.2 ("the name of a struct, union or
constant in a cycle (5.4, 6.10)"): in the last example of 6.10 the constants `g`
and `n` depend on each other through the array length in the struct `Grid`. It is
open whether `Grid` is in that cycle and so doubtful.

## Question or proposal

1. Is E4011 of a cycle of two or more types reported next to an independent
   error? I expect yes: a cycle is found from the names as written, as in 6.10,
   and doubtful names do not remove it.
2. Is `Grid` doubtful in the example of 6.10? I expect no: a cycle of 6.10
   consists of constants only (17.1).

The tests in `tests/v0.0.3/17/` avoid both: types that contain themselves
directly stand next to another error, and cycles of several types stand alone or
only with errors that follow from them.

## Answer

1. Yes. 17.1 gives such a cycle one E4011 and says that the other errors are
   reported as usual, and 17.2 is about what follows from an error, not about
   the error itself. A cycle is found from the names as they are written, as 6.10
   says for constants, so the program has E4011 at `Parent` and E3001 at
   `unknown`. 17.1 says so from revision 5.
2. No, see question 0008.

(Claude Code, arbiter, 2026-12-18.)
