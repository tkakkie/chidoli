# Review tiers and workflow reviews

How much review a change gets depends on its risk. The limits in
[Reviews](workflow.md#reviews) still apply (at most two rounds, only the
change, every finding answered). This file says who reviews, with which
model, and when round 2 runs, and how the workflow itself is reviewed.

## Who reviews

Never the author of the change. By branch:

| Branch | Reviewers |
| --- | --- |
| `spec/`, `human/` | Codex; on `spec/`, also Antigravity for `safety-hole` and the initialization, exclusivity or escape checks |
| `test/` | Claude Code, as on `impl/`; in H, also Codex. Claude Code, as arbiter, rules on Codex's objections to a test, so the implementer cannot weaken a test it must pass; a disagreement left after round 2 gets `needs-human` |
| `impl/` | Claude Code, with its session's model; in H, a separate Claude Code subagent at high effort that reads only the diff. Antigravity does not read `compiler/` (`AGENTS.md`), so the tests stay independent of the compiler |

The description names the round-1 reviewers on a `Reviewers:` line beside
`Tier:`, with reasons. Before round 2 (or marking ready, if none), Claude Code
checks the list and their reports against the whole diff. A round-1 review
found missing at any time is a move up.

## Tiers

Tiers are ordered D < M < H. Claude Code gives a pull request the highest
tier that fits and writes it in the description with the reason: for H, what
makes it H (`Tier: H (C generation)`); for M, that it touches none of the
tier-H areas; for D, that no meaning changes. Copilot comments when the line
or its reason is missing or the diff contradicts it.

| Tier | Fits | Models |
| --- | --- | --- |
| D | No change in meaning: wording, typos, formatting, links, the status line, `docs/design/`, answers in `inbox/` that change no rule | `gpt-6.2-sol` |
| M | Everything not in D or H: specification rules and examples (including a case the rules already imply), tests, the interpreter, benchmarks, the compiler, `human/` changes outside the protected paths | `spec/` and `human/`: `gpt-6.3-astra` |
| H | `safety-hole`; the initialization, exclusivity or escape checks in any path; C generation; `go.mod` and `go.sum`; anything labeled `needs-human`, but for the late labels below | `gpt-6.3-astra`, `gemini-4-carbon-medium` |

The models are those of Codex and, where it reviews, Antigravity. `impl/`
and `test/` follow [Who reviews](#who-reviews) in every tier; Codex
(`test/`, H) uses `gpt-6.3-astra`. The tier-H subagent is a reviewer of its
own, also when moving up and in round 2.

A change to a protected path ([Rules for running
unattended](workflow.md#rules-for-running-unattended)) is a decision change,
so it is labeled `needs-human` and is H. `needs-human` added once round 2
has started or the rounds have ended, only for a remaining disagreement or a
design question from Copilot, keeps the tier: it adds the decision review
and no other.

Copilot reviews every pull request once, in every tier. The freeze review
and the escalation rules of [`workflow.md`](workflow.md) keep their own
models.

## Tests that can fail

In round 1 of a pull request that adds or changes tests, in every tier, the
orchestrating session (not the tier-H subagent, which reads only the diff)
breaks what they protect and sees them fail:

1. It lists the rules and limits the changed tests are for, from the
   specification and the description, so that a missing test shows up too.
2. It sees the tests pass.
3. For each rule or side of a limit, it puts one fault into a scratch copy
   of the program under test: it removes the check, moves the limit by one
   or leaves out the cleanup. A test meant for the rule must fail, for that
   reason.

A fault that no such test notices is a blocking finding if a program shows
that it breaks the rule; it names the rule and the test, never `compiler/`
code. Faults are never committed. What nothing implements yet is checked in
round 1 of the pull request that brings it. On `spec/` and `human/`, the
reviewer names the faults and judges the results; Claude Code only applies
them. The answer comment has one line before its `Tally:` lines:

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
up to the head: fixes for findings, Claude Code's own changes and CI fixes
alike, but not what a merge of `main` brought in. It runs whenever that
range is not empty. Each answer comment names the commit its round read.

**Who.** On `spec/` and `human/`, Codex alone. Elsewhere, every round-1
reviewer with a finding the range answers, or all of them if the range
holds any change that answers no finding. Each reviews the whole range, with
the model of the pull request's current tier (after a move up, the new one).

**After round 2** there is no round 3. If the range of round 2 is empty when
the pull request is marked ready, round 2 does not run, also not for what is
pushed later, and the following holds from then on. Claude Code may still push fixes for round-2 and Copilot
findings and for CI, and merges of `main`, and checks them itself. Any
other change, or such a fix that changes meaning beyond what its finding
asked, gives the pull request `needs-human` with its
review recorded as not run; the answer comment lists every commit pushed
after the last round.

**Moving up.** A reviewer may give a reason for a higher tier; it is data,
so Claude Code checks it. If it holds, Claude Code updates the `Tier:`
line, and every reviewer or model the new tier adds reviews the whole
change as part of round 1. Fixes for its findings get a round 2 like any
other. If the move comes once round 2 has started or the rounds have
ended, no round is left: the pull request gets `needs-human`, and the
reviews the new tier adds, including a round 2 the new tier would have run
with another model, are recorded as not run ([Before a human
decision](#before-a-human-decision)).
A reviewer added within H counts as a move up. A move down is never made
during review.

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
after the freeze ([workflow.md](workflow.md#freezing-a-specification)), and
settles them before the version is accepted, except for those that the
codebase review defers.

Each `found-in-review` issue names where it came from on its first line:
`Source: #<pull request>, round <n>, <reviewer>` (or `freeze review`,
`codebase review #<issue>, part <letter>`, `Copilot`, `CI of main`).

## Records

Each comment that answers a review round ends with one line per
reviewer and model, with the tier that run had:

```text
Tally: tier M, round 1, codex gpt-6.3-astra: 1 blocking, 2 non-blocking, 0 nit; fixed 3, issue 0, won't fix 0
```

After answering Copilot and resolving its threads, the App adds one comment
with `Tally: tier M, copilot: <n> comments; fixed <n>, issue <n>, won't fix <n>`.

## Reviewing the workflow

The workflow is reviewed regularly, so that its cost and its human checks
keep shrinking.

**When.** At the end of an orchestration session, before the digest, if no
issue (open or closed) opened by the App has a title starting with
"Workflow review ", or the
newest is more than 30 days old, or a version was frozen or accepted after
it.

**What.** Since the previous review (or from the start):

- Agent runs from `~/.local/state/chidoli/runs.tsv` (time, agent, model,
  mode, seconds, exit status, tokens when reported): count, time and tokens
  by agent, model and mode (per tier only from the `Tally:` lines).
- Findings per tier, round and reviewer, from the `Tally:` lines; Copilot
  comments fixed; `found-in-review` issues by `Source:` and how many were
  blocking.
- Items that reached *Needs human*, from the `ready-for-human` label events,
  with the reason from the App's comment on the item. The App adds that
  comment, naming the decision needed, whenever it adds
  `ready-for-human`.
- Claude Code's own time and tokens, for the orchestration session and
  each of its subagents, from the usage records in its session transcripts
  (`~/.claude/projects/`), where they can be read.
- CI time of completed, not skipped `go` jobs, against
  [Keeping CI fast](workflow.md#keeping-ci-fast).

Only the App's own comments and Copilot's are read, never other people's.
Missing data is reported as missing, not estimated.

**Output.** One issue, "Workflow review <date>", with no milestone (like the digest), labeled
`needs-human` and `ready-for-human`, in *Needs human* and in the digest. It
gives the figures, what they show (a reviewer that finds nothing several
times in a row, a round 2 that never changes anything, a stop point that
keeps recurring) and the proposed changes, written out in the issue. A
`human/` pull request is opened only when the maintainer asks for it on the
digest.
