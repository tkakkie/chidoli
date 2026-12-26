# Benchmarks

Compile-time and run-time workloads, measurements, and smoke checks for
Chidoli v0.1.0. Targets:
[`docs/design/compile-time.md`](../docs/design/compile-time.md) (D26) and
[`docs/design/roadmap.md`](../docs/design/roadmap.md#performance) (D19).

## Layout

- `bench/benchutil`: Shared helpers for repo root, compiler build, and host info.
- `bench/gen`: Deterministic generator of valid Chidoli programs in canonical
  layout (`Program`, `LongFunction`, `LateError`, `LateErrorLine`, `Modules`,
  `ModulesLink`, `Lanes`, `AppendixA`–`AppendixH`, `AppendixCLink`,
  `AppendixFLink`, `AppendixHLink`, `Measure`, `MeasureFiles`).
- `bench/compiletime`: Builds `chidoli` into a temp dir, runs the compile-time
  suite, and prints a Markdown report (`-short` skips `smoke_test.go`).
- `bench/runtime`: Builds `chidoli` and each workload (`.chi`, checked C,
  unchecked C) at four code shifts, checks shifts and checksums, and prints a
  Markdown report; `-accept` runs five processes for D19 medians. Tests:
  `runtime_test.go` (skipped with `-short`), `accept_test.go`, `order_test.go`,
  `align_test.go`.
- `bench/runtime/workloads`: Standalone `.chi`, `_checked.c`, `_unchecked.c`,
  linked C (`sprites_draw.c`), and `common.h`.

Item 1 runs the compiler's `BenchmarkFrontEnd` as a black box via
`go test -run '^$' -bench FrontEnd -benchmem -count 1 ./compiler`.

Every measured `chidoli build` passes `--no-cache` (15.7) so no build
is reused (12.9). Earlier outputs are removed before each measured run
(outside the timed part), and every successful build must produce a new,
non-empty executable and, with `--emit-c`, a non-empty regular C file.
Compile-error runs (2a and 2b) set `CC` to a stand-in that leaves a marker
and fail if the C compiler is invoked.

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

# One workload only
go run ./bench/runtime -only sprites

# D19 acceptance check (5 processes, 3 repetitions per place; about 15 minutes)
go run ./bench/runtime -accept

# Generator, compile-time smoke, and run-time tests
go test ./bench/...
```

`go run ./bench/compiletime` flags:

- `-runs N` (default `5`, 1 to 1000): number of timed runs after one warm-up.
- `-baseline <dir>`: root of another checkout to compare on timed items (1, 2a,
  2b, 3, 5 warm), alternating versions and start order. Item 1 compares median
  times per sub-benchmark (allocated bytes are `recorded` only); if one counts,
  the whole item is re-measured. Sub-benchmarks compare only when `bench/gen`
  hashes match (via `go run -overlay`, leaving the other checkout untouched);
  otherwise `no baseline (workload changed)`. One that the baseline lacks is
  `no baseline` too; one that the current run lacks is an error. A slowdown
  counts when `current median - baseline median` exceeds 5% of the baseline median and twice
  the larger IQR; it is re-measured once and is a regression only if it counts
  again and both slowdowns are at least 10% of the baseline median
  ([`docs/design/compile-time.md`](../docs/design/compile-time.md)).
  Baseline items that fail in the first measurement report `no baseline`; a
  baseline that worked in the first measurement and fails during slowdown re-measurement keeps the
  first result in the report (`slowdown (re-measurement failed)`) and is a
  measurement failure (exit `2`).
- `-scale`: multiply time targets (never item 4 ratios) by
  `calibration time / referenceCalibration`, and divide the throughput target
  of item 1 by it. Without it, absolute targets are used and the calibration
  time is still printed.
- `-json <file>`: write calibration time (ns), runner factor, per-item results
  with stable item names, `missed_three_in_a_row`, and `confirm_on_reference` as
  JSON.
- `-previous <file1>,<file2>`: two prior JSON reports (in any order). Unknown
  statuses and repeated or empty names are errors, missing items are not.
  Items missed in the current run and both files go to "Missed three runs in a
  row" and `missed_three_in_a_row` without changing exit status, except
  `1: Front-end time linearity (max growth/r)`, which goes to "Missed three runs
  in a row on a shared runner; to be checked on the reference machine" and
  `confirm_on_reference` (it counts only if the D26 reference machine misses
  it too, at the same commit with the same command and medians of five).

Exit codes (the built binary; `go run` itself exits `1`):
- `bench/compiletime`: `0` all targets met (no regression), `1` target missed
  (including items 1 and 4 linearity), `3` reproduced regression, `2` invalid
  usage, bad `-previous`, `-scale` with zero reference, measurement failure, or
  a report that cannot be written.
  Precedence: `2` > `3` > `1`.
- `bench/runtime` (single run): `0` all workloads measured and checksums matched
  (whatever the ratios), `2` measurement failure, checksum mismatch, a report
  that cannot be written, or invalid usage, such as an unknown name after
  `-only` or `-runs` outside 1 to 1000.
- `bench/runtime -accept` (5 separate processes, D19; cannot combine with
  `-runs` or `-only`): compares unrounded 5-run medians against each figure and records
  each run's per-place medians (ns) and 5-run per-place ratios (record only);
  `0` all binding targets met (even if a goal is missed), `1` any binding
  target missed, `2` measurement failure, checksum mismatch, a report that
  cannot be written, or invalid usage.

## Compile-time items

| Item | Description | Target |
| --- | --- | --- |
| 1 | Front end: `BenchmarkFrontEnd` of `./compiler` (Program 1,000, 5,000, 10,000 and 50,000 lines; LongFunction 300 and 3,000 lines), median and IQR of the lines per second of each run, with lines counted by `gen.Measure` (LongFunction 300 has 319), and of the allocated bytes per run (recorded, no target) | 200,000 lines/s |
| 1 (linearity) | Worst-case growth of time and of allocated bytes divided by the ratio `r` of the lines (as `gen.Measure` counts them) across sub-benchmarks of one family; zero bytes in the smaller one meet it if the larger has zero too, and are a measurement failure otherwise | 1.20x |
| 2a | Start-up: `chidoli build` on a file whose first token is a lexical error, without invoking `CC` | 20 ms |
| 2b | Front-end to exit: `chidoli build` on the 10,000-line late-error program, with its `E4001` error at the exact line and column and without invoking `CC` | 100 ms |
| 3 | Full `chidoli build` (including C compilation) of Appendices A to G (C and F with `--link`), Appendices H and I (v0.1.0, four modules with `--link`), 1,000, 5,000 and 10,000 lines, LongFunction 300 and 3,000, Modules 10,000 (three modules with `--link`), and Lanes 1,000 | Appendices H and I 300 ms, 1,000 lines 500 ms, 10,000 lines 5 s; the others recorded only |
| 4 | C expansion ratio: (`--emit-c` size minus empty `fn main() {}` C size) divided by source bytes (of all modules), across the appendices, 1,000 / 5,000 / 10,000 / 50,000-line programs, 300 / 3,000-line long functions, Modules 10,000, and Lanes 1,000 | 25x |
| 4 (linearity) | Worst-case C growth factor divided by source size ratio `r` across workloads in the same family | 1.20x |
| 5 | Warm `go build` of `./compiler/cmd/chidoli` in a temporary copy after a one-line edit in the largest package under `compiler/` | 1 s |
| 5 clean | Same `go build` with an empty Go build cache | recorded only |

## Run-time workloads

[`bench/runtime/README.md`](runtime/README.md) describes the workloads, their
targets, the checks in the checked C and how the C baselines differ.
