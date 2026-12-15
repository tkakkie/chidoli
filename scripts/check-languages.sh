#!/usr/bin/env bash
# Fails when code in another language than Go, shell, C or chidoli comes in
# ("Rules for everyone" in AGENTS.md). Called by scripts/check-docs.sh.
# Usage: scripts/check-languages.sh
#
# Two checks of every file, tracked or new:
#   - its kind (name or ending) is listed below, and a first line that names
#     an interpreter names sh or bash;
#   - in shell scripts and workflows, no command but those listed is given a
#     program as text (-e '...' or -c '...').
# This finds what slips in by habit, not every way to run other code; the
# reviews look for the rest. An exception needs the maintainer's approval.
set -euo pipefail
export LC_ALL=C

cd "$(git rev-parse --show-toplevel)"

# Commands whose -e or -c takes no program, or shell text.
commands=" sh bash grep sed tr git test head tail "
# Exceptions until #117 is done: files of another kind, and the number of
# programs given as text in a file. A number that falls is lowered here.
other_files=" scripts/supervise.pl "
inline=(
  "scripts/orchestrate-lock.sh:4"
  "scripts/run-agent.sh:2"
  "scripts/test-scripts.sh:3"
)

status=0
bad() { echo "$1"; status=1; }

# The commands in file $1 that get a program as text, one per line;
# comment lines do not count.
inline_programs() {
  { grep -vE '^[[:space:]]*#' "$1" | grep -oE "[A-Za-z0-9_./-]+( +-[^ ]+)* +-[A-Za-z0-9]*[ec] *['\"]" || true; } |
    while IFS= read -r use; do
      name="${use%% *}"
      case "$commands" in *" ${name##*/} "*) ;; *) echo "$name" ;; esac
    done
}

files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files -z --cached --others --exclude-standard > "$files"
while IFS= read -r -d '' path; do
  [ -f "$path" ] || continue
  case "$other_files" in *" $path "*) continue ;; esac
  case "${path##*/}" in
    *.go | go.mod | go.sum | *.sh | *.c | *.h | *.chi) ;;
    *.md | *.txt | *.yml | .gitignore | .gitkeep | LICENSE | CODEOWNERS) ;;
    *) bad "$path: not a kind of file this repository uses; see scripts/check-languages.sh" ;;
  esac
  first=""
  IFS= read -r first < "$path" 2>/dev/null || true
  case "$first" in
    '#!/bin/sh' | '#!/usr/bin/env bash') ;;
    '#!'*) bad "$path: runs with an interpreter other than sh or bash: $first" ;;
  esac
  case "$path" in *.sh | *.yml) ;; *) continue ;; esac
  allowed=0
  for entry in "${inline[@]}"; do
    [ "${entry%:*}" = "$path" ] && allowed="${entry##*:}"
  done
  found=$(inline_programs "$path")
  count=$(printf '%s' "$found" | grep -c '' || true)
  if [ "$count" -gt "$allowed" ]; then
    bad "$path: $count programs given as text to commands other than$commands($allowed allowed):"
    printf '%s\n' "$found" | sort | uniq -c
  elif [ "$count" -lt "$allowed" ]; then
    bad "$path: lower its exception in scripts/check-languages.sh from $allowed to $count"
  fi
done < "$files"

[ "$status" -eq 0 ] && echo "Only the languages this repository uses."
exit $status
