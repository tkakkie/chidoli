#!/usr/bin/env bash
# Runs one Codex or Antigravity task for the orchestrator (docs/workflow.md).
#
# Usage: scripts/run-agent.sh <codex|agy> <model> <review|write> <worktree> <prompt-file> <out-dir>
#
# - review: the agent must not change files. Codex runs read-only; for agy,
#   which has no read-only mode, the script fails if the worktree changed.
# - write: the agent may edit files in the worktree. It commits nothing;
#   the orchestrator checks the diff, commits and pushes.
#
# Writes <out-dir>/report.md (the agent's final answer) and
# <out-dir>/log.txt (everything else), after removing an earlier run's.
# Relative paths are taken from the current directory. A run is stopped
# after one hour (exit status 124).
# The agent runs under scripts/supervise.pl, which stops it and everything
# it started when the hour is up, when this script gets HUP, INT or TERM
# (as from orchestrate-lock.sh hold), or right after this script dies, even
# by SIGKILL; so nothing an agent started outlives this script.
# Appends one line per run to $CHIDOLI_RUN_LOG
# (default ~/.local/state/chidoli/runs.tsv): time, agent, model, mode,
# seconds, exit status, tokens (or "missing" when the agent reports none).
# Antigravity runs with JSON output: its "response" becomes report.md and
# its usage.total_tokens the tokens; output that is not such JSON is kept
# as report.md unchanged.
# Exits with the agent's status; 3 if a review changed files or commits;
# 4 if an earlier run's output cannot be removed (the agent does not run)
# or the agent succeeded but report.md could not be written.
set -euo pipefail

# A shell that starts this in the background makes it ignore SIGINT, which
# bash cannot undo; start again with default signal handling.
if [ -z "${CHIDOLI_SIGNALS_RESET:-}" ]; then
  CHIDOLI_SIGNALS_RESET=1 exec perl -e '$SIG{$_} = "DEFAULT" for qw(HUP INT QUIT TERM); exec @ARGV' "$BASH" "$0" "$@"
fi
unset CHIDOLI_SIGNALS_RESET

# The agents must not act on GitHub; never pass them a token.
unset GH_TOKEN GITHUB_TOKEN GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN

if [ $# -ne 6 ]; then
  sed -n '2,27p' "$0" >&2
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
# No earlier run's output may pass for this run's.
for f in report.md agy.json log.txt; do
  rm -f "$out/$f" 2>/dev/null || true
  if [ -e "$out/$f" ] || [ -L "$out/$f" ]; then
    echo "Could not remove $out/$f from an earlier run." >&2
    exit 4
  fi
done
worktree=$(cd "$worktree" && pwd)
run_log="${CHIDOLI_RUN_LOG:-$HOME/.local/state/chidoli/runs.tsv}"
case "$run_log" in /*) ;; *) run_log="$PWD/$run_log" ;; esac
prompt=$(cat "$prompt_file")
state() {
  git -C "$worktree" rev-parse HEAD
  git -C "$worktree" status --porcelain
}
before=$(state)

limit_sec="${CHIDOLI_AGENT_LIMIT_SEC:-3600}"   # overridden only by tests
supervise="$(cd "$(dirname "$0")" && pwd)/supervise.pl"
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
  local t st=0
  agy_tokens=""
  [ -s "$out/agy.json" ] || return 0
  # Prints the tokens if any; exits 1 if there is no text response,
  # 2 if report.md could not be written.
  t=$(perl -MJSON::PP -0777 -e '
    my $j = eval { decode_json(scalar <STDIN>) };
    exit 1 unless ref $j eq "HASH";
    my $t = ref $j->{usage} eq "HASH" ? $j->{usage}{total_tokens} : undef;
    print "$t\n" if defined $t && !ref $t && $t =~ /^[0-9]+$/;
    my $r = $j->{response};
    exit 1 unless defined $r && !ref $r
      && JSON::PP->new->allow_nonref->encode($r) =~ /^"/;
    open my $o, ">:encoding(UTF-8)", $ARGV[0] or exit 2;
    print $o $r or exit 2; close $o or exit 2;
  ' "$out/report.md" < "$out/agy.json") || st=$?
  case "$t" in ''|*[!0-9]*) ;; *) agy_tokens="$t" ;; esac
  [ "$st" -eq 1 ] && { cp "$out/agy.json" "$out/report.md" || st=2; }
  if [ "$st" -ne 0 ] && [ "$st" -ne 1 ]; then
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
  "$supervise" "$$" "$limit_sec" 3 -- "$@" &
  sup=$!
  wait "$sup" || st=$?
  sup=""
  return "$st"
}

cd "$worktree"
case "$agent" in
  codex)
    sandbox=read-only
    [ "$mode" = write ] && sandbox=workspace-write
    bounded codex exec -m "$model" -c 'approval_policy="never"' -s "$sandbox" \
      -o "$out/report.md" "$prompt" < /dev/null > "$out/log.txt" 2>&1 || status=$?
    ;;
  agy)
    bounded agy -p "$prompt" --model "$model" --dangerously-skip-permissions \
      --add-dir "$out" --print-timeout "$(( limit_sec + 60 ))s" --output-format json \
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

if [ "$mode" = review ] && [ "$(state)" != "$before" ]; then
  echo "The review changed files or commits in $worktree:" >&2
  git -C "$worktree" status --short >&2
  git -C "$worktree" log --oneline -3 >&2
  status=3
fi

record 2>/dev/null || echo "Could not write the cost record." >&2

exit "$status"
