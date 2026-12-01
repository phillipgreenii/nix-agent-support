#!/usr/bin/env bash
# Structure and LogQL behaviour check for the pg-router-claude-login-expired Grafana rule.
#
#   check-claude-login-alert.sh <claude-login-alerts.yaml> <loki-rule-tests-dir>
#
# promtool cannot evaluate LogQL, so the behaviour is checked with `logcli query --stdin`: the
# expression `sum(count_over_time(<pipeline> [15m])) > 0` is cut at the window, and every
# <name>.jsonl fixture (event rows in the handler's real shape, the whole file standing for the
# 15 minute window) fires when the pipeline selects at least one row. The matching
# <name>.expect holds `fire` or `quiet`. logcli ignores the stream selector, so the selector is
# pinned separately.
#
# Needs yq (mikefarah), jq and logcli (grafana-loki).
# Exit codes: 0 consistent, 1 a check failed, 2 usage error or a missing tool.
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: check-claude-login-alert.sh <alerts.yaml> <loki-rule-tests-dir>" >&2
  exit 2
fi
alerts="$1"
tests="$2"
for tool in yq jq logcli; do
  command -v "$tool" >/dev/null 2>&1 || {
    echo "check-claude-login-alert.sh: $tool is not on PATH" >&2
    exit 2
  }
done
[ -r "$alerts" ] || {
  echo "check-claude-login-alert.sh: cannot read $alerts" >&2
  exit 2
}
[ -d "$tests" ] || {
  echo "check-claude-login-alert.sh: not a directory: $tests" >&2
  exit 2
}

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

uid="pg-router-claude-login-expired"
json="$(yq -o=json -I=0 '.' "$alerts")"
jq -e --arg u "$uid" '
  ([.groups[].rules[]] | length) == 1
  and (.groups | length) == 1 and .groups[0].folder == "Work"
  and ([.. | objects | select(has("folderUid"))] | length) == 0
  and (.groups[0].rules[0] | .uid == $u and .condition == "C"
    and ((.data | map(.refId)) == ["A", "B", "C"])
    and .data[0].datasourceUid == "loki" and .data[0].model.queryType == "instant"
    and .data[2].model.conditions[0].evaluator == {"type": "gt", "params": [0]}
    and .labels == {"severity": "critical"} and .noDataState == "OK"
    and .keepFiringFor == "30m"
    and (.annotations | (.summary // "") != "" and (.description // "") != ""
         and ([.summary, .description] | all(test("[{][{]|[$]") | not))))
' <<<"$json" >/dev/null || fail "$uid: structure (folder Work, loki instant query, gt 0, critical, noDataState OK, keepFiringFor 30m, static annotations)"
[ "${#uid}" -le 40 ] || fail "uid exceeds Grafana's 40-char cap"

expr="$(jq -r '.groups[0].rules[0].data[0].model.expr' <<<"$json")"
pipeline=""
if [[ $expr =~ ^sum\(count_over_time\((\{service_name=\"pg-router-ccpool-handler-events\"\}\ \|\ json\ \|\ failure_signature=\"api-auth\")\ \[15m\]\)\)\ \>\ 0$ ]]; then
  pipeline="${BASH_REMATCH[1]}"
else
  fail "the expression does not have the contract's shape: $expr"
fi

for name in login-expired other-signatures no-data; do
  [ -f "$tests/$name.jsonl" ] && [ -f "$tests/$name.expect" ] || fail "missing fixture $name.jsonl or $name.expect"
done

for f in "$tests"/*.jsonl; do
  name="$(basename "$f" .jsonl)"
  [ -f "$tests/$name.expect" ] || fail "$name: no .expect file"
  out="$(HOME="${TMPDIR:-/tmp}" logcli query --stdin --quiet "$pipeline" <"$f" 2>/dev/null)" || fail "$name: logcli cannot run the pipeline"
  n="$(printf '%s' "$out" | grep -c . || true)"
  got=quiet
  [ "$n" -gt 0 ] && got=fire
  want="$(tr -d '[:space:]' <"$tests/$name.expect")"
  [ "$got" = "$want" ] || fail "$name: $n rows selected, rule would $got, expected $want"
done

# Negative control: a pipeline that matches another signature must differ on the firing fixture.
out="$(HOME="${TMPDIR:-/tmp}" logcli query --stdin --quiet "${pipeline//api-auth/api-nonexistent}" <"$tests/login-expired.jsonl" 2>/dev/null || true)"
[ "$(printf '%s' "$out" | grep -c . || true)" -eq 0 ] || fail "negative control: a different signature still selected rows"
echo "OK: $uid structure and fixtures pass"
