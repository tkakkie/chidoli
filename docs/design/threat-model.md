# Threat model

What Chidoli claims, what those claims rest on, and what they do not cover.
It states no rule: the rules are in the specification, and this page points
to them. It describes v0.1.0 as of 2026-12-26; the security audit is #397.

Two subjects are apart, because their attackers and their harms differ:

- **The programs that Chidoli builds.** Can an accepted program do anything
  its source does not allow, such as undefined behavior, whatever input it
  gets at run time?
- **The compiler and its tools.** Can the person or the machine that runs
  `chidoli` (or the interpreter, the benchmarks, the scripts and CI of this
  repository) be harmed by what they are given: a source file, an option, a
  file of `--link`, a record, or the contents of the results directory?

A fault in the compiler that accepts a program breaking a rule, or writes
wrong C, counts under the first subject, as a broken guarantee of the built
program.

## 1. The programs that Chidoli builds

### 1.1 What a successful build guarantees

For a program that the compiler accepts, that declares no external
function (3.21, 10.9) and is built without `--link`, run on a platform of 1.3,
assuming that everything in 1.2 is correct:

- **No undefined behavior,** for any input. Every violation of the rules is
  a compile error (section 13) or a defined stop at run time (11.1, exit
  code 101); the C relies only on what 14.1 allows. This is the meaning of
  "memory safe" in [safety.md](safety.md).
- **Views cannot escape** their arena or outlive what they view, and a place
  passed as `mut` or given away with `move` is used nowhere else in the same
  statement, nor any place that overlaps it, its own indices included (8.7,
  26.4; [safety.md](safety.md)). The one exception: the `alloc_pool` calls of a
  declaration that makes a struct of pools may name the same arena.
- **No value is read before it has one** (section 8).
- **A handle finds its own element or none.** `get`, `set` and `remove` check its
  pool and slot, that the slot holds an element, and its generation, and give
  `None` for a stale one; within a run, pool ids are never used again, nor is a
  slot whose generations have run out (5.17, 10.10).
- **The run-time checks of 11.2** stop the program where an integer
  operation would overflow, divide by zero or shift too far, a conversion to
  an integer type has no value of that type (6.14: an integer out of range, or
  a float that is NaN, infinite or out of range after truncation), or an index
  is out of bounds. Some of these checks do not exist because of the types
  alone, and the compiler leaves out others only where 30.2 proves they can
  never fail. The results of wrapping, checked and saturating built-ins
  (section 10) and of floating-point division (14.1) are defined; of these
  built-ins only `wrapping_shl` stops, for a shift not less than the bit width
  (R0103).
- **Stack and arenas are bounded.** A call that would exceed the stack budget
  of 64 MiB stops with R0401, at the same call in the compiler's program and
  in the interpreter (11.3, 11.4), and a function whose own frame exceeds the
  budget is rejected (11.5). The arenas open at the same time may hold at most
  1 GiB together; an `arena` that would exceed it stops with R0502 (11.6).
- **The compiler and the reference interpreter agree** on the exit code,
  standard output and the first line of standard error up to its column (the
  message text may differ), under the conditions of 12.5: with
  `--virtual-clock` and no external call, or with `--replay` of the same
  record; a run with `--virtual-clock` that calls an external function agrees
  on standard output up to that call. Exit codes 103 and 104 (an output or memory failure of the
  machine) can end a run at a point that depends on the machine (12.5, 11.7).

With external functions, whether from the C library or from files of `--link`,
and with any C of `--link` at all (which can run before `main`, on other
threads or at exit), every guarantee above holds only if that C keeps to 10.9
and 27.3. Of the program's memory, it reads only what this call gave it pointers
to, writes only what `mut` arguments point to, and does not use these pointers
after the call. Resources are C's own memory, whose pointers it may keep: each
one it returns is new and stays valid until it is given back with `move`. No
rule of Chidoli covers C: a build only checks that each declared external
function exists (19.3), not its types, which `check --c-header` writes out for C
to compare (27.6). A replay links no file of `--link` and calls no external
function (18.1): it gives the recorded results, and reproduces the output of
`print`, the exit code and the stop under the conditions of 18.5.

While a function marked `@noalloc` runs, neither it nor what runs through its
calls takes memory from the system or an arena (29.5). For a C function the mark
is a promise that nothing checks (29.4), and its callers have the guarantee only
if it is kept. Not counted are the stack, what `print`, `clock_ns`, a stop,
`--record` and `--replay` need, and what C does on its own on another thread.

Not claimed: anything about time, memory use beyond the budgets of section
11, side channels, or what external functions write or do themselves.

### 1.2 What these guarantees rest on

- **The checker,** which applies the rules of the specification, the proofs
  of section 30 included. A fault in it accepts a program that breaks a rule.
- **C generation,** which writes C as section 14 says, and **the runtime C**
  that every program contains (14.8, 14.13). A fault in them can turn a
  correct program into undefined behavior.
- **The C compiler, the linker, the C library and the operating system,**
  with the flags of 14.9 and behaving as 14.1 assumes.
- **The Go toolchain** that builds the compiler, and the Go standard library,
  the only library it uses.
- **The stored results** (12.9): apart from the time it takes, a build that
  uses one cannot be told from one that does not.

The reference interpreter is not part of a build. It is the independent
second implementation that the tests compare the compiler with.

### 1.3 Outside these guarantees

- **External functions and files of `--link`** (above). The compiler follows
  each resource, so that it is ended exactly once on each path that leaves the
  block of its owner, and not used afterwards (26.5). A stop ends none, nor does
  a path that never leaves the block; what ending one does is up to the C.
- **A record given to `--replay`** decides what the program sees,
  also what C wrote through `mut T` and `mut []T` arguments (27.4). It holds the
  data passed to and from C, so it can be private, but only a number for a
  resource, not its contents. A changed program may replay it (18.4), so a
  replay does not show where it comes from. Before the
  build, 18.4 refuses a record whose two first lines are not complete and of
  their form, or with a later complete line not of its form. At a call, a line
  that is missing, incomplete or does not fit stops the program with R0601;
  if `main` returns and lines are left, it stops with R0602.
- **A program that the compiler rejects** has no guarantee.

## 2. The compiler and its tools

### 2.1 What is meant to hold

- **Any input,** valid or not, ends `build`, `check`, `fmt` and the build
  step of `run` with exit code 0, 1, 2 or 3 (12.3). The compiler never
  crashes or hangs, and within the limits of 12.6 its own work (not the C
  compiler's) stays below 1 GiB of memory and 60 seconds; checking a record
  takes time linear in its size and memory that does not grow with it. Once
  `run` has built the program, it exits as the program does, which may run
  forever, or with code 2 if the file of `--record` cannot be created or
  emptied after the build (18.1) or the program cannot be started.
- **Files are written only where the user said:** the executable (`-o`, or
  the default of 12.2) and the C of `--emit-c`; the source itself with `fmt`,
  never the modules it imports; the file of `--record`; a temporary directory of
  `run`, and the copy of a record that a replay reads (18.1); and the results
  directory of 12.9. Imported modules are read through symbolic links (23.2).
  None of the executable, the C file and the file of `--record` may be the source, an
  imported module or a file of `--link`; the first two may not be one file, and
  the record not where standard output or standard error goes (12.2, 18.1,
  23.14). 12.2 says what overlapping builds may share; naming one build's output as an input of an
  overlapping build is the caller's fault, and no build detects it. An output
  is always a file of its own, never a link to a stored result, and a path of
  `--link` is never taken as an option of the C compiler (12.8, 19.4).
- **The results directory** (12.9) is used only if it passes its checks: the
  compiler uses neither the directory nor a file in it that belongs to another
  user, that others can write or that is a symbolic link, nor a result that is not
  exactly what was stored, and an output or a record that would
  lie in the directory is a usage error.
- **The App's token** of the orchestration (`docs/workflow.md`, "GitHub
  identity") is minted for one command at a time by `scripts/as-app.sh`
  (`scripts/wait-merge.sh` checks its own), and `scripts/run-agent.sh`
  removes GitHub tokens from the agents' environment. That section lists
  what uses the maintainer's login instead.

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

On 2026-12-26 no issue labeled `safety-hole` is open. How the findings of
the audit are handled is decided in #397.

## How it has been tested

For the programs that Chidoli builds:

- **Conformance tests** with the coverage that 15.4 and 15.5 require, run
  with Clang, with GCC and with the undefined behavior sanitizer (14.11), and
  in CI also under the address sanitizer, which skips the cases of 14.7 and
  10.9 that it cannot run.
- **Random programs** run by both the compiler and the interpreter, which
  agree (12.5), with the checks of 30.2 left out and with all of them; each
  check left out is tested next to one that is kept (15.7). `tests/README.md`
  lists the generators.
- **Searches for holes** in the safety rules, by agents reading only the
  specification, for every version from v0.0.2 on (the last: #947).

For the compiler and its tools:

- **Fuzzing** of the path from source to C (15.6) and of the formatter, in
  the nightly runs.
- **The limits of 12.6,** on both sides of each, through `build`, `check`
  and `fmt --check`.
- **The cases of 15.7 and 15.8:** every usage error and C compiler failure
  of section 12, stored results after a change to each thing they depend on
  and after damage, external functions at the limits of each type, and
  records that do not fit.
- **A codebase review** of each version (`docs/codebase-review.md`; for
  v0.1.0, the deep one of #961).

These test the cases that the specification names. No one has yet attacked the
compiler and its tools, which is what #397 is for. Every search so far has found
something to fix, so expect more.
