#!/usr/bin/env bash
# PromQL behaviour check for the pg-task-focus Grafana alert rules.
#
#   check-alert-rules.sh [<alerts.yaml> <rule-tests-dir>]
#
# With no arguments it checks grafana/alerting/ next to this script. Modelled on
# packages/pg-review/check-alert-rules.sh: every rule of the file has its refId A wrapped as a
# Prometheus `alert:` rule `expr: (<A>) <op> <threshold>` (op and threshold from the refId C
# evaluator, `for`, `keep_firing_for` and labels carried over) next to a recording rule
# `wrapped:<uid>` over the same expression, and every `*.test.yaml` in the rule-tests directory
# runs under `promtool test rules`. It also pins the host-sleep contract promtool cannot run:
# every rule declares a `sleep_class`, and a rule with an awake gate has noDataState OK.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
case "$#" in
0)
  alerts="$here/grafana/alerting/alerts.yaml"
  tests_dir="$here/grafana/alerting/rule-tests"
  ;;
2)
  alerts="$1"
  tests_dir="$2"
  ;;
*)
  echo "usage: check-alert-rules.sh [<alerts.yaml> <rule-tests-dir>]" >&2
  exit 2
  ;;
esac

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

alerts_json="$(yq -o=json -I=0 '.' "$alerts")"

printf '%s' "$alerts_json" | jq -e '.apiVersion == 1' >/dev/null || fail "apiVersion must be 1"
printf '%s' "$alerts_json" | jq -e '[.. | objects | select(has("folderUid"))] | length == 0' >/dev/null ||
  fail "a folderUid is pinned"
printf '%s' "$alerts_json" | jq -e '
  [.groups[].rules[] | select(.condition == "C" and ((.data | map(.refId)) == ["A", "B", "C"]) | not)] | length == 0' >/dev/null ||
  fail "every rule must have condition C over refIds A, B, C"
printf '%s' "$alerts_json" | jq -e '
  [.groups[].rules[] | select((.annotations.sleep_class // "") | IN("staleness", "rate", "persistent", "event") | not)] | length == 0' >/dev/null ||
  fail "every rule must declare sleep_class staleness, rate, persistent or event"
printf '%s' "$alerts_json" | jq -e '
  [.groups[].rules[]
   | select(.data[0].model.expr | contains("up{job=\"prometheus\"}"))
   | select(.noDataState != "OK")] | length == 0' >/dev/null ||
  fail "a rule gated on the Prometheus self-scrape must have noDataState OK (its absence is written into the expression)"
printf '%s' "$alerts_json" | jq -e '
  [.groups[].rules[] | select(.annotations.sleep_class == "persistent")
   | select((.keepFiringFor // "") | IN("15m", "30m", "1h") | not)] | length == 0' >/dev/null ||
  fail "a persistent rule must carry keepFiringFor of 15m or more"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$tests_dir"/*.test.yaml "$work/"
cd "$work"

printf '%s\n' "$alerts_json" | jq '
  [ .groups[].rules[] ] as $rules
  | { groups: [ {
      name: "wrapped",
      interval: "1m",
      rules: [ $rules[]
        | (.data[] | select(.refId == "A") | .model.expr) as $a
        | (.data[] | select(.refId == "C") | .model.conditions[0].evaluator) as $e
        | ({ gt: ">", lt: "<", gte: ">=" }[$e.type] // error("unsupported evaluator \($e.type)")) as $op
        | "(\($a)) \($op) \($e.params[0])" as $wrapped
        | ( ({ alert: .uid, expr: $wrapped, for: .for, labels: .labels } + (if .keepFiringFor then { keep_firing_for: .keepFiringFor } else {} end)),
            { record: ("wrapped:" + (.uid | gsub("-"; "_"))), expr: $wrapped } ) ]
    } ] }' >rules.yml

echo "--- wrapped rules"
yq '.' rules.yml
promtool check rules rules.yml

for t in *.test.yaml; do
  echo "--- $t"
  yq '.tests[].name | "case: " + .' "$t"
  promtool test rules "$t"
done

echo "OK: PromQL cases pass"
