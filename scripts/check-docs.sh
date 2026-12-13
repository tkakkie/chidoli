#!/usr/bin/env bash
# Fails when a document grows past its size limit ("Budgets" in
# docs/workflow.md). Files every session loads get the tightest limits.
# Usage: scripts/check-docs.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

# path:limit-in-bytes
limits=(
  "CLAUDE.md:1000"
  "AGENTS.md:5000"
  ".github/copilot-instructions.md:2000"
  ".claude/commands/orchestrate.md:4000"
  "docs/workflow.md:24000"
  "docs/decisions.md:16000"
  "spec/v0.0.1-quick-reference.md:8000"
  "spec/v0.0.1.md:100000"
  "log/interventions.md:8000"
)
default_limit=12000

status=0
check() {
  local path="$1" limit="$2" size
  size=$(wc -c < "$path" | tr -d ' ')
  if [ "$size" -gt "$limit" ]; then
    echo "$path: $size bytes, limit $limit"
    status=1
  fi
}

listed=" "
for entry in "${limits[@]}"; do
  path="${entry%:*}"
  listed+="$path "
  [ -f "$path" ] && check "$path" "${entry##*:}"
done

# Every other Markdown file outside tests/ and log/archive/.
while IFS= read -r path; do
  case "$listed" in *" $path "*) continue ;; esac
  check "$path" "$default_limit"
done < <(git ls-files '*.md' | grep -Ev '^(tests/|log/archive/)')

[ "$status" -eq 0 ] && echo "Document sizes are within their limits."
exit $status
