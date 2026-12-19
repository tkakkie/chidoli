# Threat model

What Chidoli claims, what those claims rest on, and what they do not cover.
It states no rule: the rules are in the specification, and this page points
to them. It describes v0.0.3, and was written for the security audit of #397.

Two subjects are kept apart, because their attackers and their harms differ:

- **The programs that Chidoli builds.** The question is whether an accepted
  program can do anything its source does not allow, such as undefined
  behavior, whatever input it gets at run time.
- **The compiler and its tools.** The question is whether the person or the
  machine that runs `chidoli` (or the interpreter, the benchmarks, the scripts
  and CI of this repository) can be harmed by what they are given: a source
  file, an option, a file of `--link`, a record, or the contents of the
  results directory.

A fault in the compiler can break the first subject too (it accepts a
program that breaks a rule, or writes wrong C); such a fault counts under the
first subject, as a broken guarantee of the built program.

## 1. The programs that Chidoli builds

### 1.1 What a successful build guarantees

For a program that `chidoli build` or `chidoli run` accepts, built without
`--link` and run on a platform of 1.3, assuming that everything in 1.2 is
correct:

- **No undefined behavior,** for any input. Every violation of the rules is
  a compile error (section 13) or a defined stop at run time (section 11);
  the C relies only on what 14.1 allows. This is the meaning of "memory safe"
  in [safety.md](safety.md).
- **Views cannot escape** their arena or outlive what they view, and a
  `mut` argument is never reachable another way in the same call (the memory
  rules of the quick reference; [safety.md](safety.md)).
- **No value is read before it has one** (section 8).
- **Bounds, overflow, division by zero, shifts and conversions** are checked,
  and stop with R0101 to R0201 (11.2). A check is left out only where 12.10
  says the compiler proves it can never fail.
- **Stack and arenas are bounded:** deep recursion stops with R0401 at a
  place that is the same on every machine (11.3, 11.4), and the arenas open
  at the same time stop at 1 GiB with R0502 (11.6). Only the exit codes 103
  and 104 depend on the machine (12.5).
- **The compiler and the reference interpreter agree** on every accepted
  program, as 12.5 says, and a replay reproduces a recorded run (18.5).

Not claimed: anything about time, memory use beyond the budgets of section
11, or side channels; the behavior of external functions and of the files of
`--link` (10.9, section 19).

### 1.2 What these guarantees rest on

- **The checker,** which applies the rules of the specification, the proofs
  of 12.10 included. A fault in it accepts a program that breaks a rule.
- **C generation,** which writes C as section 14 says, and **the runtime C**
  that every program contains (14.8, 14.13). A fault in them can turn a
  correct program into undefined behavior.
- **The C compiler, the linker, the C library and the operating system,**
  used with the flags of 14.9 and behaving as 14.1 assumes.
- **The Go toolchain** that builds the compiler, and the Go standard library,
  the only library it uses.
- **The stored results** (12.9): a result is used only when everything it
  depends on is the same, so a build that uses one is the same as one that
  does not.

The reference interpreter is not part of a build. It is the independent
second implementation that the tests compare the compiler with.

### 1.3 Outside these guarantees

- **Files of `--link` and external functions:** they are C, outside every
  rule of Chidoli. A program that calls them is safe only if they keep to
  10.9.
- **A forged record** passed to `--replay` cannot make the program break a
  rule (18.4 refuses some records, and a replay that does not fit stops with
  R0601 or R0602), but it decides what the program sees.
- **A program that the compiler rejects** has no guarantee.

## 2. The compiler and its tools

### 2.1 What is meant to hold

- **Any source file** is safe to check, format and build: the compiler ends
  with a diagnostic or a usage error, within the limits of 12.6 (E9001), and
  does not crash, hang or touch files other than those named below.
- **Files are written only where the user said:** the output of `-o` and
  `--emit-c` (12.2), a record of `--record` (18.1), and the results directory
  of 12.9. An output or a record never takes the place of a stored result,
  and a path of `--link` is never taken as an option of the C compiler (12.8).
- **The results directory** (12.9) belongs to the user alone: the compiler
  uses neither a directory nor a file in it that another user owns or can
  write, or that is a symbolic link, and a result that is not exactly what was
  stored is not used.
- **A record** given to `--replay` is read as data: a malformed one is refused
  before the program starts (18.4).
- **The scripts and CI of this repository** (`scripts/`, `.github/`) give
  the App's token only to the command that needs it, and never to an agent
  (`docs/workflow.md`, "GitHub identity").

### 2.2 What is not defended against

- **Hostile processes of the same user,** which can change the results
  directory, the compiler, the C compiler or a program while it runs. 12.9
  defends against other users and stores nothing if a dependency changes
  during a build; it does not defend against the user's own account.
- **A hostile build machine,** or a C compiler, linker or system that does
  not behave as 14.1 assumes.
- **Files of `--link`:** they are compiled and linked as given, and can do
  anything that C can.
- **Setting the clock back** so that a changed file gets its old times
  again, or changing system files without the system noticing (12.9 says who
  must delete the stored results then).
- **The benchmarks** (`bench/`) and the test scripts run only on the
  maintainer's machine and in CI, on inputs of this repository.

## Known holes and bugs

No issue labeled `safety-hole` is open, and none of the open issues is known
to break a guarantee above. A hole found later becomes an issue labeled
`safety-hole`; a defect that is not fixed yet stays off GitHub, as #397 says.

## How it has been tested

- **Conformance tests** of every rule (section 15), run with Clang and GCC,
  under the undefined behavior and address sanitizers (14.11). Every test
  names its rule, and each change that adds tests has to show that they fail
  when what they protect is broken (`docs/review-tiers.md`).
- **Random programs** run by both the compiler and the interpreter, which
  must agree (12.5), including programs that reach every check that 12.10
  can leave out. The generators do not yet make unions, `Option`, `Result`,
  `match`, `?`, `defer`, failing assertions or deep recursion (#355).
- **Searches for holes** in the safety rules, by agents reading only the
  specification, for v0.0.2 (#192) and v0.0.3 (#385: about 160 programs, none
  got past the rules, 29 tests added).
- **Fuzzing** of the path from source to C (`FuzzSourceToC`) and of the
  formatter, every night (five and two minutes).
- **A codebase review** of each version (`docs/codebase-review.md`; for
  v0.0.3, #342).

These cover the first subject much more than the second: no test so far has
attacked the compiler and its tools on purpose, which is what #397 is for.
Every search so far has found something to fix, so expect more.
