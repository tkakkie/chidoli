#!/usr/bin/env bash
# Chooses what the nightly benchmark job compares HEAD with
# (.github/workflows/nightly.yml, docs/design/compile-time.md).
# Usage: scripts/nightly-history.sh <true|false> < <runs>
#   <runs>: the finished nightly runs on main, newest first, one for each
#   line: "<id> <conclusion> <commit>".
#   true or false: whether the compile time is compared with a baseline.
# Prints at most two lines:
#   base <commit>          the last passing nightly
#   previous <id> <id>     the two newest runs, for targets missed three
#                          times in a row
# A run counts only if it measured the same thing: if bench/gen and
# bench/compiletime are at its commit what they are at HEAD. So the first run
# after a change there has no base, and no row of misses reaches back over
# the change, however many runs came since and whether or not a baseline is
# compared. An older run never stands in for one that does not count.
# scripts/test-nightly-history.sh tests this script.
set -euo pipefail

compare="${1:-}"
case "$compare" in true | false) ;; *) sed -n '4,4p' "$0" >&2; exit 2 ;; esac

# same <commit>: a commit that is not in the repository is not the same; any
# other failure of git ends the script.
same() {
  local st=0
  git cat-file -e "$1^{commit}" 2>/dev/null || return 1
  git diff --quiet "$1" HEAD -- bench/gen bench/compiletime || st=$?
  [ "$st" -le 1 ] || { echo "Could not compare $1 with HEAD." >&2; exit 1; }
  return "$st"
}

n=0 row="" base_seen=""
while read -r id conclusion commit; do
  n=$((n + 1))
  if [ "$n" -le 2 ]; then
    if same "$commit"; then
      row="$row $id"
    else
      echo "Run $id measured something else: the row of misses starts after it." >&2
      row="$row -"
    fi
  fi
  if [ -z "$base_seen" ] && [ "$conclusion" = success ]; then
    base_seen=1
    if [ "$compare" = true ]; then
      if same "$commit"; then
        echo "base $commit"
      else
        echo "The last passing run, $id, measured something else: no comparison." >&2
      fi
    fi
  fi
done
case "$row" in
  *-*) ;;
  " "*" "*) echo "previous$row" ;;
esac
