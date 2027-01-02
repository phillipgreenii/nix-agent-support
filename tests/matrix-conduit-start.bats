#!/usr/bin/env bats
# bats file_tags=type:unit
# The Conduit start wrapper waits, bounded, for a nameserver line in the resolver config and then
# execs Conduit either way. A stub binary records that it ran; a fixture resolv.conf and a short
# bound keep each case to seconds. The real Conduit is never started.
#
# MC_START_SCRIPT names the script under test (set by the flake check).

bats_require_minimum_version 1.5.0

setup() {
  MC_START_SCRIPT="${MC_START_SCRIPT:-$BATS_TEST_DIRNAME/../home/programs/matrix-conduit/conduit-start.sh}"
  W="$BATS_TEST_TMPDIR"
  mkdir -p "$W/data"
  export MATRIX_CONDUIT_BIN="$W/conduit-stub"
  printf '#!%s\necho ran >> "%s/ran"\n' "$(command -v bash)" "$W" >"$MATRIX_CONDUIT_BIN"
  chmod +x "$MATRIX_CONDUIT_BIN"
  export MATRIX_CONDUIT_DATA_DIR="$W/data"
  export MATRIX_CONDUIT_REGISTRATION_TOKEN_FILE="$W/none-token"
  export MATRIX_CONDUIT_EMERGENCY_PASSWORD_FILE="$W/none-pw"
  export MATRIX_CONDUIT_RESOLV_CONF="$W/resolv.conf"
  export MATRIX_CONDUIT_DNS_POLL_INTERVAL=0.1
  export MATRIX_CONDUIT_DNS_WAIT_SECONDS=3
}

@test "a nameserver already present execs Conduit at once with no output" {
  printf 'search local\nnameserver 192.0.2.1\n' >"$MATRIX_CONDUIT_RESOLV_CONF"
  run --separate-stderr bash "$MC_START_SCRIPT"
  [ "$status" -eq 0 ]
  [ -z "$stderr" ]
  [ "$(cat "$W/ran")" = ran ]
}

@test "a nameserver appearing after a delay is waited for before exec" {
  : >"$MATRIX_CONDUIT_RESOLV_CONF"
  (
    sleep 1
    echo "nameserver 192.0.2.1" >>"$MATRIX_CONDUIT_RESOLV_CONF"
  ) &
  run --separate-stderr bash "$MC_START_SCRIPT"
  wait
  [ "$status" -eq 0 ]
  [ -z "$stderr" ]
  [ "$(cat "$W/ran")" = ran ]
}

@test "no nameserver ever: execs after the bound with one warning that is not an alert ERROR" {
  printf '# nameserver commented\nsearch local\n' >"$MATRIX_CONDUIT_RESOLV_CONF"
  export MATRIX_CONDUIT_DNS_WAIT_SECONDS=1
  run --separate-stderr bash "$MC_START_SCRIPT"
  [ "$status" -eq 0 ]
  [ "$(cat "$W/ran")" = ran ]
  [ "$(printf '%s\n' "$stderr" | wc -l)" -eq 1 ]
  [[ "$stderr" == *warning* ]]
  if printf '%s\n' "$stderr" | grep -Eq 'Z +ERROR '; then return 1; fi
}

@test "a missing resolver config is treated as no nameserver" {
  export MATRIX_CONDUIT_DNS_WAIT_SECONDS=1
  rm -f "$MATRIX_CONDUIT_RESOLV_CONF"
  run --separate-stderr bash "$MC_START_SCRIPT"
  [ "$status" -eq 0 ]
  [ "$(cat "$W/ran")" = ran ]
}
