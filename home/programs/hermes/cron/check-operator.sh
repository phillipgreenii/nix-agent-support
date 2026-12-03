# shellcheck shell=bash disable=SC2154
# The operator's own duties: open items, attention, focus, calendar, notifications. Read-only
# commands; pg-desk is always called with --json (without it, it opens a browser).

if try "pg-desk open" pg-desk open --json; then
  n="$(jcount <<<"$OUT")"
  [ "$n" = 0 ] || finding "the desk lists open items (review requests, replies owed)"
fi

if try "pg-desk attention list" pg-desk attention list --json; then
  n="$(jcount <<<"$OUT")"
  [ "$n" = 0 ] || finding "the desk lists items needing attention"
fi

try "pg-desk focus show" pg-desk focus show --no-store --json || true

if try "pg-connector calendar list" pg-connector calendar list; then
  [ -z "$OUT" ] || finding "pg-connector lists upcoming meetings: $(printf '%s\n' "$OUT" | head -n 10 | paste -sd';' -)"
fi

if try "pg-connector attention list" pg-connector attention list; then
  [ -z "$OUT" ] || finding "pg-connector lists notifications to answer: $(printf '%s\n' "$OUT" | head -n 10 | paste -sd';' -)"
fi

finish
