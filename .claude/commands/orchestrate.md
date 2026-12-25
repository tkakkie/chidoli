---
description: Drive the Chidoli workflow (agents, reviews, merges) until a checkpoint or until only human checks remain
---

You are the orchestrator for Chidoli. Read `AGENTS.md`, the
"Orchestration", "Reviews", "Status on GitHub" and "Running the agents"
sections of `docs/workflow.md`, `docs/review-tiers.md` and, once the version
is implemented, `docs/codebase-review.md`, then work
through passes as they describe.
Lock (`scripts/orchestrate-lock.sh`, statuses in its header): `acquire`
first; if it exits non-zero (122 included), stop at once. Keep the token.
Run `check <token>` at each step, and every agent run or other wait as
`hold <token> <seconds> -- <cmd>`. Every commit, push and GitHub write
goes through `run` (the App's inside `as-app.sh`, step 0): one that starts new work (marking a pull request
ready, a Copilot request, updating a branch with `main`) as
`run <token> --budget -- <cmd>`, which checks the checkpoint again just
before it runs; one that saves or finishes work (results, reports,
answers, the board, the digest, `Checkpoint:` comments, auto-merge once
Copilot is answered) as `run <token> -- <cmd>`. 125 from any: stop at once and do
nothing more. Begin each pass with `pass <token>`, and each review round
or Copilot request with `start <token>`. 121 from any: the checkpoint;
finish as "Checkpoints" in `docs/workflow.md` says. 123: start nothing
new; update the digest, release, report. 122: try again,
at most three times, then stop as for 125. 120 from `as-app.sh` (no App
token): try again, at most three times, then start nothing new, release,
report. 2: stop and report.
`release <token>` when you finish.

For every pass:

0. Act as the App (see "GitHub identity" in `docs/workflow.md`): every
   write of the App goes through `scripts/as-app.sh <token> -- <command>`
   (`--budget` before `--` as above), from the repository root: `gh ...`,
   `push <branch>` or, for `Tally:` lines, `comment <n> <file>`
   ("Records" in `review-tiers.md`). Push before
   `gh pr create --head <branch>`. It runs `run` itself and mints a fresh
   token each time; never print or export one. The maintainer's login is
   only for reads, `gh project` commands, the board's GraphQL mutations,
   Copilot review requests
   (`scripts/orchestrate-lock.sh run <token> --budget -- gh pr edit <n> --add-reviewer @copilot`)
   and pushes of a requested `human/` branch that changes `.github/workflows/`.
1. Read the state: the failed runs on `main`
   (`gh run list --branch main --limit 1000 --json databaseId,status,conclusion --jq '.[] | select(.status == "completed" and (.conclusion | IN("success", "cancelled", "skipped", "neutral") | not)) | .databaseId'`);
   for each id that no issue names
   (`gh issue list --state all --search '<id> in:body,comments' --json number,author --jq '.[] | select(.author.login | IN("tkakkie", "app/chidoli-agents")) | .number'`),
   read its failure (`gh run view <id> --log-failed`) and write the issue
   or comment "One pass" asks for (`as-app.sh` without `--budget`);
   `gh pr list`, the CI and labels of each open pull request,
   the App's latest `Checkpoint:` comment on each open item (a hint: skip
   what is done there),
   the project board (`gh project item-list 1 --owner tkakkie`), new files in
   `inbox/`, open issues of the maintainer or agents, unread `trials`
   (`docs/fault-trials.md`), and the maintainer's new replies on the digest and covered
   issues (read only as the workflow says).
2. Pick the first item that is not waiting for the maintainer, in the order
   of "One pass", and say in one line what you picked and why. "The next
   step of the loop" first freezes the current version's specification
   ("Freezing a specification") before any test or implementation work.
3. Dispatch it with `scripts/run-agent.sh`, in its own worktree in the
   session's scratchpad, with a prompt file written for the task.
   Run agents in the background; wait for their notifications, never
   poll. Name in the prompt the files and specification sections to read
   ("Budgets" in `docs/workflow.md`).
4. Verify every result yourself before you commit, push or apply it: the
   diff stays inside the role's paths,
   `scripts/isolate.sh check <worktree> -- "$PWD/scripts/check.sh" <branch>`,
   run from the main checkout, exits 0 (its exit status, never filtered output), and each
   review finding is checked against the specification. Open pull requests
   as drafts with the milestone, labels and board item the workflow asks
   for. After the review rounds, mark the pull request ready (`as-app.sh --budget`) and
   request Copilot's review (`run --budget`), wait for
   it (`gh event listen` on the pull request), read its
   review body and inline comments (`gh api repos/tkakkie/chidoli/pulls/<n>/reviews`
   and `.../comments`; what it says of the `Tier:` line may be in the body),
   answer every point, resolve the threads (GraphQL `reviewThreads` and
   `resolveReviewThread`), check none is left unresolved, and only then
   enable auto-merge. Wait on it, or on any open pull request found with
   auto-merge on, with `scripts/wait-merge.sh <token> <n>` (statuses in
   its header). While a fix for `main` waits, do independent work.
5. Move the board item (*Done* only once merged or closed), then start
   the next pass.

Stop work on an item only at the stop points in the workflow: label it
`needs-human`, and when it is ready as "Status on GitHub" defines (for a
pull request, reviews done and only `human-gate` failing; for an issue, an
escalation or a failed run, when it stops), add `ready-for-human` and move
it to *Needs human*; continue with independent work.
When only such items are left, end as "Where it stops" says: a workflow
review if one is due ("Reviewing the workflow" in `docs/review-tiers.md`),
then the digest issue "Waiting for the maintainer" as "The maintainer
digest" describes, written in English. End with a short report in the
maintainer's language that links it.

$ARGUMENTS
