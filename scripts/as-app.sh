#!/usr/bin/env bash
# Runs one GitHub write as the App, under the orchestration lock, and never
# as the maintainer: if no App token can be made, nothing runs.
# Usage:
#   scripts/as-app.sh <lock-token> [--budget] -- gh <arguments...>
#   scripts/as-app.sh <lock-token> [--budget] -- push <branch>
#   scripts/as-app.sh <lock-token> [--budget] -- comment <number> <file>
# It mints a token (scripts/app-token.sh), refuses an empty or malformed one
# and runs the command through scripts/orchestrate-lock.sh run (--budget: a
# write that starts new work). The command sees no other credentials: no
# other token, an empty gh configuration without stored logins or another
# host, no prompts, no user or system git configuration, no .netrc, and git
# only over HTTPS. A push uses no credential helper other than the App's,
# runs no hooks, and goes to the repository's address, not the remote's. It
# sends the named local branch to the same name and nothing else, whatever
# the repository's configuration says: no tags and no submodules. It never
# forces and never pushes main. Push a branch before
# `gh pr create --head <branch>`.
# comment posts the file on an issue or a pull request. It is the only way
# to post a Tally: line ("Records" in docs/review-tiers.md), which must have
# one of the forms there. Any other command that writes a comment or a
# review must give its body as an argument, a file or a field of gh api, and
# without such a line (scripts/tool/comment.go). A file is read once, and
# what was checked is what is posted.
# Exit statuses: 120 no App token and 1 the push address is rewritten
# (nothing was run), 2 usage error or a refused comment (nothing was
# posted), otherwise those of orchestrate-lock.sh
# run (a command's own 120 becomes 1); a lost lock or the checkpoint is
# reported before a token is minted.
set -euo pipefail

dir="$(cd "$(dirname "$0")" && pwd)"
repo="${CHIDOLI_REPO:-tkakkie/chidoli}"
url="https://github.com/$repo.git"
usage() { sed -n '4,7p' "$0" >&2; exit 2; }

[ $# -ge 4 ] && [ -n "$1" ] || usage
lock="$1"; shift
budget=()
if [ "$1" = --budget ]; then budget=(--budget); shift; fi
[ "$1" = -- ] && [ $# -ge 3 ] || usage
shift
push="" kind=plain
case "$1" in
  gh) ;;
  comment)
    [ $# -eq 3 ] && [[ "$2" =~ ^[1-9][0-9]*$ ]] || usage
    kind=tally
    set -- gh api "repos/$repo/issues/$2/comments" -F "body=@$3" --jq .html_url
    ;;
  push)
    [ $# -eq 2 ] && [[ "$2" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]*$ ]] && [ "$2" != main ] || usage
    push=1
    # git runs the helper in a shell, which reads the token from GH_TOKEN.
    set -- git -c credential.helper= \
      -c 'credential.helper=!f() { printf "username=x-access-token\npassword=%s\n" "$GH_TOKEN"; }; f' \
      -c http.extraHeader= -c "http.$url.extraHeader=" -c http.cookieFile= \
      -c core.hooksPath=/dev/null push --no-verify --no-follow-tags \
      --recurse-submodules=no "$url" "refs/heads/$2:refs/heads/$2"
    ;;
  *) usage ;;
esac

st=0
if [ ${#budget[@]} -gt 0 ]; then
  "$dir/orchestrate-lock.sh" start "$lock" || exit $?
else
  "$dir/orchestrate-lock.sh" check "$lock" || st=$?
  # Past the ten-hour budget, results are still saved.
  [ "$st" -eq 0 ] || [ "$st" -eq 123 ] || exit "$st"
fi

# An empty home for the command's credentials (the lock script needs none),
# and beside it the checked arguments and bodies of a gh command.
own=$(mktemp -d)
trap 'rm -rf "$own"' EXIT
empty="$own/home"
mkdir "$empty"
if [ -z "$push" ]; then
  shift
  { tool=$("$dir/build-tool.sh") && "$tool" gh-args "$own" "$kind" "$@" > "$own/args"; } || exit 2
  set -- gh
  while IFS= read -r -d '' arg; do set -- "$@" "$arg"; done < "$own/args"
fi

app=$("$dir/app-token.sh") && [[ "$app" =~ ^[^[:space:]]+$ ]] && [ "$app" != null ] || {
  echo "No App token; nothing was run." >&2
  exit 120
}
unset GITHUB_TOKEN GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN GH_REPO
unset GIT_ASKPASS SSH_ASKPASS GIT_CONFIG GIT_CONFIG_COUNT GIT_CONFIG_PARAMETERS
export GH_HOST=github.com GH_CONFIG_DIR="$empty" GH_PROMPT_DISABLED=1 GIT_TERMINAL_PROMPT=0
export HOME="$empty" XDG_CONFIG_HOME="$empty" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_ALLOW_PROTOCOL=https
if [ -n "$push" ]; then
  st=0
  # A rewrite rule, or a remote named like the address, in the repository's
  # own configuration could send the push elsewhere, for example over SSH
  # with the maintainer's key.
  # Status 1 means that there is none.
  git config --get-regexp '^(url\..*\.(insteadof|pushinsteadof)|remote\.https?:.*)$' > /dev/null || st=$?
  if [ "$st" -ne 1 ]; then
    echo "The repository's git configuration rewrites addresses or cannot be read; nothing was run." >&2
    exit 1
  fi
fi
export GH_TOKEN="$app"
unset app
st=0
"$dir/orchestrate-lock.sh" run "$lock" ${budget[@]+"${budget[@]}"} -- "$@" || st=$?
if [ "$st" -eq 120 ]; then
  echo "The command exited with 120, reported as 1." >&2
  st=1
fi
exit "$st"
