# Conformance tests

Pass/fail tests written from the specification only. Each test refers to a
rule number and checks the expected error code, exit code or output. The
format is defined by section 15 of the specification. There are two versions in
this tree:

- `tests/v0.0.2/`: the conformance suite for v0.0.2 (frozen while v0.0.3 is
  being built).
- `tests/v0.0.3/`: the conformance suite for v0.0.3, carried over from v0.0.2
  with updates for v0.0.3 rules and the multi-error header format of 15.2 and
  section 17.

## Running

- `go test ./tests/...` runs format checks (also of the pairs of files in
  `tests/v0.0.2/16/` and `tests/v0.0.3/16/`), runner unit tests, and every test
  listed in each implementation's `conformance.txt`. This includes the generated
  rule 5.6 type depth limit tests in `limits_test.go`, which run when at least
  one test of a `05/` section of any version is listed, because the compiler
  keeps that limit from v0.0.2 on. The v0.0.3 ones, for unions, `Option`,
  `Result` and `Some`, run only when every test of `v0.0.3/05/` is listed. It
  includes the generated rule 12.6 limit tests in `limits_test.go` when at
  least one test of a `12/` section of any version is listed, the `chidoli
  check` limit tests in `limits_test.go` when such a test and `check` are both
  listed, the `chidoli check` tests in `check_test.go` when
  `compiler/conformance.txt` lists `check`, and the `chidoli fmt` /
  `fmt --check` tests in `fmt_test.go` for each version whose `<version>/16/`
  is listed in `compiler/conformance.txt`.
- `CHIDOLI_ALL=1 go test ./tests/...` also runs unlisted conformance tests, the
  generated rule 5.6 and 12.6 limit tests, the `chidoli check` tests, and the
  formatter tests, skipping any unlisted case that does not pass yet.
- `CHIDOLI_REQUIRE_ALL=1 go test ./tests/...` fails if any conformance test or
  formatter section is missing from `compiler/conformance.txt` (without this
  variable, missing compiler entries are printed without failing, which requires
  `-v` to see on a passing run: `go test -v ./tests/...`). Run and stop tests
  missing from `interp/conformance.txt` fail, except those of the version in
  work (`interpVersionInWork` in `conformance_test.go`, now v0.0.3), which are
  printed and do not fail, as for the compiler, because the interpreter does not
  know that version yet. A missing entry of v0.0.2 fails, and so does any
  missing entry with `CHIDOLI_REQUIRE_ALL=1`. The constant goes away once the
  interpreter's list is complete.
- `go test -short ./tests/...` skips the generated rule 5.6 and 12.6 limit tests, the
  random differential tests, and the interpreter stop-share check.
- `CHIDOLI_SANITIZE=1 go test ./tests/...` builds every compiler run and stop
  test (and the random differential tests) with `--sanitize` (rule 14.10), using
  a longer per-process timeout.
- `CHIDOLI_SANITIZE=address go test ./tests/...` emits C with
  `chidoli build --emit-c` and compiles it with `$CC` (default `clang`), the
  rule 14.9 flags (without `-fstack-usage`), and `-fsanitize=address` (rules
  14.7 and 14.10), skipping `R0401` stop tests per rule 14.7 and running with
  `ASAN_OPTIONS=detect_leaks=0`. Any AddressSanitizer report fails the test.
- Values of `CHIDOLI_SANITIZE` other than empty, `0`, `1`, or `address` fail
  the test. Set `CC` to choose the C compiler (rule 14.9).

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

- `CHIDOLI_RANDOM_SEED`: non-negative integer seed (default `1`).
- `CHIDOLI_RANDOM_COUNT`: number of programs to run, at least `1` (default `20`).
- `CHIDOLI_RANDOM_ONLY`: non-negative index to repeat a single program.

Invalid values for any of these variables fail the test.
