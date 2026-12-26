#!/usr/bin/env bats
# bats file_tags=type:integration
# Real-bd guards for the land bead: the plan stage's single-item command
# (`create-child <item> --kind land --stage implement --blocked-by <item>`) used
# to be refused by bd (parent-child AND blocks on one pair), and no verb gave a
# land bead its worktree. Runs the real pg-wi-flow CLI against a REAL throwaway
# embedded-Dolt `bd` database (same pattern as test-pg-wi-flow-defects-real-bd.bats);
# never the shared remote server. Skips when `bd` is not on PATH.
bats_require_minimum_version 1.5.0

bats_require_minimum_version 1.5.0

setup() {
  if ! command -v bd >/dev/null 2>&1; then
    skip "bd not on PATH; real-bd land-bead tests need it"
  fi
  local gfh_lib="${GFH_LIB:-}"
  if [[ -z $gfh_lib ]]; then
    echo "GFH_LIB is not set: commit via the run-unit-tests hook, run under the workspace .envrc (direnv, or direnv exec <workspace-root> ...), or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091 # harness path is runtime-provided
  source "$gfh_lib"
  gfh_save_env SCRIPTS_DIR SCRIPT_UNDER_TEST TEST_SUPPORT GFH_LIB
  gfh_setup "pg-wi-flow-land-bead-real-bd"
  gfh_restore_env

  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)"
  fi
  SCRIPT="${SCRIPT_UNDER_TEST:-bash $SCRIPTS_DIR/pg-wi-flow.sh}"

  export BEADS_DOLT_AUTO_START=0 BD_NON_INTERACTIVE=1
  XDG_CONFIG_HOME="$GFH_WORK/xdg"
  mkdir -p "$XDG_CONFIG_HOME"
  export XDG_CONFIG_HOME
  cd "$GFH_REPO" || exit 1
  if ! bd init --non-interactive --prefix df -q >"$GFH_WORK/init.log" 2>&1; then
    cat "$GFH_WORK/init.log" >&2
    skip "bd init could not create a throwaway embedded database"
  fi
  [[ "$(jq -r '.dolt_mode // empty' .beads/metadata.json)" == embedded ]] ||
    skip "throwaway bd database is not embedded; refusing to run"

  unset PG_WI_FLOW_IDENT
}

teardown() {
  if declare -F gfh_teardown >/dev/null; then
    gfh_teardown
  fi
  return 0
}

bd_item() {
  jq -c '(if type=="object" and has("data") then .data else . end) | if type=="array" then .[0] else . end'
}

make_item() {
  bd create "$1" -t task --json | bd_item | jq -r '.id'
}

show_json() {
  bd show "$1" --json | bd_item
}

two_stage_config() {
  mkdir -p "$GFH_REPO/.claude/wi-flow"
  printf '%s\n' '{"workflows":{"flow":{"primary":true,"stages":{"plan":{"order":1,"entry":true},"implement":{"order":2,"closes":true}}}}}' \
    >"$GFH_REPO/.claude/wi-flow/config.json"
}

# is_ready ID -- 0 when bd lists ID as ready.
is_ready() {
  bd ready --json --limit 0 | jq -e --arg id "$1" \
    '(if type=="object" and has("data") then .data else . end) | map(.id) | index($id) != null' >/dev/null
}

W="aaaaaaaa-bbbb-worker"

# plan_stage_land ITEM -- the exact command stages/plan.md tells the worker to run.
plan_stage_land() {
  PG_WI_FLOW_IDENT="$W" run --separate-stderr $SCRIPT create-child "$1" --title "land slug" --kind land --stage implement --blocked-by "$1"
}

@test "the plan-stage land command succeeds on real bd and the item stays a claimable leaf" {
  two_stage_config
  local item land
  item="$(make_item "single item")"
  PG_WI_FLOW_IDENT="$W" run --separate-stderr $SCRIPT advance "$item" --to implement
  [ "$status" -eq 0 ]
  plan_stage_land "$item"
  [ "$status" -eq 0 ] || {
    echo "create-child failed: $stderr" >&2
    return 1
  }
  land="${output%% *}"
  [ "$(show_json "$item" | jq -r '.labels | index("container") // "none"')" = none ]
  [ "$(bd children "$item" --json | jq 'length')" -eq 0 ]
  [ "$(show_json "$land" | jq -r '.labels | index("kind:land") != null')" = true ]
  [ "$(show_json "$land" | jq -r '.labels | index("stage:implement") != null')" = true ]
  # the item is still claimable at implement
  PG_WI_FLOW_IDENT="aaaaaaaa-main-dispatcher" run --separate-stderr $SCRIPT next --stage implement
  [ "$status" -eq 0 ] || {
    echo "next failed: $stderr" >&2
    return 1
  }
  [[ $output == *"$item"* ]]
}

@test "the land bead is not ready while the item is open and is ready once it closes on real bd" {
  two_stage_config
  local item land
  item="$(make_item "single item")"
  plan_stage_land "$item"
  [ "$status" -eq 0 ] || {
    echo "create-child failed: $stderr" >&2
    return 1
  }
  land="${output%% *}"
  if is_ready ""; then return 1; fi
  is_ready "$item"
  bd close "$item" --reason "done" >/dev/null
  is_ready "$land"
}

@test "the sibling land bead takes the item's own parent on real bd" {
  two_stage_config
  local epic item land
  epic="$(make_item "epic")"
  item="$(bd create "child item" -t task --parent "$epic" --json | bd_item | jq -r '.id')"
  plan_stage_land "$item"
  [ "$status" -eq 0 ] || {
    echo "create-child failed: $stderr" >&2
    return 1
  }
  land="${output%% *}"
  [ "$(show_json "$land" | jq -r '.parent // ""')" = "$epic" ]
}

@test "the land bead's WI_WORKTREE equals the single item's stamped worktree on real bd" {
  two_stage_config
  local item land
  item="$(make_item "single item")"
  PG_WI_FLOW_IDENT="$W" run --separate-stderr $SCRIPT annotate "$item" --worktree /tmp/wt-single
  [ "$status" -eq 0 ] || {
    echo "annotate failed: $stderr" >&2
    return 1
  }
  [ "$(show_json "$item" | jq -r '.metadata.wi_worktree')" = /tmp/wt-single ]
  plan_stage_land "$item"
  [ "$status" -eq 0 ]
  land="${output%% *}"
  [ "$(show_json "$land" | jq -r '.metadata.wi_worktree')" = /tmp/wt-single ]
  bd close "$item" --reason "done" >/dev/null
  PG_WI_FLOW_IDENT="aaaaaaaa-main-dispatcher" run --separate-stderr $SCRIPT next --id "$land"
  [ "$status" -eq 0 ]
  PG_WI_FLOW_IDENT="$W" run --separate-stderr $SCRIPT claim "$land"
  [ "$status" -eq 0 ] || {
    echo "claim failed: $stderr" >&2
    return 1
  }
  [[ $output == *"WI_WORKTREE=/tmp/wt-single"* ]]
}

@test "the decompose form still creates a child of the container, with the blockers' shared worktree, on real bd" {
  two_stage_config
  local parent c1 c2 land
  parent="$(make_item "container")"
  c1="$(PG_WI_FLOW_IDENT="$W" $SCRIPT create-child "$parent" --title "part 1" | cut -d' ' -f1)"
  c2="$(PG_WI_FLOW_IDENT="$W" $SCRIPT create-child "$parent" --title "part 2" | cut -d' ' -f1)"
  PG_WI_FLOW_IDENT="$W" $SCRIPT annotate "$c1" --worktree /tmp/wt-shared
  PG_WI_FLOW_IDENT="$W" $SCRIPT annotate "$c2" --worktree /tmp/wt-shared
  PG_WI_FLOW_IDENT="$W" run --separate-stderr $SCRIPT create-child "$parent" --title "land all" --kind land --stage implement --blocked-by "$c1" --blocked-by "$c2"
  [ "$status" -eq 0 ] || {
    echo "create-child failed: $stderr" >&2
    return 1
  }
  land="${output%% *}"
  [ "$(show_json "$land" | jq -r '.parent')" = "$parent" ]
  [ "$(show_json "$parent" | jq -r '.labels | index("container") != null')" = true ]
  [ "$(show_json "$land" | jq -r '.metadata.wi_worktree')" = /tmp/wt-shared ]
  if is_ready ""; then return 1; fi
}

@test "a land bead whose blockers carry different worktrees gets none on real bd" {
  two_stage_config
  local parent c1 c2 land
  parent="$(make_item "container")"
  c1="$(PG_WI_FLOW_IDENT="$W" $SCRIPT create-child "$parent" --title "part 1" | cut -d' ' -f1)"
  c2="$(PG_WI_FLOW_IDENT="$W" $SCRIPT create-child "$parent" --title "part 2" | cut -d' ' -f1)"
  PG_WI_FLOW_IDENT="$W" $SCRIPT annotate "$c1" --worktree /tmp/wt-a
  PG_WI_FLOW_IDENT="$W" $SCRIPT annotate "$c2" --worktree /tmp/wt-b
  PG_WI_FLOW_IDENT="$W" run --separate-stderr $SCRIPT create-child "$parent" --title "land all" --kind land --stage implement --blocked-by "$c1" --blocked-by "$c2"
  [ "$status" -eq 0 ]
  land="${output%% *}"
  [ "$(show_json "$land" | jq -r '.metadata.wi_worktree // ""')" = "" ]
}
