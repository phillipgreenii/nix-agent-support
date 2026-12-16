#!/usr/bin/env bats
# bats file_tags=type:unit
# scripts/select-root-bats.sh picks the repo-root bats files a commit's changed
# files affect, so the run-unit-tests hook does not run the whole tier (which
# overran the 300 s cap). Real script against a throwaway fixture tree.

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
