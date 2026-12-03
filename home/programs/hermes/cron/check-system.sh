# shellcheck shell=bash disable=SC2154
# The system: disk, alerts, the observability stack, host activity. Read-only commands.

if [ -n "$DISK_PATH" ]; then
  used="$(df -Pk "$DISK_PATH" 2>/dev/null | awk 'NR == 2 { sub("%", "", $5); print $5 }')"
  if [ -z "$used" ]; then
    finding "disk usage of $DISK_PATH could not be read"
  elif [ "$used" -gt $((100 - DISK_MIN_FREE_PERCENT)) ]; then
    finding "less than $DISK_MIN_FREE_PERCENT percent free on $DISK_PATH"
  fi
fi

try "pg-disk-reclaimer list" pg-disk-reclaimer list || true
try "otel-stack doctor" otel-stack doctor || true

if try "pg-connector alert list" pg-connector alert list; then
  if [ -n "$OUT" ]; then
    finding "pg-connector lists alerts: $(printf '%s\n' "$OUT" | sort | head -n 20 | paste -sd';' -)"
  fi
fi

if [ -n "$HOST_ACTIVITY" ]; then
  try "host activity status" "$HOST_ACTIVITY" status --json || true
fi

finish
