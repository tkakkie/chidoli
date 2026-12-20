# Instructions for GitHub Copilot code review

This repository is an experiment in building a programming language,
Chidoli, with AI agents. Other agents already review design and correctness
in up to two rounds. Your review is an advisor's second look and never blocks
a merge.

Comment only on the diff, and on the `Tier:` and `Reviewers:` lines (below).
Focus on:

- English: spelling, grammar, unclear sentences.
- Broken links, wrong file paths, wrong rule or section numbers.
- Obvious slips: a code example that breaks a rule stated next to it, a typo
  in an identifier, a table row that contradicts the text above it.
- In Go code: unhandled errors, a `switch` on node kinds without a default
  that stops, possible panics.

Also check the `Tier:` line. It names the review tier, D, M or H, and why
that tier fits, as in `Tier: H (C generation)`. The tiers are in the table
under "Tiers" in `docs/review-tiers.md`. Comment when the line or its reason
is missing, or when the diff contradicts it: for example, tier M on a change
to C generation or to the initialization, exclusivity or escape checks, or
tier D on a change of meaning. Also flag a missing `Reviewers:` line,
reason, or round-1 reviewer that "Who reviews" requires for the diff.

Do not:

- Suggest new language features or changes to decided syntax
  (`docs/decisions.md`).
- Name other programming languages.
- Comment on things outside the diff and those two lines.
- Repeat a point you already made.

Report a fault only with evidence, whatever file it is in:

- Before saying that an expected column in a test is wrong, count every
  space at the start of the line and quote the text at that column,
  or show where the line ends if the column is past it.
- `interp/` runs only programs that the compiler accepts (D23), so a missing
  compile-time check there is no fault. Wrong run-time behavior is.

Keep each comment short and say what to change.
