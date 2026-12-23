# 4. Names and scopes

**4.1** Naming. The compiler enforces naming; it is not a convention.
Functions (external ones too), global constants, parameters, locals, loop variables, payloads, arenas and fields
match `[a-z][a-z0-9]*(_[a-z0-9]+)*` (snake_case: lower case words joined by
single underscores) — otherwise **E3003**. The names of structs, unions, distinct types, resources and the cases of a union match
`[A-Z][A-Za-z0-9]*` (PascalCase) — otherwise **E3004**. The names in 2.6 are
predeclared and keep their spelling: a declaration with E3002 by 2.6 has
neither E3003 nor E3004. Field names live only inside their
struct, and case names only inside their union: they must be distinct within it
(5.2, 5.13) but may equal any other name, including a predeclared one.

Accepted: `fn update_particles()`, `struct ParticleSet`, `let max_speed = 2.0`.
Rejected: `fn updateParticles()` (E3003), `struct particle_set` and a case `none` (E3004),
`let MAX_SPEED = 2.0` (E3003), `var x__y = 0` (E3003),
`let Some = 1` and `struct ok_or {` (E3002 only).

For the suggestion of E3003 and E3004 (13.5), the name is converted in words, split at each `_`, after a
lower-case letter or digit followed by an upper-case one, and before the
last of two or more upper-case letters followed by a lower-case one; empty
words are dropped. snake_case joins the words in lower case with `_`;
PascalCase capitalizes each word and lowers the rest. So `HTTPServer2` →
`http_server2`, `particle_2d` → `Particle2d`, and `Kind_of__X` →
`kind_of_x` (E3003) or `KindOfX` (E3004). A result that is not a valid name of the kind, or is a
keyword, reserved or predeclared (2.4–2.6), gives no suggestion.

**4.2** Top-level declarations (functions, external functions, structs, unions, distinct types, resources, global `let`s) and module names (23.4) are visible
in their whole file, regardless of order; how another file names the declarations is in 23.4. Two top-level declarations with the
same name are error **E3002**; a use of such a name refers to the first of
them in the file, for every check and for 6.10. A top-level declaration of
a predeclared name (2.6) binds no name, however many there are, so after
`let i32 = 1`, `let a: i32 = 2` has no further error, and a predeclared
name always keeps its meaning. A global `let` with E3002 is otherwise
checked, evaluated and counted toward the limit of 12.6 like any other. Cycles among global
constants are covered by 6.10.

Accepted (`limit` is used before its declaration):

```text
fn main() {
    print(limit)
}

let limit = 10
```

Rejected (E3002):

```text
let size = 4

fn size() {}

fn main() {}
```

**4.3** A local name (parameter, `let`, `var`, loop variable, payload, arena) is visible from
the end of its declaration statement to the end of the enclosing block; it is
not visible in its own type or initializer, so `let x: i64 = x` is E3001 when
no other `x` is visible. Parameters are visible in
the whole function body. The loop variable of a range `for` is visible in the
loop body only, not in its bounds, the name of an arena in the block of its
`arena` statement only, not in its capacity, and the name of a payload (7.10) in
the block of its arm only.

Accepted: `let x: i64 = 1` followed by `let y = x + 1`.
Rejected: `let x: i64 = x` (E3001, no other `x`), and:

```text
fn main() {
    for i in 0..3 {
        print(i)
    }
    print(i)  // E3001
}
```

**4.4** No redeclaration. A local name cannot equal any name visible at its
declaration: another local, a parameter, a type parameter of the function (24.1), a top-level declaration, a module name, or a
predeclared name (2.6). Violations are error **E3002**. A declaration with
E3002, here or at the top level (2.6, 4.2), binds no name: the name keeps referring to what was visible
before, so after `let print = 1`, `print(2)` is the built-in and the only
error is E3002. A parameter with E3002 still counts as a parameter of its
function, with its declared type. Within one parameter
list, each parameter counts as visible at the later ones for this rule only,
so `fn f(x: i32, x: i32)` is E3002 at the second `x`. Parameters are still
not visible in parameter types or the result type (4.3): in
`fn f(n: i32, a: [n]i32)` the `n` in the type is resolved among top-level
names, and is E3001 if there is none. Names in sibling
blocks do not conflict, because neither is visible at the other's
declaration.

Accepted:

```text
fn main() {
    if true {
        let x = 1
        print(x)
    } else {
        let x = 2
        print(x)
    }
}
```

Rejected (E3002):

```text
fn main() {
    let x = 1
    if true {
        let x = 2
        print(x)
    }
}
```

**4.5** A name that refers to nothing visible is error **E3001**, whatever it
is used as; 4.6 is about names that are visible. The case in a pattern
follows 7.10 alone, and a field or case after a `.` is looked up in its type
(E4005: 5.13, 6.11).

Accepted: `print(count)` after `let count = 1`.
Rejected: `print(count)` with no `count` declared (E3001), `prnt(1)` (E3001),
`Missing.Circle(1.0)` and `Missing{}` with no `Missing` declared (E3001).

**4.6** A name used in the wrong role — the name of a type used
as a value, a variable, function or built-in name used as a type, a function
or built-in name used as a value (`let f = helper`), calling something that
is not a function, a built-in, a primitive type or a distinct type (`str(x)`, `Arena(64)`, `None(1)`), a struct literal of
a name that is not a struct (`Arena{}`), a `case_value` (3.6) whose first name is not a union (`Point.x`) — is error **E3005**.

Accepted: `let n = i64(k)` where `k: i32`, `let p: Point = zeroed()`.
Rejected: `let t = i32` (E3005), `n(1)` where `n` is a local (E3005).

**4.7** The main module (23.1) must declare `fn main()` with no parameters and no result
type, and every top-level declaration named `main` in it must be such a
`fn main()`. A
missing or different `main` is error **E3006**, so `let main = 2` before
`fn main() {}` has E3006 at the first `main` and E3002 at the second.

Accepted: `fn main() {}`.
Rejected: `fn main(n: i64) {}` (E3006), and a file whose only declaration is
`fn helper() {}` (E3006, at line 1, column 1).

**4.8** Names in C. The string of an external function (3.21) is the name of the
function in C. Its value (2.14) has 1 to 255 characters and matches `[A-Za-z_][A-Za-z0-9_]*`; it is
not `main`, does not begin with `__`, `chd_`, `chdu_`, `chdt_` or `chdg_` (14.2, 24.9), and is not the value of the string of
an earlier external function in the file (for other files see 23.10). Otherwise error **E3007**, at the string. A function with
E3007 is otherwise declared and checked like any other.

The name may also be one that the C library or the translation to C uses itself, such as `write`: the translation keeps
the names apart, so that a declaration of one never makes the build fail. The name after
`fn` is an ordinary name (4.1 to 4.7), and may be the same as the one in C.

Accepted: `extern "abs" fn abs(x: i32) -> i32`, `extern "InitWindow" fn init_window(width: i32, height: i32)`.
Rejected (E3007): `extern "Init-Window" fn init_window()`, `extern "" fn f()`,
`extern "chd_stop" fn stop()`, and `extern "abs" fn size_of(x: i32) -> i32` after the first one above.
Rejected: `extern "InitWindow" fn InitWindow()` (E3003), `extern "start" fn main()` (E3006).
