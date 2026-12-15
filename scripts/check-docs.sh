#!/usr/bin/env bash
# Fails when a document grows past its size limit ("Budgets" in
# docs/workflow.md). Files every session loads get the tightest limits.
# Also checks the inbox files' format and the languages used, and runs the orchestration scripts'
# tests, so CI runs them without a workflow change.
# Usage: scripts/check-docs.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

# path:limit-in-bytes
limits=(
  "CLAUDE.md:1000"
  "AGENTS.md:5000"
  ".github/copilot-instructions.md:2000"
  ".claude/commands/orchestrate.md:5700"
  "docs/workflow.md:32700"
  "docs/review-tiers.md:8800"
  "docs/decisions.md:16000"
  "spec/v0.0.1-quick-reference.md:8000"
  "spec/v0.0.1.md:120000"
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

# Every other Markdown file, tracked or new, outside tests/ and log/archive/.
files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files -z --cached --others --exclude-standard -- '*.md' > "$files"
while IFS= read -r -d '' path; do
  case "$path" in tests/* | log/archive/*) continue ;; esac
  case "$listed" in *" $path "*) continue ;; esac
  [ -f "$path" ] && check "$path" "$default_limit"
done < "$files"

[ "$status" -eq 0 ] && echo "Document sizes are within their limits."
scripts/check-inbox.sh || status=1
scripts/check-languages.sh || status=1
scripts/test-scripts.sh > "$files" 2>&1 || { cat "$files"; status=1; }
[ "$status" -eq 0 ] && echo "Script tests pass."
exit $status
