#!/usr/bin/env bash
# Tests that scripts/needs-go.sh and scripts/check-paths.sh fail closed
# when the shell cannot make a temporary file (#583): a change that needs
# the Go checks gets them, and a path a branch may not change is refused.
# Each runs under every bash found (this one and /bin/bash), on a list of
# changed files long enough that a here-string would need a temporary file
# in any bash, where no file can be written (a file size limit of 0, with
# SIGXFSZ ignored). The test first checks that a here-string really fails
# there, so it never passes without testing anything. Run by
# scripts/test-scripts.sh.
# Usage: scripts/test-file-lists.sh
set -euo pipefail
export LC_ALL=C

src="$(cd "$(dirname "$0")" && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

failed=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; failed=1; }

shells=("$BASH")
version() { "$1" --version | head -n 1; }
if [ -x /bin/bash ] && [ "$(version /bin/bash)" != "$(version "$BASH")" ]; then
  shells+=(/bin/bash)
fi

# A repository whose branch changes 3,000 Markdown files under
# docs/design/ (about 120 KB of names, more than a pipe holds) and then one
# file of the given kind.
make_repo() {
  local dir="$1" last="$2"
  mkdir -p "$dir/docs/design"
  git -C "$dir" init -q -b main .
  git -C "$dir" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m base
  git -C "$dir" checkout -q -b work
  local i
  for i in $(seq 1 3000); do
    echo x > "$dir/docs/design/a-document-with-a-long-name-number-$i.md"
  done
  if [ -n "$last" ]; then
    echo x > "$dir/$last"
  fi
  git -C "$dir" add -A
  git -C "$dir" -c user.name=t -c user.email=t@example.com commit -q -m change
}
make_repo "$tmp/code" zz-last.go
make_repo "$tmp/docs" ""

# A here-string loop over the whole list, which counts what it read.
probe="$tmp/probe.sh"
printf '%s\n' 'n=0' 'big=$(git diff --name-only main)' \
  'while IFS= read -r l; do n=$((n + 1)); done <<< "$big"' 'echo "read=$n"' > "$probe"

# no_tmp <dir> <command...>: runs the command in <dir> where no file can be
# written, and prints its output, then "status=<n>". Output goes through a
# pipe, which the limit does not touch.
no_tmp() {
  local dir="$1"; shift
  (
    cd "$dir"
    ulimit -f 0
    trap '' XFSZ
    st=0
    "$@" 2>&1 || st=$?
    echo "status=$st"
  ) | cat
}
last_line() { printf '%s\n' "$1" | sed '/^status=/d' | tail -n 1; }
status_of() { printf '%s\n' "$1" | sed -n 's/^status=//p'; }

for sh in "${shells[@]}"; do
  v=$(version "$sh")

  # The environment refuses the temporary file of a long here-string.
  out=$(no_tmp "$tmp/code" "$sh" "$probe")
  if printf '%s\n' "$out" | grep -qx 'read=3001'; then
    bad "$v: a long here-string fails where no file can be written (it read the whole list, so this test proves nothing)"
  else
    ok "$v: a long here-string fails where no file can be written"
  fi

  out=$(no_tmp "$tmp/code" "$sh" "$src/needs-go.sh" main)
  [ "$(last_line "$out")" = true ] &&
    ok "$v, no temporary file: needs-go.sh runs the Go checks for a Go file at the end of a long list" ||
    bad "$v, no temporary file: needs-go.sh runs the Go checks for a Go file at the end of a long list (got: $(last_line "$out"))"

  out=$(no_tmp "$tmp/docs" "$sh" "$src/needs-go.sh" main)
  [ "$(last_line "$out")" = false ] &&
    ok "$v, no temporary file: needs-go.sh still skips them for a long list of documents only" ||
    bad "$v, no temporary file: needs-go.sh still skips them for a long list of documents only (got: $(last_line "$out"))"

  out=$(no_tmp "$tmp/code" "$sh" "$src/check-paths.sh" spec/x main)
  [ "$(status_of "$out")" = 1 ] && printf '%s\n' "$out" | grep -q "Not allowed for 'spec/x': zz-last.go" &&
    ok "$v, no temporary file: check-paths.sh refuses a path at the end of a long list" ||
    bad "$v, no temporary file: check-paths.sh refuses a path at the end of a long list (status $(status_of "$out"))"

  out=$(no_tmp "$tmp/docs" "$sh" "$src/check-paths.sh" impl/x main)
  [ "$(status_of "$out")" = 1 ] && printf '%s\n' "$out" | grep -q "Not allowed for 'impl/x': docs/design/a-document-with-a-long-name-number-999.md" &&
    ok "$v, no temporary file: check-paths.sh refuses every path of a long list" ||
    bad "$v, no temporary file: check-paths.sh refuses every path of a long list (status $(status_of "$out"))"

  out=$(no_tmp "$tmp/docs" "$sh" "$src/check-paths.sh" spec/x main)
  [ "$(status_of "$out")" = 0 ] &&
    ok "$v, no temporary file: check-paths.sh still passes a long list of allowed paths" ||
    bad "$v, no temporary file: check-paths.sh still passes a long list of allowed paths (status $(status_of "$out"))"
done

# With temporary files, the same answers.
st=0; out=$(cd "$tmp/code" && "$src/needs-go.sh" main 2>/dev/null) || st=$?
[ "$st" = 0 ] && [ "$(printf '%s\n' "$out" | tail -n 1)" = true ] &&
  ok "needs-go.sh runs the Go checks for a Go file at the end of a long list" ||
  bad "needs-go.sh runs the Go checks for a Go file at the end of a long list"
st=0; (cd "$tmp/code" && "$src/check-paths.sh" spec/x main > /dev/null) || st=$?
[ "$st" = 1 ] && ok "check-paths.sh refuses a path at the end of a long list" ||
  bad "check-paths.sh refuses a path at the end of a long list (status $st)"

# A path with a space and a wildcard is read as one path, not split or
# expanded.
mkdir -p "$tmp/docs/odd dir"
echo x > "$tmp/docs/odd dir/*.go"
out=$(cd "$tmp/docs" && "$src/needs-go.sh" main 2>&1) || true
printf '%s\n' "$out" | grep -qx 'Not a pure document: odd dir/\*.go' &&
  ok "needs-go.sh reads a path with a space and a wildcard as it is" ||
  bad "needs-go.sh reads a path with a space and a wildcard as it is"
out=$(cd "$tmp/docs" && "$src/check-paths.sh" spec/x main 2>&1) || true
printf '%s\n' "$out" | grep -qx "Not allowed for 'spec/x': odd dir/\*.go" &&
  ok "check-paths.sh reads a path with a space and a wildcard as it is" ||
  bad "check-paths.sh reads a path with a space and a wildcard as it is"

exit $failed
