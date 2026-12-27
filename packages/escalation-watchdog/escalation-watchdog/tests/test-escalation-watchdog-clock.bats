#!/usr/bin/env bats
# bats file_tags=type:unit
#
# escalation-watchdog clock sources and hand-off, against a FAKE bd and a fake
# hand-to-human that serve canned JSON and record every call. The clock is
# injected through ESCALATION_WATCHDOG_NOW (NOW = 2000000000 below).

bats_require_minimum_version 1.5.0

NOW=2000000000
H=3600

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
  fi
  TEST_DIR="$(mktemp -d)"
  SHIM_DIR="$(mktemp -d)"
  export FAKE_DIR="$SHIM_DIR"
  export CALL_LOG="$SHIM_DIR/calls.log"
  : >"$CALL_LOG"
  echo '[]' >"$FAKE_DIR/history.json"
  echo '[]' >"$FAKE_DIR/show.json"
  echo '[]' >"$FAKE_DIR/comments.json"
  cat >"$SHIM_DIR/bd" <<SHIM
#!$BASH
printf 'bd %s\\n' "\$*" >>"\$CALL_LOG"
# drop the leading -C DIR
shift 2
case "\$1" in
ready) cat "\$FAKE_DIR/ready.json" ;;
history) cat "\$FAKE_DIR/history.json" ;;
show) cat "\$FAKE_DIR/show.json" ;;
comments) cat "\$FAKE_DIR/comments.json" ;;
update) exit "\${FAKE_UPDATE_RC:-0}" ;;
esac
SHIM
  cat >"$SHIM_DIR/hand-to-human" <<SHIM
#!$BASH
printf 'hand-to-human %s\\n' "\$*" >>"\$CALL_LOG"
exit "\${FAKE_H2H_RC:-0}"
SHIM
  chmod +x "$SHIM_DIR/bd" "$SHIM_DIR/hand-to-human"
  PATH="$SHIM_DIR:$PATH"
  cat >"$TEST_DIR/run-escalation-watchdog" <<WRAPPER
#!$BASH
set -euo pipefail
source "${SCRIPTS_DIR}/escalation-watchdog.bash"
source "${SCRIPTS_DIR}/escalation-watchdog.sh"
WRAPPER
  chmod +x "$TEST_DIR/run-escalation-watchdog"
  W="$TEST_DIR/run-escalation-watchdog"
}

teardown() {
  rm -rf "$TEST_DIR" "$SHIM_DIR"
}

iso() { jq -nr --argjson e "$1" '$e | todate'; }

# bead STATUS METADATA_JSON DEFER_UNTIL: one ready bead "bd-1", updated long ago.
bead() {
  jq -n --arg s "$1" --argjson m "$2" --arg d "$3" '
    [{id: "bd-1", status: $s, assignee: "", labels: ["escalated"], updated_at: "2000-01-01T00:00:00Z", metadata: $m}
      + (if $d == "" then {} else {defer_until: $d} end)]' >"$FAKE_DIR/ready.json"
}

# escalated_at EPOCH: the label_added event the base clock reads.
escalated_at() {
  jq -n --arg t "$(iso "$1")" '[{event_type: "label_added", comment: "Added label: escalated", created_at: $t}]' >"$FAKE_DIR/history.json"
}

# blocker_closed EPOCH: one closed blocker in `bd show`.
blocker_closed() {
  jq -n --arg t "$(iso "$1")" '[{id: "bd-1", dependencies: [{id: "bd-0", status: "closed", closed_at: $t}]}]' >"$FAKE_DIR/show.json"
}

run_wd() {
  ESCALATION_WATCHDOG_NOW="$NOW" run --separate-stderr "$W" --bd-dir "$TEST_DIR" --stale-after 12h --quiet-for 0s "$@"
}

show_calls() { grep -c '^bd .* show ' "$CALL_LOG" || true; }

@test "baseline: the escalated-label event alone starts the clock and a stale bead is handed off" {
  bead open '{}' ""
  escalated_at $((NOW - 13 * H))
  run_wd
  [ "$status" -eq 0 ]
  [[ $output == *"handed-off bd-1 age=13h 0m clock=label_added"* ]]
}

@test "triage stamp newer than the label event restarts the clock" {
  bead open "{\"pg_router_triage_last_at\": \"$(iso $((NOW - 1 * H)))\"}" ""
  escalated_at $((NOW - 13 * H))
  run_wd
  [ "$status" -eq 0 ]
  [[ $output != *"handed-off"* ]]
  [[ $output == *"1 fresh"* ]]
  [ "$(grep -c '^hand-to-human' "$CALL_LOG")" -eq 0 ]
}

@test "an older triage stamp does not move the clock; an epoch-seconds stamp is read too" {
  bead open "{\"pg_router_triage_last_at\": \"$(iso $((NOW - 20 * H)))\"}" ""
  escalated_at $((NOW - 13 * H))
  run_wd
  [[ $output == *"handed-off bd-1 age=13h 0m clock=label_added"* ]]
  bead open "{\"pg_router_triage_last_at\": \"$((NOW - 14 * H))\"}" ""
  run_wd
  [[ $output == *"clock=label_added"* ]]
  bead open "{\"pg_router_triage_last_at\": \"$((NOW - 2 * H))\"}" ""
  run_wd
  [[ $output != *"handed-off"* ]]
}

@test "a defer_until in the past restarts the clock from it (deferred bead)" {
  bead deferred '{}' "$(iso $((NOW - 2 * H)))"
  escalated_at $((NOW - 13 * H))
  run_wd
  [[ $output != *"handed-off"* ]]
  [[ $output == *"examined 1"* ]]
}

@test "a deferred bead with a future defer_until is not a candidate" {
  bead deferred '{}' "$(iso $((NOW + 2 * H)))"
  escalated_at $((NOW - 13 * H))
  run_wd
  [[ $output == *"examined 0"* ]]
  [ "$(grep -c '^hand-to-human' "$CALL_LOG")" -eq 0 ]
}

@test "blockers are read with one bd show only when the clock would fire" {
  bead open '{}' ""
  escalated_at $((NOW - 11 * H))
  run_wd
  [[ $output != *"handed-off"* ]]
  [ "$(show_calls)" -eq 0 ]
  escalated_at $((NOW - 13 * H))
  : >"$CALL_LOG"
  run_wd
  [[ $output == *"handed-off bd-1"* ]]
  [ "$(show_calls)" -eq 1 ]
}

@test "a blocker closed inside the window gives a fresh window; an old close does not" {
  bead open '{}' ""
  escalated_at $((NOW - 13 * H))
  blocker_closed $((NOW - 1 * H))
  run_wd
  [[ $output != *"handed-off"* ]]
  [[ $output == *"1 fresh"* ]]
  blocker_closed $((NOW - 20 * H))
  run_wd
  [[ $output == *"handed-off bd-1 age=13h 0m clock=label_added"* ]]
}

@test "hand-off of an open bead is guarded with --if-status open and clears the counters" {
  bead open '{"pg_router_triage_waits": 2, "pg_router_triage_retries": 1}' ""
  escalated_at $((NOW - 13 * H))
  run_wd
  [ "$status" -eq 0 ]
  calls="$(tr '\n' ' ' <"$CALL_LOG")"
  [[ $calls == *"hand-to-human bd-1 "*"--if-assignee  --if-status open"* ]]
  grep -q -- 'bd -C .* update bd-1 --unset-metadata pg_router_triage_waits --unset-metadata pg_router_triage_retries' "$CALL_LOG"
}

@test "hand-off of a past-deferred bead is guarded with --if-status deferred and clears the counters" {
  bead deferred '{"pg_router_triage_waits": 1}' "$(iso $((NOW - 13 * H)))"
  escalated_at $((NOW - 14 * H))
  run_wd
  [ "$status" -eq 0 ]
  [[ $output == *"handed-off bd-1 age=13h 0m clock=defer_until"* ]]
  calls="$(tr '\n' ' ' <"$CALL_LOG")"
  [[ $calls == *"hand-to-human bd-1 "*"--if-assignee  --if-status deferred"* ]]
  grep -q -- 'update bd-1 --unset-metadata pg_router_triage_waits --unset-metadata pg_router_triage_retries' "$CALL_LOG"
}

@test "a claim-guard mismatch skips the bead and does not clear the counters" {
  bead open '{"pg_router_triage_waits": 2}' ""
  escalated_at $((NOW - 13 * H))
  FAKE_H2H_RC=5 run_wd
  [ "$status" -eq 0 ]
  [[ $output == *"skipped-claimed bd-1"* ]]
  ! grep -q ' update ' "$CALL_LOG"
}

@test "dry run writes nothing" {
  bead open '{"pg_router_triage_waits": 2}' ""
  escalated_at $((NOW - 13 * H))
  run_wd --dry-run
  [[ $output == *"would-hand-off bd-1"* ]]
  ! grep -q -e '^hand-to-human' -e ' update ' "$CALL_LOG"
}

@test "an open bead with an elapsed defer_until (dated-deferral shape) restarts the clock and is guarded with --if-status open" {
  bead open '{}' "$(iso $((NOW - 13 * H)))"
  escalated_at $((NOW - 14 * H))
  run_wd
  [ "$status" -eq 0 ]
  [[ $output == *"handed-off bd-1 age=13h 0m clock=defer_until"* ]]
  calls="$(tr '\n' ' ' <"$CALL_LOG")"
  [[ $calls == *"hand-to-human bd-1 "*"--if-assignee  --if-status open"* ]]
}
