#!/usr/bin/env bats
# bats file_tags=type:unit
# scripts/select-root-bats.sh picks the repo-root bats files a commit's changed
# files affect, so the run-unit-tests hook does not run the whole tier (which
# overran the 300 s cap). Real script against a throwaway fixture tree.

bats_require_minimum_version 1.5.0

setup() {
  repo="$BATS_TEST_TMPDIR/repo"
  mkdir -p "$repo/tests" "$repo/scripts" "$repo/home/programs/beads" "$repo/home/programs/ccpool"
  printf '# names scripts/s.sh\n' >"$repo/tests/a.bats"
  printf '# names home/programs/ccpool\n' >"$repo/tests/b.bats"
  printf '# names helper.nix and flake.nix\n' >"$repo/tests/c.bats"
  printf '# names nothing\n' >"$repo/tests/d.bats"
  : >"$repo/tests/helper.nix"
  : >"$repo/scripts/s.sh"
  : >"$repo/flake.nix"
  : >"$repo/home/programs/beads/default.nix"
  : >"$repo/home/programs/ccpool/x.nix"
  script="${BATS_TEST_DIRNAME}/../scripts/select-root-bats.sh"
  inputs="tests,scripts,home,flake.lock"
}

sel() { run bash "$script" "$repo" "$inputs" "$@"; }

@test "a changed bats file selects itself only" {
  sel tests/d.bats
  [ "$status" -eq 0 ]
  [ "$output" = "tests/d.bats" ]
}

@test "a changed script selects the bats files that name its path" {
  sel scripts/s.sh
  [ "$output" = "tests/a.bats" ]
}

@test "a file under a directory a bats file names selects that file" {
  sel home/programs/ccpool/x.nix
  [ "$output" = "tests/b.bats" ]
}

@test "a tests/ helper is matched by basename" {
  sel tests/helper.nix
  [ "$output" = "tests/c.bats" ]
}

@test "a root input no bats file names selects nothing" {
  sel home/programs/beads/default.nix
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "a file outside the inputs is ignored even when a bats file names it" {
  sel flake.nix
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "the beads module change set (module, tests nix file, flake.nix) selects nothing" {
  sel home/programs/beads/default.nix tests/beads-custom-types-hm.nix flake.nix
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "several changed files give a sorted union without duplicates" {
  sel scripts/s.sh tests/a.bats home/programs/ccpool/x.nix
  [ "$output" = $'tests/a.bats\ntests/b.bats' ]
}

@test "a missing argument is a usage error" {
  run bash "$script" "$repo"
  [ "$status" -eq 2 ]
}

# scripts/root-bats-unit.sh applies that selection to the repo-root bats
# project only: pg-test-runner runs it from each bats project's directory with
# the language's unchanged unit command after `--` (here `echo`, so the argv it
# would run is printed).
unit() { run bash "${BATS_TEST_DIRNAME}/../scripts/root-bats-unit.sh" "$@"; }

@test "root-bats-unit: in the repo root the last argument becomes the selected files" {
  cd "$repo" || return 1
  unit "$repo" $'tests/a.bats\ntests/b.bats' -- echo bats --jobs 4 tests/
  [ "$status" -eq 0 ]
  [ "$output" = "bats --jobs 4 tests/a.bats tests/b.bats" ]
}

@test "root-bats-unit: a comma-separated selection of several files is accepted" {
  cd "$repo" || return 1
  unit "$repo" "tests/a.bats,tests/b.bats,tests/c.bats" -- echo bats --jobs 4 tests/
  [ "$status" -eq 0 ]
  [ "$output" = "bats --jobs 4 tests/a.bats tests/b.bats tests/c.bats" ]
}

@test "root-bats-unit: in the repo root an empty selection runs nothing and passes" {
  cd "$repo" || return 1
  unit "$repo" "" -- false
  [ "$status" -eq 0 ]
  [[ "$output" == *"no repo-root bats file is affected"* ]]
}

@test "root-bats-unit: in a nested bats project the command runs unchanged" {
  mkdir -p "$repo/packages/sub/tests"
  cd "$repo/packages/sub" || return 1
  unit "$repo" $'tests/a.bats' -- echo bats --jobs 4 tests/
  [ "$status" -eq 0 ]
  [ "$output" = "bats --jobs 4 tests/" ]
}

@test "root-bats-unit: an empty selection does not turn a nested project into a no-op" {
  mkdir -p "$repo/packages/sub/tests"
  cd "$repo/packages/sub" || return 1
  unit "$repo" "" -- echo bats tests/
  [ "$status" -eq 0 ]
  [ "$output" = "bats tests/" ]
}

@test "root-bats-unit: a missing -- separator is a usage error" {
  unit "$repo" "" echo x
  [ "$status" -eq 2 ]
}

@test "root-bats-unit: a usage error names the argc and every argument, quoted" {
  # Wrong shape: the third argument is not "--"; one argument is empty and one
  # contains a space and a comma.
  run --separate-stderr bash "${BATS_TEST_DIRNAME}/../scripts/root-bats-unit.sh" "" "a b,c" x
  [ "$status" -eq 2 ]
  [[ "$stderr" == *"root-bats-unit: usage: root-bats-unit.sh <repo-root> <selected> -- <unit-command>..."* ]]
  [[ "$stderr" == *"root-bats-unit: argc=3"* ]]
  [[ "$stderr" == *"root-bats-unit: arg[1]=''"* ]]
  [[ "$stderr" == *"root-bats-unit: arg[2]=a\\ b\\,c"* ]]
  [[ "$stderr" == *"root-bats-unit: arg[3]=x"* ]]
}

@test "root-bats-unit: a usage error with no arguments reports argc=0" {
  run --separate-stderr bash "${BATS_TEST_DIRNAME}/../scripts/root-bats-unit.sh"
  [ "$status" -eq 2 ]
  [[ "$stderr" == *"root-bats-unit: argc=0"* ]]
}
