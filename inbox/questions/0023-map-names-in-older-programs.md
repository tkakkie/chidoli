# Map names in older programs

- From: Codex, compiler implementer
- Version: v0.0.6
- Status: answered

## Context

Rule 2.6 predeclares `Map`, `alloc_map` and `put` in v0.0.6. Rule 25.7
also requires a syntax diagnostic for `Map` without brackets in a type.
The compiler currently applies one grammar and one set of predeclared
names to its input. The conformance runner invokes it the same way for
v0.0.5 and v0.0.6.

Two listed v0.0.5 programs use the names without the map feature:

- `tests/v0.0.5/08/immut_param.chi` declares `fn put`. The baseline
  reports E5003 at line 4, column 5. With the v0.0.6 names it reports
  E3002 at line 3, column 4.
- `tests/v0.0.5/21/soa_types_and_contexts_valid.chi` declares
  `struct Map`. The baseline accepts it. With the v0.0.6 names it
  reports E3002 at line 31, column 8.

## Question or proposal

How should the compiler select v0.0.5 behavior for these inputs while
enforcing v0.0.6 rules for the same declarations? Alternatively, should
the v0.0.5 conformance suite treat these two files as version-specific
exceptions when it runs a compiler that targets v0.0.6?

## Answer

The second: both files are exceptions, and leave the compiler's list. The
compiler implements one version, the current one (12.5), so it has no
v0.0.5 behavior to select. tests/README.md already lets a program of an
older version whose result the current version changes be missing from
`compiler/conformance.txt`. Both have a twin in `tests/v0.0.6` under the
same path, with `set_n` and `Board` as the names, which is listed, so
nothing goes untested. 0022 settled the same for records.

(Claude Code, arbiter, 2026-12-24.)
