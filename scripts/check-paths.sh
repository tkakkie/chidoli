#!/usr/bin/env bash
# Checks that a branch only changes the paths its role may change.
# Usage: scripts/check-paths.sh <branch-name> <base-ref>
set -euo pipefail

branch="$1"
base="$2"

# Committed changes, plus uncommitted and untracked files when run locally
# before a commit (scripts/check.sh). In CI the last two are empty.
changed=$( {
  git diff --name-only --no-renames "$base"...HEAD
  git diff --name-only --no-renames HEAD
  git ls-files --others --exclude-standard
} | sort -u)
if [ -z "$changed" ]; then
  echo "No changed files."
  exit 0
fi

# Paths no agent may change.
protected='^(docs/decisions\.md|AGENTS\.md|CLAUDE\.md|LICENSE|\.github/|scripts/)'

case "$branch" in
  human/*)
    echo "Maintainer branch: all paths allowed."
    exit 0
    ;;
  spec/*)
    allowed='^(spec/|docs/design/|inbox/)'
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
  if [[ "$path" =~ $protected ]] || ! [[ "$path" =~ $allowed ]]; then
    echo "Not allowed for '$branch': $path"
    status=1
  fi
done <<< "$changed"

# Only spec/ may edit existing inbox files (to answer them); others may only add.
if [[ "$branch" != spec/* ]]; then
  modified=$( {
    git diff --name-only --no-renames --diff-filter=MD "$base"...HEAD -- inbox/
    git diff --name-only --no-renames --diff-filter=MD HEAD -- inbox/
  } | sort -u)
  if [ -n "$modified" ]; then
    echo "Only adding new inbox files is allowed for '$branch':"
    echo "$modified"
    status=1
  fi
fi

exit $status
