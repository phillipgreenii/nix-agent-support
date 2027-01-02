#!/usr/bin/env bats
# bats file_tags=type:integration
# Real-bd tests for how pg-wi-flow recognises and works a container: an epic
# that predates the CLI carries no `container` label, and is a container
# because it HAS CHILDREN (design, "Containers" and "Coexistence with existing
# beads (G-7)"). Runs the real pg-wi-flow CLI against a REAL throwaway
# embedded-Dolt `bd` database created by `bd init` inside the hermetic
# git-fixture-harness repo (same pattern as
# test-pg-wi-flow-defects-real-bd.bats) -- never the shared remote server,
# never a dolt sql-server. Skips when `bd` is not on PATH.
bats_require_minimum_version 1.5.0

setup() {
  if ! command -v bd >/dev/null 2>&1; then
    skip "bd not on PATH; real-bd container tests need it"
  fi
  local gfh_lib="${GFH_LIB:-}"
  if [[ -z $gfh_lib ]]; then
    echo "GFH_LIB is not set: commit via the run-unit-tests hook, run under the workspace .envrc (direnv, or direnv exec <workspace-root> ...), or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091 # harness path is runtime-provided
  source "$gfh_lib"
  gfh_save_env SCRIPTS_DIR SCRIPT_UNDER_TEST TEST_SUPPORT GFH_LIB PG_WI_FLOW_DATA_UNDER_TEST
  gfh_setup "pg-wi-flow-containers-real-bd"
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
  if ! bd init --non-interactive --prefix ct -q >"$GFH_WORK/init.log" 2>&1; then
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
    exclude_labels: ["held"],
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

bd_item() {
  jq -c '(if type=="object" and has("data") then .data else . end) | if type=="array" then .[0] else . end'
}

# make TYPE TITLE [BD_CREATE_ARGS...] -- prints the new id. --no-inherit-labels
# keeps a child's labels to exactly what the test gives it.
make() {
  local type="$1" title="$2"
  shift 2
  bd create "$title" -t "$type" --no-inherit-labels "$@" --json | bd_item | jq -r '.id'
}

labels_of() {
  bd show "$1" --json | bd_item | jq -r '(.labels // []) | sort | join(",")'
}

wi() {
  run --separate-stderr $SCRIPT "$@"
  [ "$status" -eq 0 ] || {
    echo "pg-wi-flow $* failed: $stderr" >&2
    return 1
  }
}

fact() {
  sed -n "s/^$1=//p" <<<"$output"
}

# --- an epic with open children is descended into ---------------------------

@test "an unlabeled epic with a ready child: next reserves the child, not the epic, and relabels nothing" {
  local epic child
  epic="$(make epic "legacy epic" -p 0)"
  child="$(make task "the work" -p 3 --parent "$epic")"

  wi next
  [ "$output" = "$child groom main" ]
  [ "$(labels_of "$epic")" = "" ]
  [ "$(bd show "$epic" --json | bd_item | jq -r .status)" = open ]
}

@test "an unlabeled epic's rank carries its child ahead of a better-ranked leaf elsewhere" {
  local epic child
  epic="$(make epic "legacy epic" -p 0)"
  child="$(make task "the work" -p 3 --parent "$epic")"
  make task "unrelated leaf" -p 1 >/dev/null

  wi next
  [ "$output" = "$child groom main" ]
}

@test "a task with children is a container as well, not only an epic" {
  local parent child
  parent="$(make task "split task" -p 0)"
  child="$(make task "its part" -p 3 --parent "$parent")"

  wi next
  [ "$output" = "$child groom main" ]
}

@test "explain and context classify an unlabeled epic with children as a container" {
  local epic
  epic="$(make epic "legacy epic")"
  make task "the work" --parent "$epic" >/dev/null

  wi explain "$epic"
  [ "$(fact WI_TYPE)" = epic ]
  [ "$(fact WI_CLASS)" = container ]
  wi context "$epic"
  [ "$(fact WI_CLASS)" = container ]
  [ "$(labels_of "$epic")" = "" ]
}

@test "list keeps containers but marks them, with their open-child count" {
  local epic child leaf
  epic="$(make epic "legacy epic")"
  child="$(make task "the work" --parent "$epic")"
  leaf="$(make task "a leaf")"

  wi list
  [ "$(jq -r --arg i "$epic" '.[] | select(.id == $i) | "\(.wi_class) \(.wi_open_children) \(.wi_waiting)"' <<<"$output")" = "container 1 false" ]
  [ "$(jq -r --arg i "$child" '.[] | select(.id == $i) | "\(.wi_class) \(.wi_open_children)"' <<<"$output")" = "stage null" ]
  [ "$(jq -r --arg i "$leaf" '.[] | select(.id == $i) | .wi_class' <<<"$output")" = stage ]
}

# --- an epic whose open children are all unready is skipped -----------------

@test "an epic whose open children are blocked, excluded or held by a person is skipped; the next leaf is reserved" {
  local epic blocked blocker leaf
  epic="$(make epic "waiting epic" -p 0)"
  make task "done part" --parent "$epic" >/dev/null
  bd close "$(bd children "$epic" --json | bd_item | jq -r .id)" --reason finished >/dev/null
  blocker="$(make task "elsewhere" -p 4)"
  blocked="$(make task "blocked part" --parent "$epic")"
  bd dep add "$blocked" "$blocker" >/dev/null
  make task "excluded part" --parent "$epic" --labels held >/dev/null
  make task "operator part" --parent "$epic" --labels human >/dev/null
  leaf="$(make task "a leaf" -p 1)"

  wi list
  [ "$(jq -r --arg i "$epic" '.[] | select(.id == $i) | "\(.wi_class) \(.wi_open_children) \(.wi_waiting)"' <<<"$output")" = "container 3 true" ]
  wi next --id "$epic"
  [ "$output" = none ]
  wi next
  [ "$output" = "$leaf groom main" ]
  [ "$(labels_of "$epic")" = "" ]
}

@test "a nested epic with nothing ready does not end the descent of its parent" {
  local outer inner held leaf
  outer="$(make epic "program" -p 0)"
  inner="$(make epic "stuck phase" -p 0 --parent "$outer")"
  held="$(make task "held part" --parent "$inner" --labels held)"
  leaf="$(make task "other part" -p 3 --parent "$outer")"
  [ -n "$held" ]

  wi next --id "$outer"
  [ "$output" = "$leaf groom main" ]
}

# --- an epic whose children are all closed goes to the closing stage --------

@test "a finished epic is reserved at the closing stage, and its prompt says to verify the acceptance criteria" {
  local epic child
  epic="$(make epic "finished epic" --acceptance "the widget answers on port 80")"
  child="$(make task "the work" --parent "$epic")"
  bd close "$child" --reason finished >/dev/null

  wi next
  [ "$output" = "$epic learn main" ]
  PG_WI_FLOW_IDENT="aaaaaaaa-bbbb-worker" wi claim "$epic"
  [[ "$output" == *"WI_CLASS=container"* ]]
  [[ "$output" == *"Check every acceptance criterion"* ]]
  [[ "$output" == *"acceptance: the widget answers on port 80"* ]]
}

@test "a finished epic that is released is offered at the closing stage again, not at the entry stage" {
  local epic child
  epic="$(make epic "finished epic")"
  child="$(make task "the work" --parent "$epic")"
  bd close "$child" --reason finished >/dev/null

  wi next
  [ "$output" = "$epic learn main" ]
  wi release "$epic"
  wi next
  [ "$output" = "$epic learn main" ]
}

@test "a gap found at the closing stage becomes a child, and the epic returns to the closing stage once it is closed" {
  local epic child gap
  epic="$(make epic "finished epic")"
  child="$(make task "the work" --parent "$epic")"
  bd close "$child" --reason finished >/dev/null
  wi next
  wi create-child "$epic" --title "unmet criterion"
  gap="${output%% *}"
  wi release "$epic"

  wi next
  [ "$output" = "$gap groom main" ]
  wi close "$gap" --reason finished
  wi next
  [ "$output" = "$epic learn main" ]
}

@test "a stage-restricted next does not take a finished epic to a closing stage it was not asked for" {
  local epic child
  epic="$(make epic "finished epic")"
  child="$(make task "the work" --parent "$epic")"
  bd close "$child" --reason finished >/dev/null

  wi next --stage groom
  [ "$output" = none ]
  [ "$(labels_of "$epic")" = "" ]
}

@test "next --id does not reserve a finished epic that is not ready itself" {
  local epic child
  epic="$(make epic "excluded finished epic" --labels held)"
  child="$(make task "the work" --parent "$epic")"
  bd close "$child" --reason finished >/dev/null

  wi next --id "$epic"
  [ "$output" = none ]
  [ "$(labels_of "$epic")" = held ]
}

# --- an epic without children -----------------------------------------------

@test "an epic without children is undecomposed work: reserved as an ordinary item at the entry stage" {
  local epic
  epic="$(make epic "never decomposed")"

  wi explain "$epic"
  [ "$(fact WI_CLASS)" = stage ]
  wi next
  [ "$output" = "$epic groom main" ]
}

@test "a docket epic without children belongs to plan-decompose: skipped, and worked once it has a child" {
  local docket packet
  docket="$(make epic "docket" --labels docket)"

  wi next
  [ "$output" = none ]
  wi next --id "$docket"
  [ "$output" = none ]

  packet="$(make task "packet" --parent "$docket")"
  wi next
  [ "$output" = "$packet groom main" ]
  wi close "$packet" --reason finished
  wi next
  [ "$output" = "$docket learn main" ]
}

# --- a human epic stays an attention item -----------------------------------

@test "a human epic with children is offered to the attended queue itself, and never to the unattended one" {
  local epic child
  epic="$(make epic "waits for the operator" --labels human)"
  child="$(make task "the work" --parent "$epic")"

  wi explain "$epic"
  [ "$(fact WI_CLASS)" = legacy-human ]
  wi next --id "$epic"
  [ "$output" = none ]
  wi next --attended
  [ "$output" = "$epic groom main" ]
  wi release "$epic"
  wi next
  [ "$output" = "$child groom main" ]
}

# --- a phase-trigger task is routed to plan-decompose ----------------------

@test "a phase-trigger task is classed phase-trigger by explain, context and list, and next still reserves it" {
  local trig
  trig="$(make task "Run phase-decompose" -p 1 --labels phase-trigger)"

  wi explain "$trig"
  [ "$(fact WI_CLASS)" = phase-trigger ]
  wi context "$trig"
  [ "$(fact WI_CLASS)" = phase-trigger ]
  wi list
  [ "$(jq -r --arg id "$trig" '.[] | select(.id == $id) | .wi_class' <<<"$output")" = phase-trigger ]
  wi next
  [ "$output" = "$trig groom main" ]
}

@test "an ordinary task stays class stage next to a phase-trigger task" {
  local other
  make task "Run phase-decompose" -p 1 --labels phase-trigger >/dev/null
  other="$(make task "ordinary" -p 3)"
  wi explain "$other"
  [ "$(fact WI_CLASS)" = stage ]
}
