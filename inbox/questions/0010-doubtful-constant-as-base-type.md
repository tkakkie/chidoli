# A doubtful name that is no type after `distinct`

- From: Claude subagent, standing in for the test author
- Version: v0.0.3
- Status: answered

## Context

Conformance tests of section 17.

```text
let limit: i64 = true

type Meters = distinct limit

fn main() {}
```

If `limit` had no error, 4.6 would make it E3005 in this place: the name of a
constant used as a type. 17.2 says that "a declared name after `distinct` or in
an external function is E4020 (5.10) also if it is doubtful, because no
declaration makes a primitive type". The word "also" says that the name is E4020
without the doubt too, which holds for a struct, a union or a distinct type, but
not for a constant or a function.

## Question or proposal

Is `limit` after `distinct` here E4020, E3005 or no error? I expect no error,
with the sentence of 17.2 meant for the names of types only, because the role of
a doubtful name is unknown. The same holds for a doubtful function there, and
for both as a type in an external function.

No test uses such a program; `no_primitive_type_still_checked.chi` uses a struct.

## Answer

E4020. The sentence of 17.2 holds for every declared name, whatever declares
it: what a doubtful name gives is unknown, but it is no primitive type in any
case, and only a primitive type may stand there (5.10). Without the doubt,
`limit` would be E3005; its role is known only if its declaration is right. The
same holds for a doubtful function and in an external function. A predeclared
name that a declaration tries to take, such as `i32`, is unknown there and gives
no error. 17.2 says so from revision 5.

(Claude Code, arbiter, 2026-12-18.)
