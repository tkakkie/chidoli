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
before their release.

An issue, "Held-back tests of v0.0.5", is opened before the first new program
is written. It has the **status** of the store, a number and a checksum, and
names no program. Its newest App comment that begins `Status:` counts, the
first being `Status: 0 -`. Every command but `pick` gets that status, or, for
`clear` and a second `take`, the one just printed and recorded.

This is the one exception to [Checkpoints](workflow.md#checkpoints), which
bring every result to GitHub. If the store is lost, the issue says so and
Antigravity writes programs for the same rules again.

## Writing the tests

Antigravity's prompt for new programs does not mention the experiment. When
such a run ends, Claude Code does this before anything else with its work,
also after the checkpoint:

1. It takes everything out of the index (`git reset`, which leaves the
   files), runs `pick`, and removes the lines of the programs it names from
   `interp/conformance.txt`.
2. `take` copies the programs to the store and prints the new status. If the
   store has another program of the same path, it refuses: Antigravity did
   not know of it, and the new one is renamed.
3. The new status is recorded in the issue, with `review pending` if round 1
   has not read the programs.
4. `clear`, with the new status, removes them from the worktree. `pick` then
   prints nothing, and only now is anything committed.

If a step is interrupted, it is run again with the same status: a status that
was not recorded does not count, and a program leaves the worktree only once
the store that is recorded has it.

What is left in the worktree then goes its usual way. Its pull request says
how many programs were held back.

Claude Code, and in tier H its subagent, review the held-back programs in a
**throwaway worktree**: detached, made for this, filled by `give`, never
committed from, and removed at the end. A program that must change is changed
there, by Antigravity or, for a nit, by Claude Code; `correct` then makes the
new store, and its status is recorded. Codex's review, which tier H asks for
on `test/`, comes after the release, in the pull request that brings them.

## Before each run of Codex

While the store exists, `scripts/run-agent.sh` runs Codex, for any task, only
with the recorded status in `CHIDOLI_HELD_BACK_STATUS`. It runs `check`
first, which passes only if the store has that status and a run in the
sandbox of Codex cannot read it. If it fails, Codex does not run (exit 5),
the experiment stops, and the maintainer is told in the issue, with
`needs-human`.

## The release

When the compiler passes every other program of the version, and before the
search for holes ([the loop](workflow.md#the-loop-for-one-version), step 4):

1. In a throwaway worktree of `main`, `give` copies the programs, and
   Claude Code adds all of them to `compiler/conformance.txt` and the run and
   stop tests among them to `interp/conformance.txt`. `go test ./tests` then
   runs each one and reports each that fails. The issue records how many were
   held back and which failed, before any fix.
2. For each failure Claude Code rules, as arbiter, whether it is a fault of
   the compiler, a wrong test or a gap in the specification, and counts the
   distinct faults.
3. The programs then go through ordinary `test/` pull requests, with the
   interpreter's list, and the fixes and the compiler's list through `impl/`
   ones. Nothing merges with a failing check. Once all of them are on
   `main`, the store is removed, and Codex runs without a status again.

The acceptance requires every program, as always.
