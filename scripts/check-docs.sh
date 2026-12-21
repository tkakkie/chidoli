#!/usr/bin/env bash
# Fails when a document grows past its size limit ("Budgets" in
# docs/workflow.md). Files every session loads get the tightest limits.
# Also checks the inbox files' format and the languages used, and runs the
# orchestration scripts' tests: with a base, only if scripts/ changed since
# then (scripts/needs-script-tests.sh) or that cannot be told; without one,
# always.
# Usage: scripts/check-docs.sh [<base-ref>]
set -euo pipefail

base="${1:-}"
here=$(cd "$(dirname "$0")" && pwd)
cd "$(git rev-parse --show-toplevel)"

# path:limit-in-bytes
limits=(
  "CLAUDE.md:1000"
  "AGENTS.md:5000"
  ".github/copilot-instructions.md:2000"
  ".claude/commands/orchestrate.md:6000"
  "docs/workflow.md:35000"
  "docs/review-tiers.md:11600"
  "docs/decisions.md:16000"
  "spec/v0.0.1-quick-reference.md:8000"
  "spec/v0.0.1.md:120000"
  "log/interventions.md:11000"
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
  limit="$default_limit"
  case "$path" in
    spec/*quick-reference.md) limit=8000 ;;
    spec/v*/*/*) ;;
    spec/v*/[0-9][0-9]*.md) limit=25000 ;;   # the sections from v0.0.2 on
  esac
  [ -f "$path" ] && check "$path" "$limit"
done < "$files"

[ "$status" -eq 0 ] && echo "Document sizes are within their limits."
"$here/check-inbox.sh" || status=1
"$here/check-languages.sh" || status=1
"$here/test-needs-script-tests.sh" > "$files" 2>&1 || { cat "$files"; status=1; }
run=true
[ -z "$base" ] || run=$("$here/needs-script-tests.sh" "$base" 2> /dev/null) || run=true
if [ "$run" = false ]; then
  echo "scripts/ has not changed; skipping the script tests."
elif [ "${CHIDOLI_ISOLATED:-}" = 1 ]; then
  # They need ps, which the sandbox of scripts/isolate.sh refuses.
  echo "In the sandbox the script tests cannot run; CI runs them (paths job)."
elif "$here/test-scripts.sh" > "$files" 2>&1; then
  echo "Script tests pass."
else
  cat "$files"
  status=1
fi
exit $status
