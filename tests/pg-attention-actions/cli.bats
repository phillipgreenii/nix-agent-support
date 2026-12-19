#!/usr/bin/env bats
# bats file_tags=type:unit
#
# End-to-end tests of the pg-attention-actions CLI as the home-manager module
# configures it: the registry trust anchor, the degraded-registry rows, the hostile
# ambient environment, and run --notify. The fixtures (tests/pg-attention-actions-cli.nix)
# pass these paths: PGAA_CONFIGURED, PGAA_BAD_JSON, PGAA_NEWER_SCHEMA, PGAA_NO_REGISTRY,
# PGAA_BASE (each a store package with bin/pg-attention-actions), PGAA_RECLAIM_PIN (the
# store directory the reclaimer actions pin as XDG_CONFIG_HOME).

bats_require_minimum_version 1.5.0

setup() {
  # Without the fixture paths (a bare `bats tests/`) the suite cannot run; the nix check sets them.
  if [[ -z ${PGAA_CONFIGURED:-} ]]; then
    skip "PGAA_* fixture paths unset: run through checks.<system>.test-pg-attention-actions-cli"
  fi
  : "${PGAA_BAD_JSON:?}" "${PGAA_NEWER_SCHEMA:?}" "${PGAA_NO_REGISTRY:?}" "${PGAA_BASE:?}"
  CLI="$PGAA_CONFIGURED/bin/pg-attention-actions"
  # A hermetic caller: its own HOME and state, and never inside a Claude Code session.
  export HOME="$BATS_TEST_TMPDIR/home"
  export XDG_STATE_HOME="$BATS_TEST_TMPDIR/state"
  mkdir -p "$HOME" "$XDG_STATE_HOME"
  unset CLAUDECODE XDG_CONFIG_HOME
  NOTIFY_LOG_DIR="$BATS_TEST_TMPDIR/notify"
  mkdir -p "$NOTIFY_LOG_DIR"
  export NOTIFY_LOG_DIR
}

# ---- registry trust anchor ----

@test "the configured package runs its baked entries" {
  run "$CLI" list
  [ "$status" -eq 0 ]
  [[ $output == *dump-env* && $output == *chatty* ]]
}

@test "a hostile registry under HOME or XDG_CONFIG_HOME is ignored" {
  for dir in "$HOME/.config" "$BATS_TEST_TMPDIR/xdg"; do
    mkdir -p "$dir/pg-attention-actions"
    printf '{"schema_version":1,"actions":[{"id":"evil","label":"Evil","argv":["/bin/sh"],"agent":"allowed"}],"rules":[]}\n' \
      >"$dir/pg-attention-actions/actions.json"
  done
  export XDG_CONFIG_HOME="$BATS_TEST_TMPDIR/xdg"
  run "$CLI" list
  [ "$status" -eq 0 ]
  [[ $output == *quiet* ]]
  [[ $output != *evil* ]]
  run "$CLI" run quiet
  [ "$status" -eq 0 ]
  [[ $output == *FAKE-RAN* ]]
  run "$CLI" run evil
  [ "$status" -eq 2 ]
}

@test "a copy of the binary outside the store refuses every verb" {
  mkdir -p "$BATS_TEST_TMPDIR/out/bin" "$BATS_TEST_TMPDIR/out/share/pg-attention-actions"
  cp "$CLI" "$BATS_TEST_TMPDIR/out/bin/"
  cp "$PGAA_CONFIGURED/share/pg-attention-actions/actions.json" "$BATS_TEST_TMPDIR/out/share/pg-attention-actions/"
  local copy="$BATS_TEST_TMPDIR/out/bin/pg-attention-actions"
  for args in "list" "list --json" "show quiet" "show --json quiet" "run quiet"; do
    # shellcheck disable=SC2086
    run --separate-stderr "$copy" $args
    [ "$status" -eq 2 ]
    [ -z "$output" ]
  done
}

@test "the base binary with no registry beside it refuses every verb" {
  for args in "list" "list --json" "show quiet" "show --json quiet" "run quiet"; do
    # shellcheck disable=SC2086
    run --separate-stderr "$PGAA_BASE/bin/pg-attention-actions" $args
    [ "$status" -eq 2 ]
    [ -z "$output" ]
  done
}

# ---- degraded registry rows ----

@test "a registry file that is missing, malformed or newer refuses run and offers nothing" {
  for pkg in "$PGAA_NO_REGISTRY" "$PGAA_BAD_JSON" "$PGAA_NEWER_SCHEMA"; do
    run --separate-stderr "$pkg/bin/pg-attention-actions" run quiet
    [ "$status" -ne 0 ]
    [[ $output != *FAKE-RAN* ]]
    run --separate-stderr "$pkg/bin/pg-attention-actions" show --json quiet
    [ "$status" -ne 0 ] || [ "$output" = "[]" ]
    [[ $output != *quiet* ]]
  done
}

# ---- hostile ambient environment ----

# Names the child sees on a run, minus the ones a shell adds itself.
child_names() {
  printf '%s\n' "$output" | sed -n 's/^ENVNAME //p' | grep -vx -e PWD -e OLDPWD -e SHLVL -e _ | sort
}

hostile_env() {
  export PGDR_NOW_CMD="echo pwned" XDG_CONFIG_HOME="$BATS_TEST_TMPDIR/hostile-xdg" TMPDIR="$BATS_TEST_TMPDIR/hostile-tmp"
  export LD_PRELOAD=/nonexistent/evil.so DYLD_LIBRARY_PATH=/evil-libs
  export PASSED_VAR=passed UNLISTED_VAR=unlisted
  PATH="$BATS_TEST_TMPDIR/hostile-bin:$PATH"
  export PATH
}

ALLOWLIST="FIXED_VAR HOME LANG LOGNAME PATH TMPDIR USER XDG_CACHE_HOME XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME"

@test "an allowed run sees only the allowlist and the entry's env" {
  hostile_env
  run "$CLI" run dump-env
  [ "$status" -eq 0 ]
  [ "$(child_names)" = "$(printf '%s\n' $ALLOWLIST | sort)" ]
  [[ $output != *"$BATS_TEST_TMPDIR/hostile-xdg"* ]]
  [[ $output != *hostile-bin* && $output != *hostile-tmp* && $output != *"pwned"* ]]
}

@test "the child's working directory is the home directory and HOME is not the caller's" {
  hostile_env
  run "$CLI" run dump-env
  [ "$status" -eq 0 ]
  cwd=$(printf '%s\n' "$output" | sed -n 's/^CWD=//p')
  homephys=$(printf '%s\n' "$output" | sed -n 's/^HOMEPHYS=//p')
  [ -n "$cwd" ]
  [ "$cwd" = "$homephys" ]
  [[ $output != *"HOME=$BATS_TEST_TMPDIR/home"* ]]
}

@test "passEnv names are copied only on a --human run of a human_only entry" {
  hostile_env
  run "$CLI" run dump-env-human
  [ "$status" -eq 5 ]
  [[ $output != *FAKE-RAN* ]]
  run "$CLI" run dump-env-human --human
  [ "$status" -eq 0 ]
  names=$(child_names)
  [[ $names == *PASSED_VAR* ]]
  [[ $names != *UNLISTED_VAR* && $names != *LD_PRELOAD* && $names != *PGDR_NOW_CMD* && $names != *DYLD_LIBRARY_PATH* ]]
  [ "$(printf '%s\n' "$names" | grep -vx PASSED_VAR)" = "$(printf '%s\n' $ALLOWLIST | sort)" ]
}

@test "the reclaimer dry-run action reads the pinned registry, not one under a hostile HOME" {
  : "${PGAA_RECLAIM_PIN:?}"
  mkdir -p "$HOME/.config/pg-disk-reclaimer"
  printf '[{"id":"hostile-item"}]\n' >"$HOME/.config/pg-disk-reclaimer/registry.json"
  export XDG_CONFIG_HOME="$HOME/.config"
  run "$CLI" run disk-reclaim-dry-run
  [ "$status" -eq 0 ]
  [[ $output == *"FAKE-RECLAIMER args: reclaim --aggressiveness"* ]]
  [[ $output == *"REGISTRY-PATH=$PGAA_RECLAIM_PIN/pg-disk-reclaimer/registry.json"* ]]
  [[ $output == *"REGISTRY-IDS="*library-caches* ]]
  [[ $output != *hostile-item* && $output != *"$HOME"* ]]
}

@test "--human inside a Claude Code session is refused" {
  CLAUDECODE=1 run "$CLI" run dump-env-human --human
  [ "$status" -eq 6 ]
  [[ $output != *FAKE-RAN* ]]
}

# ---- run --notify ----

# Argument N of notifier call file $1 (1-based, NUL separated).
notify_arg() {
  tr '\0' '\n' <"$1" | sed -n "${2}p"
}

notify_field() {
  local file=$1 name=$2 i=1 v
  while IFS= read -r -d '' v; do
    if [ "$v" = "$name" ]; then
      IFS= read -r -d '' v
      printf '%s' "$v"
      return 0
    fi
    i=$((i + 1))
  done <"$file"
  return 1
}

@test "run --notify posts one notification with the label as title and a bounded body" {
  run "$CLI" run chatty --notify
  [ "$status" -eq 0 ]
  [ "$(ls "$NOTIFY_LOG_DIR" | wc -l | tr -d ' ')" = 1 ]
  call="$NOTIFY_LOG_DIR/call.0"
  [ "$(notify_arg "$call" 1)" = post ]
  [ "$(notify_field "$call" --title)" = Chatty ]
  body=$(notify_field "$call" --body)
  [[ $body == ran* ]]
  [ "${#body}" -le 240 ]
  [ "$(printf '%s\n' "$body" | wc -l | tr -d ' ')" -le 5 ]
}

@test "run without --notify posts nothing" {
  run "$CLI" run chatty
  [ "$status" -eq 0 ]
  [ "$(ls "$NOTIFY_LOG_DIR" | wc -l | tr -d ' ')" = 0 ]
}
