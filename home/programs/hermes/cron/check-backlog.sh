# shellcheck shell=bash disable=SC2154
# The backlog: escalated and human-labelled beads, repository and workspace freshness.
# Read-only commands (never the ready subcommand of bd, which changes state, and pg-desk only
# with --json).

if [ -n "$TRACKER_ROOT" ]; then
  if try "bd list escalated" bd -C "$TRACKER_ROOT" list --label escalated --json; then
    ids="$(jitems '[(.data? // .)[]? | .id] | sort | join(", ")')"
    [ -z "$ids" ] || finding "escalated beads open: $ids"
  fi
  for label in $HUMAN_LABELS; do
    if try "bd list $label" bd -C "$TRACKER_ROOT" list --label "$label" --json; then
      ids="$(jitems '[(.data? // .)[]? | .id] | sort | join(", ")')"
      [ -z "$ids" ] || finding "beads labelled $label: $ids"
    fi
  done
fi

try "pg-repo-runner status" pg-repo-runner status --json || true

if [ -n "$WORKSPACE_ROOT" ] && [ -d "$WORKSPACE_ROOT" ]; then
  cd "$WORKSPACE_ROOT" || true
  try "pn workspace info" pn workspace info --json || true
  try "wtaudit scan" wtaudit scan --json || true
fi

finish
