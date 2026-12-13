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
- Codex: GPT-6.2 Sol (`gpt-6.2-sol`). After three failures on the same
  test, hand over to GPT-6.3 Astra (`gpt-6.3-astra`, Codex CLI 0.177 or
  later). The initialization checker and the exclusivity/escape
  checkers start with Astra.
- Antigravity: Gemini 4 Neon (`gemini-4-neon-medium`), with Hydrogen as the
  executor. Medium effort or lower. Reviews before a human review use
  Gemini 4 Carbon (`gemini-4-carbon-medium`).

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

## Reviews

Reviews look for problems; tests and CI still decide pass or fail. To keep
reviews from going on forever:

- **At most two rounds per pull request or issue.** Round 1 reviews the
  change. Round 2 checks only the fixes made for round 1. The labels
  `review: round 1` and `review: round 2` record where a pull request is.
- **Only the change is reviewed.** A problem outside the diff is not fixed in
  the same pull request: it becomes a new issue labeled `found-in-review`,
  with the milestone of the version it belongs to.
- **Every finding gets one answer** from the author: *fixed* (with the
  commit), *issue* (with the issue number), or *won't fix* (with the reason).
- **Nits stop at Claude Code.** Wording, naming and style that neither the
  specification nor the canonical layout settle are decided once by Claude
  Code, without another round.
- **After round 2**, a remaining disagreement gets the `needs-human` label and
  waits for the maintainer.

Before anything reaches the maintainer for one of the three human
responsibilities, round 1 is a review by Codex (GPT-6.3 Astra) and by
Antigravity (Gemini 4 Carbon), as described at the top.

**GitHub Copilot** reviews every pull request once, automatically (a
repository ruleset requests it when the pull request is opened; it does not
review again on each push). It is an advisor with a different angle: English,
typos, broken links, and obvious slips inside the diff. Its comments never
block a merge and do not count as a review round. The author answers them
like any other finding, and a design question goes to the next round
instead. Its instructions are in
[`.github/copilot-instructions.md`](../.github/copilot-instructions.md).

## Status on GitHub

- **Milestones** are versions (`v0.0.1` … `v0.1.0`). Every issue and pull
  request gets the milestone of the version it belongs to.
- **Labels** say who and what: `role: spec`, `role: test`, `role: impl` and
  `role: human` are added automatically from the branch prefix;
  `needs-human`, `escalated`, `safety-hole`, `found-in-review`,
  `change-request`, `question`, and the review-round labels are added by
  whoever finds the situation.
- **Auto-merge** (squash) is enabled on every pull request when it is
  opened, so it merges as soon as CI passes — except pull requests labeled
  `needs-human`, which wait for the maintainer. A specification pull request
  that needs syntax confirmation, and anything that needs a decision, is
  labeled `needs-human`.
- The **project board** ([chidoli](https://github.com/users/tkakkie/projects/1))
  shows every issue and pull request by status: To do, In progress,
  In review, Needs human, Done. Whoever opens an issue or pull request adds
  it (`gh project item-add 1 --owner tkakkie --url <url>`) and moves it as
  its state changes; merged and closed items go to Done.

## Running the agents

Claude Code starts the other agents from the command line, in a separate
worktree, with the prompt in a file:

```text
codex exec -m <gpt-6.2-sol|gpt-6.3-astra> -c 'approval_policy="never"' \
  -s <read-only|workspace-write> -o <scratch>/report.md \
  "$(cat <scratch>/prompt.md)" < /dev/null > <scratch>/log.txt 2>&1

agy -p "$(cat <scratch>/prompt.md)" --model <model-id> \
  --dangerously-skip-permissions --print-timeout 3600s \
  --output-format text < /dev/null > <scratch>/report.md 2>&1
```

Reviews use `-s read-only` for Codex. `agy` has no read-only mode (its
`--mode plan` stops after making a plan), so review prompts forbid edits and
reviews run in a throwaway worktree.

## Who starts the agents

Claude Code starts Codex and Antigravity runs with the commands above. The
maintainer may also start runs. Interventions are logged in two kinds:

- **dispatch**: starting an agent run with no judgment involved.
- **judgment**: one of the three human responsibilities above, or anything
  else that required a decision.

A run that Claude Code starts on its own is not a human intervention. The
number of judgment interventions is the main result of the experiment.
