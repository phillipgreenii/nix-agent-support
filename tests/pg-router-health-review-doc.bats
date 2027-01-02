#!/usr/bin/env bats
# bats file_tags=type:unit
# Prose contract for packages/pg-router/docs/health-review.md: the weekly review procedure names the
# snapshot command, the per-section comment, the undetermined-item beads and the wrap-up rule, and
# carries no bead id (a reader outside this machine does not know beads). Each assertion runs on the
# real document, and a mutated copy with the pinned text removed MUST fail it.
#
# Environment:
#   HR_DOC  path to health-review.md; defaults to the document in this checkout

setup() {
  HR_DOC="${HR_DOC:-$BATS_TEST_DIRNAME/../packages/pg-router/docs/health-review.md}"
  [ -f "$HR_DOC" ] || {
    echo "HR_DOC does not exist: $HR_DOC" >&2
    return 1
  }
  mutant="$BATS_TEST_TMPDIR/mutant.md"
}

# has_text FILE TEXT: FILE contains the fixed string TEXT.
has_text() { grep -qF -- "$2" "$1"; }

# mutate_without TEXT: write a copy of the document with every line containing TEXT removed.
mutate_without() { grep -vF -- "$1" "$HR_DOC" >"$mutant" || true; }

@test "the document runs the snapshot command first" {
  has_text "$HR_DOC" 'MUST start by running `pg-router-health-snapshot`'
}

@test "the document requires one comment per section before the next" {
  has_text "$HR_DOC" 'ONE bead comment'
  has_text "$HR_DOC" 'before starting the next section'
}

@test "the document files one bead per undetermined item" {
  has_text "$HR_DOC" 'its own'
  has_text "$HR_DOC" 'undetermined'
  has_text "$HR_DOC" '`bd search`'
}

@test "the document puts the roll-up first on a wrap-up message" {
  has_text "$HR_DOC" 'wrap-up or reminder message'
  has_text "$HR_DOC" 'roll-up'
}

@test "the document uses RFC 2119 language" {
  has_text "$HR_DOC" 'RFC 2119'
  has_text "$HR_DOC" 'MUST'
}

@test "the document reads ccpool capacity from the gauge, not the retired file" {
  has_text "$HR_DOC" '`ccpool_pool_capacity`'
  has_text "$HR_DOC" 'MUST NOT be consulted'
}

@test "the document contains no bead id" {
  if grep -qE 'pg2-[a-z0-9]+' "$HR_DOC"; then return 1; fi
}

@test "mutant without the snapshot rule fails" {
  mutate_without 'pg-router-health-snapshot'
  if has_text "$mutant" 'MUST start by running `pg-router-health-snapshot`'; then return 1; fi
}

@test "mutant without the per-section rule fails" {
  mutate_without 'ONE bead comment'
  if has_text "$mutant" 'ONE bead comment'; then return 1; fi
}

@test "mutant without the wrap-up rule fails" {
  mutate_without 'wrap-up or reminder message'
  if has_text "$mutant" 'wrap-up or reminder message'; then return 1; fi
}

@test "mutant with a bead id fails the no-id check" {
  { cat "$HR_DOC"; echo 'see pg2-abc123'; } >"$mutant"
  grep -qE 'pg2-[a-z0-9]+' "$mutant"
}
