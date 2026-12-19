#!/usr/bin/env bash
# Decides the required status check human-gate
# (.github/workflows/human-gate.yml). It passes only when the maintainer,
# the repository's owner, has let the pull request through:
# - it is not labeled needs-human;
# - if needs-human was ever on it, its last label event is the owner's
#   removal (a removal by the App or anyone else does not count);
# - a human/ branch, which check-paths.sh lets change every path, also needs
#   the owner's approval of its head commit, their latest review;
# - the pull request is open, goes to the default branch, its head is
#   still the commit this run judges (read live, not from the event), and
#   no other pull request, open, closed or merged, has that head commit,
#   since a check result belongs to the commit. Every pull request of the
#   repository is listed for this: the pull requests of a commit that GitHub
#   lists leave out closed ones that did not merge.
# The workflow runs this script from the default branch, so a pull request
# cannot change the check it is judged by. The rules on the default branch
# apply to admins too, so nothing bypasses this check: a human/ pull
# request that the maintainer opens cannot pass, since GitHub does not let
# them approve their own pull request. Such changes go through pull
# requests that the App opens.
# Usage: scripts/human-gate.sh, with REPO (owner/name), PR (number), OWNER
# (login), DEFAULT_BRANCH, HEAD_REF, HEAD_SHA and NEEDS_HUMAN (true or
# false) set, and gh
# able to read the pull request.
# Exit status: 0 passes, 1 fails, 2 a usage error.
set -euo pipefail

fail() { echo "$1"; exit 1; }
if ! [[ "${REPO:-}" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ && "${PR:-}" =~ ^[1-9][0-9]*$ &&
  "${OWNER:-}" =~ ^[A-Za-z0-9-]+$ && "${HEAD_SHA:-}" =~ ^[0-9a-f]{40}$ ]] ||
  [ -z "${HEAD_REF:-}" ] || [ -z "${DEFAULT_BRANCH:-}" ] || { [ "${NEEDS_HUMAN:-}" != true ] && [ "${NEEDS_HUMAN:-}" != false ]; }; then
  echo "usage: REPO, PR, OWNER, HEAD_REF, HEAD_SHA and NEEDS_HUMAN must be set" >&2
  exit 2
fi

[ "$NEEDS_HUMAN" = false ] || fail "Labeled needs-human: waiting for the maintainer to remove the label."

live=$(gh api "repos/$REPO/pulls/$PR" --jq '"\(.state) \(.base.ref) \(.head.sha) \([.labels[].name] | index("needs-human") != null)"') ||
  fail "Cannot read #$PR."
[ "$live" = "open $DEFAULT_BRANCH $HEAD_SHA false" ] ||
  fail "#$PR is not open to $DEFAULT_BRANCH at $HEAD_SHA without needs-human now ($live); a later run decides."
others=$(gh api --paginate "repos/$REPO/pulls?state=all&per_page=100" --jq '.[] | select(.head.sha == "'"$HEAD_SHA"'") | .number') ||
  fail "Cannot read the pull requests of $REPO."
[ "$(printf '%s\n' "$others" | sed '/^$/d' | sort -u | tr '\n' ' ')" = "$PR " ] ||
  fail "Other pull requests, open, closed or merged, have the head $HEAD_SHA: $(printf '%s' "$others" | tr '\n' ' '). Push a new commit so that this pull request has a head of its own."

events=$(gh api --paginate "repos/$REPO/issues/$PR/events" --jq '.[]
  | select((.event == "labeled" or .event == "unlabeled") and .label.name == "needs-human")
  | "\(.event) \(.actor.login)"') || fail "Cannot read the events of #$PR."
last=$(printf '%s\n' "$events" | sed '/^$/d' | tail -n 1)
case "$last" in
  "" | "unlabeled $OWNER") ;;
  *) fail "needs-human was last ${last%% *} by ${last#* }, not removed by the maintainer." ;;
esac

if [[ "$HEAD_REF" == human/* ]]; then
  reviews=$(gh api --paginate "repos/$REPO/pulls/$PR/reviews" --jq '.[]
    | select(.user.login == "'"$OWNER"'" and .state != "COMMENTED")
    | "\(.state) \(.commit_id)"') || fail "Cannot read the reviews of #$PR."
  latest=$(printf '%s\n' "$reviews" | sed '/^$/d' | tail -n 1)
  [ "$latest" = "APPROVED $HEAD_SHA" ] ||
    fail "A human/ branch needs the maintainer's approval of its head commit $HEAD_SHA."
fi
echo "The maintainer has let #$PR through."
