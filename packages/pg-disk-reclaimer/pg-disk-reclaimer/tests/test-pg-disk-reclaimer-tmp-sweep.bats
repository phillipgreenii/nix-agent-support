#!/usr/bin/env bats
# Tests for pgdr-tmp-sweep.bash, the guarded idle sweep behind the registry items
# build-tmp and claude-code-tmp (bead pg2-rym7f, packet B of the build_tmp
# design in pg2-2qirl, decisions D3-D7, D13).
#
# Hermetic: every sweep runs against a throwaway root made with mktemp (a short
# path, because unix sockets are limited to 104 bytes) that carries the marker
# and mode 0700. The REAL find, rm, mv, ps and lsof are used; the only stand-ins
# are PATH shims that make ps or lsof fail, which is the thing being tested. The
# real build_tmp and claude_code_tmp are never touched.
#
# The library under test is $PGDR_TMP_SWEEP_LIB when set (the mutation proofs
# point it at a mutated copy), else the file next to the package.
#
# Toolchains: the suite runs against whatever find/rm/ps are first on PATH. The
# nix sandbox is GNU-only; on macOS run it twice (GNU coreutils first, then
# PATH=/usr/bin:/bin:/usr/sbin:/sbin:... for the BSD tools). One test below also
# re-runs a compact scenario with the BSD tools first when they exist.
bats_require_minimum_version 1.5.0

load 'sweep-tools'
load 'hermetic'

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)"
  fi
  # The sweeps run the real find/rm/mv against throwaway roots under FX (hermetic by
  # construction); the environment is isolated too (tests/hermetic.bash), in a
  # directory apart from FX so no sweep root can contain it. The harness variable
  # PGDR_TMP_SWEEP_LIB read on the next line survives isolation on purpose.
  ENVROOT="$(mktemp -d)"
  pgdr_test_isolate "$ENVROOT"
  pgdr_test_assert_hermetic "$ENVROOT"
  # The nix check exports the package's pinned lsof, and the pin wins over PATH, so the
  # PATH shims that make lsof fail would never run. The pin has its own tests below.
  unset PGDR_TOOL_LSOF
  LIB="${PGDR_TMP_SWEEP_LIB:-$SCRIPTS_DIR/pgdr-tmp-sweep.bash}"
  FX="$(mktemp -d /tmp/pgts.XXXXXX 2>/dev/null || mktemp -d)"
  FX="$(cd -P "$FX" && pwd -P)"
  SHIM="$FX/shim"
  mkdir -p "$SHIM"
  PIDS="$FX/pids"
  : >"$PIDS"
}

teardown() {
  local p
  if [[ -f ${PIDS:-} ]]; then
    while read -r p; do
      [[ -n $p ]] && kill "$p" 2>/dev/null || true
    done <"$PIDS"
  fi
  chmod -R u+rwx "$FX" 2>/dev/null || true
  rm -rf "$FX" "${ENVROOT:-}"
}

# ----- helpers ----------------------------------------------------------------

need_ps() {
  pgdr_require_sweep_tools
}

# need_python: skip a test whose live-process fixture is a python3 holder when the
# host PATH has no python3 (the nix check provides it; a bare host hook run may not).
need_python() {
  command -v python3 >/dev/null || skip "python3 is not on PATH"
}

# ts_ago MINUTES: a touch -t timestamp MINUTES ago (GNU date, else BSD date).
ts_ago() {
  local e
  e=$(($(date +%s) - $1 * 60))
  if ! date -d "@$e" +%Y%m%d%H%M.%S 2>/dev/null; then
    date -r "$e" +%Y%m%d%H%M.%S
  fi
}

# age PATH MINUTES: set the mtime of PATH and of everything under it (so age a
# parent BEFORE the children that must differ).
age() {
  local ts
  ts="$(ts_ago "$2")"
  find "$1" -exec touch -h -t "$ts" {} +
}

# mkroot [basename] [marker]: a fresh root with the marker and mode 0700 -> ROOT
mkroot() {
  local b="${1:-build_tmp}" m="${2:-.build-tmp-root}"
  ROOT="$FX/$b"
  mkdir -m 0700 "$ROOT"
  : >"$ROOT/$m"
  chmod 0700 "$ROOT"
}

# sweep MODE ROOT MARKER BASE MIN DEPTH LIVENESS: run the library under
# set -euo pipefail (the CLI wrapper's own mode). SWEEP_PATH overrides PATH.
sweep() {
  run env PATH="${SWEEP_PATH:-$PATH}" "$BASH" -c 'set -euo pipefail; . "$1"; shift; pgdr_tmp_sweep "$@"' _ "$LIB" "$@"
}
bsweep() { sweep "$1" "$ROOT" .build-tmp-root build_tmp "$2" 1 none; }
csweep() { sweep "$1" "$ROOT" .claude-code-tmp-root claude_code_tmp "$2" 3 claude-session; }

# refute CMD...: fails the test when CMD succeeds (a bare `! cmd` does not trip
# errexit in bats, so it would silently pass).
refute() {
  if "$@"; then
    return 1
  fi
}

flat() {
  local s="$1"
  printf '%s' "${s//$'\n'/\\n}"
}
listed() { grep -qxF -- "would remove: $(flat "$1")" <<<"$output"; }
removed() { grep -qxF -- "removed: $(flat "$1")" <<<"$output"; }

# holder: a process that just waits (python3: ps shows its full argv, unlike
# `exec -a` on a coreutils multi-call binary).
holder() { exec python3 -I -c 'import time; time.sleep(300)' "$@"; }

# spawn TEXT: a live process whose argv contains TEXT.
spawn() {
  (holder "$1") >/dev/null 2>&1 &
  echo $! >>"$PIDS"
  for _ in $(seq 1 300); do
    [[ "$(ps -axww -o command= 2>/dev/null)" == *"$1"* ]] && return 0
  done
  return 1
}

# mksock PATH: a unix socket file at PATH that outlives its creator.
mksock() {
  python3 -I -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.bind(sys.argv[1])' "$1"
}

shim() { # shim NAME BODY: an executable PATH shim
  printf '#!/bin/sh\n%s\n' "$2" >"$SHIM/$1"
  chmod +x "$SHIM/$1"
}

uuid() { printf '%08x-0000-4000-8000-%012x\n' "$1" "$1"; }

# ----- the library itself -----------------------------------------------------

@test "the library passes shellcheck" {
  command -v shellcheck >/dev/null
  shellcheck -s bash -e SC1091 "$LIB"
}

@test "the library is bash 3.2 and set -u friendly: sourcing under set -euo pipefail defines the entry point" {
  run env "$BASH" -c 'set -euo pipefail; . "$1"; declare -F pgdr_tmp_sweep >/dev/null' _ "$LIB"
  [ "$status" -eq 0 ]
}

# ----- build-tmp (depth 1) removal -------------------------------------------

@test "build-tmp: an old directory, regular file, dot-entry and empty directory are removed; the marker stays" {
  need_ps
  mkroot
  mkdir "$ROOT/olddir" "$ROOT/.dotdir" "$ROOT/emptydir"
  : >"$ROOT/olddir/f"
  : >"$ROOT/oldfile"
  : >"$ROOT/.dotfile"
  age "$ROOT/olddir" 1500
  age "$ROOT/.dotdir" 1500
  age "$ROOT/emptydir" 1500
  age "$ROOT/oldfile" 1500
  age "$ROOT/.dotfile" 1500
  age "$ROOT/.build-tmp-root" 100000
  bsweep apply 1440
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/olddir" ]
  [ ! -e "$ROOT/.dotdir" ]
  [ ! -e "$ROOT/emptydir" ]
  [ ! -e "$ROOT/oldfile" ]
  [ ! -e "$ROOT/.dotfile" ]
  [ -f "$ROOT/.build-tmp-root" ]
  removed "$ROOT/olddir"
  removed "$ROOT/.dotfile"
}

@test "build-tmp: names with spaces, a newline and a leading dash are handled" {
  need_ps
  mkroot
  local nl=$'nl\nname'
  mkdir "$ROOT/with space" "$ROOT/$nl" "$ROOT/-dash" "$ROOT/--"
  : >"$ROOT/with space/f"
  : >"$ROOT/$nl/f"
  : >"$ROOT/-dash/f"
  age "$ROOT/with space" 1500
  age "$ROOT/$nl" 1500
  age "$ROOT/-dash" 1500
  age "$ROOT/--" 1500
  bsweep dry 1440
  [ "$status" -eq 0 ]
  listed "$ROOT/with space"
  listed "$ROOT/$nl"
  listed "$ROOT/-dash"
  listed "$ROOT/--"
  [ -d "$ROOT/-dash" ]
  bsweep apply 1440
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/with space" ]
  [ ! -e "$ROOT/$nl" ]
  [ ! -e "$ROOT/-dash" ]
  [ ! -e "$ROOT/--" ]
}

@test "build-tmp: the dry run lists exactly what the real run removes, and removes nothing" {
  need_ps
  mkroot
  mkdir "$ROOT/a" "$ROOT/b" "$ROOT/fresh"
  : >"$ROOT/a/f"
  : >"$ROOT/c"
  age "$ROOT/a" 1500
  age "$ROOT/b" 1500
  age "$ROOT/c" 1500
  bsweep dry 1440
  [ "$status" -eq 0 ]
  local dry
  dry="$(grep '^would remove: ' <<<"$output" | sed 's/^would remove: //' | sort)"
  [ -d "$ROOT/a" ] && [ -d "$ROOT/b" ] && [ -f "$ROOT/c" ]
  bsweep apply 1440
  [ "$status" -eq 0 ]
  local real
  real="$(grep '^removed: ' <<<"$output" | sed 's/^removed: //' | sort)"
  [ -n "$dry" ]
  [ "$dry" = "$real" ]
  [ -d "$ROOT/fresh" ]
}

# ----- build-tmp skip list (D9a) ----------------------------------------------

@test "build-tmp: a top-level claude-* entry survives at both levels, dry and real, while a sibling of the same age goes" {
  need_ps
  local minutes
  for minutes in 1440 60; do
    rm -rf "$FX/build_tmp"
    mkroot
    mkdir -p "$ROOT/claude-501/proj/sess/scratchpad" "$ROOT/sibling"
    : >"$ROOT/claude-501/proj/sess/scratchpad/f"
    : >"$ROOT/sibling/f"
    age "$ROOT/claude-501" 100000
    age "$ROOT/sibling" 100000
    bsweep dry "$minutes"
    [ "$status" -eq 0 ]
    listed "$ROOT/sibling"
    refute grep -F "claude-501" <<<"$output"
    bsweep apply "$minutes"
    [ "$status" -eq 0 ]
    [ ! -e "$ROOT/sibling" ]
    [ -f "$ROOT/claude-501/proj/sess/scratchpad/f" ]
  done
}

# ----- the shared GOCACHE exemption --------------------------------------------

@test "build-tmp: the shared GOCACHE under the top-level shared entry survives an idle sweep at both levels while an ordinary idle sibling goes" {
  need_ps
  local minutes
  for minutes in 1440 60; do
    rm -rf "$FX/build_tmp"
    mkroot
    mkdir -p "$ROOT/shared/go-build/ab" "$ROOT/sibling"
    : >"$ROOT/shared/go-build/ab/entry-a"
    : >"$ROOT/shared/go-build/README"
    : >"$ROOT/sibling/f"
    age "$ROOT/shared" 100000
    age "$ROOT/sibling" 100000
    bsweep dry "$minutes"
    [ "$status" -eq 0 ]
    listed "$ROOT/sibling"
    refute grep -F "shared" <<<"$output"
    bsweep apply "$minutes"
    [ "$status" -eq 0 ]
    [ ! -e "$ROOT/sibling" ]
    [ -f "$ROOT/shared/go-build/ab/entry-a" ]
    [ -f "$ROOT/shared/go-build/README" ]
  done
}

@test "build-tmp: only the top-level entry named shared is exempt, a nested or look-alike name is swept" {
  need_ps
  mkroot
  mkdir -p "$ROOT/other/shared" "$ROOT/shared2" "$ROOT/shared/go-build"
  : >"$ROOT/other/shared/f"
  : >"$ROOT/shared2/f"
  : >"$ROOT/shared/go-build/keep"
  age "$ROOT/other" 100000
  age "$ROOT/shared2" 100000
  age "$ROOT/shared" 100000
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/other" ]
  [ ! -e "$ROOT/shared2" ]
  [ -f "$ROOT/shared/go-build/keep" ]
}

# ----- build-tmp keeps --------------------------------------------------------

@test "build-tmp: an entry holding one fresh file is kept whole, and so is an entry whose own mtime is fresh" {
  need_ps
  mkroot
  mkdir "$ROOT/mixed" "$ROOT/freshdir"
  : >"$ROOT/mixed/old"
  : >"$ROOT/mixed/new"
  age "$ROOT/mixed/old" 100000
  age "$ROOT/mixed" 100000
  touch "$ROOT/mixed/new"
  age "$ROOT/freshdir" 1 # own mtime fresh, nothing inside
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ -f "$ROOT/mixed/old" ]
  [ -f "$ROOT/mixed/new" ]
  [ -d "$ROOT/freshdir" ]
}

@test "build-tmp: an entry containing a unix socket is kept however old; a FIFO too" {
  need_python
  need_ps
  command -v python3 >/dev/null
  mkroot
  mkdir "$ROOT/sockent" "$ROOT/fifoent" "$ROOT/plain"
  mksock "$ROOT/sockent/s"
  mkfifo "$ROOT/fifoent/p"
  : >"$ROOT/plain/f"
  age "$ROOT/sockent" 100000
  age "$ROOT/fifoent" 100000
  age "$ROOT/plain" 100000
  bsweep dry 60
  [ "$status" -eq 0 ]
  listed "$ROOT/plain"
  refute listed "$ROOT/sockent"
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ -S "$ROOT/sockent/s" ]
  [ -p "$ROOT/fifoent/p" ]
  [ ! -e "$ROOT/plain" ]
}

@test "build-tmp: a symlink entry is not followed and its target is untouched" {
  need_ps
  mkroot
  mkdir -p "$FX/outside/data"
  : >"$FX/outside/data/f"
  age "$FX/outside" 100000
  ln -s "$FX/outside" "$ROOT/link"
  touch -h -t "$(ts_ago 100000)" "$ROOT/link"
  bsweep dry 60
  [ "$status" -eq 0 ]
  refute listed "$ROOT/link"
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ -L "$ROOT/link" ]
  [ -f "$FX/outside/data/f" ]
}

@test "build-tmp: an entry whose absolute path is in a live process's argv is kept" {
  need_python
  need_ps
  mkroot
  mkdir "$ROOT/inuse" "$ROOT/idle"
  : >"$ROOT/inuse/x"
  age "$ROOT/inuse" 100000
  age "$ROOT/idle" 100000
  spawn "$ROOT/inuse/x"
  bsweep dry 60
  [ "$status" -eq 0 ]
  refute listed "$ROOT/inuse"
  listed "$ROOT/idle"
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ -f "$ROOT/inuse/x" ]
  [ ! -e "$ROOT/idle" ]
}

@test "build-tmp: an entry that is a live process's cwd is kept" {
  need_python
  need_ps
  mkroot
  mkdir "$ROOT/cwdent" "$ROOT/idle"
  age "$ROOT/cwdent" 100000
  age "$ROOT/idle" 100000
  (cd "$ROOT/cwdent" && holder) >/dev/null 2>&1 &
  echo $! >>"$PIDS"
  for _ in $(seq 1 300); do
    [[ "$(lsof -n -w -d cwd -Fn 2>/dev/null)" == *$'\n'"n$ROOT/cwdent"$'\n'* ]] && break
  done
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ -d "$ROOT/cwdent" ]
  [ ! -e "$ROOT/idle" ]
}

# ----- idleness boundary ------------------------------------------------------

@test "idleness boundary at level 1 (1440 min): 23 h is kept, 25 h is removed" {
  need_ps
  mkroot
  mkdir "$ROOT/h23" "$ROOT/h25"
  age "$ROOT/h23" $((23 * 60))
  age "$ROOT/h25" $((25 * 60))
  bsweep apply 1440
  [ "$status" -eq 0 ]
  [ -d "$ROOT/h23" ]
  [ ! -e "$ROOT/h25" ]
}

@test "idleness boundary at level 3 (60 min): 59 min is kept, 61 min is removed" {
  need_ps
  mkroot
  mkdir "$ROOT/m59" "$ROOT/m61"
  age "$ROOT/m59" 59
  age "$ROOT/m61" 61
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ -d "$ROOT/m59" ]
  [ ! -e "$ROOT/m61" ]
}

@test "the minutes parameter moves the boundary" {
  need_ps
  mkroot
  mkdir "$ROOT/e"
  age "$ROOT/e" 100
  bsweep dry 120
  refute listed "$ROOT/e"
  bsweep dry 90
  listed "$ROOT/e"
}

# ----- fail closed ------------------------------------------------------------

@test "fail closed: a failing ps, an empty ps, a failing lsof and an empty lsof each abort non-zero and delete nothing" {
  need_ps
  mkroot
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  local cmd body
  for cmd in ps lsof; do
    # failing with no output, succeeding with no output, and failing AFTER printing
    for body in 'exit 3' 'exit 0' 'echo n/x; exit 3'; do
      rm -f "$SHIM"/*
      shim "$cmd" "$body"
      SWEEP_PATH="$SHIM:$PATH" bsweep apply 60
      [ "$status" -ne 0 ]
      [ -d "$ROOT/sentinel" ]
      SWEEP_PATH="$SHIM:$PATH" bsweep dry 60
      [ "$status" -ne 0 ]
    done
  done
}

@test "fail closed: the claude-session capture of lsof also aborts when lsof fails, with or without output" {
  need_ps
  mkroot claude_code_tmp .claude-code-tmp-root
  mkdir -p "$ROOT/claude-1/p/s"
  age "$ROOT/claude-1" 100000
  local body
  for body in 'exit 3' 'exit 0' 'echo n/x; exit 3'; do
    shim lsof "$body"
    SWEEP_PATH="$SHIM:$PATH" csweep apply 60
    [ "$status" -ne 0 ]
    [ -d "$ROOT/claude-1/p/s" ]
  done
}

# ----- the root guard (D5) ----------------------------------------------------

# Every refusal below returns 2 and leaves a sentinel entry intact.
@test "root guard: an empty root, a relative root and a missing root are refused" {
  need_ps
  mkroot
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  sweep apply "" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"empty"* ]]
  cd "$FX"
  sweep apply build_tmp .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"not an absolute path"* ]]
  sweep apply "$FX/nowhere/build_tmp" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [ -d "$ROOT/sentinel" ]
}

@test "root guard: / and shallow roots are refused (pure check)" {
  run env "$BASH" -c 'set -euo pipefail; . "$1"
    for p in / /Volumes /tmp /private /private/tmp /a /a/b "" ; do
      pgdr_tmp_root_forbidden "$p" || { echo "NOT forbidden: $p"; exit 1; }
    done
    for p in /a/b/c /Volumes/x/build_tmp /private/var/folders/x/build_tmp; do
      HOME=/nonexistent pgdr_tmp_root_forbidden "$p" && { echo "forbidden: $p"; exit 1; }
    done
    exit 0' _ "$LIB"
  [ "$status" -eq 0 ]
}

@test "root guard: the real / is refused end to end" {
  need_ps
  sweep apply / .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"forbidden or too shallow"* ]] || [[ $output == *"basename"* ]] || [[ $output == *"not owned"* ]]
}

@test "root guard: HOME itself and an ancestor of HOME are refused" {
  need_ps
  mkroot
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  HOME="$ROOT" sweep apply "$ROOT" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"forbidden"* ]]
  mkdir "$ROOT/home"
  HOME="$ROOT/home" sweep apply "$ROOT" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"forbidden"* ]]
  [ -d "$ROOT/sentinel" ]
}

@test "root guard: a symlinked root is refused" {
  need_ps
  mkroot
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  ln -s "$ROOT" "$FX/link_build_tmp"
  sweep apply "$FX/link_build_tmp" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"symlink"* ]]
  ln -s "$ROOT" "$FX/build_tmp_link"
  sweep apply "$FX/build_tmp_link/" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [ -d "$ROOT/sentinel" ]
}

@test "root guard: a root reached through a symlinked PARENT is swept at its physical path" {
  need_ps
  mkroot
  mkdir "$ROOT/old"
  age "$ROOT/old" 100000
  ln -s "$FX" "$FX/viaparent"
  sweep apply "$FX/viaparent/build_tmp" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/old" ]
  [[ $output == *"removed: $ROOT/old"* ]]
}

@test "root guard: a missing marker is refused and a sibling-repo-shaped directory is never swept" {
  need_ps
  mkroot
  rm "$ROOT/.build-tmp-root"
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  bsweep apply 60
  [ "$status" -eq 2 ]
  [[ $output == *"marker"* ]]
  [ -d "$ROOT/sentinel" ]
  # a directory that looks like a sibling repository directory, user-owned, 0700, deep
  # enough, and the basename its caller asserts, but WITHOUT a marker
  mkdir -p "$FX/gitrepos/phillipg" && chmod 0700 "$FX/gitrepos/phillipg"
  mkdir -p "$FX/gitrepos/phillipg/repo/.git"
  age "$FX/gitrepos/phillipg" 100000
  sweep apply "$FX/gitrepos/phillipg" .build-tmp-root phillipg 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"marker"* ]]
  [ -d "$FX/gitrepos/phillipg/repo/.git" ]
  # a marker that is a symlink does not count
  ln -s "$FX/gitrepos/phillipg/repo" "$FX/gitrepos/phillipg/.build-tmp-root"
  sweep apply "$FX/gitrepos/phillipg" .build-tmp-root phillipg 60 1 none
  [ "$status" -eq 2 ]
  [ -d "$FX/gitrepos/phillipg/repo/.git" ]
}

@test "root guard: a wrong mode is refused" {
  need_ps
  mkroot
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  chmod 0755 "$ROOT"
  bsweep apply 60
  [ "$status" -eq 2 ]
  [[ $output == *"0700"* ]]
  chmod 0770 "$ROOT"
  bsweep apply 60
  [ "$status" -eq 2 ]
  chmod 0500 "$ROOT"
  bsweep apply 60
  [ "$status" -eq 2 ]
  chmod 0700 "$ROOT"
  [ -d "$ROOT/sentinel" ]
}

@test "root guard: a wrong basename is refused" {
  need_ps
  mkroot other
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  sweep apply "$ROOT" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [[ $output == *"basename"* ]]
  [ -d "$ROOT/sentinel" ]
}

@test "root guard: a root the user does not own is refused (a real root-owned directory, and the ownership seam)" {
  need_ps
  local d found=""
  for d in /usr/bin /usr/lib /usr/libexec /nix/store /etc/ssh /usr/share; do
    if [ -d "$d" ] && [ ! -O "$d" ]; then
      found="$d"
      break
    fi
  done
  if [[ -n $found ]]; then
    sweep apply "$found" .build-tmp-root "${found##*/}" 60 1 none
    [ "$status" -eq 2 ]
    [[ $output == *"not owned"* ]]
  fi
  mkroot
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  run env "$BASH" -c 'set -euo pipefail; . "$1"; pgdr_tmp_owned() { return 1; }; pgdr_tmp_sweep apply "$2" .build-tmp-root build_tmp 60 1 none' _ "$LIB" "$ROOT"
  [ "$status" -eq 2 ]
  [[ $output == *"not owned"* ]]
  [ -d "$ROOT/sentinel" ]
}

@test "root guard: invalid parameters are refused" {
  need_ps
  mkroot
  mkdir "$ROOT/sentinel"
  age "$ROOT/sentinel" 100000
  sweep sweep "$ROOT" .build-tmp-root build_tmp 60 1 none
  [ "$status" -eq 2 ]
  sweep apply "$ROOT" .build-tmp-root build_tmp 0 1 none
  [ "$status" -eq 2 ]
  sweep apply "$ROOT" .build-tmp-root build_tmp abc 1 none
  [ "$status" -eq 2 ]
  sweep apply "$ROOT" .build-tmp-root build_tmp 60 2 none
  [ "$status" -eq 2 ]
  sweep apply "$ROOT" .build-tmp-root build_tmp 60 1 bogus
  [ "$status" -eq 2 ]
  sweep apply "$ROOT" ../x build_tmp 60 1 none
  [ "$status" -eq 2 ]
  [ -d "$ROOT/sentinel" ]
}

# ----- marker, quarantine ------------------------------------------------------

@test "the marker survives a sweep that is otherwise idle past the cutoff, and the next run still passes the guard" {
  need_ps
  mkroot
  mkdir "$ROOT/old"
  age "$ROOT/old" 100000
  age "$ROOT/.build-tmp-root" 100000
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ -f "$ROOT/.build-tmp-root" ]
  [ ! -e "$ROOT/old" ]
  bsweep apply 60
  [ "$status" -eq 0 ]
  rm -rf "$FX/claude_code_tmp"
  mkroot claude_code_tmp .claude-code-tmp-root
  age "$ROOT/.claude-code-tmp-root" 100000
  csweep apply 60
  [ "$status" -eq 0 ]
  [ -f "$ROOT/.claude-code-tmp-root" ]
  csweep apply 60
  [ "$status" -eq 0 ]
}

@test "a leftover .sweeping.* is removed at the start of the next sweep, fresh or old, and is never itself a candidate" {
  need_ps
  mkroot
  mkdir -p "$ROOT/.sweeping.1.1.gone/inner" "$ROOT/.sweeping.2.2.fresh"
  age "$ROOT/.sweeping.1.1.gone" 100000
  bsweep dry 60
  [ "$status" -eq 0 ]
  listed "$ROOT/.sweeping.1.1.gone"
  listed "$ROOT/.sweeping.2.2.fresh"
  [ -d "$ROOT/.sweeping.1.1.gone" ]
  bsweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/.sweeping.1.1.gone" ]
  [ ! -e "$ROOT/.sweeping.2.2.fresh" ]
  [ -f "$ROOT/.build-tmp-root" ]
}

@test "a sweep killed between the quarantine rename and the removal leaves a depth-1 .sweeping.* that the next run cleans" {
  need_ps
  mkroot claude_code_tmp .claude-code-tmp-root
  mkdir -p "$ROOT/claude-1/proj/sess/scratchpad"
  : >"$ROOT/claude-1/proj/sess/scratchpad/f"
  age "$ROOT/claude-1" 100000
  shim rm 'kill -KILL "$PPID"; exit 1'
  SWEEP_PATH="$SHIM:$PATH" csweep apply 60
  [ "$status" -ne 0 ]
  # the unit was renamed to depth 1 of the root and the original is gone
  local q
  q="$(find "$ROOT" -mindepth 1 -maxdepth 1 -name '.sweeping.*' -print)"
  [ -n "$q" ]
  [ ! -e "$ROOT/claude-1/proj/sess" ]
  [ -f "$q/scratchpad/f" ]
  rm -f "$SHIM/rm"
  csweep apply 60
  [ "$status" -eq 0 ]
  [ -z "$(find "$ROOT" -mindepth 1 -maxdepth 1 -name '.sweeping.*' -print)" ]
}

@test "a unit that becomes active between the quarantine rename and the re-check is moved back and kept" {
  need_ps
  mkroot
  mkdir "$ROOT/busy"
  : >"$ROOT/busy/f"
  age "$ROOT/busy" 100000
  real_mv="$(command -v mv)"
  shim mv "for a in \"\$@\"; do last=\$a; done; if [ ! -e \"$FX/mv-once\" ]; then : >\"$FX/mv-once\"; $real_mv \"\$@\" && : >\"\$last/late\"; else exec $real_mv \"\$@\"; fi"
  SWEEP_PATH="$SHIM:$PATH" bsweep apply 60
  [ "$status" -eq 0 ]
  [ -f "$ROOT/busy/late" ]
  [ -f "$ROOT/busy/f" ]
  [ -z "$(find "$ROOT" -mindepth 1 -maxdepth 1 -name '.sweeping.*' -print)" ]
}

# ----- ownership and failures (D6) ---------------------------------------------

@test "an entry the user does not own is skipped with a log line and is not a failure" {
  need_ps
  mkroot
  mkdir "$ROOT/notmine" "$ROOT/mine"
  age "$ROOT/notmine" 100000
  age "$ROOT/mine" 100000
  run env "$BASH" -c 'set -euo pipefail; . "$1"
    pgdr_tmp_owned() { case "$1" in */notmine) return 1 ;; *) [ -O "$1" ] ;; esac; }
    pgdr_tmp_sweep apply "$2" .build-tmp-root build_tmp 60 1 none' _ "$LIB" "$ROOT"
  [ "$status" -eq 0 ]
  [[ $output == *"not owned"* ]]
  [ -d "$ROOT/notmine" ]
  [ ! -e "$ROOT/mine" ]
}

@test "an entry that cannot be removed is logged, the sweep continues, and the status is non-zero" {
  need_ps
  [ "$(id -u)" -ne 0 ] || skip "root ignores file modes"
  mkroot
  mkdir "$ROOT/aa_stuck" "$ROOT/zz_fine"
  : >"$ROOT/aa_stuck/f"
  age "$ROOT/aa_stuck" 100000
  age "$ROOT/zz_fine" 100000
  chmod 0555 "$ROOT/aa_stuck"
  bsweep apply 60
  [ "$status" -eq 3 ]
  [[ $output == *"failed:"* ]]
  [ ! -e "$ROOT/zz_fine" ]
  chmod -R u+rwx "$ROOT"
}

# ----- claude-code-tmp (depth 3) -----------------------------------------------

mkclaude() {
  mkroot claude_code_tmp .claude-code-tmp-root
}

@test "claude-code-tmp: a session directory idle past the cutoff is removed with its project directory; just inside it is kept" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/claude-1/proj/oldsess/scratchpad" "$ROOT/claude-1/proj/newsess"
  : >"$ROOT/claude-1/proj/oldsess/scratchpad/f"
  : >"$ROOT/claude-1/proj/newsess/g"
  age "$ROOT/claude-1" 3000
  age "$ROOT/claude-1/proj/newsess" 2800
  csweep apply 2880
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/claude-1/proj/oldsess" ]
  [ -f "$ROOT/claude-1/proj/newsess/g" ]
  # the project directory still holds a kept unit: not removed; neither is claude-1
  [ -d "$ROOT/claude-1/proj" ]
  # level 1 (20160 min) keeps both, and the options drive the boundary
  csweep dry 20160
  refute grep -F "would remove" <<<"$output"
  csweep dry 2700
  listed "$ROOT/claude-1/proj/newsess"
}

@test "claude-code-tmp: structure: the now-empty project directory and an emptied claude-<uid> are rmdir'd, a non-empty one survives" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/claude-1/proj/sess/scratchpad" "$ROOT/claude-2/proj/sess" "$ROOT/claude-2/keep/fresh"
  : >"$ROOT/claude-1/proj/sess/scratchpad/f"
  age "$ROOT/claude-1" 100000
  age "$ROOT/claude-2" 100000
  age "$ROOT/claude-2/keep/fresh" 1
  csweep dry 60
  [ "$status" -eq 0 ]
  listed "$ROOT/claude-1/proj/sess"
  grep -qxF "would rmdir: $ROOT/claude-1/proj" <<<"$output"
  grep -qxF "would rmdir: $ROOT/claude-1" <<<"$output"
  grep -qxF "would rmdir: $ROOT/claude-2/proj" <<<"$output"
  refute grep -F "would rmdir: $ROOT/claude-2/keep" <<<"$output"
  refute grep -qxF "would rmdir: $ROOT/claude-2" <<<"$output"
  csweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/claude-1" ]
  [ ! -e "$ROOT/claude-2/proj" ]
  [ -d "$ROOT/claude-2/keep/fresh" ]
  [ -d "$ROOT/claude-2" ]
  [ -f "$ROOT/.claude-code-tmp-root" ]
}

@test "claude-code-tmp: idle regular files at depth 1, 2 and 3 are removed, fresh ones are kept" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/claude-1/proj/sess" "$ROOT/claude-1/keepdir/sess"
  : >"$ROOT/top.json"
  : >"$ROOT/claude-1/cache-break-state-x.json"
  : >"$ROOT/claude-1/proj/note.out"
  : >"$ROOT/claude-1/proj/sess/leaf.md"
  : >"$ROOT/claude-1/keepdir/fresh.md"
  age "$ROOT/top.json" 100000
  age "$ROOT/claude-1/cache-break-state-x.json" 100000
  age "$ROOT/claude-1/proj" 100000
  age "$ROOT/claude-1/keepdir/sess" 100000
  age "$ROOT/claude-1/keepdir" 100000
  age "$ROOT/claude-1" 100000
  touch "$ROOT/claude-1/keepdir/fresh.md"
  csweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/top.json" ]
  [ ! -e "$ROOT/claude-1/cache-break-state-x.json" ]
  [ ! -e "$ROOT/claude-1/proj/note.out" ]
  [ ! -e "$ROOT/claude-1/proj/sess/leaf.md" ]
  [ -f "$ROOT/claude-1/keepdir/fresh.md" ]
}

@test "claude-code-tmp: symlinks at any depth are never followed and a symlinked unit is skipped" {
  need_ps
  mkclaude
  mkdir -p "$FX/outside/d" "$ROOT/claude-1/proj/sess"
  : >"$FX/outside/d/f"
  age "$FX/outside" 100000
  ln -s "$FX/outside" "$ROOT/lnk1"
  ln -s "$FX/outside" "$ROOT/claude-1/lnk2"
  ln -s "$FX/outside" "$ROOT/claude-1/proj/lnk3"
  ln -s "$FX/outside" "$ROOT/claude-1/proj/sess/lnk4"
  age "$ROOT/claude-1" 100000
  find "$ROOT" -type l -exec touch -h -t "$(ts_ago 100000)" {} +
  csweep apply 60
  [ "$status" -eq 0 ]
  [ -L "$ROOT/lnk1" ]
  [ -L "$ROOT/claude-1/lnk2" ]
  [ -L "$ROOT/claude-1/proj/lnk3" ]
  [ -f "$FX/outside/d/f" ]
  # the session directory holding a symlink is a unit and goes whole (the link, not its target)
  [ ! -e "$ROOT/claude-1/proj/sess" ]
}

@test "claude-code-tmp: a non-uuid depth-3 directory is swept by idleness only" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/bash-edit-diff/abc123/sub"
  : >"$ROOT/bash-edit-diff/abc123/sub/patch"
  age "$ROOT/bash-edit-diff" 100000
  csweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/bash-edit-diff" ]
}

@test "claude-code-tmp: a live session uuid as a whole token in argv keeps the unit, however idle" {
  need_python
  need_ps
  mkclaude
  local live idle
  live="$(uuid 17)"
  idle="$(uuid 18)"
  mkdir -p "$ROOT/claude-1/proj/$live/scratchpad" "$ROOT/claude-1/proj/$idle/scratchpad"
  : >"$ROOT/claude-1/proj/$live/scratchpad/f"
  : >"$ROOT/claude-1/proj/$idle/scratchpad/f"
  age "$ROOT/claude-1" $((30 * 24 * 60))
  spawn "claude --session-id $live --settings x"
  csweep dry 20160
  [ "$status" -eq 0 ]
  refute listed "$ROOT/claude-1/proj/$live"
  listed "$ROOT/claude-1/proj/$idle"
  csweep apply 20160
  [ "$status" -eq 0 ]
  [ -f "$ROOT/claude-1/proj/$live/scratchpad/f" ]
  [ ! -e "$ROOT/claude-1/proj/$idle" ]
}

@test "claude-code-tmp: the uuid token boundary: -x and x- and xx..yy do not count, / and = do" {
  need_python
  need_ps
  mkclaude
  local ua ub uc ud ue uf
  ua="$(uuid 201)" ub="$(uuid 202)" uc="$(uuid 203)" ud="$(uuid 204)" ue="$(uuid 205)" uf="$(uuid 206)"
  local u
  for u in "$ua" "$ub" "$uc" "$ud" "$ue" "$uf"; do
    mkdir -p "$ROOT/claude-1/proj/$u"
  done
  age "$ROOT/claude-1" 100000
  spawn "run $ua-x"
  spawn "run x-$ub"
  spawn "run xx${uc}yy"
  spawn "run /$ud/"
  spawn "run =$ue"
  spawn "run $uf"
  csweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/claude-1/proj/$ua" ]
  [ ! -e "$ROOT/claude-1/proj/$ub" ]
  [ ! -e "$ROOT/claude-1/proj/$uc" ]
  [ -d "$ROOT/claude-1/proj/$ud" ]
  [ -d "$ROOT/claude-1/proj/$ue" ]
  [ -d "$ROOT/claude-1/proj/$uf" ]
}

@test "claude-code-tmp: a unit with an open file held by a live process is kept even though its uuid is not in argv" {
  need_python
  need_ps
  mkclaude
  local u
  u="$(uuid 300)"
  mkdir -p "$ROOT/claude-1/proj/$u/tasks" "$ROOT/claude-1/proj/other"
  : >"$ROOT/claude-1/proj/$u/tasks/out"
  age "$ROOT/claude-1" 100000
  (
    exec 3<"$ROOT/claude-1/proj/$u/tasks/out"
    holder
  ) >/dev/null 2>&1 &
  echo $! >>"$PIDS"
  for _ in $(seq 1 300); do
    [[ "$(lsof -n -w -Fn 2>/dev/null)" == *"$u/tasks/out"* ]] && break
  done
  csweep apply 60
  [ "$status" -eq 0 ]
  [ -f "$ROOT/claude-1/proj/$u/tasks/out" ]
  [ ! -e "$ROOT/claude-1/proj/other" ]
}

@test "claude-code-tmp: an idle unit whose path is in argv is kept (the path guard applies at depth 3)" {
  need_python
  need_ps
  mkclaude
  mkdir -p "$ROOT/claude-1/proj/sess"
  : >"$ROOT/claude-1/proj/sess/f"
  age "$ROOT/claude-1" 100000
  spawn "$ROOT/claude-1/proj/sess/f"
  csweep apply 60
  [ "$status" -eq 0 ]
  [ -f "$ROOT/claude-1/proj/sess/f" ]
}

@test "claude-code-tmp: the dry run lists exactly what the real run removes" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/claude-1/p1/s1" "$ROOT/claude-1/p1/s2" "$ROOT/claude-1/p2/s3"
  : >"$ROOT/claude-1/f.json"
  age "$ROOT/claude-1" 100000
  touch "$ROOT/claude-1/p2/s3/fresh"
  csweep dry 60
  [ "$status" -eq 0 ]
  local dry real
  dry="$(grep -E '^would (remove|rmdir): ' <<<"$output" | sed -E 's/^would (remove|rmdir): /X /' | sort)"
  csweep apply 60
  [ "$status" -eq 0 ]
  real="$(grep -E '^(removed|rmdir): ' <<<"$output" | sed -E 's/^(removed|rmdir): /X /' | sort)"
  [ -n "$dry" ]
  [ "$dry" = "$real" ]
}

# ----- execution model: the real CLI ---------------------------------------------

# A registry with three items, in order: one whose guard fails, one that sweeps
# a real fixture root and succeeds, and an ordinary one.
write_registry() {
  mkdir -p "$FX/xdg/pg-disk-reclaimer"
  local lib="$LIB" good="$ROOT" bad="$FX/gitrepos/phillipg"
  jq -n --arg lib "$lib" --arg good "$good" --arg bad "$bad" --arg fx "$FX" '
    def cmd($mode; $root; $marker; $base):
      ": ; ( . " + ($lib | @sh) + " && pgdr_tmp_sweep " + $mode + " " + ($root | @sh) + " " + $marker + " " + $base + " 60 1 none )";
    [
      { id: "guarded", description: "guard fails", path: $fx, displayCommand: "echo x", sizeCommand: "echo 100",
        variants: [ { aggressiveness: 1, variantDescription: "v",
          dryRunCommand: cmd("dry"; $bad; ".build-tmp-root"; "phillipg"),
          removeCommand: cmd("apply"; $bad; ".build-tmp-root"; "phillipg") } ] },
      { id: "real", description: "sweeps a fixture", path: $good, displayCommand: "echo x", sizeCommand: "echo 4096",
        variants: [ { aggressiveness: 1, variantDescription: "v",
          dryRunCommand: cmd("dry"; $good; ".build-tmp-root"; "build_tmp"),
          removeCommand: cmd("apply"; $good; ".build-tmp-root"; "build_tmp") } ] },
      { id: "other", description: "ordinary", path: $fx, displayCommand: "echo x", sizeCommand: "echo 2048",
        variants: [ { aggressiveness: 1, variantDescription: "v",
          dryRunCommand: "echo other-dry", removeCommand: "echo OTHER-RAN" } ] }
    ]' >"$FX/xdg/pg-disk-reclaimer/registry.json"
}

cli() {
  run env XDG_CONFIG_HOME="$FX/xdg" PATH="${SWEEP_PATH:-$PATH}" "$BASH" -euo pipefail "$SCRIPTS_DIR/pg-disk-reclaimer.sh" "$@"
}

@test "execution model: a failing guard does not exit the CLI, the other items still run, and the total is not clobbered" {
  need_ps
  command -v jq >/dev/null
  mkroot
  mkdir "$ROOT/old"
  age "$ROOT/old" 100000
  mkdir -p "$FX/gitrepos/phillipg/repo" && chmod 0700 "$FX/gitrepos/phillipg"
  write_registry
  cli reclaim --aggressiveness 1 --apply
  # (a) the CLI itself kept going: its own exit status comes from the failed item
  [ "$status" -eq 1 ]
  [[ $output == *"remove command for 'guarded' exited non-zero"* ]]
  # (b) the items after the failure still ran and the total line printed
  [[ $output == *"OTHER-RAN"* ]]
  [ ! -e "$ROOT/old" ]
  [[ $output == *"total reclaimed"* ]]
  # (c) the loop's locals survived: 4096K + 2048K = 6.0M, the failed item excluded
  [[ $output == *"total reclaimed: 6.0M (2 sized, 0 unknown); 1 item(s) failed, excluded from total"* ]]
  [ -d "$FX/gitrepos/phillipg/repo" ]
}

@test "execution model: the default is a dry run and a failing guard there is reported without exiting" {
  need_ps
  command -v jq >/dev/null
  mkroot
  mkdir "$ROOT/old"
  age "$ROOT/old" 100000
  mkdir -p "$FX/gitrepos/phillipg" && chmod 0700 "$FX/gitrepos/phillipg"
  write_registry
  cli reclaim --aggressiveness 1
  [ "$status" -eq 1 ]
  [[ $output == *"would remove: $ROOT/old"* ]]
  [[ $output == *"other-dry"* ]]
  [ -d "$ROOT/old" ]
}

# ----- toolchains ----------------------------------------------------------------

@test "toolchains: the BSD tools first on PATH give the same result (darwin only; the nix sandbox is GNU-only)" {
  need_ps
  if /usr/bin/find --version >/dev/null 2>&1 || [[ ! -x /bin/ps ]]; then
    skip "no BSD userland here"
  fi
  mkroot
  mkdir "$ROOT/old" "$ROOT/fresh" "$ROOT/sp ace"
  : >"$ROOT/old/f"
  age "$ROOT/old" 100000
  age "$ROOT/sp ace" 100000
  SWEEP_PATH="/usr/bin:/bin:/usr/sbin:/sbin" bsweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/old" ]
  [ ! -e "$ROOT/sp ace" ]
  [ -d "$ROOT/fresh" ]
  mkroot claude_code_tmp .claude-code-tmp-root
  mkdir -p "$ROOT/claude-1/p/s"
  age "$ROOT/claude-1" 100000
  SWEEP_PATH="/usr/bin:/bin:/usr/sbin:/sbin" csweep apply 60
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/claude-1" ]
}

# ----- the scheduled launchd job's PATH ---------------------------------------

# jobpath: a PATH like the launchd job's (per-user bin, /run/current-system/sw/bin,
# the nix default bin, /opt/homebrew/bin, /usr/bin, /bin: no /usr/sbin, where macOS
# keeps lsof) built from a directory of symlinks to every tool the sweep needs
# EXCEPT lsof, so the result is the same on a host that has lsof elsewhere.
jobpath() {
  local d="$FX/jobbin" t p
  mkdir -p "$d"
  for t in bash sh ps find rm mv mkdir rmdir sed tr sort grep cat date touch stat id uname head dirname basename; do
    p="$(command -v "$t" 2>/dev/null)" || continue
    [[ $p == /* ]] && ln -sf "$p" "$d/$t"
  done
  JOBPATH="$d:/nonexistent/per-user/bin:/run/current-system/sw/bin:/nix/var/nix/profiles/default/bin:/opt/homebrew/bin:/usr/bin:/bin"
}

@test "job PATH: with lsof off PATH, the pinned PGDR_TOOL_LSOF is used and the sweep gives a result (build-tmp and claude-code-tmp)" {
  need_ps
  local real
  real="$(command -v lsof)"
  jobpath
  [[ -z "$(PATH="$JOBPATH" command -v lsof 2>/dev/null)" ]] || skip "lsof is on the job PATH here"
  mkroot
  : >"$ROOT/oldfile"
  age "$ROOT/oldfile" 1500
  age "$ROOT/.build-tmp-root" 100000
  SWEEP_PATH="$JOBPATH" PGDR_TOOL_LSOF="$real" bsweep dry 1440
  [ "$status" -eq 0 ]
  [[ $output != *"refusing"* ]]
  listed "$ROOT/oldfile"
  mkroot claude_code_tmp .claude-code-tmp-root
  SWEEP_PATH="$JOBPATH" PGDR_TOOL_LSOF="$real" csweep dry 2880
  [ "$status" -eq 0 ]
  [[ $output != *"refusing"* ]]
}

@test "job PATH on macOS: with no pin and lsof only in /usr/sbin, the sweep falls back to /usr/sbin/lsof" {
  need_ps
  [[ -x /usr/sbin/lsof ]] || skip "no BSD userland here: no /usr/sbin/lsof on this host"
  jobpath
  mkroot
  : >"$ROOT/oldfile"
  age "$ROOT/oldfile" 1500
  age "$ROOT/.build-tmp-root" 100000
  run env -u PGDR_TOOL_LSOF PATH="$JOBPATH" "$BASH" -c 'set -euo pipefail; . "$1"; shift; pgdr_tmp_sweep "$@"' _ "$LIB" dry "$ROOT" .build-tmp-root build_tmp 1440 1 none
  [ "$status" -eq 0 ]
  [[ $output != *"refusing"* ]]
  listed "$ROOT/oldfile"
}

@test "claude-code-tmp: many depth-3 units in one directory are judged with a bounded number of find runs, and the verdicts are unchanged" {
  need_ps
  mkclaude
  local i real
  real="$(command -v find)"
  mkdir -p "$ROOT/claude-1/proj"
  for i in $(seq 1 40); do
    mkdir "$ROOT/claude-1/proj/u$i"
    : >"$ROOT/claude-1/proj/u$i/f"
  done
  mkfifo "$ROOT/claude-1/proj/u7/p"
  age "$ROOT/claude-1" 100000
  touch "$ROOT/claude-1/proj/u3/f"
  touch "$ROOT/claude-1/proj/u9"
  # every find run is logged; a per-unit judge would run find several times per unit
  shim find "echo x >>'$FX/find.count'; exec '$real' \"\$@\""
  SWEEP_PATH="$SHIM:$PATH" csweep dry 60
  [ "$status" -eq 0 ]
  [ "$(wc -l <"$FX/find.count")" -le 20 ]
  listed "$ROOT/claude-1/proj/u1"
  listed "$ROOT/claude-1/proj/u40"
  refute listed "$ROOT/claude-1/proj/u3"
  refute listed "$ROOT/claude-1/proj/u7"
  refute listed "$ROOT/claude-1/proj/u9"
  : >"$FX/find.count"
  SWEEP_PATH="$SHIM:$PATH" csweep apply 60
  [ "$status" -eq 0 ]
  # apply re-checks each REMOVED unit once after the quarantine rename (38 here)
  [ "$(wc -l <"$FX/find.count")" -le 60 ]
  [ ! -e "$ROOT/claude-1/proj/u1" ]
  [ -d "$ROOT/claude-1/proj/u3" ]
  [ -p "$ROOT/claude-1/proj/u7/p" ]
  [ -e "$ROOT/claude-1/proj/u9" ]
}

@test "claude-code-tmp: a live process's argv path or open file keeps only its own unit among many in one directory" {
  need_python
  need_ps
  mkclaude
  local i
  mkdir -p "$ROOT/claude-1/proj"
  for i in 1 2 3; do
    mkdir "$ROOT/claude-1/proj/u$i"
    : >"$ROOT/claude-1/proj/u$i/f"
  done
  age "$ROOT/claude-1" 100000
  spawn "$ROOT/claude-1/proj/u2"
  (cd "$ROOT/claude-1/proj/u3" && holder) >/dev/null 2>&1 &
  echo $! >>"$PIDS"
  for _ in $(seq 1 300); do
    lsof -n -w -d cwd -Fn 2>/dev/null | grep -qxF "n$ROOT/claude-1/proj/u3" && break
  done
  csweep dry 60
  [ "$status" -eq 0 ]
  listed "$ROOT/claude-1/proj/u1"
  refute listed "$ROOT/claude-1/proj/u2"
  refute listed "$ROOT/claude-1/proj/u3"
}

# tsweep MODE: the claude-code-tmp sweep (depth 3) with the time box forced to run
# out at the OVER-th check (the library's pgdr_tmp_over_budget is a seam, so no
# test depends on the clock), and the resume cursor kept in $FX/state. The depth-1
# entries are walked in sorted order: find lists them in directory order, which the
# filesystem chooses, so where the box runs out would differ from host to host.
tsweep() {
  run env PATH="${SWEEP_PATH:-$PATH}" PGDR_TMP_SWEEP_STATE_DIR="$FX/state" OVER="${OVER:-0}" \
    "$BASH" -c '
      set -euo pipefail
      . "$1"; shift
      if [ "${OVER:-0}" -gt 0 ]; then
        n=0
        pgdr_tmp_over_budget() { n=$((n + 1)); [ "$n" -ge "$OVER" ]; }
      fi
      eval "real_$(declare -f pgdr_tmp_children)"
      pgdr_tmp_children() {
        local x
        real_pgdr_tmp_children "$@"
        [ "$2" = 1 ] && [ "${#_PGDR_K1[@]}" -gt 0 ] || return 0
        set -- "${_PGDR_K1[@]}"
        _PGDR_K1=()
        while IFS= read -r x; do _PGDR_K1+=("$x"); done < <(printf "%s\n" "$@" | LC_ALL=C sort)
      }
      pgdr_tmp_sweep "$@"' _ "$LIB" "$1" "$ROOT" .claude-code-tmp-root claude_code_tmp 60 3 claude-session
}

mkunits() { # three top-level dirs, each holding two idle depth-3 units
  local a b
  for a in a1 a2 a3; do
    mkdir -p "$ROOT/$a/proj"
    for b in u1 u2; do
      mkdir "$ROOT/$a/proj/$b"
      : >"$ROOT/$a/proj/$b/f"
    done
    age "$ROOT/$a" 100000
  done
}

@test "claude-code-tmp: a spent time box stops the pass cleanly after removing what it judged, and the next run resumes at the cursor" {
  need_ps
  mkclaude
  mkunits
  OVER=3 tsweep apply
  [ "$status" -eq 0 ]
  [[ $output == *"partial=1"* ]]
  [[ $output == *"time box"* ]]
  # something was removed before the box ran out, something was left
  local left cur
  left="$(find "$ROOT" -mindepth 3 -maxdepth 3 -type d -name 'u*' | wc -l)"
  [ "$left" -ge 1 ]
  [ "$left" -le 5 ]
  [ -f "$FX/state/tmp-sweep-claude_code_tmp.cursor" ]
  cur="$(cat "$FX/state/tmp-sweep-claude_code_tmp.cursor")"
  [ -d "$ROOT/$cur" ]
  # the resumed run starts at the cursor's entry, finishes, and deletes the cursor
  OVER=0 tsweep apply
  [ "$status" -eq 0 ]
  [[ $output == *"partial=0"* ]]
  [[ $output == *"removed: $ROOT/$cur/"* ]]
  [ "$(grep -m1 '^removed: ' <<<"$output")" != "" ]
  [[ "$(grep -m1 '^removed: ' <<<"$output")" == "removed: $ROOT/$cur/"* ]]
  [ ! -e "$FX/state/tmp-sweep-claude_code_tmp.cursor" ]
  [ "$(find "$ROOT" -mindepth 3 -maxdepth 3 -type d -name 'u*' | wc -l)" -eq 0 ]
}

@test "claude-code-tmp: a partial dry run reads the cursor but never writes it, and a garbled cursor is ignored" {
  need_ps
  mkclaude
  mkunits
  OVER=3 tsweep dry
  [ "$status" -eq 0 ]
  [[ $output == *"partial=1"* ]]
  [ ! -e "$FX/state" ]
  mkdir -p "$FX/state"
  printf 'no-such-entry\n' >"$FX/state/tmp-sweep-claude_code_tmp.cursor"
  OVER=0 tsweep apply
  [ "$status" -eq 0 ]
  [[ $output == *"removed=6 "* ]]
  [[ $output == *"partial=0"* ]]
}

@test "claude-code-tmp: a partial pass changes no deletion rule, fresh units and live units stay" {
  need_ps
  mkclaude
  mkunits
  touch "$ROOT/a2/proj/u1/f"
  OVER=0 tsweep apply
  [ "$status" -eq 0 ]
  [ -d "$ROOT/a2/proj/u1" ]
  [ ! -e "$ROOT/a2/proj/u2" ]
  [ ! -e "$ROOT/a1/proj/u1" ]
  [[ $output == *"removed=5 "* ]]
}

# ----- the private Go cache fallback (agent rule L-5) ---------------------------

@test "build-tmp: a private go-build-<session> fallback cache idle past two days is removed at level 1, a fresh one is kept" {
  need_ps
  mkroot
  mkdir -p "$ROOT/go-build-oldsession/ab" "$ROOT/go-build-newsession/cd"
  : >"$ROOT/go-build-oldsession/ab/entry"
  : >"$ROOT/go-build-newsession/cd/entry"
  age "$ROOT/go-build-oldsession" $((3 * 24 * 60))
  bsweep dry 1440
  [ "$status" -eq 0 ]
  listed "$ROOT/go-build-oldsession"
  refute grep -F "go-build-newsession" <<<"$output"
  bsweep apply 1440
  [ "$status" -eq 0 ]
  [ ! -e "$ROOT/go-build-oldsession" ]
  [ -f "$ROOT/go-build-newsession/cd/entry" ]
}

# ----- the shorter cutoff for top-level go-build-* caches (claude-code-tmp) -----

# gsweep MODE MINUTES [GO-BUILD-MINUTES]: the claude-code-tmp item with the optional
# eighth argument (the module passes goBuildMinutes there).
gsweep() { sweep "$1" "$ROOT" .claude-code-tmp-root claude_code_tmp "$2" 3 claude-session "${3-1440}"; }

@test "go-build: a top-level go-build-X whose newest file is older than 1 day is removed whole, a fresher one is kept, and the dry run lists exactly what apply removes" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/go-build-old/ab" "$ROOT/go-build-new/cd" "$ROOT/go-build-mixed/ef"
  : >"$ROOT/go-build-old/ab/e1"
  : >"$ROOT/go-build-old/README"
  : >"$ROOT/go-build-new/cd/e2"
  : >"$ROOT/go-build-mixed/ef/old"
  age "$ROOT/go-build-old" $((2 * 24 * 60))
  age "$ROOT/go-build-new" 60
  age "$ROOT/go-build-mixed" $((3 * 24 * 60))
  : >"$ROOT/go-build-mixed/ef/fresh"
  gsweep dry 20160
  [ "$status" -eq 0 ]
  listed "$ROOT/go-build-old"
  refute grep -F "go-build-new" <<<"$output"
  refute grep -F "go-build-mixed" <<<"$output"
  [ -d "$ROOT/go-build-old" ]
  local dry_list
  dry_list="$(grep '^would remove: ' <<<"$output" | sed 's/^would remove: //' | sort)"
  gsweep apply 20160
  [ "$status" -eq 0 ]
  [ "$(grep '^removed: ' <<<"$output" | sed 's/^removed: //' | sort)" = "$dry_list" ]
  removed "$ROOT/go-build-old"
  [ ! -e "$ROOT/go-build-old" ]
  [ -f "$ROOT/go-build-new/cd/e2" ]
  [ -f "$ROOT/go-build-mixed/ef/fresh" ]
  [ -f "$ROOT/go-build-mixed/ef/old" ]
}

@test "go-build: the cutoff is min(level minutes, go-build minutes), so a level shorter than the go-build cutoff wins" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/go-build-a/ab"
  : >"$ROOT/go-build-a/ab/e"
  age "$ROOT/go-build-a" 120
  # level 60 < go-build 1440: idle 2 h exceeds the 60 min level cutoff, removed
  gsweep dry 60 1440
  [ "$status" -eq 0 ]
  listed "$ROOT/go-build-a"
  # level 20160 and go-build 1440: 2 h is under the 1 day cutoff, kept
  gsweep dry 20160 1440
  [ "$status" -eq 0 ]
  refute listed "$ROOT/go-build-a"
}

@test "go-build: without the eighth argument a root-level go-build-X keeps the 14-day session cutoff" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/go-build-a/ab"
  : >"$ROOT/go-build-a/ab/e"
  age "$ROOT/go-build-a" $((3 * 24 * 60))
  csweep apply 20160
  [ "$status" -eq 0 ]
  [ -f "$ROOT/go-build-a/ab/e" ]
}

@test "go-build: an invalid go-build minutes argument is refused with nothing removed" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/go-build-a"
  age "$ROOT/go-build-a" 100000
  local bad
  for bad in 0 abc 05 -3; do
    gsweep apply 20160 "$bad"
    [ "$status" -eq 2 ]
    [ -d "$ROOT/go-build-a" ]
  done
}

@test "go-build: one holding a socket or a FIFO is kept however old" {
  need_python
  need_ps
  mkclaude
  mkdir -p "$ROOT/go-build-sock" "$ROOT/go-build-fifo"
  mksock "$ROOT/go-build-sock/s"
  mkfifo "$ROOT/go-build-fifo/p"
  age "$ROOT/go-build-sock" 100000
  age "$ROOT/go-build-fifo" 100000
  gsweep apply 20160
  [ "$status" -eq 0 ]
  [ -S "$ROOT/go-build-sock/s" ]
  [ -p "$ROOT/go-build-fifo/p" ]
}

@test "go-build: one with an open file held by a live process is kept (the lsof seam)" {
  need_python
  need_ps
  mkclaude
  mkdir -p "$ROOT/go-build-live/ab"
  : >"$ROOT/go-build-live/ab/entry"
  age "$ROOT/go-build-live" 100000
  (
    exec 3<"$ROOT/go-build-live/ab/entry"
    holder
  ) >/dev/null 2>&1 &
  echo $! >>"$PIDS"
  for _ in $(seq 1 300); do
    [[ "$(lsof -n -w -Fn 2>/dev/null)" == *"go-build-live/ab/entry"* ]] && break
  done
  gsweep apply 20160
  [ "$status" -eq 0 ]
  [ -f "$ROOT/go-build-live/ab/entry" ]
}

@test "go-build: one whose path is in a process argv is kept" {
  need_python
  need_ps
  mkclaude
  mkdir -p "$ROOT/go-build-argv/ab"
  : >"$ROOT/go-build-argv/ab/entry"
  age "$ROOT/go-build-argv" 100000
  spawn "$ROOT/go-build-argv"
  gsweep apply 20160
  [ "$status" -eq 0 ]
  [ -f "$ROOT/go-build-argv/ab/entry" ]
}

@test "go-build: a regular file or symlink named go-build-X at the root is judged by its type, not the name rule" {
  need_ps
  mkclaude
  : >"$ROOT/go-build-keep"
  : >"$ROOT/go-build-old"
  ln -s "$FX" "$ROOT/go-build-link"
  age "$ROOT/go-build-keep" 600
  age "$ROOT/go-build-old" $((15 * 24 * 60))
  # the 10 h old file would go under the 1 day go-build rule; as a file it keeps the
  # 14 day session cutoff, so only the 15 day one is removed
  gsweep apply 20160
  [ "$status" -eq 0 ]
  [ -f "$ROOT/go-build-keep" ]
  [ ! -e "$ROOT/go-build-old" ]
  [ -L "$ROOT/go-build-link" ]
}

@test "go-build: a go-build-* directory under claude-501/<project>/ is not matched, and a session dir idle 2 days is kept" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/claude-501/proj/go-build-sess/ab" "$ROOT/claude-501/proj/$(uuid 7)/scratchpad"
  : >"$ROOT/claude-501/proj/go-build-sess/ab/e"
  : >"$ROOT/claude-501/proj/$(uuid 7)/scratchpad/f"
  age "$ROOT/claude-501" $((2 * 24 * 60))
  gsweep apply 20160
  [ "$status" -eq 0 ]
  [ -f "$ROOT/claude-501/proj/go-build-sess/ab/e" ]
  [ -f "$ROOT/claude-501/proj/$(uuid 7)/scratchpad/f" ]
}

@test "go-build: the marker, the shared entry and quarantine names are still exempt, and build-tmp (depth 1) is unchanged" {
  need_ps
  mkclaude
  mkdir -p "$ROOT/shared/go-build-x"
  : >"$ROOT/shared/go-build-x/e"
  age "$ROOT/shared" 100000
  gsweep apply 20160
  [ "$status" -eq 0 ]
  [ -f "$ROOT/shared/go-build-x/e" ]
  [ -f "$ROOT/.claude-code-tmp-root" ]
  rm -rf "$FX/build_tmp"
  mkroot
  mkdir -p "$ROOT/go-build-a"
  : >"$ROOT/go-build-a/e"
  age "$ROOT/go-build-a" 100
  bsweep dry 1440
  [ "$status" -eq 0 ]
  refute listed "$ROOT/go-build-a"
}
