# The codebase review

Before a version is complete, its whole codebase is reviewed once, apart from
the reviews of pull requests ([`review-tiers.md`](review-tiers.md)) and of the
workflow. Decided in #196.

## When

1. Every conformance test passes, the search for holes and its fixes are
   merged, and the milestone has no other open issue or pull request about
   the compiler, the interpreter, the tests or the benchmarks, except
   improvements deferred by the last codebase review.
   `scripts/check-version.sh <version> --before-review` passes.
2. The codebase review, on one named commit of `main`, in an issue labeled
   `codebase-review` that quotes the output of that check in a code block.
   The improvements deferred to the version that it lists are taken up by
   the review: each is done, closed with a reason, or deferred again.
3. Fixes, then one re-review.
4. The final measurements on the code as it will be accepted, then the
   question of acceptance, once `--before-acceptance` passes: it also fails
   while an improvement deferred to the version is open. The acceptance pull
   request, labeled `acceptance`, quotes its output in a code block and has
   a section `## Deferred improvements` that lists, one per table row or
   list item beginning with `#<n>` and naming the next version, each issue
   the review defers to it, or holds the line `None.`.

## Records

The check reads these records (decided in #392). It fails on a record that
is missing, doubled, edited, unreadable or not settled by these rules, and
on any error reading GitHub; it never passes on doubt. It checks the
records, not the work: running a real search stays the orchestrator's duty.

- **The search for holes.** When step 4 of the loop starts, the App opens an
  issue "Hole search <version>" with the milestone and the label
  `hole-search`. Every pull request of the search names it. The search ends
  with one App comment starting `Hole search done:`, with the lines
  `Programs tried: <n>` (at least 1) and `Faults: none` or
  `Faults: #<a>, #<b>`, and the issue is closed then. A fault issue is
  closed as completed once its fix is merged: a pull request that names it,
  is not one of the search's and merged after the fault was opened; no pull
  request that names it may be left open. One that turns out not to be a
  fault goes to the maintainer; it passes only when closed as not planned
  after the maintainer's comment beginning `Not a fault`. The codebase
  review issue is opened only after the search ends.
- **Deferred improvements.** The review opens each one in the next version's
  milestone. Once the acceptance pull request that lists it merges, the App
  adds the label `deferred` and a comment of its own whose first line is
  `Deferred to: <version> (#<pull request>)`. That pull request counts as
  the maintainer's decision only if their last approval of it, or their
  last removal of `needs-human` from it, came before it merged and was not
  withdrawn before the merge by a later change request of theirs or by
  `needs-human` coming back, and its body was not edited after that.
  Deferring one again needs a new decision of the maintainer's, made after
  the line before: a comment of theirs, never edited, whose every line is
  blank or exactly `Defer #<n> to <version>` (one issue, one version) and
  exactly one of which names the issue, cited by its link, as in
  `Deferred to: v0.0.6 (https://github.com/tkakkie/chidoli/issues/24#issuecomment-<id>)`;
  or another merged pull request decided as above, whose section
  `## Deferred improvements` lists the issue on exactly one row that names
  no other issue and names that version and no other. The App adds that line as a new comment, after the decision
  (after the comment, or after the merge), and moves the milestone. The
  check reads every such line, not the milestone, and the acceptance pull
  request of the previous version, so a lost label does not drop an issue.
  An issue's first line cites a merged `acceptance` pull request that lists
  it, and names the version after the one it accepted; an issue the
  previous acceptance lists has a line citing it.
  A line fails when it cites a decision already cited, when its decision is
  not newer than the line before it, when it was made before its decision,
  or when its version is not later than that of the line before it.
- **Transition for #389.** The acceptance pull request of v0.0.3 (#389)
  predates these rules: its section names v0.0.4 once, in its prose, not on
  each row, and one row's title names other versions. For the first line of
  each issue it lists, citing #389, to v0.0.4, the version is read from that
  prose (exactly one mention, outside the rows) instead of the row; nothing
  else about the rules changes. This is a migration step, not an exception:
  the check holds it to #389 and v0.0.4 (a test fails if it is widened),
  and every later pull request names the version on each row.
  It ends with v0.0.4: `--before-acceptance` of v0.0.4 fails while an issue
  #389 defers is open, so each is done, closed or deferred again by a
  decision of its own under the rules above. After that the check keeps it
  only to read those fifteen past lines.

## Who reviews what

Never the author. First the orchestrator posts an inventory on the review's
issue: every file of `compiler/`, `interp/`, `tests/` and `bench/`, every rule
of the specification and every topic has a part. It collects the facts that
need no judgment (package dependencies, test coverage, rules without a test,
profiles of compile time and memory) and hands them to the parts.

| Part | Reviewer | Topics of its own |
| --- | --- | --- |
| A. Lexer, parser, formatter, commands | Claude Code subagent | Agreement with sections 1 to 3, 12, 13 and 16; boundaries, broken input |
| B. Checker | Claude Code subagent, high effort | Agreement with sections 4 to 10 and 13; the initialization, exclusivity and escape checks |
| C. C output and run-time part | Claude Code subagent, high effort | Agreement with sections 10, 11, 12 and 14; undefined behavior, memory, stack and arena limits, speed of the C |
| D. Interpreter | Codex, GPT-6.3 Astra | Agreement with sections 5 to 12 at run time, within D23; invalid memory access; architecture |
| E. Conformance tests, random programs, benchmarks | Codex, GPT-6.3 Astra | Agreement with sections 13 and 15; rules and boundaries without a test, tests that cannot fail |
| F. The compiler as a whole | Claude Code subagent | Architecture, packages and their dependencies, duplicates across them, compile time and memory |

Every part also looks, in its own files and their tests, for duplicates, dead
code and leftovers, unclear names and responsibilities, places where an agent
could not easily find and change one rule, weak tests, and structure that
stands in the way of the next version. The prompt says what the roadmap plans
for it.

- Antigravity takes no part in the normal review.
- The compiler and the interpreter stay independent: Codex does not see
  findings about the compiler while it reviews the interpreter, and a finding
  for the interpreter names the rule, never the compiler's solution.
- The subagents change nothing and may run side by side; Codex's runs follow
  one another.
- Parts A to D are divided when their files, without tests, pass about 5,000
  lines, and part E when its Go code passes about 10,000. Part F stays whole.
- The section numbers are those of v0.0.2; the inventory adapts them. Part E
  reads the conformance programs by the inventory of rules, not each in full.

**The deep review**, for v0.1.0 and each later v0.N.0, adds:

- a second, independent reviewer for parts B and C, who does not see the
  first one's findings;
- a review across all parts: whether the decisions and the architecture still
  fit what was built since the last deep review, and what was deferred;
- Antigravity (Gemini 4 Carbon) once, looking for programs that get past the
  safety rules, from the specification and the built compiler only;
- an hour of fuzzing, and the suite on Linux and on the reference machine.

## Findings

A part reports every finding of class 1 and at most ten others, with the
place, the effect and the smallest remedy. Claude Code checks each one, joins
duplicates, gives it a class and lists it with its answer on the issue.

| Class | Contents | What happens |
| --- | --- | --- |
| 1. Safety and correctness | A difference from the specification, invalid memory access, undefined behavior, a wrong boundary, a disagreement that D23 does not allow, a test that cannot fail | Always fixed before acceptance, shown by a program or test that fails before the fix where one is possible |
| 2. Performance and design | A cost or a structure with a measurable or named effect | Fixed before acceptance if a binding target of D19 or D26 is missed, or if it stands in the way of work that the roadmap names for the next version; otherwise deferred |
| 3. Maintainability | Duplicates, dead code, leftovers, unclear responsibilities | Done now only with a named gain; otherwise deferred or dropped |
| 4. Minor | Small improvements | One list on the issue; none is required. A mere preference is not reported |

- Class 1 is never deferred. Claude Code alone never drops such a finding: if
  it disagrees with the reviewer, the maintainer decides.
- A missed goal against C without checks is only reported, with its cause, at
  the acceptance and leaves no issue open (D19), and no check is removed for speed (D20).
- A kind of finding that comes back gets [one check](fault-trials.md).
- A gap in the specification takes the usual way.
- **Deferred improvements** are opened in the next version's milestone with
  the reason, as `non-blocking`, listed in the acceptance pull request, and
  recorded as [Records](#records) says once it merges.
  The next codebase review does each one or closes it with a reason.
  Deferring one again needs the maintainer. Issues labeled `safety-hole`,
  `question` or `needs-human` are never deferred.

## Refactoring

Done only for a gain that the finding names, and required only where a
finding that must be fixed needs it. What counts most: code that agents can
understand and change, readability for people, separate responsibilities, no
duplicates. It is a pull request of its own, reviewed by its tier:

- No change to the language, its syntax or its safety, and no changed
  expected result in an existing conformance test.
- The same diagnostics for every conformance program.
- Byte for byte the same generated C for every conformance program, unless
  the pull request says what changes in the C and why.
- No code shared between the compiler and the interpreter.
- No abstraction without a named gain, no needless rewrite; fewer lines alone
  are no gain.
- Before the merge: the conformance suite with both C compilers and both
  sanitizers, random programs against the interpreter, and
  `bench/compiletime` and `bench/runtime` on both versions on the same idle
  machine. A slowdown of the compiler, or of the programs it writes, that a
  second measurement confirms stops it.

## How it ends

- After the fixes, one re-review: the changes since the reviewed commit and
  the code they affect, by the reviewers of those parts.
- What it finds and must be fixed is fixed, and each of these fixes is
  checked once more with the code it affects. If that check finds another
  point that must be fixed, the maintainer is asked how to go on. Until it is
  settled, the version is not offered for acceptance.
- After the last change to the code, the conformance suite, the sanitizers
  and the final measurements run again. A fix that one of them makes
  necessary gets the same single check and the same question.
- A part is reviewed again in full only if a fix of class 1 replaced its
  design, and only once. The whole codebase is never reviewed again for the
  same version unless the maintainer asks for it.
