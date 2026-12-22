#!/usr/bin/env bash
# Runs one Codex or Antigravity task for the orchestrator (docs/workflow.md).
#
# Usage: scripts/run-agent.sh <codex|agy> <model> <review|write> <worktree> <prompt-file> <out-dir>
#
# - review: the agent must not change files: the sandbox of
#   scripts/isolate.sh refuses writes to the worktree, and the script also
#   fails if the worktree changed.
# - write: the agent may edit files in the worktree. It commits nothing;
#   the orchestrator checks the diff, commits and pushes.
#
# Writes <out-dir>/report.md (the agent's final answer) and
# <out-dir>/log.txt (everything else), after removing an earlier run's.
# Relative paths are taken from the current directory. A run is stopped
# after one hour (exit status 124).
# The agent runs under scripts/tool supervise, which stops it and everything
# it started when the hour is up, when this script gets HUP, INT or TERM
# (as from orchestrate-lock.sh hold), or right after this script dies, even
# by SIGKILL; so nothing an agent started outlives this script.
# Appends one line per run to $CHIDOLI_RUN_LOG
# (default ~/.local/state/chidoli/runs.tsv): time, agent, model, mode,
# seconds, exit status, tokens (or "missing" when the agent reports none).
# Antigravity runs with JSON output: its "response" becomes report.md and
# its usage.total_tokens the tokens; output that is not such JSON is kept
# as report.md unchanged.
# While tests are held back from Codex (docs/held-back-tests.md), a run of
# it needs their recorded status, "<number> <checksum>", in
# CHIDOLI_HELD_BACK_STATUS.
# Exits with the agent's status; 5 if the tests held back are not as
# recorded or Codex could read them (it does not run); 2 on a usage error or
# if scripts/tool cannot be built; 3 if a review changed files or commits;
# 4 if an earlier run's output cannot be removed (the agent does not run)
# or the agent succeeded but report.md could not be written.
set -euo pipefail

# A shell that starts this in the background makes it ignore SIGINT, which
# bash cannot undo; start again with default signal handling.
tool=$("$(dirname "$0")/build-tool.sh") || exit 2
if [ -z "${CHIDOLI_SIGNALS_RESET:-}" ]; then
  CHIDOLI_SIGNALS_RESET=1 exec "$tool" default-signals "$BASH" "$0" "$@"
fi
unset CHIDOLI_SIGNALS_RESET

# The agents must not act on GitHub; never pass them a token (isolate.sh
# also starts them with a minimal environment).
unset GH_TOKEN GITHUB_TOKEN GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN

if [ $# -ne 6 ]; then
  sed -n '2,33p' "$0" >&2
  exit 2
fi

agent="$1"
model="$2"
mode="$3"
worktree="$4"
prompt_file="$5"
out="$6"

case "$mode" in
  review|write) ;;
  *) echo "Mode must be review or write, not '$mode'." >&2; exit 2 ;;
esac

mkdir -p "$out"
out=$(cd "$out" && pwd)
# The agent writes only into $out/agent (scripts/isolate.sh); the files
# below are written here, by this script, where the agent cannot plant a
# link.
agent_out="$out/agent"
rm -rf "$agent_out" 2>/dev/null || true
if [ -e "$agent_out" ] || [ -L "$agent_out" ] || ! mkdir "$agent_out"; then
  echo "Could not make a fresh $agent_out." >&2
  exit 4
fi
# No earlier run's output may pass for this run's.
for f in report.md agy.json log.txt; do
  rm -f "$out/$f" 2>/dev/null || true
  if [ -e "$out/$f" ] || [ -L "$out/$f" ]; then
    echo "Could not remove $out/$f from an earlier run." >&2
    exit 4
  fi
done
worktree=$(cd "$worktree" && pwd)
# While tests are held back from Codex (docs/held-back-tests.md), it runs
# only with their recorded status, and only if this very run could not read
# them. A status without a store is refused too: the store is lost. Before
# the first program is held back, the status is "0 -".
held="$HOME/.local/state/chidoli/held-back/v0.0.5"
held_status="${CHIDOLI_HELD_BACK_STATUS:-}"
if [ "$agent" = codex ] && { [ -n "$held_status" ] || [ -e "$held" ] || [ -L "$held" ]; }; then
  if { [ "$held_status" != "0 -" ] && ! [[ "$held_status" =~ ^[1-9][0-9]*\ [0-9a-f]{64}$ ]]; } ||
    ! "$(dirname "$0")/held-back.sh" check "${held_status% *}" "${held_status#* }" "$mode" "$worktree" "$agent_out" >&2; then
    echo "The tests held back are not as CHIDOLI_HELD_BACK_STATUS says, or Codex could read them; nothing was run." >&2
    exit 5
  fi
fi
run_log="${CHIDOLI_RUN_LOG:-$HOME/.local/state/chidoli/runs.tsv}"
case "$run_log" in /*) ;; *) run_log="$PWD/$run_log" ;; esac
prompt=$(cat "$prompt_file")
# Fails if either call of git does, so that two states that could not be
# read never count as the same (#587).
state() {
  git -C "$worktree" rev-parse HEAD && git -C "$worktree" status --porcelain
}
before=$(state)

limit_sec="${CHIDOLI_AGENT_LIMIT_SEC:-3600}"   # overridden only by tests
sup=""
status=0
report_failed=""
started=$(date +%s)

# Cost record ("Budgets" in docs/workflow.md): one line per run, outside the
# repository. Codex prints "tokens used" and the number on the next line;
# for Antigravity, split_agy has set agy_tokens from this run's output.
# A failure to write it never changes the exit status.
agy_tokens=""
record() {
  local seconds tokens
  seconds=$(( $(date +%s) - started ))
  if [ "$agent" = agy ]; then
    tokens="$agy_tokens"
  else
    tokens=$(grep -A1 -i '^tokens used' "$out/log.txt" | tail -1 | tr -dc '0-9' || true)
  fi
  mkdir -p "$(dirname "$run_log")" &&
    printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      "$agent" "$model" "$mode" "$seconds" "$status" "${tokens:-missing}" >> "$run_log"
}
# split_agy: Antigravity's JSON output into report.md and agy_tokens.
# Output that is not JSON with a text response is copied as it is.
# Returns 1 if report.md could not be written (a partial one is removed).
split_agy() {
  local st=0
  agy_tokens=""
  [ -s "$out/agy.json" ] || return 0
  # A number not written in digits alone is normalized, as 1E+3 to 1000.
  agy_tokens=$(jq -rs 'if length == 1 then .[0].usage.total_tokens else empty end
    | (numbers | (tostring | select(test("^[0-9]+$"))) // (. + 0 | tostring)), strings
    | select(test("\\A[0-9]+$"))' < "$out/agy.json" 2>/dev/null) || agy_tokens=""
  # jq -e: 0 a text response, 1 none, 2, 4 (jq 1.6) or 5 not one JSON object.
  jq -es 'length == 1 and (.[0].response | type == "string")' \
    < "$out/agy.json" > /dev/null 2>&1 || st=$?
  case "$st" in
    0) jq -js '.[0].response' < "$out/agy.json" > "$out/report.md" || st=1 ;;
    1 | 2 | 4 | 5) st=0; cp "$out/agy.json" "$out/report.md" || st=1 ;;
  esac
  if [ "$st" -ne 0 ]; then
    rm -f "$out/report.md" 2>/dev/null || true
    return 1
  fi
}
# A signal: stop the agent (the supervisor does), record the run, exit.
on_signal() {
  trap '' HUP INT TERM
  if [ -n "$sup" ]; then
    kill -TERM "$sup" 2>/dev/null || true
    wait "$sup" 2>/dev/null || true
  fi
  status=$(( 128 + $1 ))
  if [ "$mode" = review ] && [ "$(state)" != "$before" ]; then
    echo "The review changed files or commits in $worktree." >&2
  fi
  [ "$agent" = agy ] && { split_agy 2>/dev/null || true; }
  record 2>/dev/null || true
  exit "$status"
}
trap 'on_signal 1' HUP
trap 'on_signal 2' INT
trap 'on_signal 15' TERM
# bounded <command...>: runs it under the supervisor (124 if the hour is up).
bounded() {
  local st=0
  "$tool" supervise "$$" "$limit_sec" 3 -- "$@" &
  sup=$!
  wait "$sup" || st=$?
  sup=""
  return "$st"
}

# Each agent runs in the sandbox of scripts/isolate.sh (from this checkout,
# not the worktree's copy), apart from the maintainer's credentials; a
# review cannot write the worktree. A sandbox cannot be nested, so Codex
# runs its commands without its own: this one bounds them.
isolate=("$(cd "$(dirname "$0")" && pwd)/isolate.sh")
[ "$mode" = review ] && isolate+=(--read-only)
cd "$worktree"
case "$agent" in
  codex)
    bounded "${isolate[@]}" codex "$worktree" "$agent_out" -- codex exec -m "$model" -c 'approval_policy="never"' -s danger-full-access \
      -o "$agent_out/report.md" "$prompt" < /dev/null > "$out/log.txt" 2>&1 || status=$?
    # Only a regular file the agent wrote, never a link it left there (the
    # sandbox also refuses to make links).
    if [ -f "$agent_out/report.md" ] && [ ! -L "$agent_out/report.md" ] &&
        [ "$(stat -c %h "$agent_out/report.md" 2>/dev/null || stat -f %l "$agent_out/report.md")" = 1 ]; then
      cat "$agent_out/report.md" > "$out/report.md" || report_failed=1
    fi
    ;;
  agy)
    bounded "${isolate[@]}" agy "$worktree" "$agent_out" -- agy -p "$prompt" --model "$model" --dangerously-skip-permissions \
      --add-dir "$agent_out" --print-timeout "$(( limit_sec + 60 ))s" --output-format json \
      < /dev/null > "$out/agy.json" 2> "$out/log.txt" || status=$?
    split_agy || report_failed=1
    ;;
  *)
    echo "Agent must be codex or agy, not '$agent'." >&2
    exit 2
    ;;
esac

if [ "$status" -eq 0 ] && { [ -n "$report_failed" ] || [ ! -f "$out/report.md" ] ||
    [ ! -s "$out/report.md" ]; }; then
  echo "The agent wrote no report, or $out/report.md could not be written." >&2
  status=4
fi

if [ "$mode" = review ]; then
  if ! after=$(state); then
    echo "Could not read the state of $worktree after the review." >&2
    status=3
  elif [ "$after" != "$before" ]; then
    echo "The review changed files or commits in $worktree:" >&2
    git -C "$worktree" status --short >&2
    git -C "$worktree" log --oneline -3 >&2
    status=3
  fi
fi

record 2>/dev/null || echo "Could not write the cost record." >&2

exit "$status"
