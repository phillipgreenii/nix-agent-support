#!/usr/bin/env bats
# bats file_tags=type:unit
# Unit tests for pg-wi-flow's core CLI logic (tc-9ddu3.1.1): `next`'s
# container descent across all four documented cases (leaf / container /
# no-open-children / none-ready -- this packet's own mandated Validation
# bullet, quoted verbatim from ## Phase-1 build plan row 1's Verification
# column), and the query/list/next/claim/release subcommands end-to-end.
# `bd` is a mock script on PATH (mocks live OUTSIDE any git working tree
# per the framework's testing convention) that records every invocation to
# MOCK_BD_LOG and serves canned JSON from fixture files -- never the real
# remote Dolt server.
bats_require_minimum_version 1.5.0

setup() {
  if [[ -z ${SCRIPTS_DIR:-} ]]; then
    SCRIPTS_DIR="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)"
  fi
  if [[ -n ${LIB_PATH:-} ]]; then
    local IFS=':'
    local -a libs
    read -ra libs <<<"$LIB_PATH"
    local lib
    for lib in "${libs[@]}"; do
      # shellcheck disable=SC1090 # nix-provided composed lib paths
      source "$lib"
    done
  fi
  # shellcheck disable=SC1091 # sibling file, resolved at source time
  source "$SCRIPTS_DIR/pg-wi-flow.bash"

  MOCK_BIN="$(mktemp -d)"
  MOCK_BD_LOG="$(mktemp)"
  MOCK_BD_SHOW_DIR="$(mktemp -d)"
  MOCK_BD_CHILDREN_DIR="$(mktemp -d)"
  MOCK_BD_READY_DIR="$(mktemp -d)"
  MOCK_BD_READY_PARENT_DIR="$(mktemp -d)"
  export MOCK_BD_LOG MOCK_BD_SHOW_DIR MOCK_BD_CHILDREN_DIR MOCK_BD_READY_DIR MOCK_BD_READY_PARENT_DIR
  cat >"$MOCK_BIN/bd" <<MOCKBD
#!$BASH
echo "\$*" >>"\$MOCK_BD_LOG"
case "\$1" in
show)
  id="\$2"
  file="\$MOCK_BD_SHOW_DIR/\$id.json"
  if [[ -f \$file ]]; then
    printf '{"data":[%s]}\\n' "\$(cat "\$file")"
    exit 0
  fi
  echo "mock bd show: no fixture for \$id" >&2
  exit 1
  ;;
children)
  id="\$2"
  file="\$MOCK_BD_CHILDREN_DIR/\$id.json"
  if [[ -f \$file ]]; then
    printf '{"data":%s}\\n' "\$(cat "\$file")"
    exit 0
  fi
  printf '{"data":[]}\\n'
  ;;
ready)
  parent=""
  args=("\$@")
  for ((i = 0; i < \${#args[@]}; i++)); do
    if [[ "\${args[\$i]}" == "--parent" ]]; then
      parent="\${args[\$((i + 1))]}"
    fi
  done
  if [[ -n \$parent ]]; then
    file="\$MOCK_BD_READY_PARENT_DIR/\$parent.json"
  else
    file="\$MOCK_BD_READY_DIR/default.json"
  fi
  if [[ -f \$file ]]; then
    printf '{"data":%s}\\n' "\$(cat "\$file")"
  else
    printf '{"data":[]}\\n'
  fi
  ;;
update)
  id="\$2"
  case " \$* " in
  *" --claim "*)
    for failing in \${MOCK_BD_CLAIM_FAIL_IDS:-}; do
      if [[ \$id == "\$failing" ]]; then
        echo "mock bd update: --claim refused for \$id" >&2
        exit 1
      fi
    done
    ;;
  esac
  for failing in \${MOCK_BD_UPDATE_FAIL_IDS:-}; do
    if [[ \$id == "\$failing" ]]; then
      echo "mock bd update: refused for \$id" >&2
      exit 1
    fi
  done
  echo '{"data":[{}]}'
  ;;
list)
  if [[ -n \${MOCK_BD_LIST_FAIL:-} ]]; then
    echo "mock bd list: forced failure" >&2
    exit 1
  fi
  file="\${MOCK_BD_LIST_FILE:-}"
  if [[ -n \$file && -f \$file ]]; then
    cat "\$file"
  else
    printf '{"data":[]}\\n'
  fi
  ;;
dep)
  printf '{"data":[]}\\n'
  ;;
*)
  echo "mock bd: unhandled subcommand: \$1" >&2
  exit 1
  ;;
esac
MOCKBD
  chmod +x "$MOCK_BIN/bd"
  export PATH="$MOCK_BIN:$PATH"
  unset PG_WI_FLOW_IDENT
  export PGWF_EXPLICIT_ACTOR="test-actor"

  # Isolation: keep config resolution off the real machine/repo (test
  # isolation rules -- override HOME, and run from a directory that is not
  # inside any git work tree so pgwf_config_repo_path's fallback path is
  # deterministic instead of picking up this checkout's own .claude/).
  TEST_DIR="$(mktemp -d)"
  HOME="$TEST_DIR/home"
  XDG_CONFIG_HOME="$TEST_DIR/xdg"
  mkdir -p "$HOME" "$XDG_CONFIG_HOME"
  export HOME XDG_CONFIG_HOME
  PGWF_TEST_CWD="$TEST_DIR/work"
  mkdir -p "$PGWF_TEST_CWD"
  cd "$PGWF_TEST_CWD" || exit 1
}

teardown() {
  rm -rf "$MOCK_BIN" "$MOCK_BD_LOG" "$MOCK_BD_SHOW_DIR" "$MOCK_BD_CHILDREN_DIR" \
    "$MOCK_BD_READY_DIR" "$MOCK_BD_READY_PARENT_DIR" "$TEST_DIR"
}

show_fixture() {
  local id="$1" json="$2"
  printf '%s' "$json" >"$MOCK_BD_SHOW_DIR/$id.json"
}

# --- container descent: all four documented cases ---

@test "next resolve target case 1: a leaf resolves to itself" {
  show_fixture tc-leaf '{"id":"tc-leaf","labels":[]}'
  run pgwf_next_resolve_target '{}' tc-leaf
  [ "$status" -eq 0 ]
  [ "$output" = "tc-leaf" ]
}

@test "next resolve target case 3: a childless container advances to its closing stage, then dispatches itself" {
  show_fixture tc-container '{"id":"tc-container","labels":["container","stage:groom"],"metadata":{}}'
  printf '[]' >"$MOCK_BD_CHILDREN_DIR/tc-container.json"
  config='{"workflows":{"homelab":{"primary":true,"stages":{"groom":{"order":1,"entry":true},"learn":{"order":2,"closes":true}}}}}'
  run pgwf_next_resolve_target "$config" tc-container
  [ "$status" -eq 0 ]
  [ "$output" = "tc-container" ]
  line="$(grep '^update tc-container' "$MOCK_BD_LOG")"
  [[ "$line" == *"--remove-label stage:groom"* ]]
  [[ "$line" == *"--add-label stage:learn"* ]]
}

@test "next resolve target case 2: a container with a ready descendant descends to it (recursively)" {
  show_fixture tc-container '{"id":"tc-container","labels":["container"],"metadata":{}}'
  show_fixture tc-leaf '{"id":"tc-leaf","labels":[]}'
  printf '[{"id":"tc-child","status":"open"}]' >"$MOCK_BD_CHILDREN_DIR/tc-container.json"
  printf '[{"id":"tc-leaf"}]' >"$MOCK_BD_READY_PARENT_DIR/tc-container.json"
  run pgwf_next_resolve_target '{}' tc-container
  [ "$status" -eq 0 ]
  [ "$output" = "tc-leaf" ]
}

@test "next resolve target case 2 recurses when the ready descendant is itself a (childless) container" {
  show_fixture tc-outer '{"id":"tc-outer","labels":["container"],"metadata":{}}'
  show_fixture tc-inner '{"id":"tc-inner","labels":["container","stage:groom"],"metadata":{}}'
  printf '[{"id":"tc-inner-child","status":"open"}]' >"$MOCK_BD_CHILDREN_DIR/tc-outer.json"
  printf '[{"id":"tc-inner"}]' >"$MOCK_BD_READY_PARENT_DIR/tc-outer.json"
  printf '[]' >"$MOCK_BD_CHILDREN_DIR/tc-inner.json"
  config='{"workflows":{"homelab":{"primary":true,"stages":{"groom":{"order":1,"entry":true},"learn":{"order":2,"closes":true}}}}}'
  run pgwf_next_resolve_target "$config" tc-outer
  [ "$status" -eq 0 ]
  [ "$output" = "tc-inner" ]
}

@test "next resolve target case 4: a container whose open children are all unready is skipped (empty output)" {
  show_fixture tc-container '{"id":"tc-container","labels":["container"],"metadata":{}}'
  printf '[{"id":"tc-child","status":"open"}]' >"$MOCK_BD_CHILDREN_DIR/tc-container.json"
  printf '[]' >"$MOCK_BD_READY_PARENT_DIR/tc-container.json"
  run pgwf_next_resolve_target '{}' tc-container
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

# --- what is a container: children, not only the label ---

@test "next resolve target: an unlabeled epic with an open child is descended into, with no write" {
  show_fixture tc-epic '{"id":"tc-epic","issue_type":"epic","labels":[],"metadata":{}}'
  show_fixture tc-child '{"id":"tc-child","labels":[],"metadata":{}}'
  printf '[{"id":"tc-child","status":"open"}]' >"$MOCK_BD_CHILDREN_DIR/tc-epic.json"
  printf '[{"id":"tc-child"}]' >"$MOCK_BD_READY_PARENT_DIR/tc-epic.json"
  run pgwf_next_resolve_target '{}' tc-epic
  [ "$status" -eq 0 ]
  [ "$output" = "tc-child" ]
  run grep '^update ' "$MOCK_BD_LOG"
  [ "$status" -ne 0 ]
}

@test "next resolve target: an unlabeled epic whose children are all closed goes to the closing stage" {
  show_fixture tc-epic '{"id":"tc-epic","issue_type":"epic","labels":[],"metadata":{}}'
  printf '[{"id":"tc-child","status":"closed"}]' >"$MOCK_BD_CHILDREN_DIR/tc-epic.json"
  config='{"workflows":{"homelab":{"primary":true,"stages":{"groom":{"order":1,"entry":true},"learn":{"order":2,"closes":true}}}}}'
  run pgwf_next_resolve_target "$config" tc-epic
  [ "$status" -eq 0 ]
  [ "$output" = "tc-epic" ]
  grep -q -- '^update tc-epic --add-label stage:learn' "$MOCK_BD_LOG"
}

@test "next resolve target: a finished container already at its closing stage is not relabeled" {
  show_fixture tc-epic '{"id":"tc-epic","labels":["stage:learn"],"metadata":{}}'
  printf '[{"id":"tc-child","status":"closed"}]' >"$MOCK_BD_CHILDREN_DIR/tc-epic.json"
  config='{"workflows":{"homelab":{"primary":true,"stages":{"groom":{"order":1,"entry":true},"learn":{"order":2,"closes":true}}}}}'
  run pgwf_next_resolve_target "$config" tc-epic
  [ "$status" -eq 0 ]
  [ "$output" = "tc-epic" ]
  run grep '^update ' "$MOCK_BD_LOG"
  [ "$status" -ne 0 ]
}

@test "class: question, then human, then container (children, container or docket label), else stage" {
  none='{"open":0,"total":0}'
  some='{"open":0,"total":2}'
  [ "$(pgwf_context_class '{}' '{"labels":["question","human"]}' "$some")" = question ]
  [ "$(pgwf_context_class '{}' '{"labels":["human","container"]}' "$some")" = legacy-human ]
  [ "$(pgwf_context_class '{}' '{"issue_type":"epic"}' "$some")" = container ]
  [ "$(pgwf_context_class '{}' '{"labels":["container"]}' "$none")" = container ]
  [ "$(pgwf_context_class '{}' '{"labels":["docket"]}' "$none")" = container ]
  [ "$(pgwf_context_class '{}' '{"issue_type":"epic","labels":[]}' "$none")" = stage ]
  [ "$(pgwf_context_class '{"labels":{"container":"box"}}' '{"labels":["box"]}' "$none")" = container ]
}

# --- cmd_next: end-to-end including the iteration_bound retry ---

@test "cmd_next: none when the ready set is empty" {
  printf '[]' >"$MOCK_BD_READY_DIR/default.json"
  run pgwf_cmd_next
  [ "$status" -eq 0 ]
  [ "$output" = "none" ]
}

@test "cmd_next: claims and prints id stage workflow for a leaf" {
  printf '[{"id":"tc-leaf"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-leaf '{"id":"tc-leaf","labels":["stage:implement"],"metadata":{}}'
  run pgwf_cmd_next
  [ "$status" -eq 0 ]
  [ "$output" = "tc-leaf implement $PGWF_NULL_WORKFLOW_NAME" ]
}

@test "cmd_next: retries the next candidate on a lost claim race, up to iteration_bound" {
  printf '[{"id":"tc-a"},{"id":"tc-b"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-a '{"id":"tc-a","labels":[],"metadata":{}}'
  show_fixture tc-b '{"id":"tc-b","labels":[],"metadata":{}}'
  export MOCK_BD_UPDATE_FAIL_IDS="tc-a"
  run pgwf_cmd_next
  [ "$status" -eq 0 ]
  [ "$output" = "tc-b work $PGWF_NULL_WORKFLOW_NAME" ]
}

@test "cmd_next: none after exhausting iteration_bound candidates on repeated lost races" {
  mkdir -p "$XDG_CONFIG_HOME/pg-wi-flow"
  printf '{"iteration_bound":1}' >"$XDG_CONFIG_HOME/pg-wi-flow/config.json"
  printf '[{"id":"tc-a"},{"id":"tc-b"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-a '{"id":"tc-a","labels":[],"metadata":{}}'
  show_fixture tc-b '{"id":"tc-b","labels":[],"metadata":{}}'
  export MOCK_BD_UPDATE_FAIL_IDS="tc-a tc-b"
  run pgwf_cmd_next
  [ "$status" -eq 0 ]
  [ "$output" = "none" ]
}

# --- cmd_next --id: scoped to exactly one bead (tc-af9ub) ---

@test "cmd_next --id: claims exactly the requested leaf when it is a member of the ready set" {
  printf '[{"id":"tc-other"},{"id":"tc-target"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-target '{"id":"tc-target","labels":["stage:implement"],"metadata":{}}'
  run pgwf_cmd_next --id tc-target
  [ "$status" -eq 0 ]
  [ "$output" = "tc-target implement $PGWF_NULL_WORKFLOW_NAME" ]
  run grep '^update tc-other' "$MOCK_BD_LOG"
  [ "$status" -ne 0 ]
}

@test "cmd_next --id: none when the requested id is NOT a member of the ready set, and no other candidate is ever claimed" {
  # Regression test for tc-af9ub: the ready set has a real, unrelated
  # candidate (tc-other) -- the OLD code (no --id mode) would have claimed
  # and reported IT instead of the id the caller actually asked for.
  printf '[{"id":"tc-other"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-target '{"id":"tc-target","labels":[],"metadata":{}}'
  run pgwf_cmd_next --id tc-target
  [ "$status" -eq 0 ]
  [ "$output" = "none" ]
  run grep '^update ' "$MOCK_BD_LOG"
  [ "$status" -ne 0 ]
}

@test "cmd_next --id: a container id goes straight to its own descent, independent of the general ready set" {
  printf '[{"id":"tc-unrelated"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-container '{"id":"tc-container","labels":["container"],"metadata":{}}'
  show_fixture tc-leaf '{"id":"tc-leaf","labels":[]}'
  printf '[{"id":"tc-child","status":"open"}]' >"$MOCK_BD_CHILDREN_DIR/tc-container.json"
  printf '[{"id":"tc-leaf"}]' >"$MOCK_BD_READY_PARENT_DIR/tc-container.json"
  run pgwf_cmd_next --id tc-container
  [ "$status" -eq 0 ]
  [ "$output" = "tc-leaf work $PGWF_NULL_WORKFLOW_NAME" ]
  run grep '^update tc-unrelated' "$MOCK_BD_LOG"
  [ "$status" -ne 0 ]
}

@test "cmd_next --id: --stage is accepted but ignored" {
  printf '[{"id":"tc-target"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-target '{"id":"tc-target","labels":["stage:implement"],"metadata":{}}'
  run pgwf_cmd_next --stage groom --id tc-target
  [ "$status" -eq 0 ]
  [ "$output" = "tc-target implement $PGWF_NULL_WORKFLOW_NAME" ]
}

# --- claim / release ---

@test "cmd_claim: first line is still id stage workflow" {
  show_fixture tc-1 '{"id":"tc-1","labels":["stage:implement"],"metadata":{}}'
  run pgwf_cmd_claim tc-1
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "tc-1 implement $PGWF_NULL_WORKFLOW_NAME" ]
}

@test "cmd_claim: emits the full assembled prompt in the same call (tc-9ddu3.1.2)" {
  show_fixture tc-1 '{"id":"tc-1","title":"widget bug","description":"desc","labels":["stage:implement"],"metadata":{}}'
  run pgwf_cmd_claim tc-1
  [ "$status" -eq 0 ]
  [[ "$output" == *"## Item"* ]]
  [[ "$output" == *"WI_ID=tc-1"* ]]
  [[ "$output" == *"WI_STAGE=implement"* ]]
}

@test "cmd_claim: item reserved by the same run's dispatcher -> succeeds and assignee becomes the worker actor (tc-qho87)" {
  show_fixture tc-1 '{"id":"tc-1","labels":["stage:implement"],"assignee":"abcd1234-main-dispatcher-implement","metadata":{}}'
  export MOCK_BD_CLAIM_FAIL_IDS="tc-1"
  unset PGWF_EXPLICIT_ACTOR
  export PG_WI_FLOW_IDENT="abcd1234-a1-worker"
  run pgwf_cmd_claim tc-1
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "tc-1 implement $PGWF_NULL_WORKFLOW_NAME" ]
  grep -q -- "update tc-1 --assignee abcd1234-a1-worker-implement --force --actor abcd1234-a1-worker-implement" "$MOCK_BD_LOG"
}

@test "cmd_claim: item held by a foreign run -> still fails (tc-qho87)" {
  show_fixture tc-1 '{"id":"tc-1","labels":["stage:implement"],"assignee":"ffff0000-main-main-implement","metadata":{}}'
  export MOCK_BD_CLAIM_FAIL_IDS="tc-1"
  unset PGWF_EXPLICIT_ACTOR
  export PG_WI_FLOW_IDENT="abcd1234-a1-worker"
  run pgwf_cmd_claim tc-1
  [ "$status" -ne 0 ]
  [[ "$output" == *"failed to claim tc-1"* ]]
  ! grep -q -- "--assignee" "$MOCK_BD_LOG"
}

@test "cmd_release: clears the assignee in one bd call" {
  show_fixture tc-1 '{"id":"tc-1","labels":[],"metadata":{}}'
  run pgwf_cmd_release tc-1
  [ "$status" -eq 0 ]
  calls="$(grep -c '^update tc-1' "$MOCK_BD_LOG")"
  [ "$calls" -eq 1 ]
  line="$(grep '^update tc-1' "$MOCK_BD_LOG")"
  [[ "$line" == *"--status open"* ]]
  [[ "$line" == *"--assignee "* ]]
}

# --- query / list ---

@test "cmd_query: default shape" {
  run pgwf_cmd_query
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "--exclude-label" ]
  [ "${lines[1]}" = "human" ]
}

@test "cmd_query: --attended shape" {
  run pgwf_cmd_query --attended
  [ "$status" -eq 0 ]
  [ "${lines[0]}" = "--label" ]
  [ "${lines[1]}" = "human" ]
}

@test "cmd_list: prints the ready set as JSON" {
  printf '[{"id":"tc-1"},{"id":"tc-2"}]' >"$MOCK_BD_READY_DIR/default.json"
  run pgwf_cmd_list
  [ "$status" -eq 0 ]
  result="$(jq 'length' <<<"$output")"
  [ "$result" -eq 2 ]
}

# --- pgwf_tracker_list: the generic `bd list` adapter wrapper, used by
# list's --stale/--unpooled rows below (these MUST route through
# lib/tracker.bash, never call `bd` directly -- Contract, "the ONLY file in
# this package that invokes bd") ---

@test "pgwf_tracker_list: returns bd list's data array" {
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  printf '{"data":[{"id":"tc-1"}]}' >"$MOCK_BD_LIST_FILE"
  export MOCK_BD_LIST_FILE
  run pgwf_tracker_list --status open
  [ "$status" -eq 0 ]
  [ "$(jq -r '.[0].id' <<<"$output")" = "tc-1" ]
  grep -q '^list --status open --limit 0 --json$' "$MOCK_BD_LOG"
}

@test "pgwf_tracker_list: fails loudly on a bd error" {
  MOCK_BD_LIST_FAIL=1
  export MOCK_BD_LIST_FAIL
  run pgwf_tracker_list --status open
  [ "$status" -ne 0 ]
}

# --- list's --stale/--unpooled rows [design: ## Components, list's full
# flag semantics, quoted verbatim in this packet] ---

@test "pgwf_list_stale_days: questions/human items older than N days, excluding newer ones" {
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  export MOCK_BD_LIST_FILE
  printf '{"data":[{"id":"tc-old","updated_at":"2000-01-01T00:00:00Z"},{"id":"tc-new","updated_at":"2099-01-01T00:00:00Z"}]}' >"$MOCK_BD_LIST_FILE"
  run pgwf_list_stale_days '{}' 1
  [ "$status" -eq 0 ]
  [ "$(jq 'length' <<<"$output")" -eq 1 ]
  [ "$(jq -r '.[0].id' <<<"$output")" = "tc-old" ]
  grep -q '^list --label-any question --label-any human --status open,in_progress,blocked,deferred --limit 0 --json$' "$MOCK_BD_LOG"
}

@test "pgwf_list_stale_reserved: dispatcher-held reservations older than H hours" {
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  export MOCK_BD_LIST_FILE
  printf '{"data":[{"id":"tc-stale","assignee":"sess1-dispatcher-1","updated_at":"2000-01-01T00:00:00Z"},{"id":"tc-fresh","assignee":"sess1-dispatcher-1","updated_at":"2099-01-01T00:00:00Z"},{"id":"tc-worker","assignee":"sess1-worker-1","updated_at":"2000-01-01T00:00:00Z"}]}' >"$MOCK_BD_LIST_FILE"
  run pgwf_list_stale_reserved '{}' 2
  [ "$status" -eq 0 ]
  [ "$(jq 'length' <<<"$output")" -eq 1 ]
  [ "$(jq -r '.[0].id' <<<"$output")" = "tc-stale" ]
  grep -q '^list --status in_progress --limit 0 --json$' "$MOCK_BD_LOG"
}

@test "pgwf_list_unpooled: open items neither the default nor the attention query admits" {
  printf '[{"id":"tc-1"},{"id":"tc-2"}]' >"$MOCK_BD_READY_DIR/default.json"
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  export MOCK_BD_LIST_FILE
  printf '{"data":[{"id":"tc-1"},{"id":"tc-2"},{"id":"tc-3"}]}' >"$MOCK_BD_LIST_FILE"
  run pgwf_list_unpooled '{}'
  [ "$status" -eq 0 ]
  [ "$(jq 'length' <<<"$output")" -eq 1 ]
  [ "$(jq -r '.[0].id' <<<"$output")" = "tc-3" ]
  grep -q '^list --status open,in_progress --limit 0 --json$' "$MOCK_BD_LOG"
}

# Regression guard (tc-wxvd2): one row set just past Linux MAX_ARG_STRLEN
# (131072 bytes). The old code handed the whole rows to jq as ONE --argjson
# argument and died with E2BIG; the ids-only code must not. Kept to a single
# ~140KB value so it also fits the nix sandbox's argv+env budget.
@test "pgwf_list_unpooled: a row set past MAX_ARG_STRLEN still works (ids only reach jq argv)" {
  # nix builds export $out, and a bash `local out` inherits that export
  # attribute, which would put the big values into every child's environment.
  export -n out
  jq -nc '[{id: "tc-1", notes: ("x" * 140000)}]' >"$MOCK_BD_READY_DIR/default.json"
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  export MOCK_BD_LIST_FILE
  printf '{"data":[{"id":"tc-1"},{"id":"tc-2"}]}' >"$MOCK_BD_LIST_FILE"
  run pgwf_list_unpooled '{}'
  [ "$status" -eq 0 ] || { echo "status=$status ${output:0:400}"; false; }
  [ "$(jq -r 'map(.id) | join(",")' <<<"$output")" = "tc-2" ]
}

@test "cmd_list: --stale --days dispatches to pgwf_list_stale_days" {
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  export MOCK_BD_LIST_FILE
  printf '{"data":[{"id":"tc-old","updated_at":"2000-01-01T00:00:00Z"}]}' >"$MOCK_BD_LIST_FILE"
  run pgwf_cmd_list --stale --days 1
  [ "$status" -eq 0 ]
  [ "$(jq -r '.[0].id' <<<"$output")" = "tc-old" ]
}

@test "cmd_list: --stale --reserved-hours dispatches to pgwf_list_stale_reserved" {
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  export MOCK_BD_LIST_FILE
  printf '{"data":[{"id":"tc-old","assignee":"sess1-dispatcher-1","updated_at":"2000-01-01T00:00:00Z"}]}' >"$MOCK_BD_LIST_FILE"
  run pgwf_cmd_list --stale --reserved-hours 2
  [ "$status" -eq 0 ]
  [ "$(jq -r '.[0].id' <<<"$output")" = "tc-old" ]
}

@test "cmd_list: --stale rejects --days and --reserved-hours together" {
  run pgwf_cmd_list --stale --days 1 --reserved-hours 2
  [ "$status" -ne 0 ]
  [[ "$output" == *"--stale takes --days OR --reserved-hours, not both"* ]]
}

@test "cmd_list: --unpooled dispatches to pgwf_list_unpooled" {
  printf '[]' >"$MOCK_BD_READY_DIR/default.json"
  MOCK_BD_LIST_FILE="$TEST_DIR/list.json"
  export MOCK_BD_LIST_FILE
  printf '{"data":[{"id":"tc-3"}]}' >"$MOCK_BD_LIST_FILE"
  run pgwf_cmd_list --unpooled
  [ "$status" -eq 0 ]
  [ "$(jq -r '.[0].id' <<<"$output")" = "tc-3" ]
}

# --- cmd_next --attended / --questions (tc-9ddu3.1.21, decision tc-9ddu3.1.19) ---

@test "cmd_next --attended: reserves from the attended query (human label), not the default one" {
  printf '[{"id":"tc-q"}]' >"$MOCK_BD_READY_DIR/default.json"
  show_fixture tc-q '{"id":"tc-q","labels":["question","human"],"metadata":{}}'
  run pgwf_cmd_next --attended
  [ "$status" -eq 0 ]
  [[ $output == "tc-q "* ]]
  ready_line="$(grep '^ready' "$MOCK_BD_LOG" | head -1)"
  [[ $ready_line == *"--label human"* ]]
  [[ $ready_line != *"--exclude-label human"* ]]
  grep -q '^update tc-q .*--claim' "$MOCK_BD_LOG"
}

@test "cmd_next --questions: same attended query, never the stage queue; --stage is not consulted" {
  printf '[]' >"$MOCK_BD_READY_DIR/default.json"
  run pgwf_cmd_next --questions --stage groom
  [ "$status" -eq 0 ]
  [ "$output" = "none" ]
  ready_line="$(grep '^ready' "$MOCK_BD_LOG" | head -1)"
  [[ $ready_line == *"--label human"* ]]
  [[ $ready_line != *"stage:"* ]]
  run grep '^update ' "$MOCK_BD_LOG"
  [ "$status" -ne 0 ]
}

@test "cmd_next without --attended: still excludes human items" {
  printf '[]' >"$MOCK_BD_READY_DIR/default.json"
  run pgwf_cmd_next
  [ "$output" = "none" ]
  ready_line="$(grep '^ready' "$MOCK_BD_LOG" | head -1)"
  [[ $ready_line == *"--exclude-label human"* ]]
}
