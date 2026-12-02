#!/usr/bin/env bats
# bats file_tags=type:unit
# Tests for pgdr-stray-gcroots.bash, the library behind the registry item
# `stray-nix-gcroots`: it lists (dry) and removes (apply) user-owned out-links that
# keep store paths alive through the auto GC-root directory and that are neither
# canonical roots nor allowed links of a swept tmp root.
#
# Hermetic: the auto directory and the store prefix are fixture directories under
# the test root (tests/hermetic.bash points PGDR_GCROOTS_AUTO_DIR and
# PGDR_NIX_STORE_DIR there), links are backdated with `touch -h`, and the REAL
# find, readlink and rm run. The real /nix/var/nix/gcroots/auto is never read.
bats_require_minimum_version 1.5.0
load 'hermetic'

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)"
  fi
  LIB="$SCRIPTS_DIR/pgdr-stray-gcroots.bash"
  TEST_DIR="$(cd -P "$(mktemp -d)" && pwd -P)"
  pgdr_test_isolate "$TEST_DIR"
  pgdr_test_assert_hermetic "$TEST_DIR"
  mkdir -p "$PGDR_GCROOTS_AUTO_DIR" "$PGDR_NIX_STORE_DIR"
  CANON="$TEST_DIR/canonical.txt"
  SWEPT="$TEST_DIR/swept.tsv"
  CC_ROOT="$TEST_DIR/claude_code_tmp"
  BT_ROOT="$TEST_DIR/build_tmp"
  mkdir -p "$CC_ROOT" "$BT_ROOT"
  : >"$CC_ROOT/.claude-code-tmp-root"
  : >"$BT_ROOT/.build-tmp-root"
  # the default canonical list, re-rooted under the test root
  cat >"$CANON" <<EOF
$TEST_DIR/nix-var/profiles/*
$HOME/.local/state/nix/profiles/*
$HOME/.nix-profile*
$HOME/.local/state/home-manager/gcroots/*
*/pg-hooks/gen-*/bundle
*/.flox/run/*
*/.devbox/nix/profile/*
*/.direnv/*
EOF
  printf '%s\t%s\t%s\t%s\n' "$CC_ROOT" .claude-code-tmp-root 3 shared "$BT_ROOT" .build-tmp-root 1 shared >"$SWEPT"
  # shellcheck disable=SC1090
  source "$LIB"
  N=0
}

teardown() {
  rm -rf "$TEST_DIR"
}

# stamp <days> <link>: backdate the link itself (not its target).
stamp() {
  local t
  t="$(date -d "$1 days ago" +%Y%m%d%H%M 2>/dev/null)" || t="$(date -v-"$1"d +%Y%m%d%H%M)"
  touch -h -t "$t" "$2"
}

# mk <link-path> <days>: an out-link to a fresh store path, registered in the auto
# directory the way nix does (auto entry -> out-link -> store path).
mk() {
  N=$((N + 1))
  mkdir -p "$(dirname "$1")"
  mkdir -p "$PGDR_NIX_STORE_DIR/h$N-pkg"
  ln -s "$PGDR_NIX_STORE_DIR/h$N-pkg" "$1"
  ln -s "$1" "$PGDR_GCROOTS_AUTO_DIR/auto$N"
  stamp "$2" "$1"
}

MIN=$((7 * 1440))

run_lib() {
  run --separate-stderr pgdr_stray_gcroots "$1" "$MIN" "$CANON" "$SWEPT"
}

@test "today's root shapes are left alone: canonical, swept-unit and other-uid links yield 0 candidates" {
  local i
  for i in 1 2 3; do mk "$TEST_DIR/repo$i/pg-hooks/gen-$i/bundle" 30; done
  for i in 1 2; do mk "$TEST_DIR/proj$i/.flox/run/slot-a.$i" 30; done
  mk "$TEST_DIR/proj3/.flox/run/pristine" 30
  mk "$HOME/.local/state/nix/profiles/profile-1-link" 30
  mk "$HOME/.nix-profile" 30
  mk "$HOME/.local/state/home-manager/gcroots/current-home" 30
  mk "$TEST_DIR/proj4/.devbox/nix/profile/default" 30
  mk "$TEST_DIR/proj5/.direnv/flake-profile-a1" 30
  mk "$TEST_DIR/nix-var/profiles/system-1180-link" 30
  run_lib dry
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  # a root-owned link stands for a different uid: nothing is listed even if it is not canonical
  mk "$HOME/.cache/rootowned/result" 30
  pgdr_stray_uid() { echo 999999; }
  run_lib dry
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "negative control: a link no rule covers is listed" {
  mk "$HOME/.cache/a/result" 30
  run_lib dry
  [ "$status" -eq 0 ]
  [ "$output" = "$HOME/.cache/a/result" ]
}

@test "stale strays are listed by dry and removed by apply; auto entries, store paths and directories stay; a second dry lists none" {
  mk "$HOME/.cache/a/result" 8
  mk "$HOME/.cache/b/result-bin" 8
  run_lib dry
  [ "$status" -eq 0 ]
  local dry="$output"
  [ "$(printf '%s\n' "$dry" | wc -l | tr -d ' ')" -eq 2 ]
  run_lib apply
  [ "$status" -eq 0 ]
  [ "$(printf '%s\n' "$output" | sed 's/^removed: //' | sort)" = "$(printf '%s\n' "$dry" | sort)" ]
  [ ! -e "$HOME/.cache/a/result" ] && [ ! -L "$HOME/.cache/a/result" ]
  [ ! -L "$HOME/.cache/b/result-bin" ]
  [ -d "$HOME/.cache/a" ] && [ -d "$HOME/.cache/b" ]
  [ -L "$PGDR_GCROOTS_AUTO_DIR/auto1" ] && [ -L "$PGDR_GCROOTS_AUTO_DIR/auto2" ]
  [ -d "$PGDR_NIX_STORE_DIR/h1-pkg" ] && [ -d "$PGDR_NIX_STORE_DIR/h2-pkg" ]
  run_lib dry
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "the age cutoff holds: a 6-day-old link is kept, a 8-day-old one is listed" {
  mk "$HOME/.cache/young/result" 6
  mk "$HOME/.cache/old/result" 8
  run_lib dry
  [ "$output" = "$HOME/.cache/old/result" ]
  run_lib apply
  [ -L "$HOME/.cache/young/result" ]
}

@test "only store symlinks are touched: a file, a directory, an outside symlink and another uid's link stay" {
  mk "$HOME/.cache/ok/result" 8
  # a regular file and a directory reached through an auto entry
  : >"$HOME/.cache/file"
  mkdir -p "$HOME/.cache/dir"
  ln -s "$HOME/.cache/file" "$PGDR_GCROOTS_AUTO_DIR/auto-file"
  ln -s "$HOME/.cache/dir" "$PGDR_GCROOTS_AUTO_DIR/auto-dir"
  # a symlink that points outside the store
  ln -s "$TEST_DIR/elsewhere" "$HOME/.cache/outside"
  ln -s "$HOME/.cache/outside" "$PGDR_GCROOTS_AUTO_DIR/auto-out"
  stamp 30 "$HOME/.cache/outside"
  run_lib apply
  [ "$status" -eq 0 ]
  [ "$output" = "removed: $HOME/.cache/ok/result" ]
  [ -f "$HOME/.cache/file" ] && [ -d "$HOME/.cache/dir" ] && [ -L "$HOME/.cache/outside" ]
  # another uid's link: the library is told a different uid owns nothing here
  mk "$HOME/.cache/other/result" 30
  pgdr_stray_uid() { echo 999999; }
  run_lib apply
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ -L "$HOME/.cache/other/result" ]
}

@test "the swept-unit rule: links inside a unit are kept; shallow and shared links are candidates; dry equals apply" {
  mk "$CC_ROOT/claude-502/proj/sess/result" 30
  mk "$BT_ROOT/n/result" 30
  mk "$CC_ROOT/result" 30
  mk "$CC_ROOT/claude-502/result" 30
  mk "$CC_ROOT/claude-502/proj/result" 30
  mk "$CC_ROOT/shared/a/b/r" 30
  mk "$BT_ROOT/result" 30
  mk "$CC_ROOT/.sweeping.1.2.x/a/b/result" 30
  run_lib dry
  [ "$status" -eq 0 ]
  local expect="$CC_ROOT/result
$CC_ROOT/claude-502/result
$CC_ROOT/claude-502/proj/result
$CC_ROOT/shared/a/b/r
$BT_ROOT/result
$CC_ROOT/.sweeping.1.2.x/a/b/result"
  [ "$(printf '%s\n' "$output" | sort)" = "$(printf '%s\n' "$expect" | sort)" ]
  local dry="$output"
  run_lib apply
  [ "$(printf '%s\n' "$output" | sed 's/^removed: //' | sort)" = "$(printf '%s\n' "$dry" | sort)" ]
  [ -L "$CC_ROOT/claude-502/proj/sess/result" ] && [ -L "$BT_ROOT/n/result" ]
}

@test "a swept root without its marker does not exempt anything" {
  rm -f "$BT_ROOT/.build-tmp-root"
  mk "$BT_ROOT/n/result" 30
  run_lib dry
  [ "$output" = "$BT_ROOT/n/result" ]
}

@test "failures are safe: a missing auto dir exits 2 and removes nothing; bad inputs exit 2" {
  mk "$HOME/.cache/a/result" 30
  PGDR_GCROOTS_AUTO_DIR="$TEST_DIR/missing" run_lib apply
  [ "$status" -eq 2 ]
  [ -L "$HOME/.cache/a/result" ]
  PGDR_GCROOTS_AUTO_DIR="relative" run_lib apply
  [ "$status" -eq 2 ]
  PGDR_NIX_STORE_DIR="" run_lib apply
  [ "$status" -eq 2 ]
  run --separate-stderr pgdr_stray_gcroots apply "$MIN" "$TEST_DIR/none" "$SWEPT"
  [ "$status" -eq 2 ]
  run --separate-stderr pgdr_stray_gcroots frob "$MIN" "$CANON" "$SWEPT"
  [ "$status" -eq 2 ]
  [ -L "$HOME/.cache/a/result" ]
}

@test "a failing removal exits 3 and is reported" {
  mk "$HOME/.cache/a/result" 30
  PGDR_TOOL_RM=false run_lib apply
  [ "$status" -eq 3 ]
  [ -L "$HOME/.cache/a/result" ]
}

@test "the library passes shellcheck" {
  command -v shellcheck >/dev/null
  shellcheck -s bash -e SC1091 "$LIB"
}
