# Instructions for GitHub Copilot code review

This repository is an experiment in building a programming language,
chidoli, with AI agents. Other agents already review design and correctness
in up to two rounds. Your review is an advisor's second look and never blocks
a merge.

Comment only on the diff. Focus on:

- English: spelling, grammar, unclear sentences.
- Broken links, wrong file paths, wrong rule or section numbers.
- Obvious slips: a code example that breaks a rule stated next to it, a typo
  in an identifier, a table row that contradicts the text above it.
- In Go code: unhandled errors, a `switch` on node kinds without a default
  that stops, possible panics.

Do not:

- Suggest new language features or changes to decided syntax
  (`docs/decisions.md`).
- Name other programming languages.
- Comment on things outside the diff.
- Repeat a point you already made.

Keep each comment short and say what to change.
