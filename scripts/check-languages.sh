#!/usr/bin/env bash
# Fails when code in another language than Go, shell, C or Chidoli comes in
# ("Rules for everyone" in AGENTS.md). Called by scripts/check-docs.sh.
# Usage: scripts/check-languages.sh
#
# Two checks of every file, tracked or new:
#   - its kind (name or ending) is listed below, and the first line of a
#     script names sh or bash; .in and .out, the Chidoli source before and
#     after formatting (rule 15.7), only directly in $pairs_dirs;
#   - in shell scripts and workflows, no command but those listed has a
#     quoted -e or -c argument or reads "-" from a here-document, the usual
#     ways to give a program as text.
# This finds what slips in by habit, not every way to run other code; the
# reviews look for that. The lists are
# changed on a human/ branch, with the maintainer's approval: add a command
# here when its -e or -c takes no program.
set -euo pipefail
export LC_ALL=C

cd "$(git rev-parse --show-toplevel)"

# Commands whose -e or -c takes no program, or shell text.
commands=" [ [[ test sh bash cat cut echo find grep head sed tail tr wc cc clang codex gcc gh git go jq "
# The folders for .in and .out files: tests/v<version>/16 of every version
# from v0.0.2 on (section 16 is the formatter's), not the folders below them.
pairs_dirs="tests/v<version>/16 (v0.0.2 and later)"
in_pairs_dir() {
  local n='(0|[1-9][0-9]*)'
  [[ "$1" =~ ^tests/v$n\.$n\.$n/16/[^/]+$ ]] || return 1
  case "${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}" in 0.0.0 | 0.0.1) return 1 ;; esac
}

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

files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files -z --cached --others --exclude-standard > "$files"
while IFS= read -r -d '' path; do
  [ -f "$path" ] || continue
  case "${path##*/}" in
    *.go | go.mod | go.sum | *.sh | *.c | *.h | *.chi) ;;
    *.md | *.txt | *.yml | .gitignore | .gitkeep | LICENSE | CODEOWNERS) ;;
    *.in | *.out) in_pairs_dir "$path" || bad "$path: .in and .out files belong directly in $pairs_dirs only; see scripts/check-languages.sh" ;;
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
  found=$(inline_programs "$path")
  if [ -n "$found" ]; then
    bad "$path: a program given as text; see the top of scripts/check-languages.sh:"
    printf '%s\n' "$found"
  fi
done < "$files"

[ "$status" -eq 0 ] && echo "Only the languages this repository uses."
exit $status
