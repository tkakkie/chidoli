#!/usr/bin/env bash
# Tests scripts/orchestrate-lock.sh and scripts/check-inbox.sh in a
# throw-away repository. Run by scripts/check-docs.sh, so CI runs it.
# Usage: scripts/test-scripts.sh
set -euo pipefail

src="$(cd "$(dirname "$0")" && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
git init -q .
mkdir -p scripts inbox/questions inbox/change-requests
cp "$src/orchestrate-lock.sh" "$src/check-inbox.sh" scripts/
touch inbox/questions/.gitkeep inbox/change-requests/.gitkeep
lock="$tmp/.git/chidoli-orchestrate.lock"
export CHIDOLI_LOCK_BEAT_SEC=1
L=scripts/orchestrate-lock.sh

failed=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; failed=1; }
# expect <status> <name> <command...>
expect() {
  local want="$1" name="$2" st=0
  shift 2
  "$@" >/dev/null 2>&1 || st=$?
  if [ "$st" -eq "$want" ]; then ok "$name"; else bad "$name (exit $st, want $want)"; fi
}
age() { touch -t "$(date -v-"$1"M +%Y%m%d%H%M.%S 2>/dev/null || date -d "-$1 min" +%Y%m%d%H%M.%S)" "$lock"; }

# --- Lock ---
t1=$($L acquire)
expect 1 "a second session is refused" $L acquire
expect 0 "the owner's check passes" $L check "$t1"
expect 1 "a wrong token's check fails" $L check nope
expect 1 "a wrong token cannot release" $L release nope

# Long wait: hold keeps the lock fresh past the stale age.
CHIDOLI_LOCK_STALE_MIN=1 $L hold "$t1" 100 -- sleep 3 >/dev/null 2>&1 &
hp=$!
sleep 1; age 5; sleep 2.5
expect 1 "a held lock is not stale during a long wait" env CHIDOLI_LOCK_STALE_MIN=1 $L acquire
wait $hp && ok "hold returns the command's status" || bad "hold returns the command's status"
expect 7 "hold passes on a failing status" $L hold "$t1" 100 -- sh -c 'exit 7'
expect 124 "hold stops a wait at its time limit" $L hold "$t1" 2 -- sleep 3017
pgrep -f "sleep 3017" >/dev/null && bad "the timed-out command was killed" || ok "the timed-out command was killed"

# Crash: a session died without releasing; the lock goes stale.
age 61
t2=$($L acquire 2>/dev/null) && ok "a stale lock is taken over" || bad "a stale lock is taken over"
# The old session comes back.
expect 1 "the old session's check fails" $L check "$t1"
expect 1 "the old session's hold runs nothing" $L hold "$t1" 100 -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "nothing ran for the old session" || ok "nothing ran for the old session"
expect 1 "the old session cannot release" $L release "$t1"
expect 0 "the new owner still holds it" $L check "$t2"

# Losing the lock during a wait kills the wait.
$L hold "$t2" 100 -- sleep 4019 >/dev/null 2>&1 &
hp=$!
sleep 1
echo other > "$lock/token"
st=0; wait $hp || st=$?
[ "$st" -eq 1 ] && ok "a wait stops when the lock is lost" || bad "a wait stops when the lock is lost (exit $st)"
pgrep -f "sleep 4019" >/dev/null && bad "its command was killed" || ok "its command was killed"
echo "$t2" > "$lock/token"

# Ten-hour budget: check says finish, release still works.
echo $(( $(date +%s) - 36001 )) > "$lock/epoch"
expect 3 "past ten hours, check says finish" $L check "$t2"
expect 0 "past ten hours, the owner can release" $L release "$t2"
[ -e "$lock" ] && bad "release removes the lock" || ok "release removes the lock"

# A guard left by a crash does not block for good.
t3=$($L acquire); mkdir "$lock.guard"; touch -t "$(date -v-2M +%Y%m%d%H%M.%S 2>/dev/null || date -d '-2 min' +%Y%m%d%H%M.%S)" "$lock.guard"
expect 0 "a crashed guard is cleared" $L check "$t3"
$L release "$t3"

# Concurrent start: several sessions on a stale lock, one winner.
mkdir "$lock"; echo dead > "$lock/token"; age 61
for i in 1 2 3 4 5 6; do ($L acquire > "$tmp/win$i" 2>/dev/null || rm -f "$tmp/win$i") & done
wait
n=$(ls "$tmp"/win* 2>/dev/null | wc -l | tr -d ' ')
[ "$n" -eq 1 ] && ok "one of six concurrent sessions wins" || bad "one of six concurrent sessions wins ($n won)"
$L release "$(cat "$tmp"/win*)"
for i in 1 2 3 4 5 6; do ($L acquire > "$tmp/fresh$i" 2>/dev/null || rm -f "$tmp/fresh$i") & done
wait
n=$(ls "$tmp"/fresh* 2>/dev/null | wc -l | tr -d ' ')
[ "$n" -eq 1 ] && ok "one of six sessions wins a free lock" || bad "one of six sessions wins a free lock ($n won)"

# --- Inbox ---
q=inbox/questions; c=inbox/change-requests
file() { printf '# t\n\n- From: x\n%s\n' "$2" > "$1"; git add -A; }
I=scripts/check-inbox.sh
expect 0 "only .gitkeep: well formed" $I
expect 0 "only .gitkeep: freeze allowed" $I --freeze v0.0.1
file $q/0001-a.md $'- Version: v0.0.1\n- Status: answered'
file $c/0001-b.md $'- Version: v0.0.1\n- Status: rejected'
expect 0 "answered and rejected allow the freeze" $I --freeze v0.0.1
file $q/0002-c.md $'- Version: v0.0.1\n- Status: open'
expect 0 "an open question is well formed" $I
expect 1 "an open question blocks the freeze" $I --freeze v0.0.1
file $q/0002-c.md $'- Version: v0.0.2\n- Status: open'
expect 0 "an open question of a later version does not" $I --freeze v0.0.1
expect 1 "but blocks its own version" $I --freeze v0.0.2
file $q/0002-c.md $'- Version: v0.0.10\n- Status: open'
expect 0 "versions compare as numbers" $I --freeze v0.0.9
file $q/0002-c.md $'- Version: v0.0.0\n- Status: open'
expect 1 "an open question of an earlier version blocks" $I --freeze v0.0.1
file $q/0002-c.md $'- Status: answered'
expect 1 "a missing version fails" $I
file $q/0002-c.md $'- Version: v0.0.1'
expect 1 "a missing status fails" $I
file $q/0002-c.md $'- Version: <v0.0.x>\n- Status: answered'
expect 1 "a template version fails" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: open | answered'
expect 1 "a template status fails" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: accepted'
expect 1 "accepted is not a status for a question" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: Answered'
expect 1 "statuses are lower case" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered\n- Status: open'
expect 1 "two status lines fail" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered'
expect 0 "fixed again" $I --freeze v0.0.1
file $c/0002-d.md $'- Version: v0.0.1\n- Status: answered'
expect 1 "answered is not a status for a change request" $I --freeze v0.0.1
rm $c/0002-d.md; git add -A
file $q/notes.txt 'hello'
expect 1 "a file not named NNNN-slug.md fails" $I --freeze v0.0.1
rm $q/notes.txt; git add -A
mkdir $q/sub; file $q/sub/0003-e.md $'- Version: v0.0.1\n- Status: answered'
expect 1 "a file in a subfolder fails" $I
rm -r $q/sub; git add -A
ln -s 0001-a.md $q/0004-f.md; git add -A
expect 1 "a symbolic link fails" $I
rm $q/0004-f.md; git add -A
printf 'x' > $q/0005-g.md
expect 1 "an untracked file is checked too" $I --freeze v0.0.1
rm $q/0005-g.md
expect 2 "a bad version argument is refused" $I --freeze 0.0.1
expect 0 "all clean at the end" $I --freeze v0.0.1

[ "$failed" -eq 0 ] && echo "All script tests pass."
exit $failed
