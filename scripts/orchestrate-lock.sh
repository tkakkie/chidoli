#!/usr/bin/env bash
# Keeps two orchestration sessions from running at once.
# Usage:
#   scripts/orchestrate-lock.sh acquire                   # prints a token
#   scripts/orchestrate-lock.sh check <token>             # at each step
#   scripts/orchestrate-lock.sh pass <token>              # starts a pass
#   scripts/orchestrate-lock.sh start <token>             # before new work
#   scripts/orchestrate-lock.sh run <token> [--budget] [--by <epoch>] -- <command>
#                                                         # every action
#   scripts/orchestrate-lock.sh hold <token> <seconds> -- <command>  # waits
#   scripts/orchestrate-lock.sh release <token>
# Exit statuses of the script itself (a command's own status 121 to 125 is
# reported as 1, with its real value on stderr):
#   125  the lock is not ours: stop at once and do nothing more
#   123  check, pass, start, hold before starting, or run --budget: past
#        the ten-hour budget, a safety net behind the checkpoint; start
#        nothing new, update the digest (through run), release, stop
#   121  pass, start, hold before starting, or run --budget: at the
#        checkpoint (two hours after acquire, or a sixth pass asked for:
#        the fifth pass runs in full); nothing was done; start nothing new,
#        finish as "Checkpoints" in docs/workflow.md says, release, stop
#   124  hold: the wait reached its time limit and was killed; run --by: the
#        time given (seconds since 1970) had come; nothing was run
#   122  the lock is busy for a moment; nothing was done; try again
#   1    acquire: another session holds the lock
#   2    usage error, or the guard file could not be opened or locked
# pass counts a pass, start only checks; neither does anything else, but
# the first refusal at the checkpoint marks it, so all new work stays refused.
# check, and run without --budget, still work past the checkpoint and the
# budget, so a session can finish and write the closing digest.
# run checks the lock and runs a short action (commit, push, a GitHub
# write) holding the guard; the action inherits it, so no session can take
# the lock over until the action ends, even if this script dies or the
# session is suspended. With --budget, for a write that starts new work
# (such as a Copilot request), it runs nothing past the checkpoint
# or the budget, and with --by nothing once that time has come, all checked
# under the guard just before the action starts.
# hold checks the lock and starts a wait (an agent run, gh event listen; at
# most 4000 seconds) under the guard, with stdin closed, under
# scripts/supervise.pl. A wait started before the checkpoint runs on. It
# refreshes the lock every minute and stops the
# wait, with everything it started (even in other process groups), if the
# lock is lost or cannot be refreshed for ten minutes (125) or the time is
# up (124); otherwise it exits with the command's status (128 + the signal
# if a signal ended it). If hold itself dies, the wait dies with it.
# The lock is a directory in the repository's common git directory, so
# every worktree sees the same one. A lock not refreshed for an hour is
# left over from a session that died. Every change to it happens under an
# OS file lock (flock, through perl) on a guard file, held on a descriptor
# of this script: the system releases it when every process holding the
# descriptor has exited, so a crash never leaves the guard taken.
set -euo pipefail
export LC_ALL=C

lock="$(git rev-parse --path-format=absolute --git-common-dir)/chidoli-orchestrate.lock"
guard="$lock.guard"
stale_min="${CHIDOLI_LOCK_STALE_MIN:-60}"     # overridden only by tests
beat_sec="${CHIDOLI_LOCK_BEAT_SEC:-60}"       # overridden only by tests
guard_sec="${CHIDOLI_LOCK_GUARD_SEC:-30}"     # overridden only by tests
grace_sec="${CHIDOLI_HOLD_GRACE_SEC:-10}"     # overridden only by tests
budget_sec=$((10 * 3600))
checkpoint_sec=$((2 * 3600))
checkpoint_passes=5

usage() { sed -n '2,/^set -euo/p' "$0" | sed '$d' >&2; exit 2; }

# Takes the guard on descriptor 9, waiting up to $1 seconds.
# Returns 122 if it stays busy, 2 on any other failure.
take() {
  exec 9>>"$guard" || return 2
  perl -MFcntl=:flock -e '
    open(my $f, ">&=", 9) or exit 2;
    my $wait = shift;
    for my $i (0 .. $wait) {
      exit 0 if flock($f, LOCK_EX | LOCK_NB);
      sleep 1 if $i < $wait;
    }
    exit 122;' "$1" || { local st=$?; exec 9>&-; return "$st"; }
}
drop() {
  perl -MFcntl=:flock -e 'open(my $f, ">&=", 9) and flock($f, LOCK_UN)' || true
  exec 9>&-
}
busy() { echo "The lock is busy; nothing was done. Try again." >&2; exit 122; }
# Takes the guard or exits: 122 if busy, its own status on any other failure.
take_guard() {
  local st=0
  take "$guard_sec" || st=$?
  [ "$st" -eq 0 ] && return 0
  [ "$st" -eq 122 ] && busy
  echo "Could not open or lock the guard ($guard)." >&2
  exit "$st"
}
lost() { echo "The lock is not ours any more; stop at once." >&2; exit 125; }

# Under the guard: is the lock ours? Refreshes it if so.
ours() {
  local t
  t="$(cat "$lock/token" 2>/dev/null || true)"
  [ -n "$t" ] && [ "$t" = "$1" ] && touch "$lock"
}
over_budget() {
  local now started
  now=$(date +%s)
  started=$(cat "$lock/epoch" 2>/dev/null || echo 0)
  [ $((now - started)) -ge "$budget_sec" ]
}
passes() { cat "$lock/passes" 2>/dev/null || echo 0; }
# The checkpoint: two hours after acquire, or a pass asked for after the
# last one (it leaves the mark "checkpoint", so nothing starts after it).
at_checkpoint() {
  local now started
  now=$(date +%s)
  started=$(cat "$lock/epoch" 2>/dev/null || echo 0)
  [ $((now - started)) -ge "$checkpoint_sec" ] || [ -e "$lock/checkpoint" ] ||
    { [ "${1:-}" = pass ] && [ "$(passes)" -ge "$checkpoint_passes" ]; }
}
# Under the guard, before anything that starts new work: 123, then 121.
# may_start <what is not done> [pass]
may_start() {
  if over_budget; then
    echo "Past the ten-hour budget: $1." >&2
    exit 123
  fi
  if at_checkpoint "${2:-}"; then
    : > "$lock/checkpoint"
    echo "At the checkpoint (two hours, or after pass $checkpoint_passes): $1." >&2
    exit 121
  fi
}
# A command's status, kept clear of this script's own.
status_of() {
  if [ "$1" -ge 121 ] && [ "$1" -le 125 ]; then
    echo "The command exited with $1; reported as 1." >&2
    return 1
  fi
  return "$1"
}
need_token() { [ -n "${1:-}" ] || { echo "No token given." >&2; exit 2; }; }

case "${1:-}" in
  acquire)
    take_guard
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
  check | refresh)
    need_token "${2:-}"
    take_guard
    ours "$2" || lost
    if over_budget; then
      echo "Past the ten-hour budget: update the digest, release and stop." >&2
      exit 123
    fi
    ;;
  pass | start)
    need_token "${2:-}"
    take_guard
    ours "$2" || lost
    may_start "start nothing new; finish, release and stop" "$1"
    if [ "$1" = pass ]; then
      n=$(( $(passes) + 1 ))
      echo "$n" > "$lock/passes"
      echo "Pass $n of $checkpoint_passes."
    fi
    ;;
  release)
    need_token "${2:-}"
    take_guard
    ours "$2" || lost
    rm -rf "$lock"
    ;;
  run)
    [ $# -ge 4 ] || usage
    need_token "$2"
    token="$2"; shift 2
    budget="" by=""
    while [ "$1" != "--" ]; do
      case "$1" in
        --budget) budget=1; shift ;;
        --by) [ $# -ge 2 ] && [[ "$2" =~ ^[0-9]{1,12}$ ]] || usage; by="$2"; shift 2 ;;
        *) usage ;;
      esac
      [ $# -gt 0 ] || usage
    done
    shift
    [ $# -gt 0 ] || usage
    take_guard
    ours "$token" || lost
    [ -z "$budget" ] || may_start "running nothing"
    if [ -n "$by" ] && [ "$(date +%s)" -ge "$by" ]; then
      echo "The time given has come: running nothing." >&2
      exit 124
    fi
    st=0; "$@" || st=$?     # inherits descriptor 9, so the guard outlives us
    status_of "$st"
    ;;
  hold)
    # A shell that starts hold in the background makes it ignore SIGINT,
    # which bash cannot undo; start again with default signal handling.
    if [ -z "${CHIDOLI_SIGNALS_RESET:-}" ]; then
      CHIDOLI_SIGNALS_RESET=1 exec perl -e '$SIG{$_} = "DEFAULT" for qw(HUP INT QUIT TERM); exec @ARGV' "$BASH" "$0" "$@"
    fi
    unset CHIDOLI_SIGNALS_RESET
    [ $# -ge 5 ] && [ "$4" = "--" ] || usage
    need_token "$2"
    token="$2"; limit="$3"
    [[ "$limit" =~ ^[1-9][0-9]{0,3}$ ]] && [ "$limit" -le 4000 ] || { echo "The time limit must be 1 to 4000 seconds." >&2; exit 2; }
    shift 4
    pid=""
    # Stops the supervisor, which stops the wait and everything it started;
    # waits for it for up to 20 seconds.
    cleanup() {
      trap '' HUP INT TERM    # a second signal must not cut this short
      exec 9>&-               # never keep the guard while stopping
      [ -n "$pid" ] || return 0
      kill -TERM "$pid" 2>/dev/null || return 0
      # One process that kills the supervisor if it takes over 20 seconds.
      perl -e 'sleep 20; kill "KILL", $ARGV[0]' "$pid" > /dev/null 2>&1 &
      local killer=$!
      wait "$pid" 2>/dev/null || true
      kill -KILL "$killer" 2>/dev/null || true
      wait "$killer" 2>/dev/null || true
    }
    trap 'cleanup' EXIT
    trap 'exit 129' HUP INT TERM
    # Check and start under the guard, so no takeover can come between.
    take_guard
    ours "$token" || lost
    may_start "starting nothing"
    # The wait runs under scripts/supervise.pl, which stops it and
    # everything it started when told to, or right after this script dies,
    # even by SIGKILL.
    "$(dirname "$0")/supervise.pl" "$$" 0 "$grace_sec" -- "$@" < /dev/null 9>&- &
    pid=$!
    drop
    start=$(date +%s)
    deadline=$(( start + limit ))
    next=$(( start + beat_sec ))
    refreshed=$start
    while kill -0 "$pid" 2>/dev/null; do
      now=$(date +%s)
      if [ "$now" -ge "$deadline" ]; then
        echo "The wait reached its limit of $limit seconds; stopped it." >&2
        exit 124
      fi
      if [ "$now" -ge "$next" ]; then
        wait_for=$(( deadline - now )); [ "$wait_for" -gt "$guard_sec" ] && wait_for=$guard_sec
        st=0; take "$wait_for" || st=$?
        if [ "$st" -eq 0 ]; then
          ours "$token" || lost
          drop
          refreshed=$(date +%s)
        elif [ "$st" -ne 122 ]; then
          echo "Could not refresh the lock; stopping the wait." >&2
          exit 125
        fi
        now=$(date +%s)
        if [ $(( now - refreshed )) -ge 600 ]; then
          echo "The lock could not be refreshed for ten minutes; stopping the wait." >&2
          exit 125
        fi
        next=$(( now + beat_sec ))
      fi
      sleep 1
    done
    st=0; wait "$pid" || st=$?
    pid=""
    status_of "$st"
    ;;
  *)
    usage
    ;;
esac
