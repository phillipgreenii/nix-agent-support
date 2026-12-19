#!/usr/bin/env bats
# bats file_tags=type:integration
# Conformance for bead pg2-zpj6z (ADR 0107): a drain agent that cannot finish a bead ESCALATES it
# (label `escalated`, findings in a comment, claim released in the SAME update); it never parks the
# bead for a person by writing `human` itself, and nothing but the escalation-triager's
# `hand-to-human` writes `attention`. The only direct `human` writes left in the consumers are NEW
# beads filed for the operator (planned operator work, beads-lifecycle LV-2), and each of those
# must say so within 20 lines above the write.
#
# Environment (set by the flake check, or by hand for a local run):
#   PBE_MARKETPLACE  path to a claude-marketplace tree holding pb/, plan-decompose/agents and
#                    bead-grooming/
#
# The mutants run the SAME scan function over a mutated copy, so the check is shown to bite.

CONSUMERS=(
  pb/skills/drain-stuck/SKILL.md
  pb/skills/drain-stuck/references/reclaim.md
  pb/skills/drain-stuck/references/close-as-moot.md
  pb/skills/drain-stuck/references/convert-to-dependency.md
  pb/skills/drain-stuck/references/convert-landing-to-bead.md
  pb/skills/drain-stuck/references/defer-on-event.md
  pb/skills/drain-stuck/references/container-park.md
  pb/skills/drain-stuck/references/escalate-precondition.md
  pb/skills/drain-one/SKILL.md
  pb/skills/drain-one/references/rules.md
  pb/skills/drain-one/references/rules-more.md
  pb/skills/drain-one/references/hazards.md
  pb/skills/drain-one/references/finish.md
  pb/skills/drain-one/references/land.md
  pb/skills/drain-one/references/post-deploy-gate.md
  pb/skills/drain-one/references/delegate.md
  pb/skills/drain-one/references/by-hand.md
  pb/skills/drain-one/references/isolate.md
  pb/skills/drain-one/references/worker-mode.md
  pb/skills/pb-gate-lifecycle/SKILL.md
  pb/commands/drain-beads.md
  pb/commands/unblock-human-beads.md
  pb/commands/unstick-beads.md
  pb/commands/convert-stops.md
  pb/commands/stop-draining-beads.md
  pb/agents/unstick-batch-worker.md
  pb/agents/convert-batch-worker.md
  pb/agents/drain-implementer.md
  pb/agents/drain-lander.md
  plan-decompose/agents/phase-plan-verifier.md
  bead-grooming/skills/bead-grooming/SKILL.md
  bead-grooming/skills/bead-grooming/references/criteria-examples.md
)

setup() {
  : "${PBE_MARKETPLACE:?}"
  work="$(mktemp -d)"
  cp -R "$PBE_MARKETPLACE" "$work/mp"
  chmod -R u+w "$work"
}

teardown() {
  rm -rf "$work"
}

# scan ROOT: print one `file:line: text` per direct write of `human` (create --labels / update
# --add-label) that lacks a planned-operator-work mention in the 20 lines above it, and per ANY
# write of `attention` (only hand-to-human writes it). No output means conformant.
scan() {
  local root="$1" f
  for f in "${CONSUMERS[@]}"; do
    awk -v file="$f" '
      { line[NR] = $0 }
      END {
        for (i = 1; i <= NR; i++) {
          if (!match(line[i], /(--add-label|--labels)[ =]+[^ `"\\]+/)) continue
          tok = substr(line[i], RSTART, RLENGTH)
          sub(/^(--add-label|--labels)[ =]+/, "", tok)
          n = split(tok, a, ",")
          human = 0; attention = 0
          for (j = 1; j <= n; j++) { if (a[j] == "human") human = 1; if (a[j] == "attention") attention = 1 }
          if (attention) { print file ":" i ": " line[i]; continue }
          if (!human) continue
          ok = 0
          for (k = (i > 20 ? i - 20 : 1); k <= i; k++)
            if (tolower(line[k]) ~ /planned operator work|lv-2/) ok = 1
          if (!ok) print file ":" i ": " line[i]
        }
      }' "$root/$f"
  done
}

# Literal replace of the first occurrence of $2 by $3 in file $1; fails when $2 is absent so a
# stale mutant cannot silently become a no-op.
mutate() {
  awk -v pat="$2" -v rep="$3" '
    !done && (i = index($0, pat)) {
      $0 = substr($0, 1, i - 1) rep substr($0, i + length(pat)); done = 1
    }
    { print }
    END { exit done ? 0 : 3 }
  ' "$1" >"$1.new"
  mv "$1.new" "$1"
}

stuck() { printf '%s\n' "$work/mp/pb/skills/drain-stuck/SKILL.md"; }
stuck_ref() { printf '%s\n' "$work/mp/pb/skills/drain-stuck/references/$1.md"; }

@test "every consumer file exists" {
  for f in "${CONSUMERS[@]}"; do
    [ -f "$work/mp/$f" ]
  done
}

@test "no consumer instructs a direct park of a stuck bead as human, and none writes attention" {
  run scan "$work/mp"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "the direct human writes that remain are exactly the planned-operator-work cases" {
  # file:count of lines that write `human` with --add-label/--labels. Each is a NEW bead filed
  # for the operator (LV-2): drain-stuck's decision bead and worktree-review follow-up,
  # the post-deploy gate fallback's verification child, pb-gate-lifecycle's verification
  # follow-up, the phase-plan-verifier's open-question bead, and unblock-human-beads'
  # worktree-review follow-up (the step, the rule and the flow diagram).
  expected="pb/skills/drain-stuck/references/close-as-moot.md:1
pb/skills/drain-stuck/references/convert-to-dependency.md:1
pb/skills/drain-one/references/post-deploy-gate.md:1
pb/skills/pb-gate-lifecycle/SKILL.md:1
pb/commands/unblock-human-beads.md:3
plan-decompose/agents/phase-plan-verifier.md:1"
  actual=""
  for f in "${CONSUMERS[@]}"; do
    n="$(grep -cE '(--add-label|--labels)[ =]+[^ `"]*\bhuman\b' "$work/mp/$f" || true)"
    [ "$n" -gt 0 ] && actual="${actual:+$actual
}$f:$n"
  done
  [ "$actual" = "$expected" ]
}

@test "drain-stuck exits by FILE REQUESTS, CLOSE-AS-MOOT, CONVERT-TO-DEPENDENCY or DEFER-ON-EVENT (degraded exit: escalated) and the person-park exit is gone" {
  s="$(stuck)"
  grep -q '^## DEGRADED EXIT' "$s"
  grep -q 'FILE REQUESTS (requests filed' "$s"
  grep -q 'the DEGRADED EXIT (labeled `escalated`' "$s"
  grep -q '^## CLOSE-AS-MOOT' "$s"
  grep -q '^## CONVERT-TO-DEPENDENCY' "$s"
  grep -q '^## DEFER-ON-EVENT' "$s"
  run grep -rn 'PARK (labeled `human`' "$work/mp/pb"
  [ "$status" -eq 1 ]
}

@test "finished-unlanded work exits by CONVERT-LANDING-TO-BEAD: blocks edge, no defer, never DEFER-ON-EVENT" {
  s="$(stuck)"
  r="$(stuck_ref convert-landing-to-bead)"
  grep -q '^## CONVERT-LANDING-TO-BEAD' "$s"
  grep -q '^## CONVERT-LANDING-TO-BEAD' "$r"
  grep -qF 'bd dep add <id> --blocked-by <landing-bead>' "$r"
  sec="$(cat "$r")"
  [[ "$sec" == *"NOT a parent-child link"* ]]
  [[ "$sec" == *"patch-id --stable"* ]]
  [[ "$sec" == *'bd update <id> --remove-label human --status open --assignee "" --actor "ID"'* ]]
  run grep -F -- '--defer' <<<"$(printf '%s\n' "$sec" | grep -F 'bd update')"
  [ "$status" -eq 1 ]
  # the step-3 branch precedes the live-external-event branch
  c="$(grep -n '\*\*CONVERT-LANDING-TO-BEAD\*\*' "$s" | head -1 | cut -d: -f1)"
  e="$(grep -n 'go to \*\*DEFER-ON-EVENT\*\*' "$s" | head -1 | cut -d: -f1)"
  [ -n "$c" ] && [ -n "$e" ] && [ "$c" -lt "$e" ]
  grep -q 'CONVERT-LANDING-TO-BEAD' "$work/mp/pb/skills/drain-one/SKILL.md"
  grep -q 'CONVERT-LANDING-TO-BEAD' "$work/mp/pb/skills/drain-one/references/land.md"
  grep -q "NEVER a defer reason" "$work/mp/beads-lifecycle/skills/beads-lifecycle/references/blocker-modeling.md"
}

@test "ESCALATE is ONE update that adds escalated and releases the claim (B-1..B-3)" {
  s="$(stuck)"
  grep -qF 'bd update <id> --add-label escalated --status open --assignee "" --actor "ID"' "$s"
  grep -qF 'bd update <id> --add-label escalated,stale-precondition --status open --assignee "" --actor "ID"' "$s"
}

@test "the findings comment (with the FRESHNESS line) is written BEFORE the escalate update" {
  s="$(stuck)"
  d="$(grep -n '^## DEGRADED EXIT' "$s" | head -1 | cut -d: -f1)"
  c="$(grep -n '^D1\. COMMENT' "$s" | head -1 | cut -d: -f1)"
  u="$(grep -n '^D2\. ' "$s" | head -1 | cut -d: -f1)"
  [ -n "$d" ] && [ "$d" -lt "$c" ]
  [ -n "$c" ] && [ -n "$u" ] && [ "$c" -lt "$u" ]
  sed -n "${c},${u}p" "$s" | grep -q 'FRESHNESS:'
  sed -n "${c},${u}p" "$s" | grep -q 'NEEDS:'
}

@test "no consumer tells a drain agent to run hand-to-human (only the triager hands a bead on)" {
  run grep -nE '^[[:space:]]*(hand-to-human|\$ hand-to-human) ' \
    "$work/mp/pb/skills/drain-stuck/SKILL.md" "$work/mp/pb/skills/drain-one/SKILL.md" \
    "$work/mp/pb/commands/drain-beads.md"
  [ "$status" -eq 1 ]
}

@test "release policy park is documented as ESCALATE in pb:drain-one" {
  grep -q "ESCALATES it through .pb:drain-stuck" "$work/mp/pb/skills/drain-one/SKILL.md"
  grep -q 'ESCALATE the bead through `pb:drain-stuck`' "$work/mp/pb/skills/drain-one/references/land.md"
}

@test "an unblock release strips attention together with human" {
  run grep -nE -e '--remove-label human,human-focus-required' "$work/mp/pb/commands/unblock-human-beads.md"
  [ "$status" -eq 1 ]
  grep -q -e '--remove-label human,attention,human-focus-required' "$work/mp/pb/commands/unblock-human-beads.md"
}

@test "mutant: a direct --add-label human in drain-stuck is caught" {
  mutate "$(stuck)" 'bd update <id> --add-label escalated --status open --assignee "" --actor "ID"' 'bd update <id> --add-label human --status open --assignee "" --actor "ID"'
  run scan "$work/mp"
  [ -n "$output" ]
  [[ "$output" == *"drain-stuck/SKILL.md"* ]]
}

@test "mutant: attention written by hand is caught even next to a planned-operator-work mention" {
  mutate "$(stuck_ref close-as-moot)" '--labels human,worktree-review' '--labels human,attention,worktree-review'
  run scan "$work/mp"
  [[ "$output" == *"drain-stuck/references/close-as-moot.md"* ]]
}

@test "mutant: a bead-grooming flag that writes human is caught" {
  mutate "$work/mp/bead-grooming/skills/bead-grooming/SKILL.md" 'bd update <id> --add-label escalated' 'bd update <id> --add-label human'
  run scan "$work/mp"
  [[ "$output" == *"bead-grooming/SKILL.md"* ]]
}

@test "mutant: a human write with no planned-operator-work mention above it is caught" {
  # Strip every mention in the phase-plan-verifier; its create line then has no justification.
  sed -i.bak -e 's/planned operator work/other work/g' -e 's/LV-2/LV-9/g' "$work/mp/plan-decompose/agents/phase-plan-verifier.md"
  run scan "$work/mp"
  [[ "$output" == *"phase-plan-verifier.md"* ]]
}

@test "mutant: a findings comment step that no longer precedes the escalate step is caught" {
  mutate "$(stuck)" 'D1. COMMENT what you tried' 'D9. COMMENT what you tried'
  run grep -n '^D1\. COMMENT' "$(stuck)"
  [ "$status" -ne 0 ]
}

@test "mutant: splitting the escalate into two updates fails the one-call check" {
  mutate "$(stuck)" 'bd update <id> --add-label escalated --status open --assignee "" --actor "ID"' 'bd update <id> --add-label escalated --actor "ID"'
  run grep -qF 'bd update <id> --add-label escalated --status open --assignee "" --actor "ID"' "$(stuck)"
  [ "$status" -ne 0 ]
}

@test "the NEEDS vocabulary is NEEDS: SCOPE: versus NEEDS: DECISION: in every document that states it" {
  s="$(stuck)"
  grep -qF 'NEEDS: SCOPE:' "$s"
  grep -qF 'NEEDS: DECISION:' "$s"
  grep -qF 'NEEDS: SCOPE:' "$work/mp/pb/skills/drain-one/references/hazards.md"
  grep -qF 'NEEDS: SCOPE:' "$work/mp/plan-decompose/agents/packet-implementer.md"
  grep -qF 'NEEDS: SCOPE:' "$work/mp/plan-decompose/skills/plan-decompose/references/reconcile.md"
}

@test "no document invents a needs-reconcile label or role" {
  run grep -rn 'needs-reconcile' "$work/mp/pb" "$work/mp/plan-decompose"
  [ "$status" -eq 1 ]
}

# Operator ruling (Phillip, 2026-11-03): a docket-wide SCOPE pattern is handled by the
# split-triager FILING one reconcile bead for a drain agent (plan-decompose mode reconcile),
# with no new role, label or plan-decompose access. PBE_SPLIT_PROMPT is the reference prompt.
reconcile_prompt_ok() {
  grep -qF 'plan-decompose skill in mode reconcile' "$1" \
    && grep -qF 'bd search "plan-decompose reconcile of docket' "$1" \
    && grep -qF 'RECONCILE-FILED:' "$1" \
    && ! grep -qE -- '--add-label[ =]needs-reconcile' "$1"
}

@test "the split-triager prompt files one deduped reconcile bead per docket and comments its id" {
  : "${PBE_SPLIT_PROMPT:?}"
  reconcile_prompt_ok "$PBE_SPLIT_PROMPT"
  grep -qF 'ONE reconcile bead' "$PBE_SPLIT_PROMPT"
}

@test "mutant: a split-triager prompt that does not dedupe the reconcile bead is flagged" {
  cp "$PBE_SPLIT_PROMPT" "$work/p.txt"; chmod u+w "$work/p.txt"
  mutate "$work/p.txt" 'bd search "plan-decompose reconcile of docket' 'bd list "x'
  run reconcile_prompt_ok "$work/p.txt"
  [ "$status" -ne 0 ]
}

@test "mutant: a split-triager prompt that writes a needs-reconcile label is flagged" {
  cp "$PBE_SPLIT_PROMPT" "$work/p.txt"; chmod u+w "$work/p.txt"
  printf '%s\n' 'bd update X --add-label needs-reconcile' >> "$work/p.txt"
  run reconcile_prompt_ok "$work/p.txt"
  [ "$status" -ne 0 ]
}

split_request_read_ok() {
  grep -qF 'support-request list --bead {{.BeadID}} --status closed --json --bd-dir' "$1" \
    && grep -qF 'stuck:' "$1" \
    && grep -qF 'A child of a split gets no edge to the request' "$1"
}

@test "the split-triager prompt reads the closed support-requests with --bd-dir and still names the stuck: comment" {
  : "${PBE_SPLIT_PROMPT:?}"
  split_request_read_ok "$PBE_SPLIT_PROMPT"
}

@test "mutant: a split-triager prompt without the request read is flagged" {
  cp "$PBE_SPLIT_PROMPT" "$work/p.txt"; chmod u+w "$work/p.txt"
  mutate "$work/p.txt" 'support-request list' 'bd list'
  run split_request_read_ok "$work/p.txt"
  [ "$status" -ne 0 ]
}

@test "mutant: a split-triager prompt without the --bd-dir tracker root is flagged" {
  cp "$PBE_SPLIT_PROMPT" "$work/p.txt"; chmod u+w "$work/p.txt"
  mutate "$work/p.txt" '--json --bd-dir' '--json'
  run split_request_read_ok "$work/p.txt"
  [ "$status" -ne 0 ]
}

# --- support-requests (responder side): the lifecycle reference SR-1 to SR-8 ---

LIFECYCLE=beads-lifecycle/skills/beads-lifecycle
SR_FOLD_LINE='Folded <request-id> (<resolution>, <responder>): <decision>'

# sr_ref_ok FILE: the reference holds every rule id and names the four helper verbs.
sr_ref_ok() {
  local id v
  [ -f "$1" ] || return 1
  for id in 1 2 3 4 5 6 7 8 9 10 11 12 13; do grep -qF "**SR-$id " "$1" || return 1; done
  for v in cancel-work ask-context pending fold; do grep -qF "$v" "$1" || return 1; done
}

# sr_row_ok FILE: SKILL.md's trigger table names the reference.
sr_row_ok() { grep -qF 'references/support-requests.md' "$1"; }

# sr_fold_line_count ROOT: occurrences of the notes-line form across the consumers and the skill.
sr_fold_line_count() {
  local root="$1" f n=0 c
  for f in "${CONSUMERS[@]}" "$LIFECYCLE/SKILL.md" "$LIFECYCLE/references/support-requests.md"; do
    c=$(grep -cF "$SR_FOLD_LINE" "$root/$f" || true)
    n=$((n + c))
  done
  echo "$n"
}

@test "support-requests: the reference exists, holds SR-1 to SR-13 and names the helper verbs" {
  sr_ref_ok "$PBE_MARKETPLACE/$LIFECYCLE/references/support-requests.md"
}

@test "support-requests: the SKILL.md trigger table names the reference" {
  sr_row_ok "$PBE_MARKETPLACE/$LIFECYCLE/SKILL.md"
}

@test "support-requests: the fold notes-line form is stated exactly once" {
  [ "$(sr_fold_line_count "$PBE_MARKETPLACE")" -eq 1 ]
}

@test "mutant: a reference missing SR-5 is flagged" {
  f="$work/mp/$LIFECYCLE/references/support-requests.md"
  mutate "$f" '**SR-5 ' '**SR-X '
  run sr_ref_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: a reference that no longer names cancel-work is flagged" {
  f="$work/mp/$LIFECYCLE/references/support-requests.md"
  sed -i.bak 's/cancel-work/cancel_work/g' "$f"
  run sr_ref_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: a trigger table without the reference row is flagged" {
  f="$work/mp/$LIFECYCLE/SKILL.md"
  mutate "$f" 'references/support-requests.md' 'references/other.md'
  run sr_row_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: a second statement of the fold notes line in a consumer is flagged" {
  printf '%s\n' "$SR_FOLD_LINE" >> "$work/mp/pb/skills/drain-one/SKILL.md"
  [ "$(sr_fold_line_count "$work/mp")" -ne 1 ]
}

# The respond branch of drain-one (a claimed support-request is answered, not implemented).
RESPOND=pb/skills/drain-one/references/respond.md

# respond_ok ROOT: the step index routes support-request to respond.md, which holds no close and
# no isolation verb and names the release after ask-context; the claim steps name SR-8.
respond_ok() {
  local r="$1"
  grep -qF 'references/respond.md' "$r/pb/skills/drain-one/SKILL.md" || return 1
  grep -qF '`support-request`' "$r/pb/skills/drain-one/SKILL.md" || return 1
  grep -q 'bd close' "$r/$RESPOND" && return 1
  grep -Eq 'pb drain (isolate|renew|release)|pg-gwm|git worktree' "$r/$RESPOND" && return 1
  awk '/ask-context/ { seen = 1 } seen && /support-request release/ { ok = 1 } END { exit ok ? 0 : 1 }' "$r/$RESPOND" || return 1
  grep -qF 'SR-8' "$r/pb/commands/drain-beads.md" || return 1
  grep -qF 'SR-8' "$r/pb/skills/drain-one/references/worker-mode.md" || return 1
}

@test "respond branch: routing, no close, no isolation verb, release after ask-context, SR-8 pointers" {
  respond_ok "$PBE_MARKETPLACE"
}

@test "respond branch: no file holds the fold notes-line form" {
  [ "$(grep -cF "$SR_FOLD_LINE" "$PBE_MARKETPLACE/$RESPOND" || true)" -eq 0 ]
}

@test "mutant: a step index without the respond.md route is flagged" {
  sed -i.bak 's|references/respond.md|references/other.md|g' "$work/mp/pb/skills/drain-one/SKILL.md"
  run respond_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a bd close in respond.md is flagged" {
  printf 'bd close x\n' >>"$work/mp/$RESPOND"
  run respond_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: an isolation verb in respond.md is flagged" {
  printf 'pb drain isolate\n' >>"$work/mp/$RESPOND"
  run respond_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: respond.md without the release after ask-context is flagged" {
  sed -i.bak 's/support-request release/support-request relax/' "$work/mp/$RESPOND"
  run respond_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a drain-beads command without SR-8 is flagged" {
  mutate "$work/mp/pb/commands/drain-beads.md" 'SR-8' 'SR-X'
  run respond_ok "$work/mp"
  [ "$status" -ne 0 ]
}

# The support-request class of /pb:unblock-human-beads: the FIRST row of the rubric, no bare close,
# every helper verb named, and the freshness check closes through `support-request withdraw`.
UNBLOCK=pb/commands/unblock-human-beads.md

# unblock_sr_ok ROOT
unblock_sr_ok() {
  local f="$1/$UNBLOCK" sec v
  # the first data row of the rubric table is the support-request class
  awk -F'|' '/^## Triage rubric/ { on = 1 } on && /^\| *[0-9]/ { print $3; exit }' "$f" | grep -q 'support-request' || return 1
  sec="$(awk '/^## Class 0 /{ on = 1; next } on && /^## / { exit } on' "$f")"
  [ -n "$sec" ] || return 1
  printf '%s\n' "$sec" | grep -q 'bd close' && return 1
  for v in respond decline send-back not-now ask-context cancel-work 'support-request blocks'; do
    printf '%s\n' "$sec" | grep -qF -- "$v" || return 1
  done
  printf '%s\n' "$sec" | grep -qF -- '--responder operator' || return 1
  awk '/^## Freshness check/ { on = 1; next } on && /^## / { exit } on' "$f" | grep -qF 'support-request withdraw' || return 1
}

@test "unblock support-request class: first rubric row, no bare close, verbs named, freshness withdraw" {
  unblock_sr_ok "$PBE_MARKETPLACE"
}

@test "mutant: a rubric whose first row is not the support-request class is flagged" {
  mutate "$work/mp/$UNBLOCK" '| 0   | **support-request**' '| 0   | **other-class**'
  run unblock_sr_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a bare bd close in the support-request class is flagged" {
  sed -i.bak 's|^## Class 0 .*|&\nbd close x|' "$work/mp/$UNBLOCK"
  run unblock_sr_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a support-request class without cancel-work is flagged" {
  mutate "$work/mp/$UNBLOCK" 'cancel-work' 'cancel-wark'
  run unblock_sr_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a freshness check without support-request withdraw is flagged" {
  mutate "$work/mp/$UNBLOCK" 'support-request withdraw --request' 'support-request wipe --request'
  run unblock_sr_ok "$work/mp"
  [ "$status" -ne 0 ]
}

# The unstick sweep handles support-requests: the batch worker closes through cancel-work and keeps
# the human rung on a request; the command runs withdraw-orphans after prepare.
UNSTICK_WORKER=pb/agents/unstick-batch-worker.md
UNSTICK_CMD=pb/commands/unstick-beads.md

# unstick_sr_ok ROOT
unstick_sr_ok() {
  local w="$1/$UNSTICK_WORKER" c="$1/$UNSTICK_CMD"
  awk '/^6\. \*\*Stale or done/{ on = 1; next } on && /^[0-9]+\. /{ exit } on' "$w" | grep -qF 'cancel-work' || return 1
  awk '/^5\. \*\*`human` label/{ on = 1; next } on && /^[0-9]+\. /{ exit } on' "$w" | grep -qF 'type `support-request`' || return 1
  grep -qF 'pb unstick withdraw-orphans --workdir WORKDIR --root ROOT --actor ACTOR' "$c" || return 1
}

@test "unstick support-requests: cancel-work close rule, human-rung exception, withdraw-orphans" {
  unstick_sr_ok "$PBE_MARKETPLACE"
}

@test "mutant: a stale-or-done rule without cancel-work is flagged" {
  mutate "$work/mp/$UNSTICK_WORKER" 'support-request cancel-work' 'support-request cancel-wark'
  run unstick_sr_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a human rule without the support-request exception is flagged" {
  mutate "$work/mp/$UNSTICK_WORKER" 'A bead of type `support-request` keeps' 'A bead of kind x keeps'
  run unstick_sr_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a command without withdraw-orphans is flagged" {
  mutate "$work/mp/$UNSTICK_CMD" 'withdraw-orphans' 'withdraw-orphan'
  run unstick_sr_ok "$work/mp"
  [ "$status" -ne 0 ]
}

# Bead grooming leaves support-requests alone and skips a bead that waits on one.
GROOM=bead-grooming/skills/bead-grooming/SKILL.md

# groom_sr_ok FILE: both copies of the sweep query exclude the type, the open-request skip is
# present with its helper and fallback, and the skill points at SR-1 without the fold notes line.
groom_sr_ok() {
  local f="$1"
  [ "$(grep -cE -- 'exclude-label .*--exclude-type support-request' "$f")" -eq 2 ] || return 1
  grep -qF 'support-request list --bead <id> --status open' "$f" || return 1
  grep -qF 'bd dep list <id> --type blocks --json' "$f" || return 1
  grep -qF 'SR-1' "$f" || return 1
  grep -qF "$SR_FOLD_LINE" "$f" && return 1
  return 0
}

@test "bead-grooming: both query copies exclude support-request, open-request beads are skipped, no fold line" {
  groom_sr_ok "$PBE_MARKETPLACE/$GROOM"
}

@test "mutant: a grooming skill whose quick-reference query drops the type exclusion is flagged" {
  f="$work/mp/$GROOM"
  mutate "$f" '| `bd list --status open --exclude-label escalated,attention,human-focus,human-focus-required,human,has-acceptance-criteria --exclude-type' '| `bd list --status open --exclude-label escalated,attention,human-focus,human-focus-required,human,has-acceptance-criteria --x'
  run groom_sr_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: a grooming skill whose sweep step drops the type exclusion is flagged" {
  f="$work/mp/$GROOM"
  mutate "$f" 'has-acceptance-criteria --exclude-type support-request --limit 0' 'has-acceptance-criteria --limit 0'
  run groom_sr_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: a grooming skill without the open-request skip is flagged" {
  f="$work/mp/$GROOM"
  mutate "$f" 'support-request list --bead <id> --status open' 'bd list --bead <id>'
  run groom_sr_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: a grooming skill that restates the fold notes line is flagged" {
  f="$work/mp/$GROOM"
  printf '%s\n' "$SR_FOLD_LINE" >> "$f"
  run groom_sr_ok "$f"
  [ "$status" -ne 0 ]
}

# --- support-requests (filing side): SR-9 to SR-13, the degraded exit, D-9 ---

SR_REF="$LIFECYCLE/references/support-requests.md"

# lifecycle_files ROOT: every file of the lifecycle skill.
lifecycle_files() { find "$1/$LIFECYCLE" -type f -name '*.md'; }

# escalated_write_ok ROOT: the escalated label write on a work bead appears only in the SR-13
# paragraph of the reference.
escalated_write_ok() {
  local root="$1" f n
  while IFS= read -r f; do
    [ "$f" = "$root/$SR_REF" ] && continue
    grep -qF -- '--add-label escalated' "$f" && return 1
  done < <(lifecycle_files "$root")
  n=$(awk '/^\*\*SR-13 / { on = 1 } on && /--add-label escalated/ { c++ } END { print c + 0 }' "$root/$SR_REF")
  [ "$n" -eq 1 ] && [ "$(grep -cF -- '--add-label escalated' "$root/$SR_REF")" -eq 1 ]
}

# no_label_flag_ok ROOT: no lifecycle rule tells a stuck agent to write human or attention with a
# label flag (the planned-operator-work create in the worktree-review reference is the exception).
no_label_flag_ok() {
  local root="$1" f
  while IFS= read -r f; do
    case "$f" in */worktree-review.md) continue ;; esac
    grep -qE -- '--add-label (human|attention)|--labels [a-z,-]*(human|attention)' "$f" && return 1
  done < <(find "$root/$LIFECYCLE/references" -type f -name '*.md')
  return 0
}

# d9_ok FILE: the D-9 exception for a support-request is present.
d9_ok() { grep -qF 'a support-request MAY block a bead with open children' "$1"; }

# sr_filing_ok FILE: SR-9 names the withdrawn exception and SR-12 the responder rule.
sr_filing_ok() {
  awk '/^\*\*SR-9 / { on = 1; next } /^\*\*SR-10 / { on = 0 } on' "$1" | grep -qF '`withdrawn` request does not' || return 1
  awk '/^\*\*SR-12 / { on = 1; next } /^\*\*SR-13 / { on = 0 } on' "$1" | grep -qF '`responder` is `triager`'
}

@test "filing: escalated is written on a work bead only inside the degraded exit" {
  escalated_write_ok "$PBE_MARKETPLACE"
}

@test "filing: no lifecycle rule writes human or attention with a label flag" {
  no_label_flag_ok "$PBE_MARKETPLACE"
}

@test "filing: the D-9 exception is present" {
  d9_ok "$PBE_MARKETPLACE/$LIFECYCLE/references/blocker-modeling.md"
}

@test "filing: SR-9 names the withdrawn exception and SR-12 the responder rule" {
  sr_filing_ok "$PBE_MARKETPLACE/$SR_REF"
}

@test "mutant: an escalated write outside the degraded exit is flagged" {
  printf '%s\n' 'bd update <id> --add-label escalated --status open' >>"$work/mp/$LIFECYCLE/references/escalation-labels.md"
  run escalated_write_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a rule that writes human with a label flag is flagged" {
  printf '%s\n' 'bd update <id> --add-label human' >>"$work/mp/$LIFECYCLE/references/blocker-modeling.md"
  run no_label_flag_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a blocker-modeling file without the D-9 exception is flagged" {
  f="$work/mp/$LIFECYCLE/references/blocker-modeling.md"
  mutate "$f" 'a support-request MAY block a bead with open children' 'a support-request MUST NOT block a bead'
  run d9_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: an SR-9 without the withdrawn exception is flagged" {
  f="$work/mp/$SR_REF"
  mutate "$f" '`withdrawn` request does not' '`closed` request does not'
  run sr_filing_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: an SR-12 without the responder rule is flagged" {
  f="$work/mp/$SR_REF"
  mutate "$f" '`responder` is `triager`' '`responder` is `agent`'
  run sr_filing_ok "$f"
  [ "$status" -ne 0 ]
}

@test "mutant: a reference missing SR-13 is flagged" {
  f="$work/mp/$SR_REF"
  mutate "$f" '**SR-13 ' '**SR-X '
  run sr_ref_ok "$f"
  [ "$status" -ne 0 ]
}

# --- drain-stuck FILE REQUESTS exit: the stop files requests, the degraded exit keeps escalate ---

# file_requests ROOT: path of the FILE REQUESTS reference under ROOT.
file_requests() { printf '%s\n' "$1/pb/skills/drain-stuck/references/file-requests.md"; }

# stop_release_ok ROOT: the stop exit (the step 6 text of SKILL.md and file-requests.md up to its
# plain-release fallback) names support-request release and writes no label flag.
stop_release_ok() {
  local root="$1" s="$1/pb/skills/drain-stuck/SKILL.md" f
  f="$(file_requests "$root")"
  grep -qF 'support-request release --bead <id>' "$f" || return 1
  awk '/^6\. FILE REQUESTS/ { on = 1 } /^## DEGRADED EXIT/ { on = 0 } on' "$s" | grep -qF 'release once through the helper' || return 1
  awk '/^6\. FILE REQUESTS/ { on = 1 } /^## DEGRADED EXIT/ { on = 0 } on' "$s" | grep -q -- '--add-label' && return 1
  grep -q -- '--add-label' "$f" && return 1
  return 0
}

# escalated_in_degraded_ok ROOT: every `--add-label escalated` line of drain-stuck lies between the
# DEGRADED EXIT heading and the next heading, and no reference of drain-stuck carries one.
escalated_in_degraded_ok() {
  local root="$1" d="$1/pb/skills/drain-stuck" n inside r
  n=$(grep -c -- '--add-label escalated' "$d/SKILL.md")
  inside=$(awk '/^## DEGRADED EXIT/ { on = 1; next } /^## / { on = 0 } on && /--add-label escalated/ { c++ } END { print c + 0 }' "$d/SKILL.md")
  [ "$n" -gt 0 ] && [ "$n" -eq "$inside" ] || return 1
  for r in "$d"/references/*.md; do
    grep -q -- '--add-label escalated' "$r" && return 1
  done
  return 0
}

# stop_filed_ok ROOT: file-requests.md names --stop-filed and --stop-linked.
stop_filed_ok() {
  local f
  f="$(file_requests "$1")"
  grep -qF -- '--stop-filed' "$f" && grep -qF -- '--stop-linked' "$f"
}

# reclaim_before_release_ok ROOT: in file-requests.md the order list reclaims before it releases.
reclaim_before_release_ok() {
  local f r l
  f="$(file_requests "$1")"
  r="$(grep -n '^3\. Run `pb drain reclaim`' "$f" | head -1 | cut -d: -f1)"
  l="$(grep -n '^4\. Release once through the helper' "$f" | head -1 | cut -d: -f1)"
  [ -n "$r" ] && [ -n "$l" ] && [ "$r" -lt "$l" ]
}

# kept_isolation_ok ROOT: the kept outcome line names the drain-one isolation step.
kept_isolation_ok() {
  grep -F 'outcome=kept' "$(file_requests "$1")" | grep -qF 'isolation step'
}

# skip_filed_ok ROOT: drain-beads.md passes the filed request ids to --skip.
skip_filed_ok() {
  grep -qF 'as `--skip <id>`, so it never claims a request it filed' "$1/pb/commands/drain-beads.md"
}

# cancel_work_ok ROOT: close-as-moot.md closes a moot bead with an open request blocker through cancel-work.
cancel_work_ok() {
  grep -qF 'support-request cancel-work' "$1/pb/skills/drain-stuck/references/close-as-moot.md"
}

# no_fold_line_ok ROOT: no pb or plan-decompose file states the fold notes-line form (rule SR-3
# fixes it in the lifecycle reference only).
no_fold_line_ok() {
  ! grep -rqF 'Folded <request-id>' "$1/pb" "$1/plan-decompose"
}

@test "filing: the stop exit releases through support-request release and writes no label flag" {
  stop_release_ok "$work/mp"
}

@test "filing: --add-label escalated appears in drain-stuck only in the degraded exit section" {
  escalated_in_degraded_ok "$work/mp"
}

@test "filing: file-requests.md names --stop-filed" {
  stop_filed_ok "$work/mp"
}

@test "filing: the reclaim precedes the release" {
  reclaim_before_release_ok "$work/mp"
}

@test "filing: the kept outcome names the isolation step" {
  kept_isolation_ok "$work/mp"
}

@test "filing: drain-beads.md passes the filed request ids to --skip" {
  skip_filed_ok "$work/mp"
}

@test "filing: close-as-moot.md names cancel-work" {
  cancel_work_ok "$work/mp"
}

@test "filing: no pb or plan-decompose file states the fold notes-line form" {
  no_fold_line_ok "$work/mp"
}

@test "mutant: a stop exit that writes a label flag is flagged" {
  mutate "$(file_requests "$work/mp")" 'support-request release --bead <id> --actor "ID"' 'bd update <id> --add-label escalated --actor "ID"'
  run stop_release_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: an escalated write above the degraded exit is flagged" {
  mutate "$(stuck)" '## DEGRADED EXIT' '## DEGRADED PATH'
  run escalated_in_degraded_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: an escalated write in a drain-stuck reference is flagged" {
  printf '%s\n' 'bd update <id> --add-label escalated' >>"$(stuck_ref defer-on-event)"
  run escalated_in_degraded_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: file-requests.md without --stop-filed is flagged" {
  mutate "$(file_requests "$work/mp")" '--stop-filed' '--filed-so-far'
  run stop_filed_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a release before the reclaim is flagged" {
  mutate "$(file_requests "$work/mp")" '3. Run `pb drain reclaim`' '5. Run `pb drain reclaim`'
  run reclaim_before_release_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a kept outcome without the isolation step is flagged" {
  mutate "$(file_requests "$work/mp")" 'isolation step' 'first step'
  run kept_isolation_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a drain-beads.md that drops the filed ids from --skip is flagged" {
  mutate "$work/mp/pb/commands/drain-beads.md" 'so it never claims a request it filed' 'so it claims what it likes'
  run skip_filed_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a close-as-moot.md without cancel-work is flagged" {
  mutate "$(stuck_ref close-as-moot)" 'support-request cancel-work' 'support-request close'
  run cancel_work_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a drain file that states the fold notes-line form is flagged" {
  printf '%s\n' 'Folded <request-id> (<resolution>, <responder>): <decision>' >>"$(stuck_ref reclaim)"
  run no_fold_line_ok "$work/mp"
  [ "$status" -ne 0 ]
}

# --- the other producers (bead grooming, the phase-plan verifier) file support-requests ---

VERIFIER=plan-decompose/agents/phase-plan-verifier.md

# degraded_only_ok FILE LINEPAT: the file has at least one line matching LINEPAT (a label write)
# and every such line lies under a "Degraded exit" heading, before the next heading.
degraded_only_ok() {
  local f="$1" pat="$2" n inside
  n=$(awk -v p="$pat" '$0 ~ p { c++ } END { print c + 0 }' "$f")
  inside=$(awk -v p="$pat" '/^#+ Degraded exit/ { on = 1; next } /^#+ / { on = 0 } on && $0 ~ p { c++ } END { print c + 0 }' "$f")
  [ "$n" -gt 0 ] && [ "$n" -eq "$inside" ]
}

groom_files_ok() {
  grep -qF 'support-request file --blocks <id> --kind question' "$1/$GROOM" &&
    degraded_only_ok "$1/$GROOM" '^ *bd update <id> --add-label escalated'
}

verifier_files_ok() {
  grep -qF 'support-request file --kind question --rung human --blocks <trigger-bead-id>' "$1/$VERIFIER" &&
    degraded_only_ok "$1/$VERIFIER" '^ *`?bd create .*--labels human'
}

@test "producers: bead grooming names support-request file and labels only in its degraded exit" {
  groom_files_ok "$work/mp"
}

@test "producers: the phase-plan verifier names support-request file and labels only in its degraded exit" {
  verifier_files_ok "$work/mp"
}

@test "mutant: a grooming skill without support-request file is flagged" {
  # The command appears in the section and in the quick-reference row: rewrite both.
  mutate "$work/mp/$GROOM" 'support-request file --blocks <id> --kind question' 'support-request list --blocks <id> --kind question'
  mutate "$work/mp/$GROOM" 'support-request file --blocks <id> --kind question' 'support-request list --blocks <id> --kind question'
  run groom_files_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a grooming skill whose escalated write leaves the degraded exit is flagged" {
  mutate "$work/mp/$GROOM" '## Degraded exit' '## Fallback'
  run groom_files_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a verifier without support-request file is flagged" {
  mutate "$work/mp/$VERIFIER" 'support-request file --kind question --rung human' 'support-request file --kind question --rung none'
  run verifier_files_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a verifier whose human write leaves the degraded exit is flagged" {
  mutate "$work/mp/$VERIFIER" '### Degraded exit' '### Fallback'
  run verifier_files_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a verifier degraded-exit human write with no planned-operator-work mention is caught" {
  sed -i.bak -e 's/planned operator work/other work/g' -e 's/LV-2/LV-9/g' "$work/mp/$VERIFIER"
  run scan "$work/mp"
  [[ "$output" == *"phase-plan-verifier.md"* ]]
}

# The one-time conversion (/pb:convert-stops and its batch worker): labels come off only after
# every request is filed, a dry run names no writing verb outside the marked writes section, every
# request carries filed_by=conversion, and every helper and bd call carries the tracker root.
CONVERT_WORKER=pb/agents/convert-batch-worker.md
CONVERT_CMD=pb/commands/convert-stops.md

# convert_ok ROOT
convert_ok() {
  local w="$1/$CONVERT_WORKER" c="$1/$CONVERT_CMD"
  local nf nr
  nf="$(grep -n -m1 -F 'support-request file' "$w" | cut -d: -f1)"
  nr="$(grep -n -m1 -F -e '--remove-label' "$w" | cut -d: -f1)"
  [ -n "$nf" ] && [ -n "$nr" ] && [ "$nf" -lt "$nr" ] || return 1
  grep -qF -- '## Writes (NOT in a dry run' "$w" || return 1
  [ -z "$(awk '/^## Writes/{ on = 1; next } /^## /{ on = 0 } !on && (/support-request file/ || /support-request add-bead/ || /bd -C ROOT update/ || /--remove-label/)' "$w")" ] || return 1
  grep -qF -- '--meta filed_by=conversion' "$w" || return 1
  [ "$(grep -cE '^[[:space:]]*support-request file ' "$w")" -ge 1 ] || return 1
  [ -z "$(awk '/^[[:space:]]*support-request / && !/--bd-dir ROOT/' "$w")" ] || return 1
  [ -z "$(awk '/^[[:space:]]*bd / && !/^[[:space:]]*bd -C ROOT /' "$w")" ] || return 1
  grep -qF 'pb convert-stops prepare --workdir WORKDIR --dir ROOT' "$c" || return 1
}

@test "convert-stops: labels removed after filing, dry run names no write outside the writes section, filed_by, tracker root everywhere" {
  convert_ok "$PBE_MARKETPLACE"
}

@test "mutant: a worker that removes labels before filing is flagged" {
  sed -i.bak 's/support-request file/support-request fileX/' "$work/mp/$CONVERT_WORKER"
  echo 'support-request file --blocks x --bd-dir ROOT' >>"$work/mp/$CONVERT_WORKER"
  run convert_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a writing verb outside the marked writes section is flagged" {
  echo 'support-request file --blocks x --bd-dir ROOT' >>"$work/mp/$CONVERT_WORKER"
  run convert_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a worker that never names filed_by=conversion is flagged" {
  sed -i.bak 's/--meta filed_by=conversion/--meta filed_by=other/' "$work/mp/$CONVERT_WORKER"
  run convert_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a helper call without the tracker root is flagged" {
  mutate "$work/mp/$CONVERT_WORKER" 'support-request list --bead <id> --filed-by conversion --json --bd-dir ROOT' 'support-request list --bead <id> --filed-by conversion --json'
  run convert_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a bd call without the tracker root is flagged" {
  mutate "$work/mp/$CONVERT_WORKER" 'bd -C ROOT show <id> --json' 'bd show <id> --json'
  run convert_ok "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: a command that does not pass the tracker root to prepare is flagged" {
  mutate "$work/mp/$CONVERT_CMD" 'pb convert-stops prepare --workdir WORKDIR --dir ROOT' 'pb convert-stops prepare --workdir WORKDIR'
  run convert_ok "$work/mp"
  [ "$status" -ne 0 ]
}

# --- code-written stops (router code): one request blocks the bead, the claim is released only
# after the edge read-back, and the work bead carries none of escalated, human, attention ---

# stop_docs_ok RUNBOOK ADR: the runbook states the three outcomes of a stop on an unlabeled work
# bead, and the ADR names the enum without add-human and the loader's rejection of it.
stop_docs_ok() {
  local runbook="$1" adr="$2"
  grep -qF 'files ONE open `support-request` that blocks the work bead' "$runbook" || return 1
  grep -qF 'released only after the blocking edge is read back' "$runbook" || return 1
  grep -qF 'carries none of `escalated`, `human` or `attention`' "$runbook" || return 1
  grep -qF '`unclaim|escalate|support-request`' "$adr" || return 1
  grep -qF '`add-human` is a hard' "$adr" || return 1
  grep -qF 'rejects it with a message naming `support-request`' "$adr" || return 1
}

@test "code-written stops: the runbook and the ADR state the one-request, release-after-read-back and no-label outcomes" {
  : "${PBE_RUNBOOK:?}" "${PBE_ADR:?}"
  stop_docs_ok "$PBE_RUNBOOK" "$PBE_ADR"
}

@test "mutant: a runbook that drops the read-back ordering is flagged" {
  : "${PBE_RUNBOOK:?}" "${PBE_ADR:?}"
  cp "$PBE_RUNBOOK" "$work/runbook.md"
  mutate "$work/runbook.md" 'released only after the blocking edge is read back' 'released at once'
  run stop_docs_ok "$work/runbook.md" "$PBE_ADR"
  [ "$status" -ne 0 ]
}

@test "mutant: a runbook that lets the work bead carry a label is flagged" {
  : "${PBE_RUNBOOK:?}" "${PBE_ADR:?}"
  cp "$PBE_RUNBOOK" "$work/runbook.md"
  mutate "$work/runbook.md" 'carries none of `escalated`, `human` or `attention`' 'carries `human`'
  run stop_docs_ok "$work/runbook.md" "$PBE_ADR"
  [ "$status" -ne 0 ]
}

@test "mutant: an ADR that keeps add-human in the enum is flagged" {
  : "${PBE_RUNBOOK:?}" "${PBE_ADR:?}"
  cp "$PBE_ADR" "$work/adr.md"
  mutate "$work/adr.md" '`unclaim|escalate|support-request`' '`unclaim|add-human|escalate|support-request`'
  run stop_docs_ok "$PBE_RUNBOOK" "$work/adr.md"
  [ "$status" -ne 0 ]
}
