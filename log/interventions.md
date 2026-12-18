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
| 2026-12-16 | v0.0.3 | judgment | Chose "Chidoli" as the official name of the language in prose, with everything typed staying lowercase (#224), and #117 as the first other work of v0.0.3; both start once v0.0.2 is accepted |
| 2026-12-17 | — | judgment | Decided the fifth workflow review (#251: 1 yes, 2a, 3 yes): new tests are seen to fail in review, the App turns on the merge once the maintainer has approved and removed `needs-human`, and `scripts/wait-merge.sh` counts only the newest run of a job |
| 2026-12-17 | — | judgment | Asked for a `human/` branch that changes `.github/workflows/labels.yml`, so that adding the role label no longer removes others such as `needs-human` (#253, A) |
| 2026-12-17 | v0.0.3 | judgment | Confirmed the syntax of v0.0.3 (#257, A) by asking in the orchestration session for its merge |
| 2026-12-17 | v0.0.3 | judgment | Approved #256 (the file lock and signals in Go) |
| 2026-12-17 | v0.0.3 | judgment | Approved #258 (the role label) |
| 2026-12-17 | v0.0.3 | judgment | Decided #211 (A): the safety checks stay on the syntax tree with a table of facts, without a separate IR. Added three conditions: the need is judged again before moves in v0.0.6, an earlier proposal is possible once a concrete need shows, and the design must not prevent a later IR or LLVM backend. Asked for the `human/` branch |
| 2026-12-17 | — | judgment | Approved #259 (the supervision of agent runs in Go) |
| 2026-12-17 | v0.0.3 | judgment | Approved #265 |
| 2026-12-17 | v0.0.3 | judgment | Decided #274 (B): checked index types are decided in v0.0.4, with its sample |
| 2026-12-17 | v0.0.3 | judgment | Extended D23 to external functions (#278, A, with five conditions): compared by replay, not exempt. Asked for the `human/` branch with D28, the pairs of the formatter in `tests/v0.0.3/16` and the quick reference in `AGENTS.md` |
| 2026-12-17 | v0.0.3 | judgment | Decided the workflow review #289 (1): #212 and #261 in two `human/` pull requests |
| 2026-12-17 | v0.0.3 | judgment | Approved #292 (A, nightly fuzzing of the formatter): Claude Code starts the nightly run by hand, and #294 is fixed before v0.0.3 is proposed for acceptance |
| 2026-12-17 | v0.0.3 | judgment | Decided #291 (B): three changes before approval (no endless wait on inherited output, a test of stopping within 20 seconds, a comment) |
| 2026-12-17 | v0.0.3 | judgment | Decided #291 (C): the three changes accepted, and a list that may be cut off (`ErrWaitDelay`) counts as a failed scan |
| 2026-12-17 | v0.0.3 | judgment | Decided #291 (A) and approved it at 60cd228: merged without another review or change |
| 2026-12-17 | v0.0.3 | judgment | Let Antigravity write tests with Claude models until 2026-12-20, each change also reviewed by Codex |
| 2026-12-17 | v0.0.3 | judgment | Decided #293 (A): the wait for the anchor is not shortened; the supervisor watches signals and its caller during it |
| 2026-12-17 | v0.0.3 | judgment | Approved #304, which carries out #293 |
| 2026-12-18 | v0.0.3 | judgment | Let Claude Code subagents stand in for Antigravity until 2026-12-20 on #215 and the tests of 10.9 and 17 to 19; each change also reviewed by Codex |
| 2026-12-18 | v0.0.3 | judgment | Widened the stand-in to all of Antigravity's work until 2026-12-20, under the same conditions |
| 2026-12-18 | v0.0.3 | judgment | Decided #329 (1): the slower compiler build accepted once, D26 and the slowdown rule unchanged, no package split for it |
| 2026-12-18 | v0.0.3 | dispatch | Started the nightly run on d4b3f0d by hand with `compare` on (#329) |
| 2026-12-18 | v0.0.3 | dispatch | Started the nightly run on d4b3f0d by hand with `compare` off, which set the baseline (#329) |
| 2026-12-18 | v0.0.3 | judgment | Decided that #216 waits for the codebase review |
| 2026-12-18 | v0.0.3 | judgment | Approved the fix of #306 on a `human/` branch with conditions (one deadline for the whole scan, no redesign of the anchor) |
| 2026-12-18 | — | judgment | Asked for this log to be brought up to date, with a larger size limit for it |
