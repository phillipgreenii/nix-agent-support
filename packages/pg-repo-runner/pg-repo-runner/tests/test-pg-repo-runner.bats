#!/usr/bin/env bats
# bats file_tags=type:unit
#
# Script-level tests for pg-repo-runner (bead pg2-zj2v7m, F1): the real script as
# a subprocess, against a real temporary workspace layout (a pn-workspace.toml and
# real git clones of bare local remotes under it), the real lease (live and dead
# processes), the real verdict store. The load average is injected through the
# documented PG_REPO_RUNNER_LOADAVG override; nothing here pushes, and every repo
# in the fixture config has push = false.

# Perf (tc-7kqc8): the four bare remotes and their clones are built ONCE per file,
# in a throwaway gfh tree inside a subshell (so the harness environment reset never
# reaches the file-level process), and each test copies the finished tree with
# cp -a. A clone records its remote by absolute path, so seed_fixture re-points
# every origin at the copy; nothing else in the tree holds an absolute path.
seed_template() { printf '%s\n' "$BATS_FILE_TMPDIR/seed-template"; }

setup_file() {
  if [[ -z ${GFH_LIB:-} ]]; then
    echo "GFH_LIB is not set: run under the workspace .envrc (direnv) or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091
  source "$GFH_LIB"
  (
    set -e
    gfh_setup "pg-repo-runner"
    TEST_DIR="$GFH_WORK/seed"
    WS="$TEST_DIR/ws"
    mkdir -p "$WS" "$TEST_DIR/remotes" "$TEST_DIR/elsewhere"
    make_repo "$WS/nix-alpha" alpha
    make_repo "$WS/nix-beta" beta
    make_repo "$WS/nix-gamma" gamma
    make_repo "$TEST_DIR/elsewhere/nix-link-target" link
    cp -a "$TEST_DIR" "$(seed_template)"
    gfh_teardown
  )
}

# seed_fixture: lay the cached seed tree down under TEST_DIR and re-point origins.
seed_fixture() {
  local t pair
  t="$(seed_template)"
  cp -a "$t/remotes" "$t/elsewhere" "$t/ws" "$TEST_DIR/"
  for pair in "ws/nix-alpha alpha" "ws/nix-beta beta" "ws/nix-gamma gamma" "elsewhere/nix-link-target link"; do
    git -C "$TEST_DIR/${pair% *}" remote set-url origin "$TEST_DIR/remotes/${pair#* }.git"
  done
}

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)"
  fi
  if [[ -z ${GFH_LIB:-} ]]; then
    echo "GFH_LIB is not set: run under the workspace .envrc (direnv) or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091
  source "$GFH_LIB"
  gfh_save_env SCRIPTS_DIR SCRIPT_UNDER_TEST TEST_SUPPORT GFH_LIB
  gfh_setup "pg-repo-runner"
  gfh_restore_env
  # no test depends on a pg-origin-guard installed on the machine running it
  export PG_REPO_RUNNER_ORIGIN_GUARD_BIN=/usr/bin/true

  if [[ -n ${SCRIPT_UNDER_TEST:-} ]]; then
    RUNNER=("$SCRIPT_UNDER_TEST")
  else
    RUNNER=(bash -euo pipefail "$SCRIPTS_DIR/pg-repo-runner.sh")
  fi

  TEST_DIR="$GFH_WORK"
  WS="$TEST_DIR/ws"
  seed_fixture

  ln -s "$TEST_DIR/elsewhere/nix-link-target" "$WS/nix-link"
  mkdir -p "$WS/nix-plain"
  ALPHA_SHA="$(git -C "$WS/nix-alpha" rev-parse HEAD)"

  # The workspace: every repo key the fixture knows. nix-ghost is deliberately
  # NOT here (it is in the runner's allow-list only).
  cat >"$WS/pn-workspace.toml" <<'EOF'
[workspace]
id = 'fixture'

[repos]
[repos.nix-alpha]
url = 'x'
branch = 'main'
[repos.nix-beta]
url = 'x'
branch = 'main'
[repos.nix-gamma]
url = 'x'
branch = 'main'
[repos.nix-link]
url = 'x'
branch = 'main'
[repos.nix-plain]
url = 'x'
branch = 'main'
EOF

  write_config "$WS"

  export XDG_STATE_HOME="$TEST_DIR/state"
  export PG_REPO_RUNNER_CONFIG="$TEST_DIR/config.toml"
  export PG_REPO_RUNNER_LOADAVG=0.50
  export PG_REPO_RUNNER_MIN_FREE_GIB=0
  export PG_REPO_RUNNER_CHECK_INTERVAL=0
  STATE="$XDG_STATE_HOME/pg-repo-runner"
  SLEEPER=""
  BUILD_HASH="$(printf 'a%.0s' {1..64})"
}

teardown() {
  if [[ -n ${SLEEPER:-} ]]; then
    kill "$SLEEPER" 2>/dev/null || true
  fi
  gfh_teardown
}

# make_repo DIR NAME: a clone of a fresh bare remote, with one commit pushed.
make_repo() {
  local dir="$1" name="$2"
  gfh_init_bare "$TEST_DIR/remotes/$name.git"
  gfh_clone "$TEST_DIR/remotes/$name.git" "$dir" "pg-repo-runner"
  echo "$name" >"$dir/f"
  git -C "$dir" add f
  git -C "$dir" commit -q -m "seed $name"
  git -C "$dir" push -q origin main
}

# write_config ROOT [EXTRA-TOP-LEVEL-LINES]: the allow-list. verify and sync are
# on for most repos; push is false for EVERY repo, in every test.
write_config() {
  cat >"$TEST_DIR/config.toml" <<EOF
workspace_root = "$1"
kill_switch = "$TEST_DIR/config-kill"
${2:-}
[thresholds]
max_load = 11.0
nice_level = 10

[repos.nix-alpha]
verify = true
sync = true
push = false

[repos.nix-beta]
verify = false
sync = false
push = false

[repos.nix-link]
verify = true
sync = true
push = false

[repos.nix-plain]
verify = true
sync = true
push = false

[repos.nix-ghost]
verify = true
sync = true
push = false
EOF
}

# role ROLE [ITEM]: run a role for an item (default: nix-alpha at its tip).
role() {
  local item="${2-nix-alpha@$ALPHA_SHA}"
  if [[ -n $item ]]; then
    PG_ROUTER_ITEM_ID="$item" run "${RUNNER[@]}" "$1"
  else
    run env -u PG_ROUTER_ITEM_ID "${RUNNER[@]}" "$1"
  fi
}

# The kernel admitted the run: it reached the role body. The sync role runs for
# real (a clean, in-sync clone: exit 0).
assert_admitted() {
  grep -q ' admitted$' "$STATE/run.log"
  [ "$status" -eq 0 ]
  grep -q ' sync: nix-alpha in sync$' "$STATE/run.log"
}

# The kernel stopped before the role body.
assert_not_admitted() {
  if [[ -f $STATE/run.log ]]; then
    ! grep -q ' admitted$' "$STATE/run.log"
  fi
}

assert_no_lease() {
  [ ! -e "$STATE/lease" ] && [ ! -L "$STATE/lease" ]
  [ ! -e "$STATE/lease-sync" ] && [ ! -L "$STATE/lease-sync" ]
}

start_sleeper() {
  sleep 300 >/dev/null 2>&1 3>&- &
  SLEEPER=$!
  SLEEPER_OWNER="$SLEEPER:$(ps -o lstart= -p "$SLEEPER" | tr -s ' ')"
}

write_verdict() { # REPO SHA KIND RESULT
  (
    # shellcheck disable=SC1091
    source "$SCRIPTS_DIR/pg-repo-runner.bash"
    rr_init_state
    rr_verdict_write "$1" "$2" "$3" "$4" locked 2026-10-28T00:00:00Z 2026-10-28T00:05:00Z 0 "$RR_RUN_LOG"
  )
}

# ---- usage ----------------------------------------------------------------

@test "--help prints usage on stdout and exits 0" {
  run "${RUNNER[@]}" --help
  [ "$status" -eq 0 ]
  [[ $output == *"Usage: pg-repo-runner COMMAND"* ]]
  [[ $output == *"PG_REPO_RUNNER_LOADAVG"* ]]
}

@test "no command, an unknown command and an unknown option exit 2" {
  run "${RUNNER[@]}"
  [ "$status" -eq 2 ]
  run "${RUNNER[@]}" frobnicate
  [ "$status" -eq 2 ]
  run "${RUNNER[@]}" --frobnicate
  [ "$status" -eq 2 ]
  run "${RUNNER[@]}" verify extra
  [ "$status" -eq 2 ]
}

@test "workspace-tips is a real source: with no repo opted in to build it emits nothing and exits 0" {
  run "${RUNNER[@]}" workspace-tips
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  grep -q "workspace-tips: not emitting: " "$STATE/run.log"
}

# ---- resolve: the allow-list ----------------------------------------------

@test "a repo in pn-workspace.toml but NOT in the allow-list is refused" {
  role sync "nix-gamma@$ALPHA_SHA"
  [ "$status" -eq 2 ]
  [[ $output == *"not in the allow-list"* ]]
  assert_not_admitted
  assert_no_lease
}

@test "a repo in the allow-list but NOT a pn-workspace.toml repo key is refused" {
  role sync "nix-ghost@$ALPHA_SHA"
  [ "$status" -eq 2 ]
  [[ $output == *"not a repo key of pn-workspace.toml"* ]]
  assert_not_admitted
}

@test "a missing or malformed PG_ROUTER_ITEM_ID is a usage error" {
  role sync ""
  [ "$status" -eq 2 ]
  [[ $output == *"PG_ROUTER_ITEM_ID is not set"* ]]
  local bad
  for bad in "../nix-alpha" "nix-alpha/../nix-beta" "/etc" "nix-alpha@" "nix-alpha@not-hex"; do
    role sync "$bad"
    [ "$status" -eq 2 ] || {
      echo "not refused: $bad"
      return 1
    }
    [[ $output == *"malformed PG_ROUTER_ITEM_ID"* ]]
  done
}

@test "a repo key without a sha resolves too" {
  role sync nix-alpha
  assert_admitted
}

# ---- path check -----------------------------------------------------------

@test "a key whose directory is a symlink out of the workspace is refused" {
  role sync "nix-link@$ALPHA_SHA"
  [ "$status" -eq 2 ]
  [[ $output == *"path check failed"* ]]
  assert_not_admitted
}

@test "a key whose directory is not a git repository is refused" {
  role sync "nix-plain@$ALPHA_SHA"
  [ "$status" -eq 2 ]
  [[ $output == *"path check failed"* ]]
}

@test "a key whose directory does not exist is refused" {
  rm -rf "$WS/nix-alpha"
  role sync
  [ "$status" -eq 2 ]
  [[ $output == *"path check failed"* ]]
}

@test "a key directory that is not itself the top level of its repository is refused" {
  # the workspace root is inside a repository, so git finds a top level for
  # nix-plain, but it is the root's, not the key's own path.
  gfh_init_repo "$WS" "pg-repo-runner"
  role sync "nix-plain@$ALPHA_SHA"
  [ "$status" -eq 2 ]
  [[ $output == *"path check failed"* ]]
}

@test "a workspace root that is itself a symlink is fine: the real paths must agree" {
  ln -s "$WS" "$TEST_DIR/ws-link"
  write_config "$TEST_DIR/ws-link"
  role sync
  assert_admitted
}

# ---- per-repo role flags --------------------------------------------------

@test "a role that is off for the repo is skipped with exit 0, before any admission" {
  role verify "nix-beta@$ALPHA_SHA"
  [ "$status" -eq 0 ]
  grep -q 'skipped: verify is not enabled for' "$STATE/run.log"
  assert_not_admitted
  assert_no_lease
  role sync "nix-beta@$ALPHA_SHA"
  [ "$status" -eq 0 ]
}

# ---- kill switch ----------------------------------------------------------

@test "the state-dir push.disabled file yields exit 9" {
  mkdir -p "$STATE"
  touch "$STATE/push.disabled"
  role sync
  [ "$status" -eq 9 ]
  [[ $output == *"kill switch present"* ]]
  assert_not_admitted
  assert_no_lease
}

@test "the config's kill file yields exit 9, and removing it admits again" {
  touch "$TEST_DIR/config-kill"
  role sync
  [ "$status" -eq 9 ]
  assert_not_admitted
  rm "$TEST_DIR/config-kill"
  role sync
  assert_admitted
}

# ---- load check -----------------------------------------------------------

@test "a load at or above the threshold yields exit 9" {
  PG_REPO_RUNNER_LOADAVG=36.16 role sync
  [ "$status" -eq 9 ]
  [[ $output == *"not below"* ]]
  assert_not_admitted
  assert_no_lease
  PG_REPO_RUNNER_LOADAVG=11.00 role sync
  [ "$status" -eq 9 ]
}

@test "a load just below the threshold is admitted" {
  PG_REPO_RUNNER_LOADAVG=10.99 role sync
  assert_admitted
}

@test "without a configured threshold the core count is the threshold" {
  write_config "$WS"
  sed -i.bak '/^max_load/d' "$TEST_DIR/config.toml"
  PG_REPO_RUNNER_NCPU=4 PG_REPO_RUNNER_LOADAVG=4.00 role sync
  [ "$status" -eq 9 ]
  PG_REPO_RUNNER_NCPU=4 PG_REPO_RUNNER_LOADAVG=3.99 role sync
  assert_admitted
}

@test "the environment threshold overrides the config" {
  PG_REPO_RUNNER_MAX_LOAD=0.25 role sync
  [ "$status" -eq 9 ]
}

@test "verify declines (exit 9) while free disk is below the threshold" {
  PG_REPO_RUNNER_MIN_FREE_GIB=40 PG_REPO_RUNNER_FREE_GIB=39 role verify
  [ "$status" -eq 9 ]
  [[ $output == *"free disk 39 GiB is below 40 GiB"* ]]
  assert_no_lease
}

@test "the default free-disk threshold is 40 GiB and the config key replaces it" {
  unset PG_REPO_RUNNER_MIN_FREE_GIB
  PG_REPO_RUNNER_FREE_GIB=39 role verify
  [ "$status" -eq 9 ]
  write_config "$WS"
  sed -i.bak 's/^max_load = 11.0/max_load = 11.0\nmin_free_gib = 10/' "$TEST_DIR/config.toml"
  PG_REPO_RUNNER_FREE_GIB=39 role verify
  [[ $output != *"free disk"* ]]
}

@test "free disk at the threshold is admitted, 0 turns the guard off, sync is exempt" {
  PG_REPO_RUNNER_MIN_FREE_GIB=40 PG_REPO_RUNNER_FREE_GIB=40 role verify
  [[ $output != *"free disk"* ]]
  PG_REPO_RUNNER_MIN_FREE_GIB=0 PG_REPO_RUNNER_FREE_GIB=1 role verify
  [[ $output != *"free disk"* ]]
  PG_REPO_RUNNER_MIN_FREE_GIB=40 PG_REPO_RUNNER_FREE_GIB=1 role sync
  assert_admitted
}

@test "an unreadable load average is a malfunction, exit 1" {
  PG_REPO_RUNNER_LOADAVG=lots role sync
  [ "$status" -eq 1 ]
  [[ $output == *"cannot read the 1-minute load average"* ]]
}

# ---- single-flight lease --------------------------------------------------

@test "a run while another process holds the lease yields exit 9 and leaves the lease alone" {
  start_sleeper
  mkdir -p "$STATE"
  ln -s "$SLEEPER_OWNER" "$STATE/lease"
  role build "workspace@$BUILD_HASH"
  [ "$status" -eq 9 ]
  [[ $output == *"lease is held"* ]]
  assert_not_admitted
  [ "$(readlink "$STATE/lease")" = "$SLEEPER_OWNER" ]
}

@test "a held shared lease does not stop sync: sync is admitted and writes a sync record" {
  start_sleeper
  mkdir -p "$STATE"
  ln -s "$SLEEPER_OWNER" "$STATE/lease"
  role sync
  [ "$status" -eq 0 ]
  assert_admitted
  [ "$(readlink "$STATE/lease")" = "$SLEEPER_OWNER" ]
  [ ! -e "$STATE/lease-sync" ] && [ ! -L "$STATE/lease-sync" ]
  [ -n "$(ls "$STATE"/sync* 2>/dev/null || ls -R "$STATE" | rg -i sync)" ]
}

@test "a held sync lease yields exit 9 for sync, and leaves verify and the sync lease alone" {
  start_sleeper
  mkdir -p "$STATE"
  ln -s "$SLEEPER_OWNER" "$STATE/lease-sync"
  role sync
  [ "$status" -eq 9 ]
  [[ $output == *"lease is held"* ]]
  assert_not_admitted
  [ "$(readlink "$STATE/lease-sync")" = "$SLEEPER_OWNER" ]
  role build "workspace@$BUILD_HASH"
  [ "$status" -ne 9 ]
}

@test "a lease whose owner is dead is reclaimed, the run is admitted and the lease is released" {
  sleep 0.2 &
  local dead=$!
  wait "$dead"
  mkdir -p "$STATE"
  ln -s "$dead:Thu Jan 1 00:00:00 1970" "$STATE/lease-sync"
  role sync
  assert_admitted
  assert_no_lease
  [ -z "$(find "$STATE" -maxdepth 1 -name '.reclaim.*')" ]
}

@test "a lease whose pid was recycled by another process is reclaimed" {
  start_sleeper
  mkdir -p "$STATE"
  ln -s "$SLEEPER:Thu Jan 1 00:00:00 1970" "$STATE/lease-sync"
  role sync
  assert_admitted
  assert_no_lease
}

@test "the lease is released after an admitted run, so the next run is admitted too" {
  role sync
  assert_admitted
  assert_no_lease
  role sync
  assert_admitted
}

# ---- the role bodies and the run log --------------------------------------

@test "sync runs for real and build reaches its role body once admitted" {
  role sync
  assert_admitted
  [ "$status" -eq 0 ]
  # build is workspace-wide: its item is workspace@<hash>, not a repo. This fixture
  # opts no repo in to build, so the role body refuses (exit 2) before it creates anything.
  role build "workspace@$BUILD_HASH"
  [ "$status" -eq 2 ]
  grep -q ' admitted$' "$STATE/run.log"
  [[ $output == *"workspace build refused: "* ]]
  # and it needs that item: a bare run is a usage error, before the kernel admits it
  role build ""
  [ "$status" -eq 2 ]
  [[ $output == *"PG_ROUTER_ITEM_ID is not set"* ]]
}

@test "every run is explained in the run log under the state directory" {
  role sync
  PG_REPO_RUNNER_LOADAVG=99 role sync
  [ -f "$STATE/run.log" ]
  grep -q "role=sync item=nix-alpha@$ALPHA_SHA admitted" "$STATE/run.log"
  grep -q 'exit=0' "$STATE/run.log"
  grep -q 'exit=9 busy: 1-minute load 99 is not below ' "$STATE/run.log"
}

# ---- malfunctions ---------------------------------------------------------

@test "a missing config is a malfunction, exit 1" {
  rm "$TEST_DIR/config.toml"
  role sync
  [ "$status" -eq 1 ]
  [[ $output == *"config is not readable"* ]]
}

@test "a config that is not TOML is a malfunction, exit 1" {
  echo 'this = is = not toml' >"$TEST_DIR/config.toml"
  role sync
  [ "$status" -eq 1 ]
}

@test "a config without a usable workspace_root is a malfunction, exit 1" {
  write_config "$TEST_DIR/no-such-dir"
  role sync
  [ "$status" -eq 1 ]
  [[ $output == *"workspace_root"* ]]
}

# ---- verdicts and status --------------------------------------------------

@test "status on an empty store says so, reads no config and exits 0" {
  rm "$TEST_DIR/config.toml"
  run "${RUNNER[@]}" status
  [ "$status" -eq 0 ]
  [[ $output == *"state dir: $STATE"* ]]
  [[ $output == *"kill switch: absent"* ]]
  [[ $output == *"lease: free"* ]]
  [[ $output == *"verdicts: none"* ]]
  run "${RUNNER[@]}" status --json
  [ "$output" = '[]' ]
}

@test "status prints a verdict that was written atomically" {
  write_verdict nix-alpha "$ALPHA_SHA" check green
  # the write left exactly the verdict: no temp file anywhere in the store
  [ "$(find "$STATE/verdicts" -type f | wc -l | tr -d ' ')" = 1 ]
  [ -f "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json" ]
  run "${RUNNER[@]}" status
  [ "$status" -eq 0 ]
  [[ $output == *"verdicts:"* ]]
  [[ $output == *"nix-alpha"*"${ALPHA_SHA:0:12}"*"check"*"green"*"locked"*"2026-10-28T00:05:00Z"* ]]
}

@test "status --json prints the full records and --repo filters" {
  write_verdict nix-alpha "$ALPHA_SHA" check green
  write_verdict nix-beta abcdef1 build red
  run "${RUNNER[@]}" status --json
  [ "$status" -eq 0 ]
  [ "$(jq length <<<"$output")" = 2 ]
  run "${RUNNER[@]}" status --json --repo nix-beta
  [ "$(jq -r '.[0] | [.repo, .sha, .kind, .result, .inputs, .exit] | join(" ")' <<<"$output")" = "nix-beta abcdef1 build red locked 0" ]
  [ "$(jq length <<<"$output")" = 1 ]
  run "${RUNNER[@]}" status --repo "../x"
  [ "$status" -eq 2 ]
  run "${RUNNER[@]}" status --nope
  [ "$status" -eq 2 ]
}

@test "status shows a held lease, a stale lease and a kill file" {
  start_sleeper
  mkdir -p "$STATE"
  ln -s "$SLEEPER_OWNER" "$STATE/lease"
  touch "$STATE/push.disabled"
  run "${RUNNER[@]}" status
  [[ $output == *"lease: held by $SLEEPER_OWNER"* ]]
  [[ $output == *"lease-sync: free"* ]]
  [[ $output == *"kill switch: $STATE/push.disabled"* ]]
  rm "$STATE/lease"
  ln -s "$SLEEPER:Thu Jan 1 00:00:00 1970" "$STATE/lease"
  run "${RUNNER[@]}" status
  [[ $output == *"lease: stale ("* ]]
}

# ---- no repo is enabled for push -----------------------------------------

@test "the fixture allow-list enables push for no repo, and a sync pass never moves a remote ref" {
  [ "$(tq -o json -f "$TEST_DIR/config.toml" . | jq '[.repos[].push] | map(select(. == true)) | length')" = 0 ]
  local before
  before="$(git -C "$TEST_DIR/remotes/alpha.git" rev-parse main)"
  role sync
  assert_admitted
  [ "$(git -C "$TEST_DIR/remotes/alpha.git" rev-parse main)" = "$before" ]
  [ "$(git -C "$WS/nix-alpha" rev-parse HEAD)" = "$ALPHA_SHA" ]
  [ -z "$(git -C "$WS/nix-alpha" status --porcelain)" ]
}
