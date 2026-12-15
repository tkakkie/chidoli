#!/usr/bin/env bash
# Decides whether a change needs scripts/test-scripts.sh, which takes about
# two minutes ("Keeping CI fast" in docs/workflow.md). Prints "true" or
# "false" on the last line; on a failure it prints neither, and the caller
# runs the tests.
# Usage: scripts/needs-script-tests.sh <base-ref>
#
# "false" only when files changed and none of them is under scripts/. The
# commits since the merge base, the index, the working tree and untracked
# files each count on their own, so undoing a committed change only locally
# hides nothing. A rename counts as both its old and its new path.
# scripts/test-needs-script-tests.sh tests this script on every run.
set -euo pipefail

base="$1"
cd "$(git rev-parse --show-toplevel)"

merge_base=$(git merge-base "$base" HEAD)
committed=$(git diff --name-only --no-renames "$merge_base" HEAD)
staged=$(git diff --name-only --no-renames --cached)
unstaged=$(git diff --name-only --no-renames)
untracked=$(git ls-files --others --exclude-standard)
changed=$(printf '%s\n' "$committed" "$staged" "$unstaged" "$untracked" | sed '/^$/d')

if [ -z "$changed" ]; then
  echo "No changed files; running the script tests." >&2
  echo true
  exit 0
fi
# No other program looks at the list: its failure could pass for "no match".
# Git puts an unusual path in double quotes.
case $'\n'"$changed" in
  *$'\n'scripts/* | *$'\n"'scripts/*) echo true ;;
  *) echo false ;;
esac
