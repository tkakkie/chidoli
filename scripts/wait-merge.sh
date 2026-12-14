#!/usr/bin/env bash
# Waits until a pull request with auto-merge on is merged, and brings its
# branch up to date with main whenever it falls behind, so it never stalls
# there unnoticed.
# Usage: scripts/wait-merge.sh <lock-token> <pr-number> [<minutes>]
#   Default 60 minutes. Reads use the maintainer's login; the branch update
#   is a write, so it runs as the App through scripts/orchestrate-lock.sh run,
#   and each pause between reads through hold. The lock is checked before
#   every read and every update.
# Exit statuses:
#   0    merged (prints the merge commit)
#   3    closed without merging
#   4    auto-merge is off
#   5    merge conflict with main
#   6    a check failed (prints its names; human-gate fails while
#        needs-human is on)
#   7    still not merged after <minutes>
#   8    the pull request's base is not main; nothing was updated
#   1    a read, the App token, the branch update or a pause failed
#   2    usage error
#   122, 123, 125  from the lock; act on them as orchestrate-lock.sh says
set -uo pipefail

dir="$(cd "$(dirname "$0")" && pwd)"
L="$dir/orchestrate-lock.sh"
pause="${CHIDOLI_WAIT_SEC:-60}"   # overridden only by tests
[ $# -ge 2 ] && [ $# -le 3 ] && [ -n "$1" ] && [[ "$2" =~ ^[1-9][0-9]*$ ]] &&
  [[ "${3-60}" =~ ^[0-9]{1,6}$ ]] || {
  echo "Usage: scripts/wait-merge.sh <lock-token> <pr-number> [<minutes>]" >&2
  exit 2
}
token="$1" pr="$2"
end=$(( $(date +%s) + 10#${3-60} * 60 ))

# lock <status> <what>: passes the lock's statuses through; any other
# failure is status 1.
lock() {
  case "$1" in
    0) ;;
    122|123|125) exit "$1" ;;
    *) echo "#$pr: $2 failed (status $1)." >&2; exit 1 ;;
  esac
}

# A check run fails by its conclusion, a commit status by its state.
q='[(.state // "-"), (.mergeStateStatus // "-"),
    (if .autoMergeRequest then "on" else "off" end),
    (.baseRefName // "-"), (.mergeCommit.oid // "-"),
    ([.statusCheckRollup[]? | select(
       if .__typename == "StatusContext"
       then (.state // "") | test("^(FAILURE|ERROR)$")
       else (.conclusion // "") | test("^(FAILURE|CANCELLED|TIMED_OUT|ACTION_REQUIRED|STARTUP_FAILURE|STALE)$")
       end) | (.name // .context // "?")] | join(",") | if . == "" then "-" else . end)
   ] | join("\t")'

while :; do
  st=0; "$L" check "$token" >/dev/null || st=$?; lock "$st" "the lock check"
  line=$(env -u GH_TOKEN -u GITHUB_TOKEN gh pr view "$pr" \
    --json state,mergeStateStatus,autoMergeRequest,baseRefName,mergeCommit,statusCheckRollup \
    --jq "$q") && [ -n "$line" ] || { echo "Could not read pull request #$pr." >&2; exit 1; }
  IFS=$'\t' read -r state merge auto base commit failed <<< "$line"
  case "$state" in
    MERGED) echo "#$pr merged as $commit."; exit 0 ;;
    CLOSED) echo "#$pr was closed without merging." >&2; exit 3 ;;
  esac
  [ "$auto" = on ] || { echo "#$pr has auto-merge off." >&2; exit 4; }
  [ "$merge" = DIRTY ] && { echo "#$pr conflicts with main." >&2; exit 5; }
  [ "$failed" != - ] && { echo "#$pr: failed checks: $failed" >&2; exit 6; }
  if [ "$merge" = BEHIND ]; then
    [ "$base" = main ] || { echo "#$pr is based on $base, not main." >&2; exit 8; }
    st=0; "$L" check "$token" >/dev/null || st=$?; lock "$st" "the lock check"
    app=$("$dir/app-token.sh") && [[ "$app" =~ ^[^[:space:]]+$ ]] ||
      { echo "No App token." >&2; exit 1; }
    st=0
    env -u GITHUB_TOKEN GH_TOKEN="$app" "$L" run "$token" -- gh pr update-branch "$pr" >/dev/null || st=$?
    unset app
    lock "$st" "the update with main"
    echo "#$pr was behind main; updated it."
  fi
  [ "$(date +%s)" -lt "$end" ] || { echo "#$pr is still not merged ($merge)." >&2; exit 7; }
  st=0; "$L" hold "$token" $((pause + 60)) -- sleep "$pause" || st=$?
  lock "$st" "the pause"
done
