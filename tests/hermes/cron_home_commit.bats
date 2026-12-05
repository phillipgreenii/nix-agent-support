#!/usr/bin/env bats
# The built home-commit job script (home/programs/hermes/cron/home-commit.sh) against a throwaway
# git repository.
#
#   HOME_COMMIT_SCRIPT=<built home-commit.sh> bats cron_home_commit.bats
#
# The directory and the tracked paths are the script's baked values, overridden here through the
# HERMES_CHECK_ variables the header honours.

setup() {
  R="$BATS_TEST_TMPDIR/repo"
  mkdir -p "$R"
  git -C "$R" init --quiet -b main
  git -C "$R" config user.name fixture
  git -C "$R" config user.email fixture@example.invalid
  git -C "$R" config commit.gpgsign false
  printf 'scratch/\n' >"$R/.gitignore"
  mkdir -p "$R/skills" "$R/memories"
  printf 'v1\n' >"$R/skills/a.md"
  printf 'soul\n' >"$R/SOUL.md"
  git -C "$R" add -A
  git -C "$R" commit --quiet -m initial
  export HOME="$BATS_TEST_TMPDIR/home"
  mkdir -p "$HOME"
  export HERMES_CHECK_HOME_COMMIT_DIR="$R"
  export HERMES_CHECK_HOME_COMMIT_PATHS=$'skills\nSOUL.md\nmemories\n'
}

commits() { git -C "$R" rev-list --count HEAD; }

@test "a change under skills/ is committed with a message listing it" {
  printf 'v2\n' >"$R/skills/a.md"
  printf 'new\n' >"$R/skills/b.md"
  run bash "$HOME_COMMIT_SCRIPT"
  [ "$status" -eq 0 ]
  [ "${lines[-1]}" = '{"wakeAgent": false}' ]
  [ "$(commits)" = 2 ]
  msg="$(git -C "$R" log -1 --format=%B)"
  [[ "$msg" == *"skills/a.md"* ]]
  [[ "$msg" == *"skills/b.md"* ]]
  [ -z "$(git -C "$R" status --porcelain)" ]
}

@test "no change means no commit" {
  run bash "$HOME_COMMIT_SCRIPT"
  [ "$status" -eq 0 ]
  [ "${lines[-1]}" = '{"wakeAgent": false}' ]
  [ "$(commits)" = 1 ]
}

@test "a change to SOUL.md and a new file under memories/ are committed" {
  printf 'soul2\n' >"$R/SOUL.md"
  printf 'm\n' >"$R/memories/m.md"
  run bash "$HOME_COMMIT_SCRIPT"
  [ "$status" -eq 0 ]
  [ "$(commits)" = 2 ]
  files="$(git -C "$R" show --name-only --format= HEAD)"
  [[ "$files" == *"SOUL.md"* ]]
  [[ "$files" == *"memories/m.md"* ]]
}

@test "a deleted tracked file is committed" {
  rm "$R/skills/a.md"
  run bash "$HOME_COMMIT_SCRIPT"
  [ "$status" -eq 0 ]
  [ "$(commits)" = 2 ]
  [[ "$(git -C "$R" show --name-status --format= HEAD)" == *"D"*"skills/a.md"* ]]
}

@test "a path the .gitignore excludes is not committed" {
  mkdir -p "$R/skills/scratch"
  printf 'x\n' >"$R/skills/scratch/tmp.md"
  HERMES_CHECK_HOME_COMMIT_PATHS=$'skills\nscratch\n'
  export HERMES_CHECK_HOME_COMMIT_PATHS
  mkdir -p "$R/scratch"
  printf 'x\n' >"$R/scratch/ignored.md"
  run bash "$HOME_COMMIT_SCRIPT"
  [ "$status" -eq 0 ]
  [ "$(commits)" = 1 ]
  [ -z "$(git -C "$R" ls-files scratch)" ]
}

@test "a change outside the tracked paths is not committed, and a staged one stays staged" {
  printf 'other\n' >"$R/other.txt"
  git -C "$R" add other.txt
  printf 'v2\n' >"$R/skills/a.md"
  run bash "$HOME_COMMIT_SCRIPT"
  [ "$status" -eq 0 ]
  [ "$(commits)" = 2 ]
  [ -z "$(git -C "$R" show --name-only --format= HEAD | grep other.txt)" ]
  [[ "$(git -C "$R" diff --cached --name-only)" == *"other.txt"* ]]
}

@test "a directory that is not a git repository fails without waking the model" {
  mkdir "$BATS_TEST_TMPDIR/plain"
  HERMES_CHECK_HOME_COMMIT_DIR="$BATS_TEST_TMPDIR/plain" run bash "$HOME_COMMIT_SCRIPT"
  [ "$status" -ne 0 ]
}
