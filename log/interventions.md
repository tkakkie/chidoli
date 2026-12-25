# Human interventions

Every time the maintainer acts, one row is added. `dispatch` means starting an
agent run with no judgment; `judgment` means a decision.

| Date | Version | Kind | What and why |
| --- | --- | --- | --- |
| 2026-12-13 | — | judgment | Chose the name (chidoli), the license (MIT) and the public-content policy; set up the repository |
| 2026-12-13 | — | judgment | Turned on branch protection for `main` (PRs and CI required, also for admins) |
| 2026-12-13 | — | judgment | Turned on "Allow auto-merge" for the repository |
| 2026-12-13 | — | judgment | Required a review by two other AIs before any human review |
| 2026-12-13 | — | judgment | Adopted the review limits, Copilot as an advisor, labels, milestones, a project board and auto-merge |
| 2026-12-13 | — | judgment | Updated the Codex CLI so GPT-6.3 Astra can run |
| 2026-12-13 | — | dispatch | Added the `project` scope to the GitHub CLI so the project board could be created |
| 2026-12-13 | — | judgment | Asked Claude Code to orchestrate the agents until a human check is needed |
| 2026-12-13 | — | judgment | Chose draft pull requests with one Copilot review when ready, and required resolved review threads before merging |
| 2026-12-13 | — | judgment | Required up-to-date branches and squash merges, deleted merged branches, and added the `human-gate` check for `needs-human` |
| 2026-12-13 | — | judgment | Chose a GitHub App (`chidoli-agents`) as the orchestrator's identity, and code-owner approval for protected paths |
| 2026-12-13 | — | dispatch | Created the GitHub App, stored its private key outside the repository and installed it on chidoli |
| 2026-12-13 | — | judgment | Adopted budgets for documents and CI: what each agent reads, size limits, archives per version, a local check script, skipping Go steps on document-only changes, a five-minute CI budget, standard-library-only dependencies, pull request size, deterministic tests and a cost record |
| 2026-12-14 | — | judgment | Approved the budgets for documents and CI with two fixes: skip Go checks only for files known to be pure documents, and separate the five-minute target from the ten-minute timeout |
| 2026-12-14 | — | judgment | Asked for compile and build time targets (D26) |
| 2026-12-14 | — | judgment | Asked for fewer human checks: specifications freeze on fixed conditions, one digest issue, and a daily scheduled orchestration; approved it with two fixes (a lock that survives long waits and lost ownership, and freeze checks limited to well-formed inbox files) |
| 2026-12-14 | — | judgment | Re-reviewed #15: found that `timeout` in `run-agent.sh` let agents escape the lock's process cleanup, and asked that no agent survive a lost lock, a time limit or a crash, with tests through the real `run-agent.sh` on macOS and Linux |
| 2026-12-14 | — | judgment | Adopted three proposals of the first workflow review (#34): record Antigravity's tokens, act on the exit status of `scripts/check.sh`, and give round 2 of tier-H `spec/` pull requests the whole changed sections as context |
| 2026-12-14 | — | judgment | Decided how issues are closed (#43): the App closes a decided issue once what was decided has merged as decided, hides its own old digest comments, and closes `found-in-review` issues already settled; when in doubt, issues stay open |
| 2026-12-15 | — | judgment | Chose a lighter model for Antigravity's round 2 in tiers M and H (`gemini-4-neon-medium`): round 2 checks only what was pushed after round 1, and Gemini 4 Carbon cost the most time and credits |
| 2026-12-15 | — | judgment | Moved the review of `test/` from Codex to Claude Code, with Codex (GPT-6.3 Astra) as a second reviewer in tier H: the implementer no longer decides on tests it must pass |
| 2026-12-15 | — | judgment | Asked for a script that waits for an auto-merged pull request and updates it when it falls behind `main`, after #50 stalled there unnoticed |
| 2026-12-15 | — | judgment | Asked for changes to #54: no branch update once the time limit or the ten-hour budget has run out, checked just before the write; this time only, skipped further AI review of the fix (Codex, Antigravity, Copilot) and kept the human review |
| 2026-12-15 | — | judgment | Asked for a scheduled orchestration every 30 minutes whose sessions end at a checkpoint (two hours or five passes), so that no session's context grows long |
| 2026-12-15 | — | judgment | Approved #89's direction and asked for changes: the lock script decides the checkpoint, nothing new starts after it, the ten-hour budget stays as a safety net, the end and digest rules match, and the next session resumes without repeating a step; this time only, skipped further AI review of the fix (Codex, Antigravity, Copilot) and kept the human review |
| 2026-12-15 | — | judgment | Asked for changes to #89 again: the fifth pass runs in full and only the sixth is refused, and an old checkpoint comment never repeats a finished step; this time only, skipped further AI review of the fix (Codex, Antigravity, Copilot) and kept the human review |
| 2026-12-15 | — | judgment | Approved #89's design and asked that GitHub writes that start new work use `run --budget` and those that save or finish work plain `run`; accepted the written rule against repeating steps from old checkpoint comments; this time only, skipped further AI review of the fix (Codex, Antigravity, Copilot) and kept the human review |
| 2026-12-15 | — | judgment | Adopted two proposals of the second workflow review (#93): every pass reads the CI runs on `main`, and each `Tier:` line gives its reason, checked by Copilot; kept Gemini 4 Neon for Antigravity's round 2 in tier H, to be compared again later |
| 2026-12-15 | — | judgment | Asked to keep the code in Go, shell and C: the low-level script parts move to Go after v0.0.1 (#117), and a rule with an automatic check covers new code |
| 2026-12-15 | — | judgment | Approved #116; approved the design of #115 and asked that its push send only the named branch, no tags or submodules, with a test; this fix only, without another AI review |
| 2026-12-15 | — | judgment | Approved #120 (the rule on languages with its check) and #122 (the nightly checks and benchmarks) |
| 2026-12-16 | — | judgment | Asked for the README to be brought up to date after v0.0.1 |
| 2026-12-16 | — | judgment | Asked for less use of Antigravity, whose weekly allowance runs short: Codex alone reviews every decision comment and most `spec/` and `human/` changes, and Gemini 4 Hydrogen for routine conformance tests |
| 2026-12-17 | — | judgment | Decided the fifth workflow review (#251: 1 yes, 2a, 3 yes): new tests are seen to fail in review, the App turns on the merge once the maintainer has approved and removed `needs-human`, and `scripts/wait-merge.sh` counts only the newest run of a job |
| 2026-12-17 | — | judgment | Asked for a `human/` branch that changes `.github/workflows/labels.yml`, so that adding the role label no longer removes others such as `needs-human` (#253, A) |
| 2026-12-17 | — | judgment | Approved #259 (the supervision of agent runs in Go) |
| 2026-12-18 | — | judgment | Asked for this log to be brought up to date, with a larger size limit for it |
| 2026-12-25 | v0.0.7 | judgment | Confirmed the syntax of v0.0.7 (#818, all seven questions A; D32), and asked for this record, the update of the roadmap, the specification and the optimization |
| 2026-12-25 | v0.0.7 | judgment | Decided the thirteenth workflow review (#817: 1A, 2A): tests are no longer held back from the implementer; the slowest CI job is split if at least 5 of the next 40 timed pull-request runs take over 300 s |
| 2026-12-25 | v0.0.7 | judgment | Approved #822 (D32) and #824 (tests are no longer held back) |
| 2026-12-25 | v0.0.7 | judgment | Decided #112 (A): no new wrapping integer type, since the functions for wrapping arithmetic exist and the safety of integer arithmetic and the brevity of the specification are to be kept; the goals of D19 are still measured and reported, checks proved needless are still removed, and a type is considered again if a concrete need arises; asked that the issue be closed and the freeze of the specification go on |
| 2026-12-25 | v0.0.7 | judgment | Agreed to a `human/` pull request that archives the rows of v0.0.6 and says in the README that it is accepted |
| 2026-12-25 | v0.0.7 | judgment | Decided the fourteenth workflow review (#845): the workflow stays as it is, with the added reviews by Antigravity and the reviews before a freeze, and the slowest CI job is split on the condition of #817; agreed to closing the issue |
| 2026-12-25 | — | judgment | Decided #905 (A and B): one check for each kind of finding that comes back, and trials of faults in nightly runs of their own, with the conditions listed there |
