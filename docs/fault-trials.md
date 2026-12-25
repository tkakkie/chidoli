# Repeated findings and trials of faults

Decided in #905. Both add to the rules of safety and of reviews; they replace
none of them. The faults that reviewers put in by hand
([`review-tiers.md`](review-tiers.md)) stay too.

## One check for each kind of finding

When a review finds the same kind of fault again, fixing the single case is
not enough. Where possible, one systematic automatic test covers the whole
kind: for example every sort of statement against the limit of its frame, not
one more program. The issue of the second finding names the kind and this
test, or says why none is possible.

## Trials of faults

[`.github/workflows/trials.yml`](../.github/workflows/trials.yml) runs every
night and on request. It is no required check, and no pull request waits for
it. [`scripts/trials`](../scripts/trials/main.go) puts one small fault at a
time into the compiler or the interpreter, such as `<` for `<=`, a condition
that never holds or a statement left out, and runs the tests until one fails.

- **The same faults again.** The number of the run is the seed; the same seed
  on the same commit gives the same order of faults.
- **Time.** A run ends after 40 minutes, the job after 60: the limit of ten
  minutes for one job does not hold here. A fault that was not tried to the
  end does not count, nor does one that does not compile.
- **Result.** The summary of the run and its artifact `trials` (kept for 90
  days) give the share of faults noticed, the time and the computing time. A
  fault that no test notices does not fail the run. The run fails if the
  tests fail without a fault; that is handled like a failed nightly run.

**After a run.** The orchestrator reads the faults that were not noticed, at
the start of a session, and checks each by hand:

1. Does it change the meaning? If not, its line goes into
   `scripts/trials/equal.txt` with the reason, in a `human/` pull request that
   collects such lines.
2. Does a rule or a promise of the documents cover the difference? If not,
   nothing follows.
3. Otherwise it becomes an issue labeled `found-in-review` for the missing
   test, one for each kind.

Each workflow review judges whether the runs are worth their cost.
