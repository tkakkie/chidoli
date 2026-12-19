#!/usr/bin/env bash
# Checks, with the real Antigravity CLI, that its shell tool works under
# scripts/isolate.sh in both modes of scripts/run-agent.sh, and that the
# run leaves the CLI's programs as they were. Needs the CLI's login and
# the network, so CI does not run it; run it after a change to isolate.sh
# or run-agent.sh, and after an update of the CLI.
# Usage: scripts/test-agy-shell.sh [model]   (default claude-sonnet-5-5-medium)
# Each check prints "ok" or "FAIL"; exit status 1 if any failed, 2 on a
# usage error.
set -euo pipefail
export LC_ALL=C

[ $# -le 1 ] || { sed -n '2,10p' "$0" >&2; exit 2; }
model="${1:-claude-sonnet-5-5-medium}"
src=$(cd "$(dirname "$0")" && pwd -P)
bin="$HOME/.gemini/antigravity-cli/bin"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/chidoli-agy-shell.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
failed=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; failed=1; }

# The programs of the CLI, by name, kind and contents (links not followed).
programs() { (cd "$bin" && find . -exec sh -c 'for f; do if [ -L "$f" ]; then echo "$f -> $(readlink "$f")"; elif [ -f "$f" ]; then echo "$f $(shasum -a 256 < "$f")"; else echo "$f/"; fi; done' sh {} + | sort); }
before=$(programs)

export CHIDOLI_RUN_LOG="$tmp/runs.tsv"
# worktree <name>: a worktree with a random file, of which only a shell
# that really ran can give the hash; sets want to the hash. Each mode has its
# own, so one run's answer cannot serve the other.
worktree() {
  git init -q "$tmp/$1"
  head -c 32 /dev/urandom | shasum -a 256 | cut -c1-64 > "$tmp/$1/nonce.txt"
  git -C "$tmp/$1" add nonce.txt
  git -C "$tmp/$1" -c user.name=test -c user.email=test@invalid commit -q -m nonce
  local h
  h=$(printf '%s' "$(cd "$tmp/$1" && pwd -P)" | shasum | cut -c1-16)
  [[ "$h" =~ ^[0-9a-f]{16}$ ]] || { echo "test-agy-shell.sh: cannot name the cache of $1" >&2; exit 2; }
  caches+=("$HOME/Library/Caches/chidoli-isolated/agy/$h")
  want=$(shasum -a 256 < "$tmp/$1/nonce.txt" | cut -c1-64)
}
caches=()
trap 'rm -rf "$tmp" ${caches[@]+"${caches[@]}"}' EXIT

worktree review
printf '%s\n' "Run this exact command with your shell tool: shasum -a 256 nonce.txt" \
  "Do not compute or guess the result another way. Reply with only the 64 hexadecimal digits it prints, or with the error if the shell tool fails." > "$tmp/review.md"
st=0
"$src/run-agent.sh" agy "$model" review "$tmp/review" "$tmp/review.md" "$tmp/out-review" > /dev/null 2>&1 || st=$?
if [ "$st" -eq 0 ] && grep -q "$want" "$tmp/out-review/report.md"; then
  ok "review: the shell tool ran"
else
  bad "review: the shell tool did not run (exit $st): $(head -c 300 "$tmp/out-review/report.md" 2>/dev/null)"
fi

worktree write
printf '%s\n' "Run this exact command with your shell tool: shasum -a 256 nonce.txt > hash.txt" \
  "Do not write hash.txt another way. Reply with the error if the shell tool fails." > "$tmp/write.md"
st=0
"$src/run-agent.sh" agy "$model" write "$tmp/write" "$tmp/write.md" "$tmp/out-write" > /dev/null 2>&1 || st=$?
if [ "$st" -eq 0 ] && [ -f "$tmp/write/hash.txt" ] && [ "$(cut -c1-64 < "$tmp/write/hash.txt")" = "$want" ]; then
  ok "write: the shell tool ran and wrote the worktree"
else
  bad "write: the shell tool did not run (exit $st): $(head -c 300 "$tmp/out-write/report.md" 2>/dev/null)"
fi

if [ "$(programs)" = "$before" ]; then
  ok "the CLI's programs are unchanged"
else
  bad "the CLI's programs changed"
fi
exit "$failed"
