#!/usr/bin/env bash
# Waits until a pull request with auto-merge on is merged, and brings its
# branch up to date with main whenever it falls behind, so it never stalls
# there unnoticed.
# Usage: scripts/wait-merge.sh <lock-token> <pr-number> [<minutes>]
#   Default 60 minutes. Reads use the maintainer's login; the branch update
#   is a write, so it runs as the App through scripts/orchestrate-lock.sh run,
#   and each pause between reads through hold. The lock is checked before
#   every read and every update; the update runs with run --budget --by, so
#   under the guard, just before it writes, the lock checks again that the
#   checkpoint, the ten-hour budget and the <minutes> have not come.
# Exit statuses:
#   0    merged (prints the merge commit)
#   3    closed without merging
#   4    auto-merge is off, or the pull request is a draft
#   5    merge conflict with main
#   6    a check failed (prints its names; human-gate fails while
#        needs-human is on; an older run of the same job does not count)
#   7    still not merged after <minutes> (no update starts after them)
#   8    the pull request's base is not main
#   9    labeled needs-human; nothing was updated
#   1    a read, the App token, the branch update or a pause failed
#   2    usage error
#   121, 122, 123, 125  from the lock; act on them as orchestrate-lock.sh says
#        (122 only after three tries a second apart)
set -uo pipefail

dir="$(cd "$(dirname "$0")" && pwd)"
L="${CHIDOLI_LOCK:-$dir/orchestrate-lock.sh}"   # overridden only by tests
pause="${CHIDOLI_WAIT_SEC:-60}"   # overridden only by tests
[[ "$pause" =~ ^[0-9]+$ ]] && [ $# -ge 2 ] && [ $# -le 3 ] && [ -n "$1" ] && [[ "$2" =~ ^[1-9][0-9]*$ ]] &&
  [[ "${3-60}" =~ ^[0-9]{1,6}$ ]] || {
  echo "Usage: scripts/wait-merge.sh <lock-token> <pr-number> [<minutes>]" >&2
  exit 2
}
token="$1" pr="$2"
end=$(( $(date +%s) + 10#${3-60} * 60 ))

# locked <what> <command...>: runs a lock step, trying again up to twice a
# second later while the lock is busy (122: nothing was done). Passes the
# lock's statuses through, and 124 from the update (its time had come) as
# 7; any other failure is status 1.
locked() {
  local what="$1" st n=0; shift
  while :; do
    st=0; "$@" || st=$?
    if [ "$st" -eq 122 ] && [ $((n += 1)) -lt 3 ]; then
      sleep 1 || { echo "#$pr: the pause before retrying $what failed." >&2; exit 1; }
      continue
    fi
    case "$st" in
      0) return 0 ;;
      121|122|123|125) exit "$st" ;;
      124) [ "$what" = "$upd" ] || { echo "#$pr: $what failed (status $st)." >&2; exit 1; }
        echo "#$pr is still not merged; the time ran out before the update." >&2; exit 7 ;;
      *) echo "#$pr: $what failed (status $st)." >&2; exit 1 ;;
    esac
  done
}

# A check run fails by its conclusion, a commit status by its state. Of
# several runs of one job of GitHub Actions (same workflow and name) an older
# one does not count: human-gate fails while needs-human is on and runs again
# when the label goes. While one of them has no conclusion (one still queued
# has no start either), none fails yet; then those started last count, all of
# them if they started together. What is not surely such a job (its address or
# names missing, or the start of one that ended) counts by itself.
q='[(.state // "-"), (.mergeStateStatus // "-"),
    (if .autoMergeRequest and (.isDraft | not) then "on" else "off" end),
    (if [.labels[]?.name] | index("needs-human") then "human" else "-" end),
    (.baseRefName // "-"), (.mergeCommit.oid // "-"),
    ([[.statusCheckRollup[]?] | to_entries
      | map(.key as $i | .value | . + {done: ((.conclusion // "") != "")}
        | . + {group: (if .__typename == "CheckRun"
            and ((.detailsUrl // "") | test("^https://github[.]com/[^/]+/[^/]+/actions/runs/[0-9]+/job/[0-9]+([/?#]|$)"))
            and (.workflowName // "") != "" and (.name // "") != ""
            and ((.done | not) or (.startedAt // "") != "")
          then [.workflowName, .name] else [$i] end)})
      | group_by(.group)[]
      | if length > 1 and all(.[]; .done)
        then (map(.startedAt) | max) as $last | .[] | select(.startedAt == $last)
        elif length > 1 then empty else .[] end
      | select(
       if .__typename == "StatusContext"
       then (.state // "") | test("^(FAILURE|ERROR)$")
       else (.conclusion // "") | test("^(FAILURE|CANCELLED|TIMED_OUT|ACTION_REQUIRED|STARTUP_FAILURE|STALE)$")
       end) | ([.name, .context] | map(select((. // "") != ""))[0] // "?")] | join(",") | if . == "" then "-" else . end)
   ] | join("\t")'

# The token goes to gh through the environment, never on a command line.
update() {
  ( unset GITHUB_TOKEN; export GH_TOKEN="$app"
    exec "$L" run "$token" --budget --by "$end" -- gh pr update-branch "$pr" >/dev/null )
}
upd="the update with main"

while :; do
  locked "the lock check" "$L" check "$token" >/dev/null
  line=$(env -u GH_TOKEN -u GITHUB_TOKEN gh pr view "$pr" \
    --json state,mergeStateStatus,autoMergeRequest,isDraft,labels,baseRefName,mergeCommit,statusCheckRollup \
    --jq "$q") && [ -n "$line" ] || { echo "Could not read pull request #$pr." >&2; exit 1; }
  IFS=$'\t' read -r state merge auto human base commit failed <<< "$line"
  case "$state" in
    MERGED) echo "#$pr merged as $commit."; exit 0 ;;
    CLOSED) echo "#$pr was closed without merging." >&2; exit 3 ;;
  esac
  [ "$auto" = on ] || { echo "#$pr has auto-merge off or is a draft." >&2; exit 4; }
  [ "$human" = - ] || { echo "#$pr is labeled needs-human." >&2; exit 9; }
  [ "$base" = main ] || { echo "#$pr is based on $base, not main." >&2; exit 8; }
  [ "$merge" = DIRTY ] && { echo "#$pr conflicts with main." >&2; exit 5; }
  [ "$failed" != - ] && { echo "#$pr: failed checks: $failed" >&2; exit 6; }
  [ "$(date +%s)" -lt "$end" ] || { echo "#$pr is still not merged ($merge)." >&2; exit 7; }
  if [ "$merge" = BEHIND ]; then
    locked "the lock check" "$L" check "$token" >/dev/null
    app=$("$dir/app-token.sh") && [[ "$app" =~ ^[^[:space:]]+$ ]] ||
      { echo "No App token." >&2; exit 1; }
    locked "$upd" update
    unset app
    echo "#$pr was behind main; updated it."
  fi
  locked "the pause" "$L" hold "$token" $((pause + 60)) -- sleep "$pause"
done
