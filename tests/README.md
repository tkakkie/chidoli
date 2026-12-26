# Conformance tests

Pass/fail tests written from the specification only. Each test refers to a
rule number and checks the expected error code, exit code or output. The
format is defined by section 15 of the specification. There are two versions in
this tree:

- `tests/v0.0.7/`: the conformance suite for v0.0.7 (frozen, still used by the
  compiler).
- `tests/v0.1.0/`: the conformance suite for v0.1.0 (current), carried over from
  v0.0.7; tests of the new rules follow.

A suite is removed once a later version replaces it and nothing lists it; git
history keeps the older suites.

When the suite of a new version is added beside an older one:

- A program of the older suite whose expected result the new version changes
  leaves `compiler/conformance.txt` when the compiler follows the new rule; the
  formatter tests then leave it out too.
- When a program of the older suite has an identical twin in the current version
  that is also run, the corpus suites run it once unless the checks depend on
  the version (external-function records, or version-specific help or copy-size
  rules); otherwise the implementations take no version flag and behave the
  same. `-run` for such a program needs its path in the current version.
- The compiler accepts only records of its own version (18.2), and the runner has
  the interpreter replay what the compiler wrote. So while two versions stand
  side by side, `interp` accepts only records of the current version (`v0.1.0`),
  and the runner uses `interp-records` (taking the record version as its first
  argument, e.g. `interp-records v0.0.7`) to replay records of the older version.

## Running

Every program that the tests start, the compiler above all, gets an `XDG_CACHE_HOME`
of its own: a temporary directory made for the test run and removed after it. So
stored build results (rule 12.9) never come from or go into the user's own
directory, and builds reuse only what this run stored. Tests that need a fresh
build say `--no-cache` themselves.

- `go test ./tests/...` runs format checks (also of the pairs of files in
  `tests/v0.0.7/16/` and `tests/v0.1.0/16/`), runner unit
  tests, and every test listed in each implementation's `conformance.txt`. This
  includes the generated rule 5.6 type depth limit tests in `limits_test.go`,
  which run when at least one test of a `05/` section is listed. It
  includes the generated rule 12.6 limit tests in `limits_test.go` when at
  least one test of a `12/` section is listed, the `chidoli
  check` limit tests in `limits_test.go` when such a test and `check` are both
  listed, the limit of columns (12.6) in `limits_columns_test.go` when tests of
  a `12/` and a `21/` section and `check` are listed (some of its cases also need a
  `22/` or a `16/` section), the `chidoli check` tests in `check_test.go` when
  `compiler/conformance.txt` lists `check`, and the `chidoli fmt` /
  `fmt --check` tests in `fmt_test.go` for each version whose `<version>/16/`
  is listed in `compiler/conformance.txt`. The tests of records in `replay_test.go`
  (rule 15.8) always run on the interpreter, and on the compiler when at least one
  test of a `18/` section is listed. The `chidoli check --layout` tests in
  `layout_list_test.go` (rule 12.11) always run for structs, unions and pool
  structs, while `TestCompilerLayoutListColumns` (column arrays) runs when
  `compiler/conformance.txt` lists tests of a `21/` and a `22/` section (some of its cases use vectors), and
  `TestCompilerLayoutListVectors` (vectors) when it lists a test of a
  `22/` section; both also run under `CHIDOLI_ALL=1`.
  `TestGameSample` (`game_test.go`) checks the v0.1.0 game sample (Appendices H
  and I): header, C11/C23, `--sanitize`, replay, `@noalloc`, no screen, and the pictures;
  it runs when a test of a `27/` section is listed, or under `CHIDOLI_ALL=1`.
- `CHIDOLI_ALL=1 go test ./tests/...` also runs unlisted conformance tests, the
  generated rule 5.6 and 12.6 limit tests, the `chidoli check` tests, the tests of
  records on the compiler, and the formatter tests, skipping any unlisted case that
  does not pass yet.
- `CHIDOLI_REQUIRE_ALL=1 go test ./tests/...` fails if any conformance test or
  formatter section of the current version (the last in `suiteVersions`) — or of
  the newest version that has a listed test, while the compiler still implements
  an older version — is missing from `compiler/conformance.txt`; once the list
  names tests of the current version, tests of older versions are no longer
  required of it (without this variable, missing compiler entries are printed
  without failing, which requires `-v` to see on a passing run:
  `go test -v ./tests/...`). Run and stop tests missing from
  `interp/conformance.txt` always fail.
- `go test -short ./tests/...` skips the generated rule 5.6 and 12.6 limit tests, the
  random differential tests, and the interpreter stop-share check.
- `CHIDOLI_SANITIZE=1 go test ./tests/...` builds every compiler run and stop
  test (and the random differential tests) with `--sanitize` (rule 14.10), using
  a longer per-process timeout.
- `CHIDOLI_SANITIZE=address go test ./tests/...` emits C with
  `chidoli build --emit-c` and compiles it with `$CC` (default `clang`), the
  rule 14.9 flags, and `-fsanitize=address` (rules
  14.7 and 14.10), skipping `R0401` stop tests per rule 14.7 and running with
  `ASAN_OPTIONS=detect_leaks=0`. Any AddressSanitizer report fails the test.
  `build` has no `--record`, so nothing is recorded or replayed in this mode.
- Values of `CHIDOLI_SANITIZE` other than empty, `0`, `1`, or `address` fail
  the test. Set `CC` to choose the C compiler (rule 14.9).

## External functions and records

A run or stop test that declares external functions is run as rule 15.3
says (`external_test.go`):

- `TestCompilerConformance` builds and runs it as every other test, records a run with
  `--record`, checks the form and the hash of the record (18.2), and replays it on the
  compiler and on the interpreter. If the record has a `call` line, both also replay it
  cut off before the first one and must stop with R0601 at the same call of that
  function (its name in C compared after escapes, 4.8), where they also stop when that
  line is replaced by one that fits no call, so not at a later call; and the
  interpreter without `--replay` must exit with code 2 after the same output, with one
  line of standard error that has the C name of the function.
  Otherwise the interpreter also runs the test as every other.
- `TestInterpConformance` has no record, so it accepts exit code 2 with such a line and
  the start of the expected output. Whether the interpreter was right to end there is checked
  by `TestCompilerConformance`.

Such a test uses only functions of the C library that macOS and Linux both have with
exactly the declared types, that return, and that give the same result everywhere.

`replay_test.go` has the tests of rule 15.8. Its programs stand next to the records that
18.2 gives for them: `TestCompilerRecord` checks that the compiler writes exactly these,
and that the compiler and the interpreter replay what it wrote, and `TestCompilerReplay`
and `TestInterpReplay` replay them unchanged, changed, and in forms that 18.4 refuses.
For the limits of the integer types and `bool`, which no single function of the C library
takes and gives with exactly the types of 10.9 on all platforms of 1.3, the program
`flip` calls the functions of `testdata/replay_flip.c`, which `TestCompilerRecord` gives
with `--link`.

## Random differential tests

`TestRandomDifferential` generates deterministic, valid, terminating
programs (half of them with the strings, borrows, arenas, slices and lists of v0.0.2
in `random_views_test.go`; the rest with random structs, arrays, globals, functions,
nested statements and precedence-mixed expression trees, or a full-construct
skeleton), builds each with `chidoli build --virtual-clock`
(plus `--sanitize` when `CHIDOLI_SANITIZE=1`, or `--emit-c` + `-fsanitize=address`
when `CHIDOLI_SANITIZE=address`), runs the binary and `interp --virtual-clock`
on the same relative file name, and compares exit code, standard output, and
the first line of standard error (rule 12.5).
Both generators take the type rules from `random_types_test.go`: one
Go type for a generated type, its name, sameness (5.8) and whether a place of it
needs `copy` (5.7, 9.3). A rule given a kind it does not handle panics.

Each index also gets a program of `random_checks_test.go` (subtest
`checks_<index>`, rule 15.7): indices, ranges, divisors and shift amounts on
both sides of each item of rule 12.10, in `main`, a function, an inner loop and
a `defer`, so that a check the compiler leaves out wrongly changes the result.
Program `i` ends with the `i`-th required case that must stop, each group of
them in every context, so a run has at least as many of these programs as
required cases (`len(checksStops)`), whatever `CHIDOLI_RANDOM_COUNT` says.
`TestChecksGeneratorModel` fails if the default run misses a required case or
context, and, with the interpreter alone, checks that every program stops as
its model says, in its last probe.

`TestRandomLayout` runs `chidoli check --layout` on the programs with random
structs and compares its lines (12.11) with the generator's own types; it
follows the same three variables and is left out with `-short`.

Every fourth index (and any single index given with `CHIDOLI_RANDOM_ONLY`) also
gets a two-module program of `random_modules_test.go` (subtest `mod_<index>`).
Each program has `main.chi` and one imported module, with `pub` and private
declarations, same-name declarations across both files, and C-name collision
pairs (`a.b` beside `a_b` and `a.c` beside `a_c`); many programs also declare
generic structs, unions or functions with the same name in both files, or
`a.gf_0` beside `a_gf_0`.
Types reach depth 3 over integers, floats, `bool`, distinct types, structs,
unions, arrays, `Option`, `Result`, and 3 to 5 random generic structs and
unions.
3 to 8 random generic functions are called with multiple type-argument lists:
the module's generic functions from both files, and `main`'s generic functions
from `main` only.
Arrays, slices and column arrays hold a module generic struct; pools hold a
module generic struct or generic union; and when `main` declares a generic
struct or union with the same name as one in the module, two `List` values hold
each of those two types.
Each program also runs 1 to 3 `Map[K, V]` instances with integer or distinct
keys (boundary and random values) over 20 to 150 modeled operations, plus an
exact-size arena for the first map; deterministic index-chosen programs end
with a stop in either file (including an arena one byte too small for
`alloc_map`, `R0503`).
`TestRandomModulesDeterminism` and `TestRandomModulesGeneratorProperties` check
determinism, generic value flow out of bodies, type-argument variety and depth,
name collisions, map transitions, `chidoli check`, `chidoli fmt --check`, and
exact stop codes and files.

`TestRandomResources` (`random_resources_test.go`) generates deterministic
programs with resources, moves, `defer`, loops, early exits (`?` and `return`),
stops while resources are open, and external C functions taking pointers,
slices, structs, vectors and resources, together with mutated rejected programs
checking resource error codes and help lines. Each accepted program runs with
`--record` and `--link`, its `call` lines are compared with the model, and both
the compiler and the interpreter replay the record; every second program also
runs with plain `chidoli run --link`, and under `CHIDOLI_SANITIZE=address`
every program runs only as an AddressSanitizer binary built with `--emit-c` and
the C helper. `TestRandomResourcesGenerator` checks that every form appears in
20 programs across 200 seeds. `TestRandomResources` follows the same three
variables below, is skipped with `-short`, and caps its count with
`max(min(count, 20), count/20)` (so 200 gives 20 and 1000 gives 50).

- `CHIDOLI_RANDOM_SEED`: non-negative integer seed (default `1`).
- `CHIDOLI_RANDOM_COUNT`: number of programs to run, at least `1` (default `20`).
- `CHIDOLI_RANDOM_ONLY`: non-negative index to repeat a single program.

Invalid values for any of these variables fail the test.
