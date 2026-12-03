#!/usr/bin/env bats
# bats file_tags=type:unit
# scripts/check-plugin-self-contained.sh over the real pb, beads-lifecycle and
# session-wrapup plugins (with the dated allow rows) and over fixtures with negative and
# positive controls.
#
# PSC_REPO (set by the nix check) is a tree holding claude-marketplace/.

setup() {
  REPO="${PSC_REPO:-$BATS_TEST_DIRNAME/..}"
  SCRIPT="${PSC_SCRIPT:-$BATS_TEST_DIRNAME/../scripts/check-plugin-self-contained.sh}"
  ALLOW="${PSC_ALLOW:-$BATS_TEST_DIRNAME/plugin-self-contained.allow}"
  P="$BATS_TEST_TMPDIR/demo"
  mkdir -p "$P/skills/s/scripts" "$P/commands" "$P/agents"
  printf 'x\n' >"$P/skills/s/scripts/helper.sh"
}

@test "the real plugins pass with the dated allow rows" {
  run bash "$SCRIPT" --allow "$ALLOW" "$REPO/claude-marketplace/pb" "$REPO/claude-marketplace/beads-lifecycle" "$REPO/claude-marketplace/session-wrapup"
  [ "$status" -eq 0 ]
  [[ "$output" == *"ok: "* ]]
}

@test "without the allow rows the real plugins fail (the rows are load-bearing)" {
  run bash "$SCRIPT" "$REPO/claude-marketplace/pb"
  [ "$status" -eq 1 ]
  [[ "$output" == *"points outside the plugin"* ]]
}

@test "negative control: an instruction to read a docs/guides file fails" {
  printf 'Read docs/guides/thing.md first.\n' >"$P/skills/s/SKILL.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 1 ]
  [[ "$output" == *"docs/guides/thing.md"* ]]
}

@test "negative control: packages/, home/programs/, flake.nix, /Volumes/ and a sibling plugin path fail" {
  printf 'a packages/x/y b home/programs/z c flake.nix d /Volumes/q e claude-marketplace/other/skills/s/SKILL.md\n' >"$P/commands/c.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 1 ]
  for t in packages/x/y home/programs/z flake.nix /Volumes/q claude-marketplace/other/skills/s/SKILL.md; do
    [[ "$output" == *"$t"* ]]
  done
}

@test "positive control: a git -C use on the workspace repository passes" {
  printf 'Run git -C <repo> log -3 docs/adr to see the ADRs.\n' >"$P/commands/c.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 0 ]
}

@test "positive control: an installed path and a target CLAUDE.md pass" {
  printf 'Read ~/.local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/skills/s/SKILL.md and the repo CLAUDE.md.\n' >"$P/commands/c.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 0 ]
}

@test "positive control: a scripts/ token naming a file inside the plugin passes; a missing one fails" {
  printf 'Run scripts/helper.sh and scripts/gone.sh.\n' >"$P/skills/s/SKILL.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 1 ]
  [[ "$output" == *"scripts/gone.sh"* ]]
  [[ "$output" != *"scripts/helper.sh"* ]]
}

@test "positive control: the plugin's own claude-marketplace path passes" {
  printf 'See claude-marketplace/demo/skills/s/SKILL.md.\n' >"$P/commands/c.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 0 ]
}

@test "an allow row keyed on file and token covers the hit; a row matching nothing fails" {
  printf 'Read docs/guides/thing.md first.\n' >"$P/skills/s/SKILL.md"
  printf 'demo/skills/s/SKILL.md | docs/guides/thing.md | P9 | 2026-12-03 | test\n' >"$BATS_TEST_TMPDIR/a1"
  run bash "$SCRIPT" --allow "$BATS_TEST_TMPDIR/a1" "$P"
  [ "$status" -eq 0 ]
  printf 'demo/skills/s/SKILL.md | docs/guides/other.md | P9 | 2026-12-03 | test\n' >"$BATS_TEST_TMPDIR/a2"
  run bash "$SCRIPT" --allow "$BATS_TEST_TMPDIR/a2" "$P"
  [ "$status" -eq 1 ]
  [[ "$output" == *"stale allow row"* ]]
}

@test "an ADR number is reported as info and does not fail" {
  printf 'Per ADR 0105 the labels are fixed.\n' >"$P/commands/c.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 0 ]
  [[ "$output" == *"info:"* ]]
}

@test "evals are not scanned and an empty plugin is a liveness failure" {
  mkdir -p "$P/skills/s/evals"
  printf 'docs/guides/x.md\n' >"$P/skills/s/evals/e.md"
  run bash "$SCRIPT" "$P"
  [ "$status" -eq 2 ]
}
