#!/usr/bin/env bash
# Keeps some conformance programs from the implementer until its work is done
# (docs/held-back-tests.md). Run by the orchestrator, never by an agent.
# Usage:
#   scripts/held-back.sh pick <version> <worktree>
#       prints the programs of the worktree that the rule holds back
#   scripts/held-back.sh take <version> <worktree>
#       moves them to the store, then prints as status does
#   scripts/held-back.sh status <version>
#       prints "<number> <checksum>" of the store, for the issue
#   scripts/held-back.sh check <version> <number> <checksum>
#       passes only if the store is exactly the one with that status, and a
#       Codex run cannot read it
#   scripts/held-back.sh give <version> <number> <checksum> <worktree>
#       checks the same, then copies the programs into the worktree
# The rule: a program tests/<version>/<chapter>/<name>.chi that git does not
# track, whose version before (the last one under tests/ in HEAD) has no
# program of the same chapter and name, is held back if the first eight
# hexadecimal digits of the SHA-256 of its path, from tests/ on, are a
# multiple of five.
# The store is outside the repository, under the home directory, where the
# sandbox of scripts/isolate.sh lets no agent read (CHIDOLI_HELD_BACK is for
# tests only).
# Exit status: 0; 1 if a check fails or a program cannot be moved, with
# nothing moved; 2 on a usage error.
set -euo pipefail
export LC_ALL=C

here="$(cd "$(dirname "$0")" && pwd -P)"
usage() { sed -n '4,16p' "$0" >&2; exit 2; }
die() { echo "held-back.sh: $1" >&2; exit 1; }
sum() { shasum -a 256 | cut -d ' ' -f 1; }

[ $# -ge 2 ] || usage
command="$1" version="$2"
shift 2
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || usage
root="${CHIDOLI_HELD_BACK:-$HOME/.local/state/chidoli/held-back}"
store="$root/$version"

# files: the programs in the store, one path a line, in order. Anything
# else in it is an error.
files() {
  [ -d "$store" ] || return 0
  local odd
  odd=$(cd "$store" && find . ! -type d ! \( -type f -path "./tests/$version/*" -name '*.chi' \)) || return 1
  [ -z "$odd" ] || { echo "held-back.sh: the store has something else: $odd" >&2; return 1; }
  (cd "$store" && find tests -type f | sort)
}

# status: the number of programs and one checksum of their paths and bytes.
status() {
  local list n f
  list=$(files) || return 1
  [ -n "$list" ] || { echo "0 -"; return; }
  n=$(printf '%s\n' "$list" | wc -l | tr -d ' ')
  printf '%s %s\n' "$n" "$(printf '%s\n' "$list" | while IFS= read -r f; do
    printf '%s  %s\n' "$(sum < "$store/$f")" "$f"
  done | sum)"
}

# pick <worktree>: the rule at the top.
pick() {
  local before f rest hash
  before=$(git -C "$1" ls-tree --name-only HEAD tests/ | sed -n 's|^tests/\(v[0-9.]*\)$|\1|p' | { grep -vxF "$version" || true; } | sort -t . -k 1.2,1n -k 2,2n -k 3,3n | tail -1)
  git -C "$1" -c core.quotePath=false ls-files --others -- "tests/$version" | sort | while IFS= read -r f; do
    [[ "$f" =~ ^tests/$version/[0-9][0-9]/[a-z0-9_]+\.chi$ ]] || continue
    rest=${f#"tests/$version/"}
    [ -z "$before" ] || ! git -C "$1" cat-file -e "HEAD:tests/$before/$rest" 2>/dev/null || continue
    hash=$(printf '%s' "$f" | sum)
    [ $((16#${hash:0:8} % 5)) -ne 0 ] || printf '%s\n' "$f"
  done
}

# verify <number> <checksum>: the store has that status, and the sandbox of a
# Codex run in this repository refuses to read it, while it reads this script.
verify() {
  local now out first st=0
  now=$(status)
  [ "$now" = "$1 $2" ] || die "the store of $version is \"$now\", not \"$1 $2\""
  [ "$1" != 0 ] || die "the store of $version is empty"
  first="$store/$(files | head -1)"
  out=$(mktemp -d)
  "$here/isolate.sh" --read-only codex "$here/.." "$out" -- /bin/sh -c '
    cat "$0" >/dev/null || exit 3
    if cat "$1" >/dev/null 2>&1 || ls "$2" >/dev/null 2>&1; then exit 4; fi
    exit 5' "$here/held-back.sh" "$first" "$root" >/dev/null 2>&1 || st=$?
  rm -rf "$out"
  case $st in
    5) ;;
    4) die "a Codex run can read the store; stop the experiment" ;;
    *) die "the sandbox could not be tested (status $st)" ;;
  esac
}

case "$command" in
  pick)
    [ $# -eq 1 ] || usage
    pick "$1"
    ;;
  take)
    [ $# -eq 1 ] || usage
    worktree=$(cd "$1" && pwd -P)
    list=$(pick "$worktree")
    if [ -n "$list" ]; then
      while IFS= read -r f; do
        [ ! -e "$store/$f" ] || die "$f is in the store already"
        # A list or a test that names it would show it, and miss it.
        name=${f#tests/}
        where=$(git -C "$worktree" grep -lF --untracked -e "$name" -- . ":(exclude)$f" | tr '\n' ' ') || true
        [ -z "$where" ] || die "$name is named in: $where"
      done <<< "$list"
      while IFS= read -r f; do
        mkdir -p "$store/${f%/*}"
        mv -n "$worktree/$f" "$store/$f"
        [ -f "$store/$f" ] && [ ! -e "$worktree/$f" ] || die "$f could not be moved"
      done <<< "$list"
      chmod -R go-rwx "$root"
    fi
    status
    ;;
  status)
    [ $# -eq 0 ] || usage
    status
    ;;
  check)
    [ $# -eq 2 ] || usage
    verify "$1" "$2"
    echo "The store of $version is unchanged and out of a Codex run's reach."
    ;;
  give)
    [ $# -eq 3 ] || usage
    verify "$1" "$2"
    list=$(files)
    while IFS= read -r f; do
      [ ! -e "$3/$f" ] || die "$f exists in the worktree"
    done <<< "$list"
    while IFS= read -r f; do
      mkdir -p "$3/${f%/*}"
      cp "$store/$f" "$3/$f"
    done <<< "$list"
    ;;
  *) usage ;;
esac
