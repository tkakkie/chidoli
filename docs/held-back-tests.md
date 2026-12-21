# Tests held back from the implementer

An experiment for v0.0.5 only, decided on #577: about one in five of the
version's new conformance programs is kept from Codex until its work is done.
How many fail then says how far the compiler follows the specification, and
not only the tests it saw. The next workflow review reports the result and
asks whether to go on.

## The rule

[`scripts/held-back.sh`](../scripts/held-back.sh) picks the programs, by a
number made from the path of each, so the choice does not depend on what they
test or on when they were written. A program carried over from v0.0.4 is
never held back, since the implementer has seen it.

The programs are kept in a store outside the repository, on the maintainer's
Mac. They reach no commit, branch, pull request, issue or prompt of Codex
before their release. An issue, "Held-back tests of v0.0.5", has the
**status** of the store, a number and a checksum, and names no program. Its
newest App comment that begins `Status:` counts; every command that needs the
status gets that one.

This is the one exception to [Checkpoints](workflow.md#checkpoints), which
bring every result to GitHub. If the store is lost, the issue says so and
Antigravity writes programs for the same rules again.

## Writing the tests

Antigravity's prompt for new programs does not mention the experiment. When
such a run ends, before anything else is done with its work, also after the
checkpoint:

1. `pick` names the programs. Claude Code removes their lines from
   `interp/conformance.txt` and anything staged from the index.
2. `take` moves them to the store. The new status is recorded at once, with
   `review pending` if round 1 has not read them.

What is left in the worktree then goes its usual way. Its pull request says
how many programs were held back.

Claude Code, and in tier H its subagent, review the held-back programs in a
**throwaway worktree**: detached, made for this, filled by `give`, never
committed from, and removed at the end. A program that must change is changed
there, by Antigravity or, for a nit, by Claude Code; `take` then replaces it
in the store and the new status is recorded. Codex's review, which tier H
asks for on `test/`, comes after the release, in the pull request that brings
them.

## If a take is interrupted

Every other command refuses then. In the directory of the store, `store` is
complete if it is there; if not, `old` is the store before, and is renamed to
`store`. Then `next` and `old` are removed. The programs of the run are in
the store or still in the worktree. Claude Code compares `status` with the
recorded one, records the new one with the reason, and runs `take` again.

## Before each run of Codex on the compiler

`check` passes only if the store has the recorded status and a run in the
sandbox of Codex cannot read it. If it fails, no run of Codex starts, the
experiment stops, and the maintainer is told in the issue, with
`needs-human`.

## The release

When the compiler passes every other program of the version, and before the
search for holes ([the loop](workflow.md#the-loop-for-one-version), step 4):

1. In a throwaway worktree of `main`, `give` restores the programs, and
   Claude Code adds all of them to `compiler/conformance.txt` and the run and
   stop tests among them to `interp/conformance.txt`. `go test ./tests` then
   runs each one and reports each that fails. The issue records how many were
   held back and which failed, before any fix.
2. For each failure Claude Code rules, as arbiter, whether it is a fault of
   the compiler, a wrong test or a gap in the specification, and counts the
   distinct faults.
3. The programs then go through ordinary `test/` pull requests, with the
   interpreter's list, and the fixes and the compiler's list through `impl/`
   ones. Nothing merges with a failing check.

The acceptance requires every program, as always.
