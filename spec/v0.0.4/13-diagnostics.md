# 13. Diagnostics

**13.1** When a program has compile errors, the compiler writes one or more diagnostics (section 17) to standard error and
exits with code 1. The first line of each is:

```text
error[<code>] <path>:<line>:<column>: <message>
```

It may be followed by one line `help: <text>`. `<path>` is the path given on
the command line; a `<file.chi>` path with a byte below 0x20 is a usage error (12.3) for every
command, before the file is read. Lines and columns start at 1; columns count bytes.
For the same file, command line and options, the compiler writes the same
diagnostics in the same order every time, including where this specification leaves the
choice open.

**13.2** A run-time stop writes one line to standard error:

```text
stop[<code>] <path>:<line>:<column>: <message>
```

The location is the one given in 11.2.

**13.3** Errors belong to these phases. Section 17 says how many are reported, and from which declarations;
within a declaration one is chosen by phase and then as below:

1. Limits checked before or during lexing (12.6). The file size comes
   first: a file over the limit is not lexed, and that is the error.
   Otherwise the whole file is scanned for the other limits even if it has
   lexical errors.
2. Lexical errors (section 2).
3. Syntax errors: E2001–E2010, E5008 for the shape of a target (3.7, 3.14), and
   the parsing limits of 12.6. E2008 and the E5008 for the shape of a
   target or a `mut` argument need the whole expression or target they are about: one in
   which a parsing limit is exceeded gives neither. So a statement
   `1 + - - … 1` with 257 `-` is E9001 at the 257th `-`, not E2008 at `1`.
4. Declaration errors: every error outside function bodies, whatever its
   code (E3xxx, E4xxx, E6xxx and others), except those of phases 1 to 3 and
   E4019 (phase 6), including
   parameters (names and types) and result types — names and types of top-level declarations,
   struct fields, array lengths, global constants, `main` (E3006), and the
   limit on global constants of 12.6.
5. Names, types and copies in function bodies: E3xxx, E4xxx (except
   E4019), E5003, E5010, E5008 for a length (`.len`), E6xxx, E7xxx.
6. Initialization and flow in function bodies, and frame costs: E5001,
   E5002, E5004–E5007, E5009, E4019.
   This phase runs only on a program with no error in the earlier phases.

In phases 4 and 5, any one error of the earliest phase in which the declaration has one may be
reported. In the other phases, the error whose anchor comes first (by line, then column) is
reported, in the file in phases 1 to 3 and in the function in phase 6; if two errors share an anchor, the
one with the lower code: `a[0] += 1` after `var a: [2]i32` has E5001 and
E5004 at `a`, so it is E5001 (8.2). `x += 1` on an unassigned `let x: i32`
is E5003 (phase 5), not E5001 (phase 6).

An error exists only where its check does not need the result of a part
that has an error: an expression, type or declaration with an error causes
no error in what contains it that depends on it. So `if noop() {` is E4017
only (not also E4003), `let x: i32 = print(1)` is E4017 only, and in
`let y: i32 = 1 + unknown` only `unknown` is an error. A check that does not
need that result still applies: `let x = print(unknown)` has E4017 and
E3001, `n[unknown]` with `n: i32` has E4006 and E3001, and
`[1 / 0 == 0]i32` has E4010 and E7001.

**Unknown.** After an error, some types, expected types, values, array
lengths and sizes are **unknown**, and anything that needs an unknown one is itself
unknown and gives no error (its other parts are still checked):

- The type of an expression with an error, except a literal expression
  that is E4001 (6.1), a place whose only error is E6001 (9.3) or E6003 (9.6) and a
  constant expression whose only error is E7001, which keep their types. The type of a name whose declaration gives it
  none: a declaration with a declared type keeps it, one without takes its
  initializer's type, so `x` is unknown after `let x = unknown`.
- The expected type of a part whose expected type would come from a wrong
  shape (below), from an unknown type, or from a callee, struct or union name with
  an error. It is passed down as 6.2 says: to the elements of an array
  literal, to the argument of `filled`, to the `v` of `alloc_filled`, and to every operand that gets the
  expected type of the whole. A literal expression without a typed partner,
  `zeroed()`, `filled(...)`, the `alloc_` functions, an array literal, `Some`, `None`, `Ok`, `Err` and
  `ok_or` with an unknown expected type are not typed: their types are unknown, and so are the
  expected types of those parts that come from it. An unknown expected type is not the same as none.
- The value of a global constant whose declaration has an error or that
  needs an unknown value, and the length of an array type whose length
  expression has an error, needs an unknown value or fails 5.3 (E4010,
  E7001, E7002): it is an array of its element type, of unknown length and
  size, so 5.6 does not apply to it.
- A type written with a name that has an error (E3001, E3005), and a type with
  E4020, is unknown, and so is its size. So are an array, slice, list, pool, handle, `Option` or `Result` type with an unknown type in it and a distinct type with an unknown base type. One with E4012 or with a type
  of unknown size in its brackets has an unknown size. An array type with E4012 is an array of its element
  type, of unknown length and size; an array type whose element type has
  an unknown size, and a struct or union with E4011, E4012 or E4013 or with a field
  or payload of unknown size, have an unknown size (5.6 does not apply to them). A
  constant expression whose type, or the type of a part, has an unknown
  size is not evaluated, and a global constant of unknown size does not
  count toward the limit of 12.6. That limit is applied to sizes computed
  first, with every array length evaluated as 6.9 says (forward references
  included), so what follows cannot change where it is exceeded. The
  global constant that makes the total exceed it, and every one after it in
  the file, is then not evaluated except where an array length needs its
  value; any other use of its value finds it unknown. So `let x: [16777217]u8 = [1, 2]` is E4012 only.

So `take(1 << 2, 0)` with `fn take(x: i32)` is E4007 only, and after
`let x = unknown`, `let y: i32 = x + 1` has no further error.

A wrong shape of a call or literal does not depend on its parts: the
argument count of a call or conversion, and the parentheses of a `case_value` (5.13) (E4007; with a wrong count, the
call has no other shape error), the field list of a struct literal (E4008), an expected type that
is not an array type for an array literal or `filled`, or not a value type for `zeroed` (E4001), no expected
type for `filled`, `zeroed`, `None`, `Ok` or `Err` (E4009), an expected type of another kind for `Some`, `None`, `Ok`, `Err`, `ok_or` or a `checked_` function (E4001), an expected type that 10.2 does not allow for an
`alloc_` function or `select` (E4001), no expected type for an `alloc_` function (E4009), and the length of an array literal against its
expected type (E4018). With a wrong shape, no part is checked against it (an
argument against a parameter, a field against its type, an element against
an element type). So `f(0, unknown)` with `fn f(x: i32)` has E4007 and
E3001, and `let z: i32 = filled(zeroed())` is E4001 at `filled` only (the
expected type of `zeroed()` is unknown). A call that 7.4 or
6.9 does not check gives no error from its parts.

The anchor is the location reported. Outside syntax errors and limits,
the opening parentheses at the start of an expression are not part of it
for its anchor, even around a prefix: `let b = (a)[0]` with
`a: [1][1]i32` is E6001 at `a`, and
`let x: i32 = (true)` is E4001 at `true`. A lexical error (E1001–E1008) is
anchored at the first byte of:

- E1001: the first byte that does not begin a valid UTF-8 character
  (decoding from the start of the file), the byte order mark, the disallowed
  character or byte, or the `_` that begins an identifier.
- E1002, E1007: the number, at its first digit, or at its `.` when it starts
  with one (`.5`), even when the error is found later in its spelling:
  `123abc`, `0x1G`, `1.foo` and `1.e5` are anchored at their first
  character. A `-` before the number is a separate token here, not part of
  it as in 6.3.
- E1003: the character sequence, or the `&`.
- E1004: the reserved word.
- E1005: the `;`.
- E1006: the `/*`.
- E1008: the opening `"` of a literal that is not closed, otherwise the `\`.

Section 3 gives the anchor of syntax errors. For the rest:

| Code | Anchor |
| --- | --- |
| E3001, E3005 | The name |
| E3002 | For 2.6, the name in the declaration; for 4.4, the name in the local declaration (also when the other name is declared later in the file); otherwise the name in the later declaration |
| E3003, E3004 | The name in the declaration |
| E3006 | The name of the first top-level declaration named `main` that is not a valid `fn main` (`let main = 2` included), or line 1, column 1 if there is none |
| E3007 | The string with the name in C |
| E4001 | The first token of the expression whose type is wrong (of a `mut` argument, the token after `mut`). When the two operands of a pair (6.2) have different types, the operand typed second: `b` in `a + b` with `a: i32` and `b: i64`, `1` in `1 + p`. A literal that cannot take its type (6.1) is itself the anchor, including a folded `-` (6.3): `1` in `let x: f64 = 1 + 2.0` |
| E4002, E4015 | The operator token, or the name of the built-in |
| E4003 | The first token of the condition |
| E4004 | The first token of the literal, including a folded `-` |
| E4005 | The field or case name after `.` |
| E4006, E4018 | The `[` |
| E4007, E4017 | The name of the function, built-in or conversion type at the call, or the name of the case |
| E4008 | The name of the struct in the literal |
| E4009 | The first token of the expression whose type cannot be found, or the declared name for `let x` / `var x` alone |
| E4010 | The first token of the length expression |
| E4011 | The name, in its declaration, of the struct or union of the cycle declared first in the file |
| E4012, E4013 | The struct's or union's name in its declaration (for E4012 on an array type or array literal, the `[`; on an `Option` or `Result`, that word where the type is written, otherwise `Some`, `ok_or`, `get`, `set` or `remove`) |
| E4014 | The type name of the conversion |
| E4016 | The `return` |
| E4019 | The function's name in its declaration |
| E4020 | The first token of the type that may not stand there, the `[` of the array literal (6.16), or the name `Some` or `ok_or` (5.14) |
| E4021 | The first token of the argument, the `mut` included |
| E4022 | The declared name |
| E4023 | The first token of the expression after `match` |
| E4024, E4025 | The first token of the pattern |
| E4026 | The `match` |
| E4027, E4028, E5010 | The `?` |
| E4029 | The `rows` |
| E4030 | The struct name of the literal |
| E5001 | The name that is read |
| E5002, E5003, E5004, E5008 | The first token of the target, or of the argument after `mut` |
| E5009 | The `mut` of the argument |
| E5005 | The closing `}` of the function body |
| E5006 | The first token of the unreachable statement |
| E5007 | The `break` or `continue` |
| E6001, E6003 | The first token of the place |
| E6002 | The name `copy` |
| E7001 | The location the stop would have (11.2) |
| E7002 | The first token of the part that is not allowed (the `.` of a field access or `.len`, the `[` of an index, the `?`, the name of a call), or the name of a global `let` without an initializer |
| E7003 | The name, in its declaration, of the constant of the cycle declared first in the file |
| E9001 | See 12.6 and 16.3 |

When the other rules of this specification reject a program with at least
one error code, but through an omission or a contradiction leave open which
applicable code, which anchor or which `help:` line it gets, the compiler
reports an applicable code, an anchor that one of those rules gives for
that code (a token of the erroneous construct if none gives one) and a matching `help:`
line if any, the same diagnostic every time for the same file. No test
requires a choice this rule leaves open (15.4). Such a case remains open
until a revision specifies it. Choices that this specification allows on
purpose, such as the error of phase 4 or 5 above or the wording of 13.5,
are not such cases.

**13.4** Compile error codes:

| Code | Rule | Meaning |
| --- | --- | --- |
| E1001 | 2.1, 2.3 | Invalid byte or character, identifier starting with `_` |
| E1002 | 2.7, 2.8 | Malformed number literal |
| E1003 | 2.10 | Symbol that Chidoli does not have |
| E1004 | 1.2, 2.5 | Reserved word |
| E1005 | 2.11 | Semicolon |
| E1006 | 2.2 | Block comment |
| E1007 | 2.7 | Integer literal larger than any integer type |
| E1008 | 2.14 | Malformed string literal |
| E2001 | 3.1 | Syntax error |
| E2002 | 3.2 | Method syntax |
| E2003 | 3.3 | `else` or what follows it on a new line |
| E2004 | 3.4 | Missing block |
| E2005 | 3.5 | Chained comparison |
| E2006 | 3.10 | Block layout: `{`, `}`, statements or fields on the wrong line |
| E2007 | 3.11 | Line break that ends a statement or list too early |
| E2008 | 3.12 | Expression used as a statement |
| E2009 | 3.13 | `if` or `match` used as an expression |
| E2010 | 3.14 | `ref` or `mut` in the wrong place |
| E3001 | 4.5 | Undefined name |
| E3002 | 2.6, 4.2, 4.4, 5.2, 5.13 | Redeclared name |
| E3003 | 4.1 | Bad function, variable, parameter, field, constant, payload or arena name |
| E3004 | 4.1 | Bad type or case name |
| E3005 | 4.6 | Name used in the wrong role |
| E3006 | 4.7 | Missing or wrong `main` |
| E3007 | 4.8 | Bad or repeated name in C |
| E4001 | 5.13–5.15, 6.1, 6.2, 6.4, 6.12, 6.15, 6.16, 6.19, 7.1, 7.2, 7.3, 7.6, 7.8, 7.9, 10.2, 10.8 | Type mismatch |
| E4002 | 6.3, 6.4 | Operator not defined for the type |
| E4003 | 7.5 | Condition is not `bool` |
| E4004 | 6.3 | Literal out of range for its type |
| E4005 | 5.13, 5.17, 6.11, 7.10 | Unknown field or case |
| E4006 | 6.12 | Indexing a type that has no elements, or a non-integer index |
| E4007 | 5.13–5.15, 6.14, 6.19, 7.10, 10.2 | Wrong number of arguments, or a payload missing or not wanted |
| E4008 | 6.15 | Struct literal fields missing, extra, duplicated or out of order |
| E4009 | 5.14, 6.16, 7.1, 7.2, 10.2 | Type cannot be determined |
| E4010 | 5.3 | Bad array length |
| E4011 | 5.4 | Recursive struct or union |
| E4012 | 5.6, 6.20, 10.10 | Type larger than 16 MiB, or more than 1,000 types deep |
| E4013 | 5.2, 5.13 | Struct with no fields, or union with no cases |
| E4014 | 5.15, 6.14 | Invalid conversion |
| E4015 | 6.6, 10.2 | Shift amount is not unsigned |
| E4016 | 7.8 | `return` with or without a value in the wrong function |
| E4017 | 7.4 | Value discarded, or no-value call used as a value |
| E4018 | 6.16 | Array literal length mismatch |
| E4019 | 11.5 | Function frame cost exceeds the stack budget |
| E4020 | 5.10, 5.14, 6.16 | Type not allowed in this position |
| E4021 | 6.20 | `mut` missing before an argument, or not wanted there |
| E4022 | 7.1 | Slice, list, string, pool or pool struct declared without an initializer |
| E4023 | 7.10 | `match` on a type without cases |
| E4024 | 7.10 | Pattern that does not belong to the type |
| E4025 | 7.10 | Second arm for a case |
| E4026 | 7.10 | Case without an arm |
| E4027 | 7.11 | `?` on a type without it |
| E4028 | 7.11 | `?` that does not fit the result type of the function |
| E4029 | 6.11 | The rows of a pool used other than by index, length or as an argument |
| E4030 | 6.15 | Literal of a pool struct other than as a whole initializer |
| E5001 | 8.1 | Possibly uninitialized read |
| E5002 | 8.4 | `let` possibly assigned twice |
| E5003 | 6.20, 7.3, 8.3 | Assignment to something immutable, or passing it as `mut` |
| E5004 | 8.2 | Partial initialization |
| E5005 | 8.5 | Missing return |
| E5006 | 8.6 | Unreachable statement |
| E5007 | 7.7 | `break` or `continue` outside a loop |
| E5008 | 3.7, 3.14 | Invalid assignment target or `mut` argument |
| E5009 | 8.7 | A place passed as `mut` is used elsewhere in the statement |
| E5010 | 7.12 | `?` in the call of a `defer` |
| E6001 | 9.3 | Implicit copy of an explicit-copy type |
| E6002 | 9.4 | Unnecessary `copy` |
| E6003 | 9.6 | Copy of a slice, list, string, arena, pool or pool struct |
| E7001 | 5.3, 6.9 | Constant evaluation stops |
| E7002 | 5.3, 5.12, 5.16, 6.9, 6.10, 7.11 | Global constant without an initializer, or not a constant expression |
| E7003 | 6.10 | Cycle among global constants |
| E9001 | 12.6, 16.3 | Implementation limit exceeded |

**13.5** Required help texts. The wording may differ; the meaning may not.
Only the triggers listed need a help line. When two rows match, the more
specific one is used (`a.len()` gets its own row, not the method-syntax
row).

| Trigger | Code | Help |
| --- | --- | --- |
| `x.f(...)` | E2002 | There is no method syntax. Write `f(x, ...)`. |
| `a.len()` | E2002 | `len` is not a function. Write `a.len`. |
| `&&`, `\|\|`, `!` | E1003 | Write `and`, `or`, `not`. |
| `++`, `--` | E1003 | Write `x += 1` or `x -= 1`. |
| `:=` | E1003 | Write `let x = ...` or `var x = ...`. |
| `..=` | E1003 | Ranges exclude the end. Write the end one higher, `a..(b + 1)`, or use a condition `for` if `b + 1` can overflow. |
| `?.` | E1003 | Give the value a name first: `let x = a?`, then `x.f`. Before the `..` of a range, write a space: `a? ..n`. |
| `??` | E1003 | There is no operator for a default. Write a `match` with an arm for `None`. |
| An operand right after `?` (`c ? a : b`) | E2001 | There is no ternary operator. Use `select(c, a, b)` or `if`. |
| A case without an arm | E4026 | Write an arm for each case that is missing: they are named in the order of the declaration, `None` before `Some` and `Ok` before `Err`. |
| `?` in a function whose result does not fit | E4028 | Give the function a result that fits, make a `Result` of an `Option` with `ok_or`, or write a `match`. |
| A pattern without the name of its union | E4024 | Write the case as its value is written: `Shape.Circle(r) {`. |
| `type` without `distinct` | E2001 | Write `type Name = distinct T`. There are no second names for a type. |
| `extern` without a string | E2001 | Write the name in C first: `extern "InitWindow" fn init_window()`. |
| `else` where an arm is expected | E2001 | `match` has no arm for all other cases. Write an arm for each case. |
| `&` where an operand is expected (`f(&x)`, `f(&mut x)`) | E1003 | There is no address operator. Write `f(x)`, or `f(mut x)` if the parameter is `mut`. |
| A `str` as the argument of `is_utf8` or the second argument of `copy_string` (`is_utf8(s)`) | E4001 | A string is always valid UTF-8. These take a slice, list or array of `u8`. |
| `'` | E1003 | Write a string as `"..."`. There are no character literals. |
| A `\` that starts no escape | E1008 | The escapes are `\n`, `\t`, `\\`, `\"` and `\u{...}`. Write `\\` for a backslash. |
| `;` | E1005 | Remove `;`. A newline ends a statement. A counting loop is `for i in a..b {`. |
| `/*` | E1006 | There are no block comments. Start each line with `//`. |
| `while`, `loop`, `do` | E1004 | Write `for cond {` or `for {`. |
| `let mut` | E2010 | Write `var x = ...` or `var x: T` for a variable that changes. |
| `ref` before an argument (`f(ref x)`) | E2010 | An argument for a `ref` parameter has no mark. Write `f(x)`. |
| `ref` or `mut` before the name of a parameter (`fn f(mut p: T)`), not of an external function | E2010 | Write the mode before the type: `p: ref T` or `p: mut T`. (The suggestion keeps the mode that was written.) |
| `ref` or `mut` in the parameters of an external function | E2010 | A C function takes only values. Write the parameter without `ref` or `mut`. |
| `ref` or `mut` elsewhere | E2010 | `ref` and `mut` stand before the type of a parameter, and `mut` before an argument. |
| `List`, `Option`, `Result`, `Pool` or `Handle` without `[` in a type (`List<T>`, `List`) | E2001 | Write the types in square brackets: `List[T]`, `Option[T]`, `Result[T, E]`, `Pool[T]` or `Handle[T]`. |
| `arena name {` | E2001 | Write the capacity in bytes: `arena name(65536) {`. |
| `const`, `static` | E1004 | Write a top-level `let`. |
| `fn f(): T` | E2001 | Write the result type after `->`: `fn f() -> T`. |
| `,` after a struct field declaration | E2006 | Put each field on its own line, without `,`. |
| `for x in a` with no `..` | E2001 | Loop over indices: `for i in 0..a.len {`. |
| `else` on a new line, or `{` or `if` on a new line after `else` | E2003 | Write `} else {` or `} else if c {` on one line. |
| `if x { return }` | E2006 | Put each statement on its own line. |
| `{` on its own line | E2006 | Put `{` at the end of the previous line. |
| A statement or top-level declaration starting with an operator token or `.` (3.11 case 1) | E2007 | Break the line after the operator, not before it. |
| A line that starts with `?`, also inside `( )` or `[ ]` (this row before the next ones) | E2007 | Put `?` on the same line as the operand it belongs to. |
| An `NL` inside `( )`, `[ ]` or a struct literal's `{ }` (3.11 case 2), or a multi-line list that breaks 3.11 case 3 | E2007 | In a list over several lines, put `,` after every element and make the closing bracket the first token on its line. Write an empty list on one line. Inside other parentheses, break the line after an operator. |
| `x` or `a + b` as a statement | E2008 | A value cannot stand alone. To return it, write `return x`. |
| `if` where an expression is expected (`let x = if c {`, `return if c {`) | E2009 | `if` is a statement. Use `select(c, a, b)`, or assign or return in both branches. |
| `match` where an expression is expected (`let x = match s {`) | E2009 | `match` is a statement. Declare `let x: T` and assign it in every arm, or return in every arm. |
| Bad snake_case name | E3003 | Names other than those of types and cases are snake_case. Write `update_particles`. (The suggestion is the name converted to snake_case, below.) |
| Bad type or case name | E3004 | Names of types and cases are PascalCase. Write `ParticleSet`. (The suggestion is the name converted to PascalCase, below.) |
| Implicit copy | E6001 | Write `copy(x)` to copy it. |
| A slice, list or string copied | E6003 | It cannot be copied. Pass it to a function, with two indices for a part of it. |
| An arena copied | E6003 | An arena cannot be copied. Pass it to a function with `mut`: `f(mut a)`. |
| A pool copied | E6003 | A pool cannot be copied. Pass it to a function with `ref` or `mut`, and copy one element with `get(pool, h)`. |
| A pool struct copied | E6003 | A struct that holds a pool cannot be copied. Pass it to a function with `ref` or `mut`; copy a value field, or an element of one of its pools with `get(s.pool, h)`. |
| `..` inside an index (`a[1..3]`) | E2001 | There are no parts of a slice. Pass the whole and two indices: `f(a, 1, 3)`. |
| A type in an external function that is not primitive (this row before the next ones) | E4020 | A C function takes and returns only numbers and `bool`. |
| A parameter of a view type without a mode | E4020 | Write `ref` or `mut` before the type: `p: ref []T`. (For `str` only `ref`.) |
| A parameter of a managed type without a mode | E4020 | Write `ref` or `mut` before the type: `p: mut Pool[T]`. |
| A view type as the result of a function | E4020 | Let the caller allocate, and write the elements through a `mut` parameter. |
| A managed type as the result of a function | E4020 | Make the pool or the struct that holds it in the caller, and pass it as `mut`. |
| `mut` missing before an argument | E4021 | The function changes this argument. Write `mut x`. |
| `mut` before an argument for a parameter that is not `mut` | E4021 | The function does not change this argument. Write it without `mut`. |
| A `mut` argument that overlaps another place | E5009 | Nothing else in the statement may use what is passed as `mut`. Bind the value with `let` first, or pass the whole and the indices: `f(mut a, i, j)`. |
| A slice or list declared without an initializer | E4022 | Write the allocation in the declaration: `var x: []T = alloc_zeroed(mut a, n)`. (For a list, `var x: List[T] = alloc_list(mut a, n)`.) |
| A `str` declared without an initializer | E4022 | Write the string in the declaration: `let x = "..."`. |
| An integer literal that is E4001 because it has to take `f32`, `f64` or a distinct type of one (6.1), such as `let x: f32 = 1` or the `1` in `let x = 1 + 2.0` | E4001 | Write `1.0` for a float or a distinct type of one. (The suggestion is a decimal float literal with the literal's mathematical value: `16.0` for `0x10`.) |

E3003 and E3004 convert the name in words, split at each `_`, after a
lower-case letter or digit followed by an upper-case one, and before the
last of two or more upper-case letters followed by a lower-case one; empty
words are dropped. snake_case joins the words in lower case with `_`;
PascalCase capitalizes each word and lowers the rest. So `HTTPServer2` →
`http_server2`, `particle_2d` → `Particle2d`, and `Kind_of__X` →
`kind_of_x` (E3003) or `KindOfX` (E3004). A result that is not a valid name of the kind (4.1), or is a
keyword, reserved or predeclared (2.4–2.6), gives no suggestion.
