# Benchmarks

Compile-time and run-time workloads, measurements, and smoke checks for
Chidoli v0.0.4. Compile-time targets are described in
[`docs/design/compile-time.md`](../docs/design/compile-time.md) (and decision
D26). Run-time targets are described in
[`docs/design/roadmap.md`](../docs/design/roadmap.md#performance) (and
decision D19).

## Layout

- `bench/benchutil`: Shared helpers for repo root, building the compiler, and
  host/toolchain info.
- `bench/gen`: Deterministic generator of valid Chidoli programs in canonical
  layout (`Program`, `LongFunction`, `LateError`, `AppendixA`–`AppendixD`,
  `AppendixCLink`, and `Measure`).
- `bench/compiletime`: Builds `chidoli` into a temp dir, runs the compile-time
  suite, and prints a Markdown report on stdout.
- `bench/compiletime/smoke_test.go`: Fast compile-time smoke test run by
  `go test ./...` (skipped with `-short`).
- `bench/runtime`: Builds `chidoli` and the run-time workloads (`.chi`, checked
  C, unchecked C) into a temp dir, runs each five times with rotating start
  order, checks bit-for-bit checksum equality, and prints a Markdown report.
  With `-accept`, runs five separate processes (each starting on a different
  version) and evaluates D19 five-run medians.
- `bench/runtime/workloads`: Standalone `.chi`, `_checked.c`, and
  `_unchecked.c` sources plus `common.h`.
- `bench/runtime/runtime_test.go`: Quick test (skipped with `-short`) checking
  checksum equality across all three versions at small sizes.
- `bench/runtime/accept_test.go`: Fast unit tests for D19 acceptance medians,
  formatting, exit codes, and flag validation.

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
# Full compile-time report (1 warm-up + 5 timed runs per item)
go run ./bench/compiletime

# Change timed run count
go run ./bench/compiletime -runs 3

# Compare against an earlier checkout, write JSON, check three-in-a-row misses
go run ./bench/compiletime -baseline /path/to/earlier-checkout -json out.json -previous prev1.json,prev2.json

# Scale time targets by calibration factor
go run ./bench/compiletime -scale

# Single run-time report (5 runs per version, alternating)
go run ./bench/runtime

# Change runs per version
go run ./bench/runtime -runs 3

# D19 acceptance check (5 separate processes, unrounded median per workload)
go run ./bench/runtime -accept

# Generator, compile-time smoke, and run-time tests
go test ./bench/...
```

`go run ./bench/compiletime` flags:

- `-runs N` (default `5`): number of timed runs after one warm-up.
- `-baseline <dir>`: root of another checkout to compare against on timed items
  (item 1 sub-benchmarks, 2a, 2b, item 3 builds, 5 warm), alternating versions
  and start order. Item 1 compares median times per sub-benchmark (allocated
  bytes are `recorded` only); if one sub-benchmark counts, the whole item is
  measured again. Sub-benchmarks are compared only when both checkouts'
  `bench/gen` outputs match by hash (from a program run through
  `go run -overlay`, which writes nothing into the other checkout); otherwise
  `no baseline (workload changed)`. A slowdown counts when
  `current median - baseline median` exceeds 5% of the baseline median and twice
  the larger IQR; a counting slowdown is re-measured once and is a regression
  only if it counts again and both slowdowns are at least 10% of the baseline
  median ([`docs/design/compile-time.md`](../docs/design/compile-time.md)).
  Unbuildable or failing baseline items report `no baseline`.
- `-scale`: multiply time targets (never item 4 ratios) by
  `calibration time / referenceCalibration`, and divide the throughput target
  of item 1 by it. Without it, absolute targets are used and the calibration
  time is still printed.
- `-json <file>`: write calibration time (ns), runner factor, per-item results
  with stable item names, `missed_three_in_a_row`, and `confirm_on_reference` as
  JSON.
- `-previous <file1>,<file2>`: two prior JSON reports (in any order). Items
  missed in the current run and in both files go to "Missed three runs in a row"
  and `missed_three_in_a_row` without changing the exit status, except
  `1: Front-end time linearity (max growth/r)`, which goes to "Missed three runs
  in a row on a shared runner; to be checked on the reference machine" and
  `confirm_on_reference`. A shared runner is not the D26 reference machine, so
  such a miss is checked there, at the same commit with the same command and
  medians of five, before it counts; the target itself does not change.

The built `bench/compiletime` (`go run` itself exits `1`) exits `0`
if every target is met (and no regression), `1` if any target is missed (the
linearity of items 1 and 4 included, with or without `-baseline`), `3` on a
reproduced regression, and `2` on invalid usage, unreadable or invalid
`-previous` files, `-scale` with a zero reference, or a current-version
measurement failure. Precedence is `2` over `3` over `1`.

The built `bench/runtime` (`go run` itself exits `1`), in a single run, exits
`0` if every workload could be measured and all checksums matched
(even if a ratio is above its figure; a single run is informational only), and
`2` on measurement failure, checksum mismatch, or invalid usage.

With `-accept`, the built `bench/runtime` runs five separate benchmark
processes (fixed by D19; `-accept` cannot be combined with `-runs`) and
compares the unrounded median of the five ratios against each figure. It exits
`0` if every binding target is met (including when a goal is
missed), `1` if any binding target is missed, and `2` on measurement failure,
checksum mismatch, or invalid usage.

## Compile-time items

| Item | Description | Target |
| --- | --- | --- |
| 1 | Front end: `BenchmarkFrontEnd` of `./compiler` (Program 1,000, 5,000, 10,000 and 50,000 lines; LongFunction 300 and 3,000 lines), median and IQR of the lines per second of each run, with lines counted by `gen.Measure` (LongFunction 300 has 319), and of the allocated bytes per run (recorded, no target) | 200,000 lines/s |
| 1 (linearity) | Worst-case growth of time and of allocated bytes divided by the ratio `r` of the lines (as `gen.Measure` counts them) across sub-benchmarks of one family; zero bytes in the smaller one meet it if the larger has zero too, and are a measurement failure otherwise | 1.20x |
| 2a | Start-up: `chidoli build` on a file whose first token is a lexical error | 20 ms |
| 2b | Front-end to exit: `chidoli build` on the 10,000-line late-error program | 100 ms |
| 3 | Full `chidoli build` (including C compilation) of Appendix A, Appendix B, Appendix C (with its C file given by `--link`), Appendix D (the sample of v0.0.4), 1,000 lines, and 10,000 lines | none (recorded); none (recorded); none (recorded); 300 ms; 500 ms; 5 s |
| 4 | C expansion ratio: (`--emit-c` size minus empty `fn main() {}` C size) divided by source bytes, across Appendix A, Appendix B, Appendix C, Appendix D, 1,000 / 5,000 / 10,000 / 50,000-line programs, and 300 / 3,000-line long functions | 25x |
| 4 (linearity) | Worst-case C growth factor divided by source size ratio `r` across workloads in the same family | 1.20x |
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
`collision`) are kept from v0.0.1 and use the stack only. `slices` measures
v0.0.2 slice parameters over arena-allocated memory; `handles`, `spawn`,
`large_structs`, and `frame_arena` measure v0.0.4 pools, handles, lists, and
per-frame arena reuse (strings are not yet measured).

| Workload | Description | Default size | vs checked C (binding) | vs unchecked C (goal) |
| --- | --- | ---: | ---: | ---: |
| `particles_aos` | Appendix A particle update over `[count]Particle` (4 `f32` fields) | 1,000,000 | 1.05x | 1.10x |
| `particles_soa` | Same particle update over four `[count]f32` arrays | 1,000,000 | 1.05x | 1.10x |
| `integers` | Integer aggregation with checked `+`, `*`, and indexing | 500,000 | 1.05x | 1.50x |
| `collision` | Pairwise float distance checks with bounce branches and hit counters | 1,000 | 1.05x | 1.50x |
| `slices` | `axpy` and 3-point `smooth3` over two arena-allocated `[]f32` slices | 1,000,000 | 1.05x | 1.10x |
| `handles` | Pseudo-random `get` lookups on a `Pool[Item]` with 25% stale handles (free and reused slots) | 400,000 | 1.05x | 1.50x |
| `spawn` | Mass `remove` and `insert` of 25% of a `Pool[Entity]` in mixed slot order, then row update | 160,000 | 1.05x | 1.50x |
| `large_structs` | `get`, field updates, and `set` of 224-byte structs by handle in shuffled order | 64,000 | 1.05x | 1.50x |
| `frame_arena` | Per-frame `arena` with three slices and a `List[f32]`, filled, appended, read, and reused | 400,000 | 1.05x | 1.50x |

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
  and `SIGSEGV`/`SIGBUS` alternate-stack handler. For `slices` and `handles`,
  where each measured frame calls helper functions, the checked C versions mark
  those functions `__attribute__((noinline))` and perform the same `chd_used`
  stack-budget check and counter update around each call (rules 11.3 and 14.7);
  the others call no function of the program while timed. C helpers such as
  `pool_get` stand for built-ins, whose calls check no budget.
- Outside the timed region, Chidoli prints via the `write` system call (14.8),
  while the C baselines use `printf`.
