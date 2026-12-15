#!/usr/bin/env bats
# bats file_tags=type:unit
# Regression guard for the pre-land-eval retry_guard in this repo's .pg-git-lander.toml.
# The guard must trip on a real `nix build|flake|eval` process but not on an unrelated
# process (for example a claude session) whose argv merely mentions "nix build". Runs the
# guard command cut out of the repo's own file against real processes (global rule V-3).

CONFIG="$BATS_TEST_DIRNAME/../.pg-git-lander.toml"
PIDS=()

guard() {
  local cmd
  cmd=$(sed -n 's/.*retry_guard = \["sh", "-c", "\(.*\)"\].*/\1/p' "$CONFIG")
  [ -n "$cmd" ] || { echo "no retry_guard found in $CONFIG" >&2; return 2; }
  sh -c "$cmd"
}

# spawn <argv0>: a long-lived process whose argv[0] is <argv0>.
spawn() {
  # exec -a on `sleep` is no use: coreutils dispatches on argv[0]. A bash that keeps running
  # (the trailing `:` stops it exec-ing the last command) carries the chosen argv[0].
  bash -c 'exec -a "$1" bash -c "sleep 60; :"' _ "$1" >/dev/null 2>&1 &
  PIDS+=("$!")
  sleep 0.3
}

skip_if_nix_running() {
  if pgrep -f '^(/[^ ]*/)?nix (build|flake|eval)' >/dev/null; then
    skip "a real nix build/flake/eval is already running on this host"
  fi
}

teardown() {
  local p
  for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done
}

@test "guard passes when no nix process is running" {
  skip_if_nix_running
  run guard
  [ "$status" -eq 0 ]
}

@test "a claude process whose argv mentions nix build does not trip the guard" {
  spawn "claude --append-system-prompt run nix build and nix flake check carefully"
  local pat
  pat=$(sed -n "s/.*pgrep -f '\(.*\)' >\/dev\/null.*/\1/p" "$CONFIG")
  [ -n "$pat" ]
  # Host-independent: a real nix build elsewhere on the machine may legitimately trip the
  # guard, so assert only that THIS claude process is not among the pgrep matches.
  run pgrep -f "$pat"
  [[ " ${output//$'\n'/ } " != *" ${PIDS[0]} "* ]]
  # And the old unanchored pattern would have matched it (the test can fail).
  run pgrep -f 'nix[ ](build|flake|eval)'
  [[ " ${output//$'\n'/ } " == *" ${PIDS[0]} "* ]]
}

@test "a real nix build trips the guard" {
  spawn "nix build --no-link .#x"
  local pat
  pat=$(sed -n "s/.*pgrep -f '\(.*\)' >\/dev\/null.*/\1/p" "$CONFIG")
  run pgrep -f "$pat"
  [[ " ${output//$'\n'/ } " == *" ${PIDS[0]} "* ]]
  run guard
  [ "$status" -ne 0 ]
}

@test "a nix flake check started by store path trips the guard" {
  spawn "/nix/store/abc-nix-2.0/bin/nix flake check"
  local pat
  pat=$(sed -n "s/.*pgrep -f '\(.*\)' >\/dev\/null.*/\1/p" "$CONFIG")
  run pgrep -f "$pat"
  [[ " ${output//$'\n'/ } " == *" ${PIDS[0]} "* ]]
  run guard
  [ "$status" -ne 0 ]
}
