#!/usr/bin/env bats
# bats file_tags=type:unit
#
# Script-level unit tests: the command runs as a subprocess against fixture registry files,
# a fake /proc and an injected clock. No tmux and no Claude are involved; PATH has no tmux.

if [[ -n ${TEST_SUPPORT:-} ]]; then
  source "$TEST_SUPPORT/test_helper.bash"
else
  source "$(cd "$(dirname "${BATS_TEST_FILENAME}")/../../test-support" && pwd)/test_helper.bash"
fi

run_cps() {
  create_cmd_wrapper claude-pane-status
  run "$TEST_DIR/run_claude-pane-status" "$@"
}

@test "help exits 0 and shows usage" {
  run_cps --help
  [ "$status" -eq 0 ]
  [[ $output == *"Usage: claude-pane-status --window"* ]]
}

@test "missing --window is a usage error with exit 2" {
  run_cps
  [ "$status" -eq 2 ]
  [[ $output == *"--window must be a tmux window id"* ]]
}

@test "a malformed window id is a usage error" {
  run_cps --window "3"
  [ "$status" -eq 2 ]
  run_cps --window '@3; rm -rf /'
  [ "$status" -eq 2 ]
}

@test "unknown option and stray argument are usage errors" {
  run_cps --window @3 --bogus
  [ "$status" -eq 2 ]
  run_cps --window @3 stray
  [ "$status" -eq 2 ]
}

@test "a non-numeric --ttl is a usage error" {
  run_cps --window @3 --ttl soon
  [ "$status" -eq 2 ]
}

@test "no registry directory: prints nothing and exits 0 (Claude is not in use)" {
  run_cps --window @7 --registry-dir "$TEST_DIR/none" --cache-dir "$OUT"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "prints the colour for a window with a live Claude session" {
  make_session 100 5 "ssh_tmux:@7.%3" waiting alpha "permission prompt"
  CPS_NOW=1000 run_cps --window @7 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [ "$status" -eq 0 ]
  [ "$output" = "#f38ba8" ]
}

@test "prints only a colour: no style sequence, glyph or session text" {
  make_session 100 5 "ssh_tmux:@7.%3" waiting 'a#[fg=red]b' "permission prompt"
  CPS_NOW=1000 run_cps --window @7 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [ "$status" -eq 0 ]
  [[ $output =~ ^#[0-9a-f]{6}$ ]]
}

@test "a CPS_COLOR_* that is not #rrggbb prints nothing instead of reaching tmux" {
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  CPS_COLOR_WORKING='red]#[bg=blue' CPS_NOW=1000 run_cps --window @7 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "prints nothing for a window that has no Claude session" {
  make_session 100 5 "ssh_tmux:@7.%3" busy alpha
  CPS_NOW=1000 run_cps --window @8 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "idle, working and unknown map to yellow, green and yellow" {
  make_session 100 5 "s:@1.%1" idle a
  make_session 101 6 "s:@2.%2" busy b
  make_session 102 7 "s:@3.%3" brand-new c
  export CPS_NOW=1000
  run_cps --window @1 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [[ $output == *"#f9e2af"* ]]
  run_cps --window @2 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [[ $output == *"#a6e3a1"* ]]
  run_cps --window @3 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [[ $output == *"#f9e2af"* ]]
}

@test "the registry is not rescanned within the TTL: a change shows up only after it" {
  make_session 100 5 "s:@1.%1" busy a
  export CPS_NOW=1000
  run_cps --window @1 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT" --ttl 5
  [ "$output" = "#a6e3a1" ]
  make_session 100 5 "s:@1.%1" waiting a "permission prompt"
  CPS_NOW=1004 run_cps --window @1 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT" --ttl 5
  [ "$output" = "#a6e3a1" ]
  CPS_NOW=1005 run_cps --window @1 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT" --ttl 5
  [ "$output" = "#f38ba8" ]
}

@test "stale cache is not shown past --expire, using a two second window" {
  make_session 100 5 "s:@1.%1" busy a
  CPS_NOW=1000 run_cps --window @1 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT" --ttl 1000 --expire 2
  [ -n "$output" ]
  # the scan is not due again (ttl 1000), but the cache is now older than --expire
  CPS_NOW=1003 run_cps --window @1 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT" --ttl 1000 --expire 2
  [ -z "$output" ]
}

@test "the command runs with only its own tools on PATH: no tmux, no claude" {
  make_session 100 5 "s:@1.%1" busy a
  create_cmd_wrapper claude-pane-status
  mkdir -p "$TEST_DIR/bin"
  for tool in jq mkdir mv rm rmdir stat timeout; do
    ln -s "$(command -v "$tool")" "$TEST_DIR/bin/$tool"
  done
  # the minimal PATH really has neither tool
  run env -i PATH="$TEST_DIR/bin" "$BASH" -c 'command -v tmux || command -v claude'
  [ "$status" -ne 0 ]
  run env -i PATH="$TEST_DIR/bin" HOME="$HOME" CPS_PROC_ROOT="$CPS_PROC_ROOT" CPS_NOW=1000 \
    "$TEST_DIR/run_claude-pane-status" --window @1 --registry-dir "$CPS_REGISTRY_DIR" --cache-dir "$OUT"
  [ "$status" -eq 0 ]
  [ "$output" = "#a6e3a1" ]
}
