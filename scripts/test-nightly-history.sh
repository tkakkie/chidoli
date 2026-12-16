#!/usr/bin/env bash
# Tests scripts/nightly-history.sh in a throw-away repository. Run by
# scripts/test-scripts.sh.
# Usage: scripts/test-nightly-history.sh
set -euo pipefail

src="$(cd "$(dirname "$0")" && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
# Nothing here may touch the repository this was started from.
inherited=$(git rev-parse --local-env-vars)
unset $inherited
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.invalid GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.invalid
git init -q .
[ "$(git rev-parse --absolute-git-dir)" = "$(pwd -P)/.git" ] || { echo "FAIL not in the throw-away repository"; exit 1; }
git config commit.gpgsign false
git config core.hooksPath /dev/null

failed=0
# change <path>: commits a change there and prints the commit.
# The calls run in subshells, so the new content comes from the history.
change() {
  mkdir -p "$(dirname "$1")"
  { git rev-parse -q --verify HEAD || echo first; } > "$1"
  git add -A
  git commit -qm "$1"
  git rev-parse HEAD
}
# expect <name> <compare> <wanted lines, joined by ;> <run>...
expect() {
  local name="$1" compare="$2" want="$3" got st=0
  shift 3
  got=$(printf '%s\n' "$@" | sed '/^$/d' | "$src/nightly-history.sh" "$compare" 2>/dev/null | paste -sd ';' -) || st=$?
  if [ "$st" -eq 0 ] && [ "$got" = "$want" ]; then echo "ok   history: $name"
  else echo "FAIL history: $name (exit $st, got \"$got\", want \"$want\")"; failed=1; fi
}

change bench/gen/gen.go > /dev/null
old1=$(change bench/compiletime/main.go)
old2=$(change compiler/a.go)
expect "no runs yet" true ""
expect "one run is no row" true "base $old2" "1 success $old2"
expect "other changes keep the base and the row" true "base $old2;previous 2 1" "2 success $old2" "1 success $old1"
expect "the base is the last passing run, the row the two newest" true "base $old1;previous 3 2" \
  "3 failure $old2" "2 failure $old2" "1 success $old1"
expect "without a baseline the row stays" false "previous 2 1" "2 success $old2" "1 success $old1"

new1=$(change bench/compiletime/main.go)
for compare in true false; do
  expect "first run after a change, compare $compare" "$compare" "" "2 success $old2" "1 success $old1"
done
new2=$(change compiler/a.go)
# The second run after the change: one run before it may not fill the row.
expect "second run after a change" true "base $new1" "3 success $new1" "2 success $old2" "1 success $old1"
expect "second run after a change, no baseline" false "" "3 success $new1" "2 success $old2" "1 success $old1"
expect "second run after a change, the first one failed" true "" "3 failure $new1" "2 success $old2" "1 success $old1"
for compare in true false; do
  want="previous 4 3"
  [ "$compare" = false ] || want="base $new2;$want"
  expect "third run after a change, compare $compare" "$compare" "$want" "4 success $new2" "3 success $new1" "2 success $old2"
done

gen=$(change bench/gen/gen.go)
expect "a change of the generator counts too" true "" "4 success $new2" "3 success $new1"
change bench/README.md > /dev/null
expect "a change beside the two directories does not" true "base $gen" "5 success $gen" "4 success $new2"
missing=0123456789012345678901234567890123456789
expect "a commit that is not there does not count" true "" "6 success $missing" "5 success $gen"
st=0; "$src/nightly-history.sh" maybe < /dev/null > /dev/null 2>&1 || st=$?
if [ "$st" -eq 2 ]; then echo "ok   history: usage"; else echo "FAIL history: usage (exit $st)"; failed=1; fi
exit $failed
