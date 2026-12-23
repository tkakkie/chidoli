# Syntax of v0.0.6: scope and alternatives

This page belongs to [`syntax-v0.0.6.md`](syntax-v0.0.6.md). It says how far
the rules behind the forms reach, so that the specification can be written.

## Resources

The checks need no annotation beyond `move` and no flag at run time:

- **Owners.** Variables, payloads of `match`, and `move` parameters own a
  resource. The rules below are about owners. A `ref` or `mut` parameter is
  never moved or assigned.
- **State.** At each point of a function, an owner has its resource or has
  none. Where paths meet, the state must be the same on each. So a resource
  that is ended in one branch of an `if` is ended in the other too.
- **One value.** A variable of a resource type gets its value where it is
  declared and is never assigned: `var f: File` alone is an error, so no loop
  can overwrite one.
- **Leaving.** Where a block is left, by its end, `return`, `?`, `break` or
  `continue`, no owner of the blocks that are left still has a resource, unless
  a `defer` in one of them ends it. A `?` after an open file without a `defer`
  is therefore an error.
- **Inside a statement.** Once a statement has moved a resource or got one from
  a call, no `?` follows in it, except the one that takes this very resource
  apart: `f(open_file(a)?, open_file(b)?)` is an error, since the second `?`
  would lose the first file. Give the first one a name, with a `defer`. No
  variable is moved on the right of `and` or `or`, which may not run.
- **Results.** A resource that a call returns is moved on at once: into a
  variable, a `move` parameter, `return`, `Some( )` or `Ok( )`, or it is taken
  apart by `match`, `ok_or` or `?`, whose payload follows the same rule. It is
  never lent: `inspect(open_file(path)?)` with a `ref` parameter is an error,
  since nobody would end it. Only a variable, a payload or a parameter is lent.
- **Loops.** The body and the condition of a loop do not end a resource of a
  variable declared outside it, except on a path that leaves the loop.
- **`defer`.** From a `defer` that names a resource to the end of its block, no
  other statement moves it, another `defer` included. So a call that is
  deferred earlier, and runs later, never sees a resource that was already
  ended.
- **Exclusivity.** A `move` counts as a `mut` in the rules for one statement
  (8.7 of v0.0.5): `f(file, move file)` is an error.
- **`mut`** needs a `var`, as always. The payload of a `match` cannot change,
  so an arm that needs `mut` begins with `var file = move found`.
- **`Option` and `Result`** of a resource are taken apart by their owner, with
  `match`, `ok_or` or `?`. They are passed on with `move` only, not lent. The
  error of a `Result` is always a value type, since `ok_or` drops the one it
  does not need. `select` takes no resource, and nothing compares, prints or
  copies one.
- **Origin.** The C functions that give a resource or take it with `move` stand
  in the module that declares it, so one file shows every way in and out.
- A resource is no value type. So a generic function never takes one, also not
  as `Option[T]` with an `Option[File]`.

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
- The type of what is visible contains no private type, written or not: the
  fields, payloads, parameters, results, and the type of a constant. The body
  of a function and the value of a constant may use private names.
- The file given to the command is not imported by another one.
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
- An argument made only of literals and `None`, also inside `Some( )` or
  `[ ]`, gets its type after the other arguments have settled `T`: with
  `b: u8`, `T` is `u8` in `value_or(Some(1), b)`. A number that nothing else
  settles is an `i64` or an `f64`, as after `let x =`.
- `Map[T, V]` with a type parameter as its key is an error, since not every
  type can be a key. So are `zeroed()` and `alloc_zeroed` for a type that
  contains a `T`, where `alloc_filled` and `None` serve. An external function is
  never generic and names no generic struct.
- **No constraints yet.** `syntax.md` leaves their form to the samples of
  v0.0.6. Without them, a function that sorts or adds is written for one type.

## The map

- It follows the rules of lists: a view, never copied, assigned, returned or
  stored, lent as `ref Map[K, V]` or `mut Map[K, V]`.
- `m.keys` and `m.values` follow the rules of `p.rows` of a pool: they are read
  by index and `.len`, or passed whole for the length of a call, `m.values`
  also as `mut []V`. No variable ever holds them.
- A range `for` whose end reads `m.keys.len` or `m.values.len` holds the rows
  of `m`: in its body `put`, `remove` and `clear` on `m`, and passing `m` as
  `mut`, are errors (as E5011 for pools). A `put` under a known key would be
  harmless, but the compiler cannot tell; `mut m.values` is allowed.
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
| `move file` at the call | Nothing at the call | After the line the variable is gone. A reader should see that where it happens, as `mut` shows a change |
| A forgotten end is an error | An end added by the compiler | A call that the code does not show, at a place that is easy to miss |
| A resource comes only from C | A resource with fields, built in Chidoli | It would need a second way to end one; nothing needs it yet |
| `Option[File]` for a null pointer | A stop on null | A missing file is a normal event (D7) |
| `put` | `set` for maps too | It would mean something else than for pools |
| The C of the program has the types of the header (#679) | Its own types, relying on equal layouts | C11 leaves such calls undefined, and no C compiler promises them. Converting at each call would copy whole slices |
