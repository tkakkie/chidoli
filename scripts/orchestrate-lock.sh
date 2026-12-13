#!/usr/bin/env bash
# Keeps two orchestration sessions from running at once.
# Usage:
#   scripts/orchestrate-lock.sh acquire                   # prints a token
#   scripts/orchestrate-lock.sh check <token>             # at each step
#   scripts/orchestrate-lock.sh run <token> -- <command>  # every action
#   scripts/orchestrate-lock.sh hold <token> <seconds> -- <command>  # waits
#   scripts/orchestrate-lock.sh release <token>
# Exit statuses of the script itself:
#   125  the lock is not ours: stop at once and do nothing more
#   123  check, or hold before starting: past the ten-hour budget; start
#        nothing new, update the digest (through run), release, stop
#   124  hold: the wait reached its time limit and was killed
#   122  the lock is busy for a moment; nothing was done; try again
#   1    acquire: another session holds the lock
# run checks the lock and runs a short action (commit, push, a GitHub
# write) while holding the guard, so no session can take the lock over
# while the action runs, even if this session is suspended meanwhile. It
# ignores the budget, so the closing digest can still be written; it
# otherwise exits with the command's status.
# hold runs a wait (an agent run, gh event listen; at most 4000 seconds)
# in its own process group with stdin closed. It refreshes the lock every
# minute, kills the whole group if the lock is lost (125) or the time is
# up (124), kills anything the command left behind, and otherwise exits
# with the command's status.
# The lock is a directory in the repository's common git directory, so
# every worktree sees the same one. A lock not refreshed for an hour is
# left over from a session that died. Every change to it happens under an
# OS file lock on a guard file (flock, through perl), which the system
# releases if the holder dies, so a crash never leaves the guard taken.
set -euo pipefail
export LC_ALL=C

lock="$(git rev-parse --path-format=absolute --git-common-dir)/chidoli-orchestrate.lock"
guard="$lock.guard"
stale_min="${CHIDOLI_LOCK_STALE_MIN:-60}"     # overridden only by tests
beat_sec="${CHIDOLI_LOCK_BEAT_SEC:-60}"       # overridden only by tests
guard_sec="${CHIDOLI_LOCK_GUARD_SEC:-30}"     # overridden only by tests
budget_sec=$((10 * 3600))
self="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")"

usage() { sed -n '2,30p' "$self" >&2; exit 2; }

# Runs "$self _locked <args>" holding the guard; 122 if it stays busy.
guarded() {
  perl -MFcntl=:flock -e '
    my ($g, $wait) = (shift, shift);
    open(my $f, ">>", $g) or die "Cannot open $g: $!\n";
    for my $i (0 .. $wait) {
      if (flock($f, LOCK_EX | LOCK_NB)) {
        my $r = system(@ARGV);
        exit($r == -1 ? 2 : ($r & 127) ? 128 + ($r & 127) : $r >> 8);
      }
      sleep 1 if $i < $wait;
    }
    print STDERR "The lock is busy; nothing was done. Try again.\n";
    exit 122;' "$guard" "$guard_sec" "$self" _locked "$@"
}

ours() { [ "$(cat "$lock/token" 2>/dev/null || true)" = "$1" ]; }
lost() { echo "The lock is not ours any more; stop at once." >&2; exit 125; }

# Under the guard.
locked() {
  case "$1" in
    acquire)
      if [ -d "$lock" ]; then
        if [ -n "$(find "$lock" -maxdepth 0 -mmin +"$stale_min" 2>/dev/null)" ]; then
          echo "Removing a lock not refreshed for $stale_min minutes." >&2
          rm -rf "$lock"
        else
          echo "Another orchestration session is running (since $(cat "$lock/started" 2>/dev/null || echo '?'))." >&2
          exit 1
        fi
      fi
      mkdir "$lock"
      token="$(date +%s)-$$-$RANDOM$RANDOM"
      date -u +%FT%TZ > "$lock/started"
      date +%s > "$lock/epoch"
      printf '%s\n' "$token" > "$lock/token"
      echo "$token"
      ;;
    check | beat)
      ours "$2" || lost
      touch "$lock"
      if [ "$1" = check ]; then
        now=$(date +%s)
        started=$(cat "$lock/epoch" 2>/dev/null || echo 0)
        if [ $((now - started)) -ge "$budget_sec" ]; then
          echo "Past the ten-hour budget: update the digest, release and stop." >&2
          exit 123
        fi
      fi
      ;;
    run)
      ours "$2" || lost
      touch "$lock"
      shift 3
      exec "$@"
      ;;
    release)
      ours "$2" || lost
      rm -rf "$lock"
      ;;
  esac
}

case "${1:-}" in
  _locked)
    shift
    locked "$@"
    ;;
  acquire)
    guarded acquire
    ;;
  check | refresh)
    guarded check "${2:?Usage: $0 check <token>}"
    ;;
  release)
    guarded release "${2:?Usage: $0 release <token>}"
    ;;
  run)
    [ $# -ge 4 ] && [ "$3" = "--" ] || usage
    guarded "$@"
    ;;
  hold)
    [ $# -ge 5 ] && [ "$4" = "--" ] || usage
    token="$2"; limit="$3"
    [[ "$limit" =~ ^[1-9][0-9]*$ ]] && [ "$limit" -le 4000 ] || { echo "The time limit must be 1 to 4000 seconds." >&2; exit 2; }
    shift 4
    guarded check "$token"   # exits 125, 123 or 122 before anything starts
    pid=""
    cleanup() {
      [ -n "$pid" ] || return 0
      kill -TERM -- "-$pid" 2>/dev/null || return 0
      kill -CONT -- "-$pid" 2>/dev/null || true
      sleep 1
      kill -KILL -- "-$pid" 2>/dev/null || true
    }
    trap 'cleanup' EXIT
    trap 'exit 129' HUP INT TERM
    set -m
    "$@" < /dev/null &
    pid=$!
    set +m
    deadline=$(( $(date +%s) + limit ))
    next=$(( $(date +%s) + beat_sec ))
    while kill -0 "$pid" 2>/dev/null; do
      now=$(date +%s)
      if [ "$now" -ge "$deadline" ]; then
        echo "The wait reached its limit of $limit seconds; stopped it." >&2
        exit 124
      fi
      if [ "$now" -ge "$next" ]; then
        st=0; guarded beat "$token" || st=$?
        [ "$st" -eq 125 ] && exit 125
        next=$(( now + beat_sec ))   # a busy guard is retried next beat
      fi
      sleep 1
    done
    st=0; wait "$pid" || st=$?
    exit "$st"
    ;;
  *)
    usage
    ;;
esac
