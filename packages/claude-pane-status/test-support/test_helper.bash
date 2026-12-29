# shellcheck shell=bash

# Shared setup for the claude-pane-status unit tests. Nothing here needs tmux or Claude:
# the registry is a directory of fixture files, /proc is a fake tree and the clock is CPS_NOW.

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
  fi
  if [[ -z ${LIB_PATH:-} ]]; then
    LIB_PATH="$(cd "$(dirname "${BATS_TEST_FILENAME}")/../../lib" && pwd)"
  fi

  # The suites assert the full label; glyph-only has its own tests.
  export CPS_DETAIL=full
  TEST_DIR="$(mktemp -d)"
  export TEST_DIR
  export REAL_HOME="$HOME"
  export HOME="$TEST_DIR/home"
  mkdir -p "$HOME"

  export CPS_REGISTRY_DIR="$TEST_DIR/registry"
  export CPS_PROC_ROOT="$TEST_DIR/proc"
  OUT="$TEST_DIR/out"
  export OUT
  mkdir -p "$CPS_REGISTRY_DIR" "$CPS_PROC_ROOT"
  unset CPS_NOW CPS_TTL CPS_EXPIRE CPS_LOCK_STALE CPS_SOURCE_FN
}

teardown() {
  rm -rf "$TEST_DIR"
}

resolve_lib() {
  if [[ -d ${LIB_PATH} ]]; then
    echo "${LIB_PATH}/claude-pane-status-lib.bash"
  else
    echo "${LIB_PATH%%:*}"
  fi
}

# Replicates the builder's composition: library sourced ahead of the .sh.
create_cmd_wrapper() {
  local name="$1"
  cat >"$TEST_DIR/run_${name}" <<WRAPPER
#!$BASH
set -euo pipefail
source "$(resolve_lib)"
source "${SCRIPTS_DIR}/${name}.sh"
WRAPPER
  chmod +x "$TEST_DIR/run_${name}"
}

# make_proc PID STARTTIME [COMM]: a fake /proc/PID/stat whose field 22 is STARTTIME.
make_proc() {
  local pid=$1 start=$2 comm=${3:-claude}
  mkdir -p "$CPS_PROC_ROOT/$pid"
  # fields: 1 pid, 2 (comm), 3 state, 4..21 eighteen zeros, 22 starttime, then a few more
  {
    printf '%s (%s) S' "$pid" "$comm"
    for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18; do printf ' 0'; done
    printf ' %s 0 0\n' "$start"
  } >"$CPS_PROC_ROOT/$pid/stat"
}

# make_session PID START TMUX STATUS NAME [WAITING_FOR]: a registry file plus a live fake process.
make_session() {
  local pid=$1 start=$2 tmuxb=$3 st=$4 name=$5 wf=${6:-}
  make_proc "$pid" "$start"
  jq -n --argjson pid "$pid" --arg ps "$start" --arg tmux "$tmuxb" --arg st "$st" \
    --arg name "$name" --arg wf "$wf" '
    {pid: $pid, procStart: $ps, tmux: $tmux, status: $st, name: $name}
    + (if $wf == "" then {} else {waitingFor: $wf} end)
  ' >"$CPS_REGISTRY_DIR/$pid.json"
}

# A source that records how many scans ran: used to prove the cache does (not) rescan.
counting_source() {
  local n=0
  [[ -r $TEST_DIR/scans ]] && read -r n <"$TEST_DIR/scans"
  echo $((n + 1)) >"$TEST_DIR/scans"
  cps_source_registry "$@"
}

scan_count() {
  local n=0
  [[ -r $TEST_DIR/scans ]] && read -r n <"$TEST_DIR/scans"
  echo "$n"
}
