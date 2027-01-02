#!/usr/bin/env bats
# bats file_tags=type:integration
# Real-bd tests for which beads the queue offers: a no-drain bead is never
# offered to a drain queue but the attended queue still shows it when it
# carries human, and a template bead is never reserved. Runs the real
# pg-wi-flow CLI against a REAL throwaway embedded-Dolt `bd` database created
# by `bd init` inside the hermetic git-fixture-harness repo (same pattern as
# test-pg-wi-flow-containers-real-bd.bats) -- never the shared remote server,
# never a dolt sql-server. Skips when `bd` is not on PATH.
bats_require_minimum_version 1.5.0

setup() {
  if ! command -v bd >/dev/null 2>&1; then
    skip "bd not on PATH; real-bd queue-filter tests need it"
  fi
  local gfh_lib="${GFH_LIB:-}"
  if [[ -z $gfh_lib ]]; then
    echo "GFH_LIB is not set: commit via the run-unit-tests hook, run under the workspace .envrc (direnv, or direnv exec <workspace-root> ...), or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091 # harness path is runtime-provided
  source "$gfh_lib"
  gfh_save_env SCRIPTS_DIR SCRIPT_UNDER_TEST TEST_SUPPORT GFH_LIB PG_WI_FLOW_DATA_UNDER_TEST
  gfh_setup "pg-wi-flow-queue-filters-real-bd"
  gfh_restore_env

  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)"
  fi
  SCRIPT="${SCRIPT_UNDER_TEST:-bash $SCRIPTS_DIR/pg-wi-flow.sh}"
  DATA="${PG_WI_FLOW_DATA_UNDER_TEST:-$(cd "$(dirname "$BATS_TEST_FILENAME")/../../data" && pwd)}"

  export BEADS_DOLT_AUTO_START=0 BD_NON_INTERACTIVE=1
  XDG_CONFIG_HOME="$GFH_WORK/xdg"
  mkdir -p "$XDG_CONFIG_HOME"
  export XDG_CONFIG_HOME
  cd "$GFH_REPO" || exit 1
  if ! bd init --non-interactive --prefix qf -q >"$GFH_WORK/init.log" 2>&1; then
    cat "$GFH_WORK/init.log" >&2
    skip "bd init could not create a throwaway embedded database"
  fi
  [[ "$(jq -r '.dolt_mode // empty' .beads/metadata.json)" == embedded ]] ||
    skip "throwaway bd database is not embedded; refusing to run"

  mkdir -p .claude/wi-flow
  jq -n --arg data "$DATA" '{
    workflows: { main: { primary: true, stages: {
      groom: { order: 1, entry: true, instructions: "stages/groom.md" },
      implement: { order: 2, instructions: "stages/implement.md" },
      learn: { order: 3, instructions: "stages/learn.md", closes: true }
    } } },
    paths: { defaults: $data, repo_local: ".claude/wi-flow" }
  }' >.claude/wi-flow/config.json

  export PG_WI_FLOW_IDENT="aaaaaaaa-main-dispatcher"
}

teardown() {
  if declare -F gfh_teardown >/dev/null; then
    gfh_teardown
  fi
  return 0
}

bd_data() {
  jq -c 'if type=="object" and has("data") then .data else . end'
}

# make TYPE TITLE [BD_CREATE_ARGS...] -- prints the new id.
make() {
  local type="$1" title="$2"
  shift 2
  bd create "$title" -t "$type" --no-inherit-labels "$@" --json | bd_data | jq -r 'if type=="array" then .[0].id else .id end'
}

wi() {
  run --separate-stderr $SCRIPT "$@"
  [ "$status" -eq 0 ] || {
    echo "pg-wi-flow $* failed: $stderr" >&2
    return 1
  }
}

# count_in_progress -- how many beads are currently claimed.
count_in_progress() {
  bd list --status in_progress --limit 0 --json | bd_data | jq 'length'
}

# --- no-drain ----------------------------------------------------------------

@test "next never reserves a no-drain bead; the next ready bead is offered instead" {
  local nd other
  nd="$(make task "person said hands off" -p 0 --labels no-drain)"
  other="$(make task "ordinary work" -p 3)"

  wi next
  [ "$output" = "$other groom main" ]
  [ "$(bd show "$nd" --json | bd_data | jq -r 'if type=="array" then .[0].status else .status end')" = open ]
}

@test "next answers none when the only ready bead is no-drain, and --id does not claim it" {
  local nd
  nd="$(make task "person said hands off" -p 0 --labels no-drain)"

  wi next
  [ "$output" = none ]
  wi next --id "$nd"
  [ "$output" = none ]
  [ "$(count_in_progress)" = 0 ]
}

@test "list omits a no-drain bead; list --attended still shows one that carries human" {
  local nd
  nd="$(make task "no-drain and human" -p 1 --labels no-drain,human)"
  make task "ordinary work" -p 3 >/dev/null

  wi list
  [[ $output != *"$nd"* ]]
  wi list --attended
  [[ $output == *"$nd"* ]]
}

# --- template beads ----------------------------------------------------------

cook_template() {
  cat >"$GFH_WORK/mol-x.formula.json" <<'F'
{"formula":"mol-x","version":1,"type":"workflow","description":"d","steps":[{"id":"s1","title":"Step one"}]}
F
  bd cook "$GFH_WORK/mol-x.formula.json" --persist >/dev/null
}

@test "bd ready itself offers the cooked template (why the CLI filters it)" {
  cook_template
  bd ready --limit 0 --json | bd_data | jq -e 'any(.[]; .is_template == true)' >/dev/null
}

@test "next never claims a template bead and leaves nothing claimed but the real one" {
  local other
  cook_template
  other="$(make task "ordinary work" -p 4)"

  wi next
  [ "$output" = "$other groom main" ]
  [ "$(count_in_progress)" = 1 ]
  bd list --status in_progress --limit 0 --json | bd_data | jq -e --arg id "$other" 'map(.id) == [$id]' >/dev/null
}

@test "next answers none when only template beads are ready, and claims nothing" {
  cook_template
  wi next
  [ "$output" = none ]
  [ "$(count_in_progress)" = 0 ]
}

@test "list never shows a template bead" {
  cook_template
  make task "ordinary work" -p 4 >/dev/null
  wi list
  [[ $output != *"mol-x"* ]]
}
