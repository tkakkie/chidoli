# Conformance tests

Pass/fail tests written from the specification only. Each test refers to a
rule number and checks the expected error code, exit code or output. The
format is defined by the v0.0.1 specification.

## Running

- `go test ./tests/...` runs format checks, runner unit tests, and every test
  listed in each implementation's `conformance.txt` (including the generated
  rule 12.6 limit tests in `limits_test.go` when `v0.0.1/12/` is listed).
- `CHIDOLI_ALL=1 go test ./tests/...` also runs unlisted conformance tests and
  the generated rule 12.6 limit tests, skipping any unlisted case that does not
  pass yet.
- `go test -short ./tests/...` skips the generated rule 12.6 limit tests.
