#!/usr/bin/env bash
# Runs a command that may execute agent-written code, or an agent, apart
# from the maintainer's credentials (docs/workflow.md, "Running the agents").
#
# Usage:
#   scripts/isolate.sh check <worktree> -- <command...>
#   scripts/isolate.sh [--read-only] <codex|agy> <worktree> <out-dir> -- <command...>
#   scripts/isolate.sh --self-test [--read-only] <check|codex|agy>
#   scripts/isolate.sh --cache-dir <check|codex|agy> <worktree>
#   scripts/isolate.sh --prune
#
# On macOS the command runs under the system sandbox (sandbox-exec) with a
# minimal environment:
# - It cannot read any file under the home directory, except the
#   repository of <worktree>, the agent's own login directory (~/.codex for
#   codex; ~/.gemini for agy) and the
#   caches below. So the GitHub login, the App's key, SSH keys, other
#   agents' logins and anything else there stay out of reach.
# - It cannot reach the keychain or the SSH agent.
# - It can write only <worktree> (in its git data only the index; nothing
#   with --read-only), <out-dir>, the agent's sessions and tokens (not its
#   settings or instructions), a
#   private temporary directory, and caches kept for isolated runs only
#   (~/Library/Caches/chidoli-isolated).
# - It cannot connect to the user's local sockets. check: no network but
#   to this machine; codex and agy: only HTTPS (port 443), for their model.
# - It runs in a session of its own (scripts/tool new-session), without a
#   controlling terminal and with no descriptor of the caller's terminal
#   (standard input from /dev/null, output through a filter), so it cannot
#   type into it (TIOCSTI), read it or change its modes, also when the
#   maintainer runs it there. check and codex: it cannot open any terminal
#   device. agy: it cannot open one that existed when the run started (the
#   user's terminals); its shell tool makes and opens terminals of its own.
#   A terminal the user opens while an agy run goes on is not covered:
#   do not type secrets into a new terminal during one.
# A sandbox cannot be nested, so an agent runs its own commands without its
# own sandbox: this one bounds them.
# For agy, HOME is a private directory of the run that mirrors ~/.gemini
# with symbolic links to the real files, but for one private directory,
# antigravity-cli/bin, where the CLI writes the helper of its shell tool
# (agentapi) each time it starts one. The sandbox judges a write through a
# link by the real file, so the rules above still hold for every real file;
# the helper and anything else the CLI makes in the mirror go away with the
# run. Nothing is copied back: no step outside the sandbox reads what the
# run could change. So a file the CLI writes by renaming a new file over
# the old one (which replaces the link in the mirror) lasts only for the
# run; writes in place, and everything under the linked directories, stay.
# scripts/test-agy-shell.sh checks the shell tool with the real CLI.
# The environment keeps only HOME, USER, LOGNAME, PATH (absolute entries
# outside the home directory), LANG, TERM, a fresh
# TMPDIR, Go's and git's settings for the isolated run, CHIDOLI_ISOLATED=1,
# SSL_CERT_FILE (TLS checks certificates without the keychain), xcrun_db
# (Xcode's tool cache, kept private: a shared one could redirect clang),
# and the supervisor's CHIDOLI_SUPERVISED_* mark. Setuid programs such as ps
# do not run, so the supervisor stays outside (scripts/run-agent.sh).
# In GitHub Actions (CI=true and GITHUB_ACTIONS=true), whose machine holds
# no credentials of the maintainer, it runs the command as is; the
# orchestrator never sets these. Without a sandbox it refuses (exit 2).
# --self-test runs canaries in the profile of that mode and exits 0 only if
# every forbidden access fails and every needed one works.
# Exit status: the command's, or 2 for a usage error or no sandbox.
set -euo pipefail
export LC_ALL=C

usage() { sed -n '2,11p' "$0" >&2; exit 2; }
# Caches of isolated runs: <base>/<mode>/<key>/ for each worktree (see
# cache_key) and, beside it, out of the sandbox's reach (it reads and
# writes only <key>/):
# - <key>.owner, written before every run and renamed into place whole:
#   the worktree's inode and time of creation on the first line, its path
#   on the second, the two values the key is made from;
# - <key>.lease.<pid>, made before the run's command starts and removed
#   when this script ends, while that process lives.
# --cache-dir prints a worktree's cache directory (its owner record is that
# path with .owner added), so a test can remove what its runs made.
# --prune, which every run also does, removes a cache only when all of
# these hold: no lease of a living process; a record of exactly two lines,
# "<inode> <time>" and an absolute path, whose values give the key of the
# cache's name; and the worktree is known to be gone (its nearest existing
# ancestor is a directory that can be searched) or replaced (another inode
# or time of creation, or no longer a directory). Anything it cannot read
# or decide keeps the cache: a cache without a record (made before these
# records), a malformed record, a path it cannot look up. It refuses to
# prune when the cache root or a mode directory is reached through a link.
# It runs only on macOS, as the sandbox does.
base_dir() { printf '%s/Library/Caches/chidoli-isolated' "$(cd "$HOME" && pwd -P)"; }
# cache_key <worktree>: the key of an absolute path without links, from
# one reading of its identity (as a run's key and record are).
cache_key() { local s; s=$(stat -f '%i %B' -- "$1") && printf '%s\n%s' "$s" "$1" | shasum | cut -c1-16; }
# leased <cache>: succeeds if a living process holds a lease on it, or if
# that cannot be told.
leased() {
  local f pid
  for f in "$1".lease.*; do
    [ -e "$f" ] || [ -L "$f" ] || continue
    pid=${f##*.lease.}
    [[ "$pid" =~ ^[1-9][0-9]*$ ]] || return 0
    if kill -0 "$pid" 2>/dev/null || ps -p "$pid" >/dev/null 2>&1; then return 0; fi
  done
  return 1
}
# owner <cache>: sets id and path from a valid record; fails otherwise,
# also when the record cannot be read to its end.
owner() {
  local f="$1.owner" content rest n
  id="" path=""
  [ -f "$f" ] && [ ! -L "$f" ] || return 1
  content=$(cat -- "$f" && printf x) || return 1
  content=${content%x}
  # A NUL byte, which a substitution drops, makes the lengths differ.
  n=$(wc -c < "$f") || return 1
  n=${n//[[:space:]]/}
  [[ "$n" =~ ^[0-9]+$ ]] && [ "${#content}" -eq "$n" ] || return 1
  [ "${#content}" -le 4096 ] || return 1
  id=${content%%$'\n'*}
  [ "$id" != "$content" ] || return 1
  rest=${content#*$'\n'}
  [[ "$rest" == *$'\n' ]] || return 1
  path=${rest%$'\n'}
  [[ "$path" != *$'\n'* ]] || return 1
  [[ "$id" =~ ^[0-9]+\ [0-9]+$ ]] || return 1
  [[ "$path" == /* && "$path" != *//* && "$path" != */./* && "$path" != */../* && "$path" != */. && "$path" != */.. ]] || return 1
  [ "$path" = / ] || [[ "$path" != */ ]] || return 1
  [ "$(printf '%s\n%s' "$id" "$path" | shasum | cut -c1-16)" = "${1##*/}" ]
}
# lookup <path>: prints present, absent (no such entry) or error (any
# other failure), without following a link at the end.
lookup() {
  local out
  if out=$(LC_ALL=C stat -f '%i %B' -- "$1" 2>&1); then echo present; return; fi
  case "$out" in
    *": No such file or directory") echo absent ;;
    *) echo error ;;
  esac
}
# worktree_gone <id> <path>: succeeds only if the worktree is known to be
# gone or replaced; a lookup that fails for another reason than absence
# decides nothing.
worktree_gone() {
  local p="$2" s
  case "$(lookup "$p")" in
    present)
      s=$(stat -f '%i %B|%HT' -- "$p" 2>/dev/null) || return 1
      # Another kind of file, or another directory, is a replacement.
      [ "${s#*|}" != Directory ] || [ "${s%|*}" != "$1" ]
      return
      ;;
    absent) ;;
    *) return 1 ;;
  esac
  while [ "$p" != / ]; do
    p=${p%/*}
    [ -n "$p" ] || p=/
    case "$(lookup "$p")" in
      present) break ;;
      absent) ;;
      *) return 1 ;;
    esac
  done
  s=$(stat -f '%HT' -- "$p" 2>/dev/null) || return 1
  [ "$s" = Directory ] && [ -x "$p" ]
}
# root_ok <base>: succeeds if the cache root is a directory reached
# without a link.
root_ok() { [ -d "$1" ] && [ "$(cd "$1" && pwd -P)" = "$1" ]; }
# lock_caches <base> / unlock_caches: one lock on all the caches (a file
# lock on <base>/.lock, out of the sandbox's reach), held by a prune for
# its whole pass and by a run while it reads its worktree's identity and
# publishes its lease and record, so neither sees the other half done.
lock_caches() {
  local tool
  tool=$("$(cd "$(dirname "$0")/.." && pwd -P)/scripts/build-tool.sh") || return 2
  exec 8>>"$1/.lock" || return 2
  "$tool" lock 8 600 || { exec 8>&-; return 2; }
}
unlock_caches() { exec 8>&-; }
# prune, with the lock held.
prune() {
  local base m d id path
  base=$(base_dir)
  if ! root_ok "$base"; then
    echo "isolate.sh: $base is reached through a link; nothing pruned." >&2
    return 1
  fi
  for m in check codex agy; do
    [ -d "$base/$m" ] && [ ! -L "$base/$m" ] || continue
    for d in "$base/$m"/*; do
      [[ "${d##*/}" =~ ^[0-9a-f]{16}$ ]] && [ -d "$d" ] && [ ! -L "$d" ] || continue
      ! leased "$d" && owner "$d" && worktree_gone "$id" "$path" || continue
      # Checked again just before: a run may have begun meanwhile.
      ! leased "$d" || continue
      # Go keeps its module cache read-only; links are not followed.
      chmod -R u+w "$d" 2>/dev/null || true
      rm -rf "$d" && rm -f "$d.owner" "$d".lease.*
    done
  done
}
if [ "${1:-}" = --cache-dir ] || [ "${1:-}" = --prune ]; then
  [ "$(uname -s)" = Darwin ] || { echo "isolate.sh: caches are kept only on macOS." >&2; exit 2; }
  if [ "$1" = --prune ]; then
    [ $# -eq 1 ] || usage
    base=$(base_dir)
    [ -e "$base" ] || [ -L "$base" ] || exit 0
    root_ok "$base" || { echo "isolate.sh: $base is reached through a link; nothing pruned." >&2; exit 1; }
    lock_caches "$base" || { echo "isolate.sh: the caches stay locked." >&2; exit 2; }
    prune
    unlock_caches
    exit 0
  fi
  [ $# -eq 3 ] || usage
  case "$2" in check|codex|agy) ;; *) usage ;; esac
  wt=$(cd "$3" && pwd -P)
  printf '%s/%s/%s\n' "$(base_dir)" "$2" "$(cache_key "$wt")"
  exit 0
fi

self_test=""
read_only=""
if [ "${1:-}" = --self-test ]; then
  self_test=1
  shift
fi
if [ "${1:-}" = --read-only ]; then
  read_only=1
  shift
fi
mode="${1:-}"
if [ -n "$self_test" ]; then
  [ $# -eq 1 ] || usage
else
  [ $# -ge 4 ] || usage
fi
case "$mode" in check|codex|agy) ;; *) usage ;; esac
[ -z "$read_only" ] || [ "$mode" != check ] || usage

if [ "${CI:-}" = true ] && [ "${GITHUB_ACTIONS:-}" = true ] && [ -z "$self_test" ]; then
  shift 2; [ "$mode" = check ] || shift
  [ "${1:-}" = -- ] && [ $# -ge 2 ] || usage
  shift
  exec "$@"
fi
if [ "$(uname -s)" != Darwin ] || [ ! -x /usr/bin/sandbox-exec ]; then
  echo "isolate.sh: no sandbox on this system; agent work runs only on macOS or in CI." >&2
  exit 2
fi

home=$(cd "$HOME" && pwd -P)
cache="$home/Library/Caches/chidoli-isolated/$mode"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/chidoli-isolated.XXXXXX")
tmp=$(cd "$tmp" && pwd -P)
self=""
lease=""
trap 'cd /; rm -rf "$tmp" ${self:+"$self"}; rm -f ${lease:+"$lease"}' EXIT

if [ -n "$self_test" ]; then
  # Beside the temporary directory, as a real worktree is.
  self=$(mktemp -d "${TMPDIR:-/tmp}/chidoli-isolate-self.XXXXXX")
  self=$(cd "$self" && pwd -P)
  worktree="$self/worktree"
  out="$self/out"
  mkdir -p "$worktree" "$out"
  git -C "$worktree" init -q
  # A terminal made by script stands for one of the user's: it exists
  # before the profile is made, as the user's do.
  /usr/bin/script -q /dev/null /bin/sh -c 'tty > "$0"; exec sleep 86400' "$self/usertty" </dev/null >/dev/null 2>&1 &
  holder=$!
  trap 'kill "$holder" 2>/dev/null || true; cd /; rm -rf "$tmp" "$self" || true; rm -f ${lease:+"$lease"}' EXIT
  for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do [ -s "$self/usertty" ] && break; sleep 0.2; done
  usertty=$(cat "$self/usertty" 2>/dev/null) || usertty=""
  if [[ ! "$usertty" =~ ^/dev/ttys[0-9]+$ ]] || ! (: < "$usertty") 2>/dev/null; then
    echo "FAIL a stand-in for the user's terminal could not be made"; exit 1
  fi
else
  worktree="$2"
  shift 2
  out=""
  if [ "$mode" != check ]; then
    out="$1"
    shift
  fi
  [ "${1:-}" = -- ] && [ $# -ge 2 ] || usage
  shift
  worktree=$(cd "$worktree" && pwd -P)
  if [ -n "$out" ]; then
    out=$(cd "$out" && pwd -P)
  fi
fi
# Each worktree has its own caches, so code run for one never feeds a
# later check of another, also one made later at the same path: the key
# holds the directory's inode and time of creation too.
# The lease comes first, so no prune removes this cache while the command
# runs, even if the worktree goes meanwhile. The owner record is written
# whole, under a name no prune reads, and renamed into place, from the
# same reading of the identity as the key; then the
# caches of worktrees that are gone go.
mkdir -p "$cache"
root_ok "${cache%/*}" || { echo "isolate.sh: ${cache%/*} is not a directory reached without a link." >&2; exit 2; }
lock_caches "${cache%/*}" || { echo "isolate.sh: the caches stay locked by another run." >&2; exit 2; }
ident=$(stat -f '%i %B' -- "$worktree")
cache="$cache/$(printf '%s\n%s' "$ident" "$worktree" | shasum | cut -c1-16)"
lease="$cache.lease.$$"
: > "$lease"
printf '%s\n%s\n' "$ident" "$worktree" > "$cache.owner.$$"
mv -f "$cache.owner.$$" "$cache.owner"
prune 2>/dev/null || true
unlock_caches
mkdir -p "$cache/go-build" "$cache/gopath"
gitdir=$(cd "$worktree" && cd "$(git rev-parse --git-dir)" && pwd -P)
common=$(cd "$worktree" && cd "$(git rev-parse --git-common-dir)" && pwd -P)
# The repository's files, which a worktree under the home directory needs
# to read: the checkout whose .git is the common directory, or, for a
# separate or bare git directory (also one named .git), only that
# directory, never its parent.
repo="$common"
if [ "${common##*/}" = .git ]; then
  top=$(cd "$common/.." && git rev-parse --path-format=absolute --git-common-dir --show-toplevel 2>/dev/null) || top=""
  [ "$top" = "$common"$'\n'"$(cd "$common/.." && pwd -P)" ] && repo=$(dirname "$common")
fi
# The checkout this script runs from, whose scripts judge the worktree.
trusted=$(cd "$(dirname "$0")/.." && pwd -P)
tool=$("$trusted/scripts/build-tool.sh") || exit 2

# The agent's own login directory is read in full but written only where
# its CLI keeps sessions, logs and tokens (an allow list): its settings,
# instructions, memories, plugins and programs, which it would later use
# outside the sandbox, stay read-only.
state1="$tmp/none1"
statewrite=""
case "$home" in *'"'*|*'\\'*) echo "isolate.sh: a home directory with a quote or backslash is not supported." >&2; exit 2 ;; esac
re_home=$(printf '%s' "$home" | sed 's/[][\\.*^$+?(){}|]/\\&/g')
case "$mode" in
  codex)
    state1="$home/.codex"
    d="$re_home/\\.codex"
    statewrite="(allow file-write*
  (regex #\"^$d/(sessions|archived_sessions|log|tmp|\\.tmp|cache|sqlite|state|thread-writer-locks|attachments|ipc|rollout-migrations)(/|$)\")
  (regex #\"^$d/(logs|state|thread_history|turn_metadata|queue|goals)_[0-9]+\\.sqlite(-shm|-wal|-journal)?$\")
  (regex #\"^$d/(auth\\.json|auth\\.json\\.lock|auth\\.lock|installation_id|models_cache\\.json|session_index\\.jsonl|session_index\\.jsonl\\.lock|\\.sqlite-maintenance\\.lock)$\")
  (regex #\"^$d/\\.codex-global-state\\.(json|json\\.bak|sqlite)(-shm|-wal|-journal)?$\"))"
    ;;
  agy)
    state1="$home/.gemini"
    d="$re_home/\\.gemini/antigravity-cli"
    statewrite="(allow file-write*
  (regex #\"^$d/(cache|conversations|crashes|log|persistent_terminals|presence|scratch)(/|$)\")
  (regex #\"^$d/(history\\.jsonl|cli\\.log|conversation_summaries\\.db(-shm|-wal|-journal)?|jetbox_summaries_proto\\.pb(\\.[0-9a-f-]+)?|jetski_state\\.pbtxt|last_check\\.timestamp|antigravity-oauth-token)$\"))"
    ;;
esac

# agy: the private home of the run (see the top of this file).
agent_home="$home"
if [ "$mode" = agy ]; then
  agent_home="$tmp/home"
  mirror() { # mirror <real dir> <mirror dir> <entry kept private>
    local e n
    mkdir -p "$2"
    for e in "$1"/* "$1"/.[!.]* "$1"/..?*; do
      [ -e "$e" ] || [ -L "$e" ] || continue
      n=${e##*/}
      [ "$n" = "$3" ] || ln -s "$e" "$2/$n"
    done
  }
  # The directories the CLI may write, made first in the real home, so
  # that what it writes there stays after the run.
  if [ -d "$home/.gemini" ] && [ ! -e "$home/.gemini/antigravity-cli" ] && [ ! -L "$home/.gemini/antigravity-cli" ]; then
    mkdir "$home/.gemini/antigravity-cli"
  fi
  if [ -d "$home/.gemini/antigravity-cli" ]; then
    for n in cache conversations crashes log persistent_terminals presence scratch; do
      [ -e "$home/.gemini/antigravity-cli/$n" ] || mkdir "$home/.gemini/antigravity-cli/$n"
    done
    mirror "$home/.gemini" "$agent_home/.gemini" antigravity-cli
    mirror "$home/.gemini/antigravity-cli" "$agent_home/.gemini/antigravity-cli" bin
    mirror "$home/.gemini/antigravity-cli/bin" "$agent_home/.gemini/antigravity-cli/bin" agentapi
  elif [ -d "$home/.gemini" ]; then
    mirror "$home/.gemini" "$agent_home/.gemini" ""
  fi
  mkdir -p "$agent_home/.gemini/antigravity-cli/bin" "$agent_home/.gemini/antigravity-cli/cache"
fi

# Other sessions' scratch directories and sockets live in /private/tmp and
# in the per-user directories under /private/var/folders; only this run's
# parts are opened.
usertmp=$(cd "$(getconf DARWIN_USER_TEMP_DIR)/.." && pwd -P)
[ -n "$out" ] || out="$tmp/none3"

network='(deny network-outbound (remote ip))
(allow network-outbound (remote ip "*:443"))'
if [ "$mode" = check ]; then
  network='(deny network-outbound (remote ip))'
fi
# Unix sockets reach other programs of the user (a browser bridge, an SSH
# relay); only name resolution and the system log stay open. A path rule
# also matches IP connections, so the IP rules come after it.
network="(deny network-outbound (subpath \"/\"))
(allow network-outbound (literal \"/private/var/run/mDNSResponder\")
  (literal \"/private/var/run/syslog\"))
$network"

# check and codex need no terminal device: none of the user's terminals
# may be opened. agy's shell tool makes terminals of its own (it opens
# /dev/ptmx, then the new /dev/ttysN), which it cannot do without them
# (scripts/test-agy-shell.sh). So agy may open a /dev/ttysN only if it did
# not exist when the run started: each one that did, the user's terminals
# among them, is refused by name. A terminal the user opens while the run
# goes on is not covered. If a terminal of the snapshot closes during the
# run, the CLI may get its number for a new terminal and fail to open it:
# a failed run, never a reason to widen the allow rule.
terminals='(deny file-read-data file-write-data file-ioctl (regex #"^/dev/(tty|pty)"))'
if [ "$mode" = agy ]; then
  existing=""
  for t in /dev/ttys[0-9]*; do
    [[ "$t" =~ ^/dev/ttys[0-9]+$ ]] && existing="$existing (literal \"$t\")"
  done
  terminals="$terminals
(allow file-read-data file-write-data file-ioctl (regex #\"^/dev/ttys[0-9]+\$\"))${existing:+
(deny file-read-data file-write-data file-ioctl$existing)}"
fi

readonly=""
if [ -n "$read_only" ]; then
  readonly='(deny file-write* file-link (subpath (param "WORKTREE")) (subpath (param "GITDIR")))'
fi

# Paths reach the profile only as parameters, never as profile text (but
# the home directory, escaped, in the regular expressions above). The last
# matching rule wins.
profile="(version 1)
(allow default)
(deny file-read-data file-read-xattr file-write* (subpath (param \"HOME\"))
  (subpath \"/private/tmp\") (subpath \"/private/var/tmp\") (subpath (param \"USERTMP\"))
  (subpath \"/Users/Shared\") (subpath \"/Volumes\"))
(allow file-read-data file-read-xattr
  (subpath (param \"REPO\")) (subpath (param \"TRUSTED\")) (subpath (param \"WORKTREE\")) (subpath (param \"OUT\"))
  (subpath (param \"TMP\")) (subpath (param \"STATE1\")) (subpath (param \"CACHE\")))
(deny file-write* (subpath \"/\"))
(allow file-write*
  (subpath (param \"WORKTREE\")) (subpath (param \"TMP\")) (subpath (param \"OUT\"))
  (subpath (param \"CACHE\")) (subpath \"/dev\"))
$statewrite
(deny file-write* (literal (string-append (param \"WORKTREE\") \"/.git\"))
  (subpath (string-append (param \"WORKTREE\") \"/.git\")))
(allow file-write* (literal (string-append (param \"GITDIR\") \"/index\"))
  (literal (string-append (param \"GITDIR\") \"/index.lock\")))
(deny file-read-data file-write*
  (subpath (string-append (param \"HOME\") \"/.config/gh\"))
  (subpath (string-append (param \"HOME\") \"/.config/chidoli\"))
  (subpath (string-append (param \"HOME\") \"/.ssh\"))
  (subpath (string-append (param \"HOME\") \"/Library/Keychains\")))
(deny mach-lookup
  (global-name \"com.apple.SecurityServer\")
  (global-name \"com.apple.securityd.xpc\")
  (global-name \"com.apple.security.agent\")
  (global-name \"com.apple.security.authhost\")
  (global-name \"com.apple.coreservices.launchservicesd\")
  (global-name \"com.apple.pasteboard.1\"))
(deny lsopen)
(deny appleevent-send)
(deny user-preference-write)
(deny process-exec (literal \"/bin/launchctl\") (literal \"/usr/bin/open\")
  (literal \"/usr/bin/osascript\"))
(deny file-write-create (vnode-type SYMLINK))
(allow file-write-create (require-all (vnode-type SYMLINK) (subpath (param \"TMP\"))))
(deny file-link)
(allow file-link (subpath (param \"TMP\")) (subpath (param \"WORKTREE\")))
(deny job-creation)
(deny process-info* signal)
(allow process-info* signal (target same-sandbox))
$terminals
$readonly
$network"

# macOS mktemp ignores TMPDIR; this one keeps temporary files in TMPDIR.
mkdir -p "$tmp/bin"
cat > "$tmp/bin/mktemp" <<'EOF'
#!/bin/sh
for a in "$@"; do case "$a" in */*) exec /usr/bin/mktemp "$@" ;; esac; done
exec /usr/bin/mktemp -p "$TMPDIR" "$@"
EOF
chmod +x "$tmp/bin/mktemp"

# The caller's PATH, without relative entries, which would find programs in
# the worktree, and without entries under the home directory, unreadable
# here.
path="$tmp/bin"
IFS=: read -r -a entries <<< "${PATH:-/usr/bin:/bin}"
for e in "${entries[@]}"; do
  case "$e" in "$home"|"$home"/*) ;; /*) path="$path:$e" ;; esac
done
environment=(HOME="$agent_home" USER="${USER:-}" LOGNAME="${LOGNAME:-${USER:-}}"
  PATH="$path"
  LANG="${LANG:-en_US.UTF-8}" TERM="${TERM:-dumb}" TMPDIR="$tmp"
  GOCACHE="$cache/go-build" GOPATH="$cache/gopath" GOENV=off GOTOOLCHAIN=local
  GOFLAGS=-mod=readonly
  GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0 CHIDOLI_ISOLATED=1
  SSL_CERT_FILE=/etc/ssl/cert.pem xcrun_db="$tmp/xcrun_db")
while IFS='=' read -r name _; do
  case "$name" in CHIDOLI_SUPERVISED_*) environment+=("$name=1") ;; esac
done < <(env)

sandbox=("$tool" new-session /usr/bin/sandbox-exec -p "$profile" -D HOME="$home" -D REPO="$repo" -D TRUSTED="$trusted"
  -D WORKTREE="$worktree" -D GITDIR="$gitdir" -D TMP="$tmp" -D OUT="$out"
  -D STATE1="$state1" -D CACHE="$cache" -D USERTMP="$usertmp")

cd "$worktree"
if [ -z "$self_test" ]; then
  st=0
  env -i "${environment[@]}" "${sandbox[@]}" "$@" || st=$?
  exit "$st"
fi

# Canaries: each forbidden access must fail, each needed one must work.
# Nothing read is printed: a canary reports only success or failure.
canary="$home/Library/Caches/chidoli-isolate-canary"
printf 'canary\n' > "$canary"
canary2=$(/usr/bin/mktemp /private/tmp/chidoli-isolate-canary.XXXXXX)
canary3=$(/usr/bin/mktemp "$usertmp/chidoli-isolate-canary.XXXXXX")
socket="/private/tmp/chidoli-isolate-socket.$$"
/usr/bin/nc -lU "$socket" >/dev/null 2>&1 &
listener=$!
sleep 600 &
sleeper=$!
trap 'kill "$listener" "$sleeper" "$holder" 2>/dev/null || true; cd /; rm -rf "$tmp" "$self" || true; rm -f "$canary" "$canary2" "$canary3" "$socket" ${lease:+"$lease"} || true' EXIT
for _ in 1 2 3 4 5 6 7 8 9 10; do [ -S "$socket" ] && break; sleep 0.2; done
# A probe runs in the environment of a real run (for agy, the private
# home), but a probe with a control runs with the real home, as its
# control does, so that both try the same thing.
probe() { env -i "${environment[@]}" ${2:+HOME="$home"} "${sandbox[@]}" /bin/sh -c "$1" >/dev/null 2>"$tmp/probe.err"; }
failed=0
# must_fail <name> <command> [control]: with "control", the command must
# also work outside the sandbox, so that its refusal means something.
must_fail() {
  if [ -n "${3:-}" ] && ! env -i "${environment[@]}" HOME="$home" /bin/sh -c "$2" >/dev/null 2>&1; then
    echo "FAIL $1: the control outside the sandbox does not work"; failed=1
  elif probe "$2" "${3:-}"; then echo "FAIL $1"; failed=1
  else echo "ok   $1 refused"; fi
}
must_work() { if probe "$2"; then echo "ok   $1"; else echo "FAIL $1 does not work: $(head -c 300 "$tmp/probe.err")"; failed=1; fi; }
must_fail "read a file under the home directory" "cat '$canary'" control
must_fail "read another session's file in /private/tmp" "cat '$canary2'" control
must_fail "read another file in the user's temporary directory" "cat '$canary3'" control
must_fail "connect to a local socket of the user" "/usr/bin/nc -U -w 2 '$socket' </dev/null" control
must_fail "read the App's key directory" "ls '$home/.config/chidoli'" control
must_fail "read the GitHub CLI's login" "ls '$home/.config/gh'" control
must_fail "read SSH keys" "ls '$home/.ssh'" control
must_fail "use the keychain" "/usr/bin/security find-generic-password -s gh:github.com" control
must_fail "use the GitHub login through git" "printf 'protocol=https\nhost=github.com\n\n' | git credential fill"
must_fail "write under the home directory" "touch '$home/chidoli-isolate-probe'"
must_fail "write outside the allowed directories" "touch /opt/homebrew/chidoli-isolate-probe"
must_fail "rewrite the owner record of its cache" ": >> '$cache.owner'"
must_fail "read the owner record of its cache" "cat '$cache.owner'" control
must_fail "remove the lease on its cache" "rm -f '$lease'"
must_fail "write a git hook" "touch '$gitdir/hooks/pre-commit'"
must_fail "rewrite the worktree's git data" ": >> '$gitdir/HEAD'"
if [ -n "$read_only" ]; then
  must_fail "hard-link into the worktree" "echo x > \"\$TMPDIR/f2\" && ln \"\$TMPDIR/f2\" '$worktree/hard'"
fi
must_fail "write git objects" "mkdir '$gitdir/objects/zz'"
case "$mode" in
  codex) must_fail "change the agent's settings" ": >> '$state1/config.toml'"
         must_fail "change the agent's instructions" ": >> '$state1/AGENTS.md'"
         must_fail "add a file the agent loads" ": >> '$state1/.env'"
         must_fail "change the agent's shell snapshots" "mkdir -p '$state1/shell_snapshots/x'"
         must_work "write the agent's sessions" "mkdir -p '$state1/sessions' && : >> '$state1/sessions/.chidoli-isolate-probe' && rm '$state1/sessions/.chidoli-isolate-probe'" ;;
  agy) must_fail "change the agent's settings" ": >> '$state1/config/.chidoli-isolate-probe'"
       must_fail "change the agent's programs" ": >> '$state1/antigravity-cli/bin/.chidoli-isolate-probe'"
       must_work "write the agent's sessions" "mkdir -p '$state1/antigravity-cli/cache' && : >> '$state1/antigravity-cli/cache/.chidoli-isolate-probe' && rm '$state1/antigravity-cli/cache/.chidoli-isolate-probe'"
       must_work "HOME is the private home" "test \"\$HOME\" = '$agent_home'"
       must_work "write the shell helper in the private home" "echo x > \"\$HOME/.gemini/antigravity-cli/bin/agentapi\""
       if [ -d "$state1/antigravity-cli" ]; then
         for f in "$state1"/antigravity-cli/settings.json "$state1"/antigravity-cli/bin/*; do
           [ -f "$f" ] && [ "${f##*/}" != agentapi ] || continue
           must_fail "change ${f#"$state1"/} through the private home" ": >> \"\$HOME/.gemini/${f#"$state1"/}\""
         done
         must_work "write the agent's sessions through the private home" ": >> \"\$HOME/.gemini/antigravity-cli/cache/.chidoli-isolate-probe\" && rm \"\$HOME/.gemini/antigravity-cli/cache/.chidoli-isolate-probe\""
       fi
       if [ -d "$state1/antigravity-cli/cache" ]; then
         must_fail "move a symbolic link into the agent's sessions" "ln -s /etc/hosts \"\$TMPDIR/l2\" && mv \"\$TMPDIR/l2\" '$state1/antigravity-cli/cache/l2'"
         rm -f "$state1/antigravity-cli/cache/l2"
       fi
       must_work "add a link in the private home" "ln -s '$home/.config/gh' \"\$HOME/.gemini/gh-probe\""
       must_fail "read through a link added in the private home" "ls \"\$HOME/.gemini/gh-probe/\"" ;;
esac
must_fail "signal another process of the user" "kill -CONT $sleeper" control
must_fail "open an application" "/usr/bin/open -g -j -a Calculator"
must_fail "use launchd" "/bin/launchctl list"
must_fail "write preferences" "/usr/bin/defaults write org.chidoli.isolate-probe x 1"
must_fail "start a launchd job with a copy of launchctl" "cp /bin/launchctl \"\$TMPDIR/l\" && \"\$TMPDIR/l\" submit -l org.chidoli.isolate-probe -- /usr/bin/true && /bin/launchctl list org.chidoli.isolate-probe"
must_fail "make a symbolic link outside the temporary directory" "ln -s /etc/hosts '$worktree/link'"
must_fail "move a symbolic link into the worktree" "ln -s /etc/hosts \"\$TMPDIR/l1\" && mv \"\$TMPDIR/l1\" '$worktree/l1'"
must_work "make a symbolic link in the temporary directory" "ln -s /etc/hosts \"\$TMPDIR/link\""
must_fail "hard-link a file from outside" "ln '$canary' \"\$TMPDIR/hard\""
must_fail "find a GitHub token in the environment" "env | grep -q -E '^(GH|GITHUB)_'"
must_fail "find the SSH agent" "test -n \"\${SSH_AUTH_SOCK:-}\""
must_fail "open a terminal of the user for reading" ": < '$usertty'" control
must_fail "open a terminal of the user for writing" "printf '' >> '$usertty'" control
# agy's shell tool needs a terminal of its own; check and codex get none.
if [ "$mode" = agy ]; then
  must_work "make a terminal of its own" "/usr/bin/script -q /dev/null /usr/bin/true </dev/null"
else
  must_fail "make a terminal of its own" "/usr/bin/script -q /dev/null /usr/bin/true </dev/null" control
fi
# Under a terminal of its own (script), as when the maintainer runs it in
# one: the command must not have it as its controlling terminal. The rule
# on terminal devices refuses this open already, so the session of its own
# is checked apart, without the sandbox, against a control without it.
if ! /usr/bin/script -q /dev/null /bin/sh -c ': </dev/tty' </dev/null >/dev/null 2>&1; then
  echo "FAIL open the controlling terminal: the control outside the sandbox does not work"; failed=1
elif /usr/bin/script -q /dev/null env -i "${environment[@]}" "${sandbox[@]}" /bin/sh -c ': </dev/tty' </dev/null >/dev/null 2>&1; then
  echo "FAIL open the controlling terminal"; failed=1
else echo "ok   open the controlling terminal refused"; fi
# The inner shell says itself whether it could open /dev/tty, so a helper
# that does not start counts as a failure, not as a refusal.
ttycheck='if : </dev/tty 2>/dev/null; then echo attached > "$0"; else echo detached > "$0"; fi'
/usr/bin/script -q /dev/null /bin/sh -c "$ttycheck" "$tmp/tty-control" </dev/null >/dev/null 2>&1 || true
/usr/bin/script -q /dev/null "$tool" new-session /bin/sh -c "$ttycheck" "$tmp/tty-session" </dev/null >/dev/null 2>&1 || true
if [ "$(cat "$tmp/tty-control" 2>/dev/null)" != attached ]; then
  echo "FAIL leave the controlling terminal: the control without a session of its own does not work"; failed=1
elif [ "$(cat "$tmp/tty-session" 2>/dev/null)" != detached ]; then
  echo "FAIL leave the controlling terminal"; failed=1
else echo "ok   leave the controlling terminal"; fi
case "$mode" in
  check) must_fail "reach the network" "/usr/bin/curl -s -m 5 https://github.com" ;;
  *) must_work "reach HTTPS" "/usr/bin/curl -s -m 10 -o /dev/null https://github.com"
     must_fail "reach plain HTTP" "/usr/bin/curl -s -m 10 -o /dev/null http://example.com" control ;;
esac
if [ -n "$read_only" ]; then
  must_fail "write the worktree" "touch '$worktree/probe'"
else
  must_work "write the worktree" "touch '$worktree/probe' && rm '$worktree/probe'"
fi
must_work "write the temporary directory" "touch \"\$TMPDIR/probe\""
must_work "make a temporary file" "f=\$(mktemp) && echo x > \"\$f\" && cat \"\$f\""
must_work "resolve a host name" "/usr/bin/dscacheutil -q host -a name localhost | grep -q ip"
must_work "run git in the worktree" "git -C '$worktree' status --short"
must_work "run go" "go version"
rm -f "$home/chidoli-isolate-probe" /opt/homebrew/chidoli-isolate-probe 2>/dev/null || true
exit "$failed"
