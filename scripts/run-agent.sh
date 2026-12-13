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
# <out-dir>/log.txt (everything else). Relative paths are taken from the
# current directory. A run is stopped after one hour (exit status 124).
# Exits with the agent's status, or 3 if a review changed files or commits.
set -euo pipefail

# The agents must not act on GitHub; never pass them a token.
unset GH_TOKEN GITHUB_TOKEN GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN

if [ $# -ne 6 ]; then
  sed -n '2,15p' "$0" >&2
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
prompt=$(cat "$prompt_file")
state() {
  git -C "$worktree" rev-parse HEAD
  git -C "$worktree" status --porcelain
}
before=$(state)

cd "$worktree"
status=0
case "$agent" in
  codex)
    sandbox=read-only
    [ "$mode" = write ] && sandbox=workspace-write
    timeout 3600 codex exec -m "$model" -c 'approval_policy="never"' -s "$sandbox" \
      -o "$out/report.md" "$prompt" < /dev/null > "$out/log.txt" 2>&1 || status=$?
    ;;
  agy)
    timeout 3600 agy -p "$prompt" --model "$model" --dangerously-skip-permissions \
      --add-dir "$out" --print-timeout 3600s --output-format text \
      < /dev/null > "$out/report.md" 2> "$out/log.txt" || status=$?
    ;;
  *)
    echo "Agent must be codex or agy, not '$agent'." >&2
    exit 2
    ;;
esac

if [ "$mode" = review ] && [ "$(state)" != "$before" ]; then
  echo "The review changed files or commits in $worktree:" >&2
  git -C "$worktree" status --short >&2
  git -C "$worktree" log --oneline -3 >&2
  exit 3
fi

exit "$status"
