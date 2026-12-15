#!/usr/bin/env bash
# Runs one GitHub write as the App, under the orchestration lock, and never
# as the maintainer: if no App token can be made, nothing runs.
# Usage:
#   scripts/as-app.sh <lock-token> [--budget] -- gh <arguments...>
#   scripts/as-app.sh <lock-token> [--budget] -- push <branch>
# It mints a token (scripts/app-token.sh), refuses an empty or malformed one,
# removes every other GitHub token from the environment and runs the command
# through scripts/orchestrate-lock.sh run (with --budget for a write that
# starts new work). push pushes the local branch to the same name on origin,
# with the App's token as the only credential; it never forces.
# Exit statuses: 1 no App token (nothing was run), 2 usage error, otherwise
# those of orchestrate-lock.sh run.
set -euo pipefail

dir="$(cd "$(dirname "$0")" && pwd)"
usage() { sed -n '4,6p' "$0" >&2; exit 2; }

[ $# -ge 4 ] && [ -n "$1" ] || usage
lock="$1"; shift
budget=()
if [ "$1" = --budget ]; then budget=(--budget); shift; fi
[ "$1" = -- ] && [ $# -ge 3 ] || usage
shift
case "$1" in
  gh) ;;
  push)
    [ $# -eq 2 ] && [[ "$2" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]*$ ]] && [ "$2" != main ] || usage
    # git runs the helper in a shell, which reads the token from GH_TOKEN.
    set -- git -c credential.helper= \
      -c 'credential.helper=!f() { echo username=x-access-token; echo "password=$GH_TOKEN"; }; f' \
      push origin "refs/heads/$2:refs/heads/$2"
    ;;
  *) usage ;;
esac

app=$("$dir/app-token.sh") && [[ "$app" =~ ^[^[:space:]]+$ ]] && [ "$app" != null ] || {
  echo "No App token; nothing was run." >&2
  exit 1
}
unset GITHUB_TOKEN GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN
export GH_TOKEN="$app" GIT_TERMINAL_PROMPT=0
unset app
exec "$dir/orchestrate-lock.sh" run "$lock" ${budget[@]+"${budget[@]}"} -- "$@"
