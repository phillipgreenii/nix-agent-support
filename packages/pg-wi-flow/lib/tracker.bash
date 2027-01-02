# shellcheck shell=bash

# pg-wi-flow's bd Adapter [design: ## Architecture, "Adapter, confined to
# one file"]: the ONLY file in this package that invokes `bd`. Every verb
# this docket adds MUST route its bd calls through here -- no other file
# may shell out to `bd` directly. Exposes, at minimum, a config-aware query
# builder (pgwf_query_build), an item-fetch/update wrapper
# (pgwf_tracker_show_json and friends), and a claim/release wrapper
# (pgwf_tracker_try_claim / pgwf_tracker_release).
#
# Depends on lib/config.bash (composed ahead of this file by mkBashLibrary's
# own `libraries` chaining -- see packages/pg-wi-flow/lib/default.nix).

# PGWF_CONCERN_METADATA_KEY -- the item-metadata key under which `escalate
# --concern <name>` records a question's originating concern (for example
# `destructive-actions`); `resolve --decision` reads it back to decide
# whether an approval owes a kind:docs follow-up. Absent on questions
# escalated before the flag existed. Documented in pg-wi-flow.md.
PGWF_CONCERN_METADATA_KEY="originating_concern"

# PGWF_ORIGIN_METADATA_KEY -- the item-metadata key under which `escalate
# --question` records the item the question was FIRST raised for (the
# question's logical parent). A question cannot be created with
# `bd create --parent <blocked item>`: the blocks edge the escalation needs
# (blocked item depends on the question) would then point from a parent at
# its own descendant, which bd 1.3.1 refuses (blocked status cascades to
# descendants; beads-lifecycle D-9, tc-ir4en). The question is therefore a
# parentless item that blocks the escalating item via a real blocks edge
# and carries this key for provenance; every reader of "the question's
# parent" (stage, workflow, WI_PARENT, WI_SIBLINGS) goes through
# pgwf_tracker_item_parent / pgwf_tracker_parent_id so they all agree.
PGWF_ORIGIN_METADATA_KEY="originating_item"

# _pgwf_bd_json LABEL BD_ARGS... -- runs `bd BD_ARGS...`, printing ONLY its
# stdout (the JSON stream). bd's stderr (for example the "Showing 100 of N
# ready issues" truncation notice, printed alongside a zero exit) is captured
# separately and used only in the failure message under LABEL, so it can
# never corrupt the JSON handed to jq (tc-wxvd2).
_pgwf_bd_json() {
  local label="$1" bd_out err_file rc=0
  shift
  err_file="$(mktemp)" || return 1
  bd_out="$(bd "$@" 2>"$err_file")" || rc=$?
  if [[ $rc -ne 0 ]]; then
    echo "pg-wi-flow: $label failed: $bd_out$(<"$err_file")" >&2
    rm -f "$err_file"
    return 1
  fi
  rm -f "$err_file"
  printf '%s\n' "$bd_out"
}

# pgwf_tracker_show_json ID -- `bd show ID --json`'s .data[0] object
# (compact JSON on stdout). Fails loudly on a `bd` error.
pgwf_tracker_show_json() {
  local id="$1" bd_out
  bd_out="$(_pgwf_bd_json "bd show $id" show "$id" --json)" || return 1
  jq -c '(if type == "object" and has("data") then .data else . end) | if type == "array" then .[0] else . end' <<<"$bd_out"
}

# pgwf_tracker_metadata_field ID KEY -- ID's metadata[KEY], or empty if
# absent.
pgwf_tracker_metadata_field() {
  local id="$1" key="$2" item
  item="$(pgwf_tracker_show_json "$id")" || return 1
  jq -r --arg k "$key" '.metadata[$k] // empty' <<<"$item"
}

# pgwf_tracker_concern ID -- ID's recorded originating concern (see
# PGWF_CONCERN_METADATA_KEY), or empty if none was recorded.
pgwf_tracker_concern() {
  pgwf_tracker_metadata_field "$1" "$PGWF_CONCERN_METADATA_KEY"
}

# pgwf_tracker_item_parent ITEM_JSON -- ITEM_JSON's logical parent id, or
# empty if it has none: its bd `.parent`, else (for a question, which is
# never a bd child of the item it blocks -- see PGWF_ORIGIN_METADATA_KEY)
# the item it was escalated for.
pgwf_tracker_item_parent() {
  jq -r --arg k "$PGWF_ORIGIN_METADATA_KEY" '.parent // .metadata[$k] // empty' <<<"$1"
}

# pgwf_tracker_parent_id ID -- ID's logical parent id (see
# pgwf_tracker_item_parent), or empty if it has none.
pgwf_tracker_parent_id() {
  local id="$1" item
  item="$(pgwf_tracker_show_json "$id")" || return 1
  pgwf_tracker_item_parent "$item"
}

# pgwf_tracker_has_label ID LABEL -- true if ID carries LABEL.
pgwf_tracker_has_label() {
  local id="$1" label="$2" item
  item="$(pgwf_tracker_show_json "$id")" || return 1
  jq -e --arg l "$label" '(.labels // []) | index($l) != null' <<<"$item" >/dev/null
}

# pgwf_tracker_item_stage CONFIG_JSON ID -- ID's current stage name (its
# `stage:<x>` label with the configured stage_prefix stripped), or empty
# when ID carries no stage label at all -- which is exactly what an
# entry-stage item looks like (C-1).
pgwf_tracker_item_stage() {
  local config_json="$1" id="$2" prefix item
  prefix="$(pgwf_config_label "$config_json" stage_prefix 'stage:')"
  item="$(pgwf_tracker_show_json "$id")" || return 1
  jq -r --arg p "$prefix" \
    '(.labels // []) | map(select(startswith($p))) | (.[0] // "") | if . == "" then "" else ltrimstr($p) end' \
    <<<"$item"
}

# pgwf_effective_stage_name CONFIG_JSON ID -- ID's concrete stage name:
# its own `stage:<x>` label when it carries one, else the entry stage of
# ID's effective workflow (an item with no stage label at all IS at its
# workflow's entry stage -- C-1 -- it is simply never label-marked there).
# Used both for display ("id stage workflow" lines) and to compose the
# stage-scoped actor a write needs [design: ## State model -> "Identity":
# actor = "$PG_WI_FLOW_IDENT-<stage>", stage read from the item's label "at
# claim time and on every write"].
pgwf_effective_stage_name() {
  local config_json="$1" id="$2" stage workflow stages
  stage="$(pgwf_tracker_item_stage "$config_json" "$id")" || return 1
  if [[ -n $stage ]]; then
    printf '%s\n' "$stage"
    return 0
  fi
  workflow="$(pgwf_workflow_for "$config_json" "$id")" || return 1
  stages="$(pgwf_workflow_stages_by_name "$config_json" "$workflow")"
  pgwf_workflow_entry_stage "$stages"
}

# pgwf_workflow_for CONFIG_JSON ID -- the workflow name effective for ID:
# the `wi_workflow` metadata value of the nearest ancestor (including ID
# itself) that carries one, else the primary workflow, else the built-in
# null workflow [design: ## Configuration, "Three terms"]. Bounded walk
# (64 levels) as a defensive guard against a cyclic/malformed parent chain
# -- bd's own data model does not allow cycles, so this should never bite
# in practice.
pgwf_workflow_for() {
  local config_json="$1" id="$2"
  local cur="$id" wf
  local -i depth=0 max_depth=64
  while [[ -n $cur && $depth -lt $max_depth ]]; do
    wf="$(pgwf_tracker_metadata_field "$cur" wi_workflow)" || return 1
    if [[ -n $wf ]]; then
      printf '%s\n' "$wf"
      return 0
    fi
    cur="$(pgwf_tracker_parent_id "$cur")" || return 1
    depth+=1
  done
  pgwf_config_primary_workflow_name "$config_json"
}

# pgwf_query_build CONFIG_JSON MODE [STAGE...] -- prints, one token per
# line, the `bd ready`/`bd list` filter arguments for the requested query
# shape [design: ## State model -> Axis 1 -> "Querying", quoted verbatim in
# this packet]. MODE is one of:
#   default  -- admits every stage plus escalated questions; excludes only
#               the `human` label (plus exclude_labels, always).
#   attended -- attention items (C-4): everything labeled human, i.e. question
#               items (escalate labels them human) AND legacy human items,
#               which carry no question label (tc-9ddu3.1.19): `--label <human>`.
#   stage    -- one or more --stage values (repeatable). The workflow's
#               entry stage carries no stage label at all (C-1), so it is
#               selected by EXCLUDING every other stage label rather than
#               by a positive --label; every other requested stage is
#               `--label-any stage:<x>` (OR across the given stages).
#
# Freedom boundary: a --stage list that mixes the entry stage with other
# stages cannot be expressed as a single `bd` filter set (entry selection
# is an exclusion, not a positive label) -- not needed in execution phase 1
# (the null workflow has exactly one stage, which is both entry and
# closing). When this happens, the entry-only exclusion form is used and a
# one-line warning is printed to stderr.
pgwf_query_build() {
  local config_json="$1" mode="$2"
  shift 2
  local -a stages=("$@")

  local question_label human_label stage_prefix
  question_label="$(pgwf_config_label "$config_json" question question)"
  human_label="$(pgwf_config_label "$config_json" human human)"
  stage_prefix="$(pgwf_config_label "$config_json" stage_prefix 'stage:')"

  case "$mode" in
  attended)
    printf -- '--label\n%s\n' "$human_label"
    ;;
  stage)
    local stages_json entry_stage s has_entry=0
    stages_json="$(pgwf_config_effective_stages "$config_json")" || return 1
    entry_stage="$(pgwf_workflow_entry_stage "$stages_json")"
    for s in "${stages[@]}"; do
      [[ -n $entry_stage && $s == "$entry_stage" ]] && has_entry=1
    done
    if [[ $has_entry -eq 1 ]]; then
      if [[ ${#stages[@]} -gt 1 ]]; then
        echo "pg-wi-flow: query: --stage combining the entry stage ($entry_stage) with other stages is not supported; using the entry-stage exclusion form only" >&2
      fi
      local -a all_stages
      mapfile -t all_stages < <(pgwf_workflow_stage_names "$stages_json")
      for s in "${all_stages[@]}"; do
        [[ $s == "$entry_stage" ]] && continue
        printf -- '--exclude-label\n%s%s\n' "$stage_prefix" "$s"
      done
      printf -- '--exclude-label\n%s\n' "$question_label"
    else
      for s in "${stages[@]}"; do
        printf -- '--label-any\n%s%s\n' "$stage_prefix" "$s"
      done
    fi
    ;;
  default | *)
    printf -- '--exclude-label\n%s\n' "$human_label"
    ;;
  esac

  local e
  while IFS= read -r e; do
    [[ -z $e ]] && continue
    printf -- '--exclude-label\n%s\n' "$e"
  done < <(pgwf_config_exclude_labels "$config_json")

  # no-drain: set by a person; no drain queue (default, stage) ever offers
  # that bead (it covers that bead only, never its subtree). The attended
  # queue is the one that still works it when it carries human, so attended
  # mode adds no such exclusion.
  if [[ $mode != attended ]]; then
    printf -- '--exclude-label\n%s\n' "$(pgwf_config_label "$config_json" no_drain no-drain)"
  fi
}

# pgwf_tracker_ready ARGS... -- `bd ready ARGS... --json`'s data array
# (compact JSON on stdout), sorted by bd's default priority sort. Template
# issues (is_template true, e.g. a cooked molecule proto) are dropped: bd
# ready returns them, and once claimed a template is read-only and cannot be
# released, so no query shape may ever offer one for a claim.
pgwf_tracker_ready() {
  local -a args=("$@")
  local bd_out
  bd_out="$(_pgwf_bd_json "bd ready" ready "${args[@]}" --limit 0 --json)" || return 1
  jq -c '(if type == "object" and has("data") then .data else . end) | map(select(.is_template != true))' <<<"$bd_out"
}

# pgwf_tracker_list ARGS... -- `bd list ARGS... --json`'s data array
# (compact JSON on stdout). Generic list wrapper for verbs that need `bd
# list`'s own filter surface directly (e.g. list's --stale/--unpooled rows,
# which are not expressible as a workflow-aware `bd ready` query) rather
# than pgwf_tracker_ready's query-builder path -- still routed through this
# ONE adapter file, never called directly from elsewhere in the package.
pgwf_tracker_list() {
  local -a args=("$@")
  local bd_out
  bd_out="$(_pgwf_bd_json "bd list" list "${args[@]}" --limit 0 --json)" || return 1
  jq -c '(if type == "object" and has("data") then .data else . end)' <<<"$bd_out"
}

# pgwf_tracker_ready_under PARENT_ID ARGS... -- `bd ready --parent
# PARENT_ID ARGS... --json`'s data array; `--parent` already resolves
# descendants recursively (bd's own filter semantics), which is exactly
# what container descent's case 2 needs [design: ## State model ->
# "Containers", item 2].
pgwf_tracker_ready_under() {
  local parent_id="$1"
  shift
  pgwf_tracker_ready --parent "$parent_id" "$@"
}

# pgwf_tracker_open_children ID -- `bd children ID --json`'s data array,
# filtered to non-closed items (compact JSON array on stdout).
pgwf_tracker_open_children() {
  local id="$1" bd_out
  bd_out="$(_pgwf_bd_json "bd children $id" children "$id" --json)" || return 1
  jq -c '[(if type == "object" and has("data") then .data else . end)[] | select(.status != "closed")]' <<<"$bd_out"
}

# pgwf_tracker_dependents ID TYPE -- `bd dep list ID --direction up --type
# TYPE --json`'s data array (compact JSON on stdout): every item that
# depends on ID via a TYPE edge (e.g. `blocks`, for WI_BLOCKED_PARENTS --
# the parents a question item blocks [design: ## State model -> Axis 2,
# "Fingerprint dedupe"]).
pgwf_tracker_dependents() {
  local id="$1" dep_type="$2" bd_out
  bd_out="$(_pgwf_bd_json "bd dep list $id" dep list "$id" --direction up --type "$dep_type" --json)" || return 1
  jq -c '(if type == "object" and has("data") then .data else . end)' <<<"$bd_out"
}

# pgwf_tracker_try_claim ID ACTOR -- `bd update ID --claim`, under ACTOR.
# Returns bd's own exit code: 0 on success, non-zero when the claim did not
# happen (already claimed by someone else, unknown id, etc.) -- this is
# exactly the "claim failure" `next` retries against the next candidate on
# [design: ## Configuration C-4].
pgwf_tracker_try_claim() {
  local id="$1" actor="$2"
  bd update "$id" --claim --actor "$actor" --json >/dev/null 2>&1
}

# pgwf_tracker_claim_or_transfer ID ACTOR IDENT -- worker-side claim:
# `bd update ID --claim` first; if bd refuses because the item is already
# assigned, and the current assignee was composed under the SAME run
# (assignee starts with "<session8>-", the leading segment of IDENT =
# PG_WI_FLOW_IDENT), the item is this run's own dispatcher reservation and
# is TRANSFERRED to ACTOR (`bd update ID --assignee ACTOR --force`) [design:
# ## Components, Worker step 1: "claim <id> transfers the reservation"].
# Newer bd refuses to reassign an in_progress item held by another actor
# ("cannot reassign ... held by ..."); --force overrides exactly that
# refusal. It ALSO permits closing despite open children, so it is used ONLY
# on this transfer, already gated by the same-session assignee-prefix check.
# An item held by a different session (or an
# empty IDENT) still fails, preserving the lost-race semantics of C-4.
pgwf_tracker_claim_or_transfer() {
  local id="$1" actor="$2" session="${3:-}"
  session="${session%%-*}"
  if pgwf_tracker_try_claim "$id" "$actor"; then
    return 0
  fi
  [[ -n $session ]] || return 1

  local item assignee
  item="$(pgwf_tracker_show_json "$id" 2>/dev/null)" || return 1
  assignee="$(jq -r '.assignee // .owner // empty' <<<"$item")" || return 1
  [[ $assignee == "$session"-* ]] || return 1

  bd update "$id" --assignee "$actor" --force --actor "$actor" --json >/dev/null 2>&1
}

# pgwf_tracker_release ID ACTOR [IDENT] -- releases ID with the assignee
# cleared in the SAME `bd update` call as the status change [design: ##
# Components, "Invariants enforced inside the CLI"; workspace B-1/B-2
# restated as a CLI-enforced invariant].
#
# bd refuses to reassign an in_progress item held by ANOTHER actor ("cannot
# reassign ... held by ..."). The dispatcher's release after a worker ended
# without releasing (e.g. after an escalation) is exactly that case: the
# worker's actor differs from the dispatcher's in the agent-type segment
# only. So, like pgwf_tracker_claim_or_transfer, when the plain release is
# refused and the current assignee was composed under the SAME run (assignee
# starts with "<session8>-", IDENT's leading segment), the release is retried
# with --force. A claim held by a different session (or an empty IDENT) is
# never forced: the refusal stands and bd's message goes to stderr.
pgwf_tracker_release() {
  local id="$1" actor="$2" session="${3:-}" bd_out
  session="${session%%-*}"
  if bd_out="$(bd update "$id" --status open --assignee "" --actor "$actor" --json 2>&1)"; then
    printf '%s\n' "$bd_out"
    return 0
  fi
  if [[ -n $session ]]; then
    local item assignee
    item="$(pgwf_tracker_show_json "$id" 2>/dev/null)" || item=""
    assignee="$(jq -r '.assignee // .owner // empty' <<<"$item" 2>/dev/null)" || assignee=""
    if [[ $assignee == "$session"-* ]]; then
      bd update "$id" --status open --assignee "" --force --actor "$actor" --json
      return $?
    fi
  fi
  printf '%s\n' "$bd_out" >&2
  return 1
}

# pgwf_tracker_any_children ID -- `bd children ID --json`'s data array,
# UNFILTERED by status (contrast pgwf_tracker_open_children) -- used where
# "children exist" means any children at all, open or closed [design: ##
# Components table, advance row: "adds container if children exist"].
pgwf_tracker_any_children() {
  local id="$1" bd_out
  bd_out="$(_pgwf_bd_json "bd children $id" children "$id" --json)" || return 1
  jq -c '(if type == "object" and has("data") then .data else . end)' <<<"$bd_out"
}

# pgwf_tracker_child_counts ID -- {"open":N,"total":M} for ID's direct
# children (compact JSON on stdout); open means any status but closed. This is
# what tells a container from a leaf: an item that gained its children before
# this CLI existed carries no `container` label, and is never relabeled for it
# [design: ## Coexistence with existing beads (G-7)].
pgwf_tracker_child_counts() {
  local children
  children="$(pgwf_tracker_any_children "$1")" || return 1
  jq -c '{open: (map(select(.status != "closed")) | length), total: length}' <<<"$children"
}

# pgwf_tracker_family_index -- the parent-child structure of the whole
# tracker from a single `bd list`, as {"parents": {"<id>": "<parent id>"},
# "counts": {"<id>": {"open":N,"total":M}}} (counts as in
# pgwf_tracker_child_counts, only for items that have children). For callers
# that look at many rows (`list`, `next`), where a `bd children` call per row
# would be slow.
pgwf_tracker_family_index() {
  local rows
  rows="$(pgwf_tracker_list --status all --brief)" || return 1
  # `--brief` (ids and edges without the long texts) wraps the rows in
  # {"issues": [...], "meta": {...}}, unlike a plain `bd list`.
  jq -c '(if type == "object" and has("issues") then .issues else . end)
    | [.[] | select((.parent // "") != "") | {id, parent, status}]
    | {parents: (map({key: .id, value: .parent}) | from_entries),
       counts: (group_by(.parent)
         | map({key: .[0].parent, value: {open: (map(select(.status != "closed")) | length), total: length}})
         | from_entries)}' <<<"$rows"
}

# pgwf_tracker_update ID ACTOR ARGS... -- generic `bd update` write wrapper,
# shared by every write verb this packet adds (annotate, record-verdict,
# round's counter increment, advance's container add, create-child's parent
# container add) so lib/tracker.bash stays the ONLY file that invokes `bd`
# [design: ## Architecture, "Adapter, confined to one file"]. Fails loudly
# on a `bd` error; prints bd's own JSON on success.
pgwf_tracker_update() {
  local id="$1" actor="$2"
  shift 2
  local bd_out
  if ! bd_out="$(bd update "$id" "$@" --actor "$actor" --json 2>&1)"; then
    echo "pg-wi-flow: bd update $id failed: $bd_out" >&2
    return 1
  fi
  printf '%s\n' "$bd_out"
}

# pgwf_tracker_create ACTOR ARGS... -- generic `bd create` write wrapper
# (create-child, and close --trace's `filed:` disposition). Prints the
# created issue's `.data[0]` object (compact JSON) on stdout.
pgwf_tracker_create() {
  local actor="$1"
  shift
  local bd_out
  if ! bd_out="$(bd create "$@" --actor "$actor" --json 2>&1)"; then
    echo "pg-wi-flow: bd create failed: $bd_out" >&2
    return 1
  fi
  jq -c '(if type == "object" and has("data") then .data else . end) | if type == "array" then .[0] else . end' <<<"$bd_out"
}

# pgwf_tracker_add_dependency BLOCKED_ID BLOCKER_ID ACTOR -- `bd dep add
# BLOCKED_ID BLOCKER_ID`: BLOCKER_ID blocks BLOCKED_ID. Used by
# create-child's repeatable `--blocked-by`.
pgwf_tracker_add_dependency() {
  local blocked_id="$1" blocker_id="$2" actor="$3" bd_out
  if ! bd_out="$(bd dep add "$blocked_id" "$blocker_id" --actor "$actor" --json 2>&1)"; then
    echo "pg-wi-flow: bd dep add $blocked_id $blocker_id failed: $bd_out" >&2
    return 1
  fi
  printf '%s\n' "$bd_out"
}

# pgwf_tracker_relate ID1 ID2 ACTOR -- `bd dep relate ID1 ID2`: a
# bidirectional `related` link. Used by merge, close --trace, and
# close-duplicate's survivor rule.
pgwf_tracker_relate() {
  local id1="$1" id2="$2" actor="$3" bd_out
  if ! bd_out="$(bd dep relate "$id1" "$id2" --actor "$actor" --json 2>&1)"; then
    echo "pg-wi-flow: bd dep relate $id1 $id2 failed: $bd_out" >&2
    return 1
  fi
  printf '%s\n' "$bd_out"
}

# pgwf_tracker_duplicate ID OF ACTOR -- `bd duplicate ID --of OF`: closes ID
# as a duplicate of OF. Used by merge and close-duplicate.
pgwf_tracker_duplicate() {
  local id="$1" of="$2" actor="$3" bd_out
  if ! bd_out="$(bd duplicate "$id" --of "$of" --actor "$actor" --json 2>&1)"; then
    echo "pg-wi-flow: bd duplicate $id --of $of failed: $bd_out" >&2
    return 1
  fi
  printf '%s\n' "$bd_out"
}

# pgwf_tracker_close ID REASON ACTOR -- `bd close ID --reason REASON`.
pgwf_tracker_close() {
  local id="$1" reason="$2" actor="$3" bd_out
  if ! bd_out="$(bd close "$id" --reason "$reason" --actor "$actor" --json 2>&1)"; then
    echo "pg-wi-flow: bd close $id failed: $bd_out" >&2
    return 1
  fi
  printf '%s\n' "$bd_out"
}

# pgwf_tracker_note ID TEXT ACTOR -- `bd note ID --stdin`: appends TEXT to
# ID's notes. TEXT is piped via stdin rather than passed as an argument so
# arbitrary punctuation/length is never re-parsed by the shell.
pgwf_tracker_note() {
  local id="$1" text="$2" actor="$3" bd_out
  if ! bd_out="$(printf '%s' "$text" | bd note "$id" --stdin --actor "$actor" --json 2>&1)"; then
    echo "pg-wi-flow: bd note $id failed: $bd_out" >&2
    return 1
  fi
  printf '%s\n' "$bd_out"
}

# pgwf_tracker_blocks ID -- `bd dep list ID --direction=up --type blocks
# --json`'s data array: the issues ID itself blocks (the "parents" a
# question was attached to via escalate's blocking edge -- direction "up"
# is "what depends on ID", i.e. what ID blocks). Compact JSON array on
# stdout. Used by resolve's --abandon last-open-blocker check and its
# moot-premise follow-up target.
pgwf_tracker_blocks() {
  local id="$1" bd_out
  bd_out="$(_pgwf_bd_json "bd dep list $id --direction=up" dep list "$id" --direction=up --type blocks --json)" || return 1
  jq -c '(if type == "object" and has("data") then .data else . end)' <<<"$bd_out"
}

# pgwf_tracker_open_blockers_excluding ID EXCLUDE_ID -- ID's own blockers
# (`bd dep list ID --direction=down --type blocks --json`) that are neither
# EXCLUDE_ID nor closed. Used by resolve --abandon to decide whether the
# question just closed was a parent's LAST open blocker [design: ## State
# model -> Axis 2, resolve outcomes paragraph: "if this was the parent's
# last open blocker the CLI closes the parent in the same call"].
pgwf_tracker_open_blockers_excluding() {
  local id="$1" exclude_id="$2" bd_out
  bd_out="$(_pgwf_bd_json "bd dep list $id --direction=down" dep list "$id" --direction=down --type blocks --json)" || return 1
  jq -c --arg x "$exclude_id" \
    '[(if type == "object" and has("data") then .data else . end)[] | select(.id != $x) | select(.status != "closed")]' <<<"$bd_out"
}

# pgwf_advance_stage CONFIG_JSON ID TO_STAGE ACTOR [REASON] -- the internal
# stage-write primitive [design: ## Configuration C-4's closing paragraph;
# this packet's Contract]: swaps ID's stage:<x> label to stage:<TO_STAGE>.
# This packet's `next` calls it for the childless-container case (case 3,
# reason "children complete"); a later packet (P3, row 3) builds the full
# `advance` verb ON TOP of this SAME primitive so `advance` remains the
# only stage-label writer across BOTH packets, not merely within either
# one's own diff. REASON is accepted but not yet recorded anywhere (bd has
# no per-label-change reason field) -- kept as a parameter now so call
# sites do not change shape once P3 lands and gives it somewhere to go
# (e.g. an update `--notes` line).
pgwf_advance_stage() {
  local config_json="$1" id="$2" to_stage="$3" actor="$4"
  # shellcheck disable=SC2034 # reserved for P3, see header comment above
  local _reason="${5:-}"
  local stage_prefix cur_stage
  stage_prefix="$(pgwf_config_label "$config_json" stage_prefix 'stage:')"
  cur_stage="$(pgwf_tracker_item_stage "$config_json" "$id")" || return 1

  # Already there: nothing to write. bd applies --remove-label AFTER
  # --add-label, so removing and adding the same label in one update would
  # strip it and drop the item back to the entry stage.
  if [[ $cur_stage == "$to_stage" ]]; then
    return 0
  fi

  local -a remove_args=()
  if [[ -n $cur_stage ]]; then
    remove_args=(--remove-label "${stage_prefix}${cur_stage}")
  fi
  bd update "$id" "${remove_args[@]}" --add-label "${stage_prefix}${to_stage}" --actor "$actor" --json >/dev/null
}

# pgwf_tracker_lessons_key COMPONENT TOPIC -- the `bd remember --key` value
# that links the learn stage's WRITER to WI_LESSONS' READER (tc-9ddu3.2.2,
# gap G-D). Convention (the design leaves the spelling open): a lesson for
# component C is stored with `bd remember "<lesson>" --key
# lesson-<C>-<topic-slug>`, i.e. the key starts with `lesson-<C>-` and ends
# in a short slug of what was ruled bd_out (slug-like: lowercase, [a-z0-9-]).
# pgwf_tracker_lessons reads them back by searching `bd memories
# lesson-<C>-` and keeping only keys that START with that prefix, so a
# memory merely mentioning the component name elsewhere never leaks in.
# The same convention is documented in pg-wi-flow.md (man page). Prints the
# key; fails on an empty COMPONENT or TOPIC.
pgwf_tracker_lessons_key() {
  local component="$1" topic="$2"
  [[ -n $component && -n $topic ]] || return 1
  printf 'lesson-%s-%s\n' "$component" "$topic"
}

# pgwf_tracker_lessons COMPONENT -- the lesson memories recorded for
# COMPONENT (see pgwf_tracker_lessons_key), one line each (newlines
# collapsed to a space), joined by ";" in `bd memories` order. Empty output
# and status 0 for an empty COMPONENT or a component with no memories;
# status 1 (with a bd diagnostic on stderr) when the `bd memories` read
# itself fails, which the caller degrades to an empty WI_LESSONS.
pgwf_tracker_lessons() {
  local component="$1" prefix bd_out
  [[ -n $component ]] || return 0
  prefix="lesson-${component}-"
  if ! bd_out="$(bd memories "$prefix" --json 2>&1)"; then
    echo "pg-wi-flow: bd memories $prefix failed: $bd_out" >&2
    return 1
  fi
  jq -r --arg p "$prefix" '
    (if type == "object" and has("data") then .data else . end)
    | if type == "object" then to_entries else [] end
    | map(select(.key | startswith($p)) | .value | tostring | gsub("[\n\r]+"; " "))
    | join(";")' <<<"$bd_out"
}
