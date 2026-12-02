#!/usr/bin/env bats
# bats file_tags=type:unit
#
# Script-level (subprocess) tests for wtnew's entry point: arg parsing,
# worktree/branch creation, the no-hook-config-written guarantee, and the
# facts-block output. Runs the REAL `integrate-branch-support` (must
# resolve on PATH -- a testDeps entry under nix, and already installed in
# this workspace's dev shell for a local `bats tests/` run) so the facts
# block assertions prove the two tools' output is genuinely identical, not
# just a stub shaped to match.

setup() {
  # SCRIPTS_DIR/TEST_SUPPORT: injected by nix check (raw src dir / base-flake
  # harness path), or computed relative to this test file for a local
  # `bats tests/` run. MUST honor an already-set env var -- gfh_setup below
  # scrubs every exported var not on its allowlist, so both are captured
  # into plain locals BEFORE it runs and re-exported after (pg2-31f13).
  local scripts_dir_saved="${SCRIPTS_DIR:-}"
  local test_support_saved="${TEST_SUPPORT:-}"

  # GFH_LIB is the one required file (tc-4ehow); nix package checks
  # export it.
  local gfh_lib="${GFH_LIB:-}"
  if [[ -z $gfh_lib ]]; then
    echo "GFH_LIB is not set: commit via the run-unit-tests hook, run under the workspace .envrc (direnv, or direnv exec <workspace-root> ...), or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091
  source "$gfh_lib"

  command -v integrate-branch-support >/dev/null 2>&1 || skip "integrate-branch-support not on PATH"

  # Hermetic-by-construction git fixture (GIT_CEILING_DIRECTORIES + env
  # allowlist reset + fresh HOME + hooks disabled): see pg2-31f13/pg2-gucfd.
  # This suite's own `add_worktree` helper creates a REAL linked worktree --
  # exactly the operation pg2-67h4y's write-up shows targeting the CANONICAL
  # clone when GIT_DIR leaks from a commit-hook environment.
  gfh_setup "wtnew"

  if [[ -z $scripts_dir_saved ]]; then
    scripts_dir_saved="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
  fi
  export SCRIPTS_DIR="$scripts_dir_saved"

  # Re-export TEST_SUPPORT too (also scrubbed by gfh_setup above) -- a later
  # test resolving the harness path again would otherwise lose it.
  if [[ -n $test_support_saved ]]; then
    export TEST_SUPPORT="$test_support_saved"
  fi
  export GFH_LIB="$gfh_lib"

  BIN="${SCRIPTS_DIR}/wtnew.sh"
  TEST_DIR="$GFH_REPO"

  # PGH_BIN: a `pg-hooks` stub shadowing any real one for the whole test, so
  # nothing depends on whether this machine has applied. Default (no
  # PG_HOOKS_STUB_STATE) = "pg-hooks not installed" (exit 127); a test opts into
  # a state by exporting PG_HOOKS_STUB_STATE (and, to model a pg-hooks new
  # enough to print the trailing hooks= line, PG_HOOKS_STUB_HOOKS; unset = an
  # old stub that prints only state=). Deliberately OUTSIDE $TEST_DIR so
  # it cannot dirty the fixture repo. Both wtnew and the integrate-branch-support
  # it runs resolve this stub.
  PGH_BIN="$(mktemp -d)"
  printf '%s\n' \
    '#!/bin/sh' \
    '[ -n "${PG_HOOKS_STUB_STATE:-}" ] || exit 127' \
    "printf 'state=%s\\nbundle=\\ngeneration=\\nstages=\\nreinstall=\\n' \"\$PG_HOOKS_STUB_STATE\"" \
    '[ -z "${PG_HOOKS_STUB_HOOKS:-}" ] || printf "hooks=%s\n" "$PG_HOOKS_STUB_HOOKS"' \
    'exit "${PG_HOOKS_STUB_EXIT:-0}"' >"$PGH_BIN/pg-hooks"
  chmod +x "$PGH_BIN/pg-hooks"
  export PATH="$PGH_BIN:$PATH"
  cd "$TEST_DIR" || return 1
}

teardown() {
  # gfh_teardown removes GFH_ROOT, which contains TEST_DIR ($GFH_REPO) -- no
  # separate rm -rf "$TEST_DIR" needed.
  gfh_teardown
  if [ -n "${WT_DIR:-}" ]; then
    rm -rf "$WT_DIR"
  fi
  if [ -n "${PGH_BIN:-}" ]; then
    rm -rf "$PGH_BIN"
  fi
}

# add_worktree <branch>: create a linked worktree on <branch>, checked out
# from the main tree ($TEST_DIR) into a *separate* temp dir, then cd into
# it. Deliberately NOT nested under $TEST_DIR -- see the identical helper
# in integrate-branch-support's own bats suite for the full rationale
# (nesting would falsely dirty the canonical clone with the worktree dir
# itself as untracked content).
add_worktree() {
  WT_DIR="$(mktemp -d)"
  git -C "$TEST_DIR" worktree add -q "$WT_DIR/wt" -b "$1" >/dev/null
  cd "$WT_DIR/wt" || return 1
}

@test "--help shows usage and exits 0" {
  run bash "$BIN" --help
  [ "$status" -eq 0 ]
  [[ "$output" =~ "Usage: wtnew" ]]
}

@test "no arguments: exits non-zero with a usage message on stderr" {
  run bash "$BIN"
  [ "$status" -ne 0 ]
  [[ "$output" =~ "usage: wtnew" ]]
}

@test "an unknown option is rejected" {
  run bash "$BIN" --bogus
  [ "$status" -ne 0 ]
  [[ "$output" =~ "unknown option" ]]
}

@test "a name containing '/' is rejected" {
  run bash "$BIN" "foo/bar"
  [ "$status" -ne 0 ]
  [[ "$output" =~ "must not contain" ]]
}

@test "outside a git repository: exits non-zero" {
  local nogit_dir
  nogit_dir="$(mktemp -d)"
  cd "$nogit_dir" || return 1
  run bash "$BIN" some-name
  cd "$TEST_DIR" || true
  rm -rf "$nogit_dir"
  [ "$status" -ne 0 ]
}

@test "default run: creates .worktrees/<name> on a PLAIN branch (no drain/ prefix)" {
  run bash "$BIN" pg2-abcde
  [ "$status" -eq 0 ]
  [ -d "$TEST_DIR/.worktrees/pg2-abcde" ]
  [ "$(git -C "$TEST_DIR/.worktrees/pg2-abcde" symbolic-ref --short HEAD)" = "pg2-abcde" ]
}

@test "default run: base defaults to the resolved primary branch (main, no origin/config set)" {
  run bash "$BIN" pg2-abcde
  [ "$status" -eq 0 ]
  # The new branch's tip must equal main's tip (branched from main).
  [ "$(git -C "$TEST_DIR/.worktrees/pg2-abcde" rev-parse HEAD)" = "$(git -C "$TEST_DIR" rev-parse main)" ]
}

@test "default run: prints the same facts-block shape integrate-branch-support prints" {
  # NOTE: captured via command substitution (stdout only), not bats' `run`
  # -- `run` merges stdout+stderr into $output, and wtnew.sh deliberately
  # writes its own progress/diagnostic notes to stderr (git worktree add's
  # chatter, the PRECOMMIT status) so stdout carries ONLY the
  # facts-block JSON, exactly like integrate-branch-support itself. Mixing
  # stderr back in here would break the JSON parse.
  stdout="$(bash "$BIN" pg2-abcde 2>/dev/null)"
  status=$?
  [ "$status" -eq 0 ]
  echo "$stdout" | jq -e 'has("strategy") and has("reason") and has("primary_branch") and has("canonical") and has("remote") and has("open_pr") and has("mr_bead")'
  echo "$stdout" | jq -e '.primary_branch == "main"'
}

@test "facts block matches running integrate-branch-support directly inside the new worktree" {
  # Same stdout-only capture rationale as the previous test.
  stdout="$(bash "$BIN" pg2-abcde 2>/dev/null)"
  status=$?
  [ "$status" -eq 0 ]
  direct="$(cd "$TEST_DIR/.worktrees/pg2-abcde" && integrate-branch-support)"
  [ "$stdout" = "$direct" ]
}

@test "--branch overrides the default branch name" {
  run bash "$BIN" pg2-abcde --branch custom-branch
  [ "$status" -eq 0 ]
  [ "$(git -C "$TEST_DIR/.worktrees/pg2-abcde" symbolic-ref --short HEAD)" = "custom-branch" ]
}

@test "--base overrides the default base ref" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m second
  git checkout -q -b other-base
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m third
  git checkout -q main
  run bash "$BIN" pg2-abcde --base other-base
  [ "$status" -eq 0 ]
  [ "$(git -C "$TEST_DIR/.worktrees/pg2-abcde" rev-parse HEAD)" = "$(git -C "$TEST_DIR" rev-parse other-base)" ]
}

@test "pre-commit config: nothing is ever written into the worktree, even when the canonical clone has an old symlink" {
  mkdir -p "$TEST_DIR/store-target"
  touch "$TEST_DIR/store-target/config.yaml"
  ln -s "$TEST_DIR/store-target/config.yaml" "$TEST_DIR/.pre-commit-config.yaml"
  run bash "$BIN" pg2-abcde
  [ "$status" -eq 0 ]
  [ ! -e "$TEST_DIR/.worktrees/pg2-abcde/.pre-commit-config.yaml" ]
  [ ! -L "$TEST_DIR/.worktrees/pg2-abcde/.pre-commit-config.yaml" ]
}

@test "run from inside an existing linked worktree: the new worktree lands under the CANONICAL clone's .worktrees/, not nested in the current one" {
  add_worktree existing-feature
  run bash "$BIN" pg2-abcde
  [ "$status" -eq 0 ]
  [ -d "$TEST_DIR/.worktrees/pg2-abcde" ]
  [ ! -d "$WT_DIR/wt/.worktrees" ]
}

# --- hook-bundle state reporting: wtnew never writes a hook config ----------

@test "pg-hooks state present (bundle): nothing is written into the worktree and PRECOMMIT=bundle is reported" {
  mkdir -p "$TEST_DIR/store-target"
  touch "$TEST_DIR/store-target/config.yaml"
  ln -s "$TEST_DIR/store-target/config.yaml" "$TEST_DIR/.pre-commit-config.yaml"
  export PG_HOOKS_STUB_STATE=present
  run bash "$BIN" pg2-abcde
  [ "$status" -eq 0 ]
  [ ! -e "$TEST_DIR/.worktrees/pg2-abcde/.pre-commit-config.yaml" ]
  [ ! -L "$TEST_DIR/.worktrees/pg2-abcde/.pre-commit-config.yaml" ]
  [[ "$output" == *"PRECOMMIT=bundle"* ]]
}

@test "pg-hooks bundle states report the shared PRECOMMIT vocabulary and write no file" {
  echo "repos: []" >"$TEST_DIR/.pre-commit-config.yaml"
  local i=0 pair st want
  for pair in "stale:stale" "broken:broken" "missing:missing" "relocated:stale" "unreachable:missing" "legacy:missing"; do
    st="${pair%%:*}"
    want="${pair##*:}"
    i=$((i + 1))
    PG_HOOKS_STUB_STATE="$st" run bash "$BIN" "pg2-state$i"
    [ "$status" -eq 0 ]
    [ ! -e "$TEST_DIR/.worktrees/pg2-state$i/.pre-commit-config.yaml" ]
    [[ "$output" == *"PRECOMMIT=$want"* ]]
  done
}

@test "pg-hooks hooks= after state= wins over the state name; hooks=n/a reports the distinct n/a value" {
  local i=0 trip st hk want
  for trip in "present:runs:bundle" "relocated:runs:stale" "unreachable:skipped:missing" "broken:failing:broken" "not-enrolled:n/a:n/a"; do
    IFS=: read -r st hk want <<<"$trip"
    i=$((i + 1))
    PG_HOOKS_STUB_STATE="$st" PG_HOOKS_STUB_HOOKS="$hk" run bash "$BIN" "pg2-hooks$i"
    [ "$status" -eq 0 ]
    [[ "$output" == *"PRECOMMIT=$want"* ]]
  done
}

@test "old pg-hooks printing only state= (no hooks=): a not-enrolled state still reports n/a, others use the state mapping" {
  PG_HOOKS_STUB_STATE=not-enrolled run bash "$BIN" pg2-old1
  [ "$status" -eq 0 ]
  [[ "$output" == *"PRECOMMIT=n/a"* ]]
}

@test "pg-hooks absent (127): PRECOMMIT=missing is reported and no config is written" {
  mkdir -p "$TEST_DIR/store-target"
  touch "$TEST_DIR/store-target/config.yaml"
  ln -s "$TEST_DIR/store-target/config.yaml" "$TEST_DIR/.pre-commit-config.yaml"
  unset PG_HOOKS_STUB_STATE
  run bash "$BIN" pg2-abcde
  [ "$status" -eq 0 ]
  [ ! -e "$TEST_DIR/.worktrees/pg2-abcde/.pre-commit-config.yaml" ]
  [ ! -L "$TEST_DIR/.worktrees/pg2-abcde/.pre-commit-config.yaml" ]
  [[ "$output" == *"PRECOMMIT=missing"* ]]
}

@test "stdout stays exactly the facts block when a bundle is present (state goes to stderr only)" {
  export PG_HOOKS_STUB_STATE=present
  stdout="$(bash "$BIN" pg2-abcde 2>/dev/null)"
  status=$?
  [ "$status" -eq 0 ]
  echo "$stdout" | jq -e '.primary_branch == "main"'
  [[ "$stdout" != *PRECOMMIT* ]]
}

# --- pg-gwm managed repositories: the worktree is LEASED, not a raw add -----
#
# Real pg-gwm (a testDeps entry under nix) against a fixture config.toml; a
# stub pg-gwm would not prove the tool's own semantics. The decision cases
# also run the REAL `pb drain isolate` on the same fixtures and require that
# wtnew and pb agree (pb's useGwm is the rule wtnew re-implements in bash).

# need_pb: every decision test needs the real pb too (a testDeps entry under
# nix; skipped for a local run without it).
need_pb() {
  command -v pb >/dev/null 2>&1 || skip "pb not on PATH"
}

# gwm_fixture MAX [ROOT]: write a pg-gwm config naming the fixture repo with
# worktree-root ROOT (default $GFH_WORK/gwm-root) and max MAX slots, and point
# XDG_CONFIG_HOME/XDG_STATE_HOME at throwaway dirs. Exported AFTER gfh_setup,
# which scrubs the environment.
gwm_fixture() {
  command -v pg-gwm >/dev/null 2>&1 || skip "pg-gwm not on PATH"
  local max="$1" root="${2:-$GFH_WORK/gwm-root}" repo
  repo="$(cd -P "$TEST_DIR" && pwd -P)"
  GWM_ROOT="$root"
  # pg-gwm's reaper commits unsaved work, so the fixture repo needs an identity.
  git -C "$TEST_DIR" config user.name "wtnew test"
  git -C "$TEST_DIR" config user.email "wtnew-test@example.invalid"
  mkdir -p "$GFH_WORK/cfg/pg-gwm" "$GFH_WORK/state"
  printf '[repos.%s]\nworktree-root = %s\nmin = 0\nmax = %s\n' \
    "\"$repo\"" "\"$root\"" "$max" >"$GFH_WORK/cfg/pg-gwm/config.toml"
  export XDG_CONFIG_HOME="$GFH_WORK/cfg" XDG_STATE_HOME="$GFH_WORK/state"
}

# live_leases: count the leases pg-gwm holds for the fixture repo.
live_leases() {
  pg-gwm list --repo "$TEST_DIR" --format=json | jq '[.[] | select(.status == "leased" or .status == "lease-expired")] | length'
}

# decisions NAME: run pb drain isolate (bead pb-NAME) and wtnew (NAME) on the
# current fixture; print "<pb isolation> <wtnew isolation>" (pg-gwm|legacy).
decisions() {
  local pbiso wtiso
  pbiso="$(pb drain isolate --repo "$TEST_DIR" --bead "pb-$1" --actor wtnew-test --json 2>/dev/null | jq -r .isolation)"
  bash "$BIN" "$1" >/dev/null 2>&1 || return 1
  if [ -d "$TEST_DIR/.worktrees/$1" ]; then wtiso=legacy; else wtiso=pg-gwm; fi
  printf '%s %s' "$pbiso" "$wtiso"
}

@test "managed repo: leases from pg-gwm under the configured worktree-root, prints renew/release, still reports hooks and facts" {
  gwm_fixture 5
  export PG_HOOKS_STUB_STATE=present
  stdout="$(bash "$BIN" pg2-gwm1 2>"$GFH_WORK/err")"
  err="$(cat "$GFH_WORK/err")"
  wt="$(git -C "$TEST_DIR" worktree list --porcelain | awk '/^worktree /{p=$2} /^branch refs\/heads\/pg2-gwm1$/{print p}')"
  [ -n "$wt" ]
  [[ "$wt" == "$(cd -P "$GWM_ROOT" && pwd -P)"/* ]]
  [ ! -e "$TEST_DIR/.worktrees" ]
  git -C "$TEST_DIR" rev-parse --verify -q refs/heads/pg2-gwm1
  [[ "$err" == *"pg-gwm renew --name pg2-gwm1"* ]]
  [[ "$err" == *"pg-gwm release --name pg2-gwm1"* ]]
  [[ "$err" == *"PRECOMMIT=bundle"* ]]
  [ "$(live_leases)" -eq 1 ]
  direct="$(cd "$wt" && integrate-branch-support)"
  [ "$stdout" = "$direct" ]
}

@test "decision agrees with pb drain isolate: managed repo" {
  need_pb
  gwm_fixture 5
  [ "$(decisions agree-managed)" = "pg-gwm pg-gwm" ]
}

@test "decision agrees with pb drain isolate: no [repos] table for this repo" {
  need_pb
  command -v pg-gwm >/dev/null 2>&1 || skip "pg-gwm not on PATH"
  mkdir -p "$GFH_WORK/cfg/pg-gwm" "$GFH_WORK/state"
  printf '[repos."/nonexistent/other-repo"]\nmax = 2\n' >"$GFH_WORK/cfg/pg-gwm/config.toml"
  export XDG_CONFIG_HOME="$GFH_WORK/cfg" XDG_STATE_HOME="$GFH_WORK/state"
  [ "$(decisions agree-notable)" = "legacy legacy" ]
  [ "$(live_leases)" -eq 0 ]
  [ ! -e "$TEST_DIR.worktrees" ]
}

@test "decision agrees with pb drain isolate: unwritable worktree-root" {
  need_pb
  [ "$(id -u)" -ne 0 ] || skip "root can write anywhere"
  mkdir -p "$GFH_WORK/ro"
  gwm_fixture 5 "$GFH_WORK/ro/wt"
  chmod 555 "$GFH_WORK/ro"
  run decisions agree-ro
  chmod 755 "$GFH_WORK/ro"
  [ "$status" -eq 0 ]
  [ "$output" = "legacy legacy" ]
  [ "$(live_leases)" -eq 0 ]
}

@test "decision agrees with pb drain isolate: pg-gwm config check failing" {
  need_pb
  command -v pg-gwm >/dev/null 2>&1 || skip "pg-gwm not on PATH"
  mkdir -p "$GFH_WORK/cfg/pg-gwm" "$GFH_WORK/state"
  printf 'this is = [not toml\n' >"$GFH_WORK/cfg/pg-gwm/config.toml"
  export XDG_CONFIG_HOME="$GFH_WORK/cfg" XDG_STATE_HOME="$GFH_WORK/state"
  if pg-gwm config check >/dev/null 2>&1; then return 1; fi
  [ "$(decisions agree-badcfg)" = "legacy legacy" ]
}

@test "decision agrees with pb drain isolate: header with a trailing comment and a single-quoted key" {
  need_pb
  command -v pg-gwm >/dev/null 2>&1 || skip "pg-gwm not on PATH"
  local repo
  repo="$(cd -P "$TEST_DIR" && pwd -P)"
  git -C "$TEST_DIR" config user.name "wtnew test"
  git -C "$TEST_DIR" config user.email "wtnew-test@example.invalid"
  mkdir -p "$GFH_WORK/cfg/pg-gwm" "$GFH_WORK/state"
  printf "[repos.'%s'] # managed\nworktree-root = \"%s\"\nmin = 0\nmax = 5\n" "$repo" "$GFH_WORK/gwm-root" >"$GFH_WORK/cfg/pg-gwm/config.toml"
  export XDG_CONFIG_HOME="$GFH_WORK/cfg" XDG_STATE_HOME="$GFH_WORK/state"
  [ "$(decisions agree-literal)" = "pg-gwm pg-gwm" ]
}

@test "pg-gwm absent from PATH: raw .worktrees worktree, no lease attempted" {
  command -v pg-gwm >/dev/null 2>&1 || skip "pg-gwm not on PATH"
  gwm_fixture 5
  # PATH minus pg-gwm: shadow every directory holding it with symlinks to its other entries.
  local d f i=0 newpath=""
  local IFS=:
  for d in $PATH; do
    if [ -x "$d/pg-gwm" ]; then
      i=$((i + 1))
      mkdir -p "$GFH_WORK/shadow$i"
      for f in "$d"/*; do
        [ "$(basename "$f")" = pg-gwm ] || ln -sf "$f" "$GFH_WORK/shadow$i/"
      done
      d="$GFH_WORK/shadow$i"
    fi
    newpath="${newpath:+$newpath:}$d"
  done
  unset IFS
  PATH="$newpath"
  if command -v pg-gwm >/dev/null 2>&1; then return 1; fi
  run bash "$BIN" pg2-nogwm
  [ "$status" -eq 0 ]
  [ -d "$TEST_DIR/.worktrees/pg2-nogwm" ]
  [ ! -e "$GWM_ROOT" ]
}

@test "lease refusal (max reached): non-zero exit, pg-gwm's message surfaced, no raw .worktrees fallback" {
  gwm_fixture 1
  run bash "$BIN" pg2-first
  [ "$status" -eq 0 ]
  run bash "$BIN" pg2-second
  [ "$status" -ne 0 ]
  [[ "$output" == *"pg-gwm lease failed"* ]]
  [ ! -e "$TEST_DIR/.worktrees" ]
  [ "$(live_leases)" -eq 1 ]
}

@test "lease refusal (name collision): --or-renew is not passed, so a repeated name is an error, with no raw fallback" {
  gwm_fixture 5
  run bash "$BIN" pg2-dup
  [ "$status" -eq 0 ]
  run bash "$BIN" pg2-dup --branch pg2-dup-other
  [ "$status" -ne 0 ]
  [[ "$output" == *"pg-gwm lease failed"* ]]
  [ ! -e "$TEST_DIR/.worktrees" ]
  [ "$(live_leases)" -eq 1 ]
}
