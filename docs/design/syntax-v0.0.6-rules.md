# Syntax of v0.0.6: scope and alternatives

This page belongs to [`syntax-v0.0.6.md`](syntax-v0.0.6.md). It says how far
the rules behind the forms reach, so that the specification can be written.

## Resources

The checks need no annotation beyond `move` and no flag at run time:

- **State.** At each point of a function, a variable of a resource type has a
  value or has none. Where paths meet, the state must be the same on each. So a
  resource that is ended in one branch of an `if` is ended in the other too.
- **Leaving.** Where a block is left, by its end, `return`, `?`, `break` or
  `continue`, no variable of the blocks that are left still has a resource,
  unless a `defer` in one of them ends it. A `?` after an open file without a
  `defer` is therefore an error.
- **Loops.** The body of a loop does not end a resource of a variable declared
  outside it, except on a path that leaves the loop.
- **`defer`.** From a `defer` that names a resource to the end of its block, no
  other statement moves it. So a call that is deferred earlier, and runs later,
  never sees a resource that was already ended.
- **No second value.** A variable that has or had a resource is never assigned
  again.
- **`mut`** needs a `var`, as always. The payload of a `match` cannot change,
  so an arm that needs `mut` begins with `var file = move found`.
- **`Option` and `Result`** of a resource are resources themselves. `match
  move`, `ok_or(move x, e)`, and `?` after a call take them apart.
- **Origin.** The C functions that give a resource or take it with `move` stand
  in the module that declares it, so one file shows every way in and out.
- A type argument is never a resource, and a resource is no value type.

With them comes a fourth kind of type beside those of `safety.md`: never copied,
never stored, but returned from functions.

Resources in structs, arrays, lists and pools are left out. Each would need a
rule for a place whose content is gone, or a walk over the elements at the end.
A sample that must keep many of them, such as textures, decides.

D11 asks whether a separate representation of the program is needed before
moves are implemented. That is judged on the specification, before the compiler
starts on resources (#651); the rules above are written so that one walk over
the syntax tree is enough.

## Modules

- Every module that is reached is checked in full, used or not.
- A visible declaration does not name a private type.
- Global constants of other modules can be used in constants; since there is no
  circle of imports, their order is settled.
- The two declarations of one C name in two modules must agree, as in one file.
- The official formatter works on one file; `check`, `build` and `run` take the
  file with `main` and find the others. `--record` covers every module.
- Building only the modules that changed is work on the compiler, measured
  against D26, not a part of the language.

## Generics

- Each use with other types becomes a function of its own in C. What depends on
  the size of a type, such as the limits on types and the cost of a frame, is
  checked for each use; everything else once.
- A chain of uses that needs ever new types is an error.
- An argument that has no type by itself, such as `None` or a literal, gets
  its type after the other arguments have settled `T`. A number that nothing
  else settles is an `i64` or an `f64`, as after `let x =`.
- `Map[T, V]` with a type parameter as its key is an error, since not every
  type can be a key. So are `zeroed()` for a `T` and a `T` given to C.
- **No constraints yet.** `syntax.md` leaves their form to the samples of
  v0.0.6. Without them, a function that sorts or adds is written for one type.

## The map

- It follows the rules of lists: a view, never copied, assigned, returned or
  stored, lent as `ref Map[K, V]` or `mut Map[K, V]`.
- `m.values` can be passed as `mut []V`. `put` and `remove` in a loop over
  `0..m.keys.len` fall under the rule for the rows of a pool (E5011).
- `put` gives the old value where `set` of a pool gives `None` for a stale
  handle and stores nothing. The meanings differ, so the names do.

## C functions

- C may write any bytes through `mut`, and each pattern is a value of a number.
  `bool`, unions, `Option` and handles are not among what C may write.
- What C writes is recorded by `run --record` and given back by `--replay`, as
  results are, so that the compiler and the interpreter stay comparable (D23).
  A resource is a number there.
- The rules for two uses in one statement hold: C never gets two pointers to
  one place of which one is `mut`.

## Not in v0.0.6

- **An alignment chosen by the program.** D30 asks about it again now. Structs
  that C declares in the usual way have the layout of Chidoli's, so C functions
  with pointers do not need it. SIMD (v0.0.7) is the next occasion.
- Structs by value, unions, callbacks and pointers inside structs in C
  functions.
- Subdirectories, packages, and the import of single names.
- Values as type parameters (`[N]T` for every `N`): a slice takes any length.
- Function values, and constraints on type parameters.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `level.load(...)` | `level::load(...)` | A new symbol. It would allow a variable `level` beside the module, but then one name means two things |
| Always with the module | `import level.load`, `import level as l` | Two ways to write one name, and a reader has to look it up |
| `pub` on what is visible | `private` on what is not | What others depend on should be a decision |
| Types are found from the arguments | `retain[Enemy](...)` | A second way to write each call, and `a[i](x)` would look the same |
| The body is checked once | Checked for each use | An error would appear at a use, in code its author may not have written |
| `move file` at the call | Nothing at the call | After the line the variable is gone; that is worth a word, as a change is |
| A forgotten end is an error | An end added by the compiler | A call that the code does not show, at a place that is easy to miss |
| A resource comes only from C | A resource with fields, built in Chidoli | It would need a second way to end one; nothing needs it yet |
| `Option[File]` for a null pointer | A stop on null | A missing file is a normal event (D7) |
| `put` | `set` for maps too | It would mean something else than for pools |
