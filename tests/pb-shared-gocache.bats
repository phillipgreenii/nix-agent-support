#!/usr/bin/env bats
# bats file_tags=type:unit
# Guard for the shared Go build cache (agent rule L-5): nothing in the pb plugin (the drain
# skills, drain agents and commands that brief validation and lander runs) may create a private
# GOCACHE or go-build-* directory, and the drain-one skill states that validation and landing use
# the shared cache. The only private fallback is the one L-5 itself documents, outside this plugin.
#
# Environment: PBD_PB_DIR  path to the pb plugin root

setup() {
  PBD_PB_DIR="${PBD_PB_DIR:-$BATS_TEST_DIRNAME/../claude-marketplace/pb}"
  work="$BATS_TEST_TMPDIR/pb"
  cp -R "$PBD_PB_DIR" "$work"
  chmod -R u+w "$work"
}

# private_cache ROOT: print every line that sets a private GOCACHE or names a go-build-* dir.
private_cache() {
  grep -rnE '(^|[^A-Za-z_])GOCACHE=|export GOCACHE|go-build-' "$1" || true
}

@test "no pb plugin file sets a private GOCACHE or names a go-build-* cache" {
  run private_cache "$work"
  [ -z "$output" ]
}

@test "the drain-one skill tells validation and landing to use the shared GOCACHE" {
  grep -q 'MUST use the shared `GOCACHE`' "$work/skills/drain-one/SKILL.md"
}

@test "negative control: a lander brief that sets a private GOCACHE is caught" {
  printf 'GOCACHE=/tmp/go-build-x go test ./...\n' >>"$work/skills/drain-one/SKILL.md"
  run private_cache "$work"
  [ -n "$output" ]
}
