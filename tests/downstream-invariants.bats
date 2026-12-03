#!/usr/bin/env bats
# bats file_tags=type:unit
# The contract with the downstream workspace flake that greps this repository's plugin
# text: paths AND content stay true while the drain context diet moves things around. A
# phase that would break one fails here, in its own commit, before any sibling sees it.
#
# DI_REPO (set by the nix check) is a tree holding claude-marketplace/.

setup() {
  MP="${DI_REPO:-$BATS_TEST_DIRNAME/..}/claude-marketplace"
}

has() { grep -qF -- "$2" "$1"; }
has_word() { grep -qw -- "$2" "$1"; }

@test "drain-one/SKILL.md exists and names pb and wtdone" {
  f="$MP/pb/skills/drain-one/SKILL.md"
  [ -f "$f" ]
  has_word "$f" pb
  has "$f" wtdone
}

@test "agents/drain-implementer.md names bgrun, pg-hooks and prek" {
  f="$MP/pb/agents/drain-implementer.md"
  [ -f "$f" ]
  for w in bgrun pg-hooks prek; do has "$f" "$w"; done
}

@test "drain-stuck/SKILL.md names hand-to-human and jq" {
  f="$MP/pb/skills/drain-stuck/SKILL.md"
  [ -f "$f" ]
  has "$f" hand-to-human
  has_word "$f" jq
}

@test "drain-stuck escalate-precondition.md names rg" {
  f="$MP/pb/skills/drain-stuck/references/escalate-precondition.md"
  [ -f "$f" ]
  has_word "$f" rg
}

@test "handoff-bead/SKILL.md names handoff-create" {
  f="$MP/beads-lifecycle/skills/handoff-bead/SKILL.md"
  [ -f "$f" ]
  has "$f" handoff-create
}

@test "premise-freshness-probes.md exists and contains bd fd git jq pjira rg as whole words" {
  f="$MP/beads-lifecycle/skills/beads-lifecycle/references/premise-freshness-probes.md"
  [ -f "$f" ]
  for w in bd fd git jq pjira rg; do has_word "$f" "$w"; done
}

@test "negative control: a drain-one copy without wtdone fails the check" {
  m="$BATS_TEST_TMPDIR/SKILL.md"
  grep -v wtdone "$MP/pb/skills/drain-one/SKILL.md" >"$m"
  run has "$m" wtdone
  [ "$status" -ne 0 ]
}

@test "negative control: a probes copy without the word jq fails the whole-word check" {
  m="$BATS_TEST_TMPDIR/probes.md"
  sed -e 's/jq/JQ/g' "$MP/beads-lifecycle/skills/beads-lifecycle/references/premise-freshness-probes.md" >"$m"
  run has_word "$m" jq
  [ "$status" -ne 0 ]
}

@test "negative control: a substring is not a whole word (pbx is not pb)" {
  m="$BATS_TEST_TMPDIR/x.md"
  printf 'only pbx here\n' >"$m"
  run has_word "$m" pb
  [ "$status" -ne 0 ]
}
