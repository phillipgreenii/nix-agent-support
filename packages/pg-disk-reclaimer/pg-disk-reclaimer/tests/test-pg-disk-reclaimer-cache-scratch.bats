#!/usr/bin/env bats
# bats file_tags=type:unit
# Tests for pgdr-cache-scratch.bash, the library behind the registry item
# `cache-scratch-entries`: it removes top-level ~/.cache entries that are not on
# the tool-cache allowlist, were not modified anywhere in their tree for 30 days
# and have no open file.
#
# Hermetic: HOME is a temp directory holding a fake ~/.cache (tests/hermetic.bash),
# entries are backdated with `touch -t`, and the REAL find, chmod, rm and lsof run.
# The real ~/.cache is never read.
bats_require_minimum_version 1.5.0
load 'hermetic'
load 'sweep-tools'

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)"
  fi
  LIB="$SCRIPTS_DIR/pgdr-cache-scratch.bash"
  TEST_DIR="$(cd -P "$(mktemp -d)" && pwd -P)"
  pgdr_test_isolate "$TEST_DIR"
  pgdr_test_assert_hermetic "$TEST_DIR"
  CACHE="$HOME/.cache"
  mkdir -p "$CACHE"
  ALLOW="$TEST_DIR/allow.txt"
  printf '%s\n' nix uv .DS_Store taskfile >"$ALLOW"
  # shellcheck disable=SC1090
  source "$LIB"
}

teardown() {
  exec 9<&- 2>/dev/null || true
  chmod -R u+rwX "$TEST_DIR" 2>/dev/null || true
  rm -rf "$TEST_DIR"
}

# backdate <days> <path>: set the mtime of the path and everything under it.
backdate() {
  local t
  t="$(date -d "$1 days ago" +%Y%m%d%H%M 2>/dev/null)" || t="$(date -v-"$1"d +%Y%m%d%H%M)"
  find "$2" -exec touch -h -t "$t" {} +
}

# mkentry <name> <days>: a directory with a nested file, all backdated.
mkentry() {
  mkdir -p "$CACHE/$1/sub"
  echo data >"$CACHE/$1/sub/file"
  backdate "$2" "$CACHE/$1"
}

@test "an allowlisted entry is kept even when old" {
  pgdr_require_sweep_tools
  mkentry nix 90
  run pgdr_cache_scratch apply 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [ -d "$CACHE/nix/sub" ]
}

@test "a 31-day-old non-allowlisted entry is removed" {
  pgdr_require_sweep_tools
  mkentry abandoned-scratch 31
  run pgdr_cache_scratch apply 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [[ $output == *"removed: $CACHE/abandoned-scratch"* ]]
  [ ! -e "$CACHE/abandoned-scratch" ]
}

@test "an entry with one file modified 29 days ago is kept" {
  pgdr_require_sweep_tools
  mkentry mostly-old 90
  echo fresh >"$CACHE/mostly-old/sub/recent"
  # backdate the new file to 29 days, then put the directories back to 90 days
  # (non-recursively) so the only recent mtime in the tree is that one file
  backdate 29 "$CACHE/mostly-old/sub/recent"
  touch -t "$(date -d '90 days ago' +%Y%m%d%H%M 2>/dev/null || date -v-90d +%Y%m%d%H%M)" "$CACHE/mostly-old/sub" "$CACHE/mostly-old"
  run pgdr_cache_scratch apply 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [ -f "$CACHE/mostly-old/sub/recent" ]
}

@test "an old entry with an open file is kept" {
  pgdr_require_sweep_tools
  mkentry in-use 60
  exec 9<"$CACHE/in-use/sub/file"
  run pgdr_cache_scratch apply 30 "$ALLOW"
  exec 9<&-
  [ "$status" -eq 0 ]
  [ -f "$CACHE/in-use/sub/file" ]
  # once the file is closed the same entry is removed
  run pgdr_cache_scratch apply 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [ ! -e "$CACHE/in-use" ]
}

@test "a read-only Go-module-style tree is removed" {
  pgdr_require_sweep_tools
  mkdir -p "$CACHE/gomod/cache/download/example.com/m@v1.0.0/sub"
  echo pkg >"$CACHE/gomod/cache/download/example.com/m@v1.0.0/sub/x.go"
  backdate 45 "$CACHE/gomod"
  chmod -R a-w "$CACHE/gomod"
  run pgdr_cache_scratch apply 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [ ! -e "$CACHE/gomod" ]
}

@test "a symlink entry is never followed or removed" {
  pgdr_require_sweep_tools
  mkentry real-target 90
  ln -s "$CACHE/real-target" "$CACHE/link"
  find "$CACHE/link" -maxdepth 0 -exec touch -h -t 200001010000 {} +
  run pgdr_cache_scratch apply 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [ -L "$CACHE/link" ]
}

@test "dry lists candidates with sizes and removes nothing" {
  pgdr_require_sweep_tools
  mkentry old-one 40
  mkentry fresh-one 1
  mkentry uv 99
  run pgdr_cache_scratch dry 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [[ $output == *"would remove: $CACHE/old-one ("*" KiB)"* ]]
  [[ $output != *fresh-one* ]]
  [[ $output != *"$CACHE/uv"* ]]
  [ -d "$CACHE/old-one" ]
}

@test "size sums non-allowlisted entries regardless of age" {
  mkentry old-one 40
  mkentry fresh-one 1
  mkentry uv 99
  run pgdr_cache_scratch size 30 "$ALLOW"
  [ "$status" -eq 0 ]
  [[ $output =~ ^[0-9]+$ ]]
  [ "$output" -ge 2 ]
  # an empty cache sizes to 0
  rm -rf "$CACHE"
  run pgdr_cache_scratch size 30 "$ALLOW"
  [ "$output" = 0 ]
}

@test "bad arguments refuse with status 2 and remove nothing" {
  mkentry old-one 40
  run pgdr_cache_scratch apply 0 "$ALLOW"
  [ "$status" -eq 2 ]
  run pgdr_cache_scratch apply 30 "$TEST_DIR/missing"
  [ "$status" -eq 2 ]
  run pgdr_cache_scratch bogus 30 "$ALLOW"
  [ "$status" -eq 2 ]
  [ -d "$CACHE/old-one" ]
}

@test "the library passes shellcheck" {
  command -v shellcheck >/dev/null 2>&1 || skip "shellcheck not available"
  run shellcheck "$LIB"
  [ "$status" -eq 0 ]
}
