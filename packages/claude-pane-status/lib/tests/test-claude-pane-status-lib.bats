#!/usr/bin/env bats
# bats file_tags=type:unit
#
# Unit tests for the library. No tmux, no Claude, no real /proc and no real clock:
# the registry is fixture files, /proc is a fake tree and time is CPS_NOW.

if [[ -n ${TEST_SUPPORT:-} ]]; then
  source "$TEST_SUPPORT/test_helper.bash"
else
  source "$(cd "$(dirname "${BATS_TEST_FILENAME}")/../../test-support" && pwd)/test_helper.bash"
fi

setup_file() {
  :
}

load_lib() {
  # shellcheck disable=SC1090
  source "$(resolve_lib)"
}

# --- severity -----------------------------------------------------------------

@test "severity: waiting is 3, busy is 1, idle is 2" {
  load_lib
  cps_severity waiting
  [ "$CPS_REPLY" = 3 ]
  cps_severity busy
  [ "$CPS_REPLY" = 1 ]
  cps_severity idle
  [ "$CPS_REPLY" = 2 ]
}

@test "severity: an unknown or empty status is treated as idle, never as working" {
  load_lib
  cps_severity something-new
  [ "$CPS_REPLY" = 2 ]
  cps_severity ""
  [ "$CPS_REPLY" = 2 ]
}

# --- rendering ----------------------------------------------------------------

@test "render: waiting shows the red label with what it waits for" {
  load_lib
  cps_render 3 "workspace-89" "permission prompt"
  [ "$CPS_REPLY" = "#[fg=#f38ba8]⏸ workspace-89 permission prompt#[default]" ]
}

@test "render: idle is yellow and working is green" {
  load_lib
  cps_render 2 "n" ""
  [ "$CPS_REPLY" = "#[fg=#f9e2af]✓ n#[default]" ]
  cps_render 1 "n" ""
  [ "$CPS_REPLY" = "#[fg=#a6e3a1]⚙ n#[default]" ]
}

@test "render: the default is the coloured glyph alone" {
  load_lib
  unset CPS_DETAIL
  cps_render 3 "workspace-89" "permission prompt"
  [ "$CPS_REPLY" = "#[fg=#f38ba8]⏸#[default]" ]
  cps_render 2 "n" ""
  [ "$CPS_REPLY" = "#[fg=#f9e2af]✓#[default]" ]
  cps_render 1 "n" ""
  [ "$CPS_REPLY" = "#[fg=#a6e3a1]⚙#[default]" ]
}

@test "render: an unknown CPS_DETAIL value falls back to the glyph alone" {
  load_lib
  CPS_DETAIL=bogus cps_render 1 "n" ""
  [ "$CPS_REPLY" = "#[fg=#a6e3a1]⚙#[default]" ]
}

@test "render: colours and glyphs are configurable" {
  load_lib
  CPS_COLOR_WAITING="#ff0000" CPS_GLYPH_WAITING="!" cps_render 3 "n" ""
  [ "$CPS_REPLY" = "#[fg=#ff0000]! n#[default]" ]
}

@test "render: a hash in a session name cannot start a tmux sequence" {
  load_lib
  cps_render 1 "a#[fg=red]b#{x}" ""
  [[ $CPS_REPLY == *"a##[fg=red]b##{x}"* ]]
}

@test "render: control characters in a name are replaced" {
  load_lib
  cps_render 1 $'a\nb\tc' ""
  [[ $CPS_REPLY == *"a b c"* ]]
}

# --- liveness -----------------------------------------------------------------

@test "alive: matching pid and start time" {
  load_lib
  make_proc 4242 1000
  cps_alive 4242 1000
}

@test "alive: a different start time means a recycled pid" {
  load_lib
  make_proc 4242 1000
  run cps_alive 4242 999
  [ "$status" -ne 0 ]
}

@test "alive: missing process" {
  load_lib
  run cps_alive 4242 1000
  [ "$status" -ne 0 ]
}

@test "alive: non-numeric pid or start time is rejected" {
  load_lib
  make_proc 4242 1000
  run cps_alive "../4242" 1000
  [ "$status" -ne 0 ]
  run cps_alive 4242 "10 00"
  [ "$status" -ne 0 ]
}

@test "alive: a command name with spaces and parentheses does not shift the fields" {
  load_lib
  make_proc 4243 777 "my (odd) prog"
  cps_alive 4243 777
}

# --- source -------------------------------------------------------------------

@test "source: a missing registry directory is quiet and successful" {
  load_lib
  run cps_source_registry "$TEST_DIR/nope"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "source: an empty registry directory is quiet and successful" {
  load_lib
  run cps_source_registry "$CPS_REGISTRY_DIR"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "source: emits one row per session with a tmux binding, skipping the rest" {
  load_lib
  make_session 100 1 "ssh_tmux:@7.%3" busy alpha
  make_session 101 2 "" busy beta
  echo '{"pid":102,"procStart":"3"}' >"$CPS_REGISTRY_DIR/102.json"
  run cps_source_registry "$CPS_REGISTRY_DIR"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [[ ${lines[0]} == 100$'\037'1$'\037'@7$'\037'busy$'\037'alpha$'\037' ]]
}

@test "source: one corrupt registry file does not hide the sessions that parse" {
  load_lib
  make_session 100 1 "ssh_tmux:@7.%3" busy alpha
  make_session 101 2 "ssh_tmux:@8.%4" idle beta
  echo '{not json' >"$CPS_REGISTRY_DIR/050-bad.json"
  echo '{"also": bad' >"$CPS_REGISTRY_DIR/999-bad.json"
  run cps_source_registry "$CPS_REGISTRY_DIR"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 2 ]
  [[ ${lines[0]} == 100$'\037'* ]]
  [[ ${lines[1]} == 101$'\037'* ]]
}

@test "source: an empty name and a waitingFor keep their own fields" {
  load_lib
  make_session 100 1 "ssh_tmux:@7.%3" waiting "" "permission prompt"
  run cps_source_registry "$CPS_REGISTRY_DIR"
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "100"$'\037'"1"$'\037'"@7"$'\037'"waiting"$'\037'$'\037'"permission prompt" ]
}

@test "source: a hung jq fails the scan after CPS_JQ_TIMEOUT instead of holding it" {
  load_lib
  make_session 100 1 "ssh_tmux:@7.%3" busy alpha
  mkdir -p "$TEST_DIR/bin"
  printf '#!%s\nexec sleep 30\n' "$BASH" >"$TEST_DIR/bin/jq"
  chmod +x "$TEST_DIR/bin/jq"
  PATH="$TEST_DIR/bin:$PATH" CPS_JQ_TIMEOUT=0.2 run cps_source_registry "$CPS_REGISTRY_DIR"
  [ "$status" -eq 124 ]
}

# --- roll-up (with a fake source: no registry files at all) ---------------------

fake_rows() {
  printf '%s\n' "$FAKE_ROWS"
}

@test "rollup: the most urgent session wins within a window (waiting over idle over working)" {
  load_lib
  make_proc 1 10
  make_proc 2 20
  make_proc 3 30
  FAKE_ROWS=$'1\03710\037@1\037busy\037w\037\n2\03720\037@1\037idle\037i\037\n3\03730\037@1\037waiting\037p\037permission prompt'
  export FAKE_ROWS
  CPS_SOURCE_FN=fake_rows cps_rollup "$OUT" 1000
  [[ "$(<"$OUT/win-@1")" == *"⏸ p permission prompt"* ]]
}

@test "rollup: idle beats working" {
  load_lib
  make_proc 1 10
  make_proc 2 20
  FAKE_ROWS=$'1\03710\037@1\037busy\037w\037\n2\03720\037@1\037idle\037i\037'
  export FAKE_ROWS
  CPS_SOURCE_FN=fake_rows cps_rollup "$OUT" 1000
  [[ "$(<"$OUT/win-@1")" == *"✓ i"* ]]
}

@test "rollup: windows are independent" {
  load_lib
  make_proc 1 10
  make_proc 2 20
  FAKE_ROWS=$'1\03710\037@1\037busy\037w\037\n2\03720\037@2\037waiting\037p\037'
  export FAKE_ROWS
  CPS_SOURCE_FN=fake_rows cps_rollup "$OUT" 1000
  [[ "$(<"$OUT/win-@1")" == *"⚙ w"* ]]
  [[ "$(<"$OUT/win-@2")" == *"⏸ p"* ]]
}

@test "rollup: a dead or recycled process is ignored" {
  load_lib
  make_proc 1 10
  FAKE_ROWS=$'1\037999\037@1\037waiting\037recycled\037\n2\03720\037@2\037waiting\037gone\037'
  export FAKE_ROWS
  CPS_SOURCE_FN=fake_rows cps_rollup "$OUT" 1000
  [ ! -e "$OUT/win-@1" ]
  [ ! -e "$OUT/win-@2" ]
}

@test "rollup: a window that lost its session is cleared on the next scan" {
  load_lib
  make_proc 1 10
  FAKE_ROWS=$'1\03710\037@1\037busy\037w\037'
  export FAKE_ROWS
  CPS_SOURCE_FN=fake_rows cps_rollup "$OUT" 1000
  [ -e "$OUT/win-@1" ]
  FAKE_ROWS=""
  CPS_SOURCE_FN=fake_rows cps_rollup "$OUT" 1010
  [ ! -e "$OUT/win-@1" ]
}

@test "rollup: a failing source publishes nothing and keeps the old stamp" {
  load_lib
  make_proc 1 10
  FAKE_ROWS=$'1\03710\037@1\037busy\037w\037'
  export FAKE_ROWS
  CPS_SOURCE_FN=fake_rows cps_rollup "$OUT" 1000
  failing_source() { return 1; }
  CPS_SOURCE_FN=failing_source run cps_rollup "$OUT" 1010
  [ "$status" -ne 0 ]
  [ "$(<"$OUT/stamp")" = 1000 ]
  [ -e "$OUT/win-@1" ]
}

@test "rollup: end to end through the real registry source and the fake /proc" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" waiting alpha "permission prompt"
  make_session 101 6 "ssh_tmux:@7.%4" busy beta
  cps_rollup "$OUT" 1000
  [[ "$(<"$OUT/win-@7")" == *"⏸ alpha permission prompt"* ]]
}

# --- cache: TTL (no real waiting: the clock is injected) -------------------------

@test "refresh: a scan within the TTL does not run again" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  export CPS_SOURCE_FN=counting_source
  export -f counting_source
  cps_refresh_if_due "$OUT" 1000
  cps_refresh_if_due "$OUT" 1004
  [ "$(scan_count)" = 1 ]
}

@test "refresh: a scan at the TTL boundary runs again" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  export CPS_SOURCE_FN=counting_source
  export -f counting_source
  cps_refresh_if_due "$OUT" 1000
  cps_refresh_if_due "$OUT" 1005
  [ "$(scan_count)" = 2 ]
}

@test "refresh: the TTL is configurable, so a test needs seconds of fake time, not real time" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  export CPS_SOURCE_FN=counting_source CPS_TTL=1
  export -f counting_source
  cps_refresh_if_due "$OUT" 1000
  cps_refresh_if_due "$OUT" 1001
  [ "$(scan_count)" = 2 ]
}

@test "refresh: a lock held by a live scanner skips the scan" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  mkdir -p "$OUT/lock"
  touch -d "@995" "$OUT/lock"
  export CPS_SOURCE_FN=counting_source
  export -f counting_source
  cps_refresh_if_due "$OUT" 1000
  [ "$(scan_count)" = 0 ]
}

@test "refresh: a lock older than CPS_LOCK_STALE is reclaimed" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  mkdir -p "$OUT/lock"
  touch -d "@900" "$OUT/lock"
  export CPS_SOURCE_FN=counting_source CPS_LOCK_STALE=30
  export -f counting_source
  cps_refresh_if_due "$OUT" 1000
  [ "$(scan_count)" = 1 ]
  [ ! -e "$OUT/lock" ]
}

@test "refresh: the default stale-lock age is 15 seconds" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  mkdir -p "$OUT/lock"
  touch -d "@985" "$OUT/lock"
  export CPS_SOURCE_FN=counting_source
  export -f counting_source
  cps_refresh_if_due "$OUT" 1000
  [ "$(scan_count)" = 0 ]
  touch -d "@984" "$OUT/lock"
  cps_refresh_if_due "$OUT" 1000
  [ "$(scan_count)" = 1 ]
}

@test "refresh: the lock is released after a scan, also when the scan fails" {
  load_lib
  failing_source() { return 1; }
  export CPS_SOURCE_FN=failing_source
  cps_refresh_if_due "$OUT" 1000
  [ ! -e "$OUT/lock" ]
}

@test "refresh: a source that keeps failing is retried once per TTL, not on every call" {
  load_lib
  failing_counting_source() {
    local n=0
    [[ -r $TEST_DIR/scans ]] && read -r n <"$TEST_DIR/scans"
    echo $((n + 1)) >"$TEST_DIR/scans"
    return 1
  }
  export CPS_SOURCE_FN=failing_counting_source
  export -f failing_counting_source
  local t
  for t in 1000 1001 1002 1003 1004; do
    cps_refresh_if_due "$OUT" "$t"
  done
  [ "$(scan_count)" = 1 ]
  cps_refresh_if_due "$OUT" 1005
  [ "$(scan_count)" = 2 ]
}

@test "refresh: a failing source never advances the stamp, so the cached label still fades out" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  cps_refresh_if_due "$OUT" 1000
  failing_source() { return 1; }
  export CPS_SOURCE_FN=failing_source
  cps_refresh_if_due "$OUT" 1010
  [ "$(<"$OUT/stamp")" = 1000 ]
  [ "$(<"$OUT/attempt")" = 1010 ]
}

@test "scan: a scan another caller finished while this one waited for the lock is not repeated" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  mkdir -p "$OUT"
  echo 1000 >"$OUT/attempt"
  export CPS_SOURCE_FN=counting_source
  export -f counting_source
  cps_scan_locked "$OUT" 1002
  [ "$(scan_count)" = 0 ]
  cps_scan_locked "$OUT" 1005
  [ "$(scan_count)" = 1 ]
}

@test "scan: callers spread over time still produce one scan per TTL" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  export CPS_SOURCE_FN=counting_source
  export -f counting_source
  local t
  for t in 1000 1000 1001 1001 1002 1003 1004; do
    cps_refresh_if_due "$OUT" "$t"
  done
  [ "$(scan_count)" = 1 ]
}

@test "render: a session without a name shows no stray space" {
  load_lib
  cps_render 3 "" "permission prompt"
  [ "$CPS_REPLY" = "#[fg=#f38ba8]⏸ permission prompt#[default]" ]
  cps_render 1 "" ""
  [ "$CPS_REPLY" = "#[fg=#a6e3a1]⚙#[default]" ]
}

@test "refresh: an unwritable cache location is silent and harmless" {
  load_lib
  : >"$TEST_DIR/a-file"
  run cps_refresh_if_due "$TEST_DIR/a-file/sub" 1000
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "refresh: several concurrent callers produce one scan" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  export CPS_SOURCE_FN=counting_source
  export -f counting_source
  export CPS_NOW=1000
  for _ in 1 2 3 4 5 6; do
    (cps_refresh_if_due "$OUT" 1000) &
  done
  wait
  [ "$(scan_count)" = 1 ]
}

# --- cache: expiry (a scanner that stopped working fades out) --------------------

@test "read: prints the cached label of a fresh scan" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  cps_refresh_if_due "$OUT" 1000
  run cps_read_window "$OUT" "@7" 1001
  [ "$output" = "#[fg=#a6e3a1]⚙ alpha#[default]" ]
}

@test "read: prints nothing for a window without a session" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  cps_refresh_if_due "$OUT" 1000
  run cps_read_window "$OUT" "@8" 1001
  [ -z "$output" ]
}

@test "read: prints nothing once the cache is older than CPS_EXPIRE" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  cps_refresh_if_due "$OUT" 1000
  CPS_EXPIRE=30 run cps_read_window "$OUT" "@7" 1031
  [ -z "$output" ]
}

@test "read: still prints at exactly CPS_EXPIRE seconds" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  cps_refresh_if_due "$OUT" 1000
  CPS_EXPIRE=30 run cps_read_window "$OUT" "@7" 1030
  [ -n "$output" ]
}

@test "read: the expiry is configurable, so it is tested with a 2 second window" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  cps_refresh_if_due "$OUT" 1000
  CPS_EXPIRE=2 run cps_read_window "$OUT" "@7" 1002
  [ -n "$output" ]
  CPS_EXPIRE=2 run cps_read_window "$OUT" "@7" 1003
  [ -z "$output" ]
}

@test "read: a scanner that keeps failing makes the label fade out instead of staying wrong" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" waiting alpha "permission prompt"
  CPS_EXPIRE=10 cps_refresh_if_due "$OUT" 1000
  failing_source() { return 1; }
  export CPS_SOURCE_FN=failing_source CPS_EXPIRE=10
  cps_refresh_if_due "$OUT" 1006
  run cps_read_window "$OUT" "@7" 1006
  [ -n "$output" ]
  cps_refresh_if_due "$OUT" 1012
  run cps_read_window "$OUT" "@7" 1012
  [ -z "$output" ]
}

@test "read: a missing or garbled stamp prints nothing" {
  load_lib
  mkdir -p "$OUT"
  echo "x" >"$OUT/win-@7"
  run cps_read_window "$OUT" "@7" 1000
  [ -z "$output" ]
  echo "garbage" >"$OUT/stamp"
  run cps_read_window "$OUT" "@7" 1000
  [ -z "$output" ]
}

@test "hot path: with a warm cache, refresh and read run no external command (empty PATH)" {
  load_lib
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  cps_refresh_if_due "$OUT" 1000
  # a subshell, so the emptied PATH cannot leak into teardown
  got=$(
    # shellcheck disable=SC2123  # deliberate: an unusable PATH proves no external command runs
    PATH=/nonexistent
    cps_refresh_if_due "$OUT" 1002 || echo "refresh failed"
    cps_read_window "$OUT" "@7" 1002
  )
  [ "$got" = "#[fg=#a6e3a1]⚙ alpha#[default]" ]
}

@test "clock: CPS_NOW overrides the real clock" {
  load_lib
  CPS_NOW=1234 cps_now
  [ "$CPS_NOW_VALUE" = 1234 ]
  unset CPS_NOW
  cps_now
  [[ $CPS_NOW_VALUE =~ ^[0-9]{10,}$ ]]
}
