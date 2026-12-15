#!/usr/bin/env bats
# hermes-matrix-apply-init: the apply-triggered, change-gated init runner. Fake hermes-matrix-init,
# matrix-conduit-init, hermes-dashboard-init-auth and pg-osx-notify record their argument vectors;
# a scenario is a set of files in $W/s (check-rc, check-out, fixed-after, ...). No network.
#
# HMAI_SCRIPT names the script under test (set by the flake check).

ADMIN_PW="admin-secret-pw-7f3a91c2"
DASH_PW="dashboard-secret-pw-5d8e04b7"

setup() {
  HMAI_SCRIPT="${HMAI_SCRIPT:-$BATS_TEST_DIRNAME/../home/programs/hermes/hermes-matrix-apply-init.sh}"
  W="$BATS_TEST_TMPDIR"
  mkdir -p "$W/bin" "$W/s" "$W/cfg" "$W/state"
  export W
  export HERMES_MATRIX_LOCK_DIR="$W/lock"
  unset HERMES_MATRIX_LOCK_HELD
  export HERMES_MATRIX_APPLY_INIT_NOW="2026-12-15T00:00:00Z"
  export CALLS="$W/calls.log" ADMIN_PW DASH_PW
  : >"$CALLS"
  printf '{"homeserver":"http://x"}\n' >"$W/inputs.json"
  # fake hermes-matrix-init: --check answers from the scenario; --unattended "fixes" it
  cat >"$W/bin/matrix-init" <<'F'
#!/usr/bin/env bash
echo "matrix-init $* held=${HERMES_MATRIX_LOCK_HELD:-}" >>"$CALLS"
case "$1" in
--check)
  if [ -e "$W/s/fixed" ]; then exit 0; fi
  [ -e "$W/s/check-out" ] && cat "$W/s/check-out"
  exit "$(cat "$W/s/check-rc" 2>/dev/null || echo 0)"
  ;;
--unattended)
  admin_pw="$ADMIN_PW" # generated and discarded: never printed
  [ -e "$W/s/init-fails" ] && { echo "registration failed" >&2; exit 1; }
  echo "registered accounts (passwords not shown)"
  [ -e "$W/s/init-fixes" ] && touch "$W/s/fixed"
  exit 0
  ;;
esac
F
  cat >"$W/bin/conduit-init" <<'F'
#!/usr/bin/env bash
echo "conduit-init $* held=${HERMES_MATRIX_LOCK_HELD:-}" >>"$CALLS"
[ -e "$W/s/reset-fixes" ] && touch "$W/s/fixed"
exit 0
F
  cat >"$W/bin/dashboard-init" <<'F'
#!/usr/bin/env bash
echo "dashboard-init $* held=${HERMES_MATRIX_LOCK_HELD:-}" >>"$CALLS"
case "$1" in
--check) exit "$(cat "$W/s/dash-rc" 2>/dev/null || echo 0)" ;;
--unattended)
  printf '%s\n' "$DASH_PW" >"$W/cfg/dashboard-password"
  echo "$W/cfg/dashboard-password"
  ;;
esac
F
  cat >"$W/bin/notify" <<'F'
#!/usr/bin/env bash
echo "notify $*" >>"$CALLS"
F
  chmod +x "$W"/bin/*
}

run_init() {
  run bash "$HMAI_SCRIPT" --inputs-file "$W/inputs.json" --matrix-init "$W/bin/matrix-init" \
    --conduit-init "$W/bin/conduit-init" --config-dir "$W/cfg" --admin-user alice \
    --state-file "$W/state/state.json" --notify-bin "$W/bin/notify" \
    --wait-seconds 2 --poll-seconds 1 "$@"
}

# no_grep ARGS: fails the test when grep finds a match (a bare `!` does not fail a bats test).
no_grep() {
  if grep "$@"; then return 1; fi
}

result_count() { printf '%s\n' "$output" | grep -c 'RESULT incomplete=' || true; }
hash_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$W/inputs.json" | cut -d' ' -f1
  else
    shasum -a 256 "$W/inputs.json" | cut -d' ' -f1
  fi
}

@test "a changed hash with a healthy check records the new hash, incomplete=0, one RESULT line" {
  run_init
  [ "$status" -eq 0 ]
  [ "$(result_count)" -eq 1 ]
  [[ "$output" == *"RESULT incomplete=0 reasons=none inputs_hash=$(hash_of) at=2026-12-15T00:00:00Z"* ]]
  [ "$(jq -r .status "$W/state/state.json")" = OK ]
  [ "$(jq -r .inputs_hash "$W/state/state.json")" = "$(hash_of)" ]
  [ "$(stat -c %a "$W/state/state.json" 2>/dev/null || stat -f %Lp "$W/state/state.json")" = 600 ]
  # healthy: nothing was changed
  no_grep -q -e '--unattended' -e conduit-init "$CALLS"
  no_grep -q '^notify' "$CALLS"
}

@test "an unchanged hash with status OK exits silently and acts on nothing" {
  run_init
  : >"$CALLS"
  run_init
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ ! -s "$CALLS" ]
}

@test "a stored OK with a different hash runs again" {
  printf '{"status":"OK","inputs_hash":"old","reasons":[]}\n' >"$W/state/state.json"
  run_init
  [ "$(result_count)" -eq 1 ]
  [ "$(jq -r .inputs_hash "$W/state/state.json")" = "$(hash_of)" ]
}

@test "homeserver not answering records INCOMPLETE and does not advance the hash" {
  printf '{"status":"OK","inputs_hash":"old","reasons":[]}\n' >"$W/state/state.json"
  echo 4 >"$W/s/check-rc"
  run_init
  [ "$status" -eq 0 ]
  [ "$(result_count)" -eq 1 ]
  [[ "$output" == *"RESULT incomplete=1 reasons=homeserver-not-answering "* ]]
  [ "$(jq -r .status "$W/state/state.json")" = INCOMPLETE ]
  [ "$(jq -r .inputs_hash "$W/state/state.json")" = old ]
  no_grep -q -e '--unattended' "$CALLS"
  grep -q 'notify post --source hermes-matrix-init --group hermes --id hermes-matrix-init-incomplete ' "$CALLS"
}

@test "a failed run is retried by the next invocation even with the same inputs" {
  echo 4 >"$W/s/check-rc"
  run_init
  [ "$(jq -r .inputs_hash "$W/state/state.json")" = "" ]
  rm "$W/s/check-rc"
  : >"$CALLS"
  run_init
  [ "$(result_count)" -eq 1 ]
  [[ "$output" == *"RESULT incomplete=0"* ]]
  grep -q 'matrix-init --check' "$CALLS"
  [ "$(jq -r .inputs_hash "$W/state/state.json")" = "$(hash_of)" ]
}

@test "exit 3 runs --unattended with the lock exported, re-checks and records success" {
  echo 3 >"$W/s/check-rc"
  printf 'account-missing:alice\naccount-missing:hermes\n' >"$W/s/check-out"
  touch "$W/s/init-fixes"
  run_init
  [ "$status" -eq 0 ]
  [[ "$output" == *"RESULT incomplete=0 reasons=none"* ]]
  [ "$(grep -c 'matrix-init --check' "$CALLS")" -eq 2 ]
  grep -q 'matrix-init --unattended held=1' "$CALLS"
  # the admin was registered and the marker is absent: the operator login is pending
  [ "$(jq -r .operator_login_pending "$W/state/state.json")" = true ]
  grep -q 'notify post .*--id hermes-matrix-init-operator-login ' "$CALLS"
}

@test "the marker present clears operator_login_pending and posts no login notification" {
  echo 3 >"$W/s/check-rc"
  printf 'account-missing:alice\n' >"$W/s/check-out"
  touch "$W/s/init-fixes"
  touch "$W/operator-login-issued"
  run_init
  [ "$(jq -r .operator_login_pending "$W/state/state.json")" = false ]
  no_grep -q 'operator-login' "$CALLS"
}

@test "an unfixed defect after --unattended records INCOMPLETE with the reason and keeps the old hash" {
  echo 3 >"$W/s/check-rc"
  printf 'room-missing\n' >"$W/s/check-out"
  run_init
  [ "$status" -eq 0 ]
  [[ "$output" == *"RESULT incomplete=1 reasons=room-missing "* ]]
  [ "$(jq -r .inputs_hash "$W/state/state.json")" = "" ]
}

@test "--unattended failing records init-failed" {
  echo 3 >"$W/s/check-rc"
  printf 'room-missing\n' >"$W/s/check-out"
  touch "$W/s/init-fails"
  run_init
  [ "$status" -eq 0 ]
  [[ "$output" == *"reasons=init-failed,room-missing "* ]]
}

@test "an unknown check exit records INCOMPLETE and acts on nothing" {
  echo 1 >"$W/s/check-rc"
  run_init
  [ "$status" -eq 0 ]
  [[ "$output" == *"RESULT incomplete=1 reasons=check-exit-1 "* ]]
  no_grep -q -e '--unattended' -e conduit-init "$CALLS"
}

@test "password-file-missing for a non-admin runs conduit-init --reset <name> --unattended" {
  echo 3 >"$W/s/check-rc"
  printf 'password-file-missing:hermes\n' >"$W/s/check-out"
  touch "$W/s/reset-fixes"
  run_init
  [ "$status" -eq 0 ]
  grep -q 'conduit-init --reset hermes --unattended held=1' "$CALLS"
  no_grep -q 'matrix-init --unattended' "$CALLS"
  [[ "$output" == *"RESULT incomplete=0 reasons=none"* ]]
}

@test "password-file-missing for the admin is not a defect: nothing is reset or repaired" {
  echo 3 >"$W/s/check-rc"
  printf 'password-file-missing:alice\n' >"$W/s/check-out"
  run_init
  [ "$status" -eq 0 ]
  no_grep -q -e conduit-init -e 'matrix-init --unattended' "$CALLS"
  [[ "$output" == *"RESULT incomplete=0 reasons=none"* ]]
  [ "$(jq -r .status "$W/state/state.json")" = OK ]
}

@test "a fresh leftover registration file is not a defect" {
  echo 3 >"$W/s/check-rc"
  printf 'leftover-registration-file\n' >"$W/s/check-out"
  : >"$W/cfg/registration-token"
  run_init
  [ "$status" -eq 0 ]
  no_grep -q 'matrix-init --unattended' "$CALLS"
  [[ "$output" == *"RESULT incomplete=0 reasons=none"* ]]
}

@test "a leftover file older than 10 minutes is a defect and triggers the repair" {
  echo 3 >"$W/s/check-rc"
  printf 'leftover-registration-file\n' >"$W/s/check-out"
  : >"$W/cfg/emergency-password"
  touch -t 202001010000 "$W/cfg/emergency-password"
  touch "$W/s/init-fixes"
  run_init
  [ "$status" -eq 0 ]
  grep -q 'matrix-init --unattended' "$CALLS"
  [[ "$output" == *"RESULT incomplete=0"* ]]
}

@test "the lock is skipped while a manual run holds it, with no RESULT line and no state change" {
  mkdir -p "$W/lock"
  run_init
  [ "$status" -eq 0 ]
  [[ "$output" == *"SKIPPED"* ]]
  [ "$(result_count)" -eq 0 ]
  [ ! -s "$CALLS" ]
  [ ! -e "$W/state/state.json" ]
  [ -d "$W/lock" ]
}

@test "a stale lock (older than 15 minutes) is recovered" {
  mkdir -p "$W/lock"
  touch -t 202001010000 "$W/lock"
  run_init
  [[ "$output" == *"RESULT incomplete=0"* ]]
  [ ! -e "$W/lock" ]
}

@test "the lock is released at the end of a run" {
  run_init
  [ ! -e "$W/lock" ]
}

@test "nested call: with the lock held by the caller the runner takes and releases nothing" {
  mkdir -p "$W/lock"
  HERMES_MATRIX_LOCK_HELD=1 run_init
  [ "$status" -eq 0 ]
  [ "$(result_count)" -eq 1 ]
  [ -d "$W/lock" ]
}

@test "exactly one RESULT line per acting run, and it is the last line" {
  echo 3 >"$W/s/check-rc"
  printf 'room-missing\n' >"$W/s/check-out"
  run_init
  [ "$(result_count)" -eq 1 ]
  [[ "${lines[${#lines[@]}-1]}" == *"RESULT incomplete="* ]]
}

@test "dashboard: missing files run --unattended, record the path only, notify" {
  echo 3 >"$W/s/dash-rc"
  run_init --dashboard-init "$W/bin/dashboard-init"
  [ "$status" -eq 0 ]
  grep -q 'dashboard-init --unattended' "$CALLS"
  [ "$(jq -r .dashboard_password_file "$W/state/state.json")" = "$W/cfg/dashboard-password" ]
  grep -q 'notify post .*--id hermes-matrix-init-dashboard-password ' "$CALLS"
  [[ "$output" == *"RESULT incomplete=0"* ]]
}

@test "dashboard: present files run only --check" {
  run_init --dashboard-init "$W/bin/dashboard-init"
  no_grep -q 'dashboard-init --unattended' "$CALLS"
  grep -q 'dashboard-init --check' "$CALLS"
}

@test "notification call shape: source, group, replace-by-key id, fixed text, no secret" {
  echo 4 >"$W/s/check-rc"
  run_init
  line="$(grep '^notify' "$CALLS")"
  [[ "$line" == "notify post --source hermes-matrix-init --group hermes --id hermes-matrix-init-incomplete --title Matrix/Hermes init incomplete --body Run hermes-matrix-init --check to see why, then hermes-matrix-init to repair." ]]
}

@test "the full unattended-run log holds neither the admin nor the dashboard password" {
  echo 3 >"$W/s/check-rc"
  printf 'account-missing:alice\naccount-missing:hermes\naccount-missing:noone\n' >"$W/s/check-out"
  echo 3 >"$W/s/dash-rc"
  touch "$W/s/init-fixes"
  run_init --dashboard-init "$W/bin/dashboard-init"
  [ "$status" -eq 0 ]
  printf '%s\n' "$output" >"$W/full.log"
  [ -s "$W/full.log" ]
  no_grep -q "$ADMIN_PW" "$W/full.log"
  no_grep -q "$DASH_PW" "$W/full.log"
  no_grep -q "$ADMIN_PW" "$CALLS"
  no_grep -q "$DASH_PW" "$CALLS"
  no_grep -rq "$ADMIN_PW" "$W/state"
  no_grep -rq "$DASH_PW" "$W/state"
}

@test "exits 0 when the notifier fails" {
  echo 4 >"$W/s/check-rc"
  printf '#!/usr/bin/env bash\nexit 1\n' >"$W/bin/notify"
  run_init
  [ "$status" -eq 0 ]
  [ "$(result_count)" -eq 1 ]
}
