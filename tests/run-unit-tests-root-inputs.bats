#!/usr/bin/env bats
# bats file_tags=type:unit
# The `run-unit-tests` hook wrapper hands pg-test-runner a registry whose
# `projectInputs` makes the repo-root bats suite (all of tests/) run only for a
# change to a file that suite reads. A flake.nix-only change selects no root
# suite; a change under tests/ or scripts/ still runs it. Runs the REAL
# pg-test-runner and bats against a throwaway repo, through the EXACT wrapper
# the pre-commit hook installs, in a clone path that differs from the
# canonical name (the registry key is the clone's directory name).
# Env (set by the flake check run-unit-tests-root-inputs): WRAPPER, RUNNER_BIN.

setup() {
  [[ -n "${WRAPPER-}" && -n "${RUNNER_BIN-}" ]] ||
    skip "WRAPPER/RUNNER_BIN come from the flake check run-unit-tests-root-inputs"
  work="$BATS_TEST_TMPDIR"
  repo="$work/nix-agent-support-wt-9"
  mkdir -p "$repo/tests" "$repo/scripts"
  git -C "$repo" init -q -b main
  # a.bats names scripts/s.sh; b.bats names nothing, so it must run only for a
  # change to b.bats itself (the hook selects bats files, not the whole tier).
  printf '#!/usr/bin/env bats\n# reads scripts/s.sh\n@test "root suite ran" { true; }\n' >"$repo/tests/a.bats"
  printf '#!/usr/bin/env bats\n@test "b ran" { false; }\n' >"$repo/tests/b.bats"
  printf '{ }\n' >"$repo/flake.nix"
  printf 'echo hi\n' >"$repo/scripts/s.sh"
  printf '# readme\n' >"$repo/README.md"
  export PG_TEST_RUNNER_LOCK_ROOT="$work/locks" PG_TEST_RUNNER_TMP_ROOT="$work/tmp"
  mkdir -p "$PG_TEST_RUNNER_LOCK_ROOT" "$PG_TEST_RUNNER_TMP_ROOT"
}

run_wrapper() {
  cd "$repo" || return 1
  run env -u NIX_BUILD_TOP -u IN_NIX_BUILD PATH="$RUNNER_BIN:$PATH" "$WRAPPER" "$@"
  echo "$output"
}

@test "a flake.nix-only change selects no root bats suite" {
  run_wrapper flake.nix
  [ "$status" -eq 0 ]
  [[ "$output" == *"[SKIP] "* ]]
  [[ "$output" != *"[PASS] "* ]]
}

@test "other root config-only files (README.md) select no root bats suite" {
  run_wrapper README.md
  [ "$status" -eq 0 ]
  [[ "$output" != *"[PASS] "* ]]
}

@test "a change under tests/ still runs the root bats suite" {
  run_wrapper tests/a.bats
  [ "$status" -eq 0 ]
  [[ "$output" == *"[PASS] "* ]]
}

@test "a change under scripts/ still runs the root bats suite" {
  run_wrapper scripts/s.sh
  [ "$status" -eq 0 ]
  [[ "$output" == *"[PASS] "* ]]
}

@test "flake.nix together with a tests/ file still runs the suite" {
  run_wrapper flake.nix tests/a.bats
  [ "$status" -eq 0 ]
  [[ "$output" == *"[PASS] "* ]]
}

@test "a change names only the bats files that mention it: an unrelated failing file is not run" {
  run_wrapper scripts/s.sh
  [ "$status" -eq 0 ]
  [[ "$output" == *"[PASS] "* ]]
}

@test "a changed bats file runs itself" {
  run_wrapper tests/b.bats
  [ "$status" -eq 10 ]
}

@test "a root-suite input no bats file names runs no bats file and passes" {
  mkdir -p "$repo/home/programs/x"
  printf '{ }\n' >"$repo/home/programs/x/default.nix"
  run_wrapper home/programs/x/default.nix
  [ "$status" -eq 0 ]
}

# A non-root bats project (packages/sub, with its own tests/*.bats) keeps its
# own unit command: the root-bats narrowing applies to the repo-root project
# only, so the sub project is never handed root-selected files (which do not
# exist under it) and is never turned into a no-op by an empty root selection.
add_sub_project() {
  mkdir -p "$repo/packages/sub/tests"
  printf '#!/usr/bin/env bats\n@test "sub suite ran" { touch "$BATS_TEST_DIRNAME/../sub-ran"; }\n' >"$repo/packages/sub/tests/sub.bats"
  printf 'echo sub\n' >"$repo/packages/sub/x.sh"
}

@test "a non-root bats project runs its own tests when the change selects a root bats file" {
  add_sub_project
  run_wrapper scripts/s.sh packages/sub/x.sh
  [ "$status" -eq 0 ]
  [[ "$output" != *"does not exist"* ]]
  [[ "$output" == *"[PASS] "*"packages/sub"* ]]
  [ -f "$repo/packages/sub/sub-ran" ]
}

@test "an empty root selection does not turn a non-root bats project into a no-op" {
  add_sub_project
  run_wrapper packages/sub/x.sh
  [ "$status" -eq 0 ]
  [ -f "$repo/packages/sub/sub-ran" ]
}

# Two or more affected root bats files reach root-bats-unit.sh through the real
# pg-test-runner invocation path as ONE argument, and every file runs.
@test "a change affecting two root bats files runs both without a usage error" {
  printf '#!/usr/bin/env bats\n# reads scripts/s.sh\n@test "second ran" { touch "$BATS_TEST_DIRNAME/../second-ran"; }\n' >"$repo/tests/a2.bats"
  run_wrapper scripts/s.sh
  [ "$status" -eq 0 ]
  [[ "$output" != *"usage"* ]]
  [[ "$output" == *"[PASS] "* ]]
  [ -f "$repo/second-ran" ]
}

@test "a change affecting three root bats files incl. a changed one runs all without a usage error" {
  printf '#!/usr/bin/env bats\n# reads scripts/s.sh\n@test "second ran" { true; }\n' >"$repo/tests/a2.bats"
  run_wrapper scripts/s.sh tests/a2.bats tests/a.bats
  [ "$status" -eq 0 ]
  [[ "$output" != *"usage"* ]]
}

@test "a change affecting hundreds of root bats files still reaches the unit command as one selection" {
  local i
  for i in $(seq 1 300); do
    printf '#!/usr/bin/env bats\n# reads scripts/s.sh\n@test "t" { true; }\n' >"$repo/tests/a-long-file-name-for-selection-$i.bats"
  done
  run_wrapper scripts/s.sh
  [ "$status" -eq 0 ]
  [[ "$output" != *"usage"* ]]
}

@test "git hook-style GIT_* variables in the environment do not break the root selection" {
  printf '#!/usr/bin/env bats\n# reads scripts/s.sh\n@test "second" { true; }\n' >"$repo/tests/a2.bats"
  cd "$repo" || return 1
  run env -u NIX_BUILD_TOP -u IN_NIX_BUILD GIT_DIR="$repo/.git" GIT_WORK_TREE="$repo" GIT_INDEX_FILE="$repo/.git/index" PATH="$RUNNER_BIN:$PATH" "$WRAPPER" scripts/s.sh
  echo "$output"
  [ "$status" -eq 0 ]
  [[ "$output" != *"usage"* ]]
}
