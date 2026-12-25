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
protected='^(docs/decisions\.md$|docs/workflow\.md$|docs/review-tiers\.md$|docs/(codebase-review|fault-trials)\.md$|AGENTS\.md$|CLAUDE\.md$|LICENSE$|\.github/|\.claude/|scripts/)'

case "$branch" in
  human/*)
    echo "Maintainer branch: all paths allowed."
    exit 0
    ;;
  spec/*)
    allowed='^(spec/|docs/design/|inbox/(questions|change-requests)/)'
    ;;
  test/*)
    allowed='^(tests/|interp/|bench/|inbox/(questions|change-requests)/)'
    ;;
  impl/*)
    allowed='^(compiler/|go\.mod$|go\.sum$|inbox/(questions|change-requests)/)'
    ;;
  *)
    echo "Branch '$branch' has no role prefix (spec/, test/, impl/, human/)."
    exit 1
    ;;
esac

# Walk the list in the shell itself: a loop fed by a here-string needs a
# temporary file, and bash skips the loop when it cannot make one (#583).
# Count what was read, so that a list not read to its end fails.
total=$(printf '%s\n' "$changed" | wc -l | tr -d ' ')
read_count=0
status=0
old_ifs=$IFS
IFS=$'\n'
set -f
for path in $changed; do
  read_count=$((read_count + 1))
  if [[ "$path" =~ $protected ]] || ! [[ "$path" =~ $allowed ]]; then
    echo "Not allowed for '$branch': $path"
    status=1
  fi
done
set +f
IFS=$old_ifs
# If the count is not a number, the comparison fails, and this check reports a
# failure.
if ! [ "$read_count" -eq "$total" ] 2> /dev/null; then
  echo "Read $read_count of $total changed files; failing."
  status=1
fi

# Only spec/ may edit existing files in inbox/questions/ (to answer them);
# otherwise inbox files may only be added. Lowercase filters exclude, so any
# other change (delete, type change, ...) is listed.
if [[ "$branch" == spec/* ]]; then
  # One assignment each: a substitution has the status of its last command
  # only, so a failure of the first git diff would go unseen (#587).
  modified=$(git diff --name-only --no-renames --diff-filter=am "$merge_base" -- inbox/questions/)
  requests=$(git diff --name-only --no-renames --diff-filter=a "$merge_base" -- inbox/change-requests/)
  modified="$modified"$'\n'"$requests"
else
  modified=$(git diff --name-only --no-renames --diff-filter=a "$merge_base" -- inbox/)
fi
modified=$(printf '%s\n' "$modified" | sed '/^$/d')
if [ -n "$modified" ]; then
  echo "Inbox files changed in a way '$branch' may not:"
  echo "$modified"
  status=1
fi

exit $status
