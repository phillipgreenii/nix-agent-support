#!/usr/bin/env bats
# bats file_tags=type:unit
# Reachability: every pointer in the pb, beads-lifecycle and session-wrapup skill text
# resolves (scripts/check-drain-pointers.sh), except the dated rows of
# tests/drain-pointers.allow. Each row names the phase that removes it; a row that no
# longer matches fails, so the fixing phase deletes it in its own commit.
#
# DP_REPO (set by the nix check) is a tree holding claude-marketplace/.

setup() {
  REPO="${DP_REPO:-$BATS_TEST_DIRNAME/..}"
  SCRIPT="${DP_SCRIPT:-$BATS_TEST_DIRNAME/../scripts/check-drain-pointers.sh}"
  ALLOW="${DP_ALLOW:-$BATS_TEST_DIRNAME/drain-pointers.allow}"
}

allowed_keys() {
  grep -v '^#' "$ALLOW" | grep -v '^$' | while IFS='|' read -r f k t _; do
    printf '%s|%s|%s\n' "$(echo "$f" | tr -d ' ')" "$(echo "$k" | tr -d ' ')" "$(echo "$t" | sed -e 's/^ *//' -e 's/ *$//')"
  done
}

@test "the real tree: every unresolved pointer is an allowlist row" {
  DP_ROOT="$REPO" run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  allowed_keys | sort >"$BATS_TEST_TMPDIR/allowed"
  printf '%s\n' "$output" | sort >"$BATS_TEST_TMPDIR/found"
  run comm -13 "$BATS_TEST_TMPDIR/allowed" "$BATS_TEST_TMPDIR/found"
  if [ -n "$output" ]; then
    # Name what was found: a bare `[ -z "$output" ]` failure hides it, and this test
    # has failed in full parallel runs while passing alone. Print the pointers, an
    # immediate re-scan (does the finding persist, or was the tree changing?) and the
    # tree state, on fd 3 so bats shows them.
    {
      printf 'unresolved pointers not in the allowlist:\n%s\n' "$output"
      printf 're-scan right after:\n%s\n' "$(DP_ROOT="$REPO" bash "$SCRIPT" 2>&1)"
      printf 'git status of claude-marketplace:\n%s\n' "$(git -C "$REPO" status --porcelain -- claude-marketplace 2>&1)"
    } >&3
  fi
  [ -z "$output" ]
}

@test "no stale allowlist row: every row still matches an unresolved pointer" {
  DP_ROOT="$REPO" run bash "$SCRIPT"
  printf '%s\n' "$output" | sort >"$BATS_TEST_TMPDIR/found"
  allowed_keys | sort >"$BATS_TEST_TMPDIR/allowed"
  run comm -23 "$BATS_TEST_TMPDIR/allowed" "$BATS_TEST_TMPDIR/found"
  [ -z "$output" ]
}

@test "every allowlist row names a phase and a date and a reason" {
  grep -v '^#' "$ALLOW" | grep -v '^$' | while IFS='|' read -r f k t phase date reason; do
    [[ "$(echo "$phase" | tr -d ' ')" =~ ^P[0-9][ab]?$ ]]
    [[ "$(echo "$date" | tr -d ' ')" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]
    [ -n "$(echo "$reason" | tr -d ' ')" ]
  done
}

mk_tree() { # a minimal marketplace of the shape the script needs (10 files)
  T="$BATS_TEST_TMPDIR/tree"
  M="$T/claude-marketplace"
  mkdir -p "$M/pb/skills/drain-one/references" "$M/pb/skills/drain-stuck/references" "$M/pb/commands" "$M/pb/agents" "$M/beads-lifecycle/skills/beads-lifecycle/references"
  for i in 1 2 3 4 5 6 7; do printf 'filler %s\n' "$i" >"$M/pb/commands/c$i.md"; done
  printf 'rules **B-1** defined\n' >"$M/beads-lifecycle/skills/beads-lifecycle/SKILL.md"
  printf 'x\n' >"$M/beads-lifecycle/skills/beads-lifecycle/references/probes.md"
  printf 'x\n' >"$M/pb/skills/drain-one/references/rules.md"
  printf 'x\n' >"$M/pb/skills/drain-stuck/references/reclaim.md"
  printf 'x\n' >"$M/pb/agents/a.md"
}

@test "control: a dangling references/ token is reported" {
  mk_tree
  printf 'Read references/missing.md now.\n' >"$M/pb/skills/drain-one/SKILL.md"
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" == *"pb/skills/drain-one/SKILL.md|ref|references/missing.md"* ]]
}

@test "control: an in-skill token resolves; a command resolves against drain-one" {
  mk_tree
  printf 'Read references/rules.md now.\n' >"$M/pb/skills/drain-one/SKILL.md"
  printf 'See references/rules.md.\n' >"$M/pb/commands/c1.md"
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" != *"|ref|"* ]]
}

@test "control: a cross-skill token resolves only when the skill is named within 3 lines" {
  mk_tree
  printf 'the `beads-lifecycle` skill:\n\nRead references/probes.md.\n' >"$M/pb/skills/drain-one/SKILL.md"
  printf 'Read references/probes.md.\n' >"$M/pb/skills/drain-stuck/SKILL.md"
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" != *"drain-one/SKILL.md|ref"* ]]
  [[ "$output" == *"drain-stuck/SKILL.md|ref|references/probes.md"* ]]
}

@test "control: a ../<skill>/references/ path resolves against the sibling skill" {
  mk_tree
  printf 'Read ../beads-lifecycle/references/probes.md and ../nope/references/x.md.\n' >"$M/pb/skills/drain-stuck/SKILL.md"
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" == *"../nope/references/x.md"* ]]
}

@test "control: an installed-path citation to a missing file is reported" {
  mk_tree
  printf 'Read ~/.local/share/pgii-marketplaces/m/pb/skills/drain-one/SKILL.md and ~/.local/share/pgii-marketplaces/m/pb/skills/drain-one/gone.md.\n' >"$M/pb/skills/drain-one/SKILL.md"
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" == *"|inst|"*"gone.md"* ]]
  [[ "$output" != *"|inst|"*"drain-one/SKILL.md"* ]]
}

@test "control: a cited rule id with no bold definition is reported" {
  mk_tree
  printf 'Per B-1 and B-9.\n' >"$M/pb/skills/drain-one/SKILL.md"
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" == *"|rule|B-9"* ]]
  [[ "$output" != *"|rule|B-1"$'\n'* ]]
}

@test "control: a missing quoted section title is reported" {
  mk_tree
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" == *"pb|title|STAMP REFUSAL"* ]]
}

@test "an empty tree is a liveness failure (exit 2)" {
  mkdir -p "$BATS_TEST_TMPDIR/empty/claude-marketplace/pb/commands"
  DP_ROOT="$BATS_TEST_TMPDIR/empty" run bash "$SCRIPT"
  [ "$status" -eq 2 ]
}

@test "control: a rule id matches only on id boundaries (B-1 defined does not define B-10 or XB-1)" {
  mk_tree
  printf 'Per B-1, B-10 and XB-1.\n' >"$M/pb/skills/drain-one/SKILL.md"
  DP_ROOT="$T" run bash "$SCRIPT"
  [[ "$output" == *"|rule|B-10"* ]]
  [[ "$output" != *"|rule|B-1"$'\n'* && "$output" != *"|rule|B-1" ]]
}
