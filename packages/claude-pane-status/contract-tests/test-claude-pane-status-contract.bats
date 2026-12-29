#!/usr/bin/env bats
# bats file_tags=type:contract
#
# Ad-hoc contract tests against the REAL tmux and the REAL Claude registry on this machine.
# They are NOT part of any nix check, hook or land gate (this directory is deliberately outside
# tests/, which is what the nix checks run). Run by hand when tmux or Claude Code is upgraded:
#
#   bats packages/claude-pane-status/contract-tests/
#
# What they pin: the shape of the tmux window and pane ids, the shape of the registry's `tmux`
# binding field, and that the command turns real ids into a label. The unit tests cover all logic
# against fixtures; these only guard the two external formats the command depends on.

LIB_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/../lib" && pwd)"
SCRIPT_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/../claude-pane-status" && pwd)"

setup() {
  TEST_DIR="$(mktemp -d)"
  export TEST_DIR
  SOCK="cps-contract-$$"
  export SOCK
  unset TMUX
}

teardown() {
  tmux -L "$SOCK" kill-server 2>/dev/null || true
  rm -rf "$TEST_DIR"
}

@test "real tmux: window and pane ids have the shapes the registry binding is parsed from" {
  command -v tmux >/dev/null || skip "tmux is not installed"
  command -v jq >/dev/null || skip "jq is not installed"
  tmux -L "$SOCK" -f /dev/null new-session -d -s contract
  tmux -L "$SOCK" new-window -t contract

  local wid pid
  while IFS=' ' read -r wid pid; do
    [[ $wid =~ ^@[0-9]+$ ]]
    [[ $pid =~ ^%[0-9]+$ ]]
    # the exact form Claude records: <session>:<window id>.<pane id>
    binding="contract:$wid.$pid"
    [[ $binding =~ ^[^:]*:@[0-9]+\.%[0-9]+$ ]]
  done < <(tmux -L "$SOCK" list-panes -a -F '#{window_id} #{pane_id}')
}

@test "real tmux ids flow through the command: a registry binding built from them yields a label" {
  command -v tmux >/dev/null || skip "tmux is not installed"
  command -v jq >/dev/null || skip "jq is not installed"
  tmux -L "$SOCK" -f /dev/null new-session -d -s contract
  local wid pane
  read -r wid pane < <(tmux -L "$SOCK" list-panes -a -F '#{window_id} #{pane_id}' | head -1)

  mkdir -p "$TEST_DIR/registry" "$TEST_DIR/proc/777"
  printf '777 (claude) S 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 4242 0 0\n' >"$TEST_DIR/proc/777/stat"
  jq -n --arg t "contract:$wid.$pane" \
    '{pid: 777, procStart: "4242", tmux: $t, status: "waiting", name: "contract", waitingFor: "permission prompt"}' \
    >"$TEST_DIR/registry/777.json"

  cat >"$TEST_DIR/run" <<WRAPPER
#!$BASH
set -euo pipefail
source "$LIB_DIR/claude-pane-status-lib.bash"
source "$SCRIPT_DIR/claude-pane-status.sh"
WRAPPER
  chmod +x "$TEST_DIR/run"

  run env CPS_PROC_ROOT="$TEST_DIR/proc" "$TEST_DIR/run" --window "$wid" \
    --registry-dir "$TEST_DIR/registry" --cache-dir "$TEST_DIR/cache"
  [ "$status" -eq 0 ]
  [[ $output == *"contract permission prompt"* ]]
}

@test "real Claude registry: every file with a tmux binding has the fields the command reads" {
  command -v jq >/dev/null || skip "jq is not installed"
  local dir="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/sessions"
  [[ -d $dir ]] || skip "no Claude registry at $dir"
  local seen=0 f
  for f in "$dir"/*.json; do
    [[ -e $f ]] || continue
    jq -e '(.tmux | type) == "string"' "$f" >/dev/null 2>&1 || continue
    seen=1
    jq -e '(.pid | type) == "number" and (.procStart | type) == "string" and (.status | type) == "string" and (.name | type) == "string"' "$f" >/dev/null
    jq -e '.tmux | test("^[^:]*:@[0-9]+\\.%[0-9]+$")' "$f" >/dev/null
  done
  ((seen)) || skip "no registry file with a tmux binding (no Claude running inside tmux)"
}

@test "real Claude registry: the source emits one row per live binding" {
  command -v jq >/dev/null || skip "jq is not installed"
  local dir="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/sessions"
  [[ -d $dir ]] || skip "no Claude registry at $dir"
  # shellcheck disable=SC1091
  source "$LIB_DIR/claude-pane-status-lib.bash"
  local expected rows
  expected=$(jq -s '[.[] | select((.tmux | type) == "string")] | length' "$dir"/*.json)
  ((expected > 0)) || skip "no registry file with a tmux binding"
  rows=$(cps_source_registry "$dir" | wc -l)
  [ "$rows" -eq "$expected" ]
}
