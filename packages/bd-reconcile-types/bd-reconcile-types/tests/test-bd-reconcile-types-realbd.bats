#!/usr/bin/env bats
# bats file_tags=type:integration
#
# bd-reconcile-types against a REAL bd throwaway database (embedded mode, in a
# temp dir; see test-support/bd_fixture.bash for the isolation invariants). No
# dolt server is started and the shared tracker is never touched. The whole file
# is skipped unless BD_RECONCILE_TYPES_REAL_BD=1 (the opt-in
# integration-checks.test-bd-reconcile-types-realbd attribute sets it).

bats_require_minimum_version 1.5.0

if [[ -z ${SCRIPTS_DIR:-} ]]; then
  SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
fi
if [[ -z ${TEST_SUPPORT:-} ]]; then
  TEST_SUPPORT="$(cd "${SCRIPTS_DIR}/../test-support" && pwd)"
fi
load "$TEST_SUPPORT/bd_fixture"

setup_file() {
  [[ ${BD_RECONCILE_TYPES_REAL_BD:-} == 1 ]] ||
    skip "needs BD_RECONCILE_TYPES_REAL_BD=1 (integration-checks.test-bd-reconcile-types-realbd)"
  command -v bd >/dev/null 2>&1 || skip "bd not on PATH"
  bd_fixture_setup_file
}

teardown_file() {
  [[ -n ${TDIR:-} ]] && bd_fixture_teardown_file
  return 0
}

setup() {
  bd_fixture_setup
  bd_fixture_assert_isolated
  # shellcheck disable=SC1091
  source "${SCRIPTS_DIR}/bd-reconcile-types.bash"
  cat >"$TDIR/run-brt" <<WRAPPER
#!$BASH
set -euo pipefail
source "${SCRIPTS_DIR}/bd-reconcile-types.bash"
source "${SCRIPTS_DIR}/bd-reconcile-types.sh"
WRAPPER
  chmod +x "$TDIR/run-brt"
  R="$TDIR/run-brt"
}

table_csv() { bd -C "$TDIR" types --json | brt_table_csv; }

@test "config set replaces the whole list" {
  bd -C "$TDIR" config set types.custom a,b >/dev/null
  [ "$(bd -C "$TDIR" config get types.custom)" = "a,b" ]
  bd -C "$TDIR" config set types.custom c >/dev/null
  [ "$(bd -C "$TDIR" config get types.custom)" = "c" ]
  [ "$(table_csv)" = "c" ]
}

@test "a declared type becomes creatable" {
  run "$R" --bd-dir "$TDIR" --type brt-probe
  [ "$status" -eq 0 ]
  [[ ${lines[0]} == outcome=written\ * ]]
  run bd -C "$TDIR" create "probe" -t brt-probe --silent
  [ "$status" -eq 0 ]
}

@test "the config value and the table differ: the earlier type stays creatable" {
  # Register an earlier type through the config value, then make the config
  # value forget it by writing a different one: the runbook's differing case.
  bd -C "$TDIR" config set types.custom brt-earlier >/dev/null
  run bd -C "$TDIR" create "earlier" -t brt-earlier --silent
  [ "$status" -eq 0 ]
  run "$R" --bd-dir "$TDIR" --type brt-later
  [ "$status" -eq 0 ]
  [[ ${lines[0]} == outcome=written\ * ]]
  run bd -C "$TDIR" create "earlier again" -t brt-earlier --silent
  [ "$status" -eq 0 ]
  run bd -C "$TDIR" create "later" -t brt-later --silent
  [ "$status" -eq 0 ]
}

@test "a second run writes nothing" {
  run "$R" --bd-dir "$TDIR" --type brt-later
  [ "$status" -eq 0 ]
  [[ ${lines[0]} == outcome=unchanged\ * ]]
}
