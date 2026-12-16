#!/usr/bin/env bats
# bats file_tags=type:unit
#
# claude-flox-env against a FAKE flox and fixture checkouts: caching, the
# per-checkout switch, the manifest.lock cache key, the silent no-ops, the loud
# failure, and the prelude sourced under bash and zsh.

bats_require_minimum_version 1.5.0

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
  fi
  TEST_DIR="$(mktemp -d)"
  export TEST_DIR
  export HOME="$TEST_DIR/home"
  mkdir -p "$HOME"
  export CLAUDE_FLOX_ENV_CACHE_DIR="$TEST_DIR/cache"
  unset SKIP_ZR_FLOX FLOX_ENV_PROJECT FLOX_ENV

  # Helper entry point: the assembled script when nix provides it, else the
  # raw source run by the same bash.
  HELPER="$TEST_DIR/helper"
  if [[ -n ${SCRIPT_UNDER_TEST:-} ]]; then
    ln -s "$SCRIPT_UNDER_TEST" "$HELPER"
  else
    printf '#!%s\nexec %s %s "$@"\n' "$BASH" "$BASH" "$SCRIPTS_DIR/claude-flox-env.sh" >"$HELPER"
    chmod +x "$HELPER"
  fi

  # Fake flox: records each call, prints a NUL-separated environment naming
  # the -d directory, fails when FAKE_FLOX_FAIL is set.
  FAKE_BIN="$TEST_DIR/bin"
  mkdir -p "$FAKE_BIN"
  export CALLS_LOG="$TEST_DIR/flox-calls"
  : >"$CALLS_LOG"
  cat >"$FAKE_BIN/flox" <<FAKE
#!$BASH
echo "\$*" >>"\$CALLS_LOG"
if [ -n "\${FAKE_FLOX_FAIL:-}" ]; then
  echo "fake flox: boom" >&2
  exit 7
fi
# args: -q activate -d DIR -- env -0
printf 'FAKE_ENV=%s\0' "\$4"
printf 'FLOX_ENV_PROJECT=%s\0' "\$4"
printf 'MULTI=a b\nc\0'
printf 'PWD=/nope\0OLDPWD=/nope\0SHLVL=9\0_=/x\0'
FAKE
  chmod +x "$FAKE_BIN/flox"
  export PATH="$FAKE_BIN:$PATH"

  CHECKOUT_A="$(make_checkout a)"
  CHECKOUT_B="$(make_checkout b)"
}

teardown() {
  rm -rf "$TEST_DIR"
}

make_checkout() {
  local d="$TEST_DIR/$1"
  mkdir -p "$d/.flox/env" "$d/sub"
  : >"$d/.flox/env/manifest.toml"
  echo "lock-$1" >"$d/.flox/env/manifest.lock"
  git init -q "$d"
  # Resolve symlinks (macOS /var -> /private/var): git reports the real path.
  (cd "$d" && pwd -P)
}

flox_calls() { wc -l <"$CALLS_LOG" | tr -d ' '; }

@test "a second call for the same checkout is a cache hit" {
  run "$HELPER" "$CHECKOUT_A/sub"
  [ "$status" -eq 0 ]
  [[ $output == *"export FAKE_ENV=$CHECKOUT_A"* ]]
  first="$output"
  [ "$(flox_calls)" -eq 1 ]
  run "$HELPER" "$CHECKOUT_A"
  [ "$status" -eq 0 ]
  [ "$output" = "$first" ]
  [ "$(flox_calls)" -eq 1 ]
}

@test "a different checkout is activated and prints its own values" {
  run "$HELPER" "$CHECKOUT_A"
  [[ $output == *"export FAKE_ENV=$CHECKOUT_A"* ]]
  run "$HELPER" "$CHECKOUT_B"
  [ "$status" -eq 0 ]
  [[ $output == *"export FAKE_ENV=$CHECKOUT_B"* ]]
  [[ $output != *"$CHECKOUT_A"* ]]
  [ "$(flox_calls)" -eq 2 ]
}

@test "a changed manifest.lock reactivates" {
  run "$HELPER" "$CHECKOUT_A"
  [ "$(flox_calls)" -eq 1 ]
  echo "changed" >"$CHECKOUT_A/.flox/env/manifest.lock"
  run "$HELPER" "$CHECKOUT_A"
  [ "$status" -eq 0 ]
  [ "$(flox_calls)" -eq 2 ]
}

@test "PWD, OLDPWD, SHLVL and _ are skipped and values are quoted" {
  run "$HELPER" "$CHECKOUT_A"
  [[ $output != *"export PWD="* ]]
  [[ $output != *"export OLDPWD="* ]]
  [[ $output != *"export SHLVL="* ]]
  [[ $output != *"export _="* ]]
  (
    eval "$output"
    [ "$MULTI" = $'a b\nc' ]
  )
}

@test "a directory without .flox prints nothing" {
  mkdir -p "$TEST_DIR/plain"
  git init -q "$TEST_DIR/plain"
  run "$HELPER" "$TEST_DIR/plain"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  mkdir -p "$TEST_DIR/notgit"
  run "$HELPER" "$TEST_DIR/notgit"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ "$(flox_calls)" -eq 0 ]
}

@test "SKIP_ZR_FLOX=1 prints nothing" {
  SKIP_ZR_FLOX=1 run "$HELPER" "$CHECKOUT_A"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ "$(flox_calls)" -eq 0 ]
}

@test "FLOX_ENV_PROJECT already equal to the top level prints nothing" {
  FLOX_ENV_PROJECT="$CHECKOUT_A" run "$HELPER" "$CHECKOUT_A/sub"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ "$(flox_calls)" -eq 0 ]
}

@test "a failing flox is loud, exits non-zero and writes no cache file" {
  FAKE_FLOX_FAIL=1 run --separate-stderr "$HELPER" "$CHECKOUT_A"
  [ "$status" -ne 0 ]
  [ -z "$output" ]
  [[ $stderr == "zr-flox: flox activate -d $CHECKOUT_A failed (exit 7): fake flox: boom"* ]]
  [[ $stderr == *"NOT active (set SKIP_ZR_FLOX=1 to bypass)"* ]]
  run bash -c "ls '$CLAUDE_FLOX_ENV_CACHE_DIR' | wc -l | tr -d ' '"
  [ "$output" = "0" ]
}

@test "inherited flox variables are removed from the activation base" {
  cat >"$FAKE_BIN/flox" <<FAKE
#!$BASH
env | grep -E '^_?FLOX_' >"$TEST_DIR/seen" || true
printf 'X=1\0'
FAKE
  FLOX_ENV=/old/.flox/run/x _FLOX_FOO=1 FLOX_BAR=2 run "$HELPER" "$CHECKOUT_A"
  [ "$status" -eq 0 ]
  [ ! -s "$TEST_DIR/seen" ]
}

prelude_copy() {
  sed "s|@helper@|$HELPER|" "$SCRIPTS_DIR/prelude.sh" >"$TEST_DIR/prelude.sh"
}

@test "the prelude applies exports in the sourcing bash and zsh shells" {
  prelude_copy
  for sh in bash zsh; do
    command -v "$sh" >/dev/null || skip "$sh not installed"
    # One cache per shell, so the second shell really runs the helper; -f skips
    # rc files (a global zshenv may rewrite PATH and hide the fake flox).
    export CLAUDE_FLOX_ENV_CACHE_DIR="$TEST_DIR/cache-$sh"
    run bash -c "cd '$CHECKOUT_A/sub' && $sh -f -c '. \"$TEST_DIR/prelude.sh\"; echo \"\$FAKE_ENV\"'"
    [ "$status" -eq 0 ]
    [ "$output" = "$CHECKOUT_A" ]
  done
}

@test "the prelude makes the sourcing shell exit non-zero on failure, bash and zsh" {
  prelude_copy
  for sh in bash zsh; do
    command -v "$sh" >/dev/null || skip "$sh not installed"
    # One cache per shell, so the second shell really runs the helper; -f skips
    # rc files (a global zshenv may rewrite PATH and hide the fake flox).
    export CLAUDE_FLOX_ENV_CACHE_DIR="$TEST_DIR/cache-$sh"
    FAKE_FLOX_FAIL=1 run --separate-stderr bash -c "cd '$CHECKOUT_A' && $sh -f -c '. \"$TEST_DIR/prelude.sh\"; echo command-ran'"
    [ "$status" -eq 7 ]
    [ -z "$output" ]
    [[ $stderr == *"zr-flox: flox activate -d $CHECKOUT_A failed (exit 7)"* ]]
  done
}

@test "the prelude is silent in a checkout without flox" {
  prelude_copy
  run bash -c "cd '$TEST_DIR/home' && bash -c '. \"$TEST_DIR/prelude.sh\"; echo ok'"
  [ "$status" -eq 0 ]
  [ "$output" = "ok" ]
}
