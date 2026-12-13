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
- Status: open | answered | accepted | rejected

## Context
What you were doing and which rule or test is involved.

## Question or proposal

## Answer
(filled in by the arbiter or the maintainer)
```

After writing a file, continue with other work. Do not wait.
