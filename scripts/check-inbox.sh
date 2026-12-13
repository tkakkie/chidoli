#!/usr/bin/env bash
# Checks the files in inbox/questions/ and inbox/change-requests/
# (format in inbox/README.md).
# Usage:
#   scripts/check-inbox.sh                    # format only (CI)
#   scripts/check-inbox.sh --freeze <vX.Y.Z>  # also freeze condition 3
# Only .gitkeep is exempt. Every other file must be named NNNN-slug.md and
# have exactly one "- Version: vX.Y.Z" line and one "- Status:" line with a
# value allowed for its folder: open or answered for questions; open,
# accepted or rejected for change requests. With --freeze it also fails
# while a file of that version or an earlier one is open. Any error blocks
# the freeze.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
freeze=""
if [ "${1:-}" = "--freeze" ]; then
  freeze="${2:?Usage: $0 --freeze <vX.Y.Z>}"
  [[ "$freeze" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "Bad version: $freeze" >&2; exit 2; }
elif [ -n "${1:-}" ]; then
  sed -n '2,12p' "$0" >&2
  exit 2
fi

status=0
fail() { echo "$1: $2"; status=1; }

# Not later than the version being frozen.
not_later() { [ "$(printf '%s\n%s\n' "${1#v}" "${2#v}" | sort -t. -k1,1n -k2,2n -k3,3n | tail -1)" = "${2#v}" ]; }

files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files -z --cached --others --exclude-standard -- inbox/questions inbox/change-requests > "$files"
while IFS= read -r -d '' path; do
  [ -e "$path" ] || continue  # deleted in the working tree
  dir="${path#inbox/}"; dir="${dir%%/*}"
  name="${path#inbox/"$dir"/}"
  [ "$name" = .gitkeep ] && continue
  if [[ ! "$name" =~ ^[0-9]{4}-[a-z0-9]+(-[a-z0-9]+)*\.md$ ]]; then
    fail "$path" "not an inbox file (name it NNNN-short-slug.md)"; continue
  fi
  if [ -L "$path" ] || [ ! -f "$path" ]; then
    fail "$path" "not a regular file"; continue
  fi
  versions=$(grep -E '^- Version:' "$path" || true)
  statuses=$(grep -E '^- Status:' "$path" || true)
  if [ "$(printf '%s' "$versions" | grep -c '^')" -ne 1 ]; then
    fail "$path" "needs exactly one '- Version:' line"; continue
  fi
  if [ "$(printf '%s' "$statuses" | grep -c '^')" -ne 1 ]; then
    fail "$path" "needs exactly one '- Status:' line"; continue
  fi
  version=$(printf '%s' "$versions" | sed -E 's/^- Version:[[:space:]]*//; s/[[:space:]]+$//')
  state=$(printf '%s' "$statuses" | sed -E 's/^- Status:[[:space:]]*//; s/[[:space:]]+$//')
  if [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    fail "$path" "bad version '$version' (want vX.Y.Z)"; continue
  fi
  case "$dir:$state" in
    questions:open | questions:answered) ;;
    change-requests:open | change-requests:accepted | change-requests:rejected) ;;
    *) fail "$path" "bad status '$state' for $dir"; continue ;;
  esac
  if [ -n "$freeze" ] && [ "$state" = open ] && not_later "$version" "$freeze"; then
    fail "$path" "open for $version; $freeze cannot be frozen"
  fi
done < "$files"

if [ "$status" -eq 0 ]; then
  if [ -n "$freeze" ]; then echo "Inbox allows freezing $freeze."; else echo "Inbox files are well formed."; fi
fi
exit $status
