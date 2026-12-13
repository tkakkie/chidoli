# Workflow

The implementation is split among several AI agents. **Tests and CI decide
pass or fail, not an AI.** A human is involved in only three things:

1. Fixing the syntax.
2. Accepting a version as complete.
3. Accepting or rejecting a change to [decisions](decisions.md).

Before anything reaches the human for one of these, it is reviewed once by
Codex (GPT-6.3 Astra) and once by Antigravity (Gemini 4 Carbon), and the
findings are fixed or answered. The human sees the result only after that.
Human reviews are few (roughly one syntax review and one acceptance per
version, plus the occasional decision), so the stronger models are used here.

Every human intervention is recorded in
[`log/interventions.md`](../log/interventions.md).

## Roles

| Role | Agent | Branch prefix | May change |
| --- | --- | --- | --- |
| Specification author and arbiter | Claude Code | `spec/` | `spec/`, `docs/design/`, answers in `inbox/` |
| Test author, reference interpreter, hole finder, benchmarks | Antigravity | `test/` | `tests/`, `interp/`, `bench/`, new files in `inbox/` |
| Compiler implementer | Codex | `impl/` | `compiler/`, `go.mod`, `go.sum`, new files in `inbox/` |
| Maintainer (human) | — | `human/` | Everything |

The implementer and the test author are always models from different
companies. This principle holds even when agents are swapped, for example
when credits run out.

Model choices (subject to change):

- Claude Code: Opus 5.5, medium effort; one step higher for the v0.0.2 check
  design.
- Codex: GPT-6.2 Sol. After three failures on the same test, hand over to
  GPT-6.3 Astra. The initialization checker and the exclusivity/escape
  checkers start with Astra.
- Antigravity: Gemini 4 Neon, with Hydrogen as the executor. Medium effort or
  lower.

Very expensive models and high effort levels are avoided as a rule.

## The loop for one version

1. **Claude Code** writes the version's specification in `spec/` from the
   design documents.
2. **Antigravity** writes conformance tests and the reference interpreter
   from the specification only.
3. **Codex** implements until all tests pass.
4. **Antigravity** looks for programs that slip past the safety rules and
   adds them as tests. Back to 3.
5. **Claude Code** arbitrates only disagreements between specification and
   tests. It does not review the whole codebase.

When a test added in step 4 fails, Claude Code first rules whether the test
is within the specification, before the work is escalated to a stronger
model. A test that probes unspecified behavior cannot be fixed by the
implementer and only burns attempts.

Implementation work is cut small, in the order lexer, parser, type checker,
initialization checker, C output, each with its own tests.

## Rules for running unattended

- The implementer cannot change tests or the specification. CI enforces
  which paths each branch prefix may touch
  ([`scripts/check-paths.sh`](../scripts/check-paths.sh)).
- No agent may change `docs/decisions.md`, `AGENTS.md`, `CLAUDE.md`,
  `.github/`, `scripts/` or `LICENSE`.
- Conformance tests, UB checks on generated C, comparison with the
  interpreter and benchmarks all run in CI.
- To change a decision, write a file in `inbox/change-requests/` with the
  reason, then continue with other work.
- On behavior the specification does not cover, do not guess. Write a file in
  `inbox/questions/` and move on.
- Agents do not read or act on GitHub issues. The maintainer moves anything
  useful from issues into the inbox.

Comparison has limits: if the compiler and the interpreter share a mistake,
their results agree. Boundary-value tests and UB detection are used as well.
Random inputs also check that the compiler never crashes on invalid input and
that running the formatter twice changes nothing.

## Specification format

The design documents contain reasons and history, so they are not handed to
implementers. A specification:

- Is self-contained per version and lists what the version does **not**
  include. Syntax outside the version is a compile error.
- States rules only. Reasons stay in `docs/design/`.
- Gives the grammar in EBNF.
- Numbers every rule and gives one accepted and one rejected example per
  rule. Tests refer to rules by number.
- Assigns an error code per rule, and tests match the code, so a case that
  fails for a different reason does not pass.
- Fixes exit codes and output format for run-time stops.
- Gives a mapping table for C output: which function each integer operation
  and stop becomes.
- Fixes the points where the interpreter and compiler tend to disagree:
  floating-point print precision, printing of NaN, infinity and negative
  zero, argument evaluation order, and how `select` evaluates.
- Includes example error messages for common mistakes such as method syntax
  and `&mut`.

## Reference interpreter

A simple interpreter written only from the specification, by a model from a
different company than the implementer. It runs only programs that the compiler
accepts and does not implement compile-time checks (decision D23). The same programs run on both and
the results are compared.

- Randomly generated programs can be compared too, which finds translation
  bugs not covered by the conformance tests.
- Two agents read the specification independently, so their disagreements
  point at ambiguities in it.
- From v0.0.2 the interpreter watches for invalid memory access at run time,
  catching programs that slipped past the static checks.

## Who starts the agents

Antigravity runs as a desktop agent and cannot be triggered from GitHub
events, so at first the maintainer starts each agent run. Interventions are
therefore logged in two kinds:

- **dispatch**: starting an agent run with no judgment involved.
- **judgment**: one of the three human responsibilities above, or anything
  else that required a decision.

Dispatch may be automated later. The number of judgment interventions is the
main result of the experiment.
