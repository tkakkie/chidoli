# 26. Resources and moves

**26.1** Declaration. `resource File` declares a **resource**: a type whose values come from C and go back to C (27). A value is one address, of which
a program sees nothing. It has no fields (E4005), no literal, no operators (E4002) and cannot be printed (E4001). The declaration stands at the top level, also with
`pub` (23.5), and its name follows the rules for a struct (4.1, 4.2). `resource` and `move` are keywords (2.4).

A **resource type** is a resource `R`, an `Option[R]` or a `Result[R, E]` with a value type `E`. A resource type is no value type. It may stand only

- after `let` or `var` in a function, and as the result of a function;
- as the type of a parameter with `move`;
- for `R` alone, as the type of a parameter with `ref` or `mut`;
- in external functions, as 27 says.

A parameter of a generic function has no resource type, whatever its mode, and no type argument is one (24).

Anywhere else, in brackets other than those above and without a mode for a parameter too, it is error **E4020**. So is a type after `move` that is no resource type. The size of an
`R` is 8, its alignment 8 and its depth 0; those of the other two follow from 5.5, and the limits of 5.6 hold for them too.

Accepted: `fn load(path: ref str) -> Option[File]`, `fn keep(found: move Option[File])`, `fn size(file: mut File) -> i64`,
`let none: Option[File] = None`.
Rejected (E4020, at `File` unless said otherwise): a struct field `file: File`, `fn f(file: File)`, `[4]File`, `Option[Option[File]]` (at the second `Option`), `Result[i64, File]`,
`Pair[File, i64]`, `fn f(found: ref Option[File])` (at `Option`), `fn f(n: move i64)` (at `i64`).

**26.2** The word `move`. Beside the mode of a parameter, there is `move x`. It gives away the resource of the variable `x`. It stands only as an argument in a call, after the `=` of a
`let` or `var` in a function, after `return` and after `match`. Anywhere else, in parentheses too, a `move` at which E2001 would be reported is error **E2010** instead, as in 3.14. What follows is an expression, as long as the
grammar allows; if it is not an identifier alone, or is `None`, that is error **E5008** at its first token, a syntax error as in 3.14.

- An argument for a `move` parameter is `move x` or an expression that is no place (9.2). The arguments of `Some` and `Ok` and the first
  of `ok_or` may have `move`, though they have no `move` parameter; every other check applies to them, also E4034, E6004 and E6005 below. Any other place without `move` for a `move` parameter, and a `move` for any other argument, is error **E4021**, and then the only one for this argument.
- `move x` has the type of `x`. If that is no resource type, that is error **E4034**, at `x`; if it is unknown (13.3), no error.
- Only an **owner** gives its resource away: a variable, a payload name of a `match` or a `move` parameter that has a resource type. If `x` is a parameter with `ref` or `mut`, that is
  error **E6005**, at `x`.
- A place of a resource type used as a value without `move`, in the positions of 9.3, or as the operand of `copy`, is error **E6004**, at the first token of the place, with the exceptions of 9.6. In 5.14, 6.1, 6.16, 13.3 and 24.4 it counts as E6003 does: the place keeps its type, and E4020 goes before it. That holds in `select` too, where 10.2 has E6003, and in `copy`, instead of E6002. So before
  `?` never stands a variable of a resource type.

Accepted, with `file: File`, `found: Option[File]` and `fn close_file(file: move File)`: `close_file(move file)`, `let other = move file`,
`return Some(move file)`, `let r = ok_or(move found, 1)`, `match move found {`.
Rejected: `close_file(file)` and `print(move n)` (E4021), `close_file(move (file))` (E5008 at `(`), `keep(move None)` (E5008 at `None`), `other = move file` and `(move found)` (E2010), `let m = move n`
with `n: i64` (E4034), `let other = file`, `return file`, `match found {` and `found?` (E6004), `move file` in `fn f(file: ref File)` (E6005).

**26.3** Where a resource goes. A variable of a resource type has an initializer (otherwise **E4022**). A place of a resource type is never assigned, that of a `mut` parameter neither (**E5003**, 7.3). For `mut` it must be a `var` or a `mut` parameter;
a payload and a `move` parameter are neither (E5003), so begin with `var own = move file`.

An expression of a resource type that is no place stands only as the initializer of a `let` or `var`, as an argument that takes `move` (26.2), after `return`, after `match`
or before `?`, possibly in parentheses. As an argument for a parameter `ref R` with the same `R`, it would never be ended: error **E6006**, at its first token. In other places its type does not fit, or
it is a result that is not used (E4017). For `select`, a resource type counts as a view type does (10.2).

`Some`, `Ok` and `ok_or` take a resource `R` where 5.14 speaks of `T`, never an `Option` or a `Result` of one and never as the `E`, also when no type is written (E4020, at `Some` or `ok_or`), and `match` (7.10) and `?` (7.11) take apart a `Result` or an `Option` of one: its owner then
is the payload name, or whatever takes the value of `e?`. `ok_or` drops an error that it does not need; it is a value.

Accepted: `let file = open_file(path)?`, `close_file(ok_or(open_file(path), 1)?)`, `match open_file(path) {`.
Rejected, with `fn size(file: ref File) -> i64`: `let n = size(open_file(path)?)` (E6006 at `open_file`), `open_file(path)` as a statement (E4017),
`var file: File` (E4022 at `file`), `file = open_file(path)?` (E5003 at `file`), `let twice = Some(open_file(path))` (E4020 at `Some`).

**26.4** One statement. The parts of a statement are taken in the order in which they are evaluated.

- After a `move`, or a call of a user or external function whose result has a resource type, no `?` is evaluated in the same statement: error **E5016**, at the `?`. The one exception is
  the resource that this `?` takes apart. For `e?` it is found from `e` on: parentheses are left out, and `Some(x)`, `Ok(x)`, `ok_or(x, y)` and `x?` are replaced
  by `x`, until a call of a user or external function or a `move y` is reached, which is where it comes from. So a `move` or such a call among the arguments of that user or external function, or in the `y` of `ok_or`, is no exception. `Ok(x)?` always has E4009 at the `Ok` (5.14, 7.11); it is named here so that the resource found through `x` gives no E5016 beside it. What else the rule names before this `?` still gives one.
- A `move` in the right operand of `and` or `or` is error **E5017**, at the `move`, since that operand may not run.
- `move x` counts as a `mut` argument in 8.7, wherever it stands: another use of `x` in the statement is **E5009**, at the `move`.

Accepted: `let file = ok_or(open_file(path), LoadError.NotFound)?`, `let file = (open_file(path))?`, `let own = Some(move file)?` (`Some` is left out, so the `move file` is where the resource comes from).
Rejected: `join(open_file(a)?, open_file(b)?)` (E5016 at the second `?`), `ok_or(open_file(a), code()?)?` (at the first `?`), `reopen(move file)?` (E5016; use `match`),
`ok and closed(move file)` (E5017), `rename(file, move file)` (E5009).

**26.5** State. At each point of a function, each owner **has** its resource or has none. A variable has it after its declaration, a payload name at the start of its arm,
and a `move` parameter at the start of the function. After `move x`, `x` has none. This is about the variable alone: one with the value `None` has it too.
Paths are those of section 8, and nothing here is checked in a statement that no path reaches (8.6). Within a statement, the points follow the order of evaluation (6.17, 6.18).

1. A use of an owner that has none, with `move` or without, is error **E5013**, at its name.
2. Where several paths meet, each owner that is visible there must have the same state on all of them, those with an unknown state left out: after an `if` or a `match`; in a `for`, directly before each evaluation of its condition, or with a range or nothing before the block, directly before each run of the block, where the path
   into the loop meets those from the end of its block and from `continue`; and after a `for`, where the paths from its `break`s meet the one on which it ends by itself. Otherwise error
   **E5015**, at that `if`, `match` or `for`. An `if` without `else` has a path from its condition past its block, and an `else if` is an `if` in the `else`. The bounds of a range are evaluated once, before the
   loop, and a loop ends by itself after its condition or its bounds; one with nothing before the block never does.
3. Where a block is left, by its end, `break`, `continue`, `return` or `?`, no owner declared in the blocks that are left has its resource. Otherwise error **E5014**, at that
   `break`, `continue`, `return` or `?`, or at the `}` that ends the block. For `return` and `?` that is all blocks of the function, after the
   returned value is made. A payload belongs to the block of its arm, a `move` parameter to the body of the function.

After an error of 26.5 or 26.6 for an owner, its state is unknown from there on. Where paths meet, it is unknown afterwards if it is so on one of them or if there is an E5015 for it;
a loop, though, is checked once, from the states with which it is entered: they hold at its beginning whatever reaches it from the end of the block or a `continue`, change within the loop as anywhere else, and an E5015 or an unknown state there makes only the state after the loop unknown. An owner with an unknown state has no error of these two rules; the others go on.

So each resource is ended exactly once on each path that leaves the block of its owner. A stop (11) ends none.

Accepted:

```text
resource File

extern "level_open" fn open_file(path: ref str) -> Option[File]

extern "level_close" fn close_file(file: move File)

fn first(a: ref str, b: ref str) -> Option[File] {
    match open_file(a) {
        Some(file) {
            return Some(move file)
        }
        None {}
    }
    return open_file(b)
}

fn main() {
    for i in 0..3 {
        match first("a.txt", "b.txt") {
            Some(file) {
                if i == 1 {
                    close_file(move file)
                    break
                }
                close_file(move file)
            }
            None {}
        }
    }
}
```

Rejected: `fn forget(file: move File) {}` (E5014 at `}`). Rejected, with `let file = open_file(path)?` before it in a function with the result `Option[i64]`:

- `return Some(1)` (E5014 at `return`), and an inner block that declares such a variable and ends without more (E5014 at its `}`);
- `let n = parse(path)?` (E5014 at the `?`);
- `close_file(move file)` twice (E5013 at the second `file`);
- `if n > 0 {` with only `close_file(move file)` in its block (E5015 at `if`);
- `for i in 0..2 {` with the same block (E5015 at `for`).

With `fn closed(file: move File) -> bool` and a `move` parameter `file`: accepted `for closed(move file) {` with only `break` in its block, rejected with only `continue` (E5015 at `for`).
Accepted, too: `if closed(move file) {}`, since the condition runs on both paths.

**26.6** `defer`. The arguments of a `defer` may contain `move x` anywhere, also in calls inside them; since they are evaluated when the block is left (7.12), the move happens then. Where the `defer` stands, each owner that its arguments name, with `move` or without, counts as used for rule 1 of 26.5; where the call runs, nothing is checked again, as in 8.1.
From the `defer` to the end of the block in which it stands, an owner that it moves counts as ended for rule 3 of 26.5, but may still be lent with `ref` and `mut`. On each path from the `defer` that leaves that block it has none after it, before the path meets others; a path that leaves the block before the `defer` changes nothing.

From a `defer` that names an owner in any way to the end of the block in which it stands, a `move` of this owner is error **E5013**, at its name, also in a later `defer`. So a
registered call never meets a resource that is gone: the calls run in the reverse order.

Accepted, with the declarations of 26.5, `extern "level_read" fn read_file(file: mut File, out: mut []u8) -> i64` and `fn parse(n: i64) -> Option[i64]`:

```text
fn load(path: ref str, out: mut []u8) -> Option[i64] {
    var file = open_file(path)?
    defer close_file(move file)
    let count = read_file(mut file, mut out)
    return Some(parse(count)?)
}
```

Rejected, after that `defer`: `close_file(move file)`, `return Some(move file)` in a function with that result, and `defer close_file(move file)` once more (E5013). Rejected with
`fn show(file: ref File)`: `defer show(file)` followed by `defer close_file(move file)` (E5013); the other order is accepted.
Rejected, with a `move` parameter `file`: `close_file(move file)` followed by `defer show(file)` (E5013 at the second `file`), also if a `for {}` after them keeps the block from being left.

With a `move` parameter `file` and `n: i64`, in a `for {`: accepted, `if clock_ns() < n {` with only `continue` in its block, then `defer close_file(move file)` and `break`.
Rejected, the same with `break` for `continue` (E5015 at `for`), since only one of the two `break`s ends `file`.

**26.7** Cost and translation. A resource is a pointer to a struct that is declared and never defined, for its name see 27.5. In 11.3, a parameter with `move` counts with the size of its type, as one without a mode, and is
passed so in the parameter struct of 14.7; `move x` is one expression with the size of `x`. A parameter `ref R` or `mut R` is this pointer itself in the parameter struct, and one with `move` its value; 14.14
is not about them. No address of a variable is needed, since none of a resource type is ever assigned. `Option[R]` and `Result[R, E]` are the structs of 14.3. `move` alone
gives no C, and no flag at run time tells who has a resource.

A `move` is no copy in 12.7, and a resource has no line in `--layout`.

**26.8** Codes and help texts, beside 13.4 and 13.5. In 13.3, E5013, E5014 and E5015 belong to phase 6, the other codes of this table to phase 5, or to phase 4 outside a function. The anchors are in the rules, which go before 13.3; where E4001 or E4023 has the first token of `move x`, it is `x`, as after a `mut`; E4021
is at the first token of the argument, a `move` or `mut` included. In 13.4, E2010, E4021, E5008 and E5009 are also for `move` (26.2, 26.4). A row of the second table goes before those of 13.5.

| Code | Rule | Meaning |
| --- | --- | --- |
| E4034 | 26.2 | `move` before a variable that is no resource |
| E5013 | 26.5, 26.6 | Use of a resource that was given away, or a `move` of one that a `defer` names |
| E5014 | 26.5 | A resource is not ended where its block is left |
| E5015 | 26.5 | A resource is given away on one path and not on another |
| E5016 | 26.4 | `?` after a resource was taken or given in the statement |
| E5017 | 26.4 | `move` on the right of `and` or `or` |
| E6004 | 26.2 | A resource used as a value without `move` |
| E6005 | 26.2 | `move` of a resource that is only lent |
| E6006 | 26.3 | A new resource lent instead of owned |

| Trigger | Code | Help |
| --- | --- | --- |
| No `move`, or a `mut`, before an argument for a `move` parameter | E4021 | The function takes this over. Write `move x`. |
| `move` before an argument that does not take it | E4021 | The function does not take this over. Write `x`, or `mut x` for a `mut` parameter. |
| E5009 at a `move` | E5009 | Nothing else in the statement may use what is given away. Do that in a statement before it. |
| `move` in a place that 26.2 does not name | E2010 | `move x` stands only as an argument, after the `=` of a `let` or `var`, after `return` and after `match`. |
| E5014 | E5014 | End it on this path too, or write `defer` with the call that ends it after the declaration. |
| E5015 | E5015 | End it on every path, or on none. |
| E5016 after a `move` in the statement | E5016 | Write `match` on the result of the call, or put the `?` in a statement of its own. |
| Any other E5016 | E5016 | Give the first resource a name in a statement of its own, with a `defer`. |
| A variable of an `Option` or `Result` before `?` | E6004 | Write `match move x {`, or put the `?` directly after the call. |
| Any other E6004 | E6004 | Write `move x` to give it away. |
| E6005 | E6005 | A parameter with `ref` or `mut` is lent. Take it with `move`. |
| E6006 | E6006 | Give it a name first, so that it can be ended. |
