#!/usr/bin/env bats
# The REAL pg-disk-reclaimer CLI against the registry the build-tmp and
# claude-code-tmp modules render (bead pg2-rym7f, packet B). The registry files
# come from the REAL modules and the REAL registryEntries schema
# (tests/tmp-root-registry.nix, via checks.<system>.test-tmp-root-registry), with
# the roots spelled /ROOT_PLACEHOLDER/<basename>; each test points them at throwaway
# directories made with mktemp (short paths), never at a real root.
#
# Inputs (store paths of rendered registry.json files). A bare `bats tests/` has none
# and SKIPS; the nix check provides them:
#   REG_BOTH    both items
#   REG_BUILD   build-tmp only
#   REG_CLAUDE  claude-code-tmp only
bats_require_minimum_version 1.5.0

setup() {
  if [ -z "${REG_BOTH:-}" ] || [ -z "${REG_BUILD:-}" ] || [ -z "${REG_CLAUDE:-}" ]; then
    skip "rendered registries not provided; run checks.<system>.test-tmp-root-registry"
  fi
  VOL="$(mktemp -d /tmp/pgtq.XXXXXX 2>/dev/null || mktemp -d)"
  VOL="$(cd -P "$VOL" && pwd -P)"
  B="$VOL/build_tmp"
  C="$VOL/claude_code_tmp"
  mkdir -m 0700 "$B" "$C"
  : >"$B/.build-tmp-root"
  : >"$C/.claude-code-tmp-root"
  XDG="$VOL/xdg"
  mkdir -p "$XDG/pg-disk-reclaimer"
}

teardown() {
  [ -n "${VOL:-}" ] || return 0
  chmod -R u+rwx "$VOL" 2>/dev/null || true
  rm -rf "$VOL"
}

# need_ps: the sweep fails closed without ps and lsof (a darwin nix sandbox denies
# them), so the cases that sweep skip there; run them outside the sandbox too.
need_ps() {
  local out
  if ! out="$(ps -axww -o command= 2>/dev/null)" || [ -z "$out" ] ||
    ! out="$(lsof -n -w -d cwd -Fn 2>/dev/null)" || [ -z "$out" ]; then
    # PGDR_REQUIRE_SWEEP_TOOLS=1 (set by the Linux nix checks, where ps works) makes
    # this a failure instead of a skip (bead pg2-sbvin).
    if [ "${PGDR_REQUIRE_SWEEP_TOOLS:-}" = 1 ]; then
      echo "ps or lsof is not usable here; PGDR_REQUIRE_SWEEP_TOOLS=1 forbids skipping" >&2
      return 1
    fi
    skip "ps or lsof is not usable here (sandbox?): the sweep fails closed without them"
  fi
}

# listed PATH: the dry run prints exactly the line "would remove: PATH".
listed() { grep -qxF -- "would remove: $1" <<<"$output"; }

# refute CMD...: fails the test when CMD succeeds (a bare `! cmd` does not trip
# errexit in bats, so it would silently pass).
refute() {
  if "$@"; then
    return 1
  fi
}

use() { sed "s#/ROOT_PLACEHOLDER#$VOL#g" "$1" >"$XDG/pg-disk-reclaimer/registry.json"; }

ts_ago() {
  local e
  e=$(($(date +%s) - $1 * 60))
  if ! date -d "@$e" +%Y%m%d%H%M.%S 2>/dev/null; then date -r "$e" +%Y%m%d%H%M.%S; fi
}
age() { find "$1" -exec touch -h -t "$(ts_ago "$2")" {} +; }

cli() { run env XDG_CONFIG_HOME="$XDG" HOME="$VOL" pg-disk-reclaimer "$@"; }

# entries of three ages in each root: 2 h and 25 h for build_tmp; 1 day, 3 days and
# 15 days for claude_code_tmp (session directories)
populate() {
  mkdir "$B/h2" "$B/h25"
  age "$B/h2" 120
  age "$B/h25" 1500
  mkdir -p "$C/claude-1/proj/d1" "$C/claude-1/proj/d3" "$C/claude-1/proj/d15"
  age "$C/claude-1" $((15 * 24 * 60))
  age "$C/claude-1/proj/d1" $((1 * 24 * 60))
  age "$C/claude-1/proj/d3" $((3 * 24 * 60))
}

@test "validate accepts each rendered registry" {
  for f in "$REG_BOTH" "$REG_BUILD" "$REG_CLAUDE"; do
    run env HOME="$VOL" pg-disk-reclaimer validate "$f"
    [ "$status" -eq 0 ]
  done
}

@test "the item is absent when its module is off: each registry holds exactly its own items" {
  [ "$(jq -r '[.[].id] | sort | join(",")' "$REG_BOTH")" = "build-tmp,claude-code-tmp" ]
  [ "$(jq -r '[.[].id] | join(",")' "$REG_BUILD")" = "build-tmp" ]
  [ "$(jq -r '[.[].id] | join(",")' "$REG_CLAUDE")" = "claude-code-tmp" ]
}

# treefmt-eval-cache: the registry's own dry-run and remove commands, run with HOME
# pointed at a throwaway directory (the registry spells the path ~/.cache/treefmt/...).
@test "treefmt-eval-cache: listed at level 2; dry run counts the 2 old .db files; remove keeps the 5-day .db and the non-.db file" {
  if [ -z "${REG_GROWERS:-}" ]; then
    skip "REG_GROWERS not provided; run checks.<system>.test-tmp-root-registry"
  fi
  # validate also checks that each item's commands exist on PATH, and the other grower
  # items name tools (pg-ccaudit, ...) the sandbox lacks, so validate only this item
  local only="$BATS_TEST_TMPDIR/treefmt-only.json"
  jq '[.[] | select(.id == "treefmt-eval-cache")]' "$REG_GROWERS" >"$only"
  [ "$(jq 'length' "$only")" = "1" ]
  run env HOME="$VOL" pg-disk-reclaimer validate "$only"
  [ "$status" -eq 0 ]
  [ "$(jq -r '.[] | select(.id == "treefmt-eval-cache") | [.variants[].aggressiveness] | join(",")' "$REG_GROWERS")" = "2" ]
  local dry rm_cmd d
  dry="$(jq -r '.[] | select(.id == "treefmt-eval-cache") | .variants[0].dryRunCommand' "$REG_GROWERS")"
  rm_cmd="$(jq -r '.[] | select(.id == "treefmt-eval-cache") | .variants[0].removeCommand' "$REG_GROWERS")"
  d="$VOL/.cache/treefmt/eval-cache"
  mkdir -p "$d"
  : >"$d/new5.db"
  : >"$d/old31.db"
  : >"$d/old60.db"
  : >"$d/notes.txt"
  age "$d/new5.db" $((5 * 24 * 60))
  age "$d/old31.db" $((31 * 24 * 60))
  age "$d/old60.db" $((60 * 24 * 60))
  age "$d/notes.txt" $((60 * 24 * 60))
  run env HOME="$VOL" bash -c "$dry"
  [ "$status" -eq 0 ]
  [ "$(tr -d '[:space:]' <<<"$output")" = "2" ]
  run env HOME="$VOL" bash -c "$rm_cmd"
  [ "$status" -eq 0 ]
  [ ! -e "$d/old31.db" ]
  [ ! -e "$d/old60.db" ]
  [ -f "$d/new5.db" ]
  [ -f "$d/notes.txt" ]
}

# go-build-cache: the registry's own commands run the REAL go-cache-trim against a
# fixture Go build cache (README plus shard directories), HOME at a throwaway directory.
@test "go-build-cache: listed at level 3; dry run counts the 2 old entries; remove keeps the 2-day entry, README and trim.txt" {
  if [ -z "${REG_GROWERS:-}" ]; then
    skip "REG_GROWERS not provided; run checks.<system>.test-tmp-root-registry"
  fi
  local only="$BATS_TEST_TMPDIR/gocache-only.json"
  jq '[.[] | select(.id == "go-build-cache")]' "$REG_GROWERS" >"$only"
  [ "$(jq 'length' "$only")" = "1" ]
  run env HOME="$VOL" pg-disk-reclaimer validate "$only"
  [ "$status" -eq 0 ]
  [ "$(jq -r '.[] | select(.id == "go-build-cache") | [.variants[].aggressiveness] | join(",")' "$REG_GROWERS")" = "3" ]
  local dry rm_cmd d
  dry="$(jq -r '.[] | select(.id == "go-build-cache") | .variants[0].dryRunCommand' "$REG_GROWERS")"
  rm_cmd="$(jq -r '.[] | select(.id == "go-build-cache") | .variants[0].removeCommand' "$REG_GROWERS")"
  d="$VOL/.cache/go-build"
  mkdir -p "$d/ab" "$d/cd"
  echo "This directory holds cached build artifacts from the Go build system." >"$d/README"
  : >"$d/trim.txt"
  : >"$d/ab/old4-a"
  : >"$d/ab/old9-d"
  : >"$d/cd/new2-a"
  : >"$d/cd/old9-notmatching"
  age "$d/ab/old4-a" $((4 * 24 * 60))
  age "$d/ab/old9-d" $((9 * 24 * 60))
  age "$d/cd/new2-a" $((2 * 24 * 60))
  age "$d/cd/old9-notmatching" $((9 * 24 * 60))
  age "$d/trim.txt" $((9 * 24 * 60))
  run env HOME="$VOL" bash -c "$dry"
  [ "$status" -eq 0 ]
  grep -qF "2 entr(ies) would be removed" <<<"$output"
  [ -e "$d/ab/old4-a" ]
  run env HOME="$VOL" bash -c "$rm_cmd"
  [ "$status" -eq 0 ]
  [ ! -e "$d/ab/old4-a" ]
  [ ! -e "$d/ab/old9-d" ]
  [ -e "$d/cd/new2-a" ]
  [ -e "$d/cd/old9-notmatching" ]
  [ -e "$d/README" ]
  [ -e "$d/trim.txt" ]
}

# podman-storage: with no podman on PATH both commands exit 75 (skipped, not failed).
@test "podman-storage: listed at level 4; both commands exit 75 when podman is absent" {
  if [ -z "${REG_GROWERS:-}" ]; then
    skip "REG_GROWERS not provided; run checks.<system>.test-tmp-root-registry"
  fi
  [ "$(jq -r '.[] | select(.id == "podman-storage") | [.variants[].aggressiveness] | join(",")' "$REG_GROWERS")" = "4" ]
  local dry rm_cmd
  dry="$(jq -r '.[] | select(.id == "podman-storage") | .variants[0].dryRunCommand' "$REG_GROWERS")"
  rm_cmd="$(jq -r '.[] | select(.id == "podman-storage") | .variants[0].removeCommand' "$REG_GROWERS")"
  # an empty directory as PATH: only shell builtins resolve, so `command -v podman` fails
  run env PATH="$BATS_TEST_TMPDIR" HOME="$VOL" "$BASH" -c "$dry"
  [ "$status" -eq 75 ]
  run env PATH="$BATS_TEST_TMPDIR" HOME="$VOL" "$BASH" -c "$rm_cmd"
  [ "$status" -eq 75 ]
}

# nix-store-gc: registered at level 4 only, so the scheduled run (levels 1 to 3) never runs it.
@test "nix-store-gc: only a level 4 variant" {
  if [ -z "${REG_GROWERS:-}" ]; then
    skip "REG_GROWERS not provided; run checks.<system>.test-tmp-root-registry"
  fi
  [ "$(jq -r '.[] | select(.id == "nix-store-gc") | [.variants[].aggressiveness] | join(",")' "$REG_GROWERS")" = "4" ]
}

@test "level selection: --aggressiveness 1 picks the level-1 variants of both items" {
  need_ps
  use "$REG_BOTH"
  populate
  cli reclaim --aggressiveness 1 build-tmp claude-code-tmp
  [ "$status" -eq 0 ]
  listed "$B/h25"
  refute listed "$B/h2"
  listed "$C/claude-1/proj/d15"
  refute listed "$C/claude-1/proj/d3"
  refute listed "$C/claude-1/proj/d1"
}

@test "level selection: --aggressiveness 3 picks the level-3 variants of both items" {
  need_ps
  use "$REG_BOTH"
  populate
  cli reclaim --aggressiveness 3 build-tmp claude-code-tmp
  [ "$status" -eq 0 ]
  listed "$B/h25"
  listed "$B/h2"
  listed "$C/claude-1/proj/d15"
  listed "$C/claude-1/proj/d3"
  refute listed "$C/claude-1/proj/d1"
}

@test "level selection: --aggressiveness 0 selects nothing and the default run removes nothing" {
  need_ps
  use "$REG_BOTH"
  populate
  cli reclaim --aggressiveness 0 build-tmp claude-code-tmp --apply
  [[ $output != *"would remove"* ]]
  [[ $output != *"removed:"* ]]
  [ -d "$B/h25" ] && [ -d "$C/claude-1/proj/d15" ]
  cli reclaim --aggressiveness 3 build-tmp claude-code-tmp
  [ "$status" -eq 0 ]
  [ -d "$B/h25" ] && [ -d "$B/h2" ] && [ -d "$C/claude-1/proj/d15" ]
}

@test "--apply at levels 1 and 3 needs no prompt (stdin closed) and removes exactly the selected units" {
  need_ps
  use "$REG_BOTH"
  populate
  run env XDG_CONFIG_HOME="$XDG" HOME="$VOL" pg-disk-reclaimer reclaim --aggressiveness 1 build-tmp claude-code-tmp --apply </dev/null
  [ "$status" -eq 0 ]
  [ ! -e "$B/h25" ]
  [ -d "$B/h2" ]
  [ ! -e "$C/claude-1/proj/d15" ]
  [ -d "$C/claude-1/proj/d3" ]
  [[ $output == *"total reclaimed"* ]]
  run env XDG_CONFIG_HOME="$XDG" HOME="$VOL" pg-disk-reclaimer reclaim --aggressiveness 3 build-tmp claude-code-tmp --apply </dev/null
  [ "$status" -eq 0 ]
  [ ! -e "$B/h2" ]
  [ ! -e "$C/claude-1/proj/d3" ]
  [ -f "$B/.build-tmp-root" ] && [ -f "$C/.claude-code-tmp-root" ]
}

@test "naming only claude-code-tmp touches nothing under build_tmp" {
  need_ps
  use "$REG_BOTH"
  populate
  cli reclaim --aggressiveness 3 claude-code-tmp --apply
  [ "$status" -eq 0 ]
  [ -d "$B/h25" ] && [ -d "$B/h2" ]
  [ ! -e "$C/claude-1/proj/d15" ]
}

@test "a registry with only build-tmp has no claude-code-tmp item to select" {
  need_ps
  use "$REG_BUILD"
  populate
  cli reclaim --aggressiveness 1 claude-code-tmp
  [ "$status" -ne 0 ]
  [ -d "$C/claude-1/proj/d15" ]
}

@test "a root that does not exist is skipped silently, as an unmounted volume would be" {
  need_ps
  use "$REG_BOTH"
  rm -rf "$B"
  cli reclaim --aggressiveness 1 build-tmp
  [ "$status" -eq 0 ]
}

@test "a mis-set path (no marker) makes the CLI report the failure and keep going" {
  need_ps
  use "$REG_BOTH"
  populate
  rm "$B/.build-tmp-root"
  cli reclaim --aggressiveness 1 build-tmp claude-code-tmp --apply
  [ "$status" -ne 0 ]
  [ -d "$B/h25" ]
  [ ! -e "$C/claude-1/proj/d15" ]
  [[ $output == *"total reclaimed"* ]]
}
