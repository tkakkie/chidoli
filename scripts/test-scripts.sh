#!/usr/bin/env bash
# Tests scripts/build-tool.sh, scripts/orchestrate-lock.sh,
# scripts/run-agent.sh (with a dummy agent), scripts/wait-merge.sh and
# scripts/as-app.sh and scripts/human-gate.sh (with stub gh) and
# scripts/check-inbox.sh in a
# throw-away repository, and runs scripts/test-nightly-history.sh and
# scripts/test-file-lists.sh. Run by
# scripts/check-docs.sh, so CI runs it.
# Usage: scripts/test-scripts.sh
set -euo pipefail

src="$(cd "$(dirname "$0")" && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
git init -q .
mkdir -p scripts inbox/questions inbox/change-requests
cp "$src/orchestrate-lock.sh" "$src/check-inbox.sh" "$src/run-agent.sh" "$src/isolate.sh" "$src/wait-merge.sh" "$src/as-app.sh" "$src/build-tool.sh" "$src/human-gate.sh" scripts/
cp -R "$src/tool" scripts/; cp "$src/../go.mod" .
touch inbox/questions/.gitkeep inbox/change-requests/.gitkeep
echo '# Inbox' > inbox/README.md
lock="$tmp/.git/chidoli-orchestrate.lock"
export CHIDOLI_LOCK_BEAT_SEC=1 CHIDOLI_LOCK_GUARD_SEC=2 CHIDOLI_HOLD_GRACE_SEC=5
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
ago() { date -v-"$1"M +%Y%m%d%H%M.%S 2>/dev/null || date -d "-$1 min" +%Y%m%d%H%M.%S; }
age() { touch -t "$(ago "$1")" "$lock"; }
waitfile() { local i; for i in $(seq 1 100); do [ -s "$1" ] && return 0; sleep 0.1; done; return 1; }
alive() { kill -0 "$1" 2>/dev/null; }
# gone <pid-file> <name>: the recorded process is gone, or goes within
# 15 seconds (a TERM-proof process is killed after a grace period).
gone() {
  local p i; p=$(cat "$1" 2>/dev/null || true)
  if ! [[ "$p" =~ ^[0-9]+$ ]]; then bad "$2 (no PID recorded)"; return; fi
  for i in $(seq 1 150); do alive "$p" || { ok "$2"; return; }; sleep 0.1; done
  bad "$2"
}
# gone_now <pid-file> <name>: the recorded process is gone already.
gone_now() {
  local p; p=$(cat "$1" 2>/dev/null || true)
  if ! [[ "$p" =~ ^[0-9]+$ ]]; then bad "$2 (no PID recorded)"
  elif alive "$p"; then bad "$2"; else ok "$2"; fi
}
# A command that starts a child, records both PIDs, and waits.
spawner() { echo "sleep $1 & echo \$! > $tmp/child; echo \$\$ > $tmp/parent; wait"; }

# --- The tool in Go: built once, by its source ---
bt=$(scripts/build-tool.sh)
kept() { ls "$tmp/.git/chidoli-tool" | wc -l | tr -d ' '; }
[ -x "$bt" ] && [ "$(scripts/build-tool.sh)" = "$bt" ] && [ "$(kept)" = 1 ] && ok "the tool is built once" || bad "the tool is built once"
expect 0 "a built tool needs no Go" env PATH=/usr/bin:/bin scripts/build-tool.sh
cp scripts/tool/main.go "$tmp/main.go"
echo '// changed' >> scripts/tool/main.go
bt2=$(scripts/build-tool.sh)
[ -x "$bt2" ] && [ "$bt2" != "$bt" ] && ok "a changed source is built again" || bad "a changed source is built again"
rm -rf "$tmp/.git/chidoli-tool"
for i in 1 2 3 4; do { scripts/build-tool.sh > "$tmp/bt$i" && echo built >> "$tmp/bt$i"; } & done; wait
n=0; for i in 1 2 3 4; do [ "$(cat "$tmp/bt$i")" = "$bt2"$'\n'built ] && n=$((n + 1)); done
[ "$n" -eq 4 ] && [ "$(kept)" = 1 ] && "$bt2" default-signals true && ok "four builds at once leave one tool" || bad "four builds at once leave one tool"
: > "$bt2"
[ "$(scripts/build-tool.sh)" = "$bt2" ] && [ -s "$bt2" ] && ok "an empty program is built again" || bad "an empty program is built again"
mv go.mod go.mod.gone
expect 2 "no go.mod: no path" scripts/build-tool.sh
mv go.mod.gone go.mod
echo 'broken' >> scripts/tool/main.go
expect 2 "a tool that cannot be built: no path" scripts/build-tool.sh
expect 2 "a tool that cannot be built: no lock" $L acquire
expect 2 "a tool that cannot be built: no agent" scripts/run-agent.sh agy dummy review . go.mod out
[ ! -d "$lock" ] && [ ! -d out ] && [ "$(kept)" = 1 ] && ok "and nothing is left behind" || bad "and nothing is left behind"
mv "$tmp/main.go" scripts/tool/main.go

# --- Lock ---
t1=$($L acquire)
expect 1 "a second session is refused" $L acquire
expect 0 "the owner's check passes" $L check "$t1"
expect 125 "a wrong token's check says lost" $L check nope
expect 125 "a wrong token cannot release" $L release nope
expect 125 "a wrong token's run runs nothing" $L run nope -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "nothing ran for a wrong token" || ok "nothing ran for a wrong token"
expect 0 "the owner's run runs the action" $L run "$t1" -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && ok "the action ran" || bad "the action ran"
rm -f "$tmp/ran"
expect 7 "run passes the action's status" $L run "$t1" -- sh -c 'exit 7'
expect 2 "hold refuses a bad time limit" $L hold "$t1" 9999 -- true
expect 2 "hold refuses a non-number" $L hold "$t1" 1x -- true
expect 2 "an empty token is refused by run" $L run "" -- touch "$tmp/ran"
expect 2 "an empty token is refused by hold" $L hold "" 10 -- touch "$tmp/ran"
expect 2 "an empty token is refused by check" $L check ""
[ -e "$tmp/ran" ] && bad "nothing ran for an empty token" || ok "nothing ran for an empty token"
for n in 121 122 123 124 125; do
  expect 1 "run reports a command's $n as 1" $L run "$t1" -- sh -c "exit $n"
  expect 1 "hold reports a command's $n as 1" $L hold "$t1" 10 -- sh -c "exit $n"
done

# Long wait: hold keeps the lock fresh past the stale age.
CHIDOLI_LOCK_STALE_MIN=1 $L hold "$t1" 100 -- sleep 4 >/dev/null 2>&1 &
hp=$!
sleep 1; age 5; sleep 2.5
expect 1 "a held lock is not stale during a long wait" env CHIDOLI_LOCK_STALE_MIN=1 $L acquire
st=0; wait $hp || st=$?
[ "$st" -eq 0 ] && ok "hold returns the command's status" || bad "hold returns the command's status ($st)"
expect 7 "hold passes on a failing status" $L hold "$t1" 100 -- sh -c 'exit 7'
st=0; echo data | $L hold "$t1" 5 -- sh -c 'read x || true; [ -z "$x" ]' >/dev/null 2>&1 || st=$?
[ "$st" -eq 0 ] && ok "hold closes stdin" || bad "hold closes stdin"

# Time limit: the command and its child are killed.
rm -f "$tmp/child" "$tmp/parent"
expect 124 "hold stops a wait at its time limit" $L hold "$t1" 2 -- sh -c "$(spawner 300)"
gone "$tmp/parent" "the timed-out command was killed"
gone "$tmp/child" "its child was killed"

# A command that exits leaving a child behind: the child is killed.
rm -f "$tmp/child"
expect 0 "hold returns when the command exits" $L hold "$t1" 20 -- sh -c "sleep 300 > /dev/null 2>&1 & echo \$! > $tmp/child"
gone "$tmp/child" "a left-behind child is killed"

# Losing the lock during a wait kills the wait and its child.
rm -f "$tmp/child" "$tmp/parent"
$L hold "$t1" 100 -- sh -c "$(spawner 300)" >/dev/null 2>&1 &
hp=$!
waitfile "$tmp/child" || bad "the wait started"
echo other > "$lock/token"
st=0; wait $hp || st=$?
[ "$st" -eq 125 ] && ok "a wait stops with 125 when the lock is lost" || bad "a wait stops with 125 when the lock is lost (exit $st)"
gone "$tmp/child" "its child was killed with the lost wait"
echo "$t1" > "$lock/token"

# A guard held by another process: commands wait, then say busy (122).
( exec 9>>"$lock.guard"; "$(scripts/build-tool.sh)" lock 9 0 && echo held > "$tmp/held" && exec sleep 30 ) &
gp=$!; waitfile "$tmp/held" || bad "the guard is held"
expect 122 "a busy guard: check says try again" $L check "$t1"
expect 122 "a busy guard: run runs nothing" $L run "$t1" -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "nothing ran while busy" || ok "nothing ran while busy"
expect 122 "a busy guard: hold starts nothing" $L hold "$t1" 10 -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "hold started nothing while busy" || ok "hold started nothing while busy"
# Crash: the holder dies; the system frees the guard at once.
kill -9 $gp; wait $gp 2>/dev/null || true
expect 0 "a crashed guard holder blocks nothing" $L check "$t1"
# A guard that cannot be opened is an error (2), not "try again".
if [ "$(id -u)" -ne 0 ]; then
  chmod 000 "$lock.guard"
  expect 2 "an unopenable guard: check says error" $L check "$t1"
  expect 2 "an unopenable guard: run says error" $L run "$t1" -- touch "$tmp/ran"
  chmod 644 "$lock.guard"
  [ -e "$tmp/ran" ] && bad "nothing ran with an unopenable guard" || ok "nothing ran with an unopenable guard"
fi

# hold killed outright: its wait and the wait's child die with it.
rm -f "$tmp/child" "$tmp/parent"
$L hold "$t1" 100 -- sh -c "$(spawner 300)" >/dev/null 2>&1 &
hp=$!
waitfile "$tmp/child" || bad "the wait started"
kill -9 $hp; wait $hp 2>/dev/null || true
sleep 2.5
gone "$tmp/parent" "a wait dies with a killed hold"
gone "$tmp/child" "and so does its child"

# A second signal during the cleanup still kills a wait that ignores TERM.
rm -f "$tmp/child" "$tmp/parent"
$L hold "$t1" 100 -- sh -c "trap '' TERM; $(spawner 300)" >/dev/null 2>&1 &
hp=$!
waitfile "$tmp/child" || bad "the wait started"
kill -TERM $hp
for i in $(seq 1 15); do sleep 0.2; kill -HUP $hp 2>/dev/null || break; done
wait $hp 2>/dev/null || true
sleep 0.3
gone "$tmp/parent" "a TERM-proof wait is killed despite a second signal"
gone "$tmp/child" "and so is its child"

# Suspended during an action: no takeover while it runs.
$L run "$t1" -- sh -c "echo x > $tmp/started; sleep 4; touch $tmp/acted" >/dev/null 2>&1 &
rp=$!
waitfile "$tmp/started" || bad "the action started"
age 61
expect 122 "no takeover while an action runs" $L acquire
wait $rp
[ -e "$tmp/acted" ] && ok "the action finished" || bad "the action finished"

# The run script dies while its action goes on: still no takeover.
rm -f "$tmp/started" "$tmp/acted"
$L run "$t1" -- sh -c "echo x > $tmp/started; sleep 4; touch $tmp/acted" >/dev/null 2>&1 &
rp=$!
waitfile "$tmp/started" || bad "the action started"
kill -9 $rp; wait $rp 2>/dev/null || true
age 61
expect 122 "no takeover while an orphaned action runs" $L acquire
while [ ! -e "$tmp/acted" ]; do sleep 0.2; done; sleep 0.3

# Crash: a session died without releasing; the lock goes stale.
age 61
t2=$($L acquire 2>/dev/null) && ok "a stale lock is taken over" || bad "a stale lock is taken over"
# The old session comes back.
expect 125 "the old session's check fails" $L check "$t1"
expect 125 "the old session's run does nothing" $L run "$t1" -- touch "$tmp/ran"
expect 125 "the old session's hold starts nothing" $L hold "$t1" 100 -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "nothing ran for the old session" || ok "nothing ran for the old session"
expect 125 "the old session cannot release" $L release "$t1"
expect 0 "the new owner still holds it" $L check "$t2"

# run --budget and --by: checked under the guard before the action.
expect 124 "run --by a time that has come runs nothing" $L run "$t2" --by 1 -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "no action once its time has come" || ok "no action once its time has come"
expect 0 "run --budget --by a time to come runs" $L run "$t2" --budget --by $(( $(date +%s) + 3600 )) -- true
expect 2 "run --by needs a time" $L run "$t2" --by x -- true
expect 2 "run needs a command after its options" $L run "$t2" --budget --
expect 2 "run takes no other option" $L run "$t2" --late -- true
# Checkpoint: two hours after acquire, or a sixth pass asked for.
for i in 1 2 3 4 5; do
  expect 0 "pass $i of 5 starts" $L pass "$t2"
done
[ "$(cat "$lock/passes")" = 5 ] && ok "pass counts five passes" || bad "pass counts five passes"
# The fifth pass runs in full: agent runs, reviews, Copilot and merge waits.
expect 0 "in pass 5, start allows a review round" $L start "$t2"
expect 0 "in pass 5, hold runs an agent" $L hold "$t2" 100 -- touch "$tmp/p5"
[ -e "$tmp/p5" ] && ok "in pass 5, the agent ran" || bad "in pass 5, the agent ran"
expect 0 "in pass 5, run --budget runs" $L run "$t2" --budget -- true
expect 0 "in pass 5, a second start allows a Copilot request" $L start "$t2"
rm -f "$tmp/p5"
[ -e "$lock/checkpoint" ] && bad "pass 5 leaves no checkpoint mark" || ok "pass 5 leaves no checkpoint mark"
expect 121 "a sixth pass is refused" $L pass "$t2"
[ "$(cat "$lock/passes")" = 5 ] && ok "a refused pass is not counted" || bad "a refused pass is not counted"
expect 121 "after the sixth pass is refused, start refuses new work" $L start "$t2"
expect 121 "after the sixth pass is refused, hold starts nothing" $L hold "$t2" 100 -- touch "$tmp/ran"
expect 121 "after the sixth pass is refused, run --budget runs nothing" $L run "$t2" --budget -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "nothing new at the checkpoint" || ok "nothing new at the checkpoint"
expect 0 "at the checkpoint, check still passes" $L check "$t2"
expect 0 "at the checkpoint, run still finishes the work" $L run "$t2" -- true
expect 125 "a wrong token's pass says lost" $L pass nope
expect 2 "an empty token is refused by pass" $L pass ""
echo 0 > "$lock/passes"; rm -f "$lock/checkpoint"
expect 0 "with no mark and under two hours, start passes" $L start "$t2"
cp "$lock/epoch" "$tmp/epoch"
echo $(( $(date +%s) - 7201 )) > "$lock/epoch"
expect 121 "two hours after acquire, start refuses in pass 1" $L start "$t2"
expect 121 "two hours after acquire, run --budget runs nothing" $L run "$t2" --budget -- touch "$tmp/ran"
expect 121 "two hours after acquire, pass is refused" $L pass "$t2"
expect 121 "two hours after acquire, hold starts nothing" $L hold "$t2" 100 -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "no new wait after two hours" || ok "no new wait after two hours"
cp "$tmp/epoch" "$lock/epoch"; rm -f "$lock/checkpoint"
# The checkpoint falls between start and the write: a write that starts new
# work is refused just before it runs, and one that saves work still runs.
expect 0 "before the checkpoint, start allows a Copilot request" $L start "$t2"
expect 0 "before the checkpoint, run --budget sends it" $L run "$t2" --budget -- touch "$tmp/sent"
[ -e "$tmp/sent" ] && ok "the request was sent" || bad "the request was sent"
rm -f "$tmp/sent"
echo $(( $(date +%s) - 7201 )) > "$lock/epoch"
expect 121 "the checkpoint after start stops the request" $L run "$t2" --budget -- touch "$tmp/sent"
[ -e "$tmp/sent" ] && bad "no request was sent" || ok "no request was sent"
expect 0 "the checkpoint after start lets results be saved" $L run "$t2" -- touch "$tmp/saved"
[ -e "$tmp/saved" ] && ok "the results were saved" || bad "the results were saved"
rm -f "$tmp/sent" "$tmp/saved"
cp "$tmp/epoch" "$lock/epoch"; rm -f "$lock/checkpoint"
# A wait started before the checkpoint runs on past it.
$L hold "$t2" 100 -- sh -c 'sleep 3; touch "$1"' x "$tmp/late" >/dev/null 2>&1 &
hp=$!
sleep 1; echo 5 > "$lock/passes"; : > "$lock/checkpoint"
st=0; wait "$hp" || st=$?
[ "$st" -eq 0 ] && [ -e "$tmp/late" ] && ok "a wait started before the checkpoint finishes" || bad "a wait started before the checkpoint finishes (exit $st)"
rm -f "$tmp/late"
# Ten-hour budget: still the safety net, reported before the checkpoint.
echo $(( $(date +%s) - 36001 )) > "$lock/epoch"
expect 123 "past ten hours, check says finish" $L check "$t2"
expect 123 "past ten hours, pass says finish" $L pass "$t2"
expect 123 "past ten hours, start says finish" $L start "$t2"
expect 123 "past ten hours, hold starts nothing" $L hold "$t2" 100 -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "no new wait past ten hours" || ok "no new wait past ten hours"
expect 0 "past ten hours, run still writes the digest" $L run "$t2" -- true
expect 123 "past ten hours, run --budget runs nothing" $L run "$t2" --budget -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "no budgeted action past ten hours" || ok "no budgeted action past ten hours"
expect 0 "past ten hours, the owner can release" $L release "$t2"
[ -e "$lock" ] && bad "release removes the lock" || ok "release removes the lock"
# The next session starts afresh: no passes counted, a new two hours.
t3=$($L acquire 2>/dev/null)
expect 0 "the next session's first pass starts" $L pass "$t3"
[ "$(cat "$lock/passes")" = 1 ] && ok "the next session counts from one" || bad "the next session counts from one"
expect 0 "the next session carries no checkpoint mark" $L start "$t3"
expect 0 "the next session releases" $L release "$t3"

# Concurrent start: several sessions on a stale lock, one winner.
mkdir "$lock"; echo dead > "$lock/token"; age 61
for i in 1 2 3 4 5 6; do ($L acquire > "$tmp/win$i" 2>/dev/null || rm -f "$tmp/win$i") & done
wait
n=$(ls "$tmp"/win* 2>/dev/null | wc -l | tr -d ' ')
[ "$n" -eq 1 ] && ok "one of six concurrent sessions wins a stale lock" || bad "one of six concurrent sessions wins a stale lock ($n won)"
$L release "$(cat "$tmp"/win*)"
for i in 1 2 3 4 5 6; do ($L acquire > "$tmp/fresh$i" 2>/dev/null || rm -f "$tmp/fresh$i") & done
wait
n=$(ls "$tmp"/fresh* 2>/dev/null | wc -l | tr -d ' ')
[ "$n" -eq 1 ] && ok "one of six sessions wins a free lock" || bad "one of six sessions wins a free lock ($n won)"
$L release "$(cat "$tmp"/fresh*)"

# --- The sandbox of scripts/isolate.sh ---
if [ "$(uname -s)" = Darwin ]; then
  expect 0 "isolate: the self-test passes (check)" env -u CI -u GITHUB_ACTIONS scripts/isolate.sh --self-test check
else
  expect 2 "isolate: refused without a sandbox outside CI" env -u CI -u GITHUB_ACTIONS scripts/isolate.sh check . -- true
fi
expect 0 "isolate: in CI the command runs as is" env CI=true GITHUB_ACTIONS=true scripts/isolate.sh check . -- true
# CI=true alone keeps the isolation: the caller's variables do not reach
# the command (on macOS), or there is no sandbox and nothing runs.
probe_env=(env -u GITHUB_ACTIONS CI=true CHIDOLI_PROBE=1 scripts/isolate.sh check . -- /bin/sh -c 'test -z "${CHIDOLI_PROBE:-}"')
if [ "$(uname -s)" = Darwin ]; then
  expect 0 "isolate: CI alone is not enough" "${probe_env[@]}"
else
  expect 2 "isolate: CI alone is not enough" "${probe_env[@]}"
fi
# The caches of isolated runs, in a throw-away home: kept while their
# worktree is there, removed once it is gone or replaced (a record that
# does not match its worktree counts as replaced); one without a record
# is kept however old, and so is any other name.
if [ "$(uname -s)" = Darwin ]; then
  fh="$tmp/fakehome"; mkdir -p "$fh" "$tmp/wt-live" "$tmp/wt-gone" "$tmp/wt-new"
  ch="$(cd "$fh" && pwd -P)/Library/Caches/chidoli-isolated"
  cdir() { HOME="$fh" scripts/isolate.sh --cache-dir "$1" "$2"; }
  owner() { { stat -f '%i %B' "$2"; (cd "$2" && pwd -P); } > "$1.owner"; }
  live=$(cdir check "$tmp/wt-live"); gone=$(cdir codex "$tmp/wt-gone"); moved=$(cdir agy "$tmp/wt-new")
  case "$live" in "$ch/check/"????????????????) ok "isolate: --cache-dir names the cache" ;; *) bad "isolate: --cache-dir names the cache ($live)" ;; esac
  mkdir -p "$live/gopath/pkg/mod/m" "$gone/gopath/pkg/mod/m" "$moved/go-build" "$ch/check/0123456789abcdef" "$ch/agy/fedcba9876543210" "$ch/check/notakey"
  chmod a-w "$gone/gopath/pkg/mod/m" "$gone/gopath/pkg/mod"
  owner "$live" "$tmp/wt-live"; owner "$gone" "$tmp/wt-gone"; owner "$moved" "$tmp/wt-new"
  rmdir "$tmp/wt-gone"; rmdir "$tmp/wt-new"; mkdir "$tmp/wt-new"
  printf '\n' > "$ch/agy/fedcba9876543210.owner"; printf '1 2\n%s\n' "$tmp/wt-gone" > "$ch/check/notakey.owner"
  touch -t 202001010000 "$ch/check/0123456789abcdef" "$ch/agy/fedcba9876543210" "$ch/check/notakey"
  expect 0 "isolate: --prune" env HOME="$fh" scripts/isolate.sh --prune
  [ -d "$live" ] && [ -f "$live.owner" ] && ok "isolate: prune keeps a live worktree's cache" || bad "isolate: prune keeps a live worktree's cache"
  [ ! -e "$gone" ] && [ ! -e "$gone.owner" ] && ok "isolate: prune removes a gone worktree's cache, read-only parts too" || bad "isolate: prune removes a gone worktree's cache, read-only parts too"
  [ ! -e "$moved" ] && ok "isolate: prune removes the cache of a replaced worktree" || bad "isolate: prune removes the cache of a replaced worktree"
  [ -d "$ch/check/0123456789abcdef" ] && ok "isolate: prune keeps an old cache without an owner" || bad "isolate: prune keeps an old cache without an owner"
  [ -d "$ch/agy/fedcba9876543210" ] && [ -d "$ch/check/notakey" ] && ok "isolate: prune keeps a cache with an empty record, and other names" || bad "isolate: prune keeps a cache with an empty record, and other names"
  # A record is used only when it is exactly valid; anything that
  # cannot be read or decided keeps the cache. Each cache below is named
  # by the key of its own values and points at a worktree that is gone,
  # so only the defect named keeps it; the control shows such a cache goes.
  keyof() { printf '%s\n%s' "$1" "$2" | shasum | cut -c1-16; }
  mkrec() { local d="$ch/$1/$(keyof "$2" "$3")"; mkdir -p "$d"; printf '%s\n%s\n' "$2" "$3" > "$d.owner"; echo "$d"; }
  rp=$(cd "$tmp" && pwd -P)
  control=$(mkrec check "11 22" "$rp/wt-none")
  badid=$(mkrec check "x 22" "$rp/wt-none")
  relpath=$(mkrec check "11 22" "wt-none")
  dots=$(mkrec check "11 22" "$rp/x/../wt-none")
  third=$(mkrec check "11 22" "$rp/wt-third"); printf 'extra\n' >> "$third.owner"
  nonl=$(mkrec check "11 22" "$rp/wt-nonl"); printf '11 22\n%s' "$rp/wt-nonl" > "$nonl.owner"
  emptythird=$(mkrec check "11 22" "$rp/wt-e3"); printf '\n' >> "$emptythird.owner"
  tailthird=$(mkrec check "11 22" "$rp/wt-t3"); printf 'extra' >> "$tailthird.owner"
  wrongkey="$ch/check/aaaaaaaaaaaaaaaa"; mkdir -p "$wrongkey"; printf '11 22\n%s\n' "$rp/wt-none" > "$wrongkey.owner"
  unread=$(mkrec check "11 22" "$rp/wt-unread"); chmod 000 "$unread.owner"
  linked=$(mkrec check "11 22" "$rp/wt-linked"); mv "$linked.owner" "$tmp/rec-target"; ln -s "$tmp/rec-target" "$linked.owner"
  mkdir -p "$tmp/locked/wt"; lk=$(cd "$tmp/locked/wt" && pwd -P); locked=$(mkrec check "$(stat -f '%i %B' "$lk")" "$lk"); chmod 000 "$tmp/locked"
  badpid=$(mkrec check "11 22" "$rp/wt-badpid"); : > "$badpid.lease.x"
  # A name too long fails its lookup though its parent can be searched;
  # a path with a line break gives a key of its own.
  long=$(mkrec check "11 22" "$rp/$(printf 'x%.0s' $(seq 300))")
  nlpath=$(mkrec check "11 22" "$rp/wt-nl"$'\n'"x")
  nul=$(mkrec check "11 22" "$rp/wt-nul"); printf "\\000" >> "$nul.owner"
  expect 0 "isolate: --prune with records of every kind" env HOME="$fh" scripts/isolate.sh --prune
  chmod 755 "$tmp/locked"; chmod 644 "$unread.owner"
  [ ! -e "$control" ] && ok "isolate: prune removes the control cache" || bad "isolate: prune removes the control cache"
  for v in badid relpath dots third emptythird tailthird nonl wrongkey unread linked locked badpid long nlpath nul; do
    [ -d "${!v}" ] && ok "isolate: prune keeps the cache ($v)" || bad "isolate: prune keeps the cache ($v)"
  done
  rm -rf "$tmp/locked"
  # A record read in full but with a failing read at its end keeps its cache.
  readfail=$(mkrec check "11 22" "$rp/wt-readfail")
  mkdir -p "$tmp/fakebin"
  printf '#!/bin/sh\ncase "$*" in *.owner) /bin/cat "$@"; exit 1 ;; *) exec /bin/cat "$@" ;; esac\n' > "$tmp/fakebin/cat"; chmod +x "$tmp/fakebin/cat"
  expect 0 "isolate: --prune when reading a record fails at its end" env HOME="$fh" PATH="$tmp/fakebin:$PATH" scripts/isolate.sh --prune
  [ -d "$readfail" ] && ok "isolate: prune keeps the cache (readfail)" || bad "isolate: prune keeps the cache (readfail)"
  printf '#!/bin/sh\n/usr/bin/wc "$@"; exit 1\n' > "$tmp/fakebin/wc"; chmod +x "$tmp/fakebin/wc"; rm "$tmp/fakebin/cat"
  expect 0 "isolate: --prune when counting a record's bytes fails" env HOME="$fh" PATH="$tmp/fakebin:$PATH" scripts/isolate.sh --prune
  [ -d "$readfail" ] && ok "isolate: prune keeps the cache (wcfail)" || bad "isolate: prune keeps the cache (wcfail)"
  rm -rf "$readfail" "$readfail.owner"
  # A prune waits while another holds the lock of the caches. To see from
  # outside that a process has asked for the lock, build-tool.sh is swapped
  # for one whose tool marks each attempt before it takes the lock.
  tl=$(scripts/build-tool.sh); lgone=$(mkrec check "11 22" "$rp/wt-lgone")
  cp scripts/build-tool.sh "$tmp/build-tool.real"
  printf '#!/bin/sh\n[ "$1" = lock ] && : > "%s/attempt"\nexec "%s" "$@"\n' "$tmp" "$tl" > "$tmp/marktool"; chmod +x "$tmp/marktool"
  printf '#!/bin/sh\necho "%s"\n' "$tmp/marktool" > scripts/build-tool.sh
  attempted() { local i; for i in $(seq 300); do [ -e "$tmp/attempt" ] && sleep 0.5 && return 0; sleep 0.1; done; return 1; }
  exec 7>>"$ch/.lock"; "$tl" lock 7 5; rm -f "$tmp/attempt"
  env HOME="$fh" scripts/isolate.sh --prune 7>&- & ppid=$!
  attempted && [ -d "$lgone" ] && kill -0 "$ppid" 2>/dev/null && ok "isolate: a prune waits for the lock of the caches" || bad "isolate: a prune waits for the lock of the caches"
  exec 7>&-
  wait "$ppid" && [ ! -e "$lgone" ] && ok "isolate: then it prunes" || bad "isolate: then it prunes"
  # A run waits for the lock before it reads its worktree's identity and
  # publishes its lease and owner record.
  mkdir -p "$tmp/wt-wait" && git -C "$tmp/wt-wait" init -q
  wrun=$(cdir check "$tmp/wt-wait")
  exec 7>>"$ch/.lock"; "$tl" lock 7 5; rm -f "$tmp/attempt"
  env -u CI -u GITHUB_ACTIONS HOME="$fh" scripts/isolate.sh check "$tmp/wt-wait" -- true > "$tmp/wrun.out" 2>&1 7>&- & wpid=$!
  attempted && kill -0 "$wpid" 2>/dev/null && [ ! -e "$wrun.owner" ] && ! ls "$wrun".lease.* >/dev/null 2>&1 \
    && ok "isolate: a run waits for the lock before it publishes its lease and record" || bad "isolate: a run waits for the lock before it publishes its lease and record"
  # The worktree is replaced while the run waits: it must read the identity
  # only once it holds the lock, so it records the new worktree.
  mkdir -p "$tmp/wt-wait2" && git -C "$tmp/wt-wait2" init -q
  mv "$tmp/wt-wait" "$tmp/wt-wait-old" && mv "$tmp/wt-wait2" "$tmp/wt-wait"
  wrun2=$(cdir check "$tmp/wt-wait")
  exec 7>&-
  st=0; wait "$wpid" || st=$?
  [ "$st" -eq 0 ] && [ "$wrun2" != "$wrun" ] && [ -f "$wrun2.owner" ] && [ ! -e "$wrun.owner" ] && ! ls "$wrun2".lease.* >/dev/null 2>&1 && ok "isolate: then the run goes on, with the identity read under the lock" || bad "isolate: then the run goes on, with the identity read under the lock (status $st: $(head -c 300 "$tmp/wrun.out"))"
  cp "$tmp/build-tool.real" scripts/build-tool.sh; rm -rf "$tmp/wt-wait" "$tmp/wt-wait-old"
  # Refused when the cache root is reached through a link.
  mkdir -p "$tmp/fh2/Library/Caches" "$tmp/realroot/check"; ln -s "$tmp/realroot" "$tmp/fh2/Library/Caches/chidoli-isolated"
  expect 1 "isolate: prune refuses a cache root behind a link" env HOME="$tmp/fh2" scripts/isolate.sh --prune
  # Prunes at once, a lease of a living process, and a run whose
  # worktree goes while it runs.
  for i in 1 2 3 4 5 6; do mkdir -p "$tmp/wt-c$i"; done
  cl=(); for i in 1 2 3 4 5 6; do c=$(cdir check "$tmp/wt-c$i"); mkdir -p "$c/go-build"; owner "$c" "$tmp/wt-c$i"; cl+=("$c"); done
  rmdir "$tmp/wt-c1" "$tmp/wt-c2" "$tmp/wt-c3"
  sleep 60 & lpid=$!
  held=$(mkrec check "11 22" "$rp/wt-held"); : > "$held.lease.$lpid"
  pids=(); for i in 1 2 3 4 5 6 7 8; do env HOME="$fh" scripts/isolate.sh --prune & pids+=($!); done
  st=0; for p in "${pids[@]}"; do wait "$p" || st=1; done
  [ "$st" -eq 0 ] && ok "isolate: eight prunes at once succeed" || bad "isolate: eight prunes at once succeed"
  [ ! -e "${cl[0]}" ] && [ ! -e "${cl[1]}" ] && [ ! -e "${cl[2]}" ] && [ ! -e "${cl[0]}.owner" ] && [ -d "${cl[3]}" ] && [ -d "${cl[4]}" ] && [ -d "${cl[5]}" ] && [ -f "${cl[5]}.owner" ] \
    && ok "isolate: concurrent prunes remove exactly the gone caches" || bad "isolate: concurrent prunes remove exactly the gone caches"
  [ -d "$held" ] && ok "isolate: prune keeps a cache leased by a living process" || bad "isolate: prune keeps a cache leased by a living process"
  kill "$lpid" 2>/dev/null; wait "$lpid" 2>/dev/null || true
  expect 0 "isolate: --prune after the lease's process ended" env HOME="$fh" scripts/isolate.sh --prune
  [ ! -e "$held" ] && [ ! -e "$held.lease.$lpid" ] && ok "isolate: prune removes the cache and its stale lease" || bad "isolate: prune removes the cache and its stale lease"
  mkdir -p "$tmp/wt-run" && git -C "$tmp/wt-run" init -q
  run=$(cdir check "$tmp/wt-run")
  env -u CI -u GITHUB_ACTIONS HOME="$fh" scripts/isolate.sh check "$tmp/wt-run" -- /bin/sh -c ': > "$GOCACHE/started"; i=0; while [ ! -e "$GOCACHE/release" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i + 1)); done; test -d "$GOCACHE" && : > "$GOCACHE/written"' > "$tmp/run.out" 2>&1 & rpid=$!
  for _ in $(seq 300); do [ -e "$run/go-build/started" ] && break; sleep 0.1; done
  [ -e "$run/go-build/started" ] && ok "isolate: the run's command started" || bad "isolate: the run's command started"
  rm -rf "$tmp/wt-run"
  pids=(); for i in 1 2 3 4 5 6; do env HOME="$fh" scripts/isolate.sh --prune & pids+=($!); done
  st=0; for p in "${pids[@]}"; do wait "$p" || st=1; done
  [ "$st" -eq 0 ] && kill -0 "$rpid" 2>/dev/null && [ ! -e "$run/go-build/written" ] && ok "isolate: six prunes succeed while the run's command goes" || bad "isolate: six prunes succeed while the run's command goes"
  : > "$run/go-build/release"
  st=0; wait "$rpid" || st=$?
  [ "$st" -eq 0 ] && [ -f "$run/go-build/written" ] && ok "isolate: a run keeps its cache while its worktree goes and prunes run" || bad "isolate: a run keeps its cache while its worktree goes and prunes run (status $st: $(head -c 300 "$tmp/run.out"))"
  ! ls "$run".lease.* >/dev/null 2>&1 && ok "isolate: a run removes its lease at the end" || bad "isolate: a run removes its lease at the end"
  expect 0 "isolate: --prune after that run" env HOME="$fh" scripts/isolate.sh --prune
  [ ! -e "$run" ] && ok "isolate: the next prune removes that cache" || bad "isolate: the next prune removes that cache"
  expect 2 "isolate: --prune takes no argument" env HOME="$fh" scripts/isolate.sh --prune x
  expect 2 "isolate: --cache-dir needs a mode" env HOME="$fh" scripts/isolate.sh --cache-dir other "$tmp/wt-live"
  chmod -R u+w "$fh"
else
  expect 2 "isolate: caches are kept only on macOS" scripts/isolate.sh --prune
fi
expect 2 "isolate: an unknown mode" scripts/isolate.sh other . -- true
expect 2 "isolate: no command" scripts/isolate.sh check .
# The dummy agents below run through isolate.sh as in CI: the sandbox
# cannot read this throw-away directory.
export CI=true GITHUB_ACTIONS=true

# --- Agents: a dummy agent through the real run-agent.sh ---
aux="$tmp/.git/aux"
mkdir -p "$aux/bin" "$aux/wt"
git -C "$aux/wt" init -q
git -C "$aux/wt" -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m x
cat > "$aux/bin/agy" <<EOF
#!/usr/bin/env bash
# Dummy agent: records its PID and its child's, then waits for the child.
# DUMMY_SETSID: the child gets a process group of its own.
# DUMMY_DOUBLE: an orphaned helper starts the child, in its own group.
# DUMMY_EXIT_AFTER: exit after that many seconds, leaving the child.
# DUMMY_RAW: print plain text instead of JSON with a token count.
# DUMMY_JSON: print this instead. DUMMY_SILENT: exit 1 at once, printing nothing.
# DUMMY_EMPTY: exit 0 at once, printing nothing.
# DUMMY_BLOCK: make a directory there first (so no report can be written).
[ -n "\${DUMMY_SILENT:-}" ] && exit 1
[ -n "\${DUMMY_EMPTY:-}" ] && exit 0
[ -n "\${DUMMY_BLOCK:-}" ] && mkdir -p "\$DUMMY_BLOCK"
[ -n "\${DUMMY_TRAP:-}" ] && trap '' TERM
echo \$\$ > "$aux/agent"
if [ -n "\${DUMMY_DOUBLE:-}" ]; then
  # An orphaned helper (double fork) later starts a child in its own group.
  ( ( sleep 1; set -m; sleep 300 & echo \$! > "$aux/child"; wait ) & )
  while [ ! -s "$aux/child" ]; do sleep 0.05; done
elif [ -n "\${DUMMY_SETSID:-}" ]; then
  set -m    # the shell moves the child before it goes on
  sleep "\${DUMMY_SLEEP:-0}" &
  echo \$! > "$aux/child"
  set +m
else
  sleep "\${DUMMY_SLEEP:-0}" &
  echo \$! > "$aux/child"
fi
if [ -n "\${DUMMY_JSON:-}" ]; then printf '%s\n' "\$DUMMY_JSON"
elif [ -n "\${DUMMY_RAW:-}" ]; then echo "plain report"
else printf '%s\n' '{"response":"dummy report caf\\u00e9 \\u2014\\n","usage":{"total_tokens":42}}'; fi
if [ -n "\${DUMMY_EXIT_AFTER:-}" ]; then sleep "\$DUMMY_EXIT_AFTER"; else wait; fi
exit "\${DUMMY_STATUS:-0}"
EOF
chmod +x "$aux/bin/agy"
echo "Review nothing." > "$aux/prompt"
export CHIDOLI_RUN_LOG="$aux/runs.tsv"
RA=(env "PATH=$aux/bin:$PATH" scripts/run-agent.sh agy dummy review "$aux/wt" "$aux/prompt" "$aux/out")
fresh() { rm -f "$aux/agent" "$aux/child"; }
t3=$($L acquire)

fresh
expect 0 "a dummy agent runs through hold and run-agent.sh" $L hold "$t3" 60 -- "${RA[@]}"
printf 'dummy report caf\303\251 \342\200\224\n' | cmp -s - "$aux/out/report.md" && ok "its report is written, in UTF-8" || bad "its report is written, in UTF-8"
[ "$(tail -1 "$aux/runs.tsv" | cut -f7)" = 42 ] && ok "and its tokens are in the cost record" || bad "and its tokens are in the cost record"

fresh
expect 0 "an agent with plain-text output" env DUMMY_RAW=1 "${RA[@]}"
echo "plain report" | cmp -s - "$aux/out/report.md" && ok "keeps that output as its report" || bad "keeps that output as its report"
[ "$(tail -1 "$aux/runs.tsv" | cut -f7)" = missing ] && ok "and records its tokens as missing" || bad "and records its tokens as missing"

# A review whose worktree cannot be read before or after it does not pass, even
# if git printed the right commit before it failed (#587).
mkdir "$aux/git"
printf '%s\n' '#!/bin/sh' 'case " $* " in *" rev-parse HEAD "*) if [ "$GIT_FAILS" = before ] || [ -e "$AGENT_RAN" ]; then "$REAL_GIT" "$@"; exit 42; fi ;; esac' \
  'exec "$REAL_GIT" "$@"' > "$aux/git/git"; chmod +x "$aux/git/git"
RG=(REAL_GIT="$(command -v git)" PATH="$aux/git:$aux/bin:$PATH" AGENT_RAN="$aux/agent" scripts/run-agent.sh agy dummy review "$aux/wt" "$aux/prompt" "$aux/out")
fresh
expect 42 "a worktree that cannot be read before the review stops the run" env GIT_FAILS=before "${RG[@]}"
[ ! -e "$aux/agent" ] && ok "and no agent starts" || bad "and no agent starts"
fresh
expect 3 "a worktree that cannot be read after the review fails the run" env GIT_FAILS=after "${RG[@]}"
[ -e "$aux/agent" ] && ok "after the agent ran" || bad "after the agent ran"

fresh
expect 1 "an agent that fails with no output" env DUMMY_SILENT=1 "${RA[@]}"
[ ! -e "$aux/out/report.md" ] && ok "leaves no report from an earlier run" || bad "leaves no report from an earlier run"
n=6
for j in '{"error":"x","usage":{"total_tokens":7}}' '{"response":{"a":1},"usage":{"total_tokens":8}}' '{"response":42,"usage":{"total_tokens":9}}'; do
  fresh; n=$((n + 1)); rows=$(wc -l < "$aux/runs.tsv")
  expect 0 "an agent with JSON output and no text response" env DUMMY_JSON="$j" "${RA[@]}"
  printf '%s\n' "$j" | cmp -s - "$aux/out/report.md" && ok "keeps that output as its report" || bad "keeps that output as its report"
  [ "$(wc -l < "$aux/runs.tsv")" -eq $((rows + 1)) ] && [ "$(tail -1 "$aux/runs.tsv" | cut -f7)" = $n ] && ok "and records its tokens once" || bad "and records its tokens once"
done
for j in '[{"response":"r","usage":{"total_tokens":5}}]' '{"response":"r","usage":{"total_tokens":5}} {"response":"s"}' '{"response":"r","usage":{"total_tokens":5}} tail'; do
  fresh
  expect 0 "an agent whose output is not one JSON object" env DUMMY_JSON="$j" "${RA[@]}"
  printf '%s\n' "$j" | cmp -s - "$aux/out/report.md" && ok "keeps that output as its report" || bad "keeps that output as its report"
  [ "$(tail -1 "$aux/runs.tsv" | cut -f7)" = missing ] && ok "and records its tokens as missing" || bad "and records its tokens as missing"
done
fresh
expect 0 "an agent whose usage is not an object" env DUMMY_JSON='{"response":"a\u0000\\b\n\n","usage":3}' "${RA[@]}"
printf 'a\0\\b\n\n' | cmp -s - "$aux/out/report.md" && ok "its report is the response, byte for byte" || bad "its report is the response, byte for byte"
for j in '1.0 1' '1E+3 1000' '10000000000000000 10000000000000000' '"12" 12' '"1\u00002" missing' '"12\n\n" missing' '1.5 missing' '-1 missing'; do
  fresh
  expect 0 "an agent whose tokens are ${j% *}" env DUMMY_JSON='{"response":"r","usage":{"total_tokens":'"${j% *}}}" "${RA[@]}"
  [ "$(tail -1 "$aux/runs.tsv" | cut -f7)" = "${j##* }" ] && ok "records ${j##* }" || bad "records ${j##* }"
done
fresh
expect 4 "an agent whose response is empty" env DUMMY_JSON='{"response":"","usage":{"total_tokens":7}}' "${RA[@]}"
[ "$(tail -1 "$aux/runs.tsv" | cut -f7)" = 7 ] && ok "its tokens are still recorded" || bad "its tokens are still recorded"
# A jq that fails after writing a part of the response.
mkdir "$aux/jq"
printf '%s\n' '#!/bin/sh' '[ "$1" = -js ] || exec "$REAL_JQ" "$@"' 'printf part; exit 2' > "$aux/jq/jq"; chmod +x "$aux/jq/jq"
fresh
expect 4 "a report that can be written only in part fails the run" env REAL_JQ="$(command -v jq)" PATH="$aux/jq:$aux/bin:$PATH" scripts/run-agent.sh agy dummy review "$aux/wt" "$aux/prompt" "$aux/out"
[ ! -e "$aux/out/report.md" ] && ok "and the part is removed" || bad "and the part is removed"

# No earlier run's output passes for this run's, and a report that cannot
# be written fails the run (4) even when the agent succeeded.
ob="$aux/out-b"
RB=(env "PATH=$aux/bin:$PATH" scripts/run-agent.sh agy dummy review "$aux/wt" "$aux/prompt" "$ob")
for f in report.md agy.json log.txt; do
  fresh; rm -rf "$ob"; mkdir -p "$ob/$f/x"; rows=$(wc -l < "$aux/runs.tsv")
  expect 4 "an earlier $f that cannot be removed stops the run" "${RB[@]}"
  [ ! -e "$aux/agent" ] && [ "$(wc -l < "$aux/runs.tsv")" -eq "$rows" ] && ok "and the agent does not run" || bad "and the agent does not run"
done
fresh; rm -rf "$ob"
expect 0 "a run after one with tokens" "${RB[@]}"
fresh
expect 0 "then a run whose tokens are not a number" env DUMMY_JSON='{"response":"r","usage":{"total_tokens":"many"}}' "${RB[@]}"
[ "$(tail -1 "$aux/runs.tsv" | cut -f7)" = missing ] && ok "records them as missing, not the earlier run's" || bad "records them as missing, not the earlier run's"
fresh
expect 0 "a run whose cost record cannot be written" env CHIDOLI_RUN_LOG="$aux/prompt/runs.tsv" "${RB[@]}"
printf 'dummy report caf\303\251 \342\200\224\n' | cmp -s - "$ob/report.md" && ok "still writes its report" || bad "still writes its report"
fresh; rm -rf "$ob"
expect 4 "an agent that succeeds with no output" env DUMMY_EMPTY=1 "${RB[@]}"
[ ! -e "$ob/report.md" ] && ok "leaves no report" || bad "leaves no report"
for d in "" DUMMY_RAW=1 'DUMMY_JSON={"error":"x"}'; do
  fresh; rm -rf "$ob"; rows=$(wc -l < "$aux/runs.tsv")
  expect 4 "a report that cannot be written fails the run (${d:-JSON})" env $d DUMMY_BLOCK="$ob/report.md/x" "${RB[@]}"
  [ "$(wc -l < "$aux/runs.tsv")" -eq $((rows + 1)) ] && [ "$(tail -1 "$aux/runs.tsv" | cut -f6)" = 4 ] && ok "and is recorded with status 4" || bad "and is recorded with status 4"
done
[ "$(tail -3 "$aux/runs.tsv" | head -1 | cut -f7)" = 42 ] && ok "its tokens are still recorded" || bad "its tokens are still recorded"
fresh; rm -rf "$ob"
expect 7 "an agent's own failure is kept when no report is written" env DUMMY_STATUS=7 DUMMY_BLOCK="$ob/report.md/x" "${RB[@]}"
rm -rf "$ob"

fresh
expect 124 "run-agent.sh stops an agent at its time limit" env DUMMY_SLEEP=30 DUMMY_TRAP=1 CHIDOLI_AGENT_LIMIT_SEC=2 "${RA[@]}"
gone_now "$aux/agent" "the timed-out agent is gone when run-agent.sh returns"
gone_now "$aux/child" "and its child"
[ "$(tail -1 "$aux/runs.tsv" | cut -f6)" = 124 ] && ok "the timed-out run is in the cost record (124)" || bad "the timed-out run is in the cost record"

fresh
expect 1 "under hold, the agent's time limit is reported (124 as 1)" $L hold "$t3" 60 -- env DUMMY_SLEEP=300 DUMMY_TRAP=1 CHIDOLI_AGENT_LIMIT_SEC=2 "${RA[@]}"
gone_now "$aux/agent" "that agent is gone when hold returns"
gone_now "$aux/child" "and its child"

fresh
expect 124 "hold's time limit stops run-agent.sh" $L hold "$t3" 3 -- env DUMMY_SLEEP=300 DUMMY_TRAP=1 "${RA[@]}"
gone_now "$aux/agent" "a TERM-proof agent is gone when hold returns at its limit"
gone_now "$aux/child" "and its child"

fresh
rows=$(wc -l < "$aux/runs.tsv")
$L hold "$t3" 100 -- env DUMMY_SLEEP=300 DUMMY_TRAP=1 "${RA[@]}" >/dev/null 2>&1 &
hp=$!
waitfile "$aux/child" || bad "the agent started"
echo other > "$lock/token"
st=0; wait $hp || st=$?
[ "$st" -eq 125 ] && ok "a lost lock stops run-agent.sh (125)" || bad "a lost lock stops run-agent.sh (exit $st)"
echo "$t3" > "$lock/token"
gone_now "$aux/agent" "the agent is gone when hold returns after losing the lock"
gone_now "$aux/child" "and its child"
[ "$(wc -l < "$aux/runs.tsv")" -eq $((rows + 1)) ] && [ "$(tail -1 "$aux/runs.tsv" | cut -f6)" = 143 ] && ok "the cancelled run adds one cost record (143)" || bad "the cancelled run adds one cost record"

fresh
$L hold "$t3" 100 -- env DUMMY_SLEEP=300 DUMMY_TRAP=1 "${RA[@]}" >/dev/null 2>&1 &
hp=$!
waitfile "$aux/child" || bad "the agent started"
kill -9 $hp      # not reaped until the checks are done
gone "$aux/agent" "the agent is gone after hold is killed outright"
gone "$aux/child" "and its child"
wait $hp 2>/dev/null || true

fresh
env DUMMY_SLEEP=300 DUMMY_TRAP=1 "${RA[@]}" >/dev/null 2>&1 &
ap=$!
waitfile "$aux/child" || bad "the agent started"
kill -9 $ap      # not reaped until the checks are done
gone "$aux/agent" "the agent is gone after run-agent.sh is killed outright"
gone "$aux/child" "and its child"
wait $ap 2>/dev/null || true

# The agent exits a moment after run-agent.sh is killed, leaving a child.
fresh
env DUMMY_SLEEP=300 DUMMY_EXIT_AFTER=1 "${RA[@]}" >/dev/null 2>&1 &
ap=$!
waitfile "$aux/child" || bad "the agent started"
kill -9 $ap
gone "$aux/child" "a child left by an agent exiting after run-agent.sh died is gone"
wait $ap 2>/dev/null || true

# A child in a process group of its own, left behind as an orphan.
fresh
expect 0 "an agent leaving a child in its own group ends normally" env DUMMY_SLEEP=300 DUMMY_SETSID=1 DUMMY_EXIT_AFTER=1 "${RA[@]}"
gone_now "$aux/child" "the orphaned child in its own group is gone when run-agent.sh returns"
fresh
$L hold "$t3" 100 -- env DUMMY_SLEEP=300 DUMMY_SETSID=1 DUMMY_TRAP=1 "${RA[@]}" >/dev/null 2>&1 &
hp=$!
waitfile "$aux/child" || bad "the agent started"
echo other > "$lock/token"
st=0; wait $hp || st=$?
echo "$t3" > "$lock/token"
[ "$st" -eq 125 ] && ok "a lost lock stops an agent with a child in its own group" || bad "a lost lock stops an agent with a child in its own group (exit $st)"
gone_now "$aux/agent" "that agent is gone when hold returns"
gone_now "$aux/child" "and so is its child in its own group"

fresh
expect 0 "an agent whose orphaned helper starts a child in its own group ends" env DUMMY_DOUBLE=1 DUMMY_EXIT_AFTER=2 "${RA[@]}"
gone_now "$aux/child" "that child is gone when run-agent.sh returns"

# Relative paths, taken from the current directory.
rows=$(wc -l < "$aux/runs.tsv")
expect 0 "relative paths work" env PATH="$aux/bin:$PATH" CHIDOLI_RUN_LOG=.git/aux/runs.tsv scripts/run-agent.sh agy dummy review .git/aux/wt .git/aux/prompt .git/aux/out-rel
[ "$(wc -l < "$aux/runs.tsv")" -eq $((rows + 1)) ] && ok "and the cost record is written where given" || bad "and the cost record is written where given"
[ -z "$(git -C "$aux/wt" status --porcelain)" ] && ok "and the worktree stays clean" || bad "and the worktree stays clean"

# The agent's own failure is kept, even close to the time limit.
fresh
expect 7 "a failing agent's status is kept" env DUMMY_EXIT_AFTER=0 DUMMY_STATUS=7 CHIDOLI_AGENT_LIMIT_SEC=1 "${RA[@]}"

# SIGINT reaches an agent started through hold (bash 3.2 left it ignored).
fresh
$L hold "$t3" 20 -- env DUMMY_SLEEP=300 "${RA[@]}" >/dev/null 2>&1 &
hp=$!
waitfile "$aux/child" || bad "the agent started"
kill -INT "$(cat "$aux/agent")"
st=0; wait $hp || st=$?
# (The agent's own status on SIGINT differs between shells; any but 0 and
# the time limit's 124 shows that the signal ended it.)
[ "$st" -ne 0 ] && [ "$st" -ne 124 ] && ok "SIGINT ends the agent" || bad "SIGINT ends the agent (exit $st)"
gone "$aux/child" "and its child is gone"
# SIGINT straight to a hold or a run-agent.sh started in the background
# (which a shell makes ignore SIGINT) still stops everything.
fresh
$L hold "$t3" 100 -- env DUMMY_SLEEP=300 "${RA[@]}" >/dev/null 2>&1 &
hp=$!
waitfile "$aux/child" || bad "the agent started"
kill -INT $hp
st=0; wait $hp || st=$?
[ "$st" -eq 129 ] && ok "SIGINT stops a background hold (129)" || bad "SIGINT stops a background hold (exit $st)"
gone_now "$aux/agent" "its agent is gone when hold returns"
gone_now "$aux/child" "and its child"
fresh
env DUMMY_SLEEP=300 "${RA[@]}" >/dev/null 2>&1 &
ap=$!
waitfile "$aux/child" || bad "the agent started"
kill -INT $ap
st=0; wait $ap || st=$?
[ "$st" -eq 130 ] && ok "SIGINT stops a background run-agent.sh (130)" || bad "SIGINT stops a background run-agent.sh (exit $st)"
gone_now "$aux/agent" "its agent is gone when run-agent.sh returns"
gone_now "$aux/child" "and its child"
$L release "$t3"

# --- The supervisor on its own ---
S="$(scripts/build-tool.sh) supervise"
expect 125 "the supervisor starts nothing for a caller that is gone" $S 1 0 1 -- touch "$tmp/ran"
[ -e "$tmp/ran" ] && bad "nothing started for a gone caller" || ok "nothing started for a gone caller"
rm -f "$tmp/pg"
expect 0 "the supervisor runs a short command" $S $$ 0 1 -- sh -c "echo \$\$ > $tmp/pg"
pg=$(cat "$tmp/pg")
kill -0 -- "-$pg" 2>/dev/null && bad "the command's process group is gone at the end (anchor included)" || ok "the command's process group is gone at the end (anchor included)"
# ps fails: the command's process group is still stopped.
mkdir -p "$aux/nops"
printf '#!/bin/sh\nexit 1\n' > "$aux/nops/ps"; chmod +x "$aux/nops/ps"
rm -f "$tmp/child"
expect 124 "with ps failing, the time limit still stops the command" env PATH="$aux/nops:$PATH" $S $$ 1 1 -- sh -c "sleep 300 & echo \$! > $tmp/child; wait"
gone_now "$tmp/child" "and its child"

# --- human-gate, with a stub gh that answers each API path from a file ---
hg="$tmp/hg"; mkdir -p "$hg/bin"
cat > "$hg/bin/gh" <<'STUB'
#!/usr/bin/env bash
# A path with a file <path>.2 has a second page, read only with
# --paginate; a file <path>.fail makes the read print its first page and
# then fail, as a failure on a later page would.
[ "$1" = api ] || exit 1
shift
pg=false; [ "$1" = --paginate ] && { pg=true; shift; }
[ "$2" = --jq ] || exit 1
f="$HG_DATA/$(printf '%s' "$1" | tr / _)"
[ -f "$f" ] || exit 1
jq -r "$3" < "$f" || exit 1
[ -f "$f.fail" ] && exit 1
if [ -f "$f.2" ] && $pg; then jq -r "$3" < "$f.2" || exit 1; fi
exit 0
STUB
chmod +x "$hg/bin/gh"
sha=0123456789abcdef0123456789abcdef01234567
old=89abcdef0123456789abcdef0123456789abcdef
lab() { printf '{"event":"%s","actor":{"login":"%s"},"label":{"name":"%s"}}' "$1" "$2" "${3:-needs-human}"; }
rev() { printf '{"state":"%s","user":{"login":"%s"},"commit_id":"%s"}' "$1" "$2" "$3"; }
# gate <want> <name> <head ref> <needs-human> <events> <reviews> [VAR=value...]
# The live pull request and every pull request of the repository, unless a
# case sets $live or $twins.
live='{"state":"open","base":{"ref":"main"},"head":{"sha":"'$sha'"},"labels":[]}'
twins='{"number":7,"state":"open","head":{"sha":"'$sha'"}}'
gate() {
  local want="$1" name="$2" ref="$3" nh="$4"
  printf '[%s]' "$5" > "$hg/repos_o_r_issues_7_events"
  printf '[%s]' "$6" > "$hg/repos_o_r_pulls_7_reviews"
  printf '%s' "$live" > "$hg/repos_o_r_pulls_7"
  printf '[%s]' "$twins" > "$hg/repos_o_r_pulls?state=all&per_page=100"
  shift 6
  expect "$want" "human-gate: $name" env PATH="$hg/bin:$PATH" HG_DATA="$hg" REPO=o/r PR=7 OWNER=own \
    DEFAULT_BRANCH=main HEAD_REF="$ref" HEAD_SHA=$sha NEEDS_HUMAN="$nh" "$@" scripts/human-gate.sh
}
gate 0 "never labeled" impl/x false "" ""
gate 1 "labeled needs-human" impl/x true "$(lab labeled app)" ""
gate 1 "labeled needs-human in the event, no label history" impl/x true "" ""
gate 0 "removed by the maintainer" impl/x false "$(lab labeled app),$(lab unlabeled own)" ""
gate 1 "removed by the App" impl/x false "$(lab labeled app),$(lab unlabeled app)" ""
gate 1 "removed by someone else" impl/x false "$(lab labeled app),$(lab unlabeled other)" ""
gate 0 "another label removed by the App" impl/x false "$(lab labeled app),$(lab unlabeled own),$(lab unlabeled app ready-for-human)" ""
gate 1 "put back after the maintainer's removal" impl/x false "$(lab labeled app),$(lab unlabeled own),$(lab labeled app),$(lab unlabeled app)" ""
gate 1 "human/ without a review" human/x false "$(lab labeled app),$(lab unlabeled own)" ""
gate 0 "human/ approved at its head" human/x false "$(lab labeled app),$(lab unlabeled own)" "$(rev APPROVED own $sha)"
gate 0 "human/ approved, then a comment" human/x false "" "$(rev APPROVED own $sha),$(rev COMMENTED own $old)"
# The App's review with a comment only, which reruns the check of review
# events (docs/workflow.md, "A stale human-gate run"), decides nothing.
gate 0 "human/ approved, then the App's comment" human/x false "$(lab labeled app),$(lab unlabeled own)" "$(rev APPROVED own $sha),$(rev COMMENTED app $sha)"
gate 1 "human/ only the App's comment" human/x false "$(lab labeled app),$(lab unlabeled own)" "$(rev COMMENTED app $sha)"
gate 1 "human/ the App's comment while labeled" human/x true "$(lab labeled app)" "$(rev APPROVED own $sha),$(rev COMMENTED app $sha)"
gate 1 "human/ the App's comment after its own removal" human/x false "$(lab labeled app),$(lab unlabeled app)" "$(rev APPROVED own $sha),$(rev COMMENTED app $sha)"
gate 1 "human/ the App's comment on a head approved earlier" human/x false "$(lab labeled app),$(lab unlabeled own)" "$(rev APPROVED own $old),$(rev COMMENTED app $sha)"
gate 1 "human/ approved by the App" human/x false "$(lab labeled app),$(lab unlabeled own)" "$(rev APPROVED app $sha)"
gate 1 "human/ approved at an older commit" human/x false "" "$(rev APPROVED own $old)"
gate 1 "human/ approved, then changes requested" human/x false "" "$(rev APPROVED own $sha),$(rev CHANGES_REQUESTED own $sha)"
gate 1 "human/ approval dismissed" human/x false "" "$(rev APPROVED own $sha),$(rev DISMISSED own $sha)"
gate 1 "human/ approved by someone else" human/x false "" "$(rev APPROVED other $sha)"
gate 1 "human/ approved, needs-human removed by the App" human/x false "$(lab labeled app),$(lab unlabeled app)" "$(rev APPROVED own $sha)"
gate 2 "no owner" impl/x false "" "" OWNER=
gate 2 "an owner that is not a login" impl/x false "" "" 'OWNER=a"b'
gate 2 "a head that is not a commit" impl/x false "" "" HEAD_SHA=abc
gate 2 "no repository" impl/x false "" "" REPO=
gate 2 "a repository that is not owner/name" impl/x false "" "" 'REPO=o/r;x'
gate 2 "no pull request number" impl/x false "" "" PR=
gate 2 "a pull request number that is not a number" impl/x false "" "" PR=07
gate 2 "no default branch" impl/x false "" "" DEFAULT_BRANCH=
gate 2 "no head branch" "" false "" ""
gate 2 "needs-human neither true nor false" impl/x yes "" ""
live='{"state":"open","base":{"ref":"main"},"head":{"sha":"'$old'"},"labels":[]}'
gate 1 "the head moved since the event" impl/x false "" ""
live='{"state":"open","base":{"ref":"main"},"head":{"sha":"'$sha'"},"labels":[{"name":"needs-human"}]}'
gate 1 "labeled needs-human now, not in the event" impl/x false "" ""
live='{"state":"closed","base":{"ref":"main"},"head":{"sha":"'$sha'"},"labels":[]}'
gate 1 "closed" impl/x false "" ""
live='{"state":"open","base":{"ref":"impl/evil"},"head":{"sha":"'$sha'"},"labels":[]}'
gate 1 "a base other than the default branch" impl/x false "" ""
live='{"state":"open","base":{"ref":"main"},"head":{"sha":"'$sha'"},"labels":[]}'
twins='{"number":7,"head":{"sha":"'$sha'"}},{"number":8,"head":{"sha":"'$sha'"}}'
gate 1 "another pull request with the same head" impl/x false "" ""
twins='{"number":7,"head":{"sha":"'$sha'"}},{"number":8,"state":"closed","head":{"sha":"'$sha'"}}'
gate 1 "a closed pull request with the same head" impl/x false "" ""
twins='{"number":8,"state":"closed","merged_at":null,"head":{"sha":"'$sha'"}},{"number":7,"head":{"sha":"'$sha'"}}'
gate 1 "a closed, unmerged pull request with the same head, listed first" impl/x false "" ""
twins='{"number":7,"head":{"sha":"'$sha'"}},{"number":9,"state":"closed","merged_at":"2026-01-01T00:00:00Z","head":{"sha":"'$sha'"}}'
gate 1 "a merged pull request with the same head" impl/x false "" ""
twins='{"number":7,"head":{"sha":"'$sha'"}},{"number":8,"head":{"sha":"'$old'"}}'
gate 0 "a pull request that only contains the commit" impl/x false "" ""
twins='{"number":8,"state":"closed","head":{"sha":"'$old'"}},{"number":7,"head":{"sha":"'$sha'"}},{"number":9,"state":"closed","head":{"sha":"'$old'"}}'
gate 0 "closed pull requests with other heads" impl/x false "" ""
twins='{"number":8,"state":"closed","head":{"sha":"'$sha'"}}'
gate 1 "the pull request itself not listed" impl/x false "" ""
twins='{"number":8,"head":{"sha":"'$old'"}}'
gate 1 "no pull request with the head" impl/x false "" ""
twins='{"number":7,"head":{"sha":"'$sha'"}}'
printf '[%s]' '{"number":8,"state":"closed","head":{"sha":"'$sha'"}}' > "$hg/repos_o_r_pulls?state=all&per_page=100.2"
gate 1 "a twin on the second page" impl/x false "" ""
rm -f "$hg/repos_o_r_pulls?state=all&per_page=100.2"
: > "$hg/repos_o_r_pulls?state=all&per_page=100.fail"
gate 1 "a listing that fails after its first page" impl/x false "" ""
rm -f "$hg/repos_o_r_pulls?state=all&per_page=100.fail"
twins='{"number":7,"state":"open","head":{"sha":"'$sha'"}}'
# The workflows run the checks from the default branch, not the pull request.
grep -q 'ref: ${{ github.event.repository.default_branch }}' "$src/../.github/workflows/human-gate.yml" &&
  ok "human-gate runs its script from the default branch" || bad "human-gate runs its script from the default branch"
grep -q 'git show "origin/$DEFAULT_BRANCH:scripts/check-paths.sh"' "$src/../.github/workflows/ci.yml" &&
  ok "the paths job runs check-paths.sh from the default branch" || bad "the paths job runs check-paths.sh from the default branch"
grep -q 'github.head_ref }}"' "$src/../.github/workflows/ci.yml" &&
  bad "no branch name is pasted into a shell" || ok "no branch name is pasted into a shell"
rm -f "$hg/repos_o_r_pulls?state=all&per_page=100"
expect 1 "human-gate: pull requests that cannot be listed" env PATH="$hg/bin:$PATH" HG_DATA="$hg" REPO=o/r PR=7 OWNER=own \
  DEFAULT_BRANCH=main HEAD_REF=impl/x HEAD_SHA=$sha NEEDS_HUMAN=false scripts/human-gate.sh
printf '[%s]' "$twins" > "$hg/repos_o_r_pulls?state=all&per_page=100"
rm -f "$hg/repos_o_r_issues_7_events"
expect 1 "human-gate: events that cannot be read" env PATH="$hg/bin:$PATH" HG_DATA="$hg" REPO=o/r PR=7 OWNER=own \
  DEFAULT_BRANCH=main HEAD_REF=impl/x HEAD_SHA=$sha NEEDS_HUMAN=false scripts/human-gate.sh

# --- Inbox ---
q=inbox/questions; c=inbox/change-requests
file() { printf '# t\n\n- From: x\n%s\n\n## Answer\n' "$2" > "$1"; git add -A; }
# scripts/wait-merge.sh, with a stub gh that plays back one pull request
# per read, as JSON, and applies the script's own --jq filter to it.
mkdir -p "$tmp/bin"
cat > "$tmp/bin/gh" <<'STUB'
#!/usr/bin/env bash
case "$1 $2" in
  "pr view") echo "view ${GH_TOKEN:-none} ${GITHUB_TOKEN:-none}" >> "$GH_READS"
    n=$(cat "$GH_STATES.n" 2>/dev/null || echo 1)
    echo $((n + 1)) > "$GH_STATES.n"
    json=$(sed -n "${n}p" "$GH_STATES"); [ -n "$json" ] || exit 1
    while [ $# -gt 0 ]; do [ "$1" = --jq ] && { q="$2"; shift; }; shift; done
    printf '%s' "$json" | jq -r "$q" ;;
  "auth env") echo "$GH_HOST ${GH_REPO:-none} $(ls -A "$GH_CONFIG_DIR" | wc -l | tr -d ' ')" > "$GH_LOG" ;;
  "pr update-branch") [ -z "${GH_FAIL_UPDATE:-}" ] || exit 1
    echo "update $3 ${GH_TOKEN:-none} ${GITHUB_TOKEN:-none}" >> "$GH_LOG" ;;
  "api repos/"*) # A comment, after the file it came from has changed.
    [ -z "${BODY_FILE:-}" ] || echo changed > "$BODY_FILE"
    echo "$2 ${GH_TOKEN:-none} ${GITHUB_TOKEN:-none} $4" > "$GH_LOG"; cat "${3#--field=body=@}" >> "$GH_LOG" ;;
  "pr create") printf '%s|' "$@" > "$GH_LOG"; cat >> "$GH_LOG" ;;
  *) exit 1 ;;
esac
STUB
printf '#!/bin/sh\n[ -z "$APP_FAIL" ] || exit 1\n[ -z "${APP_EMPTY:-}" ] || exit 0\n[ -z "$APP_CLOCK" ] || echo "$APP_CLOCK" > "$FAKE_NOW"\nprintf "%%s\\n" "${APP_OUT:-app-token}"\n' > scripts/app-token.sh
# A clock for the tests that must not depend on timing: with $FAKE_NOW set,
# date +%s prints the time in that file, for wait-merge and the lock alike.
printf '#!/bin/sh\nif [ -n "${FAKE_NOW:-}" ] && [ "$*" = +%%s ]; then cat "$FAKE_NOW"; else exec %s "$@"; fi\n' "$(command -v date)" > "$tmp/bin/date"
chmod +x "$tmp/bin/gh" "$tmp/bin/date" scripts/app-token.sh
W=scripts/wait-merge.sh
export GH_STATES="$tmp/states" GH_LOG="$tmp/gh.log" GH_READS="$tmp/reads" CHIDOLI_WAIT_SEC=0 APP_FAIL= APP_OUT= APP_CLOCK=
# pr <state> <merge state> <on|off> [<checks JSON>] [<base>] [<draft>]
#   [<labels JSON>]: one read.
pr() {
  printf '{"state":"%s","mergeStateStatus":"%s","autoMergeRequest":%s,"baseRefName":"%s","mergeCommit":%s,"statusCheckRollup":[%s],"isDraft":%s,"labels":[%s]}\n' \
    "$1" "$2" "$( [ "$3" = on ] && echo '{"mergeMethod":"SQUASH"}' || echo null)" "${5:-main}" \
    "$( [ "$1" = MERGED ] && echo '{"oid":"abc"}' || echo null)" "${4:-}" "${6:-false}" "${7:-}"
}
plays() { : > "$GH_STATES"; local l; for l in "$@"; do eval "pr $l" >> "$GH_STATES"; done; rm -f "$GH_STATES.n" "$GH_LOG" "$GH_READS"; }
run_w() { env PATH="$tmp/bin:$PATH" GITHUB_TOKEN=inherited GH_TOKEN=inherited $W "$@"; }
none() { [ -e "$GH_LOG" ] && bad "$1" || ok "$1"; }
wpass='{"__typename":"CheckRun","name":"go","conclusion":"SUCCESS"}'
tw=$($L acquire)
plays "OPEN BEHIND on" "OPEN BLOCKED on '$wpass'" "MERGED CLEAN on"
st=0; wo=$(run_w "$tw" 7 2>/dev/null) || st=$?
[ $st -eq 0 ] && [ "${wo##*$'\n'}" = "#7 merged as abc." ] && ok "wait-merge updates a branch behind main, then sees it merged" || bad "wait-merge updates a branch behind main, then sees it merged (exit $st)"
[ "$(cat "$GH_LOG" 2>/dev/null)" = "update 7 app-token none" ] && ok "the update runs once, as the App" || bad "the update runs once, as the App"
[ "$(sort -u "$GH_READS")" = "view none none" ] && [ "$(wc -l < "$GH_READS")" -eq 3 ] && ok "every read uses the maintainer's login" || bad "every read uses the maintainer's login"
plays "OPEN BLOCKED on" "MERGED CLEAN on"
expect 0 "wait-merge waits while checks run, with minutes 08" run_w "$tw" 7 08
none "no update when not behind"
plays "CLOSED CLEAN on"
expect 3 "wait-merge: closed without merging" run_w "$tw" 7
plays "OPEN CLEAN off"
expect 4 "wait-merge: auto-merge off" run_w "$tw" 7
plays "OPEN BEHIND on '' main true"
expect 4 "wait-merge: a draft" run_w "$tw" 7
none "no update of a draft"
plays "OPEN BEHIND on '' main false '{\"name\":\"needs-human\"}'"
expect 9 "wait-merge: labeled needs-human" run_w "$tw" 7
none "no update of a needs-human pull request"
plays "OPEN DIRTY on"
expect 5 "wait-merge: a conflict stops it" run_w "$tw" 7
for wc in '{"__typename":"CheckRun","name":"human-gate","conclusion":"FAILURE"}' \
  '{"__typename":"CheckRun","name":"go","conclusion":"STALE"}' \
  '{"__typename":"StatusContext","context":"ext","state":"ERROR"}' \
  '{"__typename":"StatusContext","context":"ext","state":"FAILURE"}'; do
  plays "OPEN BEHIND on '$wpass,$wc'"
  st=0; we=$(run_w "$tw" 7 2>&1 >/dev/null) || st=$?
  wn=$(printf '%s' "$wc" | jq -r '.name // .context')
  [ $st -eq 6 ] && [ "$we" = "#7: failed checks: $wn" ] && ok "wait-merge: a failed check stops it ($wc)" || bad "wait-merge: a failed check stops it ($wc; exit $st)"
  none "no update past a failed check"
done
# Of several runs of one job of GitHub Actions an older one does not count.
# job <workflow> <name> <second it started> <conclusion, or "" while it runs>
#   [<address>]: the later a job started, the lower its ids here.
job() { printf '{"__typename":"CheckRun","workflowName":"%s","name":"%s","startedAt":"2026-01-01T00:00:%sZ","conclusion":"%s","detailsUrl":"%s"}' "$1" "$2" "$3" "$4" "${5-https://github.com/o/r/actions/runs/$((199 - 10#$3))/job/$((199 - 10#$3))}"; }
hg="hg human-gate"
plays "OPEN BLOCKED on '$(job $hg 30 SUCCESS),$(job $hg 20 FAILURE),$(job $hg 10 FAILURE)'" "MERGED CLEAN on"
expect 0 "wait-merge: an older failure of a job that passed later" run_w "$tw" 7
wr=$(job $hg 10 "" | sed 's/"startedAt":"[^"]*",//; s/"conclusion":""/"conclusion":null/')
plays "OPEN BLOCKED on '$(job $hg 20 FAILURE),$wr'" "MERGED CLEAN on"
expect 0 "wait-merge: a failure of a job that waits to run again" run_w "$tw" 7
nostart() { job "$@" | sed 's/"startedAt":"[^"]*",//'; }
ext() { printf '{"__typename":"StatusContext","context":"ext","state":"%s","startedAt":"2026-01-01T00:00:%sZ"}' "$1" "$2"; }
wu=https://example.com/o/r/actions/runs/1/job/1
gh=https://github.com/o/r/actions/runs/1/job/
for wc in "a newer failure|$(job $hg 10 SUCCESS),$(job $hg 20 FAILURE)" \
  "started together|$(job $hg 20 FAILURE),$(job $hg 20 SUCCESS)" \
  "another workflow|$(job CI go 10 FAILURE),$(job nightly go 20 SUCCESS)" \
  "another job|$(job CI go 10 FAILURE),$(job CI paths 20 SUCCESS)" \
  "another site|$(job CI go 10 FAILURE $wu),$(job CI go 20 SUCCESS $wu)" \
  "no address|$(job CI go 10 FAILURE ""),$(job CI go 20 SUCCESS "")" \
  "no workflow name|$(job "" go 10 FAILURE),$(job "" go 20 SUCCESS)" \
  "no job name|$(job CI "" 10 FAILURE),$(job CI "" 20 SUCCESS)" \
  "not a job address|$(job CI go 10 FAILURE "${gh}1x"),$(job CI go 20 SUCCESS "${gh}2x")" \
  "no start|$(nostart CI go 10 FAILURE),$(job CI go 20 SUCCESS)" \
  "commit statuses|$(ext FAILURE 10),$(ext SUCCESS 20)"; do
  plays "OPEN BLOCKED on '${wc#*|}'"
  expect 6 "wait-merge: a failure that counts: ${wc%%|*}" run_w "$tw" 7
done
plays "OPEN BLOCKED on"
expect 7 "wait-merge: the time limit" run_w "$tw" 7 0
plays
expect 1 "wait-merge: a failed read" run_w "$tw" 7
plays "OPEN BEHIND on"
expect 125 "wait-merge: no update without the lock" run_w nope 7
none "nothing written without the lock"
[ -e "$GH_READS" ] && bad "nothing read without the lock" || ok "nothing read without the lock"
plays "OPEN BEHIND on '' release" "OPEN BLOCKED on '' release" "OPEN DIRTY on '' release"
for wa in 1 2 3; do expect 8 "wait-merge: a base other than main stops it at once ($wa)" run_w "$tw" 7; done
none "no update of a branch not based on main"
# A stub lock: each call takes the next status from $LOCK_PLAN (0 when it
# runs out), logs "<command> <status>", and runs the command after -- on 0.
cat > "$tmp/bin/lock" <<'STUB'
#!/usr/bin/env bash
n=$(cat "$LOCK_PLAN.n" 2>/dev/null || echo 1); echo $((n + 1)) > "$LOCK_PLAN.n"
st=$(sed -n "${n}p" "$LOCK_PLAN"); st=${st:-0}; echo "$1 $st" >> "$LOCK_LOG"
[ "$st" -eq 0 ] || exit "$st"
while [ $# -gt 0 ] && [ "$1" != -- ]; do shift; done
[ $# -eq 0 ] || { shift; exec "$@"; }
STUB
chmod +x "$tmp/bin/lock"
export LOCK_PLAN="$tmp/lockplan" LOCK_LOG="$tmp/locklog"
# locks <statuses...>: what the stub lock gives, one per call.
locks() { printf '%s\n' "$@" > "$LOCK_PLAN"; rm -f "$LOCK_PLAN.n" "$LOCK_LOG"; }
run_l() { env CHIDOLI_LOCK="$tmp/bin/lock" PATH="$tmp/bin:$PATH" $W x 7; }
plays "MERGED CLEAN on"; locks 122 0
expect 0 "wait-merge: a busy lock is tried again" run_l
plays "MERGED CLEAN on"; locks 122 122 122
expect 122 "wait-merge: a lock busy three times stops it" run_l
[ "$(wc -l < "$LOCK_LOG")" -eq 3 ] && [ ! -e "$GH_READS" ] && ok "three tries, and nothing read" || bad "three tries, and nothing read"
plays "MERGED CLEAN on"; locks 121
expect 121 "wait-merge: at the checkpoint before a read" run_l
[ -e "$GH_READS" ] && bad "nothing read at the checkpoint" || ok "nothing read at the checkpoint"
plays "OPEN BLOCKED on"; locks 0 121
expect 121 "wait-merge: the checkpoint stops the pause" run_l
plays "MERGED CLEAN on"; locks 123
expect 123 "wait-merge: past the budget before a read" run_l
[ -e "$GH_READS" ] && bad "nothing read past the budget" || ok "nothing read past the budget"
plays "OPEN BEHIND on"; locks 0 123
expect 123 "wait-merge: past the budget before an update" run_l
none "no update past the budget"
plays "OPEN BEHIND on" "MERGED CLEAN on"; locks 0 0 122
expect 0 "wait-merge: a busy lock on the update is tried again" run_l
[ "$(cat "$GH_LOG" 2>/dev/null)" = "update 7 app-token none" ] && ok "and the update runs once" || bad "and the update runs once"
printf '#!/bin/sh\nexit 1\n' > "$tmp/bin/sleep"; chmod +x "$tmp/bin/sleep"
plays "MERGED CLEAN on"; locks 122
expect 1 "wait-merge: a failed pause before a retry" run_l
plays "OPEN BLOCKED on" "MERGED CLEAN on"; locks
expect 1 "wait-merge: a failed pause" run_l
grep -q "^hold 0" "$LOCK_LOG" && ok "the pause ran through hold" || bad "the pause ran through hold"
rm -f "$tmp/bin/sleep" "$tmp/bin/lock"
unset LOCK_PLAN LOCK_LOG
plays "OPEN BEHIND on"
expect 1 "wait-merge: no App token" env APP_FAIL=1 PATH="$tmp/bin:$PATH" $W "$tw" 7
none "nothing written without an App token"
plays "OPEN BEHIND on"
expect 1 "wait-merge: a blank App token" env APP_OUT=' ' PATH="$tmp/bin:$PATH" $W "$tw" 7
none "nothing written with a blank App token"
plays "OPEN BEHIND on" "MERGED CLEAN on"
expect 1 "wait-merge: a failed update" env GH_FAIL_UPDATE=1 PATH="$tmp/bin:$PATH" $W "$tw" 7
# scripts/as-app.sh, with the same stubs. A write never falls back to the
# inherited (the maintainer's) login.
run_a() { env PATH="$tmp/bin:$PATH" GITHUB_TOKEN=inherited GH_TOKEN=inherited "$@"; }
A=scripts/as-app.sh
plays
expect 0 "as-app runs gh" run_a $A "$tw" -- gh pr update-branch 7
[ "$(cat "$GH_LOG" 2>/dev/null)" = "update 7 app-token none" ] && ok "as-app writes as the App only" || bad "as-app writes as the App only"
plays
expect 0 "as-app runs gh with another host and repository set" run_a env GH_HOST=other GH_REPO=other/x/y GH_CONFIG_DIR="$tmp/bin" $A "$tw" -- gh auth env
[ "$(cat "$GH_LOG" 2>/dev/null)" = "github.com none 0" ] && ok "gh sees neither them nor a stored login" || bad "gh sees neither them nor a stored login"
plays
expect 0 "as-app runs gh with --budget" run_a $A "$tw" --budget -- gh pr update-branch 7
for ac in "APP_FAIL=1" "APP_EMPTY=1" "APP_OUT= " "APP_OUT=null" "APP_OUT=two words"; do
  plays
  expect 120 "as-app: no usable App token ($ac)" run_a env "$ac" $A "$tw" -- gh pr update-branch 7
  none "nothing written without one ($ac)"
done
plays
expect 125 "as-app: no write without the lock" run_a $A nope -- gh pr update-branch 7
none "nothing written by as-app without the lock"
expect 125 "as-app: a lost lock is reported before a missing token" run_a env APP_FAIL=1 $A nope -- gh pr update-branch 7
aepoch=$(cat "$lock/epoch"); echo $(( $(date +%s) - 7300 )) > "$lock/epoch"
expect 121 "as-app --budget: nothing new at the checkpoint" run_a $A "$tw" --budget -- gh pr update-branch 7
none "nothing new written at the checkpoint"
expect 121 "as-app --budget: the checkpoint is reported before a missing token" run_a env APP_FAIL=1 $A "$tw" --budget -- gh pr update-branch 7
expect 0 "as-app: results are still saved at the checkpoint" run_a $A "$tw" -- gh pr update-branch 7
echo $(( $(date +%s) - 36100 )) > "$lock/epoch"
expect 0 "as-app: results are still saved past the budget" run_a $A "$tw" -- gh pr update-branch 7
echo "$aepoch" > "$lock/epoch"; rm -f "$lock/checkpoint"
mkdir "$tmp/bin120"; printf '#!/bin/sh\nexit 120\n' > "$tmp/bin120/gh"; chmod +x "$tmp/bin120/gh"
expect 1 "as-app: a command's own 120 is not a missing token" env PATH="$tmp/bin120:$PATH" $A "$tw" -- gh x
expect 2 "as-app: no command" run_a $A "$tw" -- gh
expect 2 "as-app: another command" run_a $A "$tw" -- rm -rf x
# Comments: a Tally: line only through `comment`, checked, and posted as it
# was when it was checked. scripts/tool/comment_test.go has the other cases.
atally="Tally: tier M, copilot: 2 comments; fixed 1, issue 1, won't fix 0"
printf 'Answers.\n%s\n' "$atally" > "$tmp/good"; printf '%s\n' "${atally/2 comments/3 comments}" > "$tmp/wrong"
cp "$tmp/good" "$tmp/good.was"
plays
expect 0 "as-app: comment posts a Tally: line" run_a env BODY_FILE="$tmp/good" $A "$tw" -- comment 7 "$tmp/good"
{ echo "repos/tkakkie/chidoli/issues/7/comments app-token none --jq=.html_url"; cat "$tmp/good.was"; } | cmp -s - "$GH_LOG" && ok "as the App, with the bytes it checked" || bad "as the App, with the bytes it checked"
cp "$tmp/good.was" "$tmp/good"
plays
expect 2 "as-app: comment refuses a wrong sum" run_a $A "$tw" -- comment 7 "$tmp/wrong"
expect 2 "as-app: a refused comment is reported before a missing token" run_a env APP_FAIL=1 $A "$tw" -- comment 7 "$tmp/wrong"
{ run_a $A "$tw" -- comment 7 "$tmp/wrong" 2>&1 || true; } | grep -q "3 findings but 2 answers" && ok "and says why" || bad "and says why"
expect 125 "as-app: a lost lock is reported before a refused comment" run_a $A nope -- comment 7 "$tmp/wrong"
expect 2 "as-app: comment needs a number" run_a $A "$tw" -- comment x "$tmp/good"
expect 2 "as-app: comment takes one file" run_a $A "$tw" -- comment 7 "$tmp/good" "$tmp/good"
expect 2 "as-app: comment refuses standard input" run_a $A "$tw" -- comment 7 - < "$tmp/good"
expect 2 "as-app: gh pr comment refuses a Tally: line" run_a $A "$tw" -- gh pr comment 7 --body-file "$tmp/good"
expect 2 "as-app: gh api refuses a Tally: line" run_a $A "$tw" -- gh api repos/tkakkie/chidoli/issues/7/comments -F "body=@$tmp/good"
expect 2 "as-app: gh api refuses a comment from standard input" run_a $A "$tw" -- gh api repos/tkakkie/chidoli/issues/7/comments --input - < "$tmp/good"
none "nothing posted by a refused comment"
expect 120 "as-app: no comment without an App token" run_a env APP_FAIL=1 $A "$tw" -- comment 7 "$tmp/good"
none "nothing posted without an App token"
expect 0 "as-app: another write runs" run_a $A "$tw" -- gh pr create --title $'two\nlines' --body '' --body-file - < "$tmp/good"
{ printf '%s|' pr create --title $'two\nlines' --body '' --body-file -; cat "$tmp/good"; } | cmp -s - "$GH_LOG" && ok "as-app: another write keeps its arguments and its input" || bad "as-app: another write keeps its arguments and its input"
# A stub git logs a push and the credentials its options give.
cat > "$tmp/bin/git" <<'STUB'
#!/usr/bin/env bash
case " $* " in
  *" push "*)
    n=1; for a in "$@"; do [ "$a" = push ] && break; n=$((n + 1)); done
    echo "${*:$n}" > "$GIT_LOG"
    printf 'protocol=https\nhost=github.com\n\n' | "$REAL_GIT" "${@:1:$((n - 1))}" credential fill | grep -E '^(username|password)=' >> "$GIT_LOG"
    # With $PUSH_TO, really push there, with the same options.
    if [ -n "${PUSH_TO:-}" ]; then
      args=("$@"); args[$(($# - 2))]="$PUSH_TO"
      GIT_ALLOW_PROTOCOL=file exec "$REAL_GIT" "${args[@]}"
    fi
    "$REAL_GIT" "${@:1:$((n - 1))}" config --get-urlmatch http.extraHeader https://github.com/ >> "$GIT_LOG" ;;
  *) exec "$REAL_GIT" "$@" ;;
esac
STUB
chmod +x "$tmp/bin/git"
export REAL_GIT GIT_LOG="$tmp/git.log"; REAL_GIT=$(command -v git)
expect 0 "as-app pushes a branch" run_a $A "$tw" -- push spec/x
apush="push --no-verify --no-follow-tags --recurse-submodules=no https://github.com/tkakkie/chidoli.git refs/heads/spec/x:refs/heads/spec/x
username=x-access-token
password=app-token"
[ "$(cat "$GIT_LOG")" = "$apush" ] && ok "the push uses the App's token and no force" || bad "the push uses the App's token and no force"
# The maintainer's credentials in every place git looks.
mkdir -p "$tmp/home"
printf 'machine github.com login maint password maint\n' > "$tmp/home/.netrc"
printf '[credential]\n\thelper = "!echo username=maint; echo password=maint; :"\n[http]\n\textraHeader = "Authorization: maint"\n[url "ssh://git@github.com/"]\n\tpushInsteadOf = https://github.com/\n' > "$tmp/home/.gitconfig"
git remote add origin ssh://git@github.com/tkakkie/chidoli.git
git config http.extraHeader "Authorization: maint"
rm -f "$GIT_LOG"
expect 0 "as-app pushes with the maintainer's credentials around" run_a env HOME="$tmp/home" $A "$tw" -- push spec/x
[ "$(cat "$GIT_LOG")" = "$apush" ] && ok "the push sees none of them" || bad "the push sees none of them"
git config --unset http.extraHeader
git config url.ssh://git@github.com/.insteadOf https://github.com/
rm -f "$GIT_LOG"
expect 1 "as-app: no push with a rewritten address" run_a $A "$tw" -- push spec/x
expect 1 "as-app: no push with a rewritten address that GIT_CONFIG hides" run_a env GIT_CONFIG=/dev/null $A "$tw" -- push spec/x
[ -e "$GIT_LOG" ] && bad "nothing was pushed to it" || ok "nothing was pushed to it"
git config --remove-section url.ssh://git@github.com/; git remote remove origin
git config remote.https://github.com/tkakkie/chidoli.git.pushurl https://example.com/x.git; rm -f "$GIT_LOG"
expect 1 "as-app: no push when a remote is named like the address" run_a $A "$tw" -- push spec/x
[ -e "$GIT_LOG" ] && bad "nothing was pushed to that remote" || ok "nothing was pushed to that remote"
git config --remove-section remote.https://github.com/tkakkie/chidoli.git
# A real push, to a local repository, from one whose configuration also asks
# for the tags and the submodules: only the branch arrives.
(
  mkdir "$tmp/only"; cd "$tmp/only"
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
  git init -q --bare to.git; git init -q --bare sub.git; git init -q work; cd work
  git commit -q --allow-empty -m base    # git looks for submodules after the first commit
  git init -q sub; git -C sub commit -q --allow-empty -m one
  git -C sub branch -M main; git -C sub remote add origin "$tmp/only/sub.git"; git -C sub push -q -u origin main
  git -C sub commit -q --allow-empty -m two
  printf '[submodule "sub"]\n\tpath = sub\n\turl = %s\n' "$tmp/only/sub.git" > .gitmodules
  git -c advice.addEmbeddedRepo=false add .gitmodules sub; git config submodule.sub.url "$tmp/only/sub.git"
  git commit -q -m x; git branch -f spec/x; git tag -a -m v v1
  git config push.followTags true; git config push.recurseSubmodules on-demand; git config submodule.recurse true
  cp -R "$tmp/scripts" "$tmp/go.mod" .; printf 'scripts\ngo.mod\n' > .git/info/exclude
  ln -s "$lock" .git/chidoli-orchestrate.lock
) > /dev/null 2>&1
subhead() { git -C "$tmp/only/sub.git" rev-parse main; }
osub=$(subhead)
only() { ( cd "$tmp/only/work"; env PUSH_TO="$tmp/only/to.git" PATH="$tmp/bin:$PATH" $A "$tw" -- push spec/x ); }
expect 0 "as-app: a real push from a repository that asks for more" only
[ "$(git -C "$tmp/only/to.git" for-each-ref --format='%(refname)')" = refs/heads/spec/x ] && ok "only the branch arrives, no tag" || bad "only the branch arrives, no tag"
[ "$(subhead)" = "$osub" ] && ok "no submodule is pushed" || bad "no submodule is pushed"
# The same configuration does push both when nothing forbids it.
( cd "$tmp/only/work"; git push -q "$tmp/only/to.git" refs/heads/spec/x:refs/heads/plain ) > /dev/null 2>&1 || true
[ "$(git -C "$tmp/only/to.git" for-each-ref refs/tags | wc -l)" -eq 1 ] && [ "$(subhead)" != "$osub" ] && ok "a plain push would have sent both" || bad "a plain push would have sent both"
rm -f "$GIT_LOG"
for ab in main -f +spec/x a:main "a b"; do expect 2 "as-app: push refuses '$ab'" run_a $A "$tw" -- push "$ab"; done
expect 120 "as-app: no push without an App token" run_a env APP_FAIL=1 $A "$tw" -- push spec/x
[ -e "$GIT_LOG" ] && bad "nothing was pushed" || ok "nothing was pushed"
rm -f "$tmp/bin/git"; unset REAL_GIT GIT_LOG
# No update starts once the time or the budget has run out, checked by the
# real lock under the guard just before the write; the clock is fake.
plays "OPEN BEHIND on" "MERGED CLEAN on"
expect 7 "wait-merge: behind, with 0 minutes" run_w "$tw" 7 0
none "no update with 0 minutes"
wclock() { echo 1000000 > "$tmp/now"; env FAKE_NOW="$tmp/now" PATH="$tmp/bin:$PATH" "$@"; }
plays "OPEN BEHIND on" "MERGED CLEAN on"
expect 7 "wait-merge: the time runs out while the App token is made" wclock env APP_CLOCK=1000060 $W "$tw" 7 1
none "no update once the time ran out during the App token"
# A lock busy on the first try of the update, while the time runs out.
printf '#!/usr/bin/env bash\nif [ "$1" = run ] && [ -e "$BUSY_ONCE" ]; then cat "$BUSY_ONCE" > "$FAKE_NOW"; rm -f "$BUSY_ONCE"; exit 122; fi\nexec "$REAL_LOCK" "$@"\n' > "$tmp/bin/busylock"
chmod +x "$tmp/bin/busylock"
plays "OPEN BEHIND on" "MERGED CLEAN on"; echo 1000060 > "$tmp/busy"
expect 7 "wait-merge: the time runs out while the busy lock is tried again" \
  wclock env CHIDOLI_LOCK="$tmp/bin/busylock" REAL_LOCK="$tmp/$L" BUSY_ONCE="$tmp/busy" $W "$tw" 7 1
[ -e "$tmp/busy" ] && bad "the busy lock was met" || ok "the busy lock was met"
none "no update once the time ran out during a retry"
wepoch=$(cat "$lock/epoch"); echo $(( 1000000 - 35990 )) > "$lock/epoch"
plays "OPEN BEHIND on" "MERGED CLEAN on"
expect 123 "wait-merge: the budget runs out just before the update" wclock env APP_CLOCK=1000010 $W "$tw" 7
none "no update once the budget ran out"
echo "$wepoch" > "$lock/epoch"
expect 2 "wait-merge: a pause that is not a number" env CHIDOLI_WAIT_SEC=x $W "$tw" 7
for wa in "seven" "0" "7 1 x" "7 -1"; do
  expect 2 "wait-merge: usage ($wa)" $W "$tw" $wa
done
expect 2 "wait-merge: usage (empty token)" $W "" 7
$L release "$tw" >/dev/null 2>&1 || bad "wait-merge tests release the lock"
unset GH_STATES GH_LOG GH_READS CHIDOLI_WAIT_SEC APP_FAIL APP_OUT APP_CLOCK wepoch wpass wc we wo wn wa

I=scripts/check-inbox.sh
expect 0 "only .gitkeep and README: well formed" $I
expect 0 "only .gitkeep and README: freeze allowed" $I --freeze v0.0.1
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
file $q/0002-c.md $'- Version: v0.1.0\n- Status: open'
expect 1 "an earlier minor blocks a later major" $I --freeze v1.0.0
file $q/0002-c.md $'- Version: v0.0.0\n- Status: open'
expect 1 "an open question of an earlier version blocks" $I --freeze v0.0.1
for v in v00.0.1 v0.00.1 v0.0.01 v1.0 0.0.1 'v0.0.1 '; do
  file $q/0002-c.md "- Version: $v"$'\n- Status: open'
  expect 1 "version '$v' is refused" $I
done
expect 2 "a freeze version with a leading zero is refused" $I --freeze v00.0.1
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
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered\n  - Status: open'
expect 1 "an indented second status fails" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered\nstatus: open'
expect 1 "a bare second status fails" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered\n* Version : v0.0.0'
expect 1 "a second version in another form fails" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered\n- **Status**: open'
expect 1 "a bold second status fails" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered\n- _Version:_ v0.0.0'
expect 1 "an emphasized second version fails" $I
file $q/0002-c.md $'- Version: v0.0.99999999999999999999\n- Status: open'
expect 1 "a huge version still blocks its own freeze" $I --freeze v0.0.99999999999999999999
expect 0 "and not an earlier one" $I --freeze v0.0.9999999999999999999
expect 1 "but blocks a later one" $I --freeze v0.1.0
file $q/0002-c.md $'- Version: v0.0.1\r\n- Status: answered\r'
expect 1 "CR line ends fail" $I
printf '\xef\xbb\xbf- Version: v0.0.1\n- Status: answered\n' > $q/0002-c.md; git add -A
expect 1 "a byte order mark fails" $I
{ printf -- '- Version: v0.0.1\n- Status: answered\n'; head -c 70000 /dev/zero | tr '\0' x; printf '\n\0- Status: open\n'; } > $q/0002-c.md; git add -A
expect 1 "a NUL byte fails" $I --freeze v0.0.1
printf -- '- Version: v0.0.1\n- Status: answered\n\033[0m\n' > $q/0002-c.md; git add -A
expect 1 "a control byte fails" $I
printf -- '- Version: v0.0.1\n- Status: answered\n\tindented ~text~\n' > $q/0002-c.md; git add -A
expect 0 "tabs and printable ASCII pass" $I
file $q/0002-c.md $'- Version: v0.0.1\n- Status: answered'
expect 0 "fixed again" $I --freeze v0.0.1
file $c/0002-d.md $'- Version: v0.0.1\n- Status: answered'
expect 1 "answered is not a status for a change request" $I --freeze v0.0.1
rm $c/0002-d.md; git add -A
file $q/notes.txt 'hello'
expect 1 "a file not named NNNN-slug.md fails" $I --freeze v0.0.1
rm $q/notes.txt; git add -A
file $q/0003-Upper.md $'- Version: v0.0.1\n- Status: answered'
expect 1 "an upper-case name fails" $I
rm $q/0003-Upper.md; git add -A
mkdir $q/sub; file $q/sub/0003-e.md $'- Version: v0.0.1\n- Status: answered'
expect 1 "a file in a subfolder fails" $I
rm -r $q/sub; git add -A
file inbox/0003-e.md $'- Version: v0.0.1\n- Status: open'
expect 1 "a file directly in inbox/ fails" $I --freeze v0.0.1
rm inbox/0003-e.md
mkdir inbox/question; file inbox/question/0003-e.md $'- Version: v0.0.1\n- Status: open'
expect 1 "a file in a misspelled folder fails" $I --freeze v0.0.1
rm -r inbox/question; git add -A
ln -s 0001-a.md $q/0004-f.md; git add -A
expect 1 "a symbolic link fails" $I
rm $q/0004-f.md; ln -s missing.md $q/0004-f.md; git add -A
expect 1 "a dangling symbolic link fails" $I
rm $q/0004-f.md; rm $q/.gitkeep; ln -s 0001-a.md $q/.gitkeep; git add -A
expect 1 "a .gitkeep that is a link fails" $I
rm $q/.gitkeep; touch $q/.gitkeep; git add -A
printf 'x' > $q/0005-g.md
expect 1 "an untracked file is checked too" $I --freeze v0.0.1
rm $q/0005-g.md
touch $q/.DS_Store; echo .DS_Store > .gitignore
expect 0 "an ignored housekeeping file is not looked at" $I --freeze v0.0.1
rm $q/.DS_Store .gitignore
expect 2 "a bad version argument is refused" $I --freeze 0.0.1
expect 0 "all clean at the end" $I --freeze v0.0.1

# scripts/check-languages.sh, in a repository of its own.
mkdir "$tmp/lang"; cd "$tmp/lang"; git init -q .
git config core.excludesFile /dev/null
sq="'" dq='"' in='<<'    # keep the programs below from counting in this file
C="$src/check-languages.sh"
printf 'package x\n' > a.go; printf '#!/bin/sh\necho ok\n' > run; mv run run.sh
expect 0 "languages: Go and shell" $C
printf 'x\n' > a.other
expect 1 "languages: a new kind of file" $C
git add a.other
expect 1 "languages: also once it is tracked" $C
echo a.other > .gitignore; git rm -q --cached a.other
expect 0 "languages: an ignored file is not looked at" $C
# .in and .out: only directly in the folder of the formatter's pairs.
pairs=tests/v0.0.2/16
mkdir -p $pairs/sub tests/v0.0.2/160 tests/v0.0.1/16 x/$pairs
printf 'fn main() {}\n' > $pairs/a.in; cp $pairs/a.in $pairs/a.out
expect 0 "languages: the formatter's pairs" $C
git add $pairs
expect 0 "languages: the formatter's pairs, tracked" $C
for ll in a.in a.out $pairs/sub/a.in $pairs/sub/a.out tests/a.in tests/v0.0.2/a.out \
  tests/v0.0.2/160/a.in tests/v0.0.1/16/a.out x/$pairs/a.in; do
  cp $pairs/a.in "$ll"
  expect 1 "languages: a pair's ending elsewhere ($ll)" $C
  rm "$ll"
done
for ll in b.other b.in.other in out; do
  cp $pairs/a.in "$pairs/$ll"
  expect 1 "languages: another kind among the pairs ($ll)" $C
  rm "$pairs/$ll"
done
printf '#!/usr/bin/env other\n' > $pairs/b.in; chmod +x $pairs/b.in
expect 1 "languages: a script of another language among the pairs" $C
rm $pairs/b.in
expect 0 "languages: only the pairs are left" $C
later=tests/v0.0.3/16
mkdir -p $later/sub tests/v0.0.3/15 tests/v0.0.3/160 x/$later; cp $pairs/a.in $later/a.in; cp $pairs/a.in $later/a.out
expect 0 "languages: the pairs of the next version" $C
for ll in $later/sub/a.in $later/sub/a.out tests/v0.0.3/15/a.in tests/v0.0.3/15/a.out tests/v0.0.3/a.in tests/v0.0.3/a.out \
  tests/v0.0.3/160/a.in tests/v0.0.3/160/a.out x/$later/a.in x/$later/a.out; do
  cp $pairs/a.in "$ll"
  expect 1 "languages: a pair's ending elsewhere ($ll)" $C
  rm "$ll"
done
# Any later version, with no change to the script.
for v in v0.0.4 v0.0.10 v0.1.0 v1.0.0 v1.0.1 v10.20.30; do
  mkdir -p tests/$v/16; cp $pairs/a.in tests/$v/16/a.in; cp $pairs/a.in tests/$v/16/a.out
  expect 0 "languages: the pairs of a later version ($v)" $C
  git add tests/$v/16
  expect 0 "languages: the pairs of a later version, tracked ($v)" $C
done
for ll in "two words.in" a.b.out "a"$'\n'"b.in"; do
  cp $pairs/a.in "tests/v0.0.4/16/$ll"
  expect 0 "languages: any name of a pair (${ll//$'\n'/\\n})" $C
  rm "tests/v0.0.4/16/$ll"
done
mkdir -p tests/v0.0.4/16/sub tests/v0.0.4/15 tests/v0.0.4/160 tests/v0.0.4/016 tests/v0.0.0/16 \
  tests/v0.0.04/16 tests/v00.0.4/16 tests/v0.0.4x/16 tests/v0.0/16 tests/v0.0.4.1/16 tests/0.0.4/16 \
  tests/v0x0x4/16 tests/v0/0/4/16 tests/x/v0.0.4/16 x/tests/v0.0.4/16
for ll in tests/v0.0.4/16/sub/a.in tests/v0.0.4/15/a.out tests/v0.0.4/160/a.in tests/v0.0.4/016/a.out \
  tests/v0.0.4/a.in tests/v0.0.0/16/a.in tests/v0.0.04/16/a.out tests/v00.0.4/16/a.in tests/v0.0.4x/16/a.out \
  tests/v0.0/16/a.in tests/v0.0.4.1/16/a.out tests/0.0.4/16/a.in tests/v0x0x4/16/a.in tests/v0/0/4/16/a.out \
  tests/x/v0.0.4/16/a.out x/tests/v0.0.4/16/a.in; do
  cp $pairs/a.in "$ll"
  expect 1 "languages: a pair's ending elsewhere ($ll)" $C
  rm "$ll"
done
cp $pairs/a.in tests/v0.0.4/16/b.other
expect 1 "languages: another kind among the pairs of a later version" $C
rm tests/v0.0.4/16/b.other
expect 0 "languages: only the pairs of every version are left" $C
for ll in /bin/bash /usr/bin/bash '/usr/bin/env sh'; do
  printf '#!%s\n' "$ll" > b.sh
  expect 0 "languages: a shell ($ll)" $C
done
printf '#!/usr/bin/env other\n' > b.sh
expect 1 "languages: another interpreter behind a known ending" $C
echo 'echo ok' > b.sh
expect 1 "languages: a shell script that names no shell" $C
: > b.sh
expect 1 "languages: an empty shell script" $C
for ll in "other -e ${sq}x$sq" "X=1 exec other -Mm -0777 -ne ${sq}x$sq" "SHELL=/bin/sh other -e ${sq}x$sq" "/usr/bin/other -c ${dq}x$dq" "a | other -e $sq" "other --opt val -e $sq" "other \\"$'\n'"  -e ${sq}x$sq" "other - $in${sq}E$sq" \
  "find . -exec other -c ${dq}x$dq {} +" "git log \$(other -e ${sq}x$sq)"; do
  printf '#!/bin/sh\n%s\n' "$ll" > b.sh
  expect 1 "languages: a program as text ($ll)" $C
done
printf '%s\n' '#!/bin/sh' "# other -e ${sq}x$sq" "sh -c ${sq}x$sq; grep -e ${sq}x$sq y; [ -e ${sq}x$sq ]" "tr -dc ${sq}0-9$sq" "jq -e $sq.ok$sq f; wc -c ${dq}f$dq" \
  "bash -euo pipefail -c ${sq}x$sq; git switch -c ${dq}x$dq; find . -name ${dq}x$dq" "git -C \"\$(pwd)\" switch -c ${dq}x$dq; [ \"\$(id -u)\" -ne ${dq}0$dq ]" "git -c ${sq}a=f() { b; }$sq \\" "  -c ${sq}x$sq push" "cat - ${in}E" E '[ 1 -ge "$x" ]' > b.sh
expect 0 "languages: patterns, shell text and comments are fine" $C
printf '#!/usr/bin/env other\n' > c.chi
expect 0 "languages: text of a test that looks like a script" $C
cd "$tmp"

# --- scripts/held-back.sh, in a repository of its own ---
hb="$tmp/hb"; hv=v0.0.6; hs="$hb/home/.local/state/chidoli/held-back/$hv"
mkdir -p "$hb/scripts" "$hb/home" "$hb/w/tests/v0.0.5/05" "$hb/w/tests/$hv/05" "$hb/w/interp"
# The sandbox of the tests, for the probe of held-back.sh: it hides the
# store by giving the probe paths that do not exist. With OPEN=file the probe
# gets the real path of the program, with OPEN=list that of the directory;
# with BROKEN=1 nothing runs. The real sandbox is tested below.
cat > "$hb/scripts/isolate.sh" <<'STUB'
#!/bin/sh
hm=write
if [ "$1" = --read-only ]; then hm=review; shift; fi
if [ "$4" = -- ] && [ "$5" != /bin/sh ]; then shift 4; exec "$@"; fi
[ "$1 $4 $5 $6" = "codex -- /bin/sh -c" ] && [ $# -eq 10 ] || exit 9
[ -z "${PROBE_LOG:-}" ] || echo "$hm $2 $3" > "$PROBE_LOG"
[ -z "${BROKEN:-}" ] || exit 2
[ -z "${SLOW:-}" ] || sleep "$SLOW"
f=/nonexistent/file; d=/nonexistent
[ "${OPEN:-}" != file ] || f="$9"
[ "${OPEN:-}" != list ] || d="${10}"
exec /bin/sh -c "$7" "$8" "$f" "$d"
STUB
chmod +x "$hb/scripts/isolate.sh"
hq() { git -C "$hb/w" "$@" >/dev/null 2>&1; }
H() { HOME="$hb/home" "$hb/scripts/held-back.sh" "$@"; }
hdir() { printf '%s/%s-%s' "$hs" "$1" "$2"; }
hq init; hq config user.name t; hq config user.email t@example.com
# The paths p1, p2, ... that the rule picks, worked out apart from the script.
hp=()
hout=""
for hi in $(seq 1 60); do
  hn="tests/$hv/05/p$hi.chi"
  if [ $(( $(printf "%d" "0x$(printf "%s" "$hn" | shasum -a 256 | cut -c1-8)") % 5 )) -eq 0 ]; then hp+=("$hn"); else hout="$hn"; fi
done
[ "${#hp[@]}" -ge 5 ] && ok "held-back: enough paths" || bad "held-back: enough paths"
# Every one of the 60 paths, alone in a worktree without v0.0.5.
mkdir -p "$hb/all/tests/$hv/05"; git -C "$hb/all" init -q
for hi in $(seq 1 60); do echo x > "$hb/all/tests/$hv/05/p$hi.chi"; done
git -C "$hb/all" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m x
hold="${hp[2]}" htracked="${hp[3]}"
echo old > "$hb/w/${hold/$hv/v0.0.5}"
hq add -A; hq commit -m before
hc=$(git -C "$hb/w" rev-parse HEAD)
sed "s|^before=.*|before=$hc:tests/v0.0.5|" "$src/held-back.sh" > "$hb/scripts/held-back.sh"; chmod +x "$hb/scripts/held-back.sh"
sed "s|^before=.*|before=$(git -C "$hb/all" rev-parse HEAD):|" "$src/held-back.sh" > "$hb/scripts/all.sh"; chmod +x "$hb/scripts/all.sh"
[ "$("$hb/scripts/all.sh" pick "$hb/all")" = "$(printf '%s\n' "${hp[@]}" | sort)" ] && ok "held-back: picks every path of the rule and no other" || bad "held-back: picks every path of the rule and no other"
# The suite of v0.0.5 is gone from main since.
hq rm -r tests/v0.0.5
echo tracked > "$hb/w/$htracked"; echo "v0.0.5/05" > "$hb/w/interp/conformance.txt"
hq add -A; hq commit -m now
for hn in "${hp[0]}" "${hp[1]}" "$hold" "$hout"; do echo "// $hn" > "$hb/w/$hn"; done
echo x > "$hb/w/tests/$hv/05/notes.txt"
hw=$(printf '%s\n' "${hp[0]}" "${hp[1]}" | sort)
[ "$(H pick "$hb/w")" = "$hw" ] && ok "held-back: picks by the path, not what v0.0.5 or HEAD has" || bad "held-back: picks by the path, not what v0.0.5 or HEAD has"
hq add "${hp[0]}"
expect 1 "held-back: pick refuses a staged program" H pick "$hb/w"
expect 1 "held-back: take refuses a staged program" H take 0 - "$hb/w"
hq reset
expect 0 "held-back: check passes with \"0 -\" and no store" H check 0 -
expect 1 "held-back: give refuses an empty store" H give 0 - "$hb/w"
echo "${hp[0]#tests/}" >> "$hb/w/interp/conformance.txt"
expect 1 "held-back: take refuses a program that a list names" H take 0 - "$hb/w"
hq checkout interp/conformance.txt
hz=$(printf '%064d' 0)
mkdir "$hb/gbin"; printf '#!/bin/sh\ncase " $* " in *" grep "*) exit 128 ;; esac\nexec "%s" "$@"\n' "$(command -v git)" > "$hb/gbin/git"; chmod +x "$hb/gbin/git"
expect 1 "held-back: take refuses a worktree that cannot be searched" env HOME="$hb/home" PATH="$hb/gbin:$PATH" "$hb/scripts/held-back.sh" take 0 - "$hb/w"
expect 1 "held-back: take refuses a status that the store has not" H take 1 "$hz" "$hb/w"
[ ! -e "$hs" ] && ok "held-back: a refused take makes nothing" || bad "held-back: a refused take makes nothing"
h1=$(H take 0 - "$hb/w" || true)
[ "${h1%% *}" = 2 ] && [ -f "$hb/w/${hp[0]}" ] && [ "$(cd "$(hdir $h1)" && find . -type f | sed 's|^\./||' | sort)" = "$hw" ] && [ "$(cat "$(hdir $h1)/${hp[0]}")" = "// ${hp[0]}" ] \
  && ok "held-back: take copies exactly those" || bad "held-back: take copies exactly those"
[ "$(ls "$hs")" = "${h1/ /-}" ] && [ -n "$(find "$hs" -prune -perm 700)" ] && ok "held-back: the store is private and nothing else is left" || bad "held-back: the store is private and nothing else is left"
[ "$(H take 0 - "$hb/w")" = "$h1" ] && [ "$(H take $h1 "$hb/w")" = "$h1" ] && [ "$(ls "$hs")" = "${h1/ /-}" ] && ok "held-back: a take that is run again" || bad "held-back: a take that is run again"
expect 1 "held-back: clear refuses what the recorded store has not" H clear 0 - "$hb/w"
echo other > "$hb/w/${hp[1]}"
expect 1 "held-back: clear refuses a program that changed since" H clear $h1 "$hb/w"
expect 1 "held-back: take refuses another program of the same path" H take $h1 "$hb/w"
[ -f "$hb/w/${hp[0]}" ] && [ "$(cat "$hb/w/${hp[1]}")" = other ] && ok "held-back: a refused clear removes nothing" || bad "held-back: a refused clear removes nothing"
echo "// ${hp[1]}" > "$hb/w/${hp[1]}"
rm "$hb/w/${hp[0]}" # as an interrupted clear left it
expect 0 "held-back: clear" H clear $h1 "$hb/w"
[ -z "$(H pick "$hb/w")" ] && [ ! -e "$hb/w/${hp[1]}" ] && [ -f "$hb/w/$hout" ] && [ -f "$hb/w/$hold" ] && [ -f "$hb/w/$htracked" ] && ok "held-back: clear removes exactly those" || bad "held-back: clear removes exactly those"
expect 0 "held-back: check passes" H check $h1
expect 1 "held-back: check refuses \"0 -\" beside a store" H check 0 -
expect 1 "held-back: release refuses \"0 -\" beside a store" H release 0 -
for ho in "$hb/none $hb" "$hb/w $hb/none" "$hb/prompt0 $hb" "$hb/w $hb/prompt0"; do
  echo x > "$hb/prompt0"
  expect 1 "held-back: check refuses a path that is no directory (${ho//"$hb"/})" H check $h1 review $ho
done
expect 1 "held-back: check refuses an empty worktree path" H check $h1 review "" "$hb"
expect 1 "held-back: check refuses an empty output path" H check $h1 write "$hb/w" ""
expect 1 "held-back: check refuses such a path with \"0 -\" too" env HOME="$hb/nohome" "$hb/scripts/held-back.sh" check 0 - review "$hb/none" "$hb"
expect 0 "held-back: check passes with real paths" H check $h1 review "$hb/w" "$hb"
expect 1 "held-back: check refuses another number" H check 3 "${h1#* }"
expect 1 "held-back: check refuses another checksum" H check 2 "$hz"
for ho in file list; do
  expect 1 "held-back: check refuses an open store ($ho)" env HOME="$hb/home" OPEN=$ho "$hb/scripts/held-back.sh" check $h1
done
expect 1 "held-back: check refuses a sandbox that does not run" env HOME="$hb/home" BROKEN=1 "$hb/scripts/held-back.sh" check $h1
# Throwaway worktrees are beside every checkout. One inside is refused, as
# every Codex run can read it: in the main checkout, that itself, and in the
# checkout of the scripts, which here is another repository.
hg="$tmp/held-back-throwaway"
hq worktree add --detach "$hb/w/inside"; hq worktree add --detach "$hb/inside"; hq worktree add --detach "$hg"
git init -q "$tmp/held-back-other"
for ho in "$hb/w/inside" "$hb/inside" "$hb/w" "$tmp/held-back-other"; do
  expect 1 "held-back: give refuses a worktree in a checkout (${ho#"$hb"/})" H give $h1 "$ho"
  [ ! -e "$ho/${hp[0]}" ] && ok "held-back: and copies nothing" || bad "held-back: and copies nothing"
done
hq worktree remove --force "$hb/w/inside"; hq worktree remove --force "$hb/inside"
expect 1 "held-back: give refuses an open store" env HOME="$hb/home" OPEN=file "$hb/scripts/held-back.sh" give $h1 "$hg"
expect 1 "held-back: give refuses another status" H give 1 "$hz" "$hg"
echo mine > "$hg/${hp[1]}"
expect 1 "held-back: give overwrites nothing" H give $h1 "$hg"
[ "$(cat "$hg/${hp[1]}")" = mine ] && [ ! -e "$hg/${hp[0]}" ] && ok "held-back: a refused give copies nothing" || bad "held-back: a refused give copies nothing"
rm "$hg/${hp[1]}"
# A give that stopped after one program, and in the middle of another.
mkdir -p "$hg/${hp[0]%/*}"
echo "// ${hp[0]}" > "$hg/${hp[0]}"; echo half > "$hg/${hp[1]}.part"
echo keep > "$tmp/hkeep"; ln -s "$tmp/hkeep" "$hg/${hp[0]}.part"
expect 0 "held-back: give, run again" H give $h1 "$hg"
[ ! -e "$hg/${hp[1]}.part" ] && ok "held-back: and leaves no part" || bad "held-back: and leaves no part"
[ "$(cat "$tmp/hkeep")" = keep ] && [ ! -L "$hg/${hp[0]}" ] && ok "held-back: and writes through no link" || bad "held-back: and writes through no link"
[ "$(cat "$hg/${hp[0]}")" = "// ${hp[0]}" ] && [ "$(cat "$hg/${hp[1]}")" = "// ${hp[1]}" ] && ok "held-back: give copies them all" || bad "held-back: give copies them all"
# One is changed, one is new, and one that the worktree lacks stays.
echo better > "$hb/w/${hp[0]}"; echo new > "$hb/w/${hp[4]}"
expect 1 "held-back: take replaces nothing" H take $h1 "$hb/w"
h2=$(H correct $h1 "$hb/w" || true)
[ "${h2%% *}" = 3 ] && [ "$(cat "$(hdir $h2)/${hp[0]}")" = better ] && [ "$(cat "$(hdir $h2)/${hp[1]}")" = "// ${hp[1]}" ] && [ "$(cat "$(hdir $h2)/${hp[4]}")" = new ] && [ -f "$hb/w/${hp[0]}" ] \
  && ok "held-back: correct replaces, adds and keeps" || bad "held-back: correct replaces, adds and keeps"
expect 0 "held-back: the store before stays as it was" H check $h1
expect 0 "held-back: clear after a correction" H clear $h2 "$hb/w"
# A lost or changed program is noticed, and not hidden by a take.
hk=$(hdir $h2)
mv "$hk/${hp[1]}" "$hb/lost"; echo more > "$hb/w/${hp[2]/p/q}"
expect 1 "held-back: check refuses a store that lost one" H check $h2
expect 1 "held-back: take refuses a store that lost one" H take $h2 "$hb/w"
expect 1 "held-back: clear refuses a store that lost one" H clear $h2 "$hb/w"
mv "$hb/lost" "$hk/tests/$hv/05/other.chi"
expect 1 "held-back: check refuses a renamed program" H check $h2
mv "$hk/tests/$hv/05/other.chi" "$hk/${hp[1]}"
expect 0 "held-back: the same store passes again" H check $h2
echo changed > "$hk/${hp[1]}"
expect 1 "held-back: check refuses a changed program" H check $h2
echo "// ${hp[1]}" > "$hk/${hp[1]}"
if [ "$(id -u)" -ne 0 ]; then
  chmod 000 "$hk/${hp[1]}"
  he=$(H check $h2 2>&1 || true)
  [[ "$he" == *"the store cannot be read"* ]] && ok "held-back: a program that cannot be read" || bad "held-back: a program that cannot be read"
  chmod 600 "$hk/${hp[1]}"
fi
echo x > "$hk/extra"
expect 1 "held-back: check refuses something else in the store" H check $h2
rm "$hk/extra"
ln -s nowhere "$hk/extra"
expect 1 "held-back: check refuses a link in the store" H check $h2
rm "$hk/extra"
# Tests of several modules: a directory is one thing (#705). In a home and a
# worktree of their own. What is removed is named from the directory that the
# tests are in, with ./ before it.
D() { HOME="$hb/homed" "$hb/scripts/held-back.sh" "$@"; }
ds="$hb/homed/.local/state/chidoli/held-back/$hv"
dstore() { printf '%s/%s-%s' "$ds" "$1" "$2"; }
picked() { [ $(( $(printf "%d" "0x$(printf "%s" "$1" | shasum -a 256 | cut -c1-8)") % 5 )) -eq 0 ]; }
# dp: directories that the rule picks. dn: one that it does not, though it
# would pick its main.chi. dt: one that it picks, also as a file. dodd: a name
# of a file that it picks.
dp=() dn="" dt="" dodd=""
for hi in $(seq 1 200); do
  hn="tests/$hv/23/d$hi"
  ! picked "$hn.chi" || dodd="$hn.chi"
  if ! picked "$hn"; then
    ! picked "$hn/main.chi" || dn="$hn"
  elif picked "$hn.chi"; then
    dt="$hn"
  elif ! picked "$hn/main.chi"; then
    dp+=("$hn")
  fi
done
[ "${#dp[@]}" -ge 4 ] && [ -n "$dn" ] && [ -n "$dt" ] && [ -n "$dodd" ] && ok "held-back: enough directories" || bad "held-back: enough directories"
da="${dp[0]}" db="${dp[1]}" dc="${dp[2]}" dd="${dp[3]}"
dmake() { mkdir -p "$1"; echo "// main ${1##*/d}" > "$1/main.chi"; echo "pub let one = 1" > "$1/one.chi"; echo "pub let two = 2" > "$1/two.chi"; }
names() { ls "$1" | tr '\n' ' '; }
hq worktree add --detach "$hb/d"
hgd="$tmp/held-back-throwaway-d"
cd "$hb/d"
git rm -q -r "tests/$hv"
mkdir -p "tests/$hv/05"
dmake "$dc"; git add -A; git -c user.name=t -c user.email=t@example.com commit -qm d
hq worktree add --detach "$hgd" "$(git rev-parse HEAD)"
dmake "$da"; dmake "$db"; dmake "$dn"
echo "pub let new = 3" > "$dc/new.chi"
for hi in $(seq 1 60); do echo "// $hi" > "tests/$hv/05/p$hi.chi"; done
dw=$(for hn in "$da" "$db"; do printf '%s\n' "$hn/main.chi" "$hn/one.chi" "$hn/two.chi"; done | sort)
[ "$(D pick . | grep /23/)" = "$dw" ] && ok "held-back: picks a directory as a whole, by its own path, and none that HEAD has" || bad "held-back: picks a directory as a whole, by its own path, and none that HEAD has"
[ "$(D pick . | grep /05/)" = "$(printf '%s\n' "${hp[@]}" | grep -vxF "$hold" | sort)" ] && ok "held-back: beside them, programs of one file are picked as before" || bad "held-back: beside them, programs of one file are picked as before"
rm -r "./tests/$hv/05" "./$dn" "./$dc/new.chi"
# A name that a list has, in each form, stops it; a longer or another one does not.
for ha in "${da#tests/}" "${da#tests/}/main.chi" "${da#tests/}/one.chi" "x ${da#tests/}." "x ${da#tests/}..." "x ${da#tests/}.)" "\"${da#tests/}\""; do
  echo "$ha" > interp/conformance.txt
  expect 1 "held-back: take refuses a directory that a list names ($ha)" D take 0 - .
done
[ ! -e "$ds" ] && ok "held-back: and makes nothing" || bad "held-back: and makes nothing"
printf '%s\n' "${da#tests/}0/main.chi" "${da#tests/}_2" "${da#tests/}.chi" "${da#tests/}.extra.chi" "${da#tests/}-2" "${da#tests/}.-more.chi" "${da#tests/}..chi" > interp/conformance.txt
d1=$(D take 0 - . || true)
[ "${d1%% *}" = 6 ] && [ "$(cd "$(dstore $d1)" && find tests -type f | sort)" = "$dw" ] && diff -r "$da" "$(dstore $d1)/$da" >/dev/null && ok "held-back: take copies whole directories" || bad "held-back: take copies whole directories"
git checkout -q interp/conformance.txt
[ "$(D take 0 - .)" = "$d1" ] && [ "$(D take $d1 .)" = "$d1" ] && ok "held-back: and again" || bad "held-back: and again"
# None of these is a test, and none gets into the store.
dbad() { # what it is, then a command that makes it of the directory da
  local what="$1"; shift
  "$@"
  expect 1 "held-back: take refuses $what" D take 0 - .
  expect 1 "held-back: correct refuses $what" D correct $d1 .
  rm -r "./$da"; dmake "$da"
}
dsub() { mkdir "$da/sub"; echo x > "$da/sub/x.chi"; }
dbad "a directory without main.chi" rm "./$da/main.chi"
dbad "a directory with another file" touch "$da/notes.txt"
dbad "a directory with a deeper one" dsub
dbad "a directory with an empty one" mkdir "$da/sub"
dbad "a directory with a link" ln -s one.chi "$da/link.chi"
dbad "a directory with the name of a file" dmake "$dodd"
rm -r "./$dodd"
[ "$(ls "$ds")" = "${d1/ /-}" ] && ok "held-back: and the store has nothing more" || bad "held-back: and the store has nothing more"
# Another test of the same name, whichever file differs: refused, and no mix.
for ha in main.chi one.chi more.chi; do
  echo other > "$da/$ha"
  expect 1 "held-back: take refuses another directory of the same name ($ha)" D take $d1 .
  expect 1 "held-back: clear refuses it ($ha)" D clear $d1 .
  [ "$(cat "$da/$ha")" = other ] && [ -f "$da/two.chi" ] && [ -f "$db/main.chi" ] && ok "held-back: and removes nothing ($ha)" || bad "held-back: and removes nothing ($ha)"
  rm -r "./$da"; dmake "$da"
done
rm "./$da/two.chi"
expect 1 "held-back: take refuses one that has a module less" D take $d1 .
expect 1 "held-back: clear refuses one that has a module less" D clear $d1 .
# Renamed as a whole, it is a test of its own.
mv "$da" "$dd"
d2=$(D take $d1 . || true)
[ "${d2%% *}" = 8 ] && [ "$(names "$(dstore $d2)/$dd")" = "main.chi one.chi " ] && [ "$(names "$(dstore $d2)/$da")" = "main.chi one.chi two.chi " ] \
  && ok "held-back: a renamed directory is a test of its own" || bad "held-back: a renamed directory is a test of its own"
expect 0 "held-back: clear of directories" D clear $d2 .
[ -z "$(D pick .)" ] && [ ! -e "$db" ] && [ ! -e "$dd" ] && [ -f "$dc/main.chi" ] && [ -z "$(git status --porcelain)" ] && ok "held-back: clear leaves nothing of them" || bad "held-back: clear leaves nothing of them"
# A clear that stopped, after each of its steps: main.chi has the mark first.
for ha in "main one.chi two.chi" "main two.chi" "main" ""; do
  mkdir -p "$da"; for hi in ${ha#main}; do cp "$(dstore $d2)/$da/$hi" "$da/"; done
  [ -z "$ha" ] || cp "$(dstore $d2)/$da/main.chi" "$da/main.chi.clearing"
  expect 1 "held-back: no Codex run with what is left of a directory ($ha)" D check $d2 review . "$hb"
  expect 0 "held-back: clear, run again ($ha)" D clear $d2 .
  [ ! -e "$da" ] && ok "held-back: and nothing is left ($ha)" || bad "held-back: and nothing is left ($ha)"
done
# It does stop there: a mv that fails, then a rm that does.
mkdir "$hb/cbin"
for ha in mv rm rmdir; do
  printf '#!/bin/sh\nexit 1\n' > "$hb/cbin/$ha"; chmod +x "$hb/cbin/$ha"
  cp -Rp "$(dstore $d2)/$da" "$da"
  expect 1 "held-back: a clear that stops at $ha" env HOME="$hb/homed" PATH="$hb/cbin:$PATH" "$hb/scripts/held-back.sh" clear $d2 .
  [ -d "$da" ] && ok "held-back: and leaves a rest ($ha)" || bad "held-back: and leaves a rest ($ha)"
  mv "$hb/cbin/$ha" "$hb/cbin/$ha.off"
  expect 0 "held-back: clear after it ($ha)" D clear $d2 .
  [ ! -e "$da" ] && ok "held-back: which leaves nothing ($ha)" || bad "held-back: which leaves nothing ($ha)"
done
# Without the mark it is a change that no store has. With anything wrong,
# nothing is removed, also not of another directory.
drest() { # what, then a command that makes it of the directory da
  local what="$1"; shift
  cp -Rp "$(dstore $d2)/$da" "$da"; cp -Rp "$(dstore $d2)/$dd" "$dd"
  "$@"
  he=$(find "$da" "$dd" | sort)
  expect 1 "held-back: clear refuses $what" D clear $d2 .
  [ "$(find "$da" "$dd" | sort)" = "$he" ] && ok "held-back: and removes nothing" || bad "held-back: and removes nothing"
  rm -r "./$da" "./$dd"
}
dmark() { mv "$da/main.chi" "$da/main.chi.clearing"; }
dnomain() { rm "./$da/main.chi" "./$da/two.chi"; }
dnote() { dmark; echo x > "$da/notes.txt"; }
dempty() { dmark; mkdir "$da/sub"; }
dother() { dmark; echo mine > "$da/two.chi"; }
dmarked() { dmark; echo mine > "$da/main.chi.clearing"; }
dboth() { cp "$da/main.chi" "$da/main.chi.clearing"; }
dlink() { rm "./$da/two.chi"; ln -s "$(dstore $d2)/$da/two.chi" "$da/two.chi"; }
drest "a directory that lost main.chi and a module" dnomain
drest "a rest with another file" dnote
drest "a rest with a directory" dempty
drest "a rest with a changed module" dother
drest "a rest with another main.chi" dmarked
drest "a directory with a mark beside main.chi" dboth
drest "a directory with a link" dlink
mkdir -p "$da"; echo mine > "$da/two.chi"
expect 1 "held-back: clear refuses a rest that the store has not" D clear $d2 .
[ "$(cat "$da/two.chi")" = mine ] && ok "held-back: and leaves it" || bad "held-back: and leaves it"
rm -r "./$da"
# Everything is checked before anything is removed, wherever the wrong one is
# in the order of the names: a program of one file, then two directories.
D3() { HOME="$hb/homed3" "$hb/scripts/held-back.sh" "$@"; }
mkdir -p "tests/$hv/05"
echo one > "${hp[0]}"; dmake "$da"; dmake "$dd"
d7=$(D3 take 0 - . || true)
[ "${d7%% *}" = 7 ] && ok "held-back: a file and two directories" || bad "held-back: a file and two directories"
for ha in "${hp[0]}" "$da/one.chi" "$dd/one.chi"; do
  cp "$ha" "$tmp/dkeep"; echo mine > "$ha"
  he=$(find "tests/$hv" | sort)
  expect 1 "held-back: clear refuses one of three ($ha)" D3 clear $d7 .
  [ "$(find "tests/$hv" | sort)" = "$he" ] && ok "held-back: and removes none of them" || bad "held-back: and removes none of them"
  cp "$tmp/dkeep" "$ha"
done
expect 0 "held-back: clear of the three" D3 clear $d7 .
[ -z "$(git status --porcelain)" ] && ok "held-back: and nothing is left of them" || bad "held-back: and nothing is left of them"
# A path with a line break would be two in the lists.
hq worktree add --detach "$tmp/d"$'\n'"n"
dmake "$tmp/d"$'\n'"n/$da"
expect 1 "held-back: take refuses a worktree with a line break" D3 take $d7 "$tmp/d"$'\n'"n"
expect 1 "held-back: clear refuses it" D3 clear $d7 "$tmp/d"$'\n'"n"
[ "$(names "$tmp/d"$'\n'"n/$da")" = "main.chi one.chi two.chi " ] && ok "held-back: and changes nothing there" || bad "held-back: and changes nothing there"
hq worktree remove --force "$tmp/d"$'\n'"n"
# At the end of the path it must not become the worktree of the shorter path.
hq worktree add --detach "$tmp/dn"; hq worktree add --detach "$tmp/dn"$'\n'
dmake "$tmp/dn/$da"
expect 1 "held-back: take refuses a line break at the end" D3 take $d7 "$tmp/dn"$'\n'
expect 1 "held-back: clear refuses it" D3 clear $d7 "$tmp/dn"$'\n'
[ "$(names "$tmp/dn/$da")" = "main.chi one.chi two.chi " ] && ok "held-back: and changes nothing in the other worktree" || bad "held-back: and changes nothing in the other worktree"
hq worktree remove --force "$tmp/dn"$'\n'; hq worktree remove --force "$tmp/dn"
# A program of one file may have the name of a directory. Another home.
D2() { HOME="$hb/homed2" "$hb/scripts/held-back.sh" "$@"; }
dmake "$dt"; echo "// file" > "$dt.chi"
d5=$(D2 take 0 - . || true)
echo changed > "$dt.chi"; rm "./$dt/two.chi"
expect 1 "held-back: take refuses both, changed" D2 take $d5 .
d6=$(D2 correct $d5 . || true)
he="$hb/homed2/.local/state/chidoli/held-back/$hv/${d6/ /-}"
[ "${d5%% *}" = 4 ] && [ "${d6%% *}" = 3 ] && [ "$(cat "$he/$dt.chi")" = changed ] && [ "$(names "$he/$dt")" = "main.chi one.chi " ] && ok "held-back: a file and a directory of one name" || bad "held-back: a file and a directory of one name"
expect 0 "held-back: clear of both" D2 clear $d6 .
[ -z "$(git status --porcelain)" ] && ok "held-back: and nothing is left of both" || bad "held-back: and nothing is left of both"
# give: whole directories, never a mix. From here on in the throwaway worktree.
cd "$hgd"
mkdir -p "$da"; echo mine > "$da/more.chi"
expect 1 "held-back: give refuses a directory with another file" D give $d2 .
[ "$(names "$da")" = "more.chi " ] && [ ! -e "$db" ] && ok "held-back: and copies nothing" || bad "held-back: and copies nothing"
rm -r "./$da"
# Links and directories where a file or the directory should be.
dshape() { for ha in d f l; do echo "$ha"; find "$da" -type $ha | sort; done; find "$da" -type f -exec cksum {} +; }
dgive() { # what it is
  he=$(dshape)
  expect 1 "held-back: give refuses $1" D give $d2 .
  [ "$(dshape)" = "$he" ] && [ ! -e "$db" ] && [ -z "$(ls "$tmp/doutside")" ] && [ "$(cat "$tmp/dfile")" = keep ] && ok "held-back: and writes nothing" || bad "held-back: and writes nothing"
  rm -r "./$da"
}
mkdir "$tmp/doutside"; echo keep > "$tmp/dfile"
ln -s "$tmp/doutside" "$da"; dgive "a link in place of a directory"
mkdir "$da"; ln -s "$tmp/dfile" "$da/one.chi.part"; dgive "a link in place of a part"
mkdir -p "$da/one.chi.part"; dgive "a directory in place of a part"
mkdir -p "$da/sub"; dgive "a directory with a directory in it"
mkdir "$da"; cp "$(dstore $d2)/$da/one.chi" "$da/"; echo half > "$da/two.chi.part"
expect 0 "held-back: give of directories, after one that stopped" D give $d2 .
he=""
for hn in "$da" "$db" "$dd"; do diff -r "$(dstore $d2)/$hn" "$hn" >/dev/null || he="$he $hn"; done
[ -z "$he" ] && ok "held-back: give copies them as they are" || bad "held-back: give copies them as they are"
# A correction: a module changed, one removed, one added. A test that the
# worktree lacks stays.
echo "pub let one = 11" > "$da/one.chi"; rm "./$da/two.chi"; echo "pub let six = 6" > "$da/six.chi"; rm -r "./$db"
expect 1 "held-back: take makes no correction" D take $d2 .
d3=$(D correct $d2 . || true)
[ "${d3%% *}" = 8 ] && diff -r "$da" "$(dstore $d3)/$da" >/dev/null && ok "held-back: correct replaces a directory as a whole" || bad "held-back: correct replaces a directory as a whole"
diff -r "$(dstore $d2)/$db" "$(dstore $d3)/$db" >/dev/null && diff -r "$(dstore $d2)/$dd" "$(dstore $d3)/$dd" >/dev/null && ok "held-back: and leaves the others" || bad "held-back: and leaves the others"
expect 0 "held-back: and the store before" D check $d2
[ "$(D correct $d2 .)" = "$d3" ] && ok "held-back: a correction that is run again" || bad "held-back: a correction that is run again"
expect 1 "held-back: clear with the status before a correction" D clear $d2 .
# Only a removal: every file that is left is as the store has it.
rm "./$da/six.chi"
expect 1 "held-back: clear loses no removal" D clear $d3 .
[ -f "$da/main.chi" ] && ok "held-back: and removes nothing" || bad "held-back: and removes nothing"
d4=$(D correct $d3 . || true)
[ "${d4%% *}" = 7 ] && [ "$(names "$(dstore $d4)/$da")" = "main.chi one.chi " ] && ok "held-back: a module that is removed leaves the store" || bad "held-back: a module that is removed leaves the store"
expect 0 "held-back: clear after it" D clear $d4 .
mv "$(dstore $d4)/$db/two.chi" "$tmp/dlost"
expect 1 "held-back: check refuses a store that lost a module" D check $d4
mv "$tmp/dlost" "$(dstore $d4)/$db/two.chi"
expect 0 "held-back: release with directories" D release $d4
[ "$(names "$ds.released/${d4/ /-}/$db")" = "main.chi one.chi two.chi " ] && ok "held-back: and they are in it" || bad "held-back: and they are in it"
cd "$tmp"
# run-agent.sh, with a dummy Codex: it starts only with the recorded status.
cp "$src/run-agent.sh" "$src/build-tool.sh" "$hb/scripts/"; cp -R "$src/tool" "$hb/scripts/"; cp "$src/../go.mod" "$hb/"
git -C "$hb" init -q
# Built with the real home directory: Go may put its own files in it.
"$hb/scripts/build-tool.sh" >/dev/null
echo x > "$hb/prompt"
printf '#!/bin/sh\ntouch "%s"\n' "$hb/ran" > "$hb/bin-codex"; chmod +x "$hb/bin-codex"; mkdir "$hb/abin"; mv "$hb/bin-codex" "$hb/abin/codex"; cp "$hb/abin/codex" "$hb/abin/agy"
hrun() { # hrun <agent> [VAR=value...]
  local a="$1"; shift; rm -f "$hb/ran"
  env HOME="$hb/home" PATH="$hb/abin:$PATH" CHIDOLI_RUN_LOG="$hb/runs.tsv" "$@" "$hb/scripts/run-agent.sh" "$a" m "$hmode" "$hb/run" "$hb/prompt" "$hb/aout"
}
# hno <name> [VAR=value...]: Codex is refused, and has not started.
hno() {
  local name="$1"; shift
  expect 5 "held-back: no Codex run, $hmode: $name" hrun codex "$@"
  [ ! -e "$hb/ran" ] && ok "held-back: and it did not start" || bad "held-back: and it did not start"
}
git init -q "$hb/run"; git -C "$hb/run" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m x
hran() { hrun "$@" >/dev/null 2>&1 || true; [ -e "$hb/ran" ]; }
for hmode in review write; do
  hno "no status"
  hno "a longer status" CHIDOLI_HELD_BACK_STATUS="$h2 x"
  hno "a second line" CHIDOLI_HELD_BACK_STATUS="$h2"$'\n'"$h1"
  hno "a status that the store has not" CHIDOLI_HELD_BACK_STATUS="3 $hz"
  hno "half a status" CHIDOLI_HELD_BACK_STATUS=2
  hno "the status \"0 -\" beside a store" CHIDOLI_HELD_BACK_STATUS="0 -"
  hno "it can read the store" CHIDOLI_HELD_BACK_STATUS="$h2" OPEN=file
  mkdir -p "$hb/run/${hp[0]%/*}"; echo x > "$hb/run/${hp[0]}"
  hno "its worktree has a program" CHIDOLI_HELD_BACK_STATUS="$h2"
  rm -r "$hb/run/tests"
  hran codex CHIDOLI_HELD_BACK_STATUS="$h2" PROBE_LOG="$hb/probe" && ok "held-back: a Codex run with the recorded status, $hmode" || bad "held-back: a Codex run with the recorded status, $hmode"
  [ "$(cat "$hb/probe")" = "$hmode $(cd "$hb/run" && pwd -P) $(cd "$hb/aout/agent" && pwd -P)" ] && ok "held-back: probed as it runs, $hmode" || bad "held-back: probed as it runs, $hmode"
  hran agy && ok "held-back: another agent needs none, $hmode" || bad "held-back: another agent needs none, $hmode"
  mv "$hs" "$hb/away"
  hno "the store is lost" CHIDOLI_HELD_BACK_STATUS="$h2"
  hran codex CHIDOLI_HELD_BACK_STATUS="0 -" && ok "held-back: a Codex run with the status \"0 -\", $hmode" || bad "held-back: a Codex run with the status \"0 -\", $hmode"
  hran codex && ok "held-back: nor does Codex without a store, $hmode" || bad "held-back: nor does Codex without a store, $hmode"
  mv "$hb/away" "$hs"
done
# Many programs, whose list is longer than a pipe holds.
hl=$(printf '%0200d' 0); hx="$hb/home/x"; mkdir -p "$hx/tests/$hv/06"
for hi in $(seq 1 900); do : > "$hx/tests/$hv/06/p${hl}_$hi.chi"; done
hn=$(printf '' | shasum -a 256 | cut -c1-64)
hh=$(cd "$hx" && find tests -type f | sort | sed "s|^|$hn  |" | shasum -a 256 | cut -c1-64)
mv "$hx" "$hs/900-$hh"
expect 0 "held-back: a large store" H check 900 "$hh"
rm -r "$hs/900-$hh"
if [ "$(uname -s)" = Darwin ]; then
  # The real sandbox, in a repository with the real scripts: a run reads
  # that repository, its own worktree and output directory, but no directory
  # beside them. CI's variables, set above, would switch the sandbox off.
  hr="$hb/real"; mkdir -p "$hr/scripts"
  git -C "$hr" init -q
  cp "$src/isolate.sh" "$src/build-tool.sh" "$hr/scripts/"
  cp -R "$src/tool" "$hr/scripts/"; cp "$src/../go.mod" "$hr/"
  beside=$(mktemp -d)
  cp -R "$hs" "$beside/$hv"; cp -R "$hs" "$hr/$hv"
  for hd in "$beside" "$hr"; do
    sed "s|^root=.*|root=\"$hd/$hv\"|" "$src/held-back.sh" > "$hr/scripts/held-back.sh"; chmod +x "$hr/scripts/held-back.sh"
    he=$(env -u CI -u GITHUB_ACTIONS "$hr/scripts/held-back.sh" check $h2 2>&1 || true)
    if [ "$hd" = "$hr" ]; then hx="can read the store;"; else hx="a Codex run cannot read it"; fi
    [[ "$he" == *"$hx"* ]] && ok "held-back: the real sandbox, $hx" || bad "held-back: the real sandbox, $hx ($he)"
  done
  git init -q "$beside/tree"; mkdir "$beside/out"
  for hd in tree out none; do
    hl=$([ $hd = none ] && echo "$beside" || echo "$beside/$hd")
    [ $hd = none ] || cp -R "$hs" "$hl/$hv"
    sed "s|^root=.*|root=\"$hl/$hv\"|" "$src/held-back.sh" > "$hr/scripts/held-back.sh"
    for hmode in review write; do
      he=$(env -u CI -u GITHUB_ACTIONS "$hr/scripts/held-back.sh" check $h2 $hmode "$beside/tree" "$beside/out" 2>&1 || true)
      if [ $hd = none ]; then hx="a Codex run cannot read it"; else hx="can read the store;"; fi
      [[ "$he" == *"$hx"* ]] && ok "held-back: the real sandbox, $hmode, store in $hd: $hx" || bad "held-back: the real sandbox, $hmode, store in $hd: $hx ($he)"
    done
  done
  rm -rf "$beside"
fi
# The effort: a line for each command but pick, also one that fails.
hf="${hs%/*}/effort.tsv"; hn=$(wc -l < "$hf")
H check $h2 >/dev/null 2>&1 || true; H check 3 "$hz" >/dev/null 2>&1 || true; H pick "$hb/w" >/dev/null 2>&1 || true
H give $h2 /dev/null >/dev/null 2>&1 || true
he=$(tail -n "+$((hn + 1))" "$hf" | cut -f 2,4 | tr '\t\n' ' ;')
[ "$he" = "check 0;check 1;give 1;" ] && ok "held-back: the effort of each command but pick" || bad "held-back: the effort of each command but pick ($he)"
he=$(cut -f 2 "$hf" | sort -u | tr '\n' ' ')
[ "$he" = "check clear correct give release take " ] && ok "held-back: every command so far has an effort" || bad "held-back: every command so far has an effort ($he)"
ht=$(printf '\t')
! grep -Evq "^20[0-9]{2}-[01][0-9]-[0-3][0-9]T[0-2][0-9]:[0-5][0-9]:[0-6][0-9]Z$ht(check|clear|correct|give|release|take)$ht[0-9]+$ht[0-9]+\$" "$hf" && ok "held-back: the form of the effort" || bad "held-back: the form of the effort"
SLOW=2 H check $h2 >/dev/null 2>&1 || true
SLOW=6 H check $h2 >/dev/null 2>&1 || true
he=$(tail -n 2 "$hf" | cut -f 3 | tr '\n' ' '); read -r ha hd <<< "$he"
[ "$ha" -ge 1 ] && [ "$hd" -ge 5 ] && [ $((hd - ha)) -ge 2 ] && ok "held-back: the effort has the seconds" || bad "held-back: the effort has the seconds ($he)"
mv "$hf" "$hf.kept"; ln -s "$hs/${h2/ /-}/${hp[1]}" "$hf"
H check $h2 >/dev/null 2>&1 || true
expect 0 "held-back: an effort file that is a link leaves the store alone" H check $h2
rm "$hf"; ln "$hs/${h2/ /-}/${hp[1]}" "$hf"
H check $h2 >/dev/null 2>&1 || true
expect 0 "held-back: an effort file that is a second name leaves the store alone" H check $h2
rm "$hf"; mkfifo "$hf"
expect 0 "held-back: an effort file that is a pipe holds nothing up" H check $h2
rm "$hf"; mv "$hf.kept" "$hf"
chmod 400 "$hf"
expect 0 "held-back: an effort that cannot be written changes nothing" H check $h2
chmod 600 "$hf"
# The release, last. It is run again as after an interruption.
expect 1 "held-back: release refuses another status" H release 3 "$hz"
[ -d "$hs" ] && [ ! -e "$hs.released" ] && ok "held-back: a refused release renames nothing" || bad "held-back: a refused release renames nothing"
mkdir "$hb/rbin"; printf '#!/bin/sh\ncase "$*" in *.released) exit 1 ;; esac\nexec /bin/mv "$@"\n' > "$hb/rbin/mv"; chmod +x "$hb/rbin/mv"
expect 1 "held-back: a release that stops before the rename" env HOME="$hb/home" PATH="$hb/rbin:$PATH" "$hb/scripts/held-back.sh" release $h2
expect 0 "held-back: the store is as before it" H check $h2
expect 0 "held-back: release" H release $h2
[ ! -e "$hs" ] && [ "$(cat "$hs.released/${h2/ /-}/${hp[1]}")" = "// ${hp[1]}" ] && ok "held-back: the store is renamed" || bad "held-back: the store is renamed"
expect 0 "held-back: release, run again" H release $h2
expect 1 "held-back: release, run again with another status" H release 3 "$hz"
expect 1 "held-back: release, run again with an earlier status that is still there" H release $h1
echo changed > "$hs.released/${h2/ /-}/${hp[1]}"
expect 1 "held-back: release, run again on a damaged store" H release $h2
echo "// ${hp[1]}" > "$hs.released/${h2/ /-}/${hp[1]}"
[ "$(cat "$hs.released/status")" = "$h2" ] && ok "held-back: the released status is written down" || bad "held-back: the released status is written down"
expect 1 "held-back: release, run again with \"0 -\"" H release 0 -
for ha in "check $h2" "check 0 -" "take 0 - $hb/w" "correct $h2 $hb/w" "clear $h2 $hb/w" "give $h2 $hb/w"; do
  expect 1 "held-back: ${ha%% *} refuses a released store" H $ha
done
[ ! -e "$hs" ] && ok "held-back: and none makes a new one" || bad "held-back: and none makes a new one"
hmode=review
hno "released, and the old status" CHIDOLI_HELD_BACK_STATUS="$h2"
hno "released, and the status \"0 -\"" CHIDOLI_HELD_BACK_STATUS="0 -"
hran codex && ok "held-back: a Codex run without a status after the release" || bad "held-back: a Codex run without a status after the release"
mkdir "$hs"
expect 1 "held-back: release refuses a store beside a released one" H release $h2
rmdir "$hs"
H0() { HOME="$hb/home0" "$hb/scripts/held-back.sh" "$@"; }
expect 0 "held-back: release with nothing held back" H0 release 0 -
expect 0 "held-back: and again" H0 release 0 -
mkdir "$hb/home0/.local/state/chidoli/held-back/$hv.released/${h2/ /-}"
expect 1 "held-back: but not if there is a store after all" H0 release 0 -
rmdir "$hb/home0/.local/state/chidoli/held-back/$hv.released/${h2/ /-}"
expect 1 "held-back: and then no take" H0 take 0 - "$hb/w"
for ha in pick "take 0 -" "correct 0 -" "clear 0 -" "give $h2"; do
  expect 1 "held-back: not a worktree (${ha%% *})" H $ha /dev/null
  expect 2 "held-back: no worktree (${ha%% *})" H $ha
done
for ha in "" drop status release "release 0" "release 2 x" "check 2" "check 2 x" "check $h2 other $hb/w $hb" "check $h2 review $hb/w" "check 0 $hz" "check 02 $hz"; do
  expect 2 "held-back: usage ($ha)" H $ha
done

"$src/test-nightly-history.sh" || failed=1
"$src/test-file-lists.sh" || failed=1

[ "$failed" -eq 0 ] && echo "All script tests pass."
exit $failed
