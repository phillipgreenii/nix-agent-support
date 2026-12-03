# shellcheck shell=bash disable=SC2154
# Watching the watchers (the owner of an area is working): the probe and router launchd agents,
# the age of the oldest escalated bead, and beads carrying any human label. Read-only commands.

for label in $WATCHED_AGENTS; do
  if ! info="$(launchctl list "$label" 2>/dev/null)"; then
    finding "launchd agent $label is not loaded"
    continue
  fi
  if ! grep -q '"PID"' <<<"$info"; then
    exit_status="$(sed -n 's/.*"LastExitStatus" = \([0-9-]*\);.*/\1/p' <<<"$info")"
    if [ "${exit_status:-0}" != 0 ]; then
      finding "launchd agent $label is not running (it last exited non-zero)"
    fi
  fi
done

# stale_ids MAX_SECONDS: the ids in $OUT whose created_at is older than the limit.
stale_ids() {
  jq -r --argjson max "$1" '[(.data? // .)[]? | select((now - (.created_at | sub("\\.[0-9]+"; "") | fromdateiso8601)) > $max) | .id] | sort | join(", ")' <<<"$OUT" 2>/dev/null || true
}

if [ -n "$TRACKER_ROOT" ]; then
  max_age=$((STALE_HOURS * 3600))
  if try "bd list escalated" bd -C "$TRACKER_ROOT" list --label escalated --json; then
    old="$(stale_ids "$max_age")"
    [ -z "$old" ] || finding "escalated beads older than $STALE_HOURS hours (the triager is not clearing them): $old"
  fi
  for label in $HUMAN_LABELS; do
    if try "bd list $label" bd -C "$TRACKER_ROOT" list --label "$label" --json; then
      old="$(stale_ids "$max_age")"
      [ -z "$old" ] || finding "beads labelled $label older than $STALE_HOURS hours: $old"
    fi
  done
fi

finish
