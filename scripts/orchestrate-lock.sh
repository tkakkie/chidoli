#!/usr/bin/env bash
# Keeps two orchestration sessions from running at once.
# Usage:
#   scripts/orchestrate-lock.sh acquire   # prints a token; exit 1 if held
#   scripts/orchestrate-lock.sh release <token>
# The lock is a directory in the repository's common git directory, so
# every worktree sees the same one; mkdir makes taking it atomic. A lock
# older than 12 hours is taken to be left over from a session that died.
set -euo pipefail

lock="$(git rev-parse --path-format=absolute --git-common-dir)/chidoli-orchestrate.lock"

case "${1:-}" in
  acquire)
    if ! mkdir "$lock" 2>/dev/null; then
      if [ -n "$(find "$lock" -maxdepth 0 -mmin +720 2>/dev/null)" ]; then
        echo "Removing a lock older than 12 hours." >&2
        rm -rf "$lock"
        mkdir "$lock" || { echo "Another session took the lock." >&2; exit 1; }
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
    if [ "$(cat "$lock/token" 2>/dev/null || true)" = "$token" ]; then
      rm -rf "$lock"
    else
      echo "The lock is not ours; leaving it." >&2
      exit 1
    fi
    ;;
  *)
    sed -n '2,8p' "$0" >&2
    exit 2
    ;;
esac
