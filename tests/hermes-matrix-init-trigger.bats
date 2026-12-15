#!/usr/bin/env bats
# hermes-matrix-init-trigger: the activation step that kicks the one-shot init agent only when the
# inputs changed or the last run was not OK, and never blocks the apply. A fake launchctl records
# its argument vector. No network.
#
# HMIT_SCRIPT names the script under test (set by the flake check).

setup() {
  HMIT_SCRIPT="${HMIT_SCRIPT:-$BATS_TEST_DIRNAME/../home/programs/hermes/hermes-matrix-init-trigger.sh}"
  W="$BATS_TEST_TMPDIR"
  mkdir -p "$W/bin"
  CALLS="$W/calls.log"
  export CALLS
  : >"$CALLS"
  printf '{"homeserver":"http://x"}\n' >"$W/inputs.json"
  cat >"$W/bin/launchctl" <<'F'
#!/usr/bin/env bash
echo "launchctl $*" >>"$CALLS"
[ -e "$FAIL_LAUNCHCTL" ] && exit 113
exit 0
F
  chmod +x "$W/bin/launchctl"
  export FAIL_LAUNCHCTL="$W/fail"
  export HERMES_MATRIX_LAUNCHCTL="$W/bin/launchctl" HERMES_MATRIX_TRIGGER_UID=501
  HASH="$(sha256sum "$W/inputs.json" | cut -d' ' -f1)"
}

run_trigger() {
  run bash "$HMIT_SCRIPT" --inputs-file "$W/inputs.json" --state-file "$W/state.json" \
    --label com.example.hermes-matrix-init-apply
}

@test "an equal hash with status OK never calls launchctl" {
  printf '{"status":"OK","inputs_hash":"%s"}\n' "$HASH" >"$W/state.json"
  run_trigger
  [ "$status" -eq 0 ]
  [ ! -s "$CALLS" ]
}

@test "a differing hash kicks the agent exactly once" {
  printf '{"status":"OK","inputs_hash":"stale"}\n' >"$W/state.json"
  run_trigger
  [ "$status" -eq 0 ]
  [ "$(wc -l <"$CALLS")" -eq 1 ]
  grep -qx 'launchctl kickstart gui/501/com.example.hermes-matrix-init-apply' "$CALLS"
}

@test "an equal hash with an INCOMPLETE status kicks the agent" {
  printf '{"status":"INCOMPLETE","inputs_hash":"%s"}\n' "$HASH" >"$W/state.json"
  run_trigger
  [ "$status" -eq 0 ]
  [ "$(wc -l <"$CALLS")" -eq 1 ]
}

@test "no state file (a first apply) kicks the agent" {
  run_trigger
  [ "$status" -eq 0 ]
  [ "$(wc -l <"$CALLS")" -eq 1 ]
}

@test "a failing launchctl still exits 0 (the apply is never blocked)" {
  touch "$FAIL_LAUNCHCTL"
  run_trigger
  [ "$status" -eq 0 ]
  [ "$(wc -l <"$CALLS")" -eq 1 ]
}

@test "a missing launchctl still exits 0" {
  HERMES_MATRIX_LAUNCHCTL="$W/bin/absent" run_trigger
  [ "$status" -eq 0 ]
}

@test "an unreadable inputs file or bad arguments still exit 0" {
  run bash "$HMIT_SCRIPT" --inputs-file "$W/none" --state-file "$W/state.json" --label x
  [ "$status" -eq 0 ]
  run bash "$HMIT_SCRIPT" --bogus
  [ "$status" -eq 0 ]
}
