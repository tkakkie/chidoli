# Benchmarks

Compile-time workloads, measurements, and smoke checks for chidoli v0.0.1.
Compile-time targets are described in
[`docs/design/compile-time.md`](../docs/design/compile-time.md) (and decision
D26). Run-time benchmarks (not written yet) are covered in
[`docs/design/roadmap.md`](../docs/design/roadmap.md#performance).

## Layout

- `bench/gen`: Deterministic generator of valid chidoli programs in canonical
  layout (`Program`, `LongFunction`, `LateError`, `AppendixA`, and `Measure`
  for non-blank line count, byte size, and approximate token count).
- `bench/compiletime`: Command that builds `chidoli` into a temporary
  directory, runs the compile-time benchmark suite, and prints a Markdown
  report on standard output.
- `bench/compiletime/smoke_test.go`: Fast regression smoke test run as part of
  `go test ./...` (skipped with `-short`).

In-process front-end throughput (item 1) is implemented separately on top of
`bench/gen`.

## Running

From the repository root:

```sh
# Run the full compile-time report (1 warm-up + 5 timed runs per item)
go run ./bench/compiletime

# Change the number of timed runs
go run ./bench/compiletime -runs 3

# Run generator unit tests and compile-time smoke test
go test ./bench/...
```

`go run ./bench/compiletime` exits with code `0` if every target is met, `1` if
any target is missed, and `2` if an item could not be measured.

## Items

| Item | Description | Target |
| --- | --- | --- |
| 2a | Start-up: `chidoli build` on a file whose first token is a lexical error | 20 ms |
| 2b | Front-end to exit: `chidoli build` on the 10,000-line late-error program | 100 ms |
| 3 | Full `chidoli build` (including C compilation) of Appendix A, 1,000 lines, and 10,000 lines | 300 ms; 500 ms; 5 s |
| 4 | C expansion ratio: (`--emit-c` size minus empty `fn main() {}` C size) divided by source bytes, across 1,000 / 5,000 / 10,000 / 50,000-line programs and 300 / 3,000-line long functions | 25x |
| 4 (linearity) | Worst-case C growth factor divided by source size ratio `r` across workloads in the same family | 1.20x |
| 5 | Warm `go build` of `./compiler/cmd/chidoli` in a temporary copy after a one-line edit in the largest package under `compiler/` | 1 s |
| 5 clean | Same `go build` with an empty Go build cache | recorded only |
