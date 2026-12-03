#!/usr/bin/env bash
# The wake-gate scripts against fixture command outputs.
#
#   cron_scripts_test.sh <dir holding the built check scripts, named <job>.sh>
#
# Every command the scripts call is replaced by a fake first on PATH that prints a fixture file
# (and records its call line), so nothing live is read. Each check has a quiet case (the last line
# is exactly {"wakeAgent": false}) and needs-attention cases (the last line is {"wakeAgent": true}
# and the output names the finding). Repeat suppression is exercised on the fleet check.
set -uo pipefail
scripts="${1:?dir of built scripts}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

REAL_PATH="$PATH"
FIX=""
reset() { # <name>: a fresh fixture directory set up as the quiet case
  FIX="$work/$1"
  rm -rf "$FIX"
  mkdir -p "$FIX/bin" "$FIX/state"
  cat >"$FIX/bin/fake" <<'FAKE'
#!/usr/bin/env bash
name="$(basename "$0")"
key="$name"
skip=0
for a in "$@"; do
  if [ "$skip" = 1 ]; then skip=0; continue; fi
  case "$a" in
  --json | --no-store) continue ;;
  -C) skip=1; continue ;;
  esac
  case "$name" in
  ps | lsof | df) continue ;;
  esac
  key="${key}_${a#"${a%%[!-]*}"}"
done
echo "$name $*" >>"$FIX/calls.log"
[ -f "$FIX/$key" ] || { echo "no fixture: $key" >&2; exit 127; }
cat "$FIX/$key"
exit "$(cat "$FIX/$key.rc" 2>/dev/null || echo 0)"
FAKE
  chmod +x "$FIX/bin/fake"
  for c in pg-router ccpool pg-assistants pa-monitor pg-disk-reclaimer otel-stack pg-connector \
    host-activity-fake pg-repo-runner pn wtaudit pg-desk bd launchctl ps lsof df; do
    ln -s fake "$FIX/bin/$c"
  done
  : >"$FIX/calls.log"
  w() { printf '%s\n' "$2" >"$FIX/$1"; } # fixture name, content
  # --- quiet outputs
  w pg-router_status '{"core":{"state":"started"}}'
  w pg-router_level_list '{"levels":[{"resource":"a","level":"UP"},{"resource":"b","level":"AVAILABLE"}]}'
  w ccpool_capacity '{"max_sessions":6,"free":6}'
  w ccpool_list '[]'
  w pg-assistants_status '{"daemon":{"pid":1}}'
  w pa-monitor_status '{"sessions":[{"name":"s1","long_idle":false}]}'
  w pg-disk-reclaimer_list 'ID: example'
  w otel-stack_doctor 'ok'
  : >"$FIX/pg-connector_alert_list"
  w host-activity-fake_status '{"idle":false}'
  w pg-repo-runner_status '{"repos":[]}'
  w pn_workspace_info '{"projects":[]}'
  w wtaudit_scan '{}'
  w bd_list_label_escalated '{"data":[]}'
  w bd_blocked_label_escalated '{"data":[]}'
  for l in human attention human-focus human-focus-required; do w "bd_list_label_$l" '{"data":[]}'; done
  w pg-desk_open '[]'
  w pg-desk_attention_list '{"items":[]}'
  w pg-desk_focus_show '{"focus":null}'
  : >"$FIX/pg-connector_calendar_list"
  : >"$FIX/pg-connector_attention_list"
  w launchctl_list_com.example.router '{
	"Label" = "com.example.router";
	"LastExitStatus" = 0;
	"PID" = 123;
};'
  w launchctl_list_com.example.probe '{
	"Label" = "com.example.probe";
	"LastExitStatus" = 0;
};'
  w df 'Filesystem 1024-blocks Used Available Capacity Mounted on
/dev/example 1000 500 500 50% /example'
  w ps '  100     1 /example/bin/hermes gateway run
  101   100 /example/bin/claude --print'
  w lsof 'p100
chermes
n127.0.0.1:51000->127.0.0.1:9119
n10.0.0.5:51001->203.0.113.10:443'
  cat >"$FIX/resolve.json" <<'JSON'
{"forward":{"api.example.test":["203.0.113.10"],"models.example.test":["203.0.113.20"]},"reverse":{}}
JSON
}

run() { # <job>: run a built script with the fixture environment; stdout in $work/out, status in $rc
  env FIX="$FIX" PATH="$FIX/bin:$REAL_PATH" HERMES_HOME="$FIX/home" \
    HERMES_CHECK_STATE_DIR="$FIX/state" \
    HERMES_CHECK_TRACKER_ROOT=/example/tracker \
    HERMES_CHECK_HUMAN_LABELS="human attention human-focus human-focus-required" \
    HERMES_CHECK_WATCHED_AGENTS="com.example.router com.example.probe" \
    HERMES_CHECK_STALE_HOURS=24 \
    HERMES_CHECK_DISK_PATH=/example HERMES_CHECK_DISK_MIN_FREE_PERCENT=10 \
    HERMES_CHECK_WORKSPACE_ROOT="$FIX" \
    HERMES_CHECK_HOST_ACTIVITY="$FIX/bin/host-activity-fake" \
    HERMES_CHECK_EGRESS_ALLOWED_HOSTS="api.example.test models.example.test" \
    HERMES_EGRESS_RESOLVE_MAP="$FIX/resolve.json" \
    HERMES_CHECK_TOOL_CALL_LOG="$FIX/tool-calls.jsonl" \
    HERMES_CHECK_USAGE_EXPORT="$FIX/bin/usage-export-fake" \
    bash "$scripts/$1.sh" >"$work/out" 2>"$work/err"
  rc=$?
}
last() { grep -v '^[[:space:]]*$' "$work/out" | tail -n 1; }
expect_quiet() { # <label> <job>
  run "$2"
  [ "$rc" = 0 ] || {
    cat "$work/err" >&2
    fail "$1: exit $rc"
  }
  [ "$(last)" = '{"wakeAgent": false}' ] || {
    cat "$work/out" >&2
    fail "$1: not quiet"
  }
  [ "$(wc -l <"$work/out")" = 1 ] || {
    cat "$work/out" >&2
    fail "$1: quiet run printed more than the gate"
  }
}
expect_wake() { # <label> <job> <text the output must contain>
  run "$2"
  [ "$rc" = 0 ] || {
    cat "$work/err" >&2
    fail "$1: exit $rc"
  }
  [ "$(last)" = '{"wakeAgent": true}' ] || {
    cat "$work/out" >&2
    fail "$1: did not wake"
  }
  grep -qF -- "$3" "$work/out" || {
    cat "$work/out" >&2
    fail "$1: output does not contain: $3"
  }
}

# every job's quiet case, plus the needs-attention cases per check
reset base
for job in check-fleet check-system check-backlog check-watchers check-operator check-egress; do
  expect_quiet "$job quiet" "$job"
done

# --- fleet
reset f1
w pg-router_status '{"core":{"state":"stopped"}}'
expect_wake "fleet router stopped" check-fleet "pg-router core state is 'stopped'"
reset f2
w pg-router_level_list '{"levels":[{"resource":"beads_x","level":"DOWN"}]}'
expect_wake "fleet resource down" check-fleet "beads_x"
reset f3
w ccpool_capacity '{"free":0}'
expect_wake "fleet no free slot" check-fleet "no free session slot"
reset f4
w ccpool_list '[{"name":"s9","status":"stuck"}]'
expect_wake "fleet stuck session" check-fleet "s9"
reset f5
w pa-monitor_status '{"sessions":[{"name":"idle-1","long_idle":true}]}'
expect_wake "fleet long idle" check-fleet "idle-1"
reset f6
echo 3 >"$FIX/ccpool_capacity.rc"
expect_wake "fleet command failure" check-fleet "ccpool capacity: the command failed (exit 3)"
reset f7
rm "$FIX/pg-assistants_status"
expect_wake "fleet missing command" check-fleet "pg-assistants status: the command failed (exit 127)"

# --- system
reset s1
w df 'Filesystem 1024-blocks Used Available Capacity Mounted on
/dev/example 1000 960 40 96% /example'
expect_wake "system disk full" check-system "less than 10 percent free"
reset s2
w pg-connector_alert_list 'HostDiskLow example-host'
expect_wake "system alert" check-system "HostDiskLow"
reset s3
echo 1 >"$FIX/otel-stack_doctor.rc"
expect_wake "system doctor" check-system "otel-stack doctor"
reset s4
echo 1 >"$FIX/host-activity-fake_status.rc"
expect_wake "system host activity" check-system "host activity status"
reset s5 # host activity is skipped when its option is empty
env FIX="$FIX" PATH="$FIX/bin:$REAL_PATH" HERMES_CHECK_STATE_DIR="$FIX/state" HERMES_CHECK_HOST_ACTIVITY= HERMES_CHECK_DISK_PATH=/example \
  bash "$scripts/check-system.sh" >"$work/out" 2>/dev/null
[ "$(last)" = '{"wakeAgent": false}' ] || fail "system with host activity unset was not quiet"
! grep -q host-activity-fake "$FIX/calls.log" || fail "host activity was called while its option was empty"

# --- backlog
reset b1
w bd_list_label_escalated '{"data":[{"id":"example-1"},{"id":"example-2"}]}'
expect_wake "backlog escalated" check-backlog "escalated beads open: example-1, example-2"
reset b2
w bd_list_label_human-focus '{"data":[{"id":"example-3"}]}'
expect_wake "backlog human-focus" check-backlog "beads labelled human-focus: example-3"
reset b3
w bd_list_label_attention '{"data":[{"id":"example-4"}]}'
expect_wake "backlog attention" check-backlog "beads labelled attention: example-4"
reset b4
echo 1 >"$FIX/pn_workspace_info.rc"
expect_wake "backlog workspace" check-backlog "pn workspace info"
reset b5
echo 1 >"$FIX/bd_list_label_human.rc"
expect_wake "backlog bd failure" check-backlog "bd list human: the command failed"

# --- watchers (G2)
reset w1
rm "$FIX/launchctl_list_com.example.router"
expect_wake "watchers router not loaded" check-watchers "com.example.router is not loaded"
reset w2
w launchctl_list_com.example.probe '{
	"Label" = "com.example.probe";
	"LastExitStatus" = 256;
};'
expect_wake "watchers probe crashed" check-watchers "com.example.probe is not running"
reset w3
w bd_list_label_escalated '{"data":[{"id":"old-1","created_at":"2000-01-01T00:00:00Z"},{"id":"new-1","created_at":"2999-01-01T00:00:00Z"}]}'
expect_wake "watchers old escalated" check-watchers "escalated beads older than 24 hours"
grep -q 'old-1' "$work/out" || fail "old escalated bead not named"
! grep -q 'new-1' "$work/out" || fail "a fresh escalated bead was reported"
for l in human attention human-focus human-focus-required; do
  reset "w4$l"
  w "bd_list_label_$l" '{"data":[{"id":"old-h","created_at":"2000-01-01T00:00:00.5Z"}]}'
  expect_wake "watchers old $l bead" check-watchers "beads labelled $l older than 24 hours: old-h"
done
reset w6
w bd_list_label_escalated '{"data":[{"id":"old-1","created_at":"2000-01-01T00:00:00Z"},{"id":"old-2","created_at":"2000-01-01T00:00:00Z"}]}'
w bd_blocked_label_escalated '{"data":[{"id":"old-1"}]}'
expect_wake "watchers old unblocked escalated" check-watchers "escalated beads older than 24 hours"
grep -q 'old-2' "$work/out" || fail "old unblocked escalated bead not named"
! grep -q 'old-1' "$work/out" || fail "a dependency-blocked escalated bead was reported"
reset w7
w bd_list_label_escalated '{"data":[{"id":"old-1","created_at":"2000-01-01T00:00:00Z"}]}'
w bd_blocked_label_escalated '{"data":[{"id":"old-1"}]}'
expect_quiet "watchers blocked escalated" check-watchers
reset w8
echo 1 >"$FIX/bd_blocked_label_escalated.rc"
expect_wake "watchers bd blocked failure" check-watchers "bd blocked escalated: the command failed"
reset w5
w bd_list_label_escalated '{"data":[{"id":"new-1","created_at":"2999-01-01T00:00:00Z"}]}'
expect_quiet "watchers fresh escalated" check-watchers

# --- operator
reset o1
w pg-desk_open '[{"id":"pr-1"}]'
expect_wake "operator open items" check-operator "the desk lists open items"
reset o2
w pg-desk_attention_list '{"items":[{"id":"a1"}]}'
expect_wake "operator attention" check-operator "the desk lists items needing attention"
reset o3
w pg-connector_calendar_list 'standup 09:30'
expect_wake "operator meeting" check-operator "standup 09:30"
reset o4
w pg-connector_attention_list 'reply to example'
expect_wake "operator notification" check-operator "reply to example"
reset o5
echo 2 >"$FIX/pg-desk_focus_show.rc"
expect_wake "operator focus failure" check-operator "pg-desk focus show"

# --- egress
reset e1
w lsof 'p100
chermes
n10.0.0.5:51001->203.0.113.10:443
p101
cclaude
n10.0.0.5:51002->203.0.113.77:443'
expect_wake "egress unexpected host" check-egress "203.0.113.77:443"
! grep -q '203.0.113.10' "$work/out" || fail "an allowed host was flagged"
reset e2
w ps '  100     1 /example/bin/hermes gateway run'
w lsof 'p555
cother
n10.0.0.5:51002->203.0.113.77:443'
expect_quiet "egress outside the tree" check-egress
reset e3
w lsof 'p100
chermes
n127.0.0.1:1->127.0.0.1:9119
n[::1]:2->[::1]:8889'
expect_quiet "egress loopback only" check-egress

# --- repeat suppression: the same findings do not wake twice; a changed set does; recovery resets
reset r1
w pg-router_status '{"core":{"state":"stopped"}}'
expect_wake "repeat first" check-fleet "stopped"
expect_quiet "repeat second (same findings)" check-fleet
w ccpool_capacity '{"free":0}'
expect_wake "repeat changed findings" check-fleet "no free session slot"
w pg-router_status '{"core":{"state":"started"}}'
w ccpool_capacity '{"free":6}'
expect_quiet "repeat recovered" check-fleet
w pg-router_status '{"core":{"state":"stopped"}}'
expect_wake "repeat after recovery" check-fleet "stopped"
# with a zero repeat window the same findings wake every time
env FIX="$FIX" PATH="$FIX/bin:$REAL_PATH" HERMES_CHECK_STATE_DIR="$FIX/state" HERMES_CHECK_REPEAT_SECONDS=0 \
  bash "$scripts/check-fleet.sh" >"$work/out" 2>/dev/null
[ "$(last)" = '{"wakeAgent": true}' ] || fail "a zero repeat window still suppressed"

# --- self-review: wakes on terminal calls in the last week, quiet without
reset sr1
expect_quiet "self-review without a log" self-review
now_iso="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
{
  echo "{\"time\":\"$now_iso\",\"tool\":\"terminal\",\"command\":\"bd list --label x\"}"
  echo "{\"time\":\"$now_iso\",\"tool\":\"terminal\",\"command\":\"bd show y\"}"
  echo "{\"time\":\"$now_iso\",\"tool\":\"read_file\",\"command\":null}"
  echo "{\"time\":\"2000-01-01T00:00:00Z\",\"tool\":\"terminal\",\"command\":\"old-command\"}"
} >"$FIX/tool-calls.jsonl"
expect_wake "self-review with terminal calls" self-review "terminal command in the last week: bd x2"
! grep -q old-command "$work/out" || fail "an old call was summarized"
reset sr2
echo "{\"time\":\"2000-01-01T00:00:00Z\",\"tool\":\"terminal\",\"command\":\"old\"}" >"$FIX/tool-calls.jsonl"
expect_quiet "self-review with only old calls" self-review
# the self-review ignores the repeat window: the same week's summary wakes it again
reset sr3
echo "{\"time\":\"$now_iso\",\"tool\":\"terminal\",\"command\":\"bd show y\"}" >"$FIX/tool-calls.jsonl"
expect_wake "self-review first" self-review "bd x1"
expect_wake "self-review second" self-review "bd x1"

# --- usage export: runs the export, never wakes, fails when the export fails
reset u1
printf '#!/bin/sh\necho ran >>"%s"\n' "$FIX/export.log" >"$FIX/bin/usage-export-fake"
chmod +x "$FIX/bin/usage-export-fake"
expect_quiet "usage export" usage-export
[ "$(cat "$FIX/export.log")" = ran ] || fail "the export command was not run"
printf '#!/bin/sh\nexit 4\n' >"$FIX/bin/usage-export-fake"
run usage-export
[ "$rc" = 4 ] || fail "a failing export exited $rc, not 4"
grep -q wakeAgent "$work/out" && fail "a failed export still printed a gate"

# --- the commands the scripts called: only read-only forms, bd ready never, pg-desk always --json
reset callcheck
for job in check-fleet check-system check-backlog check-watchers check-operator; do run "$job"; done
cat "$FIX/calls.log" >"$work/calls"
! grep -E '^bd .*\bready\b' "$work/calls" || fail "a script called bd ready"
grep -q '^pg-desk ' "$work/calls" || fail "the operator check never called pg-desk"
while IFS= read -r l; do
  case "$l" in
  pg-desk*--json*) ;;
  pg-desk*) fail "pg-desk without --json: $l" ;;
  esac
done <"$work/calls"
grep -qE '^bd -C /example/tracker list --label escalated --json$' "$work/calls" || {
  cat "$work/calls" >&2
  fail "unexpected bd call shape"
}
echo "cron scripts ok"
