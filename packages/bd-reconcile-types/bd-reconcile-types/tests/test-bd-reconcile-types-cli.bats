#!/usr/bin/env bats
# bats file_tags=type:unit
#
# Script-level tests against a stateful bd SHIM (no real bd): the shim keeps the
# config value and the table in files, records every call's argv and the
# environment it was started with, and can be told to fail a call or to lose a
# type on write. The real-bd behaviour is test-bd-reconcile-types-realbd.bats.

bats_require_minimum_version 1.5.0

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
  fi
  TEST_DIR="$(mktemp -d)"
  SHIM_DIR="$(mktemp -d)"
  ROOT="$TEST_DIR/tracker"
  mkdir -p "$ROOT"
  export BD_CALL_LOG="$SHIM_DIR/calls.log"
  export BD_ENV_LOG="$SHIM_DIR/env.log"
  export BD_CFG_FILE="$SHIM_DIR/cfg"
  export BD_TABLE_FILE="$SHIM_DIR/table.json"
  : >"$BD_CALL_LOG"
  : >"$BD_ENV_LOG"
  echo '{"custom_types":[]}' >"$BD_TABLE_FILE"
  cat >"$SHIM_DIR/bd" <<SHIM
#!$BASH
printf '%s\\n' "\$*" >>"\$BD_CALL_LOG"
printf 'AUTO_START=%s\\n' "\${BEADS_DOLT_AUTO_START-unset}" >>"\$BD_ENV_LOG"
case "\$3 \$4" in
"config get")
  [ -z "\${BD_SHIM_GET_FAIL:-}" ] || exit 1
  if [ -f "\$BD_CFG_FILE" ]; then cat "\$BD_CFG_FILE"; else echo "types.custom (not set)"; fi
  ;;
"config set")
  [ -z "\${BD_SHIM_SET_FAIL:-}" ] || { echo refused >&2; exit 1; }
  v="\$6"
  if [ -n "\${BD_SHIM_DROP:-}" ]; then
    v="\$(printf '%s' "\$v" | tr ',' '\\n' | grep -vx "\$BD_SHIM_DROP" | paste -sd, -)"
  fi
  printf '%s\\n' "\$v" >"\$BD_CFG_FILE"
  ;;
"types --json")
  [ -z "\${BD_SHIM_TYPES_FAIL:-}" ] || exit 1
  cat "\$BD_TABLE_FILE"
  ;;
*) exit 0 ;;
esac
SHIM
  chmod +x "$SHIM_DIR/bd"
  PATH="$SHIM_DIR:$PATH"
  export PATH
  cat >"$TEST_DIR/run" <<WRAPPER
#!$BASH
set -euo pipefail
source "${SCRIPTS_DIR}/bd-reconcile-types.bash"
source "${SCRIPTS_DIR}/bd-reconcile-types.sh"
WRAPPER
  chmod +x "$TEST_DIR/run"
  R="$TEST_DIR/run"
}

teardown() {
  rm -rf "$TEST_DIR" "$SHIM_DIR"
}

set_calls() { grep -c ' config set ' "$BD_CALL_LOG" || true; }

@test "declared type already in the config value: no config set call, unchanged" {
  echo "handoff,support-request" >"$BD_CFG_FILE"
  run "$R" --bd-dir "$ROOT" --type support-request
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=unchanged types=handoff,support-request" ]
  [ "$(set_calls)" -eq 0 ]
}

@test "adds one type: config set gets exactly the ordered union" {
  echo "handoff,merge-request" >"$BD_CFG_FILE"
  run "$R" --bd-dir "$ROOT" --type support-request
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=written types=handoff,merge-request,support-request added=support-request" ]
  [ "$(set_calls)" -eq 1 ]
  grep -qx -- "-C $ROOT config set types.custom handoff,merge-request,support-request" "$BD_CALL_LOG"
}

@test "config value unset reads as the empty list" {
  rm -f "$BD_CFG_FILE"
  run "$R" --bd-dir "$ROOT" --type a --type b
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=written types=a,b added=a,b" ]
  grep -qx -- "-C $ROOT config set types.custom a,b" "$BD_CALL_LOG"
}

@test "a type only in the table is kept in the written value" {
  echo "handoff" >"$BD_CFG_FILE"
  echo '{"custom_types":["handoff","convergence"]}' >"$BD_TABLE_FILE"
  run "$R" --bd-dir "$ROOT" --type support-request
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=written types=handoff,convergence,support-request added=support-request" ]
  grep -qx -- "-C $ROOT config set types.custom handoff,convergence,support-request" "$BD_CALL_LOG"
}

@test "the enveloped table JSON reads the same as the bare one" {
  echo "handoff" >"$BD_CFG_FILE"
  echo '{"data":{"custom_types":["handoff","convergence"]}}' >"$BD_TABLE_FILE"
  run "$R" --bd-dir "$ROOT" --type support-request
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=written types=handoff,convergence,support-request added=support-request" ]
}

@test "bd missing: warned, exit 0, one warning line" {
  run --separate-stderr env PATH=/nonexistent "$BASH" -c "source '$SCRIPTS_DIR/bd-reconcile-types.bash'; source '$SCRIPTS_DIR/bd-reconcile-types.sh'" _ --bd-dir "$ROOT" --type a
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=warned reason=bd-missing" ]
  [ "$(printf '%s\n' "$stderr" | grep -c '^warning: bd-reconcile-types: ')" -eq 1 ]
}

@test "--bd naming a missing file: bd-missing" {
  run "$R" --bd-dir "$ROOT" --type a --bd "$TEST_DIR/no-such-bd"
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=warned reason=bd-missing" ]
}

@test "root missing is a warning, not a usage error" {
  run --separate-stderr "$R" --bd-dir "$TEST_DIR/absent" --type a
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=warned reason=root-missing" ]
  [ "$(printf '%s\n' "$stderr" | grep -c '^warning: bd-reconcile-types: ')" -eq 1 ]
  [ ! -s "$BD_CALL_LOG" ]
}

@test "read fails (config get): read-failed" {
  BD_SHIM_GET_FAIL=1 run "$R" --bd-dir "$ROOT" --type a
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=warned reason=read-failed" ]
  [ "$(set_calls)" -eq 0 ]
}

@test "read fails (types --json): read-failed" {
  BD_SHIM_TYPES_FAIL=1 run "$R" --bd-dir "$ROOT" --type a
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=warned reason=read-failed" ]
}

@test "write fails: write-failed, exit 0, one warning line" {
  BD_SHIM_SET_FAIL=1 run --separate-stderr "$R" --bd-dir "$ROOT" --type a
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=warned reason=write-failed" ]
  [ "$(printf '%s\n' "$stderr" | grep -c '^warning: bd-reconcile-types: ')" -eq 1 ]
}

@test "a type lost after the write: type-lost names it on stderr" {
  echo "handoff,merge-request" >"$BD_CFG_FILE"
  BD_SHIM_DROP=merge-request run --separate-stderr "$R" --bd-dir "$ROOT" --type support-request
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "outcome=warned reason=type-lost" ]
  [[ $stderr == *merge-request* ]]
}

@test "no --type: usage, exit 2, outcome=usage first" {
  run "$R" --bd-dir "$ROOT"
  [ "$status" -eq 2 ]
  [ "${lines[0]}" = "outcome=usage" ]
}

@test "no --bd-dir: usage, exit 2" {
  run "$R" --type a
  [ "$status" -eq 2 ]
  [ "${lines[0]}" = "outcome=usage" ]
}

@test "the bd calls run with BEADS_DOLT_AUTO_START=0 even when the caller set 1" {
  echo "handoff" >"$BD_CFG_FILE"
  BEADS_DOLT_AUTO_START=1 run "$R" --bd-dir "$ROOT" --type support-request
  [ "$status" -eq 0 ]
  [ -s "$BD_ENV_LOG" ]
  ! grep -vx 'AUTO_START=0' "$BD_ENV_LOG"
}

@test "a second run after a write changes nothing" {
  run "$R" --bd-dir "$ROOT" --type a
  [ "${lines[0]}" = "outcome=written types=a added=a" ]
  run "$R" --bd-dir "$ROOT" --type a
  [ "${lines[0]}" = "outcome=unchanged types=a" ]
  [ "$(set_calls)" -eq 1 ]
}
