#!/usr/bin/env bats
# bats file_tags=type:unit
#
# Unit tests for bd-reconcile-types.bash: the union and the helpers around it.

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
  fi
  # shellcheck disable=SC1091
  source "${SCRIPTS_DIR}/bd-reconcile-types.bash"
}

@test "union keeps config, then table, then declared order" {
  [ "$(brt_union "a,b" "c" "d")" = "a,b,c,d" ]
}

@test "union drops duplicates, first occurrence wins" {
  [ "$(brt_union "a,b" "b,c" "a,c,d")" = "a,b,c,d" ]
}

@test "union of empty inputs is empty" {
  [ -z "$(brt_union "" "" "")" ]
  [ -z "$(brt_union)" ]
}

@test "union ignores empty inputs and empty names" {
  [ "$(brt_union "" "a,,b" "")" = "a,b" ]
}

@test "normalize_config reads the not-set text as empty" {
  [ -z "$(brt_normalize_config "types.custom (not set)")" ]
}

@test "normalize_config trims spaces and drops duplicates" {
  [ "$(brt_normalize_config "a, b,a ")" = "a,b" ]
}

@test "table_csv accepts the bare object and the data envelope" {
  [ "$(echo '{"custom_types":["x","y"]}' | brt_table_csv)" = "x,y" ]
  [ "$(echo '{"data":{"custom_types":["x","y"]}}' | brt_table_csv)" = "x,y" ]
  [ -z "$(echo '{"data":{}}' | brt_table_csv)" ]
}

@test "missing lists the wanted names absent from have, in order" {
  [ "$(brt_missing "a,b" "b,c,a,d")" = "c,d" ]
  [ -z "$(brt_missing "a,b" "a")" ]
}
