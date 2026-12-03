#!/usr/bin/env bash
# hermes-notify against a stubbed pg-osx-notify that records its argv.
#
#   notify_test.sh <hermes-notify> <digest script>
#
# Covers the flags, the refusal of a call without a finding key, dedupe, the owner skip, the rate
# cap (active exempt), the records every post and suppression leave, and the digest's counts from
# fixture decision records.
set -euo pipefail
notify="$1" digest_script="$2"
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

work="$PWD/notify-work"
mkdir -p "$work"
export HERMES_OBSERVABILITY_LOG_DIR="$work/obs"
export HERMES_NOTIFY_STATE_DIR="$work/state"
calls="$work/calls.log"
cat >"$work/stub" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_CALLS"
exit "${STUB_EXIT:-0}"
STUB
chmod +x "$work/stub"
export STUB_CALLS="$calls"
export PG_OSX_NOTIFY_BIN="$work/stub"
log="$work/obs/hermes-notifications/notifications.jsonl"
ncalls() { if [ -f "$calls" ]; then wc -l <"$calls" | tr -d ' '; else echo 0; fi; }
lastcall() { tail -n 1 "$calls"; }
t0=1700000000
at() { HERMES_NOTIFY_NOW="$1" "$notify" "${@:2}"; }

echo "--- a call without a finding key is refused and posts nothing"
if at $t0 post --title T 2>"$work/err"; then fail "accepted a call without a key"; fi
grep -q -- '--key is required' "$work/err" || fail "no message: $(cat "$work/err")"
if at $t0 post --key "" --title T 2>/dev/null; then fail "accepted an empty key"; fi
if at $t0 post --key 'a b' --title T 2>/dev/null; then fail "accepted a key with a space"; fi
[ "$(ncalls)" = 0 ] || fail "a refused call posted"

echo "--- the flags: source, group, id, passive by default, the dashboard when there is no bead"
export HERMES_NOTIFY_DASHBOARD_URL="https://dashboard.example.test/digest"
export HERMES_NOTIFY_BEAD_URL_TEMPLATE="https://beads.example.test/issue/{id}"
export HERMES_NOTIFY_DEDUPE_SECONDS=600
export HERMES_NOTIFY_RATE_MAX=3
export HERMES_NOTIFY_RATE_WINDOW_SECONDS=3600
export HERMES_NOTIFY_RATE_EXEMPT_ACTIVE=1
export HERMES_NOTIFY_OWNERS="owned-* exact-key"
at $t0 post --key example-1 --title "Example" --body "first"
want='post --title Example --id example-1 --group hermes --source hermes --level passive --body first --url https://dashboard.example.test/digest'
[ "$(lastcall)" = "$want" ] || fail "argv: $(lastcall)"

echo "--- a bead links to the bead; active only for a person-blocker or time-sensitive"
at $((t0 + 1)) post --key example-2 --title "Blocked" --bead example-7 --person-blocker
want='post --title Blocked --id example-2 --group hermes --source hermes --level active --url https://beads.example.test/issue/example-7'
[ "$(lastcall)" = "$want" ] || fail "argv: $(lastcall)"
at $((t0 + 2)) post --key example-3 --title "Soon" --time-sensitive --subtitle "meeting"
case "$(lastcall)" in *"--level active"*"--subtitle meeting"*) ;; *) fail "time-sensitive: $(lastcall)" ;; esac
[ "$(ncalls)" = 3 ] || fail "want 3 posts, got $(ncalls)"

echo "--- dedupe: unchanged inside the window posts nothing; changed replaces through the same id; after the window posts again"
at $((t0 + 10)) post --key example-1 --title "Example" --body "first"
[ "$(ncalls)" = 3 ] || fail "a duplicate was posted"
at $((t0 + 20)) post --key example-1 --title "Example" --body "second"
[ "$(ncalls)" = 4 ] || fail "a changed finding was not posted"
case "$(lastcall)" in *"--id example-1"*"--body second"*) ;; *) fail "replacement argv: $(lastcall)" ;; esac
at $((t0 + 21)) post --key example-1 --title "Example" --body "second"
[ "$(ncalls)" = 4 ] || fail "the changed content was not remembered"
at $((t0 + 700)) post --key example-1 --title "Example" --body "second"
[ "$(ncalls)" = 5 ] || fail "an unchanged finding past the dedupe window was not posted"

echo "--- owner skip: a key matching an owner pattern is never posted"
at $((t0 + 800)) post --key owned-router-down --title "Owned"
at $((t0 + 801)) post --key exact-key --title "Owned"
[ "$(ncalls)" = 5 ] || fail "an owned finding was posted"
at $((t0 + 802)) post --key not-exact-key --title "Not owned" --time-sensitive
[ "$(ncalls)" = 6 ] || fail "a similar key was wrongly treated as owned"

echo "--- the rate cap: posts beyond 3 an hour are suppressed; active ones are exempt"
# passive posts so far inside the hour: example-1 x3 (t0, +20, +700), none else passive; cap is 3
at $((t0 + 900)) post --key example-9 --title "Over the cap"
[ "$(ncalls)" = 6 ] || fail "a post beyond the cap was made"
at $((t0 + 901)) post --key example-10 --title "Active is exempt" --person-blocker
[ "$(ncalls)" = 7 ] || fail "an active post was capped"
at $((t0 + 3601 + 20)) post --key example-9 --title "Over the cap"
[ "$(ncalls)" = 8 ] || fail "the cap did not reopen after its window"

echo "--- every post and suppression is recorded"
posted="$(jq -s '[.[] | select(.event == "posted")] | length' "$log")"
[ "$posted" = 8 ] || fail "posted records: $posted"
for reason in duplicate owner rate_cap; do
  [ "$(jq -s --arg r "$reason" '[.[] | select(.event == "suppressed" and .reason == $r)] | length' "$log")" -ge 1 ] ||
    fail "no suppression record for $reason"
done
[ "$(jq -s '[.[] | select(.event == "suppressed")] | length' "$log")" = 5 ] || fail "suppression records: $(jq -s '[.[] | select(.event == "suppressed")]' "$log")"
jq -e -s 'all(.[]; .msg == "notification" and (.time | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z$")) and (.key | length > 0))' "$log" >/dev/null ||
  fail "a record is malformed"
jq -e -s '[.[] | select(.key == "example-2")][0] | .bead == "example-7" and .notify_level == "active"' "$log" >/dev/null || fail "bead or level missing from a record"

echo "--- a failing notifier is recorded and the finding can be retried"
before="$(ncalls)"
if STUB_EXIT=4 at $((t0 + 9000)) post --key example-fail --title "F"; then fail "a failing notifier exited 0"; fi
jq -e -s '[.[] | select(.key == "example-fail")][0].event == "failed"' "$log" >/dev/null || fail "failure not recorded"
at $((t0 + 9001)) post --key example-fail --title "F"
[ "$(ncalls)" = $((before + 2)) ] || fail "a failed post was remembered as posted"

echo "--- the digest: counts from fixture decision records and the notification log"
rm -rf "$work/obs" "$work/state" "$calls"
mkdir -p "$work/obs/hermes-decisions"
now=1700100000
iso() { jq -rn --argjson e "$1" '$e | strftime("%Y-%m-%dT%H:%M:%SZ")'; }
dec="$work/obs/hermes-decisions/decisions.jsonl"
rec() { # <epoch> <action>
  jq -cn --arg t "$(iso "$1")" --arg a "$2" '{time: $t, level: "info", msg: "decision", finding: "f", bead: "none", action: $a, reason: "r"}' >>"$dec"
}
rec $((now - 100)) filed
rec $((now - 200)) filed
rec $((now - 300)) filed
rec $((now - 400)) comment
rec $((now - 500)) comment
rec $((now - 600)) handed_off
rec $((now - 700)) none
rec $((now - 90000)) filed
rec $((now - 90001)) comment
echo 'not json' >>"$dec"
HERMES_NOTIFY_NOW=$((now - 5000)) "$notify" post --key example-a --title A
HERMES_NOTIFY_NOW=$((now - 4000)) "$notify" post --key example-b --title B
HERMES_NOTIFY_NOW=$((now - 3000)) "$notify" post --key owned-x --title C
HERMES_NOTIFY_NOW=$((now - 200000)) "$notify" post --key example-old --title D
HERMES_NOTIFY_NOW=$now "$notify" digest
want='post --title Hermes daily digest --body Beads filed: 3. Beads updated: 2. Items moved forward: 1. Notifications sent: 2 (1 suppressed). --id hermes-digest --group hermes --source hermes --level passive --url https://dashboard.example.test/digest'
[ "$(lastcall)" = "$want" ] || fail "digest argv: $(lastcall)"
jq -e -s '[.[] | select(.msg == "digest")] | length == 1' "$log" >/dev/null || fail "the digest was not recorded"
echo "--- a digest is not itself counted as a notification sent, and is never rate capped"
HERMES_NOTIFY_RATE_MAX=1 HERMES_NOTIFY_NOW=$((now + 10)) "$notify" digest
case "$(lastcall)" in *"Notifications sent: 2 "*) ;; *) fail "the digest counted itself: $(lastcall)" ;; esac

echo "--- the digest job script runs the digest and never wakes the model"
rm -f "$calls"
out="$(HERMES_NOTIFY_NOW=$now bash "$digest_script")"
[ "$(printf '%s\n' "$out" | tail -n 1)" = '{"wakeAgent": false}' ] || fail "digest script last line: $out"
[ "$(ncalls)" = 1 ] || fail "the digest script did not post once"
