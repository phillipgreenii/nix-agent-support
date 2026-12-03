#!/usr/bin/env bash
# Alert rule check for the pa-monitor scan-stale and daemon-connection-lost Grafana rules.
#
#   check-alert-rules.sh <scan-stale.yaml> <daemon-connection.yaml> <rule-tests-dir>
#
# Pins the Grafana-only fields promtool cannot run (uid, for, severity, noDataState, the
# threshold and the expression) of scan-stale, then wraps refId A of both rules as a Prometheus alert
# `expr: (<A>) <op> <threshold>` (op and threshold from the refId C evaluator, `for` and labels
# carried over) and runs every `*.test.yaml` in the rule-tests directory under
# `promtool test rules`. Modelled on packages/pg-keep-awake/check-alert-rules.sh.
set -euo pipefail

if [ "$#" -ne 3 ]; then
  echo "usage: check-alert-rules.sh <scan-stale.yaml> <daemon-connection.yaml> <rule-tests-dir>" >&2
  exit 2
fi
alerts="$1"
daemon_alerts="$2"
tests_dir="$3"

# scan-stale is the only rule of its file (pinned below); both rules are wrapped for promtool.
rule_uids='["pa-monitor-scan-stale"]'
wrapped_uids='["pa-monitor-scan-stale", "pa-monitor-daemon-connection-lost"]'

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

alerts_json="$(yq -o=json -I=0 '.' "$alerts")"

printf '%s' "$alerts_json" | jq -e '.apiVersion == 1' >/dev/null || fail "apiVersion must be 1"
printf '%s' "$alerts_json" | jq -e '[.. | objects | select(has("folderUid"))] | length == 0' >/dev/null ||
  fail "a folderUid is pinned"
printf '%s' "$alerts_json" | jq -e --argjson uids "$rule_uids" '
  ([.groups[].rules[].uid] | sort) == ($uids | sort)' >/dev/null ||
  fail "the file must hold exactly the rules in rule_uids"
printf '%s' "$alerts_json" | jq -e '
  .groups[].rules[]
  | .condition == "C"
    and ((.data | map(.refId)) == ["A", "B", "C"])
    and .for == "5m"
    and .noDataState == "OK"
    and .labels.severity == "warning"
    and (.data[0].model.expr == "(time() - max(pa_monitor_scan_last_success_timestamp)) and on() (sum_over_time(up{job=\"prometheus\"}[5m]) >= 8)")
    and (.data[2].model.conditions[0].evaluator == {"type": "gt", "params": [900]})' >/dev/null ||
  fail "pa-monitor-scan-stale: condition C, for 5m, noDataState OK, severity warning, age expression, gt 900"

daemon_json="$(yq -o=json -I=0 '.' "$daemon_alerts")"
printf '%s' "$daemon_json" | jq -e '
  [.groups[].rules[] | select(.uid == "pa-monitor-daemon-connection-lost")
   | (.condition == "C" and ((.data | map(.refId)) == ["A", "B", "C"])
      and .for == "5m" and .keepFiringFor == "15m")] == [true]' >/dev/null ||
  fail "pa-monitor-daemon-connection-lost must exist once: condition C over A, B, C, for 5m, keepFiringFor 15m"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$tests_dir"/*.test.yaml "$work/"
cd "$work"

printf '%s\n%s\n' "$alerts_json" "$daemon_json" | jq -s '{groups: (map(.groups) | add)}' | jq --argjson uids "$wrapped_uids" '
  [ .groups[].rules[] | select(.uid as $u | $uids | index($u)) ] as $rules
  | { groups: [ {
      name: "wrapped",
      interval: "1m",
      rules: [ $rules[]
        | (.data[] | select(.refId == "A") | .model.expr) as $a
        | (.data[] | select(.refId == "C") | .model.conditions[0].evaluator) as $e
        | ({ gt: ">", lt: "<" }[$e.type] // error("unsupported evaluator \($e.type)")) as $op
        | "(\($a)) \($op) \($e.params[0])" as $wrapped
        | { alert: .uid, expr: $wrapped, for: .for, labels: .labels } ]
    } ] }' >rules.yml

echo "--- wrapped rules"
yq '.' rules.yml
promtool check rules rules.yml

for t in *.test.yaml; do
  echo "--- $t"
  promtool test rules "$t"
done

echo "OK: PromQL cases pass"
