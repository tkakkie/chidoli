# Additions planned for v0.0.3

Five additions that the [roadmap](roadmap.md) did not have; addition 3 waits for a sample. The maintainer
approved their direction on 2026-12-16, with the conditions below. "Approved"
lists those conditions; "Open" lists what the specification of v0.0.3 (for 3, a later one) has to
settle and is not decided. Messages and file names in the examples are
provisional.

| Addition | What gets better | New syntax |
| --- | --- | --- |
| 1. Record and replay inputs | One file reproduces a fault | No, only options of commands |
| 2. List the checks that remain | The cause of slow code can be seen | No |
| 3. Checked index types | Indices cannot be mixed up, and fewer bounds checks remain | Yes; waits for a sample (#276) |
| 4. Report independent errors together | Fewer rounds of fixing and checking | No |
| 5. Reuse build results | A build without changes ends at once | No, only options of commands |

1 to 3 serve reproducibility, safety and speed; 4 and 5 serve the speed of
development by agents. They are implemented in the order **4, 5, 2, 1**:
the errors first, because they help as soon as agents write the samples of
v0.0.3.

## 1. Record and replay inputs

In v0.0.2, what can make the same program give another result is the clock,
and `--virtual-clock` fixes it. Once a program calls C functions, values such
as key presses and random numbers also come from outside.

```text
chidoli run game.chi --record bug.rec    # saves the values from outside, in order
chidoli run game.chi --replay bug.rec    # runs again with the saved values
```

**Approved**

- A replay calls no external function, so it draws nothing either. It returns
  the recorded values.
- A replay compares the function's name, its arguments and the order of calls
  with the record, and stops at the place of the first difference. A record
  not used up at the end is an error too.
- The record holds what identifies its program.
- Record files need not work with another version of Chidoli.
- The specification settles the side effects of external functions and what
  "the same standard output" means.

**Design**

- The record has one entry for each call of `clock_ns()` or of an external
  function, in order: the function's name, its arguments and its result, if it
  has one. The external functions of v0.0.3 take and
  return only value types, so an entry is a list of values.

**Done when** a recorded run that ends normally or with a stop of Chidoli and
its replay agree in the output of `print`, the exit code, and the code and
place of the stop, and the interpreter can replay the same record, so that
programs with external functions are compared as strictly as D23 asks for the others.
Stops that depend on the machine (103 and 104) are not part of this
comparison.

**Open**

- Which effects of an external function a recording supports. One that ends
  the process, or that changes something a later call depends on, cannot be
  reproduced from its result alone.
- How arguments are compared, not-a-number and negative zero included.
- What an external function itself writes to standard output does not appear
  in a replay. Proposal: only the output of Chidoli's own `print` has to
  agree.
- How the record stays usable up to a stop, which reproducing a fault needs.
- What identifies the program, and what happens when an old record is
  replayed with a corrected program.
- Whether functions that write through pointers (v0.0.6) also record what
  they wrote. This is decided with v0.0.6.

## 2. List the checks that remain

D20 keeps every check and asks for more places proven free of them, but
nothing shows where checks remain. With `--checks`, `chidoli check` lists
them in the form it already uses for copies:

```text
b.chi:11:17: bounds check
b.chi:11:11: overflow check
b.chi:13:13: copy of 32 bytes
```

Chidoli itself also proves simple cases and leaves their check out of both
the list and the C:

- a constant index inside a fixed-size array;
- the counter of `for i in 0..N` as the index of a fixed-size array of at
  least `N` elements;
- the counter of `for i in 0..a.len` as the index of `a`, while nothing in the
  loop changes the length of `a`.

**Approved**

- The list appears only with `check --checks`.
- Only checks that Chidoli proves unnecessary are left out.
- What the C compiler optimizes away is something else. The list shows the
  checks that Chidoli wrote into the C, not those left in the machine code,
  and its description says so.
- The effect is measured with the benchmarks.

**Done when** the list agrees with the checks in the generated C, random
programs give the same results with and without the proofs, and
`bench/runtime` has measured both. The version without the proofs is built by
a switch that only the tests and benchmarks can reach.

**Open:** what counts as one check. Proposal: one place in the source that can
stop for one reason, however many tests the C has for it; and which stops
besides bounds and overflow are listed.

The list of overflow checks will be long. They, rather than bounds checks,
are probably what makes integer-heavy code miss its goal (#112), so this
addition may only find the cause.

## 3. Checked index types

Not in v0.0.3 (#274) nor v0.0.4 (#276), whose sample relates elements
through handles. Reconsidered when a sample passes indices of fixed-size
arrays between functions (next: the SoA of v0.0.5).

An index is an ordinary integer, so the index of an enemy can read the array
of bullets, and each use of an index is checked again. A `distinct` type with a
range, and an array that takes only that type, solve both:

```text
type EnemyIndex = distinct i64 in 0..1000
type BulletIndex = distinct i64 in 0..5000

var enemies: [EnemyIndex]Enemy = zeroed()

let n = 5
let e = EnemyIndex(n)     // checked once here; stops when out of range
let b = BulletIndex(n)
enemies[e].hp -= 10       // needs no bounds check
enemies[b].hp -= 10       // compile error: b is a BulletIndex
```

**Approved**

- `distinct i64 in 0..1000` and `[EnemyIndex]Enemy` are approved
  provisionally. **The final syntax needs the maintainer's confirmation**,
  after the code shapes of a sample are counted (D14).
- Ordinary arrays such as `[1000]Enemy` stay.
- An array with an index type does not take an ordinary `i64` as its index.
- Whether `for e in EnemyIndex` exists is decided after the sample.
- Every way in which a value can be made guarantees its range.

**Design**

- A range is `0..N` with a positive constant `N` and holds the values from 0 to
  `N - 1`, so the value made by `zeroed()` is always valid. `[Index]T` has `N`
  elements.
- Only fixed-size arrays take index types. A `List` can get shorter, so an
  index checked earlier could be out of range later.
- Arithmetic is done in `i64`, with conversions that are written out (D24):
  `EnemyIndex(i64(e) + 1)` checks the result again.

**Done when** mixing two index types is a compile error, and no bounds check
is generated where an index type is used, as the list of addition 2 shows.

**Open**

- Whether a tagged union whose tags carry no values can be an index too, as in
  `[Direction]f32`: which tag is the zero value, and which element each tag
  means.
- The complete list of ways to make a value, each with a check or a compile
  error. Known so far: the conversion, literals, `zeroed()`, `filled(...)`, fields of
  structs, elements of arrays and lists, arguments and results, iteration,
  results of external functions, and values from a replay (addition 1).

## 4. Report independent errors together

Through v0.0.2 the compiler reports exactly one error (specification, 13.1
and 13.3). Three independent mistakes take an agent three rounds, and a round
of the agent takes far longer than `check` does.

```text
error[E3001] game.chi:12:9: unknown name `plyer`
error[E4001] game.chi:40:17: expected `i64`, found `f32`
error[E6001] game.chi:77:12: implicit copy
```

**Approved**

- The rule of one error (13.1 and 13.3) changes. At most 20 errors are
  reported.
- Errors in tokens and syntax stay at one, because what follows them is easily
  misread.
- The same input always gives the same reports in the same order.
- No error is reported that only follows from another one, also not across
  declarations or functions.

**Design**

- At most one error is reported for each function, and one for each
  declaration outside functions.
- The reports are in the order of the source.
- As in 13.3, an error of an earlier phase keeps the initialization checks
  from running, in the whole program.
- The rule of 13.3 that a part touched by an error is "unknown" and gives no
  errors of its own is the base for leaving out errors that only follow.

**Done when** a program of up to 20 functions, each with one independent error
of phase 4 or 5 of 13.3, gets all of them reported at
once, and the same holds for initialization errors alone; correcting one of
them changes no other report; and a program with one error gets the same
output as before.

**Open**

- How "unknown" crosses declarations: when the declaration of a struct has an
  error, a function that uses the struct reports nothing that comes from it.
- Whether the output says that the limit cut it off.
- How a conformance test writes down several expected errors.

## 5. Reuse build results

Almost all of the time of `chidoli build` is spent in the C compiler, with or
without optimization, so builds get faster only by calling it less often.
When the same thing was built before, `build` and `run` use the result.

**Approved**

- It is on without any option, and an option turns it off.
- What counts as the same also considers the target, external dependencies,
  the linker and the environment that affects a build, besides the generated
  C, the C compiler and its version, the options, the operating system and
  the version of Chidoli.
- The safety checks guarantee the same as without it.
- Performance is measured without it, the build times of D26 included;
  otherwise slower C would go unnoticed. Only the target below is measured
  with it.

**Design**

- Results are kept in the user's cache directory, up to a total size; the
  oldest go first. A damaged one is not used, and the program is built again.
- Any change of the generated C builds the whole program again. Building only
  what changed comes with the modules of v0.0.6.

**Done when** a second build of the 10,000-line program of `bench/compiletime`,
seen to reuse the first, takes at most 100 ms under the conditions of D26; a
build that reuses a result writes every output the command asks for, the file
of `--emit-c` included, and the program behaves like a newly built one; and
two builds at the same time that share a stored result but not an output both
succeed. Rule 12.2 governs shared outputs.

**Open**

- The complete list of what counts as the same: headers, the SDK, the content
  of linked libraries, and environment variables such as `CPATH` and
  `SDKROOT`. Proposal: when an influence cannot be determined, build without
  reuse.
- Proposal: Chidoli's own checks run every time, and only the C compiler and
  the linker are skipped. Where a check needs the output of the C compiler,
  as for the use of the stack, only successful results are kept.
- How to keep other users from changing the stored files.

## Considered for later versions

| Idea | When |
| --- | --- |
| A function in which a remaining check is an error | After checked index types (#276); not in v0.0.7 (#818) |
| Resource types for which a forgotten cleanup is an error | v0.0.6, with resource types |
| Building only changed modules, and in parallel | v0.0.6, with modules; that modules do not import each other in a circle is decided before |
| Returning to the last good state after a stop | After v0.1.0 (D7) |
| Reusing test results | With a `test` command |
| A lighter C compiler during development | Needs a study first: the use of the stack is read from a report of the present C compilers |
