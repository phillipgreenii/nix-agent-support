#!/usr/bin/env bats
# bats file_tags=type:unit
# Text assertions over the handoff-triager prompt and the process-handoff command: the traced
# rule, the pointer-only oversized-handoff absorb, the literal-actor rule, and the walk-all
# behaviour. Environment: PBHT_AGENT and PBHT_CMD (set by the flake check; default to this checkout).

setup() {
  PBHT_AGENT="${PBHT_AGENT:-$BATS_TEST_DIRNAME/../claude-marketplace/pb/agents/handoff-triager.md}"
  PBHT_CMD="${PBHT_CMD:-$BATS_TEST_DIRNAME/../claude-marketplace/pb/commands/process-handoff.md}"
  [ -f "$PBHT_AGENT" ] && [ -f "$PBHT_CMD" ]
}

# Whole file on one line with whitespace collapsed, so assertions ignore wrapping.
flat() { tr '\n' ' ' <"$1" | tr -s ' '; }

@test "triager: a step living in an existing open bead of any label is traced" {
  flat "$PBHT_AGENT" | grep -qF 'already lives in an existing open bead, whatever its label'
  flat "$PBHT_AGENT" | grep -qF 'Return `HUMAN_NEEDED` only when at least one person-step lives nowhere but the handoff'
}

@test "triager: pointer-only oversized handoff is absorbed with one multi-id bd show and one comment each" {
  local t
  t="$(flat "$PBHT_AGENT")"
  grep -qF '## Pointer-only oversized handoff' "$PBHT_AGENT"
  [[ "$t" == *'with one `bd show` call naming multiple ids'* ]]
  [[ "$t" == *'ONE comment each, marked as copied from the handoff'* ]]
  [[ "$t" == *'copy it verbatim'* ]]
  [[ "$t" == *'`VERDICT NOTHING_FOR_HUMAN`'* ]]
}

@test "triager: an oversized handoff whose items are not pointers still returns ERROR too large" {
  flat "$PBHT_AGENT" | grep -qF 'otherwise return `ERROR` (`REASON: too large to triage`)'
}

@test "triager: the dispatched actor is passed literally and never read from the environment" {
  local t
  t="$(flat "$PBHT_AGENT")"
  [[ "$t" == *'Pass the `ACTOR` given in the dispatch literally on every `bd` write'* ]]
  [[ "$t" == *'MUST NOT read it from the environment'* ]]
}

@test "process-handoff: a HUMAN_NEEDED handoff keeps its claim, is collected, and the walk continues" {
  local t
  t="$(flat "$PBHT_CMD")"
  [[ "$t" == *'`HUMAN_NEEDED` | Append the entries to the collected file, KEEP the claim, and CONTINUE walking.'* ]]
  [[ "$t" == *'a handoff kept open does NOT stop the walk'* ]]
}

@test "negative control: removing the actor rule makes the assertion fail" {
  run bash -c "sed 's/MUST NOT read it from the environment//' '$PBHT_AGENT' | tr '\n' ' ' | tr -s ' ' | grep -qF 'MUST NOT read it from the environment'"
  [ "$status" -ne 0 ]
}

@test "triager: HUMAN is limited to a DEC-4 stop and a doubtful item is settled by DEC-1's tie-break" {
  local t
  t="$(flat "$PBHT_AGENT")"
  [[ "$t" == *'`HUMAN` only for a DEC-4 stop'* ]]
  [[ "$t" == *"settled by DEC-1's tie-break"* ]]
  [[ "$t" == *'If your loaded rules have no DEC section, an item stays `HUMAN` as before'* ]]
  [[ "$t" != *'In doubt it stays'* ]]
}
