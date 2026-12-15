#!/usr/bin/env bash
# Behaviour check for the last-result rule hermes-matrix-init-incomplete.
#
#   check-init-incomplete-rule.sh <matrix-alerts.yaml> <last-result-fixtures-dir>
#
# logcli --stdin evaluates log queries only, not last_over_time, so this script splits the rule:
#
#   1. the expression must have the shape
#        max(last_over_time(<selector> |= "<filter>" | regexp "...(?P<incomplete>...)..." | unwrap incomplete [<look-back>]))
#      and its look-back must be at least 7 days (the init runs only on a changed apply, so the
#      result line can be days old);
#   2. logcli runs the selector and line filter over each fixture log to pick the RESULT lines;
#   3. the script then applies the rule's own semantics to the picked lines: the value is the
#      `incomplete` of the LAST RESULT line, no RESULT line means no data, and the rule fires when
#      that value is above the threshold.
#
# Fixtures (<dir>/<case>.log, expected outcome in the first line `# expect: fires|quiet`):
#   incomplete-last, incomplete-older-than-window, ok-after-incomplete, no-result.
# The window case is also asserted structurally: its last RESULT line is more than 1 day older
# than the newest line of the log and still inside the look-back.
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: check-init-incomplete-rule.sh <matrix-alerts.yaml> <fixtures-dir>" >&2
  exit 2
fi
alerts="$1"
fixtures="$2"
uid=hermes-matrix-init-incomplete
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

json="$(yq -o=json -I=0 '.' "$alerts")"
expr="$(jq -r --arg u "$uid" '.groups[].rules[] | select(.uid == $u) | .data[0].model.expr' <<<"$json")"
thr="$(jq -r --arg u "$uid" '.groups[].rules[] | select(.uid == $u) | .data[] | select(.refId == "C") | .model.conditions[0].evaluator.params[0]' <<<"$json")"
[ -n "$expr" ] && [ "$expr" != null ] || fail "rule $uid not found in $alerts"

shape='^max\(last_over_time\((\{[^}]*\} \|= "[^"]*") \| regexp "[^"]*\(\?P<incomplete>[^"]*" \| unwrap incomplete \[([0-9]+)([smhd])\]\)\)$'
[[ "$expr" =~ $shape ]] || fail "expression is not max(last_over_time(<selector> |= <filter> | regexp ... | unwrap incomplete [<window>])): $expr"
selector_filter="${BASH_REMATCH[1]}"
win_n="${BASH_REMATCH[2]}"
win_unit="${BASH_REMATCH[3]}"
case "$win_unit" in
s) mult=1 ;;
m) mult=60 ;;
h) mult=3600 ;;
d) mult=86400 ;;
esac
lookback=$((win_n * mult))
[ "$lookback" -ge $((7 * 86400)) ] || fail "look-back ${win_n}${win_unit} is shorter than 7 days"
[ "$thr" = 0 ] || fail "threshold is $thr, not 0 (incomplete is 0 or 1)"
jq -e --arg u "$uid" '.groups[].rules[] | select(.uid == $u) | .annotations.runbook_id == "hermes/matrix-init-incomplete"' <<<"$json" >/dev/null ||
  fail "the rule does not carry runbook_id hermes/matrix-init-incomplete"

ts_epoch() { date -d "$1" +%s; }

n=0
for f in "$fixtures"/*.log; do
  case_name="$(basename "$f" .log)"
  expect="$(sed -nE '1s/^# expect: (fires|quiet)$/\1/p' "$f")"
  [ -n "$expect" ] || fail "$case_name: first line must be '# expect: fires|quiet'"
  picked="$(HOME="${TMPDIR:-/tmp}" logcli query --stdin --quiet "$selector_filter" <"$f")" ||
    fail "$case_name: logcli cannot run $selector_filter"
  # logcli --stdin prints the selected lines in input order; the last one is the most recent.
  last="$(printf '%s\n' "$picked" | grep . | tail -n 1 || true)"
  if [ -z "$last" ]; then
    outcome=quiet # no result line: no data, the rule's noDataState is OK
  else
    [[ "$last" =~ incomplete=([01])\  ]] || fail "$case_name: last result line has no incomplete value: $last"
    if [ "${BASH_REMATCH[1]}" -gt "$thr" ]; then outcome=fires; else outcome=quiet; fi
    if [ "$case_name" = incomplete-older-than-window ]; then
      [[ "$last" =~ ([0-9]{4}-[0-9]{2}-[0-9]{2}\ [0-9:]{8}) ]] || fail "$case_name: no timestamp in $last"
      last_ts="$(ts_epoch "${BASH_REMATCH[1]}")"
      newest="$(grep -E '^[0-9]{4}-' "$f" | tail -n 1 | cut -c1-19)"
      age=$(($(ts_epoch "$newest") - last_ts))
      [ "$age" -gt 86400 ] || fail "$case_name: the incomplete result is only ${age}s older than the newest line"
      [ "$age" -lt "$lookback" ] || fail "$case_name: the incomplete result is outside the look-back"
    fi
  fi
  [ "$outcome" = "$expect" ] || fail "$case_name: expected $expect, the rule would be $outcome"
  echo "ok: $case_name -> $outcome"
  n=$((n + 1))
done
[ "$n" -ge 4 ] || fail "expected at least 4 fixture cases, found $n"
echo "OK: hermes-matrix-init-incomplete follows the last result line"
