#!/usr/bin/env bash
# Checks that a branch only changes the paths its role may change.
# Usage: scripts/check-paths.sh <branch-name> <base-ref>
set -euo pipefail

branch="$1"
base="$2"

# Compare the working tree, not only HEAD, with the merge base, so
# uncommitted and untracked files count when run before a commit
# (scripts/check.sh). In CI the working tree is HEAD.
merge_base=$(git merge-base "$base" HEAD)
tracked=$(git diff --name-only --no-renames "$merge_base")
untracked=$(git ls-files --others --exclude-standard)
changed=$(printf '%s\n%s\n' "$tracked" "$untracked" | sed '/^$/d' | sort -u)
if [ -z "$changed" ]; then
  echo "No changed files."
  exit 0
fi

# Paths no agent may change.
# scripts/run-agent.sh is a process file the spec/ role may change.
protected='^(docs/decisions\.md|AGENTS\.md|CLAUDE\.md|LICENSE|\.github/|scripts/)'
process='^(docs/workflow\.md|\.claude/commands/[^/]+\.md|scripts/run-agent\.sh)$'

case "$branch" in
  human/*)
    echo "Maintainer branch: all paths allowed."
    exit 0
    ;;
  spec/*)
    allowed='^(spec/|docs/design/|inbox/|docs/workflow\.md$|\.claude/commands/[^/]+\.md$|scripts/run-agent\.sh$)'
    ;;
  test/*)
    allowed='^(tests/|interp/|bench/|inbox/)'
    ;;
  impl/*)
    allowed='^(compiler/|go\.mod$|go\.sum$|inbox/)'
    ;;
  *)
    echo "Branch '$branch' has no role prefix (spec/, test/, impl/, human/)."
    exit 1
    ;;
esac

status=0
while IFS= read -r path; do
  if { [[ "$path" =~ $protected ]] && ! [[ "$path" =~ $process ]]; } || ! [[ "$path" =~ $allowed ]]; then
    echo "Not allowed for '$branch': $path"
    status=1
  fi
done <<< "$changed"

# Only spec/ may edit existing inbox files (to answer them); others may only add.
if [[ "$branch" != spec/* ]]; then
  modified=$(git diff --name-only --no-renames --diff-filter=MD "$merge_base" -- inbox/)
  if [ -n "$modified" ]; then
    echo "Only adding new inbox files is allowed for '$branch':"
    echo "$modified"
    status=1
  fi
fi

exit $status
