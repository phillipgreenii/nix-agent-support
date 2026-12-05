#!/usr/bin/env bats
# The built watch job script (home/programs/hermes/cron/watch.sh) against fixture command outputs.
#
#   WATCH_SCRIPT=<built watch.sh> bats cron_watch.bats
#
# pg-desk and pg-connector are stubs on PATH that print the fixture files of the test; the fixture
# shapes are those of `pg-desk focus show --no-store --json`, `pg-desk attention list --json` and
# `pg-connector calendar list` (example values). A missing fixture file makes the stub fail, which
# is how a failing source is simulated. The clock is HERMES_CHECK_NOW.

setup() {
  FIX="$BATS_TEST_TMPDIR/fix"
  STATE="$BATS_TEST_TMPDIR/state"
  mkdir -p "$FIX" "$STATE" "$BATS_TEST_TMPDIR/bin"
  cat >"$BATS_TEST_TMPDIR/bin/pg-desk" <<'STUB'
#!/bin/sh
echo "pg-desk $*" >>"$FIX/calls"
case "$*" in
"focus show --no-store --json") exec cat "$FIX/focus.json" ;;
"attention list --json") exec cat "$FIX/attention.json" ;;
*) exit 64 ;;
esac
STUB
  cat >"$BATS_TEST_TMPDIR/bin/pg-connector" <<'STUB'
#!/bin/sh
echo "pg-connector $*" >>"$FIX/calls"
case "$*" in
"calendar list") exec cat "$FIX/calendar.json" ;;
*) exit 64 ;;
esac
STUB
  chmod +x "$BATS_TEST_TMPDIR/bin/pg-desk" "$BATS_TEST_TMPDIR/bin/pg-connector"
  export FIX TZ=UTC
  # Friday 2026-12-04 09:00 UTC
  NOW="$(epoch 2026-12-04T09:00:00Z)"
  MARKS=""
  focus none
  attention
  calendar
}

epoch() { jq -rn --arg t "$1" '$t | fromdateiso8601'; }

# focus none | focus locked KEY=STATE...
focus() {
  local stored=false rows="" kv
  if [ "$1" = locked ]; then
    stored=true
    shift
    for kv in "$@"; do
      rows+="{\"key\":\"${kv%%=*}\",\"type\":\"issue\",\"id\":\"${kv%%=*}\",\"state\":\"${kv#*=}\",\"in_plan\":true},"
    done
  fi
  printf '{"contract":"pg-desk.focus/v1","mode":"draft","period":"2026-12-04","stored":%s,"has_plan":%s,"plan_rows":[%s],"rows":[]}\n' \
    "$stored" "$stored" "${rows%,}" >"$FIX/focus.json"
}

# attention TYPE:ID:RULE...
attention() {
  local items="" a
  for a in "$@"; do
    IFS=: read -r t i r <<<"$a"
    items+="{\"type\":\"$t\",\"id\":\"$i\",\"summary\":\"free text 12 days\",\"severity\":\"high\",\"rule\":\"$r\",\"group\":\"g\"},"
  done
  printf '{"schemaVersion":1,"now":"2026-12-04T09:00:00Z","items":[%s]}\n' "${items%,}" >"$FIX/attention.json"
}

# calendar ID,START,STATUS,TITLE...
calendar() {
  local ents="" e id start status title
  for e in "$@"; do
    IFS=, read -r id start status title <<<"$e"
    ents+="{\"id\":\"$id\",\"title\":\"$title\",\"start\":\"$start\",\"end\":\"$start\",\"calendar\":\"c\",\"self_status\":\"$status\",\"stale\":false},"
  done
  printf '{"entities":[%s],"present_ids":[],"sources":[]}\n' "${ents%,}" >"$FIX/calendar.json"
}

watch() {
  run env PATH="$BATS_TEST_TMPDIR/bin:$PATH" FIX="$FIX" TZ=UTC \
    HERMES_CHECK_STATE_DIR="$STATE" HERMES_CHECK_NOW="$NOW" \
    HERMES_CHECK_MARKS="$MARKS" HERMES_CHECK_LEAD_MINUTES="${LEAD:-30}" \
    bash "$WATCH_SCRIPT"
}

quiet() {
  [ "$status" -eq 0 ]
  [ "$output" = '{"wakeAgent": false}' ]
}

# woke LINE...: the output is exactly these lines then the waking gate (one wake).
woke() {
  local want
  want="$(printf '%s\n' "$@")"$'\n''{"wakeAgent": true}'
  [ "$status" -eq 0 ]
  [ "$output" = "$want" ]
}

@test "first run records the snapshot and prints nothing for focus and attention" {
  focus locked a=open b=done
  attention pr:p1:pr.own-ci-failing
  watch
  quiet
  [ -f "$STATE/watch/focus" ]
  [ -f "$STATE/watch/attention" ]
}

@test "two runs over the same fixture print nothing the second time" {
  focus locked a=open
  attention pr:p1:r1 issue:i1:r2
  watch
  watch
  quiet
}

@test "only the three read-only commands are run" {
  focus locked a=open
  watch
  sort -u "$FIX/calls" >"$BATS_TEST_TMPDIR/calls"
  [ "$(cat "$BATS_TEST_TMPDIR/calls")" = "$(printf '%s\n' 'pg-connector calendar list' 'pg-desk attention list --json' 'pg-desk focus show --no-store --json')" ]
}

@test "a plan becoming stored prints plan locked with the number of plan rows" {
  watch
  focus locked a=open b=open c=open
  watch
  woke "focus: plan locked (3 items)"
  watch
  quiet
}

@test "a plan row's state change prints old and new state" {
  focus locked a=open b=open
  watch
  focus locked a=open b=done
  watch
  woke "focus: b open -> done"
}

@test "a plan row appearing or disappearing, and a stored plan going away, each print a line" {
  focus locked a=open b=open
  watch
  focus locked a=open c=open
  watch
  woke "focus: b removed" "focus: c added (open)"
  focus none
  watch
  woke "focus: plan cleared"
}

@test "new and cleared attention items print type, id and rule" {
  attention pr:p1:r1 issue:i1:r2
  watch
  attention pr:p1:r1 issue:i2:r3
  watch
  woke "attention: cleared issue i1 (r2)" "attention: new issue i2 (r3)"
  watch
  quiet
}

@test "attention text and ordering changes alone print nothing" {
  attention pr:p1:r1 issue:i1:r2
  watch
  attention issue:i1:r2 pr:p1:r1
  watch
  quiet
}

@test "a meeting starting within the lead is announced once, with its local start time" {
  calendar "ev1,2026-12-04T09:20:00Z,accepted,Planning sync"
  watch
  woke "meeting: ev1 starts at 09:20 (Planning sync)"
  watch
  quiet
  NOW="$(epoch 2026-12-04T09:25:00Z)"
  watch
  quiet
}

@test "a meeting beyond the lead is announced on the first run inside it, the edge included" {
  calendar "ev1,2026-12-04T09:30:00Z,accepted,Edge" "ev2,2026-12-04T09:31:00Z,tentative,Later"
  watch
  woke "meeting: ev1 starts at 09:30 (Edge)"
  NOW="$(epoch 2026-12-04T09:01:00Z)"
  watch
  woke "meeting: ev2 starts at 09:31 (Later)"
}

@test "a meeting already started when first seen is never announced" {
  calendar "ev1,2026-12-04T08:50:00Z,accepted,Started"
  watch
  quiet
  NOW="$(epoch 2026-12-04T09:05:00Z)"
  watch
  quiet
}

@test "a declined meeting prints nothing" {
  calendar "ev1,2026-12-04T09:10:00Z,declined,Declined"
  watch
  quiet
}

@test "the meeting window follows the lead option" {
  calendar "ev1,2026-12-04T09:50:00Z,accepted,Far"
  watch
  quiet
  LEAD=60
  watch
  woke "meeting: ev1 starts at 09:50 (Far)"
}

@test "a mark prints once on the first run at or after its time on a weekday" {
  MARKS=$'plan-check 09:45\nend-of-day 17:00'
  watch
  quiet
  NOW="$(epoch 2026-12-04T09:45:00Z)"
  watch
  woke "mark: plan-check plan=none"
  NOW="$(epoch 2026-12-04T10:00:00Z)"
  watch
  quiet
}

@test "a mark whose time passed while the machine slept fires on the next run that day" {
  MARKS=$'plan-check 09:45\nend-of-day 17:00'
  watch
  focus locked a=open
  NOW="$(epoch 2026-12-04T17:30:00Z)"
  watch
  woke "focus: plan locked (1 items)" "mark: plan-check plan=locked" "mark: end-of-day plan=locked"
}

@test "a mark fires again the next weekday and a missed day is not made up" {
  MARKS='plan-check 09:45'
  NOW="$(epoch 2026-12-04T09:50:00Z)"
  watch
  woke "mark: plan-check plan=none"
  # Monday: nothing ran on Saturday or Sunday
  NOW="$(epoch 2026-12-07T09:44:00Z)"
  watch
  quiet
  NOW="$(epoch 2026-12-07T09:46:00Z)"
  watch
  woke "mark: plan-check plan=none"
}

@test "no mark fires on a weekend" {
  MARKS=$'plan-check 09:45\nend-of-day 17:00'
  NOW="$(epoch 2026-12-05T18:00:00Z)"
  watch
  quiet
  NOW="$(epoch 2026-12-06T12:00:00Z)"
  watch
  quiet
}

@test "a failing source is reported once until it recovers, then again after a new failure" {
  focus locked a=open
  watch
  rm "$FIX/focus.json"
  watch
  woke "source: focus unavailable"
  watch
  quiet
  focus locked a=open
  watch
  quiet
  rm "$FIX/focus.json"
  watch
  woke "source: focus unavailable"
}

@test "each source names itself when it fails" {
  rm "$FIX/focus.json" "$FIX/attention.json" "$FIX/calendar.json"
  watch
  woke "source: focus unavailable" "source: attention unavailable" "source: calendar unavailable"
}

@test "a recovered source diffs against its snapshot from before the failure" {
  attention pr:p1:r1
  watch
  rm "$FIX/attention.json"
  watch
  woke "source: attention unavailable"
  attention pr:p1:r1 pr:p2:r1
  watch
  woke "attention: new pr p2 (r1)"
}

@test "several changes wake once, with all their lines before the gate" {
  focus locked a=open
  attention pr:p1:r1
  watch
  focus locked a=done
  attention pr:p2:r1
  calendar "ev1,2026-12-04T09:10:00Z,accepted,Sync"
  watch
  woke "focus: a open -> done" "attention: cleared pr p1 (r1)" "attention: new pr p2 (r1)" \
    "meeting: ev1 starts at 09:10 (Sync)"
}
