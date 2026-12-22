#!/usr/bin/env bash
# Checks every file in inbox/ (format in inbox/README.md).
# Usage:
#   scripts/check-inbox.sh                    # format only (CI)
#   scripts/check-inbox.sh --freeze <vX.Y.Z>  # also freeze condition 3
# Files git ignores (such as .DS_Store) are not looked at. Allowed are
# inbox/README.md, a .gitkeep in each folder, and inbox files directly in
# inbox/questions/ or inbox/change-requests/: regular files named
# NNNN-slug.md, plain ASCII lines without CR, with exactly one line
# "- Version: vX.Y.Z" and one line "- Status: <value>", and no other line
# that looks like a version or status field. Allowed statuses: open or
# answered for questions; open, accepted or rejected for change requests.
# Anything else is an error. With --freeze it also fails while a file of
# that version or an earlier one is open. Any error blocks the freeze.
set -euo pipefail
export LC_ALL=C

cd "$(git rev-parse --show-toplevel)"
ver='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
freeze=""
if [ "${1:-}" = "--freeze" ]; then
  freeze="${2:?Usage: $0 --freeze <vX.Y.Z>}"
  [[ "$freeze" =~ $ver ]] || { echo "Bad version: $freeze" >&2; exit 2; }
elif [ -n "${1:-}" ]; then
  sed -n '2,14p' "$0" >&2
  exit 2
fi

status=0
fail() { echo "$1: $2"; status=1; }

# Compares two canonical decimal numbers of any length: prints <, = or >.
cmpnum() {
  if [ "${#1}" -ne "${#2}" ]; then
    if [ "${#1}" -lt "${#2}" ]; then echo '<'; else echo '>'; fi
  elif [[ "$1" < "$2" ]]; then echo '<'
  elif [[ "$1" > "$2" ]]; then echo '>'
  else echo '='; fi
}
# $1 is not later than $2 (both valid versions).
not_later() {
  # Split without a here-string, which needs a temporary file in some
  # versions of bash and gives empty numbers when it cannot be made (#587).
  local a="${1#v}" b="${2#v}" a1 a2 a3 b1 b2 b3 c
  a1=${a%%.*} a3=${a##*.} a2=${a#*.} a2=${a2%%.*}
  b1=${b%%.*} b3=${b##*.} b2=${b#*.} b2=${b2%%.*}
  c=$(cmpnum "$a1" "$b1"); [ "$c" = '=' ] || { [ "$c" = '<' ]; return; }
  c=$(cmpnum "$a2" "$b2"); [ "$c" = '=' ] || { [ "$c" = '<' ]; return; }
  c=$(cmpnum "$a3" "$b3"); [ "$c" != '>' ]
}

files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files -z --cached --others --exclude-standard -- inbox > "$files"
while IFS= read -r -d '' path; do
  [ -e "$path" ] || [ -L "$path" ] || continue  # deleted in the working tree
  if [ -L "$path" ] || [ ! -f "$path" ]; then
    fail "$path" "not a regular file"; continue
  fi
  case "$path" in
    inbox/README.md | inbox/questions/.gitkeep | inbox/change-requests/.gitkeep) continue ;;
    inbox/questions/* | inbox/change-requests/*) ;;
    *) fail "$path" "not allowed here (inbox files go in inbox/questions/ or inbox/change-requests/)"; continue ;;
  esac
  dir="${path#inbox/}"; dir="${dir%%/*}"
  name="${path#inbox/"$dir"/}"
  if [[ ! "$name" =~ ^[0-9]{4}-[a-z0-9]+(-[a-z0-9]+)*\.md$ ]]; then
    fail "$path" "not an inbox file (name it NNNN-short-slug.md, directly in the folder)"; continue
  fi
  # Only printable ASCII, tab and LF (no CR, NUL, other control or non-ASCII bytes).
  if [ "$(tr -d '\t\n\040-\176' < "$path" | wc -c)" -ne 0 ]; then
    fail "$path" "contains CR, control or non-ASCII bytes"; continue
  fi
  # Every line that could be read as a version or status field.
  loose=$(grep -icE '^[[:space:]>*+_`-]*(version|status)[[:space:]*_`]*:' "$path" || true)
  versions=$(grep -E '^- Version: ' "$path" || true)
  statuses=$(grep -E '^- Status: ' "$path" || true)
  nv=$(printf '%s' "$versions" | grep -c '^' || true)
  ns=$(printf '%s' "$statuses" | grep -c '^' || true)
  if [ "$nv" -ne 1 ] || [ "$ns" -ne 1 ] || [ "$loose" -ne 2 ]; then
    fail "$path" "needs exactly one '- Version: ' line and one '- Status: ' line, and no other line like them"; continue
  fi
  version="${versions#- Version: }"
  state="${statuses#- Status: }"
  if [[ ! "$version" =~ $ver ]]; then
    fail "$path" "bad version '$version' (want vX.Y.Z, no leading zeros)"; continue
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
