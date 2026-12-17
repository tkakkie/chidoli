#!/usr/bin/env bash
# Prints the path of the program of scripts/tool, building it first if its
# source or go.mod changed. Other scripts run it by that path; `go run`
# would put a process of its own between a script and the tool.
# Usage: scripts/build-tool.sh
# The program is kept in the repository's common git directory, so every
# worktree uses the same one, under a name made from its source and the
# system. It is moved there in one step: two builds at once do no harm. One
# that does not answer, such as an empty file, is built again.
# Exit status: 2 if it cannot be built.
set -euo pipefail
export LC_ALL=C    # every shell lists the source in the same order

fail() { echo "Could not build scripts/tool." >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd) || fail
kept=$(git -C "$root" rev-parse --path-format=absolute --git-common-dir)/chidoli-tool || fail
key=$({ uname -sm && cat "$root/go.mod" "$root"/scripts/tool/*.go; } | git hash-object --stdin) || fail
if [ "$("$kept/$key" ready 2>/dev/null)" != ready ]; then
  mkdir -p "$kept" && new=$(mktemp -d "$kept/new.XXXXXX") || fail
  trap 'rm -rf "$new"' EXIT
  (cd "$root" && GOFLAGS='' GOWORK=off GOOS='' GOARCH='' go build -o "$new/tool" ./scripts/tool) >&2 || fail
  [ ! -d "$kept/$key" ] && mv -f "$new/tool" "$kept/$key" || fail
fi
echo "$kept/$key"
