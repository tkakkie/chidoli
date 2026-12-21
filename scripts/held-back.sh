#!/usr/bin/env bash
# Keeps some new conformance programs of v0.0.5 from the implementer until
# its work is done (docs/held-back-tests.md). Run by the orchestrator, never
# by an agent.
# Usage:
#   scripts/held-back.sh pick <worktree>
#       prints the programs of the worktree that the rule holds back
#   scripts/held-back.sh take <number> <checksum> <worktree>
#       moves them to the store, replacing those of the same path, then
#       prints as status does
#   scripts/held-back.sh status
#       prints "<number> <checksum>" of the store ("0 -" if it is empty)
#   scripts/held-back.sh check <number> <checksum>
#       passes only if a Codex run cannot read the store
#   scripts/held-back.sh give <number> <checksum> <worktree>
#       checks the same, then copies the programs into the worktree
# <number> <checksum> is the last recorded status: take, check and give do
# nothing unless the store has exactly that one, so a program that was lost
# or changed is noticed before a new status hides it.
# The rule: a program tests/v0.0.5/<chapter>/<name>.chi that is not in HEAD,
# and that v0.0.4 had not under the same chapter and name, is held back if
# the first eight hexadecimal digits of the SHA-256 of its path, from tests/
# on, are a multiple of five.
# The store is outside the repository, under the home directory, where the
# sandbox of scripts/isolate.sh lets no agent read. take makes the new store
# beside the old one ("next") and puts it in its place ("old" is the one
# before) before it removes a program from the worktree. If it is
# interrupted, next or old is left, every command refuses, and each program
# is still in the store, in old or in the worktree.
# Exit status: 0; 1 if something does not hold, with nothing moved or
# copied; 2 on a usage error.
set -euo pipefail
export LC_ALL=C

version=v0.0.5
# The tests of v0.0.4 as it was accepted; main may drop them later.
before=107f8cfc4a17f83df88ceb69ff624a9264b0f484:tests/v0.0.4
root="$HOME/.local/state/chidoli/held-back/$version"

here="$(cd "$(dirname "$0")" && pwd -P)"
store="$root/store"
usage() { sed -n '5,17p' "$0" >&2; exit 2; }
die() { echo "held-back.sh: $1" >&2; exit 1; }
sum() { shasum -a 256 | cut -d ' ' -f 1; }

# files <store>: its programs, one path a line, in order. Anything else in
# it is an error.
files() {
  local odd
  [ -d "$1" ] || return 0
  odd=$(cd "$1" && find . ! -type d ! \( -type f -path "./tests/$version/*" -name '*.chi' \)) || return 1
  [ -z "$odd" ] || { echo "held-back.sh: the store has something else: $odd" >&2; return 1; }
  (cd "$1" && find . -type f) | sed 's|^\./||' | sort
}

# status_of <store>: the number of programs and one checksum of their paths
# and bytes. It fails if one cannot be read.
status_of() {
  local list f hash n=0 all=""
  list=$(files "$1") || return 1
  [ -n "$list" ] || { echo "0 -"; return 0; }
  while IFS= read -r f; do
    hash=$(sum < "$1/$f") || return 1
    all="$all$hash  $f"$'\n'
    n=$((n + 1))
  done <<< "$list"
  hash=$(printf '%s' "$all" | sum) || return 1
  printf '%s %s\n' "$n" "$hash"
}

# recorded <number> <checksum>: the store has that status, and no take was
# interrupted.
recorded() {
  local now
  now=$(status_of "$store") || die "the store cannot be read"
  [ "$now" = "$1 $2" ] || die "the store has the status \"$now\", not \"$1 $2\""
}

# pick <worktree>: the rule at the top.
pick() {
  local list f hash
  git -C "$1" cat-file -e "$before" 2>/dev/null || die "$before is not in this repository"
  git -C "$1" diff --cached --quiet || die "the worktree has staged changes; unstage them first"
  [ -d "$1/tests/$version" ] || return 0
  list=$(cd "$1" && find "tests/$version" -name '*.chi' | sort) || die "the worktree cannot be read"
  [ -n "$list" ] || return 0
  while IFS= read -r f; do
    ! git -C "$1" cat-file -e "HEAD:$f" 2>/dev/null || continue
    ! git -C "$1" cat-file -e "$before/${f#"tests/$version/"}" 2>/dev/null || continue
    hash=$(printf '%s' "$f" | sum) || die "no checksum"
    [ $((16#${hash:0:8} % 5)) -ne 0 ] || printf '%s\n' "$f"
  done <<< "$list"
}

# hidden: the sandbox of a Codex run in this repository refuses to read the
# first program and to list the store, while it reads this script.
hidden() {
  local out first st=0
  first=$(files "$store" | sed -n 1p)
  [ -n "$first" ] || die "the store is empty"
  out=$(mktemp -d)
  "$here/isolate.sh" --read-only codex "$here/.." "$out" -- /bin/sh -c '
    cat "$0" >/dev/null || exit 3
    if cat "$1" >/dev/null 2>&1; then exit 4; fi
    if ls "$2" >/dev/null 2>&1; then exit 4; fi
    exit 5' "$here/held-back.sh" "$store/$first" "$store" >/dev/null 2>&1 || st=$?
  rm -rf "$out"
  case $st in
    5) ;;
    4) die "a Codex run can read the store; stop the experiment" ;;
    *) die "the sandbox could not be tested (status $st)" ;;
  esac
}

take() {
  local list f name where
  list=$(pick "$1")
  if [ -z "$list" ]; then status_of "$store"; return; fi
  # A list or a test that names one would show it, and miss it.
  while IFS= read -r f; do
    [ -f "$1/$f" ] && [ ! -L "$1/$f" ] || die "$f is not a file"
    name=${f#tests/}
    where=$(git -C "$1" grep -lF --untracked -e "$name" -- . ":(exclude)$f" | tr '\n' ' ') || true
    [ -z "$where" ] || die "$name is named in: $where"
  done <<< "$list"
  mkdir -p "$root"
  chmod 700 "$root"
  mkdir "$root/next"
  [ ! -d "$store" ] || cp -Rp "$store/." "$root/next/"
  while IFS= read -r f; do
    mkdir -p "$root/next/${f%/*}"
    cp "$1/$f" "$root/next/$f"
    cmp -s "$1/$f" "$root/next/$f" || die "$f was not copied"
  done <<< "$list"
  status_of "$root/next" >/dev/null || die "the new store cannot be read"
  [ ! -d "$store" ] || mv "$root/${store##*/}" "$root/old"
  mv "$root/next" "$store"
  while IFS= read -r f; do rm -f "$1/$f"; done <<< "$list"
  rm -rf "$root/old"
  status_of "$store"
}

give() {
  local list f
  list=$(files "$store") || die "the store cannot be read"
  while IFS= read -r f; do
    [ ! -e "$1/$f" ] || die "$f exists in the worktree"
  done <<< "$list"
  while IFS= read -r f; do
    mkdir -p "$1/${f%/*}"
    cp "$store/$f" "$1/$f"
  done <<< "$list"
}

[ $# -ge 1 ] || usage
command="$1"
shift
case "$command $#" in "pick 1" | "take 3" | "status 0" | "check 2" | "give 3") ;; *) usage ;; esac
if [ "$command" != pick ] && { [ -e "$root/next" ] || [ -e "$root/old" ]; }; then
  die "a take was interrupted; see \"If a take is interrupted\" in docs/held-back-tests.md"
fi
case "$command" in
  pick) pick "$(cd "$1" && pwd -P)" ;;
  status) status_of "$store" ;;
  take) recorded "$1" "$2"; take "$(cd "$3" && pwd -P)" ;;
  check)
    recorded "$1" "$2"
    hidden
    echo "The store is as recorded, and a Codex run cannot read it."
    ;;
  give) recorded "$1" "$2"; hidden; give "$(cd "$3" && pwd -P)" ;;
esac
