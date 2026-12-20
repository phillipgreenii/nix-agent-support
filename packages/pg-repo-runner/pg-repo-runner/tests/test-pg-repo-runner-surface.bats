#!/usr/bin/env bats
# bats file_tags=type:integration
#
# Failure surfacing of the async runners (bead pg2-loswfh, F3): one bead and one
# notification per TRANSITION, never per steady state; the runner closes only its
# own beads, and only on a green descendant of the red tip.
#
# Real everything except two seams: git (real clones of bare local remotes under a
# real pn-workspace.toml), bd (the REAL bd over an embedded throwaway database, see
# test-support/bd_fixture.bash: no dolt server, never the shared tracker), the real
# script run as a subprocess. The stand-ins are nix (a recorder whose exit status the
# test sets: what is pinned is what the runner does with the verdict) and the macOS
# notifier (a recording script on PG_OSX_NOTIFY_BIN: the only stub of the
# surfacing path). Nothing here pushes, and every repo in the fixture config has
# push = false.

bats_require_minimum_version 1.5.0

if [[ -z ${SCRIPTS_DIR:-} ]]; then
  SCRIPTS_DIR="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
fi
if [[ -z ${TEST_SUPPORT:-} ]]; then
  TEST_SUPPORT="$(cd "${SCRIPTS_DIR}/../test-support" && pwd)"
fi
load "$TEST_SUPPORT/bd_fixture"

setup_file() {
  command -v bd >/dev/null 2>&1 || skip "bd not on PATH"
  bd_fixture_setup_file
}

teardown_file() {
  bd_fixture_teardown_file
}

setup() {
  if [[ -z ${GFH_LIB:-} ]]; then
    echo "GFH_LIB is not set: run under the workspace .envrc (direnv) or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091
  source "$GFH_LIB"
  gfh_save_env SCRIPTS_DIR SCRIPT_UNDER_TEST TEST_SUPPORT GFH_LIB TDIR
  gfh_setup "pg-repo-runner"
  gfh_restore_env
  # no test depends on a pg-origin-guard installed on the machine running it
  export PG_REPO_RUNNER_ORIGIN_GUARD_BIN=/usr/bin/true
  bd_fixture_setup
  bd_fixture_assert_isolated
  # the database is shared by every test of the file: only beads created by THIS test count
  BASE_IDS="$(bd -C "$TDIR" list --status all -n 0 --json | jq -c '(if type=="object" and has("data") then .data else . end) | map(.id)')"

  if [[ -n ${SCRIPT_UNDER_TEST:-} ]]; then
    RUNNER=("$SCRIPT_UNDER_TEST")
  else
    RUNNER=(bash -euo pipefail "$SCRIPTS_DIR/pg-repo-runner.sh")
  fi

  TEST_DIR="$GFH_WORK"
  WS="$TEST_DIR/ws"
  mkdir -p "$WS" "$TEST_DIR/remotes"
  make_repo "$WS/nix-alpha" alpha
  make_repo "$WS/nix-beta" beta
  write_workspace nix-alpha nix-beta
  write_config "$TDIR"
  ALPHA_SHA="$(git -C "$WS/nix-alpha" rev-parse HEAD)"
  REMOTE_ALPHA_SHA="$(git -C "$TEST_DIR/remotes/alpha.git" rev-parse refs/heads/main)"

  export XDG_STATE_HOME="$TEST_DIR/state"
  export PG_REPO_RUNNER_CONFIG="$TEST_DIR/config.toml"
  export PG_REPO_RUNNER_LOADAVG=0.50
  export PG_REPO_RUNNER_MIN_FREE_GIB=0
  export PG_REPO_RUNNER_CHECK_INTERVAL=0
  STATE="$XDG_STATE_HOME/pg-repo-runner"
  make_nix_shim
  make_notifier
}

teardown() {
  [[ -z ${RR_DEBUG:-} ]] || cat "$STATE/run.log" >&3
  # the database is shared by the file: close what this test left open, so the
  # runner's own find-before-create of the next test cannot adopt it
  local id
  for id in $(bd -C "$TDIR" list --metadata-field runner=pg-repo-runner --status open -n 0 --json 2>/dev/null |
    jq -r '(if type=="object" and has("data") then .data else . end) | .[].id'); do
    bd -C "$TDIR" close "$id" >/dev/null 2>&1 || true
  done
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

# commit_in DIR: a new local commit on main (never pushed); prints the new sha.
commit_in() {
  echo "$RANDOM$RANDOM" >>"$1/f"
  git -C "$1" add f
  git -C "$1" commit -q -m "change"
  git -C "$1" rev-parse HEAD
}

write_workspace() {
  local k
  {
    printf "[workspace]\nid = 'fixture'\n\n[repos]\n"
    for k in "$@"; do
      printf "[repos.%s]\nurl = 'x'\nbranch = 'main'\n" "$k"
    done
  } >"$WS/pn-workspace.toml"
}

# write_config TRACKER [LABELS]: verify is on for both repos; push for NONE.
# LABELS is "full" (a label per repo, the default), "none" or "off" (no [surface]).
write_config() {
  local tracker="$1" labels="${2:-full}"
  {
    cat <<EOF
workspace_root = "$WS"
kill_switch = "$TEST_DIR/config-kill"

[thresholds]
max_load = 11.0
nice_level = 10

[repos.nix-alpha]
verify = true
sync = false
push = false

[repos.nix-beta]
verify = true
sync = false
push = false
EOF
    if [[ $labels != off ]]; then
      printf '\n[surface]\nenabled = true\ntracker_dir = "%s"\nnotify = true\n' "$tracker"
      printf '\n[surface.repo_labels]\n'
      printf 'nix-alpha = "agent-support"\n'
      [[ $labels == none ]] || printf 'nix-beta = "base"\n'
    fi
  } >"$TEST_DIR/config.toml"
}

# make_nix_shim: stands in for nix; ends with the status in $TEST_DIR/nix.exit.
make_nix_shim() {
  echo 0 >"$TEST_DIR/nix.exit"
  cat >"$TEST_DIR/nix-shim" <<EOF
#!$BASH
echo "\$*" >>"$TEST_DIR/nix.argv"
# \$TEST_DIR/nix.sleep: seconds to run (over the cap = a timeout); \$TEST_DIR/nix.load: a load to
# publish through the PG_REPO_RUNNER_LOADAVG_FILE seam while running
if [[ -f "$TEST_DIR/nix.load" ]]; then cp "$TEST_DIR/nix.load" "$TEST_DIR/loadavg"; fi
if [[ -f "$TEST_DIR/nix.sleep" ]]; then sleep "\$(cat "$TEST_DIR/nix.sleep")"; fi
exit "\$(cat "$TEST_DIR/nix.exit")"
EOF
  chmod +x "$TEST_DIR/nix-shim"
  export PG_REPO_RUNNER_NIX_BIN="$TEST_DIR/nix-shim"
}

# make_notifier: the recording stand-in for the pg-osx-notify CLI. One line per call: every
# argv item of the CLI call, each in [brackets]. It exits with the status in
# $TEST_DIR/notify.exit when that file holds a non-zero value.
make_notifier() {
  echo 0 >"$TEST_DIR/notify.exit"
  cat >"$TEST_DIR/pg-osx-notify-stub" <<EOF
#!$BASH
if [[ -f "$TEST_DIR/notify.exit" ]]; then rc=\$(cat "$TEST_DIR/notify.exit"); [[ \$rc -eq 0 ]] || exit "\$rc"; fi
printf '[%s]' "\$@" >>"$TEST_DIR/notify.log"
echo >>"$TEST_DIR/notify.log"
EOF
  chmod +x "$TEST_DIR/pg-osx-notify-stub"
  export PG_OSX_NOTIFY_BIN="$TEST_DIR/pg-osx-notify-stub"
}

notifications() {
  if [[ -f $TEST_DIR/notify.log ]]; then wc -l <"$TEST_DIR/notify.log" | tr -d ' '; else echo 0; fi
}

# verify REPO SHA EXIT: one verify run whose check ends with EXIT.
verify() {
  echo "$3" >"$TEST_DIR/nix.exit"
  PG_ROUTER_ITEM_ID="$1@$2" run "${RUNNER[@]}" verify
}

# runner_beads REPO: every bead the runner owns for REPO (any status), as a JSON
# array, whatever envelope this bd emits.
runner_beads() {
  bd -C "$TDIR" list --metadata-field runner=pg-repo-runner --metadata-field "repo=$1" \
    --status all -n 0 --json |
    jq -c --argjson base "$BASE_IDS" \
      '(if type=="object" and has("data") then .data else . end) | map(select(.id as $i | $base | index($i) | not))'
}

bead_count() { runner_beads "$1" | jq 'length'; }

# comments_of ID: the bead's comments, one text per line.
comments_of() {
  bd -C "$TDIR" comments "$1" --json |
    jq -r '(if type=="object" and has("data") then .data else . end) | .[].text // .[].body // empty'
}

record() { # REPO KIND
  cat "$STATE/surface/$1.$2.json"
}

# the repos are never moved, edited or published by anything surfacing does
assert_repos_untouched() {
  [ "$(git -C "$TEST_DIR/remotes/alpha.git" rev-parse refs/heads/main)" = "$REMOTE_ALPHA_SHA" ]
  [ -z "$(git -C "$WS/nix-alpha" status --porcelain)" ]
  [ -z "$(git -C "$WS/nix-beta" status --porcelain)" ]
}

# ---- green to red ----------------------------------------------------------

@test "a timeout-only red verdict (exit 124) files a P3 bead whose body says it is a timeout" {
  verify nix-alpha "$ALPHA_SHA" 124
  [ "$status" -eq 0 ]
  [ "$(jq -r .timedOut "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = true ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  local b
  b="$(runner_beads nix-alpha | jq -c '.[0]')"
  [ "$(jq -r .priority <<<"$b")" = 3 ]
  [ "$(jq -r '.metadata.runner' <<<"$b")" = pg-repo-runner ]
  [ "$(jq -r '.metadata.kind' <<<"$b")" = red ]
  bd_fixture_show_json "$(jq -r .id <<<"$b")" | jq -r '.description' | grep -q 'This verdict is a TIMEOUT'
}

@test "a red verdict that names a failing check files a P1 bead, not marked as a timeout" {
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  local b
  b="$(runner_beads nix-alpha | jq -c '.[0]')"
  [ "$(jq -r .priority <<<"$b")" = 1 ]
  ! bd_fixture_show_json "$(jq -r .id <<<"$b")" | jq -r '.description' | grep -q 'This verdict is a TIMEOUT'
}

@test "green to red files exactly one P1 bead with the repo label and the runner metadata" {
  local before
  before="$(bd_fixture_count)"
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  [ "$(jq -r .result "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = red ]
  [ "$(bd_fixture_count)" -eq $((before + 1)) ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  local b
  b="$(runner_beads nix-alpha | jq -c '.[0]')"
  [ "$(jq -r .priority <<<"$b")" = 1 ]
  [ "$(jq -r .status <<<"$b")" = open ]
  [ "$(jq -r .issue_type <<<"$b")" = task ]
  [ "$(jq -r '.metadata.runner' <<<"$b")" = pg-repo-runner ]
  [ "$(jq -r '.metadata.repo' <<<"$b")" = nix-alpha ]
  [ "$(jq -r '.metadata.kind' <<<"$b")" = red ]
  [ "$(jq -r '.metadata.sha' <<<"$b")" = "$ALPHA_SHA" ]
  [ "$(bd_fixture_show_json "$(jq -r .id <<<"$b")" | jq -r '.labels | index("agent-support") != null')" = true ]
  [ "$(notifications)" -eq 1 ]
  # RR-1: the CLI's full argv, exactly: no --subtitle, --sound, --url, --id or --group
  [ "$(cat "$TEST_DIR/notify.log")" = "[post][--title][pg-repo-runner: nix-alpha red][--body][nix-alpha: primary tip ${ALPHA_SHA:0:12} fails nix flake check ($(jq -r .id <<<"$b"))][--source][pg-repo-runner][--timeout][5s]" ]
  [ "$(record nix-alpha red | jq -r .bead)" = "$(jq -r .id <<<"$b")" ]
  assert_repos_untouched
}

@test "the bead of another repo carries that repo's label" {
  local sha
  sha="$(git -C "$WS/nix-beta" rev-parse HEAD)"
  verify nix-beta "$sha" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-beta)" -eq 1 ]
  local id
  id="$(runner_beads nix-beta | jq -r '.[0].id')"
  [ "$(bd_fixture_show_json "$id" | jq -r '.labels | index("base") != null')" = true ]
  [ "$(bd_fixture_show_json "$id" | jq -r '.labels | index("agent-support") != null')" = false ]
}

@test "a repeated red files no second bead and no second notification" {
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  # the same verdict again (pg-router re-offers the item): nothing runs, nothing is filed
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(notifications)" -eq 1 ]
  # a NEWER red tip is the same story: a comment, not a bead and not a notification
  local sha2 id
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(notifications)" -eq 1 ]
  id="$(runner_beads nix-alpha | jq -r '.[0].id')"
  comments_of "$id" | grep -q "$sha2"
  [ "$(record nix-alpha red | jq -r .lastSha)" = "$sha2" ]
  assert_repos_untouched
}

# ---- green again -----------------------------------------------------------

@test "a later green descendant comments on the runner's own bead and closes it, and notifies nothing" {
  verify nix-alpha "$ALPHA_SHA" 1
  local id sha2
  id="$(runner_beads nix-alpha | jq -r '.[0].id')"
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 0
  [ "$status" -eq 0 ]
  [ "$(jq -r .result "$STATE/verdicts/nix-alpha/$sha2.check.json")" = green ]
  [ "$(bd_fixture_show_json "$id" | jq -r .status)" = closed ]
  comments_of "$id" | grep -q "Green verdict for nix-alpha@$sha2"
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(record nix-alpha red | jq -r .state)" = clear ]
  [ "$(notifications)" -eq 1 ]
  assert_repos_untouched
}

@test "after the recovery a new red is a new transition: a second bead and a second notification" {
  verify nix-alpha "$ALPHA_SHA" 1
  local sha2 sha3
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 0
  sha3="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha3" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 2 ]
  [ "$(runner_beads nix-alpha | jq '[.[] | select(.status == "open")] | length')" -eq 1 ]
  [ "$(notifications)" -eq 2 ]
}

@test "the runner never closes a bead that is not its own" {
  verify nix-alpha "$ALPHA_SHA" 1
  # a bead somebody else filed, which the transition record is made to point at
  local foreign sha2 rec
  foreign="$(bd -C "$TDIR" create "someone else's bead" --type task --labels agent-support --silent)"
  rec="$(record nix-alpha red | jq -c --arg b "$foreign" '.bead = $b')"
  printf '%s\n' "$rec" >"$STATE/surface/nix-alpha.red.json"
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 0
  [ "$status" -eq 0 ]
  [ "$(bd_fixture_show_json "$foreign" | jq -r .status)" = open ]
  [ -z "$(comments_of "$foreign")" ]
  [ "$(record nix-alpha red | jq -r .state)" = clear ]
  # and the runner's own bead was not touched by the pointer swap either
  [ "$(runner_beads nix-alpha | jq -r '.[0].status')" = open ]
}

@test "a green that does not descend from the red tip leaves the bead open" {
  verify nix-alpha "$ALPHA_SHA" 1
  local id unrelated sha2 rec
  id="$(runner_beads nix-alpha | jq -r '.[0].id')"
  # a commit with no ancestry in common with main
  unrelated="$(git -C "$WS/nix-alpha" commit-tree "$(git -C "$WS/nix-alpha" hash-object -t tree /dev/null)" -m unrelated)"
  rec="$(record nix-alpha red | jq -c --arg s "$unrelated" '.lastSha = $s')"
  printf '%s\n' "$rec" >"$STATE/surface/nix-alpha.red.json"
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 0
  [ "$status" -eq 0 ]
  [ "$(bd_fixture_show_json "$id" | jq -r .status)" = open ]
  [ "$(record nix-alpha red | jq -r .state)" = open ]
}

# ---- diverged and the other transitions (the library, as runner A will call it) ----

# lib CODE: runs CODE with the kernel library loaded against the fixture config.
lib() {
  run bash -c 'source "$1/pg-repo-runner.bash" && rr_init_state && rr_load_config && '"$1" _ "$SCRIPTS_DIR"
}

@test "diverged files one deduplicated bead and one notification, and resolving closes it" {
  local before
  before="$(bd_fixture_count)"
  lib 'rr_surface_raise nix-beta diverged '"$ALPHA_SHA"' "ahead 1, behind 1"'
  [ "$status" -eq 0 ]
  lib 'rr_surface_raise nix-beta diverged '"$ALPHA_SHA"' "ahead 1, behind 1"'
  [ "$status" -eq 0 ]
  lib 'rr_surface_raise nix-beta diverged '"$ALPHA_SHA"' "ahead 2, behind 1"'
  [ "$status" -eq 0 ]
  [ "$(bd_fixture_count)" -eq $((before + 1)) ]
  [ "$(bead_count nix-beta)" -eq 1 ]
  local id
  id="$(runner_beads nix-beta | jq -r '.[0].id')"
  [ "$(runner_beads nix-beta | jq -r '.[0].metadata.kind')" = diverged ]
  [ "$(bd_fixture_show_json "$id" | jq -r '.labels | index("base") != null')" = true ]
  [ "$(bd_fixture_show_json "$id" | jq -r '.labels | index("human") == null')" = true ]
  local desc
  desc="$(bd_fixture_show_json "$id" | jq -r '.description')"
  [[ $desc == *'`reconcile-repo` skill'* && $desc == *escalate* && $desc == *'Do NOT push'* ]]
  [ "$(notifications)" -eq 1 ]
  lib 'rr_surface_resolve nix-beta diverged '"$ALPHA_SHA"' "fast-forwarded: no longer diverged"'
  [ "$status" -eq 0 ]
  [ "$(bd_fixture_show_json "$id" | jq -r .status)" = closed ]
  comments_of "$id" | grep -q "no longer diverged"
}

@test "a bead the runner filed before its id was stored is adopted, not duplicated" {
  lib 'rr_surface_raise nix-beta needs-relock '"$ALPHA_SHA"
  [ "$status" -eq 0 ]
  # the crash window: the bead exists, the record never learned its id
  local rec
  rec="$(record nix-beta needs-relock | jq -c '.bead = "" | .notified = true')"
  printf '%s\n' "$rec" >"$STATE/surface/nix-beta.needs-relock.json"
  lib 'rr_surface_flush nix-beta needs-relock'
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-beta)" -eq 1 ]
  [ "$(record nix-beta needs-relock | jq -r .bead)" = "$(runner_beads nix-beta | jq -r '.[0].id')" ]
  [ "$(notifications)" -eq 1 ]
}

@test "a bad kind is refused and files nothing" {
  local before
  before="$(bd_fixture_count)"
  lib 'rr_surface_raise nix-beta explosion '"$ALPHA_SHA"
  [ "$status" -eq 2 ]
  [ "$(bd_fixture_count)" -eq "$before" ]
  [ "$(notifications)" -eq 0 ]
}

# ---- failures stay owed ------------------------------------------------------

@test "an unreachable tracker keeps the bead pending, notifies once, and files nowhere else" {
  local before
  before="$(bd_fixture_count)"
  write_config "$TEST_DIR/no-such-tracker"
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  [ "$(jq -r .result "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = red ]
  [ "$(bd_fixture_count)" -eq "$before" ]
  [ "$(record nix-alpha red | jq -r .bead)" = "" ]
  [ "$(notifications)" -eq 1 ]
  run "${RUNNER[@]}" status
  [[ $output == *bead-pending* ]]
  # the tracker comes back: the next pass files the bead, and notifies nothing again
  write_config "$TDIR"
  local sha2
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(notifications)" -eq 1 ]
  [ "$(record nix-alpha red | jq -r .bead)" != "" ]
}

@test "a repo with no label is never filed label-less" {
  local before sha
  before="$(bd_fixture_count)"
  write_config "$TDIR" none
  sha="$(git -C "$WS/nix-beta" rev-parse HEAD)"
  verify nix-beta "$sha" 1
  [ "$status" -eq 0 ]
  [ "$(bd_fixture_count)" -eq "$before" ]
  [ "$(notifications)" -eq 1 ]
  [ "$(record nix-beta red | jq -r .bead)" = "" ]
}

@test "a failed notification stays owed and is delivered exactly once on a later pass" {
  echo 3 >"$TEST_DIR/notify.exit"
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(notifications)" -eq 0 ]
  [ "$(record nix-alpha red | jq -r .notified)" = false ]
  # RR-8: the exit code is logged, and the pending line no longer names osascript
  grep -q "pg-osx-notify post exited 3" "$STATE/run.log"
  grep -q "the notification is pending (pg-osx-notify failed)" "$STATE/run.log"
  [ -z "$(grep -i osascript "$STATE/run.log")" ]
  echo 0 >"$TEST_DIR/notify.exit"
  lib 'rr_surface_flush_repo nix-alpha'
  [ "$status" -eq 0 ]
  lib 'rr_surface_flush_repo nix-alpha'
  [ "$status" -eq 0 ]
  [ "$(notifications)" -eq 1 ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
}

@test "a close that could not be delivered stays pending and completes on a later pass" {
  verify nix-alpha "$ALPHA_SHA" 1
  local id sha2
  id="$(runner_beads nix-alpha | jq -r '.[0].id')"
  write_config "$TEST_DIR/no-such-tracker"
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 0
  [ "$status" -eq 0 ]
  [ "$(record nix-alpha red | jq -r .state)" = open ]
  [ "$(bd_fixture_show_json "$id" | jq -r .status)" = open ]
  write_config "$TDIR"
  lib 'rr_surface_flush_repo nix-alpha'
  [ "$status" -eq 0 ]
  [ "$(bd_fixture_show_json "$id" | jq -r .status)" = closed ]
  [ "$(record nix-alpha red | jq -r .state)" = clear ]
}

# ---- defaults and the no-edit, no-push guarantee -----------------------------

@test "without a [surface] table nothing is filed, notified or recorded" {
  local before
  before="$(bd_fixture_count)"
  write_config "$TDIR" off
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  [ "$(bd_fixture_count)" -eq "$before" ]
  [ "$(notifications)" -eq 0 ]
  [ ! -e "$STATE/surface" ]
}

@test "surface.notify = false marks the record notified without posting" {
  local cfg
  cfg="$(<"$TEST_DIR/config.toml")"
  printf '%s\n' "${cfg//notify = true/notify = false}" >"$TEST_DIR/config.toml"
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(notifications)" -eq 0 ]
  [ "$(record nix-alpha red | jq -r .notified)" = true ]
}

@test "rr_notify passes title and body as data and always bounds the call with --timeout" {
  lib 'rr_notify "-x \"quoted\" \$(touch '"$TEST_DIR"'/pwned)" ""'
  [ "$status" -eq 0 ]
  [ ! -e "$TEST_DIR/pwned" ]
  [ "$(cat "$TEST_DIR/notify.log")" = '[post][--title][-x "quoted" $(touch '"$TEST_DIR"'/pwned)][--body][][--source][pg-repo-runner][--timeout][5s]' ]
  lib 'rr_notify "" "-y"'
  [ "$status" -eq 0 ]
  [ "$(tail -n1 "$TEST_DIR/notify.log")" = '[post][--title][][--body][-y][--source][pg-repo-runner][--timeout][5s]' ]
  # a failing CLI makes rr_notify non-zero with the exit code logged
  echo 4 >"$TEST_DIR/notify.exit"
  lib 'rr_notify t b'
  [ "$status" -eq 4 ]
}

@test "status lists an open transition and no repo is enabled for push" {
  verify nix-alpha "$ALPHA_SHA" 1
  run "${RUNNER[@]}" status
  [ "$status" -eq 0 ]
  [[ $output == *"open transitions:"* ]]
  [[ $output == *"nix-alpha"*"red"* ]]
  [ "$(tq -o json -f "$TEST_DIR/config.toml" . | jq '[.repos[] | select(.push == true)] | length')" -eq 0 ]
}

@test "the runner contains no code path that pushes, resets, reverts or edits a repo" {
  # git is only ever read (rev-parse, merge-base); no command line in the runner
  # pushes, resets, reverts, checks out, commits, rebases or cleans
  [ -z "$(grep -nE '^\s*(rr_git|git)\b.* (push|reset|revert|checkout|commit|rebase|cherry-pick|stash|clean)( |$)' "$SCRIPTS_DIR/pg-repo-runner.bash" "$SCRIPTS_DIR/pg-repo-runner.sh")" ]
}

# ---- a bead closed outside the runner -------------------------------------------

@test "a newer red after the bead was closed outside the runner files one new bead naming it, and a repeat files nothing" {
  verify nix-alpha "$ALPHA_SHA" 1
  local old sha2 new
  old="$(runner_beads nix-alpha | jq -r '.[0].id')"
  # someone else judges that tip moot and closes the runner's bead
  bd -C "$TDIR" close "$old" --reason "moot" >/dev/null
  [ "$(notifications)" -eq 1 ]
  sha2="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha2" 1
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 2 ]
  new="$(runner_beads nix-alpha | jq -r --arg old "$old" '.[] | select(.id != $old) | .id')"
  [ "$(bd_fixture_show_json "$new" | jq -r .status)" = open ]
  [ "$(bd_fixture_show_json "$new" | jq -r '.labels | index("agent-support") != null')" = true ]
  [ "$(bd_fixture_show_json "$new" | jq -r '.metadata.runner')" = pg-repo-runner ]
  [ "$(bd_fixture_show_json "$new" | jq -r '.metadata.sha')" = "$sha2" ]
  [[ "$(bd_fixture_show_json "$new" | jq -r .description)" == *"Replaces $old"* ]]
  [ "$(notifications)" -eq 2 ]
  [ "$(record nix-alpha red | jq -r .bead)" = "$new" ]
  # the closed bead is neither reopened nor commented on
  [ "$(bd_fixture_show_json "$old" | jq -r .status)" = closed ]
  [ -z "$(comments_of "$old")" ]
  # the same newer red again: nothing
  verify nix-alpha "$sha2" 1
  [ "$status" -eq 0 ]
  lib 'rr_surface_raise nix-alpha red '"$sha2"' "again"'
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 2 ]
  [ "$(notifications)" -eq 2 ]
  [ -z "$(comments_of "$old")" ]
  # an even newer red now goes to the new, open bead as a comment
  local sha3
  sha3="$(commit_in "$WS/nix-alpha")"
  verify nix-alpha "$sha3" 1
  [ "$(bead_count nix-alpha)" -eq 2 ]
  comments_of "$new" | grep -q "$sha3"
  assert_repos_untouched
}

@test "an unreachable tracker during the status read keeps the part owed: the newer red is retried" {
  verify nix-alpha "$ALPHA_SHA" 1
  local old sha2
  old="$(runner_beads nix-alpha | jq -r '.[0].id')"
  bd -C "$TDIR" close "$old" --reason "moot" >/dev/null
  sha2="$(commit_in "$WS/nix-alpha")"
  write_config "$TEST_DIR/no-such-tracker"
  verify nix-alpha "$sha2" 1
  [ "$status" -eq 0 ]
  # nothing filed, nothing notified, and the newer sha is not marked as seen
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(notifications)" -eq 1 ]
  [ "$(record nix-alpha red | jq -r .bead)" = "$old" ]
  [ "$(record nix-alpha red | jq -r .lastSha)" = "$ALPHA_SHA" ]
  # the tracker is back: the same report now replaces the closed bead
  write_config "$TDIR"
  lib 'rr_surface_raise nix-alpha red '"$sha2"' "retry"'
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-alpha)" -eq 2 ]
  [ "$(notifications)" -eq 2 ]
  [ -z "$(comments_of "$old")" ]
}

@test "diverged has no newer-evidence report: a closed bead is left closed and nothing is refiled" {
  lib 'rr_surface_raise nix-beta diverged '"$ALPHA_SHA"' "ahead 1, behind 1"'
  local id
  id="$(runner_beads nix-beta | jq -r '.[0].id')"
  bd -C "$TDIR" close "$id" --reason "handled by hand" >/dev/null
  lib 'rr_surface_raise nix-beta diverged '"$ALPHA_SHA"' "ahead 2, behind 1"'
  [ "$status" -eq 0 ]
  [ "$(bead_count nix-beta)" -eq 1 ]
  [ "$(notifications)" -eq 1 ]
  [ -z "$(comments_of "$id")" ]
}

# ---- timeouts: P3, the load during the run, the re-check ----------------------

# timeout_verify: a check that runs 3s under a 1s cap (a timeout, exit 124).
timeout_verify() {
  echo 3 >"$TEST_DIR/nix.sleep"
  echo 1 >"$TEST_DIR/nix.exit"
  PG_REPO_RUNNER_CHECK_TIMEOUT=1 PG_ROUTER_ITEM_ID="nix-alpha@$ALPHA_SHA" run "${RUNNER[@]}" verify
}

# recheck_verify EXIT: the re-check of the tip: a quick check that ends with EXIT.
recheck_verify() {
  rm -f "$TEST_DIR/nix.sleep"
  echo "$1" >"$TEST_DIR/nix.exit"
  PG_ROUTER_ITEM_ID="nix-alpha@$ALPHA_SHA" run "${RUNNER[@]}" verify
}

bead_priority() { runner_beads nix-alpha | jq -r '.[0].priority'; }

@test "a check that times out files its bead at P3, a named failure still at P1" {
  timeout_verify
  [ "$status" -eq 0 ]
  [ "$(jq -r .timedOut "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = true ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(bead_priority)" = 3 ]
  [ "$(record nix-alpha red | jq -r .priority)" = 3 ]
  rm -rf "$STATE/verdicts" "$STATE/surface"
  local id
  for id in $(runner_beads nix-alpha | jq -r '.[].id'); do bd -C "$TDIR" close "$id" >/dev/null; done
  rm -f "$TEST_DIR/nix.sleep"
  verify nix-alpha "$ALPHA_SHA" 1
  [ "$status" -eq 0 ]
  [ "$(runner_beads nix-alpha | jq -r 'map(select(.status == "open"))[0].priority')" = 1 ]
}

@test "every check verdict records whether the load stayed under max_load for the whole run" {
  # green and under: the start, sample and end readings are all below 11.0
  verify nix-alpha "$ALPHA_SHA" 0
  [ "$status" -eq 0 ]
  [ "$(jq -c '[.loadUnderMax, (.maxLoad == 11)]' "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = '[true,true]' ]
  rm -rf "$STATE/verdicts"
  # the load rises during the run (the shim publishes it through the file seam): green, over
  echo 0.5 >"$TEST_DIR/loadavg"
  echo 50.5 >"$TEST_DIR/nix.load"
  echo 1 >"$TEST_DIR/nix.sleep"
  PG_REPO_RUNNER_LOADAVG_FILE="$TEST_DIR/loadavg" PG_REPO_RUNNER_LOAD_SAMPLE_INTERVAL=0.1 verify nix-alpha "$ALPHA_SHA" 0
  [ "$status" -eq 0 ]
  [ "$(jq -c '[.loadUnderMax, .loadMax]' "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = '[false,50.5]' ]
  # red carries it too
  rm -rf "$STATE/verdicts"
  echo 0.5 >"$TEST_DIR/loadavg"
  PG_REPO_RUNNER_LOADAVG_FILE="$TEST_DIR/loadavg" PG_REPO_RUNNER_LOAD_SAMPLE_INTERVAL=0.1 verify nix-alpha "$ALPHA_SHA" 1
  [ "$(jq -c '[.result, .loadUnderMax]' "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = '["red",false]' ]
}

@test "after a timeout, tips offers the tip again only while the load is under max_load" {
  timeout_verify
  [ "$status" -eq 0 ]
  PG_REPO_RUNNER_LOADAVG=50 run --separate-stderr "${RUNNER[@]}" tips --repo nix-alpha
  [ -z "$output" ]
  PG_REPO_RUNNER_LOADAVG=0.5 run --separate-stderr "${RUNNER[@]}" tips --repo nix-alpha
  [[ $output == *"nix-alpha@$ALPHA_SHA"* ]]
}

@test "re-check green closes the P3 bead" {
  timeout_verify
  local id
  id="$(runner_beads nix-alpha | jq -r '.[0].id')"
  recheck_verify 0
  [ "$status" -eq 0 ]
  [ "$(jq -r '[.result, .recheck] | @csv' "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = '"green",true' ]
  [ "$(bd_fixture_show_json "$id" | jq -r .status)" = closed ]
  comments_of "$id" | grep -q "re-check"
  [ "$(record nix-alpha red | jq -r .state)" = clear ]
}

@test "re-check failure raises the bead to P1" {
  timeout_verify
  local id
  id="$(runner_beads nix-alpha | jq -r '.[0].id')"
  recheck_verify 1
  [ "$status" -eq 0 ]
  [ "$(jq -r '.timedOut // false' "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = false ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  [ "$(bd_fixture_show_json "$id" | jq -r .priority)" = 1 ]
  [ "$(record nix-alpha red | jq -r .priority)" = 1 ]
  comments_of "$id" | grep -q "Raised from P3 to P1"
}

@test "a second timeout leaves the bead at P3 and is final" {
  timeout_verify
  [ "$status" -eq 0 ]
  timeout_verify
  [ "$status" -eq 0 ]
  [ "$(jq -r .recheck "$STATE/verdicts/nix-alpha/$ALPHA_SHA.check.json")" = true ]
  [ "$(bead_priority)" = 3 ]
  [ "$(bead_count nix-alpha)" -eq 1 ]
  # no third offer
  PG_REPO_RUNNER_LOADAVG=0.5 run --separate-stderr "${RUNNER[@]}" tips --repo nix-alpha
  [ -z "$output" ]
}
