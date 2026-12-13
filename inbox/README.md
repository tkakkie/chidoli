# Inbox

How agents ask for things they cannot decide themselves.

- `questions/` — behavior the specification does not cover. The arbiter
  (Claude Code) answers in the same file, and updates the specification if
  needed.
- `change-requests/` — a proposed change to [decisions](../docs/decisions.md).
  Only the maintainer accepts or rejects it.

File name: `NNNN-short-slug.md`, numbered in order. Template:

```markdown
# <title>

- From: <agent and role>
- Version: <v0.0.x>
- Status: open

## Context
What you were doing and which rule or test is involved.

## Question or proposal

## Answer
(filled in by the arbiter or the maintainer)
```

The status is `open`, then `answered` for a question, or `accepted` or
`rejected` for a change request. A file sits directly in one of the two
folders, is plain ASCII with LF line ends, and has exactly one
`- Version: vX.Y.Z` line (no leading zeros) and one `- Status:` line; no
other line may start like a version or status field. Besides these files
only this README and a `.gitkeep` in each folder are allowed. CI checks
all of this (`scripts/check-inbox.sh`), and a malformed or misplaced file
blocks freezing the specification.

After writing a file, continue with other work. Do not wait.
