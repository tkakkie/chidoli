#!/usr/bin/env bash
# Fails when code in another language than Go, shell, C or Chidoli comes in
# ("Rules for everyone" in AGENTS.md). Called by scripts/check-docs.sh.
# Usage: scripts/check-languages.sh
#
# Two checks of every file, tracked or new:
#   - its kind (name or ending) is listed below, and the first line of a
#     script names sh or bash; .in and .out, the Chidoli source before and
#     after formatting (rule 15.7 of v0.0.2), only directly in $pairs_dir;
#   - in shell scripts and workflows, no command but those listed has a
#     quoted -e or -c argument or reads "-" from a here-document, the usual
#     ways to give a program as text.
# This finds what slips in by habit, not every way to run other code, and not
# what changes inside an exception; the reviews look for that. The lists are
# changed on a human/ branch, with the maintainer's approval: add a command
# here when its -e or -c takes no program.
set -euo pipefail
export LC_ALL=C

cd "$(git rev-parse --show-toplevel)"

# Commands whose -e or -c takes no program, or shell text.
commands=" [ [[ test sh bash cat cut echo find grep head sed tail tr wc cc clang codex gcc gh git go jq "
# The one folder for .in and .out files, not the folders below it.
pairs_dir="tests/v0.0.2/16"
# Exceptions until #117 is done: files of another kind, and the number of
# such uses in a file. A number that falls is lowered here.
other_files=" scripts/supervise.pl "
inline=(
  "scripts/orchestrate-lock.sh:4"
  "scripts/run-agent.sh:2"
  "scripts/test-scripts.sh:3"
)

status=0
bad() { echo "$1"; status=1; }

# The uses in file $1 with no listed command before them, one per line. A
# use is looked for in each part of a line between ; | & and (, with
# continued lines joined, the text in single quotes left out and closed
# command substitutions moved to the end; comment lines do not count.
whole_commands=":j
/\\\\\$/{
N
s/\\\\\n/ /
bj
}
s/'[^']*'/''/g
:a
s/\$(\([^()]*\))\(.*\)\$/_\2; \1/
ta"
inline_programs() {
  local use word
  { grep -vE '^[[:space:]]*#' "$1" |
    sed "$whole_commands" |
    grep -oE "[^;|&(]*[[:space:]](-[A-Za-z0-9]{0,2}[ec] *['\"]|- *<<)" || true; } |
    while IFS= read -r use; do
      case "$use" in *" -ge "[\'\"] | *" -le "[\'\"]) continue ;; esac    # numbers compared
      use="${use##* -exec }"; use="${use##* -execdir }"    # find runs what follows
      set -f
      for word in $use; do
        case "$word" in *=*) continue ;; esac
        case "$commands" in *" ${word##*/} "*) continue 2 ;; esac
      done
      printf '%s\n' "$use"
    done
}

# An exception for a file that is gone is removed too.
for path in $other_files ${inline[@]+"${inline[@]%:*}"}; do
  [ -f "$path" ] || bad "$path: is gone; remove its exception in scripts/check-languages.sh"
done

files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files -z --cached --others --exclude-standard > "$files"
while IFS= read -r -d '' path; do
  [ -f "$path" ] || continue
  case "$other_files" in *" $path "*) continue ;; esac
  case "${path##*/}" in
    *.go | go.mod | go.sum | *.sh | *.c | *.h | *.chi) ;;
    *.md | *.txt | *.yml | .gitignore | .gitkeep | LICENSE | CODEOWNERS) ;;
    *.in | *.out) [ "${path%/*}" = "$pairs_dir" ] || bad "$path: .in and .out files belong directly in $pairs_dir/ only; see scripts/check-languages.sh" ;;
    *) bad "$path: not a kind of file this repository uses; see scripts/check-languages.sh" ;;
  esac
  first=""
  IFS= read -r first < "$path" 2>/dev/null || true
  case "$first" in
    '#!/bin/sh' | '#!/bin/sh '* | '#!/bin/bash' | '#!/bin/bash '*) ;;
    '#!/usr/bin/sh' | '#!/usr/bin/sh '* | '#!/usr/bin/bash' | '#!/usr/bin/bash '*) ;;
    '#!/usr/bin/env sh' | '#!/usr/bin/env bash') ;;
    '#!'*) [ ! -x "$path" ] && [ "${path%.sh}" = "$path" ] || bad "$path: runs with an interpreter other than sh or bash: $first" ;;
    *) [ "${path%.sh}" = "$path" ] || bad "$path: its first line names neither sh nor bash" ;;
  esac
  case "$path" in *.sh | *.yml) ;; *) continue ;; esac
  allowed=0
  for entry in ${inline[@]+"${inline[@]}"}; do
    [ "${entry%:*}" = "$path" ] && allowed="${entry##*:}"
  done
  found=$(inline_programs "$path")
  count=$(printf '%s' "$found" | grep -c '' || true)
  if [ "$count" -gt "$allowed" ]; then
    bad "$path: $count programs given as text, $allowed allowed; see the top of scripts/check-languages.sh:"
    printf '%s\n' "$found"
  elif [ "$count" -lt "$allowed" ]; then
    bad "$path: lower its exception in scripts/check-languages.sh from $allowed to $count"
  fi
done < "$files"

[ "$status" -eq 0 ] && echo "Only the languages this repository uses."
exit $status
