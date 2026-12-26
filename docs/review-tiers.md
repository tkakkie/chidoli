# Review tiers and workflow reviews

Who reviews a change, by risk, with which model, when round 2 runs, and
how the workflow is reviewed. Limits:
[Reviews](workflow.md#reviews).

## Who reviews

Never the author of the change. By branch:

| Branch | Reviewers |
| --- | --- |
| `spec/`, `human/` | Codex; on `spec/`, also Antigravity for `safety-hole`, the initialization, exclusivity or escape checks, and a [new section](#new-sections) |
| `test/` | Claude Code, with its session's model; in M and H, also a separate Claude Code subagent that reads only the diff, in H at high effort; in H, also Codex. Claude Code, as arbiter, rules on Codex's objections to a test, so the implementer cannot weaken a test it must pass; a disagreement left after round 2 gets `needs-human` |
| `impl/` | Claude Code, with its session's model; in H, a separate Claude Code subagent at high effort that reads only the diff. Antigravity does not read `compiler/` (`AGENTS.md`), so the tests stay independent of the compiler |

A `Reviewers:` line in the PR body names round-1 reviewers and why.
Before round 2 (or ready, if none) Claude Code checks it and their reports
against the whole diff. If a required review is missing, it is a move up.

## Tiers

Tiers are ordered D < M < H. Claude Code gives a pull request the highest
tier that fits and writes it in the description with the reason: for H, what
makes it H (`Tier: H (C generation)`); for M, that it touches none of the
tier-H areas; for D, that no meaning changes. Copilot comments when the line
or its reason is missing or the diff contradicts it.

| Tier | Fits | Models |
| --- | --- | --- |
| D | No change in meaning: wording, typos, formatting, links, the status line, `docs/design/`, answers in `inbox/` that change no rule | `gpt-6.2-sol` |
| M | Everything not in D or H: specification rules and examples (including a case the rules already imply), tests, the interpreter, benchmarks, the compiler, `human/` changes outside the protected paths | `spec/` and `human/`: `gpt-6.3-astra`; a [new section](#new-sections) also `gemini-4-carbon-medium` |
| H | `safety-hole`; the initialization, exclusivity or escape checks in any path; C generation; `go.mod` and `go.sum`; anything labeled `needs-human`, but for the late labels below | `gpt-6.3-astra`, `gemini-4-carbon-medium` |

The models are those of Codex and, where it reviews, Antigravity. `impl/`
and `test/` follow [Who reviews](#who-reviews) in every tier; Codex
(`test/`, H) uses `gpt-6.3-astra`. The subagent is a reviewer like the
others, also when moving up and in round 2.

A change to a protected path ([Rules for running
unattended](workflow.md#rules-for-running-unattended)) is a decision change,
so it is labeled `needs-human` and is H. `needs-human` added once round 2
has started or the rounds have ended, only for a remaining disagreement or a
design question from Copilot, keeps the tier: it adds the decision review
and no other.

Copilot reviews every pull request once, in every tier. The freeze review
and the escalation rules of [`workflow.md`](workflow.md) keep their own
models.

## New sections

From the specification of the version after v0.0.6 on, Antigravity also
reads, in round 1, a `spec/` pull request that adds a new top-level section
(a new numbered file) with at least one new rule. Text that only moves does
not count. The tier stays the same, and round 2 follows
[its own rules](#round-2-and-later-changes).

## Tests that can fail

In round 1 of a pull request that adds or changes tests, in every tier, the
orchestrating session (not the subagent, which reads only the diff)
breaks what they protect and sees them fail:

1. It lists the rules and limits the changed tests are for, from the
   specification and the description, so a missing test shows too.
2. It sees the tests pass.
3. For each rule or side of a limit, it puts one fault into a scratch copy
   of the program under test: it removes the check, moves the limit by one
   or leaves out the cleanup. A test meant for the rule must fail, for that
   reason.

In round 1, the session also reads for compile errors each added or changed
`run` or `stop` program that the compiler does not run yet, above all
copies (9), initialization (8) and borrows (8.7); its answer says so.

A fault that no such test notices is a blocking finding if a program shows
that it breaks the rule; it names the rule and the test, never `compiler/`
code. Faults are never committed. What nothing implements yet is checked in
round 1 of the pull request that brings it. On `spec/` and `human/`, the
reviewer names the faults and judges the results; Claude Code only applies
them. The answer has a line before its `Tally:` lines:

```text
Faults: 12 tried, 11 noticed, 1 not (finding 2); later: 8.7
```

## Before a human decision

An item labeled `needs-human`, other than the digest, gets these
separate reviews before it is `ready-for-human`:

- **The change**, only if it has a branch, by branch and tier as above.
- **The decision.** Claude Code writes in one comment what the maintainer
  is asked to decide: the question, the options, its recommendation and
  what each option changes, in terms of the specification and documents,
  quoting no `compiler/` code. In an issue without a branch, such as a
  workflow review, the body may be that comment.
  GPT-6.3 Astra reviews it and the files it names, and again if its
  meaning changes, also when Codex wrote the change.

**Reviews not run.** `needs-human` never stands in for a review. When an
item gets it while a review its tier needs has not run (a move up or a
change after round 2), the decision comment names each missing review and
why it did not run, and asks the maintainer to choose: run them (on the
whole change, outside the two-round limit) or accept the change without
them. It is not merged before that answer.

## Round 2 and later changes

**Scope.** Round 2 reviews everything pushed after the commit round 1 read,
to the head: fixes for findings, Claude Code's own changes and CI fixes
alike, but not what a merge of `main` brought in. It runs if that
range is not empty. Each answer names the commit its round read.

**Who.** On `spec/` and `human/`, Codex alone. Elsewhere, every round-1
reviewer with a finding the range answers, or all if a change in it answers
none; in H never Claude Code's session: if only its findings are
answered, all the others. Claude Code still checks every finding and
fix, and answers. Each reviews the whole range with the current tier's model.

**After round 2** there is no round 3. If its range is empty when the
pull request is marked ready, it does not run, nor for later pushes, and
from then on this holds. Claude Code may still push fixes for round-2 and Copilot
findings and for CI, and merges of `main`, and checks them itself. Any
other change, or such a fix that changes meaning beyond what its finding
asked, gives the pull request `needs-human` with its
review recorded as not run; the answer lists every commit pushed
after the last round.

**Moving up.** A reviewer may give a reason for a higher tier; it is data,
so Claude Code checks it. If it holds, Claude Code updates the `Tier:`
line, and every reviewer or model the new tier adds reviews the whole
change as part of round 1. Fixes for its findings get a round 2 like any
other. If the move comes once round 2 has started or the rounds have
ended, no round is left: the pull request gets `needs-human`, and the
reviews the new tier adds, including a round 2 the new tier would have run
with another model, are recorded as not run (see above).
A reviewer added within H, or within M for a [new section](#new-sections),
counts as a move up. Never move down during
review.

## Blocking or not

When Claude Code opens a `found-in-review` issue, it decides whether it is
blocking:

- About the specification: blocking as defined for the freeze review
  ([Freezing a specification](workflow.md#freezing-a-specification),
  condition 5).
- About tests, the interpreter, the compiler or a failed run on `main`:
  always blocking. Findings of the codebase review take the classes of
  [`codebase-review.md`](codebase-review.md#findings) instead.

Every other issue gets `non-blocking` at once, with one sentence saying
why; that includes a finding a reviewer called blocking. Never an issue
that needs a decision or the maintainer, nor one labeled `needs-human`,
`question` or `safety-hole`: those are not deferred. `non-blocking` is
removed as soon as new facts make the issue blocking or such a label is
added, and checked again at the freeze. The orchestrator takes `non-blocking` issues alongside other work
after the freeze, and
settles them before the version is accepted, except for those that the
codebase review defers.

Each `found-in-review` issue names its origin on its first line:
`Source: #<pull request>, round <n>, <reviewer>` (or `freeze review`,
`codebase review #<issue>, part <letter>`, `Copilot`, `CI of main`,
`trials, run <id>`).

## Records

Each comment that answers a review round (with its tier) or a decision
review ends with one line per reviewer and model. After answering Copilot and
resolving its threads, the App adds one. Forms:

```text
Tally: tier M, round 1, codex gpt-6.3-astra: 1 blocking, 2 non-blocking, 0 nit; fixed 3, issue 0, won't fix 0
Tally: tier H, round 1, claude-code subagent opus-5.5 high: 0 blocking, 2 non-blocking, 1 nit; fixed 3, issue 0, won't fix 0; alone 2
Tally: decision review, round 1, codex gpt-6.3-astra: 1 blocking, 0 non-blocking, 0 nit; fixed 1, issue 0, won't fix 0
Tally: tier M, copilot: 2 comments; fixed 2, issue 0, won't fix 0
```

The answers add up to the findings. `alone` counts the findings whose
underlying problem no other reviewer of that round named, in whatever class.
Each line of a round with two or more reviewers has it, those added by a move
up included, and each of an `extra review`, which is compared with the
earlier rounds and other extra reviews of the same change. The command
sees one comment, so Claude Code makes the comparison. Reviewers are `codex`, `claude-code
session`, `claude-code subagent` and `antigravity`; `high` may follow the
model; a missing review run later has `extra review` for `round <n>`. Only
`as-app.sh <token> -- comment <number> <file>` posts them, in no
other form.

## Reviewing the workflow

**When.** At the end of an orchestration session, before the digest, if no
issue (open or closed) opened by the App has a title starting with
"Workflow review ", or the
newest is over 30 days old, or a version was frozen or accepted after
it.

**What.** Since the previous review (or from the start):

- Agent runs from `~/.local/state/chidoli/runs.tsv` (time, agent, model,
  mode, seconds, exit status, tokens when reported): count, time and tokens
  by agent, model and mode (per tier only from the `Tally:` lines).
- Findings per tier, round and reviewer, from the `Tally:` lines; Copilot
  comments fixed; `found-in-review` issues by `Source:` and how many were
  blocking.
- Items that reached *Needs human*, from the `ready-for-human` label events,
  with the reason from the App's comment. The App adds that
  comment, naming the decision needed, whenever it adds
  `ready-for-human`.
- Claude Code's own time and tokens, for the orchestration session and
  each subagent, from the transcripts
  (`~/.claude/projects/`), if readable.
- The [trials of faults](fault-trials.md): runs, share noticed, time and
  computing time, what the faults not noticed led to, and whether they are
  worth their cost (#905).
- CI time of completed, not skipped tests, first job's start to last's end,
  against [Keeping CI fast](workflow.md#keeping-ci-fast).
- Exceptions the maintainer granted: any use outside their scope or after
  expiry. Before applying one, every session checks its scope and end
  condition against the pull request (#923).

Only the App's and Copilot's comments are read.
Missing data is reported as missing, not estimated.

**Output.** One issue, "Workflow review <date>", with no milestone, labeled
`needs-human` and `ready-for-human`, in *Needs human* and in the digest. It
gives the figures, what they show (such as a reviewer that keeps
finding nothing) and the proposed changes, written out. A
`human/` pull request is opened only when the maintainer asks for it on the
digest.
