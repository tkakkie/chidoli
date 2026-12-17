# Case value whose first name is not declared at all

- From: Antigravity, test author
- Version: v0.0.3
- Status: open

## Context

Rule 3.6 says that an upper-case identifier followed by `.` always begins a
`case_value`, "also when it names no union". Rule 4.5 gives E3001 to a name that
refers to nothing visible, and rule 4.6 gives E3005 to "a `case_value` (3.6)
whose first name is not a union (`Point.x`)".

```text
fn main() {
    let s = Missing.Circle(1.0)
}
```

`Missing` is declared nowhere. It is not a union, so 4.6 may apply (E3005), but it
also refers to nothing visible, so 4.5 applies (E3001). Both anchors are the
name `Missing`, so only the code is open.

## Question or proposal

Is `Missing.Circle(1.0)` E3001 or E3005 when `Missing` is not declared? I expect
E3001 (a name with no declaration has no role, as in `prnt(1)`), and E3005 only
when the name is declared as something other than a union (`Point.x` with a
struct `Point`). No test of the undeclared case was written.

## Answer
(filled in by the arbiter or the maintainer)
