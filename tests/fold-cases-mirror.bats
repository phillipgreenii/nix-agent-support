#!/usr/bin/env bats
# bats file_tags=type:unit
# The fold case table has two copies, one per module (the support-request helper
# and pb), so neither module imports the other. This check fails when they
# differ, and a mutant copy with one case changed proves it bites.
#
# Environment (set by the flake check, or by hand for a local run):
#   FOLD_SOURCE  path to packages/support-request/testdata/fold-cases.json
#   FOLD_MIRROR  path to packages/pb/internal/drain/testdata/fold-cases.json
# Both default to the files of the checkout this test sits in.

bats_require_minimum_version 1.5.0

setup() {
  FOLD_SOURCE="${FOLD_SOURCE:-$BATS_TEST_DIRNAME/../packages/support-request/testdata/fold-cases.json}"
  FOLD_MIRROR="${FOLD_MIRROR:-$BATS_TEST_DIRNAME/../packages/pb/internal/drain/testdata/fold-cases.json}"
  work="$(mktemp -d)"
  cp "$FOLD_MIRROR" "$work/mirror.json"
  chmod u+w "$work/mirror.json"
}

teardown() {
  rm -rf "$work"
}

@test "the two copies of the fold case table are byte-identical" {
  run cmp "$FOLD_SOURCE" "$FOLD_MIRROR"
  [ "$status" -eq 0 ]
}

@test "the table holds at least twelve cases" {
  n="$(jq length "$FOLD_SOURCE")"
  [ "$n" -ge 12 ]
}

@test "a copy with one case name changed is detected" {
  sed -i.bak 's/one answered/one answeRed/' "$work/mirror.json"
  if cmp -s "$FOLD_SOURCE" "$work/mirror.json"; then return 1; fi
}

@test "a copy with one want list changed is detected" {
  jq '.[1].want = ["r-changed"]' "$work/mirror.json" >"$work/mutant.json"
  if cmp -s "$FOLD_SOURCE" "$work/mutant.json"; then return 1; fi
}

@test "a copy with one trailing byte added is detected" {
  printf ' ' >>"$work/mirror.json"
  if cmp -s "$FOLD_SOURCE" "$work/mirror.json"; then return 1; fi
}
