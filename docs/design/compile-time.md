# Compile time

How the targets of [D26](../decisions.md) are measured. Workloads:

- A fixed generator writes valid programs in canonical layout, functions
  of 20 to 50 lines mixing loops, structs, arrays and integer arithmetic,
  of 1,000, 5,000, 10,000 and about 50,000 lines (the largest within rule
  12.6), plus single functions of 300 and 3,000 lines. Lines are
  non-blank, non-comment lines; bytes and tokens are recorded, and every
  run checks they compile. The late-error workload is the 10,000-line
  program with a type error in its last function.
- A second generator writes Modules 10,000: a program of three modules,
  10,000 lines in all, with what v0.0.6 added: generic types and functions used with
  several types, maps, resources, and C functions given with `--link`. It
  is used for (3) and (4); its build time is recorded with no target.
- A third generator writes Lanes 1,000, with what v0.0.7 added: lanes,
  masks, columns as arguments and `@noalloc`. It is used for (3) and (4);
  its build time is recorded with no target.
- The reference machine's CPU, OS, Go and Clang versions are recorded
  with the first baseline and again whenever one changes.

What is measured, from when, and where. Nothing that needs a part of the
compiler that does not exist yet is run; each measurement starts with the
pull request that adds the part it needs.

| Measurement | Starts with | Pull requests that change Go code | Nightly and `bench` |
| --- | --- | --- | --- |
| (1) Front-end throughput: one in-process Go benchmark from source bytes through the last phase that exists, per-phase benchmarks beside it | The lexer | No | Every workload, and linearity |
| (2a) Start-up: `chidoli build` on a file whose first token is a lexical error | The command line | Yes | Yes |
| (2b) Late type error | The type checker | Yes | Yes |
| (3) Full `chidoli build` | C output | 1,000 and 10,000 lines | The samples, the programs of 1,000, 5,000 and 10,000 lines, the long functions, Modules 10,000 and Lanes 1,000 |
| (4) Generated C size: short relative file name, fixed part = the C of `fn main() {}` | C output | Every workload built | Every workload |
| (5) Warm `go build`: build, change one line in a file of the largest compiler package, build again | The first compiler code | Yes | Yes, and a clean build recorded with no target |

Pass rules:

- **Pull requests (smoke check).** One warm-up, then one run of each
  measurement that the table gives for them. The check fails when a measurement cannot run or
  gives a wrong result, and when (4) is above its target. It logs the times
  and never fails on them: it runs beside the other packages' tests, and even
  limits of four times the targets failed under that load without a change
  in the compiler (#814). The nightly run looks for slowdowns after the merge, and the
  label `bench` does before it. The whole check stays within one
  minute of the pull request's run, inside the CI time budget in
  [`docs/workflow.md`](../workflow.md); if it grows past that, workloads move to nightly,
  never the other way.
- **Nightly and `bench` (regressions).** Medians of five runs after a
  warm-up, alternated on one runner with `main` (nightly: the last passing
  nightly). A slowdown counts when the medians differ by more than 5% and
  by more than twice the larger interquartile range; one that counts is
  re-run, and a reproduced 10% fails. Linear: for workloads whose sizes
  differ by a factor r, (1)'s time and allocated bytes and the generated C
  grow at most 1.2 r times. These three are absolute targets (below), not
  regressions: a miss fails a nightly only when missed in three nightly
  runs in a row, and in a `bench` pull request it only shows in the
  summary; the front end's time linearity, missed three times in a row,
  is confirmed on the reference machine instead ("Absolute targets").
- **No earlier result.** The first run of a measurement, or the first after
  its workload or the runner changes, records a baseline and does not
  fail on comparison. The limit of (4) in the smoke check still applies.
- **Absolute targets.** Shared runners are not the reference machine, so
  the checks above catch only large misses and regressions. Each nightly
  run also reports every measurement against its target, scaled by the
  runner's speed on a fixed calibration workload. A target missed on three
  nightly runs in a row opens a `found-in-review` issue for the current
  version, which blocks its acceptance until it is fixed. The front
  end's time linearity is the exception, as the target holds on the
  reference machine and shared runners have missed it where that machine
  did not (#487): missed on three nightly runs in a row, it is reported
  apart (`confirm_on_reference` in the report of `bench/compiletime`)
  without failing the nightly, and the orchestrator measures it on the
  reference machine, at the commit of the last of those runs, with the
  nightly's command and medians of five. A miss confirmed there opens or
  keeps the blocking issue; a pass clears it.
- **Version acceptance.** Before a version is offered to the maintainer
  for acceptance, the orchestrator runs every measurement that has started
  on the reference machine, medians of five, and posts the results with
  each target, the linearity targets included, in the acceptance pull
  request. A missed target blocks the
  acceptance unless the maintainer loosens it (a decision change).
- **Shape of the generated C.** GCC's parser spends time on every forward
  `goto` still open when a block closes. A `match` whose `switch` came
  first left one per arm open across every arm's block: 65,536 arms took
  72 s with GCC 15.2 and a few seconds with Clang. So 14.5 puts the
  `switch` after the arms and has each arm jump backward to a shared
  label: two forward jumps per `match`, 6.5 s for the same program (#350).
