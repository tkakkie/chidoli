#!/usr/bin/env bash
# Tests that scripts/needs-go.sh and scripts/check-paths.sh fail closed
# when the shell cannot make a temporary file (#583): a change that needs
# the Go checks gets them, and a path a branch may not change is refused.
# Each runs under every bash found (this one and /bin/bash), on a list of
# changed files long enough that a here-string would need a temporary file
# in any bash, where no file can be written (a file size limit of 0, with
# SIGXFSZ ignored). The test first checks that a here-string really fails
# there, so it never passes without testing anything. Run by
# scripts/test-scripts.sh. Also tests that check-paths.sh, check-inbox.sh,
# held-back.sh and check.sh do not pass over a failure of git or of a
# temporary file (#587).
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

# A here-string loop over the whole list, which counts what it read. Run
# without the limit, it must read all 3,001 names, so that a failure under
# the limit can only come from the temporary file.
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
# plain <dir> <command...>: the same, with temporary files.
plain() {
  local dir="$1"; shift
  (
    cd "$dir"
    st=0
    "$@" 2>&1 || st=$?
    echo "status=$st"
  ) | cat
}
last_line() { printf '%s\n' "$1" | sed '/^status=/d' | tail -n 1; }
status_of() { printf '%s\n' "$1" | sed -n 's/^status=//p'; }
# answer <output> <status> <last line>: true if the run ended with this exit
# status and this last line of output.
answer() { [ "$(status_of "$1")" = "$2" ] && [ "$(last_line "$1")" = "$3" ]; }
# refused <output> <branch>: the paths that check-paths.sh refused, sorted.
refused() { printf '%s\n' "$1" | sed -n "s|^Not allowed for '$2': ||p" | sort; }

(cd "$tmp/docs" && git diff --name-only main | sort) > "$tmp/docs-list"

for sh in "${shells[@]}"; do
  v=$(version "$sh")

  # The environment refuses the temporary file of a long here-string.
  out=$(plain "$tmp/code" "$sh" "$probe")
  printf '%s\n' "$out" | grep -qx 'read=3001' &&
    ok "$v: a long here-string reads all 3,001 names with temporary files" ||
    bad "$v: a long here-string reads all 3,001 names with temporary files (got: $(last_line "$out"))"
  out=$(no_tmp "$tmp/code" "$sh" "$probe")
  if printf '%s\n' "$out" | grep -q 'cannot create temp file for here' &&
    ! printf '%s\n' "$out" | grep -qx 'read=3001'; then
    ok "$v: a long here-string fails where no file can be written"
  else
    bad "$v: a long here-string fails where no file can be written (this test proves nothing without it)"
  fi

  out=$(no_tmp "$tmp/code" "$sh" "$src/needs-go.sh" main)
  answer "$out" 0 true &&
    ok "$v, no temporary file: needs-go.sh runs the Go checks for a Go file at the end of a long list" ||
    bad "$v, no temporary file: needs-go.sh runs the Go checks for a Go file at the end of a long list (status $(status_of "$out"), $(last_line "$out"))"

  out=$(no_tmp "$tmp/docs" "$sh" "$src/needs-go.sh" main)
  answer "$out" 0 false &&
    ok "$v, no temporary file: needs-go.sh still skips them for a long list of documents only" ||
    bad "$v, no temporary file: needs-go.sh still skips them for a long list of documents only (status $(status_of "$out"), $(last_line "$out"))"

  out=$(no_tmp "$tmp/code" "$sh" "$src/check-paths.sh" spec/x main)
  [ "$(status_of "$out")" = 1 ] && [ "$(refused "$out" spec/x)" = zz-last.go ] &&
    ok "$v, no temporary file: check-paths.sh refuses only the path at the end of a long list" ||
    bad "$v, no temporary file: check-paths.sh refuses only the path at the end of a long list (status $(status_of "$out"))"

  out=$(no_tmp "$tmp/docs" "$sh" "$src/check-paths.sh" impl/x main)
  [ "$(status_of "$out")" = 1 ] && [ "$(refused "$out" impl/x)" = "$(cat "$tmp/docs-list")" ] &&
    ok "$v, no temporary file: check-paths.sh refuses each of the 3,000 paths of a long list" ||
    bad "$v, no temporary file: check-paths.sh refuses each of the 3,000 paths of a long list (status $(status_of "$out"))"

  out=$(no_tmp "$tmp/docs" "$sh" "$src/check-paths.sh" spec/x main)
  [ "$(status_of "$out")" = 0 ] &&
    ok "$v, no temporary file: check-paths.sh still passes a long list of allowed paths" ||
    bad "$v, no temporary file: check-paths.sh still passes a long list of allowed paths (status $(status_of "$out"))"
done

# With temporary files, the same answers.
out=$(plain "$tmp/code" "$src/needs-go.sh" main)
answer "$out" 0 true &&
  ok "needs-go.sh runs the Go checks for a Go file at the end of a long list" ||
  bad "needs-go.sh runs the Go checks for a Go file at the end of a long list"
out=$(plain "$tmp/code" "$src/check-paths.sh" spec/x main)
[ "$(status_of "$out")" = 1 ] && [ "$(refused "$out" spec/x)" = zz-last.go ] &&
  ok "check-paths.sh refuses only the path at the end of a long list" ||
  bad "check-paths.sh refuses only the path at the end of a long list (status $(status_of "$out"))"

# A list not read to its end: a wc that counts one line more than there is,
# or prints no number at all, stands for a walk that stopped early.
for kind in more none; do
  mkdir -p "$tmp/wc-$kind"
  if [ "$kind" = more ]; then
    printf '%s\n' '#!/bin/sh' 'cat > /dev/null' 'echo 3001' > "$tmp/wc-$kind/wc"
  else
    printf '%s\n' '#!/bin/sh' 'cat > /dev/null' 'echo many' > "$tmp/wc-$kind/wc"
  fi
  chmod +x "$tmp/wc-$kind/wc"
  out=$(PATH="$tmp/wc-$kind:$PATH" plain "$tmp/docs" "$src/needs-go.sh" main)
  answer "$out" 0 true &&
    ok "needs-go.sh runs the Go checks when it read fewer paths than the list holds ($kind)" ||
    bad "needs-go.sh runs the Go checks when it read fewer paths than the list holds ($kind; status $(status_of "$out"), $(last_line "$out"))"
  out=$(PATH="$tmp/wc-$kind:$PATH" plain "$tmp/docs" "$src/check-paths.sh" spec/x main)
  [ "$(status_of "$out")" = 1 ] &&
    ok "check-paths.sh fails when it read fewer paths than the list holds ($kind)" ||
    bad "check-paths.sh fails when it read fewer paths than the list holds ($kind; status $(status_of "$out"))"
done

# Each line is one path, neither split at spaces nor expanded as a pattern:
# "[t]ests/a.md" would expand to tests/a.md, which exists but is not
# changed, and "docs/design/a b.md" would split into "docs/design/a" and
# "b.md".
g="$tmp/glob"
mkdir -p "$g/tests" "$g/[t]ests" "$g/docs/design"
git -C "$g" init -q -b main .
echo x > "$g/tests/a.md"
git -C "$g" add -A
git -C "$g" -c user.name=t -c user.email=t@example.com commit -q -m base
git -C "$g" checkout -q -b work
echo x > "$g/[t]ests/a.md"
echo x > "$g/docs/design/a b.md"
git -C "$g" add -A
git -C "$g" -c user.name=t -c user.email=t@example.com commit -q -m change
out=$(plain "$g" "$src/needs-go.sh" main)
answer "$out" 0 false &&
  ok "needs-go.sh reads a path with a space or a pattern as it is" ||
  bad "needs-go.sh reads a path with a space or a pattern as it is (status $(status_of "$out"), $(last_line "$out"))"
out=$(plain "$g" "$src/check-paths.sh" spec/x main)
[ "$(status_of "$out")" = 1 ] && [ "$(refused "$out" spec/x)" = '[t]ests/a.md' ] &&
  ok "check-paths.sh reads a path with a space or a pattern as it is" ||
  bad "check-paths.sh reads a path with a space or a pattern as it is (status $(status_of "$out"))"


# The inbox check of a spec/ branch asks git twice. A failure of either call
# must stop the script, and a change that either lists must be refused (#587).
b="$tmp/inbox"
mkdir -p "$b/inbox/questions" "$b/inbox/change-requests" "$tmp/git-fails"
git -C "$b" init -q -b main .
echo x > "$b/inbox/questions/a.md"
echo x > "$b/inbox/change-requests/b.md"
in_b() { git -C "$b" -c user.name=t -c user.email=t@example.com "$@"; }
in_b add -A
in_b commit -q -m base
# inbox_case <branch> <file> <change|delete>: that branch, from main.
inbox_case() {
  in_b checkout -q -b "$1" main
  if [ "$3" = delete ]; then rm "$b/$2"; else echo y > "$b/$2"; fi
  in_b commit -q -a -m "$3"
}
inbox_case answer inbox/questions/a.md change
printf '%s\n' '#!/bin/sh' 'for a; do [ "$a" != "$FAIL_ON" ] || exit 42; done' \
  "exec '$(command -v git)' \"\$@\"" > "$tmp/git-fails/git"
chmod +x "$tmp/git-fails/git"
for sh in "${shells[@]}"; do
  v=$(version "$sh")
  for dir in none inbox/questions/ inbox/change-requests/; do
    want=42; [ "$dir" != none ] || want=0
    out=$(FAIL_ON="$dir" PATH="$tmp/git-fails:$PATH" plain "$b" "$sh" "$src/check-paths.sh" spec/x main)
    [ "$(status_of "$out")" = "$want" ] &&
      ok "$v: check-paths.sh ends with $want when git fails on: $dir" ||
      bad "$v: check-paths.sh ends with $want when git fails on: $dir (status $(status_of "$out"))"
  done
done
inbox_case gone inbox/questions/a.md delete
out=$(plain "$b" "$src/check-paths.sh" spec/x main)
[ "$(status_of "$out")" = 1 ] && [ "$(last_line "$out")" = inbox/questions/a.md ] &&
  ok "check-paths.sh refuses a deleted question on a spec/ branch" ||
  bad "check-paths.sh refuses a deleted question on a spec/ branch (status $(status_of "$out"))"
inbox_case request inbox/change-requests/b.md change
out=$(plain "$b" "$src/check-paths.sh" spec/x main)
[ "$(status_of "$out")" = 1 ] && [ "$(last_line "$out")" = inbox/change-requests/b.md ] &&
  ok "check-paths.sh refuses a changed change request on a spec/ branch" ||
  bad "check-paths.sh refuses a changed change request on a spec/ branch (status $(status_of "$out"))"

# held-back.sh walks its lists where no temporary file can be made (#587).
h="$tmp/held"
long=$(printf 'x%.0s' $(seq 1 180))
git init -q -b main "$h"
git -C "$h" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m base
# The commit of the tests that it compares with is not in this repository.
sed "s|^before=.*|before=$(git -C "$h" rev-parse HEAD):|" "$src/held-back.sh" > "$tmp/held-back.sh"
for size in 40 400; do
  rm -rf "$h/tests"; mkdir -p "$h/tests/v0.0.5/21"
  for i in $(seq 1 "$size"); do echo x > "$h/tests/v0.0.5/21/$long-$i.chi"; done
  want=$(plain "$h" "$BASH" "$tmp/held-back.sh" pick "$h")
  [ "$(printf '%s\n' "$want" | grep -c '\.chi$')" -gt 1 ] && [ "$(status_of "$want")" = 0 ] &&
    ok "held-back.sh picks some of $size programs" || bad "held-back.sh picks some of $size programs"
  for sh in "${shells[@]}"; do
    out=$(no_tmp "$h" "$sh" "$tmp/held-back.sh" pick "$h")
    [ "$out" = "$want" ] &&
      ok "$(version "$sh"), no temporary file: held-back.sh picks the same of $size programs" ||
      bad "$(version "$sh"), no temporary file: held-back.sh picks the same of $size programs ($(last_line "$out"))"
  done
done
nl="$h/tests/v0.0.5/21/a"$'\n'"b.chi"
echo x > "$nl"
out=$(plain "$h" "$BASH" "$tmp/held-back.sh" pick "$h")
[ "$(status_of "$out")" = 1 ] && [[ "$out" == *"a name has a line break"* ]] &&
  ok "held-back.sh refuses a name with a line break" || bad "held-back.sh refuses a name with a line break ($(last_line "$out"))"
rm "$nl"
# With a here-string, either script would be correct only when the shell can
# create its temporary file.
for s in held-back.sh check-inbox.sh; do
  st=0; grep -q '<<<' "$src/$s" || st=$?
  [ "$st" -eq 1 ] && ok "$s has no here-string" || bad "$s has no here-string"
done

# check.sh must stop when git cannot list the Go files, instead of taking
# the repository for one without Go code (#587).
k="$tmp/check"
mkdir -p "$k/scripts" "$k/bin"
git init -q -b main "$k/repo"
cp "$src/check.sh" "$k/scripts/"
printf '%s\n' '#!/bin/sh' 'exit 0' | tee "$k/scripts/check-paths.sh" "$k/scripts/check-docs.sh" > /dev/null
printf '%s\n' '#!/bin/sh' 'echo "$NEEDS_GO"' > "$k/scripts/needs-go.sh"
printf '%s\n' '#!/bin/sh' '[ "$1" != "$FAIL_ON" ] || exit 42' "exec '$(command -v git)' \"\$@\"" > "$k/bin/git"
chmod +x "$k"/scripts/*.sh "$k/bin/git"
for row in "true none 0" "true ls-files 42" "false ls-files 0"; do
  pair="${row#* }"
  out=$(CHIDOLI_UNISOLATED=1 NEEDS_GO="${row%% *}" FAIL_ON="${pair% *}" PATH="$k/bin:$PATH" plain "$k/repo" "$k/scripts/check.sh" spec/x main)
  [ "$(status_of "$out")" = "${pair#* }" ] &&
    ok "check.sh (Go checks needed: ${row%% *}) ends with ${pair#* } when git fails on: ${pair% *}" ||
    bad "check.sh (Go checks needed: ${row%% *}) ends with ${pair#* } when git fails on: ${pair% *} (status $(status_of "$out"), $(last_line "$out"))"
done

exit $failed
