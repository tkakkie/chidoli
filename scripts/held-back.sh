#!/usr/bin/env bash
# Keeps some new conformance programs of v0.0.6 from the implementer until
# its work is done (docs/held-back-tests.md). Run by the orchestrator, never
# by an agent.
# Usage:
#   scripts/held-back.sh pick <worktree>
#       prints the programs of the worktree that the rule holds back
#   scripts/held-back.sh take <number> <checksum> <worktree>
#       copies them to the store and prints its new status
#   scripts/held-back.sh correct <number> <checksum> <worktree>
#       the same, but may replace programs that the store has
#   scripts/held-back.sh clear <number> <checksum> <worktree>
#       removes from the worktree what the store has, byte for byte
#   scripts/held-back.sh check <number> <checksum> [<review|write> <worktree> <out-dir>]
#       passes only if a Codex run cannot read the store: one with that mode,
#       worktree and output directory, or a review of this checkout
#   scripts/held-back.sh give <number> <checksum> <worktree>
#       checks the same, then copies the programs into the worktree
#   scripts/held-back.sh release <number> <checksum>
#       ends the holding back: renames the store to v0.0.6.released, after
#       which every command but this one and pick refuses
# <number> <checksum> is the last recorded status ("0 -" at first): the
# number of their files and a checksum of the paths and bytes. Each status has
# a directory of its own in the store, which is never changed. Every command
# with a status verifies it first, so a lost or changed program is noticed,
# and a command that was interrupted is run again with the same status, also
# release, which then finds the store renamed. With "0 -", check passes only
# if there is no store.
# The rule: a program tests/v0.0.6/<chapter>/<name>.chi that is not in HEAD,
# and that v0.0.5 had not under the same chapter and name, is held back if
# the first eight hexadecimal digits of the SHA-256 of its path, from tests/
# on, are a multiple of five.
# A test of several modules is a directory tests/v0.0.6/<chapter>/<name>
# (15.1). It is one thing: the rule takes the path of the directory, one that
# HEAD has is never held back, whatever is added to it, and every command
# takes, replaces, removes or copies all its files or none.
# The store is outside the repository, under the home directory, where the
# sandbox of scripts/isolate.sh lets no agent read.
# Every command but pick adds a line to effort.tsv beside the store: time,
# command, seconds, exit status. A line that cannot be written is left out.
# Exit status: 0; 1 if something does not hold, with nothing changed; 2 on a
# usage error.
set -euo pipefail
export LC_ALL=C

version=v0.0.6
# The tests of v0.0.5 as it was accepted; main may drop them later.
before=14681177f3c5fc29201a06df43ce23bb66bcd4b9:tests/v0.0.5
root="$HOME/.local/state/chidoli/held-back/$version"
released="$root.released"

here="$(cd "$(dirname "$0")" && pwd -P)"
usage() { sed -n '5,21p' "$0" >&2; exit 2; }
die() { echo "held-back.sh: $1" >&2; exit 1; }
sum() { shasum -a 256 | cut -d ' ' -f 1; }

# split <list>: sets lines to the lines of a list that is not empty. The loops
# below walk it in the shell itself: a loop fed by a here-string is skipped
# when bash cannot make the temporary file that it may need (#587).
split() {
  local IFS=$'\n'
  set -f
  # shellcheck disable=SC2206
  lines=($1)
  set +f
  [ "${#lines[@]}" -gt 0 ] || die "a list has no lines"
}

# unit_of <path>: sets unit to the test that the file belongs to: the
# directory of a test of several modules, or else the file itself.
unit_of() {
  local rest="${1#"tests/$version/"}"
  unit="$1"
  case "$rest" in
    */*/*)
      unit="${rest#*/}"
      unit="tests/$version/${rest%%/*}/${unit%%/*}"
      ;;
  esac
}

# split_units <list>: sets units to the tests of a sorted list of files.
split_units() {
  local f last=""
  units=()
  split "$1"
  for f in "${lines[@]}"; do
    unit_of "$f"
    [ "$unit" = "$last" ] || units+=("$unit")
    last="$unit"
  done
}

# single <unit>: whether it is a test of one file. Only a directory has a
# name without .chi, which take makes sure of.
single() { [ "${1%.chi}" != "$1" ]; }

# plain <directory>: it is one, no link, with only files in it, no links and
# no directories.
plain() {
  local odd
  [ -d "$1" ] && [ ! -L "$1" ] || die "$1 is not a directory"
  odd=$(find "$1" -mindepth 1 ! -type f) || die "$1 cannot be read"
  [ -z "$odd" ] || die "a test of several modules has only files: $odd"
}

# files <store>: its programs, one path a line, in order. Anything else in
# it is an error.
files() {
  local odd
  [ -d "$1" ] || return 0
  odd=$(cd "$1" && find . ! -type d ! \( -type f -path "./tests/$version/*" -name '*.chi' \)) || return 1
  [ -z "$odd" ] || { echo "held-back.sh: the store has something else: $odd" >&2; return 1; }
  (cd "$1" && find . -type f) | sed 's|^\./||' | sort
}

# status_of <store>: the number of files and one checksum of their paths and
# bytes. It fails if one cannot be read.
status_of() {
  local list f hash n=0 all=""
  list=$(files "$1") || return 1
  [ -n "$list" ] || { echo "0 -"; return 0; }
  split "$list"
  for f in "${lines[@]}"; do
    hash=$(sum < "$1/$f") || return 1
    all="$all$hash  $f"$'\n'
    n=$((n + 1))
  done
  hash=$(printf '%s' "$all" | sum) || return 1
  printf '%s %s\n' "$n" "$hash"
}

# recorded <number> <checksum>: sets store to the directory of that status,
# which must hold exactly that; it is not there for "0 -".
recorded() {
  local now
  store="$root/$1-$2"
  now=$(status_of "$store") || die "the store cannot be read"
  [ "$now" = "$1 $2" ] || die "the store has not the status \"$1 $2\" but \"$now\""
}

# none: no status has a directory in the store.
none() {
  local d
  for d in "$root"/[1-9]*-*; do
    [ ! -e "$d" ] || die "the recorded status is \"0 -\", but there is a store: ${d##*/}"
  done
}

# pick <worktree>: the rule at the top.
pick() {
  local list f hash last="" held=""
  git -C "$1" cat-file -e "$before" 2>/dev/null || die "$before is not in this repository"
  git -C "$1" diff --cached --quiet || die "the worktree has staged changes; unstage them first"
  [ -d "$1/tests/$version" ] || return 0
  # The lists here contain one path per line.
  list=$(cd "$1" && find "tests/$version" -name $'*\n*') || die "the worktree cannot be read"
  [ -z "$list" ] || die "a name has a line break: $list"
  list=$(cd "$1" && find "tests/$version" -name '*.chi' | sort) || die "the worktree cannot be read"
  [ -n "$list" ] || return 0
  split "$list"
  for f in "${lines[@]}"; do
    unit_of "$f"
    if [ "$unit" != "$last" ]; then
      last="$unit" held=""
      ! git -C "$1" cat-file -e "HEAD:$unit" 2>/dev/null || continue
      ! git -C "$1" cat-file -e "$before/${unit#"tests/$version/"}" 2>/dev/null || continue
      hash=$(printf '%s' "$unit" | sum) || die "no checksum"
      [ $((16#${hash:0:8} % 5)) -ne 0 ] || held=yes
    fi
    [ -z "$held" ] || printf '%s\n' "$f"
  done
}

# hidden (<review|write> <worktree> <out-dir>, or nothing): the sandbox of such a Codex
# run refuses to read the first program and to list the store, while it
# reads the worktree, which has no copy of a program itself.
hidden() {
  local mode=review tree="$here/.." out="" made="" first list f st=0
  if [ $# -gt 0 ]; then
    [ $# -eq 3 ] && [ -d "$2" ] && [ -d "$3" ] || die "no such run: $*"
    mode="$1" tree="$2" out="$3"
  fi
  first=$(files "$store" | sed -n 1p)
  [ -n "$first" ] || die "the store is empty"
  if [ $# -gt 0 ]; then
    list=$(files "$store") || die "the store cannot be read"
    split_units "$list"
    for f in "${units[@]}"; do
      [ ! -e "$tree/$f" ] || die "the worktree of the run has $f"
    done
  fi
  [ -n "$out" ] || { out=$(mktemp -d); made="$out"; }
  local run=("$here/isolate.sh")
  [ "$mode" = write ] || run+=(--read-only)
  "${run[@]}" codex "$tree" "$out" -- /bin/sh -c '
    ls "$0" >/dev/null || exit 3
    if cat "$1" >/dev/null 2>&1; then exit 4; fi
    if ls "$2" >/dev/null 2>&1; then exit 4; fi
    exit 5' "$tree" "$store/$first" "$root" >/dev/null 2>&1 || st=$?
  [ -z "$made" ] || rm -rf "$made"
  case $st in
    5) ;;
    4) die "a Codex run can read the store; stop the experiment" ;;
    *) die "the sandbox could not be tested (status $st)" ;;
  esac
}

# take <worktree> <take|correct>
take() {
  local list f name where status st odd
  list=$(pick "$1") || exit 1
  if [ -z "$list" ]; then status_of "$store"; return; fi
  split_units "$list"
  for f in "${units[@]}"; do
    # A list or a test that names one would show it, and miss it.
    name=${f#tests/}
    st=0
    if single "$f"; then
      [ -f "$1/$f" ] && [ ! -L "$1/$f" ] || die "$f is not a file"
      [ "$2" = correct ] || [ ! -e "$store/$f" ] || cmp -s "$1/$f" "$store/$f" || die "the store has another $f; rename the new one, or use correct"
      where=$(git -C "$1" grep -lF --untracked -e "$name" -- . ":(exclude)$f") || st=$?
    else
      [[ "${f##*/}" =~ ^[A-Za-z0-9_-]+$ ]] || die "$f is no name of a test"
      plain "$1/$f"
      odd=$(find "$1/$f" -mindepth 1 ! -name '*.chi') || die "$f cannot be read"
      [ -z "$odd" ] || die "a test of several modules has only .chi files: $odd"
      [ -f "$1/$f/main.chi" ] || die "$f has no main.chi"
      [ "$2" = correct ] || [ ! -e "$store/$f" ] || diff -r "$1/$f" "$store/$f" >/dev/null 2>&1 || die "the store has another $f; rename the new one as a whole, or use correct"
      # Not a longer name, nor the test of one file with the same name; but
      # one before the full stop of a sentence, or before several.
      where=$(git -C "$1" grep -lE --untracked -e "${name//./[.]}[.]*([^A-Za-z0-9_.-]|\$)" -- . ":(exclude)$f") || st=$?
    fi
    [ "$st" -le 1 ] || die "the worktree could not be searched for $name (status $st)"
    [ -z "$where" ] || die "$name is named in: $where"
  done
  mkdir -p "$root"
  chmod 700 "$root"
  new=$(mktemp -d "$root/new.XXXXXX")
  [ ! -d "$store" ] || cp -Rp "$store/." "$new/"
  # A module that a correction removed goes, too.
  for f in "${units[@]}"; do single "$f" || rm -rf "${new:?}/$f"; done
  split "$list"
  for f in "${lines[@]}"; do
    mkdir -p "$new/${f%/*}"
    cp "$1/$f" "$new/$f"
  done
  status=$(status_of "$new") || die "the new store cannot be read"
  # An earlier run may have made the same one.
  if [ -d "$root/${status/ /-}" ]; then
    [ "$(status_of "$root/${status/ /-}")" = "$status" ] || die "the store of $status is damaged"
  else
    mv "$new" "$root/${status/ /-}"
  fi
  echo "$status"
}

# same_rest <worktree> <directory>: it is as a whole what the store has, or
# what a clear that was interrupted left of that: that clear first gave
# main.chi the name of the mark, and nothing else does.
mark=main.chi.clearing
same_rest() {
  local at="$1/$2" list f
  plain "$at"
  ! diff -r "$at" "$store/$2" >/dev/null 2>&1 || return 0
  list=$(find "$at" -mindepth 1) || die "$2 cannot be read"
  [ -n "$list" ] || return 0
  [ ! -e "$at/main.chi" ] && cmp -s "$at/$mark" "$store/$2/main.chi" || die "the store has not this $2; take it first"
  split "$list"
  for f in "${lines[@]}"; do
    f="${f##*/}"
    [ "$f" = "$mark" ] || cmp -s "$at/$f" "$store/$2/$f" || die "the store has not this $2/$f; take it first"
  done
}

# clear <worktree>: it checks everything before it removes anything.
clear() {
  local list f u alone=() whole=()
  list=$(pick "$1") || exit 1
  if [ -n "$list" ]; then
    split_units "$list"
    for u in "${units[@]}"; do
      if single "$u"; then alone+=("$u"); else whole+=("$u"); fi
    done
  fi
  # What is left of a directory may have no program that pick sees.
  list=$(files "$store") || die "the store cannot be read"
  if [ -n "$list" ]; then
    split_units "$list"
    for u in "${units[@]}"; do
      single "$u" || { [ ! -e "$1/$u" ] && [ ! -L "$1/$u" ]; } ||
        git -C "$1" cat-file -e "HEAD:$u" 2>/dev/null || whole+=("$u")
    done
  fi
  for f in ${alone[@]+"${alone[@]}"}; do
    cmp -s "$1/$f" "$store/$f" || die "the store has not this $f; take it first"
  done
  for u in ${whole[@]+"${whole[@]}"}; do same_rest "$1" "$u"; done
  for f in ${alone[@]+"${alone[@]}"}; do rm "$1/$f"; done
  for u in ${whole[@]+"${whole[@]}"}; do
    [ -d "$1/$u" ] || continue # It is in both lists.
    [ ! -e "$1/$u/main.chi" ] || mv "$1/$u/main.chi" "$1/$u/$mark"
    list=$(find "$1/$u" -type f -name '*.chi') || die "$u cannot be read"
    if [ -n "$list" ]; then
      split "$list"
      for f in "${lines[@]}"; do rm "$f"; done
    fi
    rm -f "${1:?}/$u/$mark"
    rmdir "$1/$u"
  done
}

# no_mix <worktree> <directory>: it is a directory with nothing that the
# store has not, but for the parts of a give that was interrupted.
no_mix() {
  local list f
  plain "$1/$2"
  list=$(cd "$1" && find "$2" -type f) || die "$2 cannot be read"
  [ -n "$list" ] || return 0
  split "$list"
  for f in "${lines[@]}"; do
    [ -f "$store/${f%.part}" ] || die "the worktree has another $2, with $f"
  done
}

# give <worktree>
give() {
  local list f main
  # A run of Codex reads its own checkout and this one, whatever its worktree.
  main=$(cd "$(git -C "$1" rev-parse --path-format=absolute --git-common-dir)/.." && pwd -P) || die "no common directory"
  for f in "$main" "$(cd "$here/.." && pwd -P)"; do
    case "$1/" in "$f"/*) die "$1 is inside $f, which every Codex run can read" ;; esac
  done
  list=$(files "$store") || die "the store cannot be read"
  split "$list"
  for f in "${lines[@]}"; do
    [ ! -e "$1/$f" ] || cmp -s "$store/$f" "$1/$f" || die "the worktree has another $f"
  done
  # A directory with a file that the store has not would be a mix of two tests.
  split_units "$list"
  for f in "${units[@]}"; do
    single "$f" || { [ ! -e "$1/$f" ] && [ ! -L "$1/$f" ]; } || no_mix "$1" "$f"
  done
  # Each copy appears whole, so a give that was interrupted is run again.
  split "$list"
  for f in "${lines[@]}"; do
    mkdir -p "$1/${f%/*}"
    rm -f "$1/$f.part" # It might be a link.
    cp "$store/$f" "$1/$f.part"
    mv -f "$1/$f.part" "$1/$f"
  done
}

new=""
effort=""
effort_log="${root%/*}/effort.tsv"
finish() {
  local st=$?
  [ -z "$new" ] || rm -rf "$new"
  # Only into a plain file with one name: a link could lead into the store,
  # and a pipe would wait.
  [ -z "$effort" ] || { { [ -e "$effort_log" ] || [ -L "$effort_log" ]; } &&
    [ -z "$(find "$effort_log" -prune -type f -links 1 2>/dev/null)" ]; } || {
    mkdir -p "${effort_log%/*}" &&
      printf '%s\t%s\t%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$effort" "$SECONDS" "$st" >> "$effort_log"
  } 2>/dev/null || true
}
trap finish EXIT
# release: the status that is released goes into the file "status", then one
# rename does it. Run again, it only verifies, with that status alone.
release() {
  if [ -e "$released" ] || [ -L "$released" ]; then
    [ ! -e "$root" ] || die "there are a store and a released one"
    [ "$(cat "$released/status")" = "$1 $2" ] || die "another status was released: $(cat "$released/status")"
    root="$released"
  fi
  recorded "$1" "$2"
  [ "$1" != 0 ] || none
  if [ "$root" != "$released" ]; then
    mkdir -p "$root"
    echo "$1 $2" > "$root/status"
    mv "$root" "$released"
  fi
  echo "The store of the status $1 $2 is released."
}

[ $# -ge 1 ] || usage
command="$1"
shift
case "$command $#" in
  "pick 1") worktree="$1" ;;
  "check 2" | "check 5" | "release 2") worktree="" ;;
  "take 3" | "correct 3" | "clear 3" | "give 3") worktree="$3" ;;
  *) usage ;;
esac
[ "$command" = pick ] || [ "$1 $2" = "0 -" ] || [[ "$1 $2" =~ ^[1-9][0-9]*\ [0-9a-f]{64}$ ]] || usage
if [ $# -eq 5 ] && [ "$3" != review ] && [ "$3" != write ]; then usage; fi
[ "$command" = pick ] || effort="$command"
if [ -n "$worktree" ]; then
  # The dot keeps line breaks at the end of the path, for the check below.
  top=$(cd "$worktree" 2>/dev/null && git rev-parse --show-toplevel 2>/dev/null && echo .) || die "$worktree is not a worktree"
  worktree="${top%$'\n'.}"
  # The lists have one path a line.
  case "$worktree" in *$'\n'*) die "the path of the worktree has a line break" ;; esac
elif [ "$command" != check ] && [ "$command" != release ]; then
  usage
fi
case "$command" in
  pick) ;;
  release) release "$1" "$2"; exit 0 ;;
  *)
    [ ! -e "$released" ] && [ ! -L "$released" ] || die "the store is released; see \"The release\" in docs/held-back-tests.md"
    recorded "$1" "$2"
    ;;
esac
case "$command" in
  pick) pick "$worktree" ;;
  take | correct) take "$worktree" "$command" ;;
  clear) clear "$worktree" ;;
  check)
    run=()
    if [ $# -eq 5 ]; then
      # Checked one by one: a path that is wrong must not become a default.
      tree=$(cd "$4" 2>/dev/null && pwd -P) || die "$4 is not a directory"
      out=$(cd "$5" 2>/dev/null && pwd -P) || die "$5 is not a directory"
      [ -n "$4" ] && [ -n "$5" ] || die "an empty path"
      run=("$3" "$tree" "$out")
    fi
    if [ "$1" = 0 ]; then
      none
      echo "No program is held back."
      exit 0
    fi
    hidden ${run[@]+"${run[@]}"}
    echo "The store is as recorded, and a Codex run cannot read it."
    ;;
  give)
    hidden
    give "$worktree"
    ;;
esac
