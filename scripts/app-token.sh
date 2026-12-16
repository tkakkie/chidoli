#!/usr/bin/env bash
# Prints a GitHub App installation token for tkakkie/chidoli (valid for 1 hour).
# The orchestrator uses it so that its pull requests, comments and merges are
# made by the App, not by the maintainer's account.
#
# Usage: scripts/app-token.sh
# To write to GitHub, use scripts/as-app.sh, which calls this: in
# `GH_TOKEN=$(scripts/app-token.sh) gh ...` a failure here leaves GH_TOKEN
# empty, and gh then writes with the maintainer's login.
#
# Settings (environment variables):
#   CHIDOLI_APP_ID    the App ID (default: 6196433)
#   CHIDOLI_APP_KEY   path to the App's private key
#                     (default: ~/.config/chidoli/app.pem; keep it outside the repo)
#   CHIDOLI_REPO      owner/name (default: tkakkie/chidoli)
#
# Needs openssl, curl and jq. Never prints the key; prints only the token.
set -euo pipefail

app_id="${CHIDOLI_APP_ID:-6196433}"
key="${CHIDOLI_APP_KEY:-$HOME/.config/chidoli/app.pem}"
repo="${CHIDOLI_REPO:-tkakkie/chidoli}"
api="https://api.github.com"

if [ ! -r "$key" ]; then
  echo "app-token: cannot read the private key at $key" >&2
  exit 1
fi

b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }

now=$(date +%s)
header=$(printf '{"alg":"RS256","typ":"JWT"}' | b64url)
payload=$(printf '{"iat":%d,"exp":%d,"iss":"%s"}' $((now - 60)) $((now + 540)) "$app_id" | b64url)
signature=$(printf '%s.%s' "$header" "$payload" | openssl dgst -sha256 -sign "$key" -binary | b64url)
jwt="$header.$payload.$signature"

# A stalled connection must not hang the caller.
call() {
  curl -fsS --connect-timeout 10 --max-time 30 -H "Authorization: Bearer $jwt" \
    -H "Accept: application/vnd.github+json" \
    -H "X-GitHub-Api-Version: 2022-11-28" "$@"
}

installation=$(call "$api/repos/$repo/installation" | jq -r .id)
if [ -z "$installation" ] || [ "$installation" = null ]; then
  echo "app-token: the App is not installed on $repo" >&2
  exit 1
fi

call -X POST "$api/app/installations/$installation/access_tokens" | jq -er .token
