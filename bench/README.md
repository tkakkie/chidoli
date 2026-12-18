# Benchmarks

Compile-time and run-time workloads, measurements, and smoke checks for
Chidoli v0.0.3. Compile-time targets are described in
[`docs/design/compile-time.md`](../docs/design/compile-time.md) (and decision
D26). Run-time targets are described in
[`docs/design/roadmap.md`](../docs/design/roadmap.md#performance) (and
decision D19).

## Layout

- `bench/benchutil`: Shared helpers for locating the repository root, building
  the compiler, and reporting host and toolchain information.
- `bench/gen`: Deterministic generator of valid Chidoli programs in canonical
  layout (`Program`, `LongFunction`, `LateError`, `AppendixA`, `AppendixB`,
  `AppendixC` with its C file `AppendixCLink`, and `Measure` for non-blank line
  count, byte size, and approximate token count).
- `bench/compiletime`: Command that builds `chidoli` into a temporary
  directory, runs the compile-time benchmark suite, and prints a Markdown
  report on standard output.
- `bench/compiletime/smoke_test.go`: Fast compile-time regression smoke test
  run as part of `go test ./...` (skipped with `-short`).
- `bench/runtime`: Command that builds `chidoli` and the run-time workloads
  (`.chi`, checked C, unchecked C) into a temporary directory, runs each five
  times in turn, the version that runs first rotating from one repetition to
  the next, verifies bit-for-bit checksum agreement, and
  prints a Markdown report on standard output. With `-accept`, it runs five
  separate benchmark processes, each starting its rotation on a different
  version, and evaluates the D19 five-run medians.
- `bench/runtime/workloads`: Standalone `.chi`, `_checked.c`, and
  `_unchecked.c` workload sources plus `common.h`.
- `bench/runtime/runtime_test.go`: Quick test (skipped with `-short`) that
  builds every run-time workload with small sizes and checks that all three
  versions produce identical checksums.
- `bench/runtime/accept_test.go`: Fast unit tests for D19 acceptance median
  evaluation, formatting, exit codes, and flag validation.

Item 1, the front end's time and allocated bytes, comes from the compiler's own
in-process benchmark `BenchmarkFrontEnd`, which `bench/compiletime` runs as a
black box with `go test -run '^$' -bench FrontEnd -benchmem -count 1 ./compiler`
(see the table of compile-time items).

Every timed or measured `chidoli build`, in both commands and on both sides of
a comparison, is run with `--no-cache` (rule 15.7), so that no stored result
(12.9) takes the place of a build.

## Running

From the repository root:

```sh
# Run the full compile-time report (1 warm-up + 5 timed runs per item)
go run ./bench/compiletime

# Change the number of timed runs
go run ./bench/compiletime -runs 3

# Compare against an earlier checkout, write JSON, and check three-in-a-row misses
go run ./bench/compiletime -baseline /path/to/earlier-checkout -json out.json -previous prev1.json,prev2.json

# Scale time targets by the runner's calibration factor
go run ./bench/compiletime -scale

# Run a single run-time report (5 runs per version, alternating versions)
go run ./bench/runtime

# Change the number of runs per version in a single run
go run ./bench/runtime -runs 3

# Run the D19 acceptance check (5 separate benchmark runs, unrounded median per workload)
go run ./bench/runtime -accept

# Run generator unit tests, compile-time smoke test, and run-time tests
go test ./bench/...
```

`go run ./bench/compiletime` flags:

- `-runs N` (default `5`): number of timed runs after one warm-up.
- `-baseline <dir>`: root of another checkout to compare against on every timed
  item with a target (the time of each front-end sub-benchmark of item 1, 2a,
  2b, the five builds of 3, and 5 warm), alternating versions run by run and
  which goes first. Item 1 is part of this comparison: each run is one `go test`
  of `BenchmarkFrontEnd` in each checkout, and the rule below applies to the
  median time of every sub-benchmark; if one of them counts, the whole item is
  measured again. The median allocated bytes of both checkouts are reported as
  `recorded` and never count as a slowdown. A sub-benchmark is compared only if
  both checkouts generate the same program for it (a hash of the `bench/gen`
  output of each checkout, from a small program run in that checkout through
  `go run -overlay`, which writes nothing into it); otherwise it has no earlier
  result and is reported as `no baseline (workload changed)`. A slowdown counts when
  `current median - baseline median` exceeds 5% of the baseline median and twice
  the larger IQR; a counting slowdown is re-measured once in full and is a
  regression only if the second measurement also counts and both slowdowns are
  at least 10% (see [`docs/design/compile-time.md`](../docs/design/compile-time.md)).
  If the baseline cannot be built or fails an item, that item is reported as
  `no baseline` and does not fail; current-version failures still exit `2`.
- `-scale`: multiply time targets (never item 4 ratios) by
  `calibration time / referenceCalibration`, and divide the throughput target
  of item 1 by it. Without `-scale`, absolute targets
  are used and the calibration time is still printed. `-scale` exits `2` if
  `referenceCalibration` is zero.
- `-json <file>`: write calibration time (ns), runner factor, per-item results
  with stable item names, and `missed_three_in_a_row` as JSON.
- `-previous <file1>,<file2>`: two prior JSON reports (in any order). Items
  missed in the current run and in both files are listed under "Missed three
  runs in a row" and in JSON `missed_three_in_a_row` without changing the exit
  status; unreadable or invalid files exit `2`.

`go run ./bench/compiletime` exits with code `0` if every target is met (and no
regression), `1` if any target is missed (the linearity of item 1 and of
item 4 included, with or without `-baseline`), `3` on a reproduced
regression, and `2` on invalid usage,
unreadable `-previous` files, `-scale` with a zero reference, or a
current-version measurement failure. Precedence is `2` over `3` over `1`.

`go run ./bench/runtime` (single run) exits with code `0` if every workload
could be measured and all checksums matched (even if a ratio is above its
figure; a single run is informational only), and `2` on measurement failure,
checksum mismatch, or invalid usage.

`go run ./bench/runtime -accept` runs five separate benchmark processes (fixed
by D19; `-accept` cannot be combined with `-runs`) and compares the unrounded
median of the five ratios against each figure. It exits with code `0` if every
binding target is met (including when a goal is missed), `1` if any binding
target is missed, and `2` on measurement failure, checksum mismatch, or invalid
usage.

## Compile-time items

| Item | Description | Target |
| --- | --- | --- |
| 1 | Front end: `BenchmarkFrontEnd` of `./compiler` (Program 1,000, 5,000, 10,000 and 50,000 lines; LongFunction 300 and 3,000 lines), median and IQR of the lines per second of each run, with lines counted by `gen.Measure` (LongFunction 300 has 319), and allocated bytes per run | 200,000 lines/s |
| 1 (linearity) | Worst-case growth of time, and of allocated bytes, divided by the ratio `r` of the lines (as `gen.Measure` counts them) across sub-benchmarks of one family; a miss is an ordinary target miss (exit `1`) | 1.20x |
| 2a | Start-up: `chidoli build` on a file whose first token is a lexical error | 20 ms |
| 2b | Front-end to exit: `chidoli build` on the 10,000-line late-error program | 100 ms |
| 3 | Full `chidoli build` (including C compilation) of Appendix A, Appendix B, Appendix C (the sample of v0.0.3, with its C file given by `--link`), 1,000 lines, and 10,000 lines | 300 ms; 300 ms; 300 ms; 500 ms; 5 s |
| 4 | C expansion ratio: (`--emit-c` size minus empty `fn main() {}` C size) divided by source bytes, across Appendix A, Appendix B, Appendix C, 1,000 / 5,000 / 10,000 / 50,000-line programs, and 300 / 3,000-line long functions | 25x |
| 4 (linearity) | Worst-case C growth factor divided by source size ratio `r` across workloads in the same family; a miss is an ordinary target miss (exit `1`) | 1.20x |
| 5 | Warm `go build` of `./compiler/cmd/chidoli` in a temporary copy after a one-line edit in the largest package under `compiler/` | 1 s |
| 5 clean | Same `go build` with an empty Go build cache | recorded only |

## Run-time workloads

Each workload has three versions doing the same computation on the same data
layout: `.chi`, `_checked.c` (hand-written C with `__builtin_*_overflow`,
division/remainder, and bounds checks), and `_unchecked.c` (hand-written C
without checks). Inputs depend on a runtime `bias` derived from the monotonic
clock so the optimizer cannot precompute the work. Each program runs 50
warm-up frames and 1,000 measured frames, and prints each frame's nanoseconds
and a checksum of every element outside the timed region.

The first four workloads (`particles_aos`, `particles_soa`, `integers`,
`collision`) are kept from v0.0.1: they use the stack only and do not measure
slices, lists, arenas, or strings. `slices` measures v0.0.2 slice parameters
over arena-allocated memory (lists and strings are not yet measured).

| Workload | Description | Default size | vs checked C (binding) | vs unchecked C (goal) |
| --- | --- | ---: | ---: | ---: |
| `particles_aos` | Appendix A particle update over `[count]Particle` (4 `f32` fields) | 1,000,000 | 1.05x | 1.10x |
| `particles_soa` | Same particle update over four `[count]f32` arrays | 1,000,000 | 1.05x | 1.10x |
| `integers` | Integer aggregation with checked `+`, `*`, and indexing | 500,000 | 1.05x | 1.50x |
| `collision` | Pairwise float distance checks with bounce branches and hit counters | 1,000 | 1.05x | 1.50x |
| `slices` | `axpy` (`ys[i] += k * xs[i]`) and a 3-point average of `ys` written back into `xs`, which the next frame reads, over two arena-allocated `[]f32` slices | 1,000,000 | 1.05x | 1.10x |

Per decision D19, the `1.05x` figure against checked C is **binding** on every
workload. The figures against unchecked C (`1.10x` for float-heavy workloads,
`1.50x` for mixed and integer-heavy workloads) are **goals** and reported only:
missing a goal does not fail `-accept`, and the cause of each missed goal
belongs in the acceptance pull request. A workload meets a figure when the
unrounded median of five ratios, one from each of five separate runs of
`bench/runtime`, is at most the figure on the idle reference machine (D19, D26).

On macOS, `CLOCK_MONOTONIC` advances in 1 µs steps in all three versions, so
every frame time in the report is a whole number of microseconds. A ratio of
two medians near 200 µs is therefore only exact to about 0.5%, and a ratio that
close to its target can land on either side from run to run.

### Differences between Chidoli and C baselines

The C baselines are compiled with `-std=c11 -O2 -fwrapv -fno-strict-aliasing
-ffp-contract=off -fno-finite-loops -pthread -lm` and execute their benchmark
function on a `pthread` with a 64 MiB stack so arrays live on the thread stack
just as in Chidoli. The following compiler-internal differences from section
14.7 and 14.9 are not replicated in the hand-written C baselines:

- Flags used only for Chidoli's frame-size check (`-fstack-usage`,
  `-mno-red-zone`, `-fno-optimize-sibling-calls`, `-fstack-clash-protection`)
  are omitted from the C baseline compile command.
- Chidoli's runtime installs a 256 MiB + 1 MiB thread stack with a guard region
  and `SIGSEGV`/`SIGBUS` alternate-stack handler. For `slices`, where each
  measured frame calls `axpy` and `smooth3`, `slices_checked.c` also marks
  those functions `__attribute__((noinline))` and performs the same `chd_used`
  stack-budget check and counter update around each call (rules 11.3 and 14.7);
  the other four workloads have single-function benchmark loops with no calls
  inside the timed region.
- Outside the timed region, Chidoli prints via the `write` system call (14.8),
  while the C baselines use `printf`.
