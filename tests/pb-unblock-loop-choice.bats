#!/usr/bin/env bats
# bats file_tags=type:unit
# Guard for the loop choice at the top of /pb:unblock-human-beads: the new pg-wi-flow loop runs
# by default, and the old procedure stays reachable behind --old.
#
# Environment (set by the flake check, or by hand for a local run):
#   PBUL_CMD   (default: the repo file) path to claude-marketplace/pb/commands/unblock-human-beads.md
#   PBUL_PLUGIN  (default: the repo file) path to claude-marketplace/pb/.claude-plugin/plugin.json

PBUL_CMD="${PBUL_CMD:-$BATS_TEST_DIRNAME/../claude-marketplace/pb/commands/unblock-human-beads.md}"
PBUL_PLUGIN="${PBUL_PLUGIN:-$BATS_TEST_DIRNAME/../claude-marketplace/pb/.claude-plugin/plugin.json}"

joined() { tr '\n' ' ' <"$1" | tr -s ' '; }

# The text of the "Loop choice" section (up to the next level-2 heading).
choice() {
  awk '/^## Loop choice/ { on = 1; print; next } on && /^## / { exit } on' "$PBUL_CMD" | tr '\n' ' ' | tr -s ' '
}

@test "the loop choice section comes before the actor id section" {
  local a b
  a="$(grep -n '^## Loop choice' "$PBUL_CMD" | head -1 | cut -d: -f1)"
  b="$(grep -n '^## Your actor id' "$PBUL_CMD" | head -1 | cut -d: -f1)"
  [ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]
}

@test "the default branch runs /pg-wi-flow:drain --attended with the arguments unchanged" {
  choice | grep -qF 'pg-wi-flow:drain'
  choice | grep -qF -- '--attended'
  choice | grep -qF 'unchanged'
}

@test "the default branch names --old when the new loop rejects an argument" {
  choice | grep -qF 'does not know an argument'
  choice | grep -qF 'name `--old`'
}

@test "the default branch stops and names --old when the skill is not available" {
  choice | grep -qF 'is not available'
  choice | grep -qF 'Never fall back'
}

@test "--old selects today's procedure, removed from the arguments first" {
  choice | grep -qF '`--old` PRESENT'
  choice | grep -qF 'Remove `--old`'
}

@test "the --monitor-if-empty restart text carries --old" {
  joined "$PBUL_CMD" | grep -qF 'args: "/pb:unblock-human-beads --old --monitor-if-empty'
  joined "$PBUL_CMD" | grep -qF '`/pb:unblock-human-beads --old --monitor-if-empty …`'
  if joined "$PBUL_CMD" | grep -qE '/pb:unblock-human-beads --monitor-if-empty'; then return 1; fi
}

@test "the frontmatter names --old" {
  awk 'NR==1 { next } /^---$/ { exit } { print }' "$PBUL_CMD" | grep -qF -- '--old'
}

@test "the pb plugin declares pg-wi-flow under uses, not requires" {
  jq -e '.uses | index("pg-wi-flow")' "$PBUL_PLUGIN"
  run jq -e '.requires | index("pg-wi-flow")' "$PBUL_PLUGIN"
  [ "$status" -ne 0 ]
}
