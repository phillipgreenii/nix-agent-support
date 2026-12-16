#!/usr/bin/env bats
# A strict_env pg-wrap run passes CLAUDE_CODE_TMPDIR to its child when the spec's
# keep list names it, and drops it when the list does not. A pool session starts
# through pg-wrap with strict_env = true, so this is what lets the swept scratch
# root reach the session. The rendered pool specs list the variable (checked by
# the pg-router-ccpool-handler eval check in flake.nix); this test proves pg-wrap
# honours that keep entry with the real binary.
#
# Inputs (set by the flake check): PG_WRAP_BIN (pg-wrap), ENV_BIN (coreutils env).

setup() {
  # The flake check sets both; the commit-time unit hook runs this file bare, so
  # fall back to pg-wrap on PATH and the system env.
  PG_WRAP_BIN="${PG_WRAP_BIN:-$(command -v pg-wrap || true)}"
  ENV_BIN="${ENV_BIN:-/usr/bin/env}"
  [ -n "$PG_WRAP_BIN" ] || skip "pg-wrap is not on PATH and PG_WRAP_BIN is unset"
  SPEC_DIR="$BATS_TEST_TMPDIR/spec"
  mkdir -p "$SPEC_DIR"
  SWEPT_ROOT="/Volumes/gitrepos/claude_code_tmp"
}

# write_spec NAME KEEP_TOML_ARRAY: a command-role style spec (empty exec).
write_spec() {
  cat >"$SPEC_DIR/$1.toml" <<EOF
schema_version = 1
wrap = []
exec = []
strict_env = true
keep = $2
EOF
}

@test "strict_env run passes CLAUDE_CODE_TMPDIR to the child when keep lists it" {
  write_spec kept '["BEADS_ACTOR", "CLAUDE_CODE_TMPDIR"]'
  run env -i PATH=/usr/bin:/bin CLAUDE_CODE_TMPDIR="$SWEPT_ROOT" \
    "$PG_WRAP_BIN" run --spec "$SPEC_DIR/kept.toml" -- "$ENV_BIN"
  [ "$status" -eq 0 ]
  [[ "$output" == *"CLAUDE_CODE_TMPDIR=$SWEPT_ROOT"* ]]
}

@test "strict_env run drops CLAUDE_CODE_TMPDIR when keep omits it (negative control)" {
  write_spec dropped '["BEADS_ACTOR"]'
  run env -i PATH=/usr/bin:/bin CLAUDE_CODE_TMPDIR="$SWEPT_ROOT" \
    "$PG_WRAP_BIN" run --spec "$SPEC_DIR/dropped.toml" -- "$ENV_BIN"
  [ "$status" -eq 0 ]
  [[ "$output" != *"CLAUDE_CODE_TMPDIR"* ]]
}
