#!/usr/bin/env bash
# Runs the checks CI runs, locally ("Budgets" in docs/workflow.md).
# Usage: scripts/check.sh [<branch-name> [<base-ref>]]
# The branch defaults to the current one and the base to origin/main.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
branch="${1:-$(git rev-parse --abbrev-ref HEAD)}"
base="${2:-origin/main}"

echo "== paths"
scripts/check-paths.sh "$branch" "$base"
echo "== docs"
scripts/check-docs.sh "$base"
echo "== go"
run=$(scripts/needs-go.sh "$base")
if [ "$run" = false ]; then
  :
elif [ -z "$(git ls-files --cached --others --exclude-standard -- '*.go')" ]; then
  echo "No Go code yet."
else
  go vet ./...
  go test ./...
fi
