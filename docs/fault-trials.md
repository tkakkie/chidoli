# Repeated findings and trials of faults

Decided in #905. Both add to the rules of safety and of reviews; they replace
none of them. The faults that reviewers put in by hand
([`review-tiers.md`](review-tiers.md)) stay too.

## One check for each kind of finding

When a review finds the same kind of fault again, fixing the single case is
not enough. Where possible, one systematic automatic test covers the whole
kind: for example every sort of statement against the limit of its frame, not
one more program. The answer to the second finding, or its issue if it gets
one, names the kind and this test, or says why none is possible.

## Trials of faults

[`.github/workflows/trials.yml`](../.github/workflows/trials.yml) runs every
night and on request, only on Linux. It is no required check, and no pull request waits for
it. [`scripts/trials`](../scripts/trials/main.go) puts one small fault at a
time into the compiler or the interpreter, such as `<` for `<=`, a condition
that never holds or a statement left out, and runs the tests until one fails.

- **The same faults again.** The seed is the number of the run, or the one given
  when it is started by hand; its report has it. The same seed
  on the same commit and system gives the same order of faults.
- **Time.** A run ends after 40 minutes, the job after 60: the limit of ten
  minutes for one job does not hold here. A fault that was not tried to the
  end does not count, nor does one that does not compile.
- **Result.** The summary of the run and its artifact `trials` (kept for 90
  days) give the share of faults noticed, the time and the computing time. A
  fault that no test notices does not fail the run. The run fails if the
  build or the tests fail without a fault or if the program cannot do its
  work; that is handled like a failed nightly run. What was tried until then
  is kept.

**After a run.** At the start of a session the orchestrator looks for finished
runs of `trials` on `main`, passed or failed, that no comment of the App on
#905 names, open or closed. A failed one is handled as a failed run first. Then it checks each fault that was not noticed by hand:

1. Does it change the meaning? If not, its line goes into
   `scripts/trials/equal.txt` with the reason, in a `human/` pull request that
   collects such lines. It holds until its function changes.
2. Does a rule or a promise of the documents cover the difference? If not,
   nothing follows.
3. Otherwise it becomes an issue labeled `found-in-review` for the missing
   test, one for each kind, with its [source](review-tiers.md#blocking-or-not).

Then the comment on #905 names the run, its figures and what followed from
each fault.

Each workflow review reports for the runs since the last one: the share of
faults noticed, how many were tried, the time and computing time they took,
and whether fewer issues labeled `found-in-review` come back with a kind of
finding that is known already. From this it judges whether both ideas are
worth their cost.
