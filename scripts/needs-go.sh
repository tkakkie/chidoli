#!/usr/bin/env bash
# Decides whether a change needs the Go checks ("Budgets" in
# docs/workflow.md). Prints "true" or "false" on the last line.
# Usage: scripts/needs-go.sh <base-ref>
#
# Only files known to be pure documents may be skipped: Markdown files
# (*.md) outside tests/. Every other file, in any directory, needs the
# checks, and so does an empty or unreadable change, or a list that was
# not read to its end. Added, modified and
# deleted files all count, and a rename counts as both its old and its new
# path.
set -euo pipefail

base="$1"

merge_base=$(git merge-base "$base" HEAD)
tracked=$(git diff --name-only --no-renames "$merge_base")
untracked=$(git ls-files --others --exclude-standard)
changed=$(printf '%s\n%s\n' "$tracked" "$untracked" | sed '/^$/d' | sort -u)

if [ -z "$changed" ]; then
  echo "No changed files; running the Go checks." >&2
  echo true
  exit 0
fi

# Walk the list in the shell itself: a loop fed by a here-string needs a
# temporary file, and bash skips the loop when it cannot make one (#583).
# Count what was read, so that a list not read to its end still answers
# true.
total=$(printf '%s\n' "$changed" | wc -l | tr -d ' ')
read_count=0
old_ifs=$IFS
IFS=$'\n'
set -f
for path in $changed; do
  read_count=$((read_count + 1))
  case "$path" in
    tests/*) needs=true ;;
    *.md) needs=false ;;
    *) needs=true ;;
  esac
  if [ "$needs" = true ]; then
    echo "Not a pure document: $path" >&2
    echo true
    exit 0
  fi
done
set +f
IFS=$old_ifs

# If the count is not a number, the comparison fails, and the Go checks run.
if ! [ "$read_count" -eq "$total" ] 2> /dev/null; then
  echo "Read $read_count of $total changed files; running the Go checks." >&2
  echo true
  exit 0
fi

echo "Only Markdown documents changed; skipping the Go checks." >&2
echo false
