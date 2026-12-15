#!/usr/bin/env bash
# Tests when scripts/check-docs.sh runs scripts/test-scripts.sh: the decision
# of scripts/needs-script-tests.sh and what check-docs.sh makes of it, in a
# throw-away repository. Run by scripts/check-docs.sh every time, so that a
# fault here cannot hide itself; it takes a few seconds.
# Usage: scripts/test-needs-script-tests.sh
set -euo pipefail

src="$(cd "$(dirname "$0")" && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.invalid GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.invalid
git init -q .
git config commit.gpgsign false
git config core.hooksPath /dev/null

mkdir -p scripts docs
cp "$src/check-docs.sh" "$src/needs-script-tests.sh" scripts/
# The other checks and the tests themselves are stubs; the last one leaves a
# mark outside the repository when it runs.
mark=$(mktemp)
trap 'rm -rf "$tmp" "$mark"' EXIT
for stub in check-inbox check-languages test-needs-script-tests; do
  printf '#!/bin/sh\nexit 0\n' > "scripts/$stub.sh"
done
printf '#!/bin/sh\necho ran >> "%s"\n' "$mark" > scripts/test-scripts.sh
chmod +x scripts/*.sh
echo a > docs/a.md
echo a > main.txt
git add -A
git commit -qm base
git branch -q base
start=$(git rev-parse HEAD)

failed=0
# expect <yes|no> <name> [<base-ref>]: does check-docs.sh run the tests?
expect() {
  local want="$1" name="$2" got=no
  shift 2
  : > "$mark"
  scripts/check-docs.sh "$@" > /dev/null 2>&1 || { echo "FAIL $name (check-docs.sh failed)"; failed=1; }
  [ -s "$mark" ] && got=yes
  if [ "$got" = "$want" ]; then
    echo "ok   $name"
  else
    echo "FAIL $name (ran: $got, want: $want)"
    failed=1
  fi
}
reset() { git reset -q --hard "$start"; git clean -qfd; }
commit() { git add -A; git commit -qm change; }

expect yes "no base"
expect yes "nothing changed" base
expect yes "a base that does not exist" nowhere

echo b > docs/a.md; commit
expect no "a document in a commit" base
echo b > scripts/new.sh
expect yes "an untracked script" base
git add scripts/new.sh
expect yes "a staged script" base
rm scripts/new.sh
expect yes "a script that is only staged" base
reset

echo b > docs/a.md; echo '# b' >> scripts/check-inbox.sh
expect yes "an unstaged change to a script" base
commit; echo c > docs/a.md; commit
expect yes "a script in an earlier commit than the last" base
git show "$start:scripts/check-inbox.sh" > scripts/check-inbox.sh
expect yes "a committed change to a script that is undone locally" base
reset

git rm -q scripts/check-languages.sh; printf '#!/bin/sh\nexit 0\n' > "$tmp/keep"; git add -A; git commit -qm delete
cp keep scripts/check-languages.sh; chmod +x scripts/check-languages.sh
expect yes "a deleted script" base
reset

git mv main.txt scripts/main.txt; commit
expect yes "a file moved into scripts/" base
git branch -qf moved; git mv scripts/main.txt main.txt; echo b > docs/a.md; commit
expect yes "a file moved out of scripts/" moved
reset

echo x > 'scripts/é x.sh'
expect yes "a script with an unusual name" base
reset
mkdir -p docs/scripts; echo x > docs/scripts/a.txt; commit
expect no "a scripts directory elsewhere" base
reset

# main went on and changed a script; this branch did not.
git checkout -q -b topic; echo b > docs/a.md; commit
git checkout -q base; echo '# c' >> scripts/check-inbox.sh; commit
git checkout -q topic
expect no "a script changed only on the base" base

[ "$failed" -eq 0 ] && echo "All tests of the decision pass."
exit "$failed"
