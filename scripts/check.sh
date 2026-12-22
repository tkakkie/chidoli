#!/usr/bin/env bash
# Runs the checks CI runs, locally ("Budgets" in docs/workflow.md).
# Usage: scripts/check.sh [<branch-name> [<base-ref>]]
# The branch defaults to the current one and the base to origin/main.
set -euo pipefail

# Outside CI the checks run in the sandbox of scripts/isolate.sh, since they
# run code that an agent may have written. Only the main checkout's copy
# protects: for an agent's worktree the orchestrator starts this script
# through it ("Running the agents" in docs/workflow.md). The call below
# covers a direct call of a trusted copy. CHIDOLI_UNISOLATED=1 is only for
# the maintainer's own code.
if { [ "${CI:-}" != true ] || [ "${GITHUB_ACTIONS:-}" != true ]; } &&
    [ "${CHIDOLI_ISOLATED:-}" != 1 ] && [ "${CHIDOLI_UNISOLATED:-}" != 1 ]; then
  exec "$(dirname "$0")/isolate.sh" check "$(git rev-parse --show-toplevel)" -- "$0" "$@"
fi

# The helpers come from this script's own directory: run from the main
# checkout against an agent's worktree, the worktree's copies never judge
# its own work.
here=$(cd "$(dirname "$0")" && pwd)
cd "$(git rev-parse --show-toplevel)"
branch="${1:-$(git rev-parse --abbrev-ref HEAD)}"
base="${2:-origin/main}"

echo "== paths"
"$here/check-paths.sh" "$branch" "$base"
echo "== docs"
"$here/check-docs.sh" "$base"
echo "== go"
run=$("$here/needs-go.sh" "$base")
# In an assignment of its own, so that a failure of git stops the check
# instead of looking like a repository without Go code (#587).
go_files=""
if [ "$run" != false ]; then
  go_files=$(git ls-files --cached --others --exclude-standard -- '*.go')
fi
if [ "$run" = false ]; then
  :
elif [ -z "$go_files" ]; then
  echo "No Go code yet."
else
  go vet ./...
  if [ "${CHIDOLI_ISOLATED:-}" = 1 ]; then
    # The supervisor's tests need ps, which the sandbox refuses; agents
    # cannot change scripts/, and CI runs them.
    echo "In the sandbox the tests of scripts/tool are left to CI."
    packages=$(go list ./... | grep -v '/scripts/tool$')
    [ -n "$packages" ] || { echo "No Go packages found."; exit 1; }
    # shellcheck disable=SC2086
    go test $packages
  else
    go test ./...
  fi
fi
