# Review tiers and workflow reviews

How much review a change gets depends on its kind. The limits in
[Reviews](workflow.md#reviews) still apply (at most two rounds, only the
change, every finding answered). This file says who reviews, with which
model, and when round 2 runs. It also says how the workflow itself is
reviewed.

## Tiers

Claude Code picks the tier when it opens the pull request, writes it in the
description (`Tier: S1`), and uses the highest tier that fits. A review
that finds a reason for a higher tier moves the pull request up for the
rounds still to come.

| Tier | Kind of change | Round 1 | Round 2 |
| --- | --- | --- | --- |
| S1 | Specification clarification: wording, examples, an anchor or a case the rules already imply; no new rule, no new error code, documents only | One reviewer, Codex and Antigravity in turn | Only if round 1 found something blocking; the same reviewer |
| S2 | Any other specification change: a new rule or error code, a changed behavior | Codex and Antigravity | Fixes only; the reviewer whose findings they answer |
| T | Tests, the reference interpreter, benchmarks (written by Antigravity) | Codex: is every test within the specification, does it name its rule, is it deterministic | Fixes only |
| I | Compiler (written by Codex) | Antigravity: programs that slip past the checks, undefined behavior in the generated C, missing failures on unexpected node kinds | Fixes only |
| H | `safety-hole`, the initialization, exclusivity or escape checkers, or anything labeled `needs-human` (syntax, a decision, a protected path) | Codex and Antigravity | Codex and Antigravity |

Models:

| Tier | Codex | Antigravity |
| --- | --- | --- |
| S1, T, I | `gpt-6.2-sol` | `gemini-4-neon-medium` |
| S2, H | `gpt-6.3-astra` | `gemini-4-carbon-medium` |

Copilot reviews every pull request once, in every tier. The freeze review
and the escalation rules of [`workflow.md`](workflow.md) keep their own
models.

## Blocking or not

Claude Code decides when it opens a `found-in-review` issue whether it is
blocking, with the definition of the freeze review: a contradiction, a gap
that leaves behavior or an error code open, a safety hole, or anything that
needs a syntax or decision change. Every other finding gets `non-blocking`
at once, so findings about findings do not hold up a freeze.
`non-blocking` is never added to a `needs-human`, `question` or
`safety-hole` issue.

## Reviewing the workflow

The workflow is reviewed regularly, so its cost and its human checks keep
shrinking.

**When.** At the end of an orchestration session, before the digest, if the
last workflow review is more than 30 days old, or a version was frozen or
accepted since then. The last one is the newest issue titled
"Workflow review".

**What.** Claude Code collects, since the last review:

- Agent runs from `~/.local/state/chidoli/runs.tsv`: count, time and tokens
  by agent, model and mode.
- For each merged pull request: its tier, the findings per round and
  reviewer (blocking, non-blocking, nit, and how many were *won't fix*), and
  Copilot's comments that were fixed.
- `found-in-review` issues opened, by source, and how many were blocking.
- Items that reached *Needs human*, and why.
- CI time per pull request against the budget in
  [Keeping CI fast](workflow.md#keeping-ci-fast).

**Output.** One issue, "Workflow review <date>", labeled `needs-human`, with
the figures, what they show (for example, a reviewer whose rounds found
nothing for several pull requests in a row, a tier whose round 2 never
changes anything, a stop point that keeps recurring), and proposed changes.
Each proposed change to a protected path comes as a `human/` pull request
labeled `needs-human`, linked from the issue and the digest. The maintainer
decides; nothing changes before that.
