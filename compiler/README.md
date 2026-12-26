# Compiler

The Chidoli compiler, written in Go. It emits C and builds it with the
C compiler in `CC`: Clang, the default, or GCC (§§12.2, 14.1).

## Packages

Section numbers refer to the [v0.1.0 specification](../spec/v0.1.0/README.md).

| Package | Rules |
| --- | --- |
| `lexer` | Source text, tokens and byte literals (§§2, 31) |
| `parser`, `ast` | Grammar and syntax tree (§3), including module syntax (§23) |
| `check` | Static semantics and diagnostics (§§4–14, 17, 19–31) |
| `cgen` | C translation and run-time support (§§5–7, 10–11, 14, 18–28, 30) |
| `cmd/chidoli` | Commands, diagnostic output, build and stack retry, record/replay, module loading (§§11–13, 16, 18, 23, 27) |
| `format` | Canonical layout (§16) |
| `internal/builtin` | Predeclared names and built-in signatures (§§4, 10, 20–22, 25, 28–29) |
| `internal/fuzzseed` | Seed inputs for compiler fuzz tests |

## Checker

| File | Rules |
| --- | --- |
| `check/arguments.go` | Argument modes, borrows, and whole columns and rows (§§6.20, 20.1, 21.10, 25.2, 26.2) |
| `check/body.go` | Local scopes, statements, fields, and indexing (§§4, 6.11–6.13, 7) |
| `check/body_calls.go` | Function calls, allocation, and built-ins (§§6.14, 6.20, 7.4, 10, 20–22, 25–28) |
| `check/borrows.go` | Borrow lifetimes and overlap (§8) |
| `check/check.go` | Declaration and type checking, including type position and name rules (§§4–5, 13.3) |
| `check/column_loops.go` | Column loop optimization plans (§21.9) |
| `check/composite.go` | Constant calls, conversions, and aggregate literals (§§5.13–5.15, 6.14–6.19, 10, 21.5) |
| `check/dependencies.go` | Type and constant dependency ordering and cycles (§§5.4, 6.10, 24.6) |
| `check/diagnostics.go` | Checker phase order and diagnostic selection and recovery (§§13.3, 17) |
| `check/eval.go` | Constant evaluation and stops (§§6.9–6.10, 11) |
| `check/expr.go` | Expression typing, operators, constant contexts, and copy checks (§§6, 9) |
| `check/external.go` | C-facing signatures and type restrictions (§§19, 27) |
| `check/flow.go` | Initialization, control flow, and frame accounting (§§8, 11.3) |
| `check/generic.go` | Generic declaration and type instance checking (§24) |
| `check/generic_cycles.go` | Type dependencies, and growing type and function cycles (§§5.4, 24.7) |
| `check/generic_functions.go` | Generic function calls, bodies and limits (§§24.3–24.6) |
| `check/generic_layout.go` | Specialized layout and copy classification (§§5.6, 9, 24.6) |
| `check/generic_uses.go` | Reachable generic uses, their budgets and column types (§§12.6, 24.6, 24.8) |
| `check/index_checks.go` | Bounds checks and loop counter proofs (§§12.10, 30.2) |
| `check/inference.go` | Type argument inference and argument order (§§24.4–24.5) |
| `check/lanes.go` | Lane and mask types, operators and transfers (§28) |
| `check/layout.go` | Type sizes, alignment, the limit of columns and layout notices (§§5, 12, 14.3, 21.2) |
| `check/literals.go` | Literal typing, default types, and folded minus (§§6.1–6.3, 31) |
| `check/maps.go` | Map types and map and pool row types (§§20.1, 25) |
| `check/match.go` | Match patterns and exhaustiveness (§7.10) |
| `check/modules.go` | Imported names, public interfaces and external declarations (§23) |
| `check/noalloc.go` | No-allocation checks on the call graph (§29) |
| `check/notices.go` | Copy, remaining-check and layout reports (§§9, 12, 24.8) |
| `check/owners.go` | Resource ownership across control flow (§26) |
| `check/program.go` | Types and checked program facts used by C generation (§14) |
| `check/ranges.go` | Integer interval calculations for proofs (§30) |
| `check/runtime_checks.go` | Arithmetic and conversion check planning (§§11, 12.10, 30) |
| `check/transfers.go` | Resource transfers and propagation within a statement (§26.4) |
| `check/vectors.go` | Vector types, operators, built-ins and swizzles (§22) |

## C generator

| File | Rules |
| --- | --- |
| `cgen/cabi.go` | C type names, declarations and signatures (§§19, 27.2, 27.5–27.6) |
| `cgen/ccolumns.go` | Column layout, access, borrows and loop functions (§21) |
| `cgen/cgen.go` | Translation entry point, declarations, statements, functions, and loops over columns (§§11, 14, 19, 21.9, 23–24) |
| `cgen/clanes.go` | Lane and mask operators and memory transfers (§28.6) |
| `cgen/cleave.go` | Scope exits, deferred calls and propagation (§§7.11–7.12, 14.15) |
| `cgen/cmap.go` | Typed map helpers and built-in calls (§25) |
| `cgen/cops.go` | Operand evaluation, expressions, checked operations and built-in calls (§§6, 10, 14, 30) |
| `cgen/cplace.go` | Place loads, stores and addresses (§§6, 14, 21) |
| `cgen/cpool.go` | Pool built-in calls (§20) |
| `cgen/crecord.go` | External call tracing and resource values (§§18, 19.5, 27) |
| `cgen/cruntime.go` | Embedded runtime, entry point and stop locations (§§11, 14.8, 14.12, 18, 23, 27.5) |
| `cgen/csymbols.go` | Runtime symbol tracking for stack reports (§§11.8, 14) |
| `cgen/ctagged.go` | Tagged types, case values and match translation (§§5.13–5.14, 7.10, 14) |
| `cgen/cvector.go` | Vector operators, swizzles and built-ins (§22) |
| `cgen/header.go` | External C header output (§27.6) |
| `cgen/inline.go` | Choice of the functions that the first compilation inlines (§11.8) |
