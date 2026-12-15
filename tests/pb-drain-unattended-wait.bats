#!/usr/bin/env bats
# bats file_tags=type:unit
# Prompt contract: a headless (session mode `unattended`) drain session never ends its turn while one
# of its own background jobs is pending. The rule lives in the drain-one worker-mode reference and is
# echoed where the default (`loop`) mode tells a session to end the turn. Assertions are on rule
# WORDING; each runs on the real tree and once on a named mutated copy that must fail.
#
# Environment:
#   PBD_PB_DIR  path to the pb plugin root; defaults to the plugin in this checkout when unset

setup() {
  PBD_PB_DIR="${PBD_PB_DIR:-$BATS_TEST_DIRNAME/../claude-marketplace/pb}"
  [ -d "$PBD_PB_DIR" ] || {
    echo "PBD_PB_DIR does not exist: $PBD_PB_DIR" >&2
    return 1
  }
  work="$BATS_TEST_TMPDIR/pb"
  cp -R "$PBD_PB_DIR" "$work"
  chmod -R u+w "$work"
}

WORKER=skills/drain-one/references/worker-mode.md
RULES=skills/drain-one/references/rules.md
SKILL=skills/drain-one/SKILL.md

# has_all FILE ANCHOR...: every ANCHOR occurs in FILE (fixed strings); names the first missing one.
has_all() {
  local file="$1" a
  shift
  for a in "$@"; do
    grep -qF -- "$a" "$file" || {
      echo "missing in $file: $a"
      return 1
    }
  done
}

check_wait_contract() {
  has_all "$1/$WORKER" \
    'MUST NOT end your turn while any subagent or background task is outstanding' \
    'bgwait NAME --timeout 540' 'timeout: 600000' \
    'run_in_background' 'is NOT a wait' 'Monitor' \
    'Never send a final message that says you are waiting' \
    'pg-hooks: NOT run' || return 1
  has_all "$1/$RULES" '`loop` mode only' 'worker-mode.md' || return 1
  has_all "$1/$SKILL" 'you MUST never end the turn while a subagent or background task is outstanding'
}

# drop_lines FILE PAT: delete every line containing fixed string PAT; fails when none matched.
drop_lines() {
  awk -v pat="$2" 'index($0, pat) { n++; next } { print } END { exit n ? 0 : 3 }' "$1" >"$1.new" &&
    mv "$1.new" "$1"
}

@test "real tree: the unattended wait contract is present" {
  run check_wait_contract "$work"
  [ "$status" -eq 0 ]
}

@test "mutant: dropping the run_in_background rule fails" {
  drop_lines "$work/$WORKER" 'is NOT a wait'
  run check_wait_contract "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"missing in"* ]]
}

@test "mutant: dropping the no-waiting-final-message rule fails" {
  drop_lines "$work/$WORKER" 'Never send a final message that says you are waiting'
  run check_wait_contract "$work"
  [ "$status" -ne 0 ]
}

@test "mutant: rules.md ending the turn without the loop-mode qualifier fails" {
  awk '{ gsub(/ \(`loop` mode only[^)]*\)/, ""); print }' "$work/$RULES" >"$work/rules.new"
  mv "$work/rules.new" "$work/$RULES"
  run check_wait_contract "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"loop"* ]]
}
