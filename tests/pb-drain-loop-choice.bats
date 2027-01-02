#!/usr/bin/env bats
# bats file_tags=type:unit
# Guard for the loop choice at the top of /pb:drain-beads: the new pg-wi-flow loop runs by
# default, and the old procedure stays reachable behind --old.
#
# Environment (set by the flake check, or by hand for a local run):
#   PBDL_CMD      (default: the repo file) path to claude-marketplace/pb/commands/drain-beads.md
#   PBDL_MONITOR  (default: the repo file) path to the drain-one loop-monitor.md reference
#   PBDL_PLUGIN   (default: the repo file) path to claude-marketplace/pb/.claude-plugin/plugin.json

PBDL_CMD="${PBDL_CMD:-$BATS_TEST_DIRNAME/../claude-marketplace/pb/commands/drain-beads.md}"
PBDL_MONITOR="${PBDL_MONITOR:-$BATS_TEST_DIRNAME/../claude-marketplace/pb/skills/drain-one/references/loop-monitor.md}"
PBDL_PLUGIN="${PBDL_PLUGIN:-$BATS_TEST_DIRNAME/../claude-marketplace/pb/.claude-plugin/plugin.json}"

joined() { tr '\n' ' ' <"$1" | tr -s ' '; }

# The text of the "Loop choice" section (up to the next level-2 heading).
choice() {
  awk '/^## Loop choice/ { on = 1; print; next } on && /^## / { exit } on' "$PBDL_CMD" | tr '\n' ' ' | tr -s ' '
}

@test "the loop choice section comes before the actor id section" {
  local a b
  a="$(grep -n '^## Loop choice' "$PBDL_CMD" | head -1 | cut -d: -f1)"
  b="$(grep -n '^## Your actor id' "$PBDL_CMD" | head -1 | cut -d: -f1)"
  [ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]
}

@test "the default branch runs /pg-wi-flow:drain with the arguments unchanged" {
  choice | grep -qF 'pg-wi-flow:drain'
  choice | grep -qF 'unchanged'
}

@test "the default branch names --old when the new loop rejects an argument" {
  choice | grep -qF 'does not know an argument'
  choice | grep -qF 'name `--old`'
}

@test "the default branch stops and names --old when the skill is not available" {
  choice | grep -qF 'is not available'
  choice | grep -qF 'name `--old`'
  choice | grep -qF 'Never fall back'
}

@test "--old selects today's procedure, removed from the arguments first" {
  choice | grep -qF '`--old` PRESENT'
  choice | grep -qF 'remove `--old`'
}

@test "both --monitor-if-empty restart texts carry --old" {
  joined "$PBDL_CMD" | grep -qF 'args: "/pb:drain-beads --old --monitor-if-empty'
  joined "$PBDL_MONITOR" | grep -qF 'args: "/pb:drain-beads --old --monitor-if-empty'
  joined "$PBDL_MONITOR" | grep -qF '`/pb:drain-beads --old --monitor-if-empty …`'
  run bash -c 'tr "\n" " " <"$1" | tr -s " " | grep -qE "/pb:drain-beads --monitor-if-empty"' _ "$PBDL_CMD"
  [ "$status" -ne 0 ]
  run bash -c 'tr "\n" " " <"$1" | tr -s " " | grep -qE "/pb:drain-beads --monitor-if-empty"' _ "$PBDL_MONITOR"
  [ "$status" -ne 0 ]
}

@test "the frontmatter names --old" {
  awk 'NR==1 { next } /^---$/ { exit } { print }' "$PBDL_CMD" | grep -qF -- '--old'
}

@test "the pb plugin declares pg-wi-flow under uses, not requires" {
  jq -e '.uses | index("pg-wi-flow")' "$PBDL_PLUGIN"
  run jq -e '.requires | index("pg-wi-flow")' "$PBDL_PLUGIN"
  [ "$status" -ne 0 ]
}
