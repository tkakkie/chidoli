# Tests held back from the implementer

About one in five of a version's new conformance programs is kept from Codex
until its work is done. How many fail then says how far the compiler follows
the specification, and not only the tests it saw. The experiment began with
v0.0.5 (#577), where none of 47 failed (#611). It goes on in v0.0.6 only
(#665), because resources and moves matter so much there. The workflow review
after v0.0.6 is accepted reports the result and [the effort](#the-effort)
of the whole experiment, with the numbers of v0.0.5 again, and asks
whether to go on or stop.

## The rule

[`scripts/held-back.sh`](../scripts/held-back.sh) picks the programs, by a
number made from the path of each, so the choice does not depend on what they
test or on when they were written. A program carried over from v0.0.5 is
never held back, since the implementer has seen it.

A test of several modules is a directory (15.1) and **one program**: it is
held back as a whole or not at all, by the path of the directory. One that
`main` has already is never held back, also when a module is added to it.
Reports and the result count it as one program; only the number of a status
counts files.

The programs are kept in a store outside the repository, on the maintainer's
Mac. They reach no commit, branch, pull request, issue or prompt of Codex
before their release.

An issue, "Held-back tests of v0.0.6", is opened before the first new program
is written. It has the **status** of the store, a number and a checksum, and
names no program. Its newest App comment that begins `Status:` counts, the
first being `Status: 0 -`: no program is held back, and there is no store.
That is a status like any other: it stays when a run writes no program that
the rule picks, and it is recorded, given to Codex runs, and released. Every command but `pick` gets that status, or, for
`clear` and a second `take`, the one just printed and recorded.

The directory `notes`, beside the store, keeps what would name a program
before the release: findings, and the report of the run at the release. No
run of Codex can read it. **Throwaway worktrees** are detached worktrees made
for one step in the session's scratch directory, never inside a checkout,
which Codex could read (`give` refuses one there). Nothing is committed from
them, and they are removed at the end of the step, or by the next session.

This is the one exception to [Checkpoints](workflow.md#checkpoints), which
bring every result to GitHub.

**If the store is lost or damaged**, no run of Codex starts, and the issue
gets `needs-human` with a comment that says so. Once the maintainer agrees,
the experiment ends without a result: what is left of the store is renamed
to `v0.0.6.released`, and a comment `Released: lost` follows. Nobody knows
then which rules the lost programs were for, so Claude Code compares the
tests of each chapter with its rules, and Antigravity writes programs for
those without one, as for any gap.

## Writing the tests

This holds until the comment `Released:`. From then on, new programs, those
of the search for holes too, go their usual way.

Antigravity's prompt for new programs does not mention the experiment. When
such a run ends, Claude Code does this before anything else with its work,
also after the checkpoint:

1. It takes everything out of the index (`git reset`, which leaves the
   files), runs `pick`, and removes the lines of the programs it names from
   `interp/conformance.txt`.
2. `take` copies the programs to the store and prints the new status. If the
   store has another program of the same path, it refuses: Antigravity did
   not know of it. The new one then gets the first free name of `<name>_2`,
   `<name>_3` and so on that `pick` names too, so the sample stays as the
   rule makes it, and `take` is run again. A directory is renamed as a
   whole, never merged with the one in the store. `take` also refuses a
   directory without `main.chi` or with anything but `.chi` files in it; one
   without any `.chi` file is no program, and `pick` does not see it.
3. The new status is recorded in the issue.
4. `clear`, with the new status, removes them from the worktree. `pick` then
   prints nothing, and only now is anything committed.

If a step is interrupted, it is run again with the same status: a status that
was not recorded does not count, and a program leaves the worktree only once
the store that is recorded has it.

What is left in the worktree then goes its usual way. Its pull request says
how many programs were held back.

## Reviewing them

The held-back programs of one run of Antigravity are reviewed like a pull
request on `test/`, also when nothing else is left of that run: round 1 by
Claude Code, in tiers M and H also by its subagent, then at most a round 2. What a
round reads is `diff -ruN <before> <after>` of two directories of the store,
each named after its status; the first `<before>` is an empty directory. The
diff stays in the session's scratch directory.

- After each round an App comment on the issue begins
  `Reviewed: <status>; open: <n>`, naming the status whose directory was
  `<after>`, and the round, and names no program. The findings and their
  answers are written to `notes` first. A finding is open until it is
  answered as on a pull request: *fixed* in the store, with the fix checked;
  *won't fix*, with the reason; or *issue*, for which `notes` has the text of
  the issue, opened after the release.
- When an answer closes a finding without a new round, a new comment
  `Reviewed: <status>; open: <n>` says so. The `Tally:` lines of a round,
  whose answers must add up, come with the first comment that has none of its
  findings open. Whatever came after the last comment is pending, and the
  next session goes on there.
- A program that must change is changed in a throwaway worktree filled by
  `give`. Antigravity changes it, or Claude Code if it is a nit.
  `correct` then makes the new store, its status is recorded, and round 2
  reads the difference. Fixes after round 2 are checked by Claude Code, whose
  `Reviewed:` comment says so. A disagreement that is left after round 2 goes
  to the maintainer as always, without naming the program. Of a directory,
  `correct` takes the state in the worktree: a module that is gone there
  leaves the new store. A program that is gone there as a whole stays.
- Codex's review, which tier H asks for on `test/`, comes after the release,
  in the pull request that brings the programs.

## The effort

What the holding back costs is measured as far as it can be:

- `scripts/held-back.sh` adds a line to `effort.tsv`, beside the store, for
  each command but `pick`: the time, the command, its seconds and its exit
  status. The checks before runs of Codex are among them.
- When the work on one run of Antigravity's programs ends, after the
  release, and at each checkpoint in between, an App comment on the issue
  begins `Effort: <status>` and gives what came only from the holding back
  since the last such comment: the minutes from the start to the end of
  each stretch of such work by the session, the subagents and the runs of
  agents with their seconds and tokens, and any step that had to be repeated,
  with the reason. It names no program. What was not measured is called
  missing, never estimated.

A review that the programs would have had in any case, in an ordinary pull
request, is counted apart from the rest.

## Before each run of Codex

From the opening of the issue to its `Released:`, Claude Code gives every run
of Codex, for any task, the recorded status in `CHIDOLI_HELD_BACK_STATUS`,
`0 -` too. `scripts/run-agent.sh` runs `check` first, which passes only if
the store has that status, this very run could not read it, and its worktree
has no copy of a program; for `0 -`, only if there is no store. While there
is a store, a run without a status is refused as well. If the check fails, Codex does not run (exit 5),
the experiment stops, and the maintainer is told in the issue, with
`needs-human`.

## The release

When the compiler passes every other program of the version, and before the
search for holes ([the loop](workflow.md#the-loop-for-one-version), step 4),
and once the last `Reviewed:` names the recorded status with `open: 0` (the
status `0 -` has nothing to review and needs none):

1. **Run.** In a throwaway worktree of `main`, `give` copies the programs, and
   Claude Code adds all of them to `compiler/conformance.txt` and the run and
   stop tests among them to `interp/conformance.txt`. The compiler, the
   interpreter and the programs are agents' work, so the tests run in the
   sandbox, as every check of it does, from the main checkout:

   ```sh
   scripts/isolate.sh check <worktree> -- sh -c 'cd "$0" && go test -count=1 ./tests' <worktree>
   ```

   They run each program and report each that fails. Never run them outside
   it. With the status `0 -` there is nothing to run.
2. **Record.** The whole output of the run, the commit of `main` and the
   status go to `notes/result` first. Then an App comment that begins
   `Result: <status>` says how many were held back and how many failed,
   before any fix. It names no program.
3. **Release.** `release` renames the directory of the store, and an App
   comment that begins `Released: <status>` ends the holding back: from then
   on Codex runs without a status, and programs may be named.
4. The issues that `notes` has are opened. For each failure in `notes/result`
   Claude Code rules, as arbiter, whether it is a fault of
   the compiler, a wrong test or a gap in the specification, and counts the
   distinct faults.
5. The programs, now in `v0.0.6.released`, then go through ordinary `test/`
   pull requests, with the interpreter's list, and the fixes and the
   compiler's list through `impl/` ones. Nothing merges with a failing check.
   Once all of them are on `main`, that directory and `notes` are removed.

**If it is interrupted**, the comments say where to go on. Without a
`Result:` for the recorded status, from 1, and `notes/result` is written
anew. With it and without `Released:`,
from 3: `release` with the same status passes also when the store is renamed
already, and until `Released:` is there, every run of Codex with the status
is refused rather than started. With `Released: <status>`, from 4. With
`Released: lost`, the steps above do not apply: the comparison of each
chapter's tests with its rules goes on, one App comment on the issue for each
chapter that is done, until none is left.

The acceptance requires every program, as always.
