# Tests held back from the implementer

An experiment for v0.0.5 only, decided on #577: about one in five of the
version's new conformance programs is kept from Codex until its work is done.
How many fail then says how far the compiler follows the specification, and
not only the tests it saw. The next workflow review reports the result and
asks whether to go on.

## The rule

[`scripts/held-back.sh`](../scripts/held-back.sh) picks the programs, by a
number made from the path of each, so the choice does not depend on what they
test, on who wrote them or on when. A program carried over from the version
before is never held back, since the implementer knows it.

## Writing the tests

1. Antigravity writes the tests as usual. Its prompt does not mention the
   experiment.
2. Before anything of its work is committed, Claude Code runs
   `scripts/held-back.sh pick <version> <worktree>`, reviews the programs it
   names together with the others as round 1 of tier M or H asks, removes
   their lines from `interp/conformance.txt` and runs `take`. They reach no
   commit, branch, pull request, issue or prompt before their release.
3. Tier H asks for Codex on `test/`. Its review of the held-back programs
   comes after their release, in their own pull request. The pull request
   that they came from says how many programs were held back.
4. A finding about a held-back program is fixed in the store by Antigravity,
   in a worktree that has the program again, or by Claude Code if it is a
   nit; `status` is recorded again.
5. After every change, an App comment on the issue "Held-back tests of
   <version>" gives the output of `status`: the number and a checksum. It
   names no program.

This is the one exception to
[Checkpoints](workflow.md#checkpoints), which bring every result to GitHub.
The store is only on the maintainer's Mac, so it can be lost with it; the
programs are then written again.

## Before each run of the implementer

`scripts/held-back.sh check <version> <number> <checksum>`, with the last
recorded status, passes only if the store is unchanged and a run in the
sandbox of Codex cannot read it. If it fails, no run of Codex starts, the
experiment stops and the maintainer is told in the issue, with `needs-human`.

## The release

When the compiler passes every other program of the version, and before the
search for holes ([the loop](workflow.md#the-loop-for-one-version), step 4):

1. `give` copies the programs into a worktree of `main`, and Claude Code runs
   them with the compiler and the interpreter there. The issue records how
   many were held back and which failed.
2. For each failure Claude Code rules, as arbiter, whether it is a fault of
   the compiler, a wrong test or a gap in the specification, and counts the
   distinct faults.
3. The programs then go through ordinary `test/` pull requests, and the fixes
   and the compiler's list through `impl/` ones. Nothing merges with a
   failing check.

The acceptance requires every program, as always.
