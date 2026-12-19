# shellcheck shell=bash
# pg-disk-reclaimer.bash - core subcommand logic, split out of
# pg-disk-reclaimer.sh so it can be unit-tested without going through
# argument parsing (see the bash-scripting skill's ".sh / .bash split").
#
# Every function here started as a STUB for the scaffold task (bead
# pg2-txxyj.1). Later tasks in the pg2-txxyj epic replace the bodies:
#   - pg2-txxyj.2: registry loading + schema validation engine (see
#     pgdr_default_registry_path / pgdr_validate_registry /
#     pgdr_read_registry below)
#   - pg2-txxyj.3: variant-selection algorithm (this task; see
#     pgdr_select_variants below)
#   - pg2-txxyj.4: cmd_list (this task; see cmd_list below) -- its
#     name/signature are now final, not a placeholder
#   - pg2-txxyj.5: cmd_validate (this task; see cmd_validate /
#     pgdr_command_exists / pgdr_validate_commands_exist below) -- its
#     name/signature are now final, not a placeholder
#   - pg2-txxyj.6: cmd_reclaim (this task; see cmd_reclaim / pgdr_confirm
#     below) -- its name/signature are now final, not a placeholder

# pgdr_default_registry_path: echoes the default registry file location,
# honoring XDG_CONFIG_HOME with the usual $HOME/.config fallback.
pgdr_default_registry_path() {
  printf '%s\n' "${XDG_CONFIG_HOME:-$HOME/.config}/pg-disk-reclaimer/registry.json"
}

# pgdr_validate_registry: shared schema-validation engine for the registry
# JSON file at PATH.
#
# Interface (deliberately simple, so it suits both current and future
# callers without either having to work around it):
#   pgdr_validate_registry <path>
#   - Checks, IN ORDER, FAILING FAST on the first category that fails:
#       a. the file is valid JSON at all
#       b. every item has a non-empty id/description/path/displayCommand,
#          id is unique across the whole registry, and the OPTIONAL
#          displayTimeoutSeconds (per-item override of the list display
#          ceiling, see PGDR_DISPLAY_TIMEOUT_SECONDS) is, when present, a
#          positive integer, and the OPTIONAL size-contract fields
#          (sizeCommand, sizeKind, sizeMethod, sizeBasis, heldSizeCommand;
#          bead pg2-0tj7h) are well-formed: sizeKind one of exact/estimate/
#          upper_bound/lower_bound, the others non-empty strings, and a
#          non-exact sizeKind REQUIRES a sizeBasis
#       c. every item's variants[] (which MAY legitimately be empty -- that
#          means "informational-only, never reclaimable") has unique,
#          non-negative aggressiveness values within that item, and each
#          variant has a non-empty variantDescription/dryRunCommand/
#          removeCommand
#   - On the first violation found anywhere, prints exactly ONE descriptive
#     message to stderr (naming the failing item by its array index) and
#     returns 1. Prints nothing and returns 0 on success.
#   - Deliberately does NOT print a "registry is valid" success banner:
#     a caller that wants a summary (e.g. a future `validate` subcommand,
#     bead pg2-txxyj.5) can layer its own reporting on top without
#     fighting this function's output; a caller that just wants a
#     fail-loud gate (e.g. pgdr_read_registry below) can use it as a plain
#     condition.
pgdr_validate_registry() {
  local path="$1"
  local err

  # (a) valid JSON at all
  if ! err=$(jq empty "$path" 2>&1); then
    echo "pg-disk-reclaimer: registry '$path' is not valid JSON: $err" >&2
    return 1
  fi

  # (b) root must be a JSON array
  if ! jq -e 'type == "array"' "$path" >/dev/null 2>&1; then
    echo "pg-disk-reclaimer: registry '$path' must contain a JSON array" >&2
    return 1
  fi

  # (b) every item has a non-empty id/description/path/displayCommand
  local bad_item
  bad_item=$(jq -r '
    to_entries
    | map(select(
        [.value.id, .value.description, .value.path, .value.displayCommand]
        | any(. == null or . == "" or type != "string")
      ))
    | .[0].key // ""
  ' "$path")
  if [[ -n $bad_item ]]; then
    echo "pg-disk-reclaimer: registry '$path' item at index $bad_item is missing a non-empty id/description/path/displayCommand" >&2
    return 1
  fi

  # (b) id must be unique across the whole registry
  local dup_ids
  dup_ids=$(jq -r '
    [.[].id] | group_by(.) | map(select(length > 1) | .[0]) | unique | join(", ")
  ' "$path")
  if [[ -n $dup_ids ]]; then
    echo "pg-disk-reclaimer: registry '$path' has duplicate id(s): $dup_ids" >&2
    return 1
  fi

  # (b) sizeCommand is optional (bead pg2-es6fn); when present it MUST be a
  # non-empty string (a shell command that prints the reclaimable size in
  # KiB as its first field -- see pgdr_size_kb).
  local bad_size_command
  bad_size_command=$(jq -r '
    to_entries
    | map(select(.value | has("sizeCommand") and (((.sizeCommand | type) != "string") or .sizeCommand == "")))
    | .[0].key // ""
  ' "$path")
  if [[ -n $bad_size_command ]]; then
    echo "pg-disk-reclaimer: registry '$path' item at index $bad_size_command has an invalid sizeCommand (must be a non-empty string when present)" >&2
    return 1
  fi

  # (b) size-contract fields (bead pg2-0tj7h), all optional and item level:
  #   sizeKind        exact (default) | estimate | upper_bound | lower_bound
  #   sizeMethod      non-empty string, a short tag for how the size is derived
  #   sizeBasis       non-empty string, documentation only (never printed by
  #                   reclaim); REQUIRED whenever sizeKind is not exact
  #   heldSizeCommand non-empty string, same contract as sizeCommand
  local bad_size_field
  bad_size_field=$(jq -r '
    to_entries
    | map(select(
        .value as $v
        | (($v | has("sizeKind")) and (["exact", "estimate", "upper_bound", "lower_bound"] | index($v.sizeKind) == null))
      ))
    | .[0].key // ""
  ' "$path")
  if [[ -n $bad_size_field ]]; then
    echo "pg-disk-reclaimer: registry '$path' item at index $bad_size_field has an invalid sizeKind (must be one of exact, estimate, upper_bound, lower_bound)" >&2
    return 1
  fi

  local field
  for field in sizeMethod sizeBasis heldSizeCommand; do
    bad_size_field=$(jq -r --arg f "$field" '
      to_entries
      | map(select(.value | has($f) and (((.[$f] | type) != "string") or .[$f] == "")))
      | .[0].key // ""
    ' "$path")
    if [[ -n $bad_size_field ]]; then
      echo "pg-disk-reclaimer: registry '$path' item at index $bad_size_field has an invalid $field (must be a non-empty string when present)" >&2
      return 1
    fi
  done

  bad_size_field=$(jq -r '
    to_entries
    | map(select((.value.sizeKind // "exact") != "exact" and (.value | has("sizeBasis") | not)))
    | .[0].key // ""
  ' "$path")
  if [[ -n $bad_size_field ]]; then
    echo "pg-disk-reclaimer: registry '$path' item at index $bad_size_field has a non-exact sizeKind but no sizeBasis (a sizeBasis documenting what the number measures is required)" >&2
    return 1
  fi

  # (b) displayTimeoutSeconds is optional; when the key is present it MUST
  # be a positive integer (a JSON number, not a string/bool/null, > 0, with
  # no fractional part).
  local bad_timeout
  bad_timeout=$(jq -r '
    to_entries
    | map(select(
        .value | has("displayTimeoutSeconds") and (
          .displayTimeoutSeconds
          | (type != "number") or (. <= 0) or (. != floor)
        )
      ))
    | .[0].key // ""
  ' "$path")
  if [[ -n $bad_timeout ]]; then
    echo "pg-disk-reclaimer: registry '$path' item at index $bad_timeout has an invalid displayTimeoutSeconds (must be a positive integer)" >&2
    return 1
  fi

  # (c) every variant has a non-empty variantDescription/dryRunCommand/
  # removeCommand and a non-negative aggressiveness. An empty variants[]
  # array is valid (informational-only item) and matches nothing here.
  local bad_variant
  bad_variant=$(jq -r '
    to_entries
    | map(select(
        (.value.variants // [])
        | any(
            ([.variantDescription, .dryRunCommand, .removeCommand] | any(. == null or . == "" or type != "string"))
            or (.aggressiveness == null)
            or ((.aggressiveness | type) != "number")
            or (.aggressiveness < 0)
          )
      ))
    | .[0].key // ""
  ' "$path")
  if [[ -n $bad_variant ]]; then
    echo "pg-disk-reclaimer: registry '$path' item at index $bad_variant has an invalid variant (missing non-empty variantDescription/dryRunCommand/removeCommand, or a missing/non-numeric/negative aggressiveness)" >&2
    return 1
  fi

  # (c) aggressiveness must be unique within one item's variants
  local dup_aggr
  dup_aggr=$(jq -r '
    to_entries
    | map(select(
        (((.value.variants // []) | map(.aggressiveness) | group_by(.) | map(select(length > 1))) | length) > 0
      ))
    | .[0].key // ""
  ' "$path")
  if [[ -n $dup_aggr ]]; then
    echo "pg-disk-reclaimer: registry '$path' item at index $dup_aggr has duplicate variant aggressiveness values" >&2
    return 1
  fi

  return 0
}

# pgdr_read_registry: reads (via jq) and validates the registry JSON at
# PATH (default: pgdr_default_registry_path). This is the load path used by
# cmd_list/cmd_reclaim (pg2-txxyj.4/.6): it fails loudly (non-zero exit,
# descriptive stderr message courtesy of pgdr_validate_registry) on a
# malformed registry rather than silently skipping bad items, and prints
# the jq-normalized registry JSON to stdout on success.
pgdr_read_registry() {
  local path="${1:-$(pgdr_default_registry_path)}"

  if [[ ! -f $path ]]; then
    echo "pg-disk-reclaimer: registry file not found: $path" >&2
    return 1
  fi

  if ! pgdr_validate_registry "$path"; then
    return 1
  fi

  jq '.' "$path"
}

# pgdr_select_variants: selects which reclaim variant to use for each
# candidate item in an ALREADY-VALIDATED registry at PATH, given a ceiling
# MAX_AGGRESSIVENESS. This function does NOT re-validate the registry --
# validation (pgdr_validate_registry / pgdr_read_registry) is the caller's
# job, done once before selection, so this function reads the registry
# directly with jq rather than paying that cost again.
#
# Usage: pgdr_select_variants <registry-path> <max-aggressiveness> [id...]
#
# With no ids (Case A): selects every item that has at least one variant
# with aggressiveness <= MAX_AGGRESSIVENESS, choosing -- for each selected
# item -- the variant with the HIGHEST aggressiveness <= MAX_AGGRESSIVENESS
# (never just any qualifying variant). Items with no qualifying variant,
# including a zero-variant (informational-only) item, are silently
# EXCLUDED; an empty result ([]) is valid success.
#
# With one or more explicit ids (Case B): processes ONLY those ids. Each
# requested id is checked, IN THE ORDER GIVEN ON THE COMMAND LINE, for three
# failure categories -- unknown id, informational-only (empty variants[]),
# and every variant's aggressiveness exceeding MAX_AGGRESSIVENESS. A bad id
# is reported (one stderr message each, in command-line order) and then
# SKIPPED -- it does NOT stop the other requested ids from being checked and
# selected (bug fix, bead pg2-qt7ep: the previous fail-fast-on-first-bad-id
# behavior meant one bad id among several valid ones produced no selection
# at all, so `reclaim --aggressiveness N id1 bad-id id2` never attempted
# id1 or id2 either). The selection output for every GOOD id is built in
# REGISTRY order (not command-line order), using the same "highest
# qualifying variant" rule as Case A. If ANY requested id was bad, this
# function still prints the good ids' selection to stdout but returns 1, so
# a caller (cmd_reclaim) can still attempt every good id while the overall
# exit status reflects the partial failure.
#
# On success (every requested id good, or no ids given), prints a JSON
# array to stdout: one flattened object per selected item -- the item's own
# id/description/path plus the CHOSEN variant's
# aggressiveness/variantDescription/dryRunCommand/removeCommand merged in
# directly (no nested variants[], no displayCommand). The item's optional
# RUNTIME size-contract fields (sizeCommand, sizeKind, sizeMethod,
# heldSizeCommand; bead pg2-0tj7h) are carried through when present. EVERY
# new item-level field cmd_reclaim reads MUST be added to BOTH jq blocks
# below, which copy only NAMED fields -- an omitted one is silently dropped.
# sizeBasis is documentation only and deliberately NOT carried.
# Returns 0.
pgdr_select_variants() {
  local path="$1"
  local max_aggressiveness="$2"
  shift 2

  # Case A: no ids -- select every item with at least one qualifying
  # variant, silently excluding items with none (including zero-variant
  # informational-only items). An empty result ([]) is valid success.
  if [[ $# -eq 0 ]]; then
    jq --argjson n "$max_aggressiveness" '
      [
        .[]
        | . as $item
        | ($item.variants // []) as $variants
        | ($variants | map(select(.aggressiveness <= $n))) as $qualifying
        | select(($qualifying | length) > 0)
        | ($qualifying | max_by(.aggressiveness)) as $chosen
        | ($item | {id, description, path})
          + (if $item.sizeCommand then {sizeCommand: $item.sizeCommand} else {} end)
          + (if $item.sizeKind then {sizeKind: $item.sizeKind} else {} end)
          + (if $item.sizeMethod then {sizeMethod: $item.sizeMethod} else {} end)
          + (if $item.heldSizeCommand then {heldSizeCommand: $item.heldSizeCommand} else {} end)
          + (if $item.displayTimeoutSeconds then {displayTimeoutSeconds: $item.displayTimeoutSeconds} else {} end)
          + ($chosen | {aggressiveness, variantDescription, dryRunCommand, removeCommand})
      ]
    ' "$path"
    return 0
  fi

  # Case B: explicit ids. Check every requested id, IN THE ORDER GIVEN ON
  # THE COMMAND LINE -- a bad one (unknown, informational-only, or entirely
  # above the aggressiveness ceiling) gets its own stderr message and is
  # SKIPPED, but does NOT stop the remaining requested ids from being
  # checked (bug fix, bead pg2-qt7ep -- see the doc comment above).
  local id
  local -a good_ids=()
  local had_bad_id=0
  for id in "$@"; do
    local item_json
    item_json=$(jq --arg id "$id" '[.[] | select(.id == $id)][0] // empty' "$path")
    if [[ -z $item_json ]]; then
      echo "pg-disk-reclaimer: unknown item id '$id'" >&2
      had_bad_id=1
      continue
    fi

    if [[ $(jq '(.variants // []) | length' <<<"$item_json") -eq 0 ]]; then
      echo "pg-disk-reclaimer: item '$id' is informational-only (no variants) and cannot be selected" >&2
      had_bad_id=1
      continue
    fi

    if [[ $(jq --argjson n "$max_aggressiveness" '(.variants | map(.aggressiveness) | min) <= $n' <<<"$item_json") != "true" ]]; then
      local min_aggressiveness
      min_aggressiveness=$(jq '.variants | map(.aggressiveness) | min' <<<"$item_json")
      echo "pg-disk-reclaimer: item '$id' requires aggressiveness >= $min_aggressiveness, but --aggressiveness $max_aggressiveness was given" >&2
      had_bad_id=1
      continue
    fi

    good_ids+=("$id")
  done

  local ids_json
  if [[ ${#good_ids[@]} -eq 0 ]]; then
    ids_json='[]'
  else
    ids_json=$(printf '%s\n' "${good_ids[@]}" | jq -R . | jq -s .)
  fi

  jq --argjson n "$max_aggressiveness" --argjson ids "$ids_json" '
    [
      .[]
      | select(.id as $id | $ids | index($id) != null)
      | . as $item
      | ($item.variants // []) as $variants
      | ($variants | map(select(.aggressiveness <= $n))) as $qualifying
      | select(($qualifying | length) > 0)
      | ($qualifying | max_by(.aggressiveness)) as $chosen
      | ($item | {id, description, path})
        + (if $item.sizeCommand then {sizeCommand: $item.sizeCommand} else {} end)
        + (if $item.sizeKind then {sizeKind: $item.sizeKind} else {} end)
        + (if $item.sizeMethod then {sizeMethod: $item.sizeMethod} else {} end)
        + (if $item.heldSizeCommand then {heldSizeCommand: $item.heldSizeCommand} else {} end)
        + (if $item.displayTimeoutSeconds then {displayTimeoutSeconds: $item.displayTimeoutSeconds} else {} end)
        + ($chosen | {aggressiveness, variantDescription, dryRunCommand, removeCommand})
    ]
  ' "$path"

  if [[ $had_bad_id -eq 1 ]]; then
    return 1
  fi
  return 0
}

# pgdr_path_exists: true if PATH (a trusted, operator-authored registry `path`
# string, e.g. "~/.cache/uv") currently exists on disk. Deliberately
# unquoted inside eval -- this is what lets `~` expand; quoting $1 here
# would silently break tilde expansion and make every ~-based item look
# nonexistent. Same trust model as this file's other eval usages
# (dryRunCommand/removeCommand): registry data, not user input.
pgdr_path_exists() {
  eval "[[ -e $1 ]]" 2>/dev/null
}

# PGDR_DISPLAY_TIMEOUT_SECONDS: per-item ceiling (wall-clock seconds) on how
# long cmd_list will wait on one item's displayCommand. Overridable via the
# environment (tests use a short value so a deliberately-slow fixture
# doesn't make the suite slow). A single displayCommand -- e.g. `du` over a
# large/networked/permission-restricted volume -- has been observed to take
# 1-2 minutes on its own; this bounds that cost per item instead of letting
# one pathological item dominate the whole listing. An item MAY override this
# ceiling with its own registry field displayTimeoutSeconds (a positive
# integer, enforced by pgdr_validate_registry) -- for a known-slow item that
# is worth waiting on; items without the field keep this global ceiling.
: "${PGDR_DISPLAY_TIMEOUT_SECONDS:=10}"

# pgdr_tcc_denied: returns 0 when TEXT (a failed command's captured output)
# shows a macOS TCC denial -- "Operation not permitted" (EPERM), which is what
# `du`/`ls` print for a TCC-protected directory (e.g. ~/.Trash) when the
# invoking terminal lacks Full Disk Access (bead pg2-qqyq5). Plain
# "Permission denied" (EACCES) is deliberately NOT matched: that is an
# ordinary unreadable subdirectory, whose partial total is still meaningful.
# TCC is different because `du` then prints a total of 0 for the whole
# protected directory, which reads as "empty" when the real answer is
# "unknown". Callers MUST only consult this for a NON-ZERO exit, so a command
# that merely prints those words successfully is never misread.
pgdr_tcc_denied() {
  [[ ${1:-} == *"Operation not permitted"* ]]
}

# pgdr_display_output: runs displayCommand under a timeout ceiling -- the
# optional second argument (the item's displayTimeoutSeconds), else
# PGDR_DISPLAY_TIMEOUT_SECONDS -- and ALWAYS prints something usable to stdout, returning 0
# regardless of what displayCommand did -- a display command is purely
# informational (see cmd_list below), so its failure or slowness must never
# stop or abort the listing of other items.
#
# `timeout` needs an actual child process to police, so this runs the
# (trusted, operator-authored) command string via `bash -c` rather than
# `eval` in the current shell -- `eval` has no separate process for
# `timeout` to kill, and a bare `$(eval "$cmd")` assignment is exactly what
# used to make one failing displayCommand (a `du` that hit a
# permission-denied subdirectory) abort the ENTIRE script: this function
# runs under the nix wrapper's `set -euo pipefail`, where a failing command
# substitution used as a plain assignment is fatal, so the exit status is
# always captured and checked explicitly here rather than left to trigger
# that.
#
# stdout and stderr are captured together: on failure/timeout the command's
# own partial output (e.g. `du`'s real total alongside its permission
# warnings) is still shown, labeled with the exit status, rather than
# thrown away -- seeing a plausible number beats seeing nothing.
pgdr_display_output() {
  local display_command="$1"
  local timeout_seconds="${2:-$PGDR_DISPLAY_TIMEOUT_SECONDS}"
  local out status

  # NOT `out=$(...); status=$?` -- that bare assignment is a plain simple
  # command whose exit status is the command substitution's, and it is
  # exactly the shape that made cmd_list's OLD implementation abort the
  # whole script under `set -e` on a non-zero-exit display command. Putting
  # it as the condition of an `if` is what actually makes the failure
  # non-fatal (the same reason cmd_reclaim already wraps its evals in
  # `if ! eval ...`): commands tested by `if`/`!` are exempt from
  # triggering `errexit`. (Caught by manually running this against the real
  # registry under `set -euo pipefail` -- like the nix-wrapped binary runs
  # it -- since bats' own `run` helper neutralizes `errexit` and so cannot
  # exercise this failure mode at all.)
  if out=$(timeout "$timeout_seconds" bash -c "$display_command" 2>&1 </dev/null); then
    status=0
  else
    status=$?
  fi

  if [[ $status -eq 124 ]]; then
    printf '(display command timed out after %ss)\n' "$timeout_seconds"
  elif [[ $status -ne 0 ]] && pgdr_tcc_denied "$out"; then
    # macOS TCC denial: the command's partial output (a bare "0" from du) is
    # misleading, so it is dropped in favor of an explicit reason.
    printf '(size unavailable (no Full Disk Access))\n'
  elif [[ $status -ne 0 ]]; then
    printf '(display command exited %s)\n' "$status"
    [[ -n $out ]] && printf '%s\n' "$out"
  else
    printf '%s\n' "$out"
  fi

  return 0
}

# cmd_list: implements the `list` subcommand.
#
# Grammar: list [--aggressiveness N] [-v|--verbose]
#   --aggressiveness N (optional): a selection ceiling. With no ceiling,
#     every registered item is listed, including zero-variant
#     (informational-only) items. With a ceiling, the listing is
#     restricted to items with at least one variant <= N -- reusing
#     pgdr_select_variants' own Case A "at least one qualifying variant"
#     filter (rather than re-implementing the <= N logic by hand) to
#     decide INCLUSION only. A zero-variant item never has a qualifying
#     variant under any ceiling, so it is naturally excluded once a
#     ceiling is given, exactly like pgdr_select_variants' own Case A
#     behavior.
#   -v|--verbose (optional): show items whose `path` does not currently
#     exist on disk. Without this flag such items are skipped entirely
#     (no output at all) -- see the path-existence guard below.
#
# For each included item whose `path` exists, this prints a header block
# (ID/DESCRIPTION/AGGRESSIVENESS -- EVERY aggressiveness value the item has
# a variant for, not just the single highest-qualifying variant
# pgdr_select_variants would choose; a zero-variant item shows "-"), then
# the verbatim output of running its displayCommand (via
# pgdr_display_output, bounded by the item's displayTimeoutSeconds or else
# PGDR_DISPLAY_TIMEOUT_SECONDS, and never fatal to the run), then a "---" separator line and a blank line before
# the next item. A fixed-width table was tried here before, but
# Every included item's displayCommand runs CONCURRENTLY (each into its own
# temp file, then printed in registry order), so the listing's wall time is
# roughly the slowest item rather than the sum of all of them.
# displayCommand strings have no contract to produce single-line output --
# one registry entry's `find ... -exec du -sh {} +` legitimately prints one
# line PER matched file -- so a table row is the wrong shape; this
# header/output/separator block has no such assumption.
#
# Path-existence guard (operator-reported dogfooding feedback): every
# registry item's `path` is the generic, cheap "is there anything here at
# all" signal -- if it doesn't exist on this machine, there is nothing to
# reclaim for that item, full stop. Without --verbose such an item is
# skipped entirely (no header, no separator -- silence, since "print
# nothing when there's nothing to reclaim" was the reported expectation).
# With --verbose the header block still prints, followed by one
# "(path '...' does not exist -- nothing to do)" line INSTEAD of running
# displayCommand -- this also avoids running e.g. `du -sh` against a path
# that isn't there, whose stderr (`du: cannot access ...`) was the other
# half of the reported noise.
#
# Exit status: 0 on success (including an empty listing when a ceiling
# excludes everything, every included item's path is missing and --verbose
# was not given, or when every included item's displayCommand itself
# failed/timed out -- those are reported inline, not treated as a listing
# failure); 1 if the registry fails to load/validate, or an option is
# malformed.
cmd_list() {
  local max_aggressiveness=""
  local verbose=0

  while [[ $# -gt 0 ]]; do
    case "$1" in
    --aggressiveness)
      if [[ -z ${2:-} ]]; then
        echo "pg-disk-reclaimer: --aggressiveness requires a value" >&2
        return 1
      fi
      max_aggressiveness="$2"
      shift 2
      ;;
    -v | --verbose)
      verbose=1
      shift
      ;;
    -*)
      echo "pg-disk-reclaimer: unknown option '$1'" >&2
      return 1
      ;;
    *)
      echo "pg-disk-reclaimer: unexpected argument '$1'" >&2
      return 1
      ;;
    esac
  done

  local registry_path
  registry_path="$(pgdr_default_registry_path)"

  if ! pgdr_read_registry "$registry_path" >/dev/null; then
    return 1
  fi

  # Which item ids to include. No ceiling: every item. A ceiling: reuse
  # pgdr_select_variants' Case A qualifying-variant filter to decide
  # inclusion (its output already silently excludes non-qualifying and
  # zero-variant items) -- we only need the resulting ids here, not its
  # single-chosen-variant fields.
  local included_ids_json
  if [[ -n $max_aggressiveness ]]; then
    local selected
    if ! selected=$(pgdr_select_variants "$registry_path" "$max_aggressiveness"); then
      return 1
    fi
    included_ids_json=$(jq -c '[.[].id]' <<<"$selected")
  else
    included_ids_json=$(jq -c '[.[].id]' "$registry_path")
  fi

  # Build display rows straight from the registry (not from
  # pgdr_select_variants' output): the listing shows every aggressiveness
  # value an item HAS variants for, not just the one chosen variant
  # pgdr_select_variants would pick.
  local rows
  rows=$(jq -c --argjson ids "$included_ids_json" '
    [
      .[]
      | select(.id as $id | $ids | index($id) != null)
      | {
          id,
          description,
          path,
          displayCommand,
          displayTimeoutSeconds: (
            if .displayTimeoutSeconds == null then "" else (.displayTimeoutSeconds | floor | tostring) end
          ),
          aggressiveness: ((.variants // []) | map(.aggressiveness))
        }
    ]
  ' "$registry_path")

  # Pass 1: start every existing-path item's displayCommand in the
  # background, each writing to its own file under out_dir (named by row
  # index). pgdr_display_output always returns 0, so a failing/slow item
  # never disturbs its siblings.
  local out_dir
  out_dir=$(mktemp -d)
  local idx=0 row path display_command item_timeout
  while IFS= read -r row; do
    path=$(jq -r '.path' <<<"$row")
    if pgdr_path_exists "$path"; then
      display_command=$(jq -r '.displayCommand' <<<"$row")
      item_timeout=$(jq -r '.displayTimeoutSeconds' <<<"$row")
      pgdr_display_output "$display_command" "${item_timeout:-$PGDR_DISPLAY_TIMEOUT_SECONDS}" \
        >"$out_dir/$idx" </dev/null &
    fi
    idx=$((idx + 1))
  done < <(jq -c '.[]' <<<"$rows")
  wait || true

  # Pass 2: print in registry order.
  local id description aggressiveness_display
  idx=0
  while IFS= read -r row; do
    id=$(jq -r '.id' <<<"$row")
    description=$(jq -r '.description' <<<"$row")
    path=$(jq -r '.path' <<<"$row")
    aggressiveness_display=$(jq -r '
      .aggressiveness
      | if length == 0 then "-" else (map(tostring) | join(",")) end
    ' <<<"$row")

    if pgdr_path_exists "$path"; then
      printf 'ID: %s\n' "$id"
      printf 'DESCRIPTION: %s\n' "$description"
      printf 'AGGRESSIVENESS: %s\n' "$aggressiveness_display"
      cat "$out_dir/$idx"
      printf -- '---\n\n'
    elif [[ $verbose -eq 1 ]]; then
      printf 'ID: %s\n' "$id"
      printf 'DESCRIPTION: %s\n' "$description"
      printf 'AGGRESSIVENESS: %s\n' "$aggressiveness_display"
      printf "(path '%s' does not exist -- nothing to do)\n" "$path"
      printf -- '---\n\n'
    fi
    idx=$((idx + 1))
  done < <(jq -c '.[]' <<<"$rows")

  rm -rf "$out_dir"
  return 0
}

# pgdr_command_exists: returns 0 if TOKEN resolves as something bash could
# actually invoke -- a binary on PATH, a builtin, or a function currently
# defined in this shell (which includes every pgdr_*/cmd_* function, since
# pg-disk-reclaimer.bash is always sourced before any subcommand runs) --
# and 1 otherwise.
#
# `command -v` alone already resolves a currently-defined function (bash
# feature, not POSIX-guaranteed), so the `declare -F` fallback below is
# belt-and-suspenders rather than load-bearing today -- kept because the
# bead's contract is phrased as the disjunction of the two, and dropping it
# would make that contract rely on an unstated bash-only behavior of
# `command -v`.
pgdr_command_exists() {
  local token="$1"
  command -v "$token" >/dev/null 2>&1 && return 0
  declare -F "$token" >/dev/null 2>&1 && return 0
  return 1
}

# pgdr_validate_commands_exist: best-effort 4th check, layered on top of an
# ALREADY schema-validated registry at PATH (pgdr_validate_registry's
# checks 1-3) -- for every command string in the registry (each item's
# displayCommand, and each variant's dryRunCommand/removeCommand), extracts
# its leading whitespace-delimited token and confirms it resolves via
# pgdr_command_exists.
#
# Deliberately best-effort: it CANNOT validate arbitrary shell logic inside
# a command string -- a pipe, a subshell, or a later command in a `&&`
# chain -- only that the first invoked command/function exists. A command
# whose leading word is a shell variable assignment (NAME=value, e.g.
# `procs=$(/bin/ps -axo comm=) || ...`) is skipped, because the first
# invoked command is not knowable without parsing the shell. See also
# cmd_validate below, --help, and the tldr page.
#
# Fails fast: on the first item/field whose leading token does not
# resolve, prints one descriptive message to stderr (naming the item id,
# the field, and the token) and returns 1. Prints nothing and returns 0 on
# success.
pgdr_validate_commands_exist() {
  local path="$1"
  local entry

  while IFS= read -r entry; do
    local id field cmd token
    id=$(jq -r '.id' <<<"$entry")
    field=$(jq -r '.field' <<<"$entry")
    cmd=$(jq -r '.cmd' <<<"$entry")

    read -r token _ <<<"$cmd"

    # A leading variable assignment: the first invoked command cannot be
    # known without parsing shell, so skip the existence check.
    [[ "$token" =~ ^[A-Za-z_][A-Za-z0-9_]*= ]] && continue

    if ! pgdr_command_exists "$token"; then
      echo "pg-disk-reclaimer: registry '$path' item '$id' has a $field whose command does not exist: '$token'" >&2
      return 1
    fi
  done < <(jq -c '
    .[] as $item
    | ($item.id) as $id
    | (
        [{id: $id, field: "displayCommand", cmd: $item.displayCommand}]
        + (if $item.sizeCommand then [{id: $id, field: "sizeCommand", cmd: $item.sizeCommand}] else [] end)
        + (if $item.heldSizeCommand then [{id: $id, field: "heldSizeCommand", cmd: $item.heldSizeCommand}] else [] end)
        + (($item.variants // []) | to_entries | map({
            id: $id,
            field: ("variants[" + (.key | tostring) + "].dryRunCommand"),
            cmd: .value.dryRunCommand
          }))
        + (($item.variants // []) | to_entries | map({
            id: $id,
            field: ("variants[" + (.key | tostring) + "].removeCommand"),
            cmd: .value.removeCommand
          }))
      )[]
  ' "$path")

  return 0
}

# cmd_validate: implements the `validate` subcommand.
#
# Grammar: validate [path]
#   [path] (optional): registry file to validate. Defaults to
#     pgdr_default_registry_path when omitted, so `pg-disk-reclaimer
#     validate` with no args checks the registry that list/reclaim would
#     actually load.
#
# Runs pgdr_validate_registry's checks 1-3 (JSON parses; every item has its
# required fields and a unique id; every variant has its required fields
# and a unique, non-negative aggressiveness) FIRST, then
# pgdr_validate_commands_exist's best-effort command-existence check --
# unlike checks 1-3, this 4th check is validate-only and NOT shared with
# the list/reclaim load path, since a malformed command string doesn't
# stop list/reclaim from loading the registry itself.
#
# On the first failure from either stage, that stage's own descriptive
# stderr message is left as-is and cmd_validate returns 1 without adding
# anything further. On success, prints one confirmation line to stdout and
# returns 0 -- pgdr_validate_registry deliberately stays silent on success
# so callers can layer their own reporting on top; this is that reporting.
cmd_validate() {
  local path="${1:-$(pgdr_default_registry_path)}"

  if [[ ! -f $path ]]; then
    echo "pg-disk-reclaimer: registry file not found: $path" >&2
    return 1
  fi

  if ! pgdr_validate_registry "$path"; then
    return 1
  fi

  if ! pgdr_validate_commands_exist "$path"; then
    return 1
  fi

  echo "pg-disk-reclaimer: registry '$path' is valid"
  return 0
}

# PGDR_CONFIRM_GATE_LEVEL: the aggressiveness level at and above which
# cmd_reclaim --apply asks for ONE interactive pgdr_confirm, before any
# removeCommand runs, that gates the whole run. Authoritative definition of
# the whole 0-5 scale: docs/aggressiveness-scale.md (next to this file); a
# bats drift test (tests/test-pg-disk-reclaimer-scale-docs.bats) asserts that
# document's confirm-gate marker equals this value, so change both together.
PGDR_CONFIRM_GATE_LEVEL=4

# pgdr_confirm: prints PROMPT on the controlling terminal (/dev/tty) and reads
# a y/N answer from it. Returns 0 for an explicit y/yes, 1 for anything else
# (the safe default), and 2 when there is no controlling terminal to ask on,
# so the caller can say so instead of reporting a decline.
#
# The prompt is written to /dev/tty explicitly. `read -p` writes its prompt to
# stderr, and a `2>/dev/null` on the read (as an earlier version had) discarded
# it, leaving the operator staring at a hung-looking tool (bead pg2-6zh4ni).
#
# Deliberately uses /dev/tty rather than stdin: cmd_reclaim's confirmation MUST
# NOT be bypassable by piping an answer in (e.g. `yes | pg-disk-reclaimer
# reclaim --apply --aggressiveness 5`), since that pipe is exactly the
# non-interactive path -- cron/Taskfile/CI -- the gate exists to keep
# impossible (operator decision, final; see cmd_reclaim below).
#
# Kept as its own small function precisely so a caller/bats test can
# override/stub it out instead of touching a real terminal. The one test that
# exercises the real function does so under a pty (tests/test-pg-disk-reclaimer-
# confirm-pty.bats), never against the test runner's own terminal.
pgdr_confirm() {
  local prompt="$1"
  local reply=""

  if ! { : >/dev/tty; } 2>/dev/null; then
    return 2
  fi

  printf '%s' "$prompt" >/dev/tty
  # End of input (Ctrl-D) is a decline. The terminal echoes it as ^D without a
  # newline, so one is printed here to keep the caller's "not confirmed" line
  # off the prompt line. An `if` condition, so a failed read is errexit-safe.
  if ! IFS= read -r reply </dev/tty; then
    printf '\n' >/dev/tty
  fi

  pgdr_reply_is_yes "$reply"
}

# pgdr_reply_is_yes: returns 0 for exactly y, Y, yes, YES or Yes-in-any-case
# (a whole-word match: no surrounding space, no trailing text), else 1.
pgdr_reply_is_yes() {
  case "$1" in
  [yY] | [yY][eE][sS])
    return 0
    ;;
  *)
    return 1
    ;;
  esac
}

# PGDR_SIZE_TIMEOUT_SECONDS: ceiling (wall-clock seconds) on how long
# cmd_reclaim waits to size ONE item (bead pg2-es6fn). Separate from
# PGDR_DISPLAY_TIMEOUT_SECONDS because a reclaim is a deliberate action where
# the operator wants the number for the biggest trees (a `du` over a
# 65 GB cache), not a quick listing. Resolved per item by
# pgdr_item_size_timeout, which raises it to the item's own
# displayTimeoutSeconds when that is larger.
: "${PGDR_SIZE_TIMEOUT_SECONDS:=60}"

# PGDR_LONG_LINE_CHARS: a dry-run output line longer than this is collapsed to
# a short summary unless -v is given (bead pg2-es6fn). `go clean -n -cache`
# prints ONE `rm -rf` line naming all 256 hash dirs.
: "${PGDR_LONG_LINE_CHARS:=200}"

# pgdr_item_size_timeout: echoes the size-computation ceiling for one item.
# It is PGDR_SIZE_TIMEOUT_SECONDS, raised to the item's own
# displayTimeoutSeconds (from the item's selection JSON, $1) when that is
# larger: an item whose registry entry declares that it needs N seconds to
# be measured gets at least N seconds when `reclaim` sizes it too, while the
# env var can still raise every item's ceiling. A missing, null, or
# non-numeric per-item value falls back to the global ceiling.
pgdr_item_size_timeout() {
  local item="${1:-}" item_timeout=""
  if [[ -n $item ]]; then
    item_timeout=$(jq -r '.displayTimeoutSeconds // empty' <<<"$item" 2>/dev/null) || item_timeout=""
  fi
  if [[ $item_timeout =~ ^[0-9]+$ ]] && ((item_timeout > PGDR_SIZE_TIMEOUT_SECONDS)); then
    printf '%s\n' "$item_timeout"
  else
    printf '%s\n' "$PGDR_SIZE_TIMEOUT_SECONDS"
  fi
}

# pgdr_format_kb: renders a KiB count as a short human size (K/M/G/T, one
# decimal above 1 MiB). Pure integer arithmetic -- no awk/locale dependence.
pgdr_format_kb() {
  local kb="$1"
  local -a units=(K M G T)
  local i=0
  local tenths

  if ((kb < 1024)); then
    printf '%dK\n' "$kb"
    return 0
  fi

  tenths=$((kb * 10))
  while ((tenths >= 10240 && i < 3)); do
    tenths=$((tenths / 1024))
    i=$((i + 1))
  done
  printf '%d.%d%s\n' $((tenths / 10)) $((tenths % 10)) "${units[$i]}"
}

# pgdr_size_kb: computes the reclaimable size of one item, in KiB.
#
# Usage: pgdr_size_kb <path> <size-command-or-empty> <timeout-seconds>
#
# With a non-empty size command (the item's optional `sizeCommand`, for items
# where `du` over the path is not meaningful -- e.g. nix-store-gc, whose path
# is the whole store) that command is the size source; otherwise it is
# `du -sk <path>`. Both are trusted operator-authored registry strings, run
# via `bash -c` under `timeout` (same trust model and reasoning as
# pgdr_display_output). The first whitespace-delimited field of the first
# output line is the KiB count; a nonzero exit is tolerated when that field
# is numeric (du prints a real total alongside its permission warnings).
#
# On success prints the integer KiB to stdout and returns 0. On failure
# prints a short human reason to stdout (e.g. "timed out after 60s", or
# "no Full Disk Access" when a nonzero exit printed macOS's TCC
# "Operation not permitted" -- see pgdr_tcc_denied) and
# returns 1 -- never silent, so the caller can print an explicit unknown
# marker. Always safe under `set -e` (statuses are captured in `if`).
pgdr_size_kb() {
  local path="$1" size_command="$2" timeout_seconds="$3"
  local cmd out status first

  if [[ -n $size_command ]]; then
    cmd="$size_command"
  else
    cmd="du -sk $path"
  fi

  # stderr goes to a scratch file (never mixed into $out, whose first line is
  # the number) so a macOS TCC denial can still be recognised below.
  local err_file err=""
  err_file=$(mktemp)
  if out=$(timeout "$timeout_seconds" bash -c "$cmd" 2>"$err_file" </dev/null); then
    status=0
  else
    status=$?
  fi
  err=$(<"$err_file")
  rm -f "$err_file"

  if [[ $status -eq 124 ]]; then
    printf 'timed out after %ss\n' "$timeout_seconds"
    return 1
  fi

  # A TCC denial (bead pg2-qqyq5) makes du print a total of 0 for the whole
  # protected directory -- a number that parses fine but means "unknown".
  if [[ $status -ne 0 ]] && pgdr_tcc_denied "$err"; then
    printf 'no Full Disk Access\n'
    return 1
  fi

  first=""
  read -r first _ <<<"$out" || true
  if [[ $first =~ ^[0-9]+$ ]]; then
    printf '%s\n' "$first"
    return 0
  fi

  if [[ -n $size_command ]]; then
    printf 'size command gave no number\n'
  else
    printf 'du gave no number\n'
  fi
  return 1
}

# pgdr_kind_index: echoes the bucket index (0-3) of a size KIND, in the fixed
# order exact, estimate, upper_bound, lower_bound; an unrecognised kind is
# treated as the weakest case it could be mistaken for, never as exact -- but
# pgdr_validate_registry already rejects those, so this is belt-and-suspenders.
pgdr_kind_index() {
  case "$1" in
  exact) echo 0 ;;
  estimate) echo 1 ;;
  upper_bound) echo 2 ;;
  lower_bound) echo 3 ;;
  *) echo 1 ;;
  esac
}

# pgdr_kind_prefix: the number prefix that tells a reader which way a non-
# exact size can be wrong: "~" for an estimate, "<=" for an upper bound, ">="
# for a lower bound, nothing for an exact size.
pgdr_kind_prefix() {
  case "$1" in
  estimate) printf '~\n' ;;
  upper_bound) printf '<=\n' ;;
  lower_bound) printf '>=\n' ;;
  *) printf '\n' ;;
  esac
}

# pgdr_size_label: renders one known size (KB, in KiB) for its KIND and
# METHOD (bead pg2-0tj7h). An exact size is the bare number (no suffix, so an
# all-exact run reads exactly as it did before the size contract existed); any
# other kind carries its prefix and a "(<kind>: <method>)" suffix, e.g.
# "~972.8M (estimate: sqlite-closure)".
pgdr_size_label() {
  local kind="$1" method="$2" kb="$3"
  if [[ $kind == exact ]]; then
    pgdr_format_kb "$kb"
  else
    printf '%s%s (%s: %s)\n' "$(pgdr_kind_prefix "$kind")" "$(pgdr_format_kb "$kb")" "$kind" "$method"
  fi
}

# pgdr_total_line: renders the closing total from per-kind buckets (bead
# pg2-0tj7h). Usage: pgdr_total_line <word> <held-kb> <unknown> then the
# four (kb, count) pairs for exact, estimate, upper_bound, lower_bound, then
# an optional failed-item count (bead pg2-c8weu; default 0).
# Kinds are NEVER merged into one number. When every sized item is exact
# (including "nothing was sized") the legacy
# "total <word>: X (N sized, M unknown)" line is printed unchanged; otherwise
# each non-empty bucket is shown as "<prefix><size> <kind>", joined by " + ",
# with a count breakdown that omits empty buckets. A non-zero HELD total is
# appended as "; held, not removable: X" and is never added into any bucket.
# A non-zero FAILED count (items whose dry-run or remove command exited
# non-zero) is appended last as "; N item(s) failed, excluded from total":
# the total (sizes, buckets AND held) sums only items whose command
# succeeded, and this marker says so rather than letting the total silently
# disagree with the per-item lines (bead pg2-c8weu).
pgdr_total_line() {
  local word="$1" held_kb="$2" unknown="$3"
  shift 3
  local failed="${9:-0}"
  local -a kb=("$1" "$3" "$5" "$7") n=("$2" "$4" "$6" "$8")
  local -a kinds=(exact estimate upper_bound lower_bound)
  local -a count_words=(exact estimated upper_bound lower_bound)
  local line parts="" counts="" i

  if ((n[1] + n[2] + n[3] == 0)); then
    line=$(printf 'total %s: %s (%s sized, %s unknown)' "$word" "$(pgdr_format_kb "${kb[0]}")" "${n[0]}" "$unknown")
  else
    for i in 0 1 2 3; do
      ((n[i] > 0)) || continue
      parts+="${parts:+ + }$(pgdr_kind_prefix "${kinds[i]}")$(pgdr_format_kb "${kb[i]}") ${kinds[i]}"
      counts+="${counts:+, }${n[i]} ${count_words[i]}"
    done
    ((unknown > 0)) && counts+="${counts:+, }$unknown unknown"
    line=$(printf 'total %s: %s (%s)' "$word" "$parts" "$counts")
  fi

  if ((held_kb > 0)); then
    line+="; held, not removable: $(pgdr_format_kb "$held_kb")"
  fi
  if ((failed > 0)); then
    line+="; $failed item(s) failed, excluded from total"
  fi
  printf '%s\n' "$line"
}

# pgdr_print_dry_run_output: prints a dry-run command's captured output
# (OUT, $3), collapsing any line longer than PGDR_LONG_LINE_CHARS unless
# VERBOSE ($2) is 1. A long `rm ...` line becomes
# "would remove N paths under <item path>" (N = non-flag words after `rm`);
# any other long line is truncated with its char count. Under VERBOSE the
# raw line is printed as well (instead of only the truncation for non-rm
# lines).
pgdr_print_dry_run_output() {
  local item_path="$1" verbose="$2" out="$3"
  local line n w
  local -a words

  [[ -z $out ]] && return 0

  while IFS= read -r line; do
    if ((${#line} <= PGDR_LONG_LINE_CHARS)); then
      printf '%s\n' "$line"
    elif [[ $line == "rm "* ]]; then
      read -ra words <<<"$line"
      n=0
      for w in "${words[@]:1}"; do
        [[ $w == -* ]] || n=$((n + 1))
      done
      printf 'would remove %s paths under %s\n' "$n" "$item_path"
      [[ $verbose -eq 1 ]] && printf '%s\n' "$line"
    elif [[ $verbose -eq 1 ]]; then
      printf '%s\n' "$line"
    else
      printf '%s... [%s chars; use -v for the raw line]\n' "${line:0:100}" "${#line}"
    fi
  done <<<"$out"

  return 0
}

# pgdr_reclaim_size_item: sizes selected item I of a cmd_reclaim run and records
# the result in the caller's per-item arrays (bash dynamic scope: it reads
# r_item[I] and r_path[I], and sets r_size_kb[I], r_size_label[I], r_held_kb[I]
# and r_held_label[I], all declared by cmd_reclaim). Never fails: a failing size
# is an explicit "unknown (<reason>)" label, errexit-safe under the nix
# wrapper's `set -euo pipefail`.
pgdr_reclaim_size_item() {
  local idx="$1"
  local item="${r_item[idx]}" path="${r_path[idx]}"
  local size_command size_kind size_method held_command size_timeout
  local size_result held_result
  size_command=$(jq -r '.sizeCommand // ""' <<<"$item")
  size_kind=$(jq -r '.sizeKind // "exact"' <<<"$item")
  size_method=$(jq -r '.sizeMethod // "du"' <<<"$item")
  held_command=$(jq -r '.heldSizeCommand // ""' <<<"$item")
  size_timeout=$(pgdr_item_size_timeout "$item")

  r_size_kb[idx]=""
  r_held_kb[idx]=""
  r_held_label[idx]=""
  # Real clock, not pgdr_now_us: a scripted PGDR_NOW_CMD sequence must not shift.
  local size_t0=${EPOCHREALTIME/[.,]/}
  # NOT a bare $(...) assignment: a failing size computation must be an explicit
  # "unknown" marker, never fatal under `set -euo pipefail`.
  if size_result=$(pgdr_size_kb "$path" "$size_command" "$size_timeout"); then
    r_size_kb[idx]="$size_result"
    r_size_label[idx]=$(pgdr_size_label "$size_kind" "$size_method" "$size_result")
    # Held size (removable but for a safety guard, e.g. a dirty worktree):
    # sized only after the main size succeeded, under its OWN timeout, so a
    # held failure/timeout is an explicit marker here and can never void the
    # main size. Same `if x=$(...)` capture as the main size (errexit-safe).
    if [[ -n $held_command ]]; then
      if held_result=$(pgdr_size_kb "$path" "$held_command" "$size_timeout"); then
        if ((held_result > 0)); then
          r_held_kb[idx]="$held_result"
          r_held_label[idx]=$(pgdr_format_kb "$held_result")
        fi
      else
        r_held_label[idx]="unknown ($held_result)"
      fi
    fi
  else
    r_size_label[idx]="unknown ($size_result)"
  fi
  # Sizing wall time (main plus held size), recorded in the item's run-log row
  # so time spent sizing is attributed rather than unaccounted.
  local size_t1=${EPOCHREALTIME/[.,]/}
  r_sizing_s[idx]=$(pgdr_duration_s "$((10#$size_t0))" "$((10#$size_t1))")
}

# cmd_reclaim: implements the `reclaim` subcommand.
#
# Reclaimable-size reporting (bead pg2-es6fn): every item cmd_reclaim runs
# (dry run or --apply) gets a "<id>: size: <size>" line -- or an explicit
# "size: unknown (<reason>)" marker, never silence -- computed by
# pgdr_size_kb (the item's optional `sizeCommand`, else `du -sk` over its
# path) under pgdr_item_size_timeout, and the run ends with a
# "total reclaimable|reclaimed: <size> (N sized, M unknown)" line that sums
# ONLY the known sizes. Skipped items (missing path, declined confirm gate)
# and items whose command failed get no total contribution.
#
# Size contract (bead pg2-0tj7h): a size MUST say what the number means.
# Each item MAY declare, in the registry, sizeKind (exact | estimate |
# upper_bound | lower_bound; default exact), sizeMethod (short tag, default
# du), sizeBasis (documentation only, NEVER printed; required whenever
# sizeKind is not exact) and heldSizeCommand. The kind is static registry
# metadata, not runtime output: sizeCommand keeps printing a bare KiB
# integer, and ONLY ITS FIRST OUTPUT LINE is read (first whitespace-
# delimited field). Rendering:
#   exact                no suffix:   "size: 65.3G"
#   estimate             "~" prefix:  "size: ~972.8M (estimate: sqlite-closure)"
#   upper_bound          "<=" prefix: "size: <=3.0G (upper_bound: <method>)"
#   lower_bound          ">=" prefix: "size: >=1.0G (lower_bound: <method>)"
# The closing total NEVER merges kinds into one number: one bucket per kind,
# empty buckets omitted, e.g.
#   total reclaimable: 65.3G exact + ~972.8M estimate (1 exact, 1 estimated, 1 unknown)
# and when every sized item is exact the legacy
# "(N sized, M unknown)" line is printed byte-for-byte unchanged.
# HELD data is removable-but-for-a-safety-guard (a dirty or locked worktree;
# "not stale" and "protected" are NOT held). An item with a heldSizeCommand
# (bare KiB, same contract as sizeCommand) gets an extra
# "<id>: held, not removable: <size>" line (omitted when 0) and the total
# gains "; held, not removable: <size>". Held is sized only after the main
# size succeeded, under its own timeout, and a held failure is never fatal and
# never voids the main size; held is never added into any bucket.
# FAILED ITEMS (bead pg2-c8weu; decision: mark the total incomplete rather
# than count them): an item whose dry-run (or, under --apply, remove) command
# exits non-zero still prints its own size and held lines, but its size,
# bucket and held are NOT summed into the total -- the command did not
# complete, so the total makes no claim about it (counting it would present
# unconfirmed space as reclaimable, and as "reclaimed" under --apply, which
# is false). The total instead gains "; N item(s) failed, excluded from
# total", so per-item and total held figures can differ only when the total
# says why. A run where every item failed still prints that marked total. A
# dry run's
# captured output goes through pgdr_print_dry_run_output (long-line
# collapse, raw under -v).
#
# Grammar: reclaim --aggressiveness N [id...] [--apply [--yes|--no]] [-v|--verbose]
#   --aggressiveness N (REQUIRED): the selection ceiling. Passed straight
#     through to pgdr_select_variants, which does the actual selection --
#     see its doc comment above for the no-ids/explicit-ids semantics.
#     cmd_reclaim does NOT re-validate ids itself; pgdr_select_variants's
#     errors (unknown id, informational-only id, id above the ceiling)
#     surface as-is. A bad id among several explicit ids does NOT prevent
#     the other (good) ids from being attempted -- pgdr_select_variants
#     itself still returns a selection for the good ones (see its own doc
#     comment); cmd_reclaim runs that selection regardless of
#     pgdr_select_variants' own return status, folding a bad-id failure
#     into overall_status alongside any command failure below (bug fix,
#     bead pg2-qt7ep).
#   [id...]: explicit item ids narrowing the selection (also passed
#     straight through to pgdr_select_variants).
#   --apply: switches from the default dry run (each selected variant's
#     dryRunCommand) to the real reclaim (each selected variant's
#     removeCommand).
#   --yes|--no (optional, need --apply, mutually exclusive): answer the
#     confirmation gate below without asking.
#   -v|--verbose (optional): show a note when a selected item's path does
#     not currently exist on disk. Without this flag such an item is
#     skipped entirely (no output at all) -- see the path-existence guard
#     below.
#
# Path-existence guard (same operator-reported dogfooding feedback as
# cmd_list's guard): a selected item's `path` is the generic, cheap "is
# there anything here at all" signal -- if it doesn't exist on this
# machine, there is nothing to reclaim for that item, full stop. This is
# checked immediately before running dryRunCommand (dry-run branch) or
# removeCommand (--apply branch), in both cases before the aggressiveness
# confirm gate below (no point prompting to confirm removal of nothing).
# Without --verbose the item is skipped silently (no output, and NOT
# counted against overall_status -- matching how a declined confirm-gate
# is already handled). With --verbose one line is printed to stderr and
# the item is still skipped, still not a failure.
#
# Aggressiveness >= 4 confirmation gate (operator decision, final; one prompt
# per run, Phillip 2026-10-28, bead pg2-6zh4ni): a run prompts AT MOST ONCE,
# before any removeCommand runs, and only under --apply when some selected
# variant has aggressiveness >= PGDR_CONFIRM_GATE_LEVEL. That one answer
# gates the whole run: declining (return 2) or having no terminal to ask on
# (return 3) runs NOTHING. A dry run never prompts, at any aggressiveness.
# After the prompt nothing in the run reads input, and every command (display,
# size, dry-run, remove) gets stdin from /dev/null so one that tries to fails
# fast instead of hanging behind a prompt nobody can see. The only way to answer
# without the terminal is the explicit --yes (confirm) or --no (decline) flag on
# the command line (operator ruling, Phillip, 2026-11-04, superseding the
# earlier "no bypass of any kind" rule); there is still no env var and piped
# stdin is never read. Both require --apply and are mutually exclusive (exit 1).
# --yes runs the whole selection; --no exits 2 with nothing run, exactly like a
# typed decline. Neither changes a run whose selection has no gated item.
#
# The run is two passes: pass 1 resolves every selected item (and, under
# --apply only, sizes it), the --apply plan and the single confirmation follow,
# and pass 2 runs the items. A dry run sizes each item lazily in pass 2, just
# before printing it, so its first line appears at once. The prompt text names
# each gated item and its size, because the plan above it goes to stdout (which
# may be a file or a pager) while the prompt goes to the terminal. A gated item
# whose path does not exist is skipped before the plan, so it neither prompts
# nor counts. A bad explicit id never turns a decline or no terminal into
# status 1: those still exit 2 or 3. The stdin guarantee is stdin only: a
# command that opens /dev/tty itself (sudo, ssh) can still reach the terminal
# (docs/aggressiveness-scale.md, "Commands never prompt").
#
# dryRunCommand/removeCommand are trusted operator-authored strings from
# the registry JSON (not user input), so running them via `eval` is safe
# and matches this repo's existing pattern for trusted command strings
# (e.g. agent-script.nix).
#
# Exit status: 0 if every dry-run/remove command that actually ran
# exited 0 AND every explicitly-requested id was valid; 1 if
# --aggressiveness was missing, at least one explicitly-requested id was
# bad (unknown, informational-only, or above the ceiling), or any command
# that ran exited non-zero; 2 if the confirmation was declined; 3 if it was
# needed but there is no terminal. 2 and 3 mean nothing was run. Neither a
# bad id nor a failing item's command stops any OTHER selected item from
# being attempted.
cmd_reclaim() {
  local max_aggressiveness=""
  local apply=0
  local answer_yes=0 answer_no=0
  local verbose=0
  local ids=()

  while [[ $# -gt 0 ]]; do
    case "$1" in
    --aggressiveness)
      if [[ -z ${2:-} ]]; then
        echo "pg-disk-reclaimer: --aggressiveness requires a value" >&2
        return 1
      fi
      max_aggressiveness="$2"
      shift 2
      ;;
    --apply)
      apply=1
      shift
      ;;
    --yes)
      answer_yes=1
      shift
      ;;
    --no)
      answer_no=1
      shift
      ;;
    -v | --verbose)
      verbose=1
      shift
      ;;
    --)
      shift
      ids+=("$@")
      break
      ;;
    -*)
      echo "pg-disk-reclaimer: unknown option '$1'" >&2
      return 1
      ;;
    *)
      ids+=("$1")
      shift
      ;;
    esac
  done

  if [[ -z $max_aggressiveness ]]; then
    echo "pg-disk-reclaimer: 'reclaim' requires --aggressiveness N" >&2
    return 1
  fi

  if [[ $answer_yes -eq 1 && $answer_no -eq 1 ]]; then
    echo "pg-disk-reclaimer: --yes and --no are mutually exclusive" >&2
    return 1
  fi
  if [[ $apply -eq 0 && ($answer_yes -eq 1 || $answer_no -eq 1) ]]; then
    echo "pg-disk-reclaimer: --yes and --no answer the --apply confirmation; add --apply" >&2
    return 1
  fi

  local registry_path
  registry_path="$(pgdr_default_registry_path)"

  if ! pgdr_read_registry "$registry_path" >/dev/null; then
    return 1
  fi

  # NOT `if ! selected=$(...); then return 1; fi` -- pgdr_select_variants
  # now returns 1 for a bad explicit id while STILL printing a selection
  # for the good ones (see its doc comment); returning early here on that
  # non-zero status would throw away that selection and reproduce the
  # exact bug this fix addresses (bead pg2-qt7ep). overall_status is
  # seeded from pgdr_select_variants' status instead, and the loop below
  # always runs over whatever selection it produced.
  local selected
  local overall_status=0
  if ! selected=$(pgdr_select_variants "$registry_path" "$max_aggressiveness" "${ids[@]}"); then
    overall_status=1
  fi

  # Per-kind total buckets (exact, estimate, upper_bound, lower_bound; see
  # pgdr_kind_index) plus the separate held total -- kinds are never merged.
  local -a bucket_kb=(0 0 0 0) bucket_n=(0 0 0 0)
  local held_total_kb=0 unknown_count=0 failed_count=0
  local item

  # Pass 1: resolve every selected item into parallel arrays, so the whole
  # plan is known before anything runs. Sizing is eager only under --apply (the
  # single confirmation below needs every size, and so does the operator reading
  # the prompt); a dry run sizes each item lazily in pass 2, right before it
  # prints that item, so output starts at once instead of after the slowest
  # sizing of the run.
  local -a r_id=() r_level=() r_dry=() r_remove=() r_path=() r_item=() r_skip=() \
  r_size_kb=() r_size_label=() r_held_kb=() r_held_label=() r_kind_idx=()
  while IFS= read -r item; do
    local id aggressiveness path skip
    id=$(jq -r '.id' <<<"$item")
    path=$(jq -r '.path' <<<"$item")

    # A missing path means nothing to reclaim. Under --apply the note (stderr)
    # is printed here, before the plan; on a dry run it is deferred to pass 2 so
    # it stays in registry order among that run's stdout.
    skip=0
    if ! pgdr_path_exists "$path"; then
      [[ $verbose -eq 1 ]] || continue
      if [[ $apply -eq 1 ]]; then
        echo "pg-disk-reclaimer: '$id' path '$path' does not exist -- nothing to do, skipping" >&2
        continue
      fi
      skip=1
    fi

    aggressiveness=$(jq -r '.aggressiveness' <<<"$item")
    r_id+=("$id")
    r_level+=("$aggressiveness")
    r_dry+=("$(jq -r '.dryRunCommand' <<<"$item")")
    r_remove+=("$(jq -r '.removeCommand' <<<"$item")")
    r_path+=("$path")
    r_item+=("$item")
    r_skip+=("$skip")
    r_size_kb+=("")
    r_size_label+=("")
    r_held_kb+=("")
    r_held_label+=("")
    r_kind_idx+=("$(pgdr_kind_index "$(jq -r '.sizeKind // "exact"' <<<"$item")")")
  done < <(jq -c '.[]' <<<"$selected")

  local n_items=${#r_id[@]} i

  # Under --apply the plan (each item's size) is printed first, then the ONE
  # confirmation covers the whole run. Dry-run output stays interleaved with
  # each item's own dry-run command in pass 2.
  # Sizing every item up front exists only for the confirmation prompt, which
  # names each gated item's size. A run with no gated item (every scheduled
  # `auto` run, levels 1 to 3) has no prompt, so it sizes each item lazily in
  # pass 2 right before that item runs: its first reclaim starts at once
  # instead of after the sizing of every registered item (which took longer
  # than the whole run interval).
  local eager_sizing=0
  if [[ $apply -eq 1 ]]; then
    for ((i = 0; i < n_items; i++)); do
      if [[ ${r_level[i]} -ge $PGDR_CONFIRM_GATE_LEVEL ]]; then
        eager_sizing=1
        break
      fi
    done
  fi
  if [[ $eager_sizing -eq 1 ]]; then
    local -a gated_ids=() gated_sized=()
    for ((i = 0; i < n_items; i++)); do
      pgdr_reclaim_size_item "$i"
      printf '%s: size: %s\n' "${r_id[i]}" "${r_size_label[i]}"
      [[ -n ${r_held_label[i]} ]] && printf '%s: held, not removable: %s\n' "${r_id[i]}" "${r_held_label[i]}"
      if [[ ${r_level[i]} -ge $PGDR_CONFIRM_GATE_LEVEL ]]; then
        gated_ids+=("${r_id[i]}")
        gated_sized+=("${r_id[i]}: ${r_size_label[i]}")
      fi
    done

    if ((${#gated_ids[@]} > 0)); then
      local confirm_status=0 gated_list gated_plan
      gated_list=$(
        IFS=,
        printf '%s' "${gated_ids[*]}"
      )
      gated_plan="${gated_sized[0]}"
      for ((i = 1; i < ${#gated_sized[@]}; i++)); do
        gated_plan+=", ${gated_sized[i]}"
      done
      # The prompt names each gated item and its size itself: it goes to the
      # terminal while the plan above goes to stdout, which may be redirected
      # to a file or a pager, and the operator must see what they confirm.
      # --yes and --no answer the one confirmation without asking, so the
      # terminal is never read (operator ruling, Phillip, 2026-11-04). The plan
      # above still printed, so the output records what was answered.
      if [[ $answer_yes -eq 1 ]]; then
        confirm_status=0
      elif [[ $answer_no -eq 1 ]]; then
        confirm_status=1
      else
        pgdr_confirm "pg-disk-reclaimer: run --apply for $n_items item(s), including level $PGDR_CONFIRM_GATE_LEVEL+ item(s) ($gated_plan)? This is the only confirmation. [y/N] " || confirm_status=$?
      fi
      if [[ $confirm_status -eq 2 ]]; then
        echo "pg-disk-reclaimer: no terminal to confirm level $PGDR_CONFIRM_GATE_LEVEL+ item(s) ($gated_list); nothing was run" >&2
        return 3
      elif [[ $confirm_status -ne 0 ]]; then
        echo "pg-disk-reclaimer: not confirmed; nothing was run" >&2
        return 2
      fi
    fi
  fi

  # Pass 2: run every item. No prompt happens here, and every command gets
  # stdin from /dev/null, so a command that tries to read input fails fast
  # instead of hanging behind a prompt the operator cannot see.
  local kind_idx size_kb held_kb dry_out dry_status rm_status
  local m_t0 m_t1 m_free0 m_free1 m_freed
  pgdr_metrics_begin "$apply"
  for ((i = 0; i < n_items; i++)); do
    id="${r_id[i]}"
    kind_idx="${r_kind_idx[i]}"
    PGDR_ITEM_CAUSE=""
    PGDR_ITEM_SIZING_S=""

    if [[ $apply -eq 0 ]]; then
      if [[ ${r_skip[i]} -eq 1 ]]; then
        echo "pg-disk-reclaimer: '$id' path '${r_path[i]}' does not exist -- nothing to do, skipping" >&2
        continue
      fi

      # Lazy sizing: this item is sized now, after the previous item's output
      # was printed, not up front (see pass 1).
      pgdr_reclaim_size_item "$i"
      PGDR_ITEM_SIZING_S="${r_sizing_s[i]:-}"
      size_kb="${r_size_kb[i]}"
      held_kb="${r_held_kb[i]}"
      printf '%s: size: %s\n' "$id" "${r_size_label[i]}"
      [[ -n ${r_held_label[i]} ]] && printf '%s: held, not removable: %s\n' "$id" "${r_held_label[i]}"

      # stdout+stderr captured together so a long single-line dry run (go
      # clean -n prints its `rm -rf` line on a stream we should not guess)
      # can be collapsed; see pgdr_print_dry_run_output.
      dry_status=0
      m_t0=$(pgdr_now_us)
      dry_out=$(eval "${r_dry[i]}" 2>&1 </dev/null) || dry_status=$?
      m_t1=$(pgdr_now_us)
      if [[ $dry_status -eq $PGDR_EXIT_SKIPPED ]]; then
        # Exit 75 (EX_TEMPFAIL): the command chose to skip, retry later. Not a
        # failure and not counted as reclaimable.
        pgdr_print_dry_run_output "${r_path[i]}" "$verbose" "$dry_out"
        echo "pg-disk-reclaimer: dry-run command for '$id' skipped (exit $PGDR_EXIT_SKIPPED), retry later" >&2
        pgdr_metric_item "$id" "${r_level[i]}" skipped "$m_t0" "$m_t1" 0
      elif [[ $dry_status -eq 0 ]]; then
        pgdr_print_dry_run_output "${r_path[i]}" "$verbose" "$dry_out"
        pgdr_metric_item "$id" "${r_level[i]}" ok "$m_t0" "$m_t1" 0
        if [[ -n $size_kb ]]; then
          bucket_kb[kind_idx]=$((bucket_kb[kind_idx] + size_kb))
          bucket_n[kind_idx]=$((bucket_n[kind_idx] + 1))
          held_total_kb=$((held_total_kb + ${held_kb:-0}))
        else
          unknown_count=$((unknown_count + 1))
        fi
      else
        if pgdr_tcc_denied "$dry_out"; then
          # macOS TCC denial (bead pg2-uctbw): a dry run like
          # `ls -la ~/.Trash | wc -l` prints a misleading "0" next to ls's
          # "Operation not permitted"; drop the partial output for an
          # explicit reason, as the size path does.
          printf '(dry run unavailable (no Full Disk Access))\n'
        else
          pgdr_print_dry_run_output "${r_path[i]}" "$verbose" "$dry_out"
        fi
        echo "pg-disk-reclaimer: dry-run command for '$id' exited non-zero" >&2
        pgdr_metric_item "$id" "${r_level[i]}" failed "$m_t0" "$m_t1" 0
        overall_status=1
        failed_count=$((failed_count + 1))
      fi
      continue
    fi

    if [[ $eager_sizing -eq 0 ]]; then
      pgdr_reclaim_size_item "$i"
      printf '%s: size: %s\n' "$id" "${r_size_label[i]}"
      [[ -n ${r_held_label[i]} ]] && printf '%s: held, not removable: %s\n' "$id" "${r_held_label[i]}"
    fi
    PGDR_ITEM_SIZING_S="${r_sizing_s[i]:-}"
    size_kb="${r_size_kb[i]}"
    held_kb="${r_held_kb[i]}"
    # Run in a subshell so a registry command's own variables (a `for i in ...`
    # loop, a `cd`) cannot leak into this loop's state or into later items.
    rm_status=0
    m_free0=$(pgdr_metric_free_kb)
    m_t0=$(pgdr_now_us)
    # stderr goes to a temp file so a failed item's bounded tail can be
    # recorded in its metric row, then is replayed to the real stderr.
    m_errf=$(mktemp "${TMPDIR:-/tmp}/pgdr-item-err.XXXXXX")
    if [[ ${PGDR_ITEM_TIMEOUT_SECONDS:-0} =~ ^[1-9][0-9]*$ ]]; then
      # Bounded (scheduled `auto` runs): a bash child under `timeout`, which
      # kills the command's whole process group, so a hung registry command
      # cannot hold the run (and the launchd job) for hours.
      timeout -k 30 "$PGDR_ITEM_TIMEOUT_SECONDS" bash -c "${r_remove[i]}" </dev/null 2>"$m_errf" || rm_status=$?
      if [[ $rm_status -eq 124 || $rm_status -eq 137 ]]; then
        echo "pg-disk-reclaimer: remove command for '$id' timed out after ${PGDR_ITEM_TIMEOUT_SECONDS}s" >&2
        PGDR_ITEM_CAUSE=timeout
        # nix prints this while it waits on another gc holding the lock.
        if grep -qi 'garbage collector lock' "$m_errf" 2>/dev/null; then
          PGDR_ITEM_CAUSE=gc-lock
        fi
      fi
    else
      (eval "${r_remove[i]}") </dev/null 2>"$m_errf" || rm_status=$?
    fi
    cat "$m_errf" >&2
    m_errtail=$(pgdr_stderr_tail "$m_errf")
    rm -f "$m_errf"
    m_t1=$(pgdr_now_us)
    m_free1=$(pgdr_metric_free_kb)
    m_freed=$(pgdr_freed_bytes "$m_free0" "$m_free1")
    if [[ $rm_status -eq $PGDR_EXIT_SKIPPED ]]; then
      echo "pg-disk-reclaimer: remove command for '$id' skipped (exit $PGDR_EXIT_SKIPPED), retry later" >&2
      pgdr_metric_item "$id" "${r_level[i]}" skipped "$m_t0" "$m_t1" "$m_freed"
    elif [[ $rm_status -eq 0 ]]; then
      pgdr_metric_item "$id" "${r_level[i]}" ok "$m_t0" "$m_t1" "$m_freed"
      if [[ -n $size_kb ]]; then
        bucket_kb[kind_idx]=$((bucket_kb[kind_idx] + size_kb))
        bucket_n[kind_idx]=$((bucket_n[kind_idx] + 1))
        held_total_kb=$((held_total_kb + ${held_kb:-0}))
      else
        unknown_count=$((unknown_count + 1))
      fi
    else
      echo "pg-disk-reclaimer: remove command for '$id' exited non-zero" >&2
      pgdr_metric_item "$id" "${r_level[i]}" failed "$m_t0" "$m_t1" "$m_freed" "$m_errtail"
      overall_status=1
      failed_count=$((failed_count + 1))
    fi
  done

  # No total when nothing ran (a run where every item was skipped stays
  # silent, matching the quiet-by-default missing-path contract). A failed
  # item DID run, so a total is still printed (marked incomplete).
  if ((bucket_n[0] + bucket_n[1] + bucket_n[2] + bucket_n[3] + unknown_count + failed_count > 0)); then
    local total_word="reclaimable"
    [[ $apply -eq 1 ]] && total_word="reclaimed"
    pgdr_total_line "$total_word" "$held_total_kb" "$unknown_count" \
      "${bucket_kb[0]}" "${bucket_n[0]}" "${bucket_kb[1]}" "${bucket_n[1]}" \
      "${bucket_kb[2]}" "${bucket_n[2]}" "${bucket_kb[3]}" "${bucket_n[3]}" \
      "$failed_count"
  fi

  pgdr_metrics_flush_unless_deferred
  return "$overall_status"
}

# ---------------------------------------------------------------------------
# auto: scheduled, free-space-driven reclaim (levels 1 to 3 only).
#
# Intended for an operator launchd job. The aggressiveness is chosen from the
# free space on the Data volume; levels 4 and 5 are never chosen here (they stay
# manual and interactive). Without --apply this is a dry run.
# ---------------------------------------------------------------------------

# Defaults, in GiB of free space: below T1 run level 1, below T2 level 2, below
# T3 level 3 (and raise an alert).
: "${PGDR_AUTO_LEVEL1_BELOW_GB:=60}"
: "${PGDR_AUTO_LEVEL2_BELOW_GB:=45}"
: "${PGDR_AUTO_LEVEL3_BELOW_GB:=30}"
: "${PGDR_AUTO_MAX_LEVEL:=3}"
: "${PGDR_AUTO_VOLUME:=/System/Volumes/Data}"
# Wall-clock ceiling (seconds) on each item's remove command in an `auto
# --apply` run, so one hung or very slow item (a git scan over a huge monorepo
# took up to 6254 s) cannot hold the whole run for hours. 0 disables it.
: "${PGDR_AUTO_ITEM_TIMEOUT_SECONDS:=1800}"
# Lock directory: a second `auto` run exits at once while a live one holds it.
: "${PGDR_AUTO_LOCK_DIR:=${XDG_STATE_HOME:-${HOME:-/tmp}/.local/state}/pg-disk-reclaimer/auto.lock}"

# pgdr_auto_level_for_free_kb <free-kb> <below1-gb> <below2-gb> <below3-gb>:
# pure threshold-to-level selection. Prints 1, 2 or 3, or "none" when free
# space is at or above the first threshold. The most severe matching threshold
# wins (free space below the level-3 threshold selects 3, not 1). Thresholds
# MUST be non-increasing (below1 >= below2 >= below3); returns 1 otherwise.
pgdr_auto_level_for_free_kb() {
  local free_kb="$1" t1="$2" t2="$3" t3="$4" a
  for a in "$free_kb" "$t1" "$t2" "$t3"; do
    if [[ ! $a =~ ^[0-9]+$ ]]; then
      echo "pg-disk-reclaimer: auto: '$a' is not a non-negative integer" >&2
      return 1
    fi
  done
  if ((t1 < t2 || t2 < t3)); then
    echo "pg-disk-reclaimer: auto: thresholds must satisfy level1 >= level2 >= level3 (got $t1, $t2, $t3)" >&2
    return 1
  fi
  if ((free_kb < t3 * 1048576)); then
    echo 3
  elif ((free_kb < t2 * 1048576)); then
    echo 2
  elif ((free_kb < t1 * 1048576)); then
    echo 1
  else
    echo none
  fi
}

# pgdr_auto_free_kb <volume>: free KiB on the volume holding <volume>. The
# PGDR_AUTO_FREE_KB variable overrides it (a test seam; also lets an operator
# rehearse a level).
pgdr_auto_free_kb() {
  if [[ -n ${PGDR_AUTO_FREE_KB:-} ]]; then
    printf '%s\n' "$PGDR_AUTO_FREE_KB"
    return 0
  fi
  local free
  free=$(df -k -P "$1" 2>/dev/null | awk 'NR==2 {print $4}')
  if [[ ! $free =~ ^[0-9]+$ ]]; then
    echo "pg-disk-reclaimer: auto: cannot read free space of '$1'" >&2
    return 1
  fi
  printf '%s\n' "$free"
}

# pgdr_auto_on_battery: succeeds only when `pmset -g batt` reports that the
# machine runs on battery (its first line names "Battery Power"). A missing
# pmset, a failing pmset or any other answer (AC Power, UPS Power, no battery
# on a desktop, unparseable text) fails, so an unreadable result never silences
# the scheduled run.
pgdr_auto_on_battery() {
  local first
  first=$(pmset -g batt 2>/dev/null | head -n 1) || return 1
  [[ $first == *"Battery Power"* ]]
}

# pgdr_auto_log <json-line>: one structured line on stdout (JSONL).
pgdr_auto_log() {
  printf '%s\n' "$1"
}

# pgdr_auto_lock_acquire: takes the run lock (an atomic mkdir holding the
# owner's pid). Returns 1 when a live process holds it; a lock whose pid is
# gone is stale and is taken over.
pgdr_auto_lock_acquire() {
  local dir="$PGDR_AUTO_LOCK_DIR" owner
  mkdir -p "$(dirname "$dir")" 2>/dev/null || return 0
  if mkdir "$dir" 2>/dev/null; then
    printf '%s\n' "$$" >"$dir/pid"
    return 0
  fi
  owner=$(cat "$dir/pid" 2>/dev/null || true)
  if [[ $owner =~ ^[0-9]+$ ]] && kill -0 "$owner" 2>/dev/null; then
    return 1
  fi
  rm -rf "$dir"
  if mkdir "$dir" 2>/dev/null; then
    printf '%s\n' "$$" >"$dir/pid"
    return 0
  fi
  return 1
}

pgdr_auto_lock_release() {
  rm -rf "$PGDR_AUTO_LOCK_DIR" 2>/dev/null || true
}

# cmd_auto [--apply] [--volume PATH] [--below1-gb N] [--below2-gb N]
#          [--below3-gb N] [--max-level N] [--ignore-power]
# On battery power the run is skipped (exit 0, one JSON line with skipped=true
# and reason=battery, nothing reclaimed, no metrics); --ignore-power runs
# anyway, for a manual run from a terminal.
# --max-level N (1 to 3, default 3) caps the chosen level: free space that
# selects a higher level runs level N instead. The alert still keys on the
# level-3 threshold, so a capped run still raises it.
# Logs one JSON line per run: ts, level_chosen, free_kb_before, free_kb_after,
# bytes_reclaimed, alert, applied, duration_s, items. The reclaim output itself
# goes to stderr. An alert is a line with level "ERROR" (free space below the
# lowest threshold before the run, or still below it after).
#
# Metrics: the whole run is one spool file (see pgdr_metrics_flush); run points
# are written only for an applied run.
cmd_auto() {
  pgdr_metric_mode=auto
  PGDR_METRICS_DEFER=1
  PGDR_ITEM_RECORDS=()
  PGDR_AUTO_OUTCOME=""
  PGDR_AUTO_LEVEL=none
  PGDR_AUTO_APPLIED=0
  PGDR_AUTO_BEFORE_KB=""
  PGDR_AUTO_AFTER_KB=""
  PGDR_AUTO_T1="" PGDR_AUTO_T2="" PGDR_AUTO_T3=""
  PGDR_AUTO_T0=$(pgdr_now_us)

  local status=0
  if pgdr_auto_lock_acquire; then
    PGDR_ITEM_TIMEOUT_SECONDS="$PGDR_AUTO_ITEM_TIMEOUT_SECONDS"
    pgdr_auto_main "$@" || status=$?
    PGDR_ITEM_TIMEOUT_SECONDS=0
    pgdr_auto_lock_release
  else
    pgdr_auto_log "$(jq -cn '{ts: (now | todate), level: "INFO",
      msg: "another auto run is still running, skipping this run", skipped: true, reason: "locked"}')"
  fi

  PGDR_METRICS_DEFER=0
  if [[ -n $PGDR_AUTO_OUTCOME ]]; then
    pgdr_auto_run_points "$(pgdr_now_us)"
    pgdr_metrics_flush
  fi
  pgdr_metric_mode=manual
  return "$status"
}

pgdr_auto_main() {
  local apply=0 volume="$PGDR_AUTO_VOLUME"
  local t1="$PGDR_AUTO_LEVEL1_BELOW_GB" t2="$PGDR_AUTO_LEVEL2_BELOW_GB" t3="$PGDR_AUTO_LEVEL3_BELOW_GB"
  local max_level="$PGDR_AUTO_MAX_LEVEL" ignore_power=0

  while [[ $# -gt 0 ]]; do
    case "$1" in
    --apply)
      apply=1
      shift
      ;;
    --ignore-power)
      ignore_power=1
      shift
      ;;
    --volume | --below1-gb | --below2-gb | --below3-gb | --max-level)
      if [[ -z ${2:-} ]]; then
        echo "pg-disk-reclaimer: $1 requires a value" >&2
        return 1
      fi
      case "$1" in
      --volume) volume="$2" ;;
      --below1-gb) t1="$2" ;;
      --below2-gb) t2="$2" ;;
      --below3-gb) t3="$2" ;;
      --max-level) max_level="$2" ;;
      esac
      shift 2
      ;;
    *)
      echo "pg-disk-reclaimer: auto: unknown argument '$1'" >&2
      return 1
      ;;
    esac
  done
  PGDR_AUTO_APPLIED=$apply
  if [[ ! $max_level =~ ^[123]$ ]]; then
    echo "pg-disk-reclaimer: auto: --max-level must be 1, 2 or 3 (got '$max_level')" >&2
    PGDR_AUTO_OUTCOME=config-error
    return 1
  fi

  if ((! ignore_power)) && pgdr_auto_on_battery; then
    pgdr_auto_log "$(jq -cn --argjson apply "$apply" \
      '{ts: (now | todate), level: "INFO", msg: "on battery power, skipping the run",
        skipped: true, reason: "battery", applied: ($apply == 1)}')"
    return 0
  fi

  local before after level
  if ! before=$(pgdr_auto_free_kb "$volume"); then
    PGDR_AUTO_OUTCOME=read-error
    return 1
  fi
  PGDR_AUTO_BEFORE_KB="$before"
  if ! level=$(pgdr_auto_level_for_free_kb "$before" "$t1" "$t2" "$t3"); then
    PGDR_AUTO_OUTCOME=config-error
    return 1
  fi
  if [[ $level != none ]] && ((level > max_level)); then
    level="$max_level"
  fi
  PGDR_AUTO_T1="$t1" PGDR_AUTO_T2="$t2" PGDR_AUTO_T3="$t3"
  PGDR_AUTO_LEVEL="$level"

  local alert_before=false status=0
  if ((before < t3 * 1048576)); then
    alert_before=true
  fi

  if [[ $level == none ]]; then
    PGDR_AUTO_OUTCOME=nothing-to-do
    PGDR_AUTO_AFTER_KB="$before"
    pgdr_auto_log "$(jq -cn --argjson b "$before" --argjson apply "$apply" \
      --argjson dur "$(pgdr_duration_s "$PGDR_AUTO_T0" "$(pgdr_now_us)")" \
      '{ts: (now | todate), level: "INFO", msg: "free space above all thresholds, nothing to do",
        level_chosen: null, free_kb_before: $b, free_kb_after: $b, bytes_reclaimed: 0,
        alert: false, applied: ($apply == 1), duration_s: $dur, items: []}')"
    return 0
  fi

  local -a args=(--aggressiveness "$level")
  if ((apply)); then
    args+=(--apply)
  fi
  cmd_reclaim "${args[@]}" >&2 || status=$?

  if ((apply)); then
    after=$(pgdr_auto_after_free_kb "$volume") || after="$before"
  else
    after="$before"
  fi
  PGDR_AUTO_AFTER_KB="$after"
  local alert_after=false
  if ((after < t3 * 1048576)); then
    alert_after=true
  fi
  local alert=false log_level=INFO msg="auto reclaim finished"
  PGDR_AUTO_OUTCOME=ok
  if [[ $alert_before == true || $alert_after == true ]]; then
    alert=true
    log_level=ERROR
    msg="free space below the alert threshold (${t3} GiB)"
    PGDR_AUTO_OUTCOME=alert
  elif ((status != 0)); then
    log_level=WARN
    msg="auto reclaim finished with a failing item"
    PGDR_AUTO_OUTCOME=failed
  fi
  local items_json="[]"
  if ((${#PGDR_ITEM_RECORDS[@]} > 0)); then
    items_json=$(printf '%s\n' "${PGDR_ITEM_RECORDS[@]}" | jq -cs .)
  fi
  pgdr_auto_log "$(jq -cn --argjson b "$before" --argjson a "$after" --argjson lvl "$level" \
    --argjson apply "$apply" --argjson alert "$alert" --arg ll "$log_level" --arg msg "$msg" \
    --argjson status "$status" --argjson items "$items_json" \
    --argjson dur "$(pgdr_duration_s "$PGDR_AUTO_T0" "$(pgdr_now_us)")" \
    '{ts: (now | todate), level: $ll, msg: $msg, level_chosen: $lvl,
      free_kb_before: $b, free_kb_after: $a,
      bytes_reclaimed: (if $a > $b then ($a - $b) * 1024 else 0 end),
      alert: $alert, applied: ($apply == 1), reclaim_status: $status,
      duration_s: $dur, items: $items}')"
  return "$status"
}

# ---------------------------------------------------------------------------
# Skipped outcome, tool pins, Go-cache helpers and spool metrics.
# ---------------------------------------------------------------------------

# A variant command that exits 75 (EX_TEMPFAIL) is recorded as skipped.
PGDR_EXIT_SKIPPED=75

# Tool paths. The packaged script assigns absolute store paths to these after
# sourcing this file; a raw source falls back to the bare name. The helpers
# below never rely on whichever find/date/jq a launchd PATH happens to put first.
: "${PGDR_TOOL_FIND:=find}"
: "${PGDR_TOOL_RM:=rm}"
: "${PGDR_TOOL_MV:=mv}"
: "${PGDR_TOOL_READLINK:=readlink}"
: "${PGDR_TOOL_MKDIR:=mkdir}"
: "${PGDR_TOOL_JQ:=jq}"
: "${PGDR_TOOL_GO:=go}"
: "${PGDR_TOOL_PGREP:=pgrep}"

# pgdr_now_us: wall clock in integer microseconds. PGDR_NOW_CMD (a command
# printing seconds.micros) overrides $EPOCHREALTIME (BSD date has no %N).
pgdr_now_us() {
  local t
  if [[ -n ${PGDR_NOW_CMD:-} ]]; then
    t=$("$PGDR_NOW_CMD")
  else
    t=$EPOCHREALTIME
  fi
  t=${t/[.,]/}
  printf '%s\n' "$((10#$t))"
}

# pgdr_duration_s <t0-us> <t1-us>: seconds with six decimals, never negative.
pgdr_duration_s() {
  local d=$(($2 - $1))
  ((d < 0)) && d=0
  printf '%d.%06d\n' "$((d / 1000000))" "$((d % 1000000))"
}

# pgdr_metric_free_kb: free KiB for the metric deltas (empty when unreadable).
# PGDR_FREE_KB_CMD is called once per read so a test can script a sequence.
pgdr_metric_free_kb() {
  local free
  if [[ -n ${PGDR_FREE_KB_CMD:-} ]]; then
    free=$("$PGDR_FREE_KB_CMD" 2>/dev/null) || free=""
  else
    free=$(df -k -P "$PGDR_AUTO_VOLUME" 2>/dev/null | awk 'NR==2 {print $4}') || free=""
  fi
  [[ $free =~ ^[0-9]+$ ]] && printf '%s\n' "$free"
  return 0
}

# pgdr_auto_after_free_kb <volume>: the free space after an applied auto run.
pgdr_auto_after_free_kb() {
  if [[ -n ${PGDR_FREE_KB_CMD:-} ]]; then
    local f
    f=$(pgdr_metric_free_kb)
    [[ -n $f ]] || return 1
    printf '%s\n' "$f"
    return 0
  fi
  pgdr_auto_free_kb "$1"
}

# pgdr_freed_bytes <before-kb> <after-kb>: free-space delta in bytes, 0 when
# either read is missing or the delta is negative.
pgdr_freed_bytes() {
  if [[ -z $1 || -z $2 ]] || (($2 <= $1)); then
    echo 0
    return 0
  fi
  echo $((($2 - $1) * 1024))
}

# --- records ---------------------------------------------------------------

pgdr_metric_mode=manual
PGDR_METRICS_DEFER=0
PGDR_METRICS_APPLIED=0
PGDR_ITEM_RECORDS=()
PGDR_ITEM_SIZING_S=""
PGDR_ITEM_CAUSE=""
PGDR_RUN_POINTS=()
PGDR_SPOOL_SEQ=0
PGDR_AUTO_APPLIED=0

# pgdr_metrics_begin <apply>: start collecting one reclaim run. A deferred run
# (auto) keeps what its caller already reset.
pgdr_metrics_begin() {
  PGDR_METRICS_APPLIED="$1"
  if [[ $PGDR_METRICS_DEFER -ne 1 ]]; then
    PGDR_ITEM_RECORDS=()
    PGDR_RUN_POINTS=()
  fi
}

# pgdr_stderr_tail <file>: the last 20 lines of FILE, capped at the last 2000
# bytes, so a failed item's row stays bounded.
pgdr_stderr_tail() {
  tail -n 20 "$1" | tail -c 2000
}

# pgdr_metric_item <id> <level> <outcome> <t0-us> <t1-us> <freed-bytes> [stderr-tail]
# A non-empty stderr-tail adds a stderr_tail field to the row. The caller's
# PGDR_ITEM_SIZING_S (seconds spent sizing the item) adds sizing_s, and
# PGDR_ITEM_CAUSE (timeout or gc-lock, set when the remove step hit its
# timeout) adds cause.
pgdr_metric_item() {
  PGDR_ITEM_RECORDS+=("$("$PGDR_TOOL_JQ" -cn --arg id "$1" --arg level "$2" --arg outcome "$3" \
    --argjson dur "$(pgdr_duration_s "$4" "$5")" --argjson freed "$6" --arg tail "${7:-}" \
    --arg sizing "${PGDR_ITEM_SIZING_S:-}" --arg cause "${PGDR_ITEM_CAUSE:-}" \
    '{id: $id, level: ($level | tonumber), outcome: $outcome, duration_s: $dur, freed_bytes: $freed}
     + (if $sizing != "" then {sizing_s: ($sizing | tonumber)} else {} end)
     + (if $cause != "" then {cause: $cause} else {} end)
     + (if $tail != "" then {stderr_tail: $tail} else {} end)')")
}

# pgdr_auto_run_points <end-us>: the run-level points of an APPLIED auto run.
pgdr_auto_run_points() {
  PGDR_RUN_POINTS=()
  [[ $PGDR_AUTO_APPLIED -eq 1 ]] || return 0
  local lvl="$PGDR_AUTO_LEVEL" outcome="$PGDR_AUTO_OUTCOME" dur
  dur=$(pgdr_duration_s "$PGDR_AUTO_T0" "$1")
  PGDR_RUN_POINTS+=("$(pgdr_point pg_disk_reclaimer_auto_run_duration_seconds s double "$dur" level "$lvl" outcome "$outcome")")
  if [[ -n $PGDR_AUTO_BEFORE_KB && -n $PGDR_AUTO_AFTER_KB ]]; then
    PGDR_RUN_POINTS+=("$(pgdr_point pg_disk_reclaimer_auto_run_freed_bytes By int \
      "$(pgdr_freed_bytes "$PGDR_AUTO_BEFORE_KB" "$PGDR_AUTO_AFTER_KB")" level "$lvl")")
    PGDR_RUN_POINTS+=("$(pgdr_point pg_disk_reclaimer_auto_free_bytes By int "$((PGDR_AUTO_BEFORE_KB * 1024))" when before)")
    PGDR_RUN_POINTS+=("$(pgdr_point pg_disk_reclaimer_auto_free_bytes By int "$((PGDR_AUTO_AFTER_KB * 1024))" when after)")
  fi
  if [[ -n $PGDR_AUTO_T1 ]]; then
    local n=1 t
    for t in "$PGDR_AUTO_T1" "$PGDR_AUTO_T2" "$PGDR_AUTO_T3"; do
      PGDR_RUN_POINTS+=("$(pgdr_point pg_disk_reclaimer_auto_threshold_bytes By int "$((t * 1073741824))" level "$n")")
      n=$((n + 1))
    done
  fi
}

# pgdr_point <name> <unit> <int|double> <value> [key value]...: one record.
pgdr_point() {
  local n="$1" u="$2" k="$3" v="$4"
  shift 4
  local -a a=()
  while [[ $# -ge 2 ]]; do
    a+=(--arg "$1" "$2")
    shift 2
  done
  "$PGDR_TOOL_JQ" -cn --arg n "$n" --arg u "$u" --arg k "$k" --arg v "$v" "${a[@]}" \
    '{n: $n, u: $u, k: $k, v: $v, a: ($ARGS.named | del(.n, .u, .k, .v))}'
}

# --- spool -----------------------------------------------------------------

# pgdr_spool_dir: prints the spool directory when telemetry is on for this
# run, nothing otherwise. Precedence follows pn: OTEL_SDK_DISABLED=true forces
# off; PGDR_OTEL_SPOOL_DIR is an explicit per-run opt-in; telemetry.toml
# `enabled = false` is off; `enabled = true` is on (spool_dir, else the default
# ${XDG_STATE_HOME:-$HOME/.local/state}/otel-spool); anything else is off. The
# directory MUST be absolute.
pgdr_spool_dir() {
  local sdk="${OTEL_SDK_DISABLED:-}"
  [[ ${sdk,,} == true ]] && return 0
  local dir=""
  if [[ -n ${PGDR_OTEL_SPOOL_DIR:-} ]]; then
    dir="$PGDR_OTEL_SPOOL_DIR"
  else
    local toml="${XDG_CONFIG_HOME:-$HOME/.config}/pg-disk-reclaimer/telemetry.toml"
    [[ -r $toml ]] || return 0
    local line enabled="" sd=""
    while IFS= read -r line; do
      if [[ $line =~ ^[[:space:]]*enabled[[:space:]]*=[[:space:]]*(true|false) ]]; then
        enabled="${BASH_REMATCH[1]}"
      elif [[ $line =~ ^[[:space:]]*spool_dir[[:space:]]*=[[:space:]]*\"([^\"]*)\" ]]; then
        sd="${BASH_REMATCH[1]}"
      fi
    done <"$toml"
    [[ $enabled == true ]] || return 0
    dir="${sd:-${XDG_STATE_HOME:-${HOME:+$HOME/.local/state}}}"
    [[ -n $dir ]] || return 0
    [[ -n $sd ]] || dir="$dir/otel-spool"
  fi
  [[ $dir == /* ]] || return 0
  printf '%s\n' "${dir%/}"
}

# pgdr_rand_hex <n>: n random hex digits.
pgdr_rand_hex() {
  local out="" n="$1"
  while ((${#out} < n)); do
    out+=$(printf '%04x' "$(((RANDOM << 1 | RANDOM & 1) & 65535))")
  done
  printf '%s\n' "${out:0:n}"
}

# pgdr_metrics_flush_unless_deferred: end of a standalone reclaim run.
pgdr_metrics_flush_unless_deferred() {
  [[ $PGDR_METRICS_DEFER -eq 1 ]] || pgdr_metrics_flush
}

# pgdr_metrics_flush: writes everything collected as ONE OTLP-JSON
# ExportMetricsServiceRequest in the collector's file spool, in pn's exact
# file-name pattern (so pn's spool sweep also cleans it), then clears the
# collection. A write failure prints one stderr line and never changes the exit
# status.
pgdr_metrics_flush() {
  local items=("${PGDR_ITEM_RECORDS[@]}") runs=("${PGDR_RUN_POINTS[@]}")
  PGDR_ITEM_RECORDS=()
  PGDR_RUN_POINTS=()
  ((${#items[@]} + ${#runs[@]} > 0)) || return 0
  local spool
  spool=$(pgdr_spool_dir)
  [[ -n $spool ]] || return 0

  local now_us sec fid name tmp dir="$spool/metrics" applied=false
  [[ $PGDR_METRICS_APPLIED -eq 1 ]] && applied=true
  [[ $PGDR_AUTO_APPLIED -eq 1 && ${#runs[@]} -gt 0 ]] && applied=true
  now_us=$(pgdr_now_us)
  sec=$((now_us / 1000000))
  fid="${PGDR_OTEL_FILE_ID:-$(pgdr_rand_hex 32)}"
  PGDR_SPOOL_SEQ=$((PGDR_SPOOL_SEQ + 1))
  name="pg_disk_reclaimer-$("$PGDR_TOOL_JQ" -nr --argjson s "$sec" '$s | strftime("%Y%m%dT%H%M%SZ")')-$$-${fid:0:8}-${PGDR_SPOOL_SEQ}.jsonl"
  tmp="$dir/.$name.tmp"

  local items_json="[]" runs_json="[]"
  ((${#items[@]} > 0)) && items_json=$(printf '%s\n' "${items[@]}" | "$PGDR_TOOL_JQ" -cs .)
  ((${#runs[@]} > 0)) && runs_json=$(printf '%s\n' "${runs[@]}" | "$PGDR_TOOL_JQ" -cs .)

  if ! "$PGDR_TOOL_MKDIR" -p "$dir" 2>/dev/null ||
    ! "$PGDR_TOOL_JQ" -cn --argjson items "$items_json" --argjson runs "$runs_json" \
      --arg mode "$pgdr_metric_mode" --arg applied "$applied" --arg fid "$fid" --arg ts "${now_us}000" '
      def attrs: to_entries | map({key: .key, value: {stringValue: .value}});
      ([$items[] |
        ({n: "pg_disk_reclaimer_item_duration_seconds", u: "s", k: "double", v: (.duration_s | tostring),
          a: {item: .id, level: (.level | tostring), outcome: .outcome, mode: $mode}}),
        (select($applied == "true") |
          {n: "pg_disk_reclaimer_item_freed_bytes", u: "By", k: "int", v: (.freed_bytes | tostring),
           a: {item: .id, level: (.level | tostring), mode: $mode}})]
       + $runs)
      | map(.a += {applied: $applied}) as $pts
      | {resourceMetrics: [{
          resource: {attributes: [
            {key: "pn.spool.file_id", value: {stringValue: $fid}},
            {key: "service.name", value: {stringValue: "pg-disk-reclaimer"}}]},
          scopeMetrics: [{
            scope: {name: "pg-disk-reclaimer"},
            metrics: ($pts | group_by(.n) | map({
              name: .[0].n, unit: .[0].u,
              gauge: {dataPoints: map(
                {attributes: (.a | attrs), timeUnixNano: $ts}
                + (if .k == "int" then {asInt: .v} else {asDouble: (.v | tonumber * 1)} end))}}))}]}]}' \
      >"$tmp" 2>/dev/null ||
    ! "$PGDR_TOOL_MV" -f "$tmp" "$dir/$name" 2>/dev/null; then
    "$PGDR_TOOL_RM" -f "$tmp" 2>/dev/null
    echo "pg-disk-reclaimer: telemetry: cannot write metrics to '$dir'" >&2
  fi
  return 0
}

# --- Go build-cache helpers (subcommands) -----------------------------------

# pgdr_go_cache_args <sub> <args...>: parses --cache DIR [--older-than-days N]
# [--dry-run] into PGDR_GC_DIR, PGDR_GC_DAYS, PGDR_GC_DRY. Returns 2 on usage
# errors and when DIR is not a Go build cache (no README).
pgdr_go_cache_args() {
  local sub="$1" need_days="$2"
  shift 2
  PGDR_GC_DIR="" PGDR_GC_DAYS="" PGDR_GC_DRY=0
  while [[ $# -gt 0 ]]; do
    case "$1" in
    --cache | --older-than-days)
      if [[ -z ${2:-} ]]; then
        echo "pg-disk-reclaimer: $sub: $1 requires a value" >&2
        return 2
      fi
      if [[ $1 == --cache ]]; then PGDR_GC_DIR="$2"; else PGDR_GC_DAYS="$2"; fi
      shift 2
      ;;
    --dry-run)
      PGDR_GC_DRY=1
      shift
      ;;
    *)
      echo "pg-disk-reclaimer: $sub: unknown argument '$1'" >&2
      return 2
      ;;
    esac
  done
  if [[ -z $PGDR_GC_DIR ]]; then
    echo "pg-disk-reclaimer: $sub: --cache DIR is required" >&2
    return 2
  fi
  if [[ $need_days -eq 1 && ! $PGDR_GC_DAYS =~ ^[0-9]+$ ]]; then
    echo "pg-disk-reclaimer: $sub: --older-than-days N (a non-negative integer) is required" >&2
    return 2
  fi
  if [[ ! -f $PGDR_GC_DIR/README ]]; then
    echo "pg-disk-reclaimer: $sub: '$PGDR_GC_DIR' is not a Go build cache (no README); refusing" >&2
    return 2
  fi
  return 0
}

# cmd_go_cache_trim --cache DIR --older-than-days N [--dry-run]
# Go's own trim rule (cmd/go/internal/cache): under each shard directory
# ([0-9a-f][0-9a-f]), a depth-1 entry whose name ends -a or -d and whose mtime
# is older than N days plus one hour (Go's mtime slack) is removed, a directory
# entry whole. README, trim.txt, testexpire.txt and fuzz/ are never touched.
cmd_go_cache_trim() {
  pgdr_go_cache_args go-cache-trim 1 "$@" || return $?
  local minutes=$((PGDR_GC_DAYS * 1440 + 60)) shard entry n=0
  while IFS= read -r -d '' shard; do
    while IFS= read -r -d '' entry; do
      n=$((n + 1))
      if [[ $PGDR_GC_DRY -eq 1 ]]; then
        printf 'would remove %s\n' "$entry"
      else
        "$PGDR_TOOL_RM" -rf -- "$entry"
      fi
    done < <("$PGDR_TOOL_FIND" "$shard" -mindepth 1 -maxdepth 1 \( -name '*-a' -o -name '*-d' \) -mmin "+$minutes" -print0)
  done < <("$PGDR_TOOL_FIND" "$PGDR_GC_DIR" -mindepth 1 -maxdepth 1 -type d -name '[0-9a-f][0-9a-f]' -print0)
  if [[ $PGDR_GC_DRY -eq 1 ]]; then
    printf 'go-cache-trim: %d entr(ies) would be removed from %s\n' "$n" "$PGDR_GC_DIR"
  else
    printf 'go-cache-trim: removed %d entr(ies) from %s\n' "$n" "$PGDR_GC_DIR"
  fi
  return 0
}

# pgdr_go_live: succeeds when a go or golangci-lint process is running. The
# pgrep seam is PGDR_PGREP_CMD.
pgdr_go_live() {
  local pg="${PGDR_PGREP_CMD:-$PGDR_TOOL_PGREP}" name
  for name in go golangci-lint; do
    "$pg" -x "$name" >/dev/null 2>&1 && return 0
  done
  return 1
}

# cmd_go_cache_wipe --cache DIR [--dry-run]
# GOCACHE=DIR go clean -cache, skipped (exit 75) while a go or golangci-lint
# process is running. go is the packaged store path (seam: PGDR_GO_CMD), never PATH.
cmd_go_cache_wipe() {
  pgdr_go_cache_args go-cache-wipe 0 "$@" || return $?
  if pgdr_go_live; then
    echo "pg-disk-reclaimer: go-cache-wipe: a go or golangci-lint process is running; skipping" >&2
    return "$PGDR_EXIT_SKIPPED"
  fi
  if [[ $PGDR_GC_DRY -eq 1 ]]; then
    printf 'would run: GOCACHE=%s go clean -cache\n' "$PGDR_GC_DIR"
    return 0
  fi
  GOCACHE="$PGDR_GC_DIR" "${PGDR_GO_CMD:-$PGDR_TOOL_GO}" clean -cache
}
