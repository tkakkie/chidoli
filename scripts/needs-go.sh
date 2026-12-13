#!/usr/bin/env bash
# Decides whether a change needs the Go checks ("Budgets" in
# docs/workflow.md). Prints "true" or "false" on the last line.
# Usage: scripts/needs-go.sh <base-ref>
#
# Only files known to be pure documents may be skipped: Markdown files
# (*.md) outside tests/. Every other file, in any directory, needs the
# checks, and so does an empty or unreadable change. Added, modified and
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

needs=false
while IFS= read -r path; do
  case "$path" in
    tests/*) needs=true ;;
    *.md) ;;
    *) needs=true ;;
  esac
  if [ "$needs" = true ]; then
    echo "Not a pure document: $path" >&2
    echo true
    exit 0
  fi
done <<< "$changed"

echo "Only Markdown documents changed; skipping the Go checks." >&2
echo false
