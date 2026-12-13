#!/usr/bin/env bash
# Keeps two orchestration sessions from running at once.
# Usage:
#   scripts/orchestrate-lock.sh acquire          # prints a token; exit 1 if held
#   scripts/orchestrate-lock.sh check <token>    # before every action
#   scripts/orchestrate-lock.sh hold <token> <seconds> -- <command...>
#   scripts/orchestrate-lock.sh release <token>
# check: exit 0 = go on; exit 1 = the lock is not ours: stop at once and
# do nothing more, not even release; exit 3 = ours, but the session is past
# its ten-hour budget: start nothing new, update the digest, release, stop.
# hold runs a wait (an agent run, gh event listen) with a heartbeat: it
# refreshes the lock every minute, kills the command and exits 1 if the
# lock is lost, and kills it and exits 124 after <seconds>. Otherwise it
# exits with the command's status.
# The lock is a directory in the repository's common git directory, so
# every worktree sees the same one; mkdir makes taking it atomic. A lock not
# refreshed for an hour is left over from a session that died: every wait
# goes through hold, so a live session refreshes it at least every minute
# while it waits. Breaking a stale lock, refreshing and releasing happen
# under a second, short-lived guard directory.
set -euo pipefail

lock="$(git rev-parse --path-format=absolute --git-common-dir)/chidoli-orchestrate.lock"
guard="$lock.guard"
stale_min="${CHIDOLI_LOCK_STALE_MIN:-60}"     # overridden only by tests
beat_sec="${CHIDOLI_LOCK_BEAT_SEC:-60}"       # overridden only by tests
budget_sec=$((10 * 3600))

take_guard() {
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    if mkdir "$guard" 2>/dev/null; then
      trap 'rmdir "$guard" 2>/dev/null || true' EXIT
      return 0
    fi
    # A guard older than a minute is left over from a crash.
    if [ -n "$(find "$guard" -maxdepth 0 -mmin +1 2>/dev/null)" ]; then
      rmdir "$guard" 2>/dev/null || true
    fi
    sleep 1
  done
  echo "Could not take the lock guard." >&2
  exit 1
}

drop_guard() {
  rmdir "$guard" 2>/dev/null || true
  trap - EXIT
}

# Exit status as for check; refreshes the lock when it is ours.
check() {
  local token="$1" now started
  take_guard
  if [ "$(cat "$lock/token" 2>/dev/null || true)" != "$token" ]; then
    drop_guard
    echo "The lock is not ours any more; stop at once." >&2
    return 1
  fi
  touch "$lock"
  drop_guard
  now=$(date +%s)
  started=$(cat "$lock/epoch" 2>/dev/null || echo "$now")
  if [ $((now - started)) -ge "$budget_sec" ]; then
    echo "Past the ten-hour budget: update the digest, release and stop." >&2
    return 3
  fi
  return 0
}

case "${1:-}" in
  acquire)
    if ! mkdir "$lock" 2>/dev/null; then
      take_guard
      # Check again under the guard: another session may have retaken it.
      if [ -n "$(find "$lock" -maxdepth 0 -mmin +"$stale_min" 2>/dev/null)" ]; then
        echo "Removing a lock not refreshed for $stale_min minutes." >&2
        rm -rf "$lock"
        mkdir "$lock"
      else
        echo "Another orchestration session is running (since $(cat "$lock/started" 2>/dev/null || echo '?'))." >&2
        exit 1
      fi
    fi
    token="$(date +%s)-$$-$RANDOM$RANDOM"
    date -u +%FT%TZ > "$lock/started"
    date +%s > "$lock/epoch"
    printf '%s\n' "$token" > "$lock/token"
    echo "$token"
    ;;
  check|refresh)
    check "${2:?Usage: $0 check <token>}"
    ;;
  hold)
    token="${2:?Usage: $0 hold <token> <seconds> -- <command...>}"
    limit="${3:?Usage: $0 hold <token> <seconds> -- <command...>}"
    [ "${4:-}" = "--" ] || { echo "Usage: $0 hold <token> <seconds> -- <command...>" >&2; exit 2; }
    shift 4
    st=0; check "$token" || st=$?
    [ "$st" -eq 1 ] && exit 1
    # Its own process group, so killing it kills everything it started.
    set -m
    "$@" &
    pid=$!
    set +m
    stop() { kill -TERM -- "-$pid" 2>/dev/null || true; sleep 1; kill -KILL -- "-$pid" 2>/dev/null || true; }
    trap 'stop; exit 1' INT TERM
    deadline=$(( $(date +%s) + limit ))
    next=$(( $(date +%s) + beat_sec ))
    while kill -0 "$pid" 2>/dev/null; do
      now=$(date +%s)
      if [ "$now" -ge "$deadline" ]; then
        echo "Wait timed out after $limit seconds; stopped it." >&2
        stop; exit 124
      fi
      if [ "$now" -ge "$next" ]; then
        st=0; check "$token" || st=$?
        if [ "$st" -eq 1 ]; then stop; exit 1; fi
        next=$(( now + beat_sec ))
      fi
      sleep 1
    done
    st=0; wait "$pid" || st=$?
    exit "$st"
    ;;
  release)
    token="${2:?Usage: $0 release <token>}"
    take_guard
    if [ "$(cat "$lock/token" 2>/dev/null || true)" = "$token" ]; then
      rm -rf "$lock"
    else
      echo "The lock is not ours; leaving it." >&2
      exit 1
    fi
    ;;
  *)
    sed -n '2,20p' "$0" >&2
    exit 2
    ;;
esac
