# bats file_tags=type:unit
#
# The skill and agent files ARE the contract an LLM executes, so the rules the
# defect fixes added are pinned here as text checks, next to the behavior tests
# of the scripts those rules call.

PLUGIN="$(cd "$(dirname "$BATS_TEST_FILENAME")/../.." && pwd)"
SKILL="$PLUGIN/skills/plan-decompose/SKILL.md"
BINDING="$PLUGIN/skills/plan-decompose-beads/SKILL.md"

@test "the multi-repo packet label rule is stated exactly once, in the core skill" {
  [ "$(grep -c '^## Packet labels' "$SKILL")" -eq 1 ]
  # the one statement of the rule: another repo's packet does NOT carry agent-support
  run grep -rn 'and NOT `agent-support`' "$PLUGIN/skills" "$PLUGIN/agents" "$PLUGIN/README.md"
  [ "$status" -eq 0 ]
  [ "$(printf '%s\n' "$output" | wc -l | tr -d ' ')" -eq 1 ]
  [[ "$output" == *"plan-decompose/SKILL.md"* ]]
  # the binding points at it instead of restating it
  grep -q 'under$' "$BINDING" && grep -q '^"Packet labels" in the core skill' "$BINDING"
}

@test "the cold-reader agent separates decisions from implementer-owned choices" {
  agent="$PLUGIN/agents/cold-reader.md"
  grep -q '\[decision\]' "$agent"
  grep -q '\[implementer-owned\]' "$agent"
  grep -q '^3. `implementer-owned:`' "$agent"
}

@test "the skill forbids uncited preamble text written to satisfy the cold-reader" {
  grep -q 'MUST NOT add process text' "$SKILL"
}

@test "mode check requires the seam register and halts before any docket or packet exists" {
  grep -q 'check-design.sh --design' "$SKILL"
  grep -q 'An undecided seam is a BLOCKING gap, never advisory' "$SKILL"
  grep -q 'halts BEFORE step 1' "$SKILL"
}

@test "step 6 runs the cold-read round through the ledger with a stated batch size and a gate" {
  grep -q 'batch <ledger> 8' "$SKILL"
  grep -q 'A dispatch the Agent tool refuses' "$SKILL"
  grep -q '`gate <ledger>` MUST exit 0 before step 7 or any release' "$SKILL"
}

@test "step 9 wires edges through wire-edges.sh, never by hand" {
  grep -q 'scripts/wire-edges.sh --edges' "$SKILL"
  grep -q 'hand-typed `bd dep add`' "$SKILL"
  grep -q 'scripts/wire-edges.sh' "$BINDING"
}

@test "the label audit is documented as scoped to the docket" {
  grep -q 'audit-docket-label-leak.sh --docket <docket-id>' "$SKILL"
  grep -q 'audit-docket-label-leak.sh --docket <docket-id>' "$BINDING"
}

@test "every helper script the skill names exists and is executable" {
  for s in wire-edges.sh coldread-ledger.sh check-design.sh audit-docket-label-leak.sh; do
    grep -q "scripts/$s" "$SKILL"
    [ -x "$PLUGIN/scripts/$s" ]
  done
}

# Prints the body of one "## " section of a markdown file.
section() {
  awk -v h="$2" '$0 == h { on = 1; next } on && /^## / { exit } on' "$1"
}

@test "create-docket documents an optional parent with the label-safe flag combination" {
  body="$(section "$BINDING" '## `create-docket`')"
  [[ "$body" == *'--parent <epic> --no-inherit-labels --label docket'* ]]
  [[ "$body" == *'PARENT_EPIC=<epic id>'* ]]
  [[ "$body" == *'Use `--parent` ONLY when a parent is given'* ]]
}

@test "the plan-decomposer agent passes PARENT_EPIC to create-docket, and only when set" {
  agent="$(tr '\n' ' ' <"$PLUGIN/agents/plan-decomposer.md" | tr -s ' ')"
  [[ "$agent" == *'`PARENT_EPIC=<epic id>`'* ]]
  [[ "$agent" == *"pass it to the binding's \`create-docket\` as the docket's parent"* ]]
  [[ "$agent" == *'when it is not, create the docket without a parent'* ]]
}

@test "epic-decompose and its agent document the SUBMODE brief keys and the ACTOR input" {
  for f in "$PLUGIN/skills/epic-decompose/SKILL.md" "$PLUGIN/agents/epic-decomposer.md"; do
    for key in EPIC ACTOR SUBMODE ANSWER TABLE_FILE approval-by-support-request create-from-table approved revised; do
      grep -qw -- "$key" "$f" || {
        echo "missing $key in $f"
        return 1
      }
    done
  done
}

@test "epic-decompose and its agent state the same four hand-back lines" {
  for f in "$PLUGIN/skills/epic-decompose/SKILL.md" "$PLUGIN/agents/epic-decomposer.md"; do
    run grep -oE '^- `(APPROVAL-NEEDED|CREATED|REVIEW-FAILED|ABORTED) [^`]*`' "$f"
    [ "$status" -eq 0 ]
    [ "$output" = '- `APPROVAL-NEEDED table=<absolute path>`
- `CREATED phases=<id>,<id>,...`
- `REVIEW-FAILED findings=<absolute path>`
- `ABORTED reason=<text>`' ]
  done
}

@test "the dispatched sub-modes never label the epic human and never take ANSWER as the approval" {
  body="$(section "$PLUGIN/skills/epic-decompose/SKILL.md" '## Dispatched sub-modes (`SUBMODE`)' | tr '\n' ' ' | tr -s ' ')"
  [[ "$body" == *'Do NOT add `human` to the program epic'* ]]
  [[ "$body" == *"MUST also quote the operator's recorded answer"* ]]
  [[ "$body" == *"a dispatcher's own \`ANSWER\` never stands in for his words"* ]]
}

@test "every new phase slice carries the design's Major decisions section, stated once in step 8" {
  skill="$PLUGIN/skills/epic-decompose/SKILL.md"
  step8="$(awk '/^8\. \*\*Create beads\*\*/ { on = 1 } /^9\. / { on = 0 } on' "$skill" | tr '\n' ' ' | tr -s ' ')"
  [[ "$step8" == *'whole "Major decisions" section, heading included, copied verbatim, whichever path led to this step'* ]]
  [[ "$step8" == *'never write, shorten or fill one'* ]]
  [ "$(grep -c 'Major decisions' "$skill")" -eq 1 ]
  submodes="$(section "$skill" '## Dispatched sub-modes (`SUBMODE`)')"
  [[ "$submodes" == *'step 8'\''s "Slice content" rule applies'* ]]
}

@test "a remainder docket's design text carries the Major decisions section too" {
  body="$(section "$BINDING" '## `find-docket`' | tr '\n' ' ' | tr -s ' ')"
  [[ "$body" == *'whole "Major decisions" section verbatim'* ]]
}

@test "without SUBMODE, mode split keeps its human-label approval gate" {
  skill="$PLUGIN/skills/epic-decompose/SKILL.md"
  grep -q 'Without `SUBMODE`, `split` runs exactly as its steps state' "$skill"
  grep -q 'the label `human` to the program epic' "$skill"
  grep -q 'Without it, run mode `split` exactly as above' "$PLUGIN/agents/epic-decomposer.md"
}
