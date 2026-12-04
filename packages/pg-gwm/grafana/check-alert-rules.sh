#!/usr/bin/env bash
# Alert rule check for the pg-gwm Grafana alert rules.
#
#   check-alert-rules.sh <alerts.yaml> <alerts-reaper.yaml> <dashboard.json> <rule-tests-dir> <probe run.go>
#
# Three parts:
#
#   1. Grafana-only fields, read with yq and asserted with jq: the exact uid set, uid length,
#      condition C over refIds A, B, C, the per-rule `for`, threshold, noDataState and severity,
#      execErrState Error, the absence of any folderUid, and the dashboard annotations (the panel
#      id must exist exactly once in the dashboard JSON). alerts.yaml holds exactly the exporter-down,
#      broken-persisting, max-reached-rate, unmanaged-worktrees and collector-stale rules and alerts-reaper.yaml exactly the reaper-stale
#      rule. Both rules carry noDataState OK, because the absence they report is written into the expression.
#      Part 1b pins the dashboard's Current leases table (panel 12): its Infinity datasource, the
#      relative /leases url, the status colour mapping and the layout.
#   2. Registration: the pg-gwm-* entries of registeredRuleUIDs in the router probe's
#      run.go are exactly the rule uids of the two files (alerts.yaml first), in order.
#   3. PromQL behaviour: refId A of every rule is wrapped as a Prometheus `alert:` rule
#      `expr: (<A>) <op> <threshold>` (op and threshold from the refId C evaluator, `for` and
#      labels carried over) next to a recording rule `wrapped:<uid>` over the same expression, and
#      every `*.test.yaml` in the rule-tests directory runs under `promtool test rules`.
set -euo pipefail

if [ "$#" -ne 5 ]; then
  echo "usage: check-alert-rules.sh <alerts.yaml> <alerts-reaper.yaml> <dashboard.json> <rule-tests-dir> <probe run.go>" >&2
  exit 2
fi
alerts="$1"
reaper_alerts="$2"
dashboard="$3"
tests_dir="$4"
run_go="$5"

# uid, for, threshold, dashboard panel id, evaluator, noDataState, severity: one row per rule,
# alerts.yaml's first, then alerts-reaper.yaml's. An empty panel id means the rule links no
# dashboard panel (the exporter-down rule, the exporter's working signal, which alerts on the exporter's absence).
rows='[
  ["pg-gwm-exporter-down", "10m", 1, "", "lt", "OK", "critical"],
  ["pg-gwm-broken-persisting", "1h", 0, "2", "gt", "OK", "warning"],
  ["pg-gwm-max-reached-rate", "0m", 5, "8", "gt", "OK", "warning"],
  ["pg-gwm-unmanaged-worktrees", "0m", 0, "", "gt", "OK", "warning"],
  ["pg-gwm-collector-stale", "0m", 600, "", "gt", "OK", "warning"],
  ["pg-gwm-reaper-stale", "0m", 1800, "10", "gt", "OK", "warning"]
]'
rule_uids="$(printf '%s' "$rows" | jq -c '[.[][0]]')"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

main_json="$(yq -o=json -I=0 '.' "$alerts")"
reaper_json="$(yq -o=json -I=0 '.' "$reaper_alerts")"
[ "$(printf '%s' "$main_json" | jq -c '[.groups[].rules[].uid]')" = '["pg-gwm-exporter-down","pg-gwm-broken-persisting","pg-gwm-max-reached-rate","pg-gwm-unmanaged-worktrees","pg-gwm-collector-stale"]' ] ||
  fail "alerts.yaml must hold exactly the exporter-down, broken-persisting, max-reached-rate, unmanaged-worktrees and collector-stale rules"
[ "$(printf '%s' "$reaper_json" | jq -c '[.groups[].rules[].uid]')" = '["pg-gwm-reaper-stale"]' ] ||
  fail "alerts-reaper.yaml must hold exactly the reaper-stale rule"
alerts_json="$(jq -cn --argjson a "$main_json" --argjson b "$reaper_json" '$a + {groups: ($a.groups + $b.groups)}')"

assert() {
  local msg="$1" prog="$2"
  shift 2
  if ! printf '%s' "$alerts_json" | jq -e "$@" "$prog" >/dev/null 2>&1; then
    fail "$msg"
  fi
}

# --- part 1: Grafana-only fields -------------------------------------------------------

assert "apiVersion must be 1" '.apiVersion == 1'
assert "no rule may read host_power_last_wake or host_power_last_sleep: they mean user full wake, not host running (gate on the up{job=\"prometheus\"} self-scrape instead)" \
  '[.groups[].rules[].data[] | (.model.expr // "") | select(test("host_power_last_(wake|sleep)"))] | length == 0'
assert "no folderUid may appear anywhere (grafana/grafana#125079)" \
  '[.. | objects | select(has("folderUid"))] | length == 0'
assert "every group must name a folder by title" \
  '[.groups[] | select((.folder // "") == "")] | length == 0'
assert "rule uids must be exactly the tested set, in order" \
  '[.groups[].rules[].uid] == $uids' --argjson uids "$rule_uids"

dash_uid="$(jq -r '.uid' "$dashboard")"
while IFS=$'\t' read -r uid for_ thr op nodata sev panel; do
  assert "$uid: uid at most 40 characters" '.groups[].rules[] | select(.uid == $u) | (.uid | length) <= 40' --arg u "$uid"
  assert "$uid: condition C over A, B, C; for $for_; noDataState $nodata; execErrState Error; severity $sev" \
    '.groups[].rules[] | select(.uid == $u)
     | .condition == "C" and (.data | map(.refId) == ["A", "B", "C"]) and .for == $f
       and .noDataState == $nd and .execErrState == "Error" and .labels == { severity: $sev }
       and ((.title // "") != "") and ((.annotations.summary // "") != "") and ((.annotations.description // "") != "")' \
    --arg u "$uid" --arg f "$for_" --arg nd "$nodata" --arg sev "$sev"
  assert "$uid: refId C is a single $op $thr threshold stage over B" \
    '.groups[].rules[] | select(.uid == $u) | (.data[] | select(.refId == "C") | .model)
     | .type == "threshold" and .expression == "B"
       and .conditions == [{ evaluator: { type: $op, params: [$t] } }]' \
    --arg u "$uid" --argjson t "$thr" --arg op "$op"
  assert "$uid: refId A is an instant query on the prometheus datasource" \
    '.groups[].rules[] | select(.uid == $u) | (.data[] | select(.refId == "A"))
     | .datasourceUid == "prometheus" and .model.instant == true and (.model.expr | test("pg_gwm_|min\\(up\\{job=\"pg-gwm\"\\}\\)"))' --arg u "$uid"
  if [ -z "$panel" ]; then
    assert "$uid: must link no dashboard panel" \
      '.groups[].rules[] | select(.uid == $u) | (.annotations | has("__dashboardUid__") or has("__panelId__")) | not' --arg u "$uid"
    continue
  fi
  assert "$uid: annotations link the pool dashboard panel $panel" \
    '.groups[].rules[] | select(.uid == $u) | .annotations.__dashboardUid__ == $d and .annotations.__panelId__ == $p' \
    --arg u "$uid" --arg d "$dash_uid" --arg p "$panel"
  jq -e --arg pid "$panel" \
    '[.. | objects | select(has("gridPos")) | select((.id | tostring) == $pid)] | length == 1' \
    "$dashboard" >/dev/null || fail "$uid: __panelId__ $panel does not exist in the dashboard JSON exactly once"
done < <(printf '%s' "$rows" | jq -r '.[] | [.[0], .[1], (.[2] | tostring), .[4], .[5], .[6], .[3]] | @tsv')

# --- part 1b: the Current leases table ---------------------------------------------------
# Panel 12 reads serve's GET /leases through the pg-gwm-infinity datasource (registered by the
# pg-gwm-exporter darwin module) with a relative URL, and colours every worktree status.

dash_assert() {
  local msg="$1" prog="$2"
  shift 2
  jq -e "$@" "$prog" "$dashboard" >/dev/null 2>&1 || fail "$msg"
}
dash_assert "panel 12 must be exactly one table titled Current leases" \
  '[.panels[] | select(.id == 12)] | length == 1 and .[0].type == "table" and .[0].title == "Current leases"'
dash_assert "panel ids must be unique" '[.panels[].id] | length == (unique | length)'
dash_assert "panel 12 must target the pg-gwm-infinity Infinity datasource at the relative url /leases, records root, backend parser" \
  '.panels[] | select(.id == 12)
   | .datasource == { type: "yesoreyeram-infinity-datasource", uid: "pg-gwm-infinity" }
     and (.targets | length == 1)
     and (.targets[0] | .datasource.uid == "pg-gwm-infinity" and .url == "/leases" and .root_selector == "records"
          and .parser == "backend" and .source == "url" and .type == "json")'
dash_assert "panel 12 Status value mapping must cover exactly the eight worktree statuses" \
  '.panels[] | select(.id == 12)
   | [.fieldConfig.overrides[] | select(.matcher.options == "Status") | .properties[] | select(.id == "mappings")
      | .value[] | .options | keys[]] | sort
     == (["lease-expired", "broken", "leased", "preparing", "creating", "reclaiming", "released", "available"] | sort)'
dash_assert "panel 12 must show no expiry for a null Time left" \
  '.panels[] | select(.id == 12) | [.fieldConfig.overrides[] | select(.matcher.options == "Time left") | .properties[]
   | select(.id == "noValue") | .value] == ["no expiry"]'
dash_assert "panel 12 and the Data as of stat must sit at the top, every other panel below them" \
  '([.panels[] | select(.id == 12 or .id == 13) | .gridPos.y] | all(. == 0))
   and ([.panels[] | select(.id != 12 and .id != 13) | .gridPos.y] | all(. >= 10))'

# --- part 2: registration with the router probe ----------------------------------------

from_file="$({ alert-rule-uids "$alerts" && alert-rule-uids "$reaper_alerts"; } | paste -sd, -)"
# Only the registeredRuleUIDs block counts: run.go names pg-gwm-reaper-stale again in other lists.
from_probe="$(sed -n '/^var registeredRuleUIDs = /,/^}/p' "$run_go" | grep -oE '"pg-gwm-[a-z-]+",' | tr -d '",' | paste -sd, -)"
[ "$from_file" = "$from_probe" ] ||
  fail "registeredRuleUIDs in run.go has [$from_probe], the rule file has [$from_file]"

# --- part 3: PromQL behaviour -----------------------------------------------------------

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$tests_dir"/*.test.yaml "$work/"
cd "$work"

printf '%s\n' "$alerts_json" | jq --argjson uids "$rule_uids" '
  [ .groups[].rules[] | select(.uid as $u | $uids | index($u)) ] as $rules
  | { groups: [ {
      name: "wrapped",
      interval: "1m",
      rules: [ $rules[]
        | (.data[] | select(.refId == "A") | .model.expr) as $a
        | (.data[] | select(.refId == "C") | .model.conditions[0].evaluator) as $e
        | ({ gt: ">", lt: "<" }[$e.type] // error("unsupported evaluator \($e.type)")) as $op
        | "(\($a)) \($op) \($e.params[0])" as $wrapped
        | ( { alert: .uid, expr: $wrapped, for: .for, labels: .labels },
            { record: ("raw:" + (.uid | gsub("-"; "_"))), expr: $a },
            { record: ("wrapped:" + (.uid | gsub("-"; "_"))), expr: $wrapped } ) ]
    } ] }' >rules.yml

echo "--- wrapped rules"
yq '.' rules.yml
promtool check rules rules.yml

for uid in $(printf '%s' "$rule_uids" | jq -r '.[]'); do
  [ -f "$uid.test.yaml" ] || fail "$uid has no rule-tests/$uid.test.yaml"
done
for t in *.test.yaml; do
  echo "--- $t"
  yq '.tests[].name | "case: " + .' "$t"
  promtool test rules "$t"
done

echo "OK: Grafana-only fields, probe registration and PromQL cases pass"
