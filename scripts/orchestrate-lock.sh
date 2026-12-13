#!/usr/bin/env bash
# Keeps two orchestration sessions from running at once.
# Usage:
#   scripts/orchestrate-lock.sh acquire   # prints a token; exit 1 if held
#   scripts/orchestrate-lock.sh release <token>
# The lock is a directory in the repository's common git directory, so
# every worktree sees the same one; mkdir makes taking it atomic. A lock
# older than 12 hours is taken to be left over from a session that died
# (a session starts no new step after ten hours). Breaking a stale lock and
# releasing happen under a second, short-lived guard directory, so two
# sessions cannot both remove and retake the lock.
set -euo pipefail

lock="$(git rev-parse --path-format=absolute --git-common-dir)/chidoli-orchestrate.lock"
guard="$lock.guard"

take_guard() {
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    mkdir "$guard" 2>/dev/null && return 0
    # A guard older than a minute is left over from a crash.
    if [ -n "$(find "$guard" -maxdepth 0 -mmin +1 2>/dev/null)" ]; then
      rmdir "$guard" 2>/dev/null || true
    fi
    sleep 1
  done
  echo "Could not take the lock guard." >&2
  exit 1
}

case "${1:-}" in
  acquire)
    if ! mkdir "$lock" 2>/dev/null; then
      take_guard
      trap 'rmdir "$guard" 2>/dev/null || true' EXIT
      # Check again under the guard: another session may have retaken it.
      if [ -n "$(find "$lock" -maxdepth 0 -mmin +720 2>/dev/null)" ]; then
        echo "Removing a lock older than 12 hours." >&2
        rm -rf "$lock"
        mkdir "$lock"
      else
        echo "Another orchestration session is running (since $(cat "$lock/started" 2>/dev/null || echo '?'))." >&2
        exit 1
      fi
    fi
    token="$(date +%s)-$$-$RANDOM"
    printf '%s\n' "$token" > "$lock/token"
    date -u +%FT%TZ > "$lock/started"
    echo "$token"
    ;;
  release)
    token="${2:?Usage: $0 release <token>}"
    take_guard
    trap 'rmdir "$guard" 2>/dev/null || true' EXIT
    if [ "$(cat "$lock/token" 2>/dev/null || true)" = "$token" ]; then
      rm -rf "$lock"
    else
      echo "The lock is not ours; leaving it." >&2
      exit 1
    fi
    ;;
  *)
    sed -n '2,11p' "$0" >&2
    exit 2
    ;;
esac
