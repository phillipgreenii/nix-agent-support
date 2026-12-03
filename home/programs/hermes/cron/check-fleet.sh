# shellcheck shell=bash disable=SC2154
# The agent fleet: pg-router, ccpool sessions, pg-assistants, pa-monitor. Read-only commands.

if try "pg-router status" pg-router status --json; then
  state="$(jitems '.core.state // "unknown"')"
  [ "$state" = started ] || finding "pg-router core state is '$state', not started"
fi

if try "pg-router level list" pg-router level list --json; then
  down="$(jitems '[.levels[]? | select(.level | IN("DOWN", "PAUSED")) | .resource] | sort | join(", ")')"
  [ -z "$down" ] || finding "pg-router resources DOWN or PAUSED: $down"
fi

if try "ccpool capacity" ccpool capacity --json; then
  free="$(jitems '.free // 1')"
  [ "$free" != 0 ] || finding "ccpool has no free session slot"
fi

if try "ccpool list" ccpool list --json; then
  bad="$(jitems '[(.data? // .)[]? | select(.status | IN("blocked", "stuck", "errored", "failed")) | (.name // .session_id)] | sort | join(", ")')"
  [ -z "$bad" ] || finding "ccpool sessions blocked or failed: $bad"
fi

try "pg-assistants status" pg-assistants status --json || true

if try "pa-monitor status" pa-monitor status --json; then
  idle="$(jitems '[.sessions[]? | select(.long_idle == true) | (.name // .session_id)] | sort | join(", ")')"
  [ -z "$idle" ] || finding "pa-monitor reports long-idle sessions: $idle"
fi

finish
