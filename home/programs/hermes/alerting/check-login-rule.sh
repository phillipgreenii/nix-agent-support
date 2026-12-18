#!/usr/bin/env bash
# Shows what the lapsed-login rule (hermes-claude-login-lapsed) matches and who wrote it.
#
#   check-login-rule.sh <loki-rules.yaml> <loki-fixtures-dir>
#
# The shared log-rule harness of the alert contract check C8 proves the rule fires on its positive
# fixture and stays quiet on its negative one. This adds the two facts the rule's design rests on:
#
#   1. the matched line is a line Hermes's OWN logger writes into errors.log while a model turn
#      fails (the line starts with a log timestamp, level and Python logger name, and the logger
#      is Hermes code, never the decision-record writer or the tool-call hook), because the model
#      cannot write anything while the login has lapsed;
#   2. the rule reads the errors source only, so a decision record or a tool-call line that quotes
#      the exception's name (an agent explaining an outage) cannot re-fire the alert.
#
# The matched lines are printed, with the component that wrote each.
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: check-login-rule.sh <loki-rules.yaml> <loki-fixtures-dir>" >&2
  exit 2
fi
alerts="$1"
fixtures="$2"
uid=hermes-claude-login-lapsed

expr="$(yq -o=json -I=0 '.' "$alerts" | jq -r --arg u "$uid" '.groups[].rules[] | select(.alert == $u) | .expr')"
selector='{service_name="hermes-errors"}'
case "$expr" in
*"$selector"*) ;;
*)
  echo "FAIL: the rule does not read the raw errors log source $selector: $expr" >&2
  exit 1
  ;;
esac
pipeline="$(printf '%s' "$expr" | sed -nE 's/^sum\(count_over_time\((.*) \[[0-9]+[smh]\]\)\) > 0$/\1/p')"
[ -n "$pipeline" ] || {
  echo "FAIL: cannot cut the pipeline out of $expr" >&2
  exit 1
}

run() { HOME="${TMPDIR:-/tmp}" logcli query --stdin --quiet "$pipeline" <"$1"; }

matched="$(run "$fixtures/$uid.positive.jsonl")"
[ -n "$matched" ] || {
  echo "FAIL: the positive fixture matches nothing" >&2
  exit 1
}
echo "--- lines the rule matches (and the component that wrote each)"
n=0
while IFS= read -r line; do
  # logcli prints "<timestamp> {} <line>" in stdin mode; drop its prefix
  body="${line#* \{\} }"
  [[ "$body" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}\ [0-9:,]+\ [A-Z]+\  ]] || {
    echo "FAIL: matched line is not in Hermes's log format: $line" >&2
    exit 1
  }
  component="$(printf '%s' "$body" | sed -nE 's/^[0-9-]+ [0-9:,]+ [A-Z]+ (\[[^]]*\] )?([A-Za-z0-9_.]+):.*/\2/p')"
  [ -n "$component" ] || {
    echo "FAIL: no logger name in the matched line: $body" >&2
    exit 1
  }
  case "$component" in
  hermes_decision_record | tool_call_log | hermes_usage_export)
    echo "FAIL: the rule matched a line written by $component, which needs a working model turn: $body" >&2
    exit 1
    ;;
  esac
  printf 'component=%s  line=%s\n' "$component" "$body"
  n=$((n + 1))
done <<<"$matched"
[ "$n" -ge 1 ]

# The pipeline is bound to the errors source's selector (checked above), so a decision record or a
# tool-call line that merely quotes the exception's name (a reason, a grep command) is a line of
# another source (service_name hermes-decisions, hermes-tool-calls) and is never this rule's input.
echo "OK: the lapsed-login rule matches only lines written by Hermes's own logger"
