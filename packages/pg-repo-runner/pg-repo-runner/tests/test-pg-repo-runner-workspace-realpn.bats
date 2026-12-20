#!/usr/bin/env bats
# bats file_tags=type:integration
#
# The real pn's own refusals during the workspace build: each test runs a real
# `pn workspace allow` and `pn workspace build` in setup, so it is not a unit test.
# The stand-in tier of test-pg-repo-runner-workspace.bats covers the rest.

# shellcheck disable=SC2034  # RUNNER is read by test-support/workspace_fixture.bash
bats_require_minimum_version 1.5.0

if [[ -z ${SCRIPTS_DIR:-} ]]; then
  SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
fi
if [[ -z ${TEST_SUPPORT:-} ]]; then
  TEST_SUPPORT="$(cd "${SCRIPTS_DIR}/../test-support" && pwd)"
fi
load "$TEST_SUPPORT/workspace_fixture"

setup() {
  if [[ -z ${GFH_LIB:-} ]]; then
    echo "GFH_LIB is not set: run under the workspace .envrc (direnv) or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091
  source "$GFH_LIB"
  gfh_save_env SCRIPTS_DIR SCRIPT_UNDER_TEST TEST_SUPPORT GFH_LIB RR_TEST_PN
  gfh_setup "pg-repo-runner"
  gfh_restore_env
  # no test depends on a pg-origin-guard installed on the machine running it
  export PG_REPO_RUNNER_ORIGIN_GUARD_BIN=/usr/bin/true
  export PG_REPO_RUNNER_MIN_FREE_GIB=0

  if [[ -n ${SCRIPT_UNDER_TEST:-} ]]; then
    RUNNER=("$SCRIPT_UNDER_TEST")
  else
    RUNNER=(bash -euo pipefail "$SCRIPTS_DIR/pg-repo-runner.sh")
  fi
  TEST_DIR="$GFH_WORK"
  ws_fixture_setup
  # pn must NEVER be wrapped in pg-nix-log-wrapped: a sentinel records any call
  cat >"$TEST_DIR/wrapper-sentinel" <<EOF
#!$BASH
echo "\$*" >>"$TEST_DIR/wrapper.called"
exec "\$@"
EOF
  chmod +x "$TEST_DIR/wrapper-sentinel"
  export RR_NIX_LOG_WRAPPED_BIN="$TEST_DIR/wrapper-sentinel"
}

teardown() {
  [[ -z ${RR_DEBUG:-} ]] || cat "$STATE/run.log" >&3
  gfh_teardown
}

@test "real pn: a canonical workspace that was never trusted is a malfunction, not a red verdict" {
  ws_require_real_pn
  PN_WORKSPACE_ROOT="$WS" pn workspace deny >/dev/null 2>&1
  ws_build
  [ "$status" -ne 0 ]
  [ ! -e "$(ws_verdict_file)" ]
  [ -z "$(ws_sets)" ]
}

@test "real pn: a set build is not refused by the wsid check once the canonical workspace owns the id" {
  ws_require_real_pn
  # the canonical workspace builds once (as the operator's own pn workspace build does)
  # and so owns the wsid in the machine registry; a workforest set root is exempt from
  # the uniqueness check (nix-repo-base d95cb33)
  (cd "$WS/nix-gamma" && PN_WORKSPACE_ROOT="$WS" pn workspace build >/dev/null 2>&1)
  local reg="$XDG_DATA_HOME/pn-workspace/wsids" before
  [ -n "$(ls "$reg")" ]
  before="$(grep -r '' "$reg")"
  ws_build
  [ "$status" -eq 0 ]
  [ -e "$(ws_verdict_file)" ]
  [ -z "$(ws_sets)" ]
  # the canonical root's wsid entry is unchanged
  [ "$(grep -r '' "$reg")" = "$before" ]
}
