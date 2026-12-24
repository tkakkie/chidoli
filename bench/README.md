# Benchmarks

Compile-time and run-time workloads, measurements, and smoke checks for
Chidoli v0.0.6. Targets:
[`docs/design/compile-time.md`](../docs/design/compile-time.md) (D26) and
[`docs/design/roadmap.md`](../docs/design/roadmap.md#performance) (D19).

## Layout

- `bench/benchutil`: Shared helpers for repo root, compiler build, and host info.
- `bench/gen`: Deterministic generator of valid Chidoli programs in canonical
  layout (`Program`, `LongFunction`, `LateError`, `LateErrorLine`, `Modules`,
  `ModulesLink`, `AppendixA`–`AppendixF`, `AppendixCLink`, `AppendixFLink`,
  `Measure`, `MeasureFiles`).
- `bench/compiletime`: Builds `chidoli` into a temp dir, runs the compile-time
  suite, and prints a Markdown report; `smoke_test.go` is skipped with `-short`.
- `bench/runtime`: Builds `chidoli` and each workload (`.chi`, checked C,
  unchecked C) at four code shifts, checks shifts and checksums, and prints a
  Markdown report; `-accept` runs five processes for D19 medians. Tests:
  `runtime_test.go` (skipped with `-short`), `accept_test.go`, `order_test.go`,
  `align_test.go`.
- `bench/runtime/workloads`: Standalone `.chi`, `_checked.c`, `_unchecked.c`,
  and `common.h`.

Item 1 runs the compiler's `BenchmarkFrontEnd` as a black box via
`go test -run '^$' -bench FrontEnd -benchmem -count 1 ./compiler`.

Every measured `chidoli build` passes `--no-cache` (15.7) so no stored result
(12.9) replaces a build.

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

# Single run-time report (1 repetition per place)
go run ./bench/runtime

# Change repetitions per place
go run ./bench/runtime -runs 3

# D19 acceptance check (5 processes, 3 repetitions per place; about 15 minutes)
go run ./bench/runtime -accept

# Generator, compile-time smoke, and run-time tests
go test ./bench/...
```

`go run ./bench/compiletime` flags:

- `-runs N` (default `5`): number of timed runs after one warm-up.
- `-baseline <dir>`: root of another checkout to compare on timed items (1, 2a,
  2b, 3, 5 warm), alternating versions and start order. Item 1 compares median
  times per sub-benchmark (allocated bytes are `recorded` only); if one counts,
  the whole item is re-measured. Sub-benchmarks compare only when `bench/gen`
  hashes match (via `go run -overlay`, leaving the other checkout untouched);
  otherwise `no baseline (workload changed)`. Sub-benchmarks absent from the
  older baseline report `no baseline` while the rest are still compared; a
  sub-benchmark missing from the current run is an error. A slowdown counts when
  `current median - baseline median` exceeds 5% of the baseline median and twice
  the larger IQR; it is re-measured once and is a regression only if it counts
  again and both slowdowns are at least 10% of the baseline median
  ([`docs/design/compile-time.md`](../docs/design/compile-time.md)).
  Unbuildable or failing baseline items report `no baseline`.
- `-scale`: multiply time targets (never item 4 ratios) by
  `calibration time / referenceCalibration`, and divide the throughput target
  of item 1 by it. Without it, absolute targets are used and the calibration
  time is still printed.
- `-json <file>`: write calibration time (ns), runner factor, per-item results
  with stable item names, `missed_three_in_a_row`, and `confirm_on_reference` as
  JSON.
- `-previous <file1>,<file2>`: two prior JSON reports (in any order). Each
  report must have valid item statuses (`pass`, `miss`, `recorded`), non-empty
  names, and no repeated items; items absent from an earlier report are allowed.
  Items missed in the current run and both files go to "Missed three runs in a
  row"
  and `missed_three_in_a_row` without changing exit status, except
  `1: Front-end time linearity (max growth/r)`, which goes to "Missed three runs
  in a row on a shared runner; to be checked on the reference machine" and
  `confirm_on_reference` (a shared runner is not the D26 reference machine, so
  such a miss is checked there at the same commit with the same command and
  medians of five before it counts; the target does not change).

Exit codes (the built binary; `go run` itself exits `1`):
- `bench/compiletime`: `0` all targets met (no regression), `1` target missed
  (including items 1 and 4 linearity), `3` reproduced regression, `2` invalid
  usage, bad `-previous`, `-scale` with zero reference, or measurement failure.
  Precedence: `2` > `3` > `1`.
- `bench/runtime` (single run): `0` all workloads measured and checksums matched
  (informational only, even if a ratio exceeds its figure), `2` measurement
  failure, checksum mismatch, or invalid usage.
- `bench/runtime -accept` (5 separate processes, D19; cannot combine with
  `-runs`): compares unrounded 5-run medians against each figure and records
  each run's per-place medians (ns) and 5-run per-place ratios (record only);
  `0` all binding targets met (even if a goal is missed), `1` any binding
  target missed, `2` measurement failure, checksum mismatch, or invalid usage.

## Compile-time items

| Item | Description | Target |
| --- | --- | --- |
| 1 | Front end: `BenchmarkFrontEnd` of `./compiler` (Program 1,000, 5,000, 10,000 and 50,000 lines; LongFunction 300 and 3,000 lines), median and IQR of the lines per second of each run, with lines counted by `gen.Measure` (LongFunction 300 has 319), and of the allocated bytes per run (recorded, no target) | 200,000 lines/s |
| 1 (linearity) | Worst-case growth of time and of allocated bytes divided by the ratio `r` of the lines (as `gen.Measure` counts them) across sub-benchmarks of one family; zero bytes in the smaller one meet it if the larger has zero too, and are a measurement failure otherwise | 1.20x |
| 2a | Start-up: `chidoli build` on a file whose first token is a lexical error | 20 ms |
| 2b | Front-end to exit: `chidoli build` on the 10,000-line late-error program, checking the `E4001` diagnostic on the injected error line | 100 ms |
| 3 | Full `chidoli build` (including C compilation) of Appendices A to E (C with `--link`), F (v0.0.6, three modules with `--link`), 1,000, 5,000 and 10,000 lines, LongFunction 300 and 3,000, and Modules 10,000 (three modules with `--link`) | F 300 ms, 1,000 lines 500 ms, 10,000 lines 5 s; the others recorded only |
| 4 | C expansion ratio: (`--emit-c` size minus empty `fn main() {}` C size) divided by source bytes (combined across all modules for multi-file workloads), across the appendices, 1,000 / 5,000 / 10,000 / 50,000-line programs, 300 / 3,000-line long functions, and Modules 10,000 | 25x |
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
per-frame arena reuse; `particles_columns` measures v0.0.5 columns
(strings are not yet measured).

| Workload | Description | Default size | vs checked C (binding) | vs unchecked C (goal) |
| --- | --- | ---: | ---: | ---: |
| `particles_aos` | Appendix A particle update over `[count]Particle` (4 `f32` fields) | 1,000,000 | 1.05x | 1.10x |
| `particles_soa` | Same particle update over four `[count]f32` arrays | 1,000,000 | 1.05x | 1.10x |
| `integers` | Integer aggregation with checked `+`, `*`, and indexing | 500,000 | 1.05x | 1.50x |
| `collision` | Pairwise float distance checks with bounce branches and hit counters | 2,000 | 1.05x | 1.50x |
| `slices` | `axpy` and 3-point `smooth3` over two arena-allocated `[]f32` slices | 1,000,000 | 1.05x | 1.10x |
| `handles` | Pseudo-random `get` lookups on a `Pool[Item]` with 25% stale handles (free and reused slots) | 400,000 | 1.05x | 1.50x |
| `spawn` | Mass `remove` and `insert` of 25% of a `Pool[Entity]` in mixed slot order, then row update | 160,000 | 1.05x | 1.50x |
| `large_structs` | `get`, field updates, and `set` of 224-byte structs by handle in shuffled order | 64,000 | 1.05x | 1.50x |
| `frame_arena` | Per-frame `arena` with three slices and a `List[f32]`, filled, appended, read, and reused | 400,000 | 1.05x | 1.50x |
| `particles_columns` | `particles_soa` on `soa []T`: by field, element, and call | 1,000,000 | 1.05x | 1.10x |

Per decision D19, the `1.05x` figure against checked C is **binding** on every
workload. The figures against unchecked C (`1.10x` for float-heavy workloads,
`1.50x` for mixed and integer-heavy workloads) are **goals** and reported only:
missing a goal does not fail `-accept`, and the cause of each missed goal
belongs in the acceptance pull request. A workload meets a figure when the
unrounded median of five ratios from five separate `bench/runtime` runs is at
most the figure on the idle reference machine (D19, D26).

Hot-loop timing depends on where the loop starts within a 64-byte code block
(on `collision`, placement alone shifts either version by about 4 to 5%). Each
version is built at four shifts (+0, +16, +32, +48 bytes) via a `-include`
assembly pad (directly for C, via a `CC` wrapper for `chidoli build`). The
symbol table is checked so `chdu_main` (Chidoli) and `bench_main` (C) land at
four distinct residues mod 64, 16 bytes apart; a missing or unshifted symbol
fails (exit `2`). On ELF, the first function after the pad is checked instead
(GCC aligns loops itself so they keep the same place). `-runs N` sets
repetitions per place (default `1`, for a quick report; each of the five
processes of `-accept` runs `3`, so that one disturbed run does not move a
place's median); each repetition visits all four places
and rotates which version starts. A version's figure is the arithmetic mean of
its four per-place frame medians, and ratios divide those figures. This covers
code placement only, not data or stack placement.

On macOS, `CLOCK_MONOTONIC` advances in 1 µs steps in all three versions, so
every frame time is a whole number of microseconds. A frame time near 200 µs is
therefore exact only to about 0.5% (this still holds for `integers`, `slices`,
and `particles_soa`, though averaging four medians makes it somewhat finer).
With `collision` at 2,000 bodies (~800 µs per frame), the 1 µs step is about
0.12%.

### Differences between Chidoli and C baselines

The C baselines compile with `-std=c11 -O2 -fwrapv -fno-strict-aliasing
-ffp-contract=off -fno-finite-loops -pthread -lm` and run on a 64 MiB `pthread`
stack so arrays live on the thread stack as in Chidoli. Differences from
sections 14.7 and 14.9 not replicated in C:

- Frame-size flags (`-fstack-usage`, `-mno-red-zone`,
  `-fno-optimize-sibling-calls`, `-fstack-clash-protection`) are omitted.
- Chidoli installs a 256 MiB + 8 MiB guarded stack with a `SIGSEGV`/`SIGBUS`
  alt-stack handler. Checked C marks the timed helpers of `slices`, `handles`,
  and `particles_columns` `__attribute__((noinline))` with the same `chd_used`
  stack-budget check (11.3, 14.7); other workloads call no user function when
  timed, and built-in helpers like `pool_get` check no budget. `step_one` of
  `particles_columns` got the mark only after a final run of v0.0.5 missed the
  target (1.063x, #658), to match the other timed helpers; that made the
  checked C slower and the compiler no faster. Unchecked C may inline it.
- Outside the timed region, Chidoli writes via `write` (14.8); C uses `printf`.
