#!/usr/bin/env bash
# Waits until a pull request with auto-merge on is merged, and brings its
# branch up to date with main whenever it falls behind, so it never stalls
# there unnoticed.
# Usage: scripts/wait-merge.sh <lock-token> <pr-number> [<minutes>]
#   Default 60 minutes. Reads use the maintainer's login; the branch update
#   is a write, so it runs as the App through scripts/orchestrate-lock.sh run,
#   and each pause between reads through hold.
# Exit statuses:
#   0    merged (prints the merge commit)
#   3    closed without merging
#   4    auto-merge is off
#   5    merge conflict with main
#   6    a check failed (prints its names; human-gate fails while
#        needs-human is on)
#   7    still not merged after <minutes>
#   1    a read or the branch update failed
#   2    usage error
#   122, 123, 125  from the lock; act on them as orchestrate-lock.sh says
set -uo pipefail

dir="$(cd "$(dirname "$0")" && pwd)"
L="$dir/orchestrate-lock.sh"
pause="${CHIDOLI_WAIT_SEC:-60}"   # overridden only by tests
[ $# -ge 2 ] && [[ "$2" =~ ^[0-9]+$ ]] && [[ "${3:-60}" =~ ^[0-9]+$ ]] || {
  echo "Usage: scripts/wait-merge.sh <lock-token> <pr-number> [<minutes>]" >&2
  exit 2
}
token="$1" pr="$2"
end=$(( $(date +%s) + ${3:-60} * 60 ))

lock_status() { case "$1" in 122|123|125) exit "$1" ;; esac; }

while :; do
  line=$(env -u GH_TOKEN gh pr view "$pr" --json state,mergeStateStatus,autoMergeRequest,mergeCommit,statusCheckRollup --jq '
    [.state, .mergeStateStatus, (if .autoMergeRequest then "on" else "off" end),
     (.mergeCommit.oid // "-"),
     ([.statusCheckRollup[]? | select((.conclusion // "") | test("^(FAILURE|CANCELLED|TIMED_OUT|ACTION_REQUIRED|STARTUP_FAILURE)$")) | (.name // .context)] | join(",") | if . == "" then "-" else . end)
    ] | join(" ")') || { echo "Could not read pull request #$pr." >&2; exit 1; }
  read -r state merge auto commit failed <<< "$line"
  case "$state" in
    MERGED) echo "#$pr merged as $commit."; exit 0 ;;
    CLOSED) echo "#$pr was closed without merging." >&2; exit 3 ;;
  esac
  [ "$auto" = on ] || { echo "#$pr has auto-merge off." >&2; exit 4; }
  [ "$merge" = DIRTY ] && { echo "#$pr conflicts with main." >&2; exit 5; }
  [ "$failed" != - ] && { echo "#$pr: failed checks: $failed" >&2; exit 6; }
  if [ "$merge" = BEHIND ]; then
    st=0
    app=$("$dir/app-token.sh") && [ -n "$app" ] || { echo "No App token." >&2; exit 1; }
    GH_TOKEN="$app" "$L" run "$token" -- gh pr update-branch "$pr" >/dev/null || st=$?
    lock_status "$st"
    [ "$st" -eq 0 ] || { echo "Could not update #$pr with main." >&2; exit 1; }
    echo "#$pr was behind main; updated it."
  fi
  [ "$(date +%s)" -lt "$end" ] || { echo "#$pr is still not merged ($merge)." >&2; exit 7; }
  st=0; "$L" hold "$token" $((pause + 60)) -- sleep "$pause" || st=$?
  lock_status "$st"
done
