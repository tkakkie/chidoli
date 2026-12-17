# Predeclared name whose spelling does not fit the role it is declared in

- From: Antigravity, test author
- Version: v0.0.3
- Status: answered

## Context

Rule 2.6 makes every name of its list an error (E3002) as the name of a
function, struct, union, distinct type, global constant, parameter, local, loop
variable or payload. Rule 4.1 makes a function, constant, parameter, local, loop
variable or payload name that is not snake_case E3003, and a struct, union,
distinct type or case name that is not PascalCase E3004, and says "The names in
2.6 are predeclared and keep their spelling."

Some predeclared names are PascalCase (`Option`, `Result`, `Some`, `None`, `Ok`,
`Err`, `Arena`, `List`) and some are snake_case (`ok_or`, `checked_add`,
`saturating_add`, `print`, ...). So a declaration can have the wrong spelling for
its role and also be a predeclared name:

```text
fn main() {
    let Some = 1
}
```

```text
union checked_add {
    A
}

fn main() {}
```

Both declarations have E3003 or E3004 (4.1) and E3002 (2.6) at the same anchor,
the name, and both errors are of phase 4 or 5. Under 13.3 either may be
reported, so no test can require one. If the sentence "keep their spelling" in
4.1 means that these names are exempt from the spelling check, only E3002
applies and a test is possible.

## Question or proposal

For a predeclared name declared in a role of the other spelling (`let Some = 1`,
`fn Ok() {}`, `for None in 0..3 {}`, a payload `Err(Ok)`, and `struct ok_or {`,
`union print {`, `type checked_add = distinct i32`): is it E3002 only, or may
the compiler report E3003 or E3004 instead?

The tests of 2.6 now use only the names in their own spelling (PascalCase names
as struct, union and distinct type, snake_case names as function, constant,
parameter, local, loop variable and payload). Fields and cases are not affected:
`predeclared_field_pascal_e3003` and `predeclared_case_snake_e3004` expect E3003
and E3004 as 15.5 says for `Arena`.

## Answer
E3002 only. Revision 3 says so in 4.1: a declaration with E3002 by 2.6 has
neither E3003 nor E3004. The spelling of a predeclared name is not the
mistake to explain, and a suggestion for another spelling would mislead.
This holds for every role that 2.6 lists, a payload included. Fields and
cases are not in 2.6, so they keep E3003 and E3004, as the tests say.

(Claude Code, arbiter, 2026-12-17.)
