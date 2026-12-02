#!/usr/bin/env bash
# Structure and LogQL behaviour check for the pg-origin-guard Grafana alert rule, plus mutant
# self-tests proving each rule can fail.
#
#   check-alert-rules.sh <alerts.yaml> <rule-tests-dir>
#   check-alert-rules.sh --self-test <alerts.yaml> <rule-tests-dir>
#
# promtool cannot evaluate LogQL and logcli cannot run metric queries ("metrics Query: not
# supported"), so the behaviour is checked in two steps. The expression
#   last_over_time(<sel> | json realm, available, event | event="guard_state" | __error__=""
#     | unwrap available [2h]) by (realm) < bool 1
# is cut into its log pipeline (run by `logcli query --stdin`, which keeps the guard_state rows) and
# its window; the last-value-per-realm and `< bool 1` steps are modelled in jq. A fixture
# <name>.jsonl (event rows in the tool's real shape) is evaluated at one instant, the newest ts of
# the file, and <name>.expect lists the realms that must fire (one per line, empty for none). A
# fixture with a <name>.at file is evaluated at every instant in it instead: one line per instant,
# "<ts> <realm> ..." naming the realms that must fire at that instant ("-" for none), and needs no
# .expect. Per realm and instant the event rows with ts in (instant - window, instant] are taken,
# the last one by ts wins, and the realm fires when that row has available=0. logcli ignores the
# stream selector, which rule S3 pins instead.
#
# Every failure line starts with RULE-xn so a mutant can assert the exact rule that fired.
#
#   S1  one rule pg-origin-guard-auth-unavailable in folder Work, no folderUid, condition C with
#       refIds A B C, a threshold gt 0, labels exactly {severity: critical}, noDataState OK,
#       for 10m
#   S2  the annotations summary and description are non-empty STATIC text (no templating)
#   S3  the expression has the contract's shape: last_over_time over {service_name="pg-origin-guard"}
#       guard_state rows with a [2h] window, by (realm), < bool 1; no awake gate or other metric
#   B1  the fixtures cover unavailable-only, recovery, flapping, no data and the 60 minute gaps
#       (gaps.at), each with an .expect (or .at) file
#   B2  for every fixture and instant the realms that fire are exactly the expected realms
#
# Needs yq (mikefarah), jq, sed and logcli (grafana-loki).
# Exit codes: 0 consistent (self-test: real inputs pass and every mutant fails with exactly its
# own rule), 1 a rule failed, 2 usage error or unreadable input or a missing tool.
set -euo pipefail

usage() {
  echo "usage: check-alert-rules.sh [--self-test] <alerts.yaml> <rule-tests-dir>" >&2
  exit 2
}

selftest=0
if [ "${1:-}" = "--self-test" ]; then
  selftest=1
  shift
fi
[ "$#" -eq 2 ] || usage
alerts="$1"
tests="$2"
if [ ! -r "$alerts" ] || [ ! -f "$alerts" ]; then
  echo "check-alert-rules.sh: cannot read $alerts" >&2
  exit 2
fi
if [ ! -d "$tests" ]; then
  echo "check-alert-rules.sh: not a directory: $tests" >&2
  exit 2
fi
for tool in yq jq sed logcli; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "check-alert-rules.sh: $tool is not on PATH" >&2
    exit 2
  fi
done

uid="pg-origin-guard-auth-unavailable"
sel='{service_name="pg-origin-guard"}'

# select_rows <pipeline> <file>: the raw lines of the file the pipeline selects (fails when logcli does).
select_rows() {
  HOME="${TMPDIR:-/tmp}" logcli query --stdin --quiet -o raw "$1" <"$2" 2>/dev/null
}

# fire_at <rows-file> <instant> <window-seconds>: the realms firing at the instant, sorted, one per line.
fire_at() {
  jq -s -r --arg at "$2" --argjson w "$3" '
    ($at | fromdateiso8601) as $t
    | map(select((.ts | fromdateiso8601) as $e | $e > $t - $w and $e <= $t))
    | group_by(.realm) | map(sort_by(.ts) | last | select(.available == 0) | .realm) | .[]' "$1" | sort
}

# lint <alerts.yaml> <tests-dir>: prints RULE-xn lines to stderr, returns 1 when any fired.
lint() {
  local file="$1" dir="$2" status=0 json expr rule p0 window f name want got at tmp
  json="$(yq -o=json -I=0 '.' "$file")"
  rule="$(jq -c --arg u "$uid" '[.groups[]?.rules[]? | select(.uid == $u)] | if length == 1 then .[0] else empty end' <<<"$json")"
  if [ -z "$rule" ] ||
    ! jq -e '
      ([.groups[].rules[]] | length) == 1
      and (.groups | length) == 1 and .groups[0].folder == "Work"
      and ([.. | objects | select(has("folderUid"))] | length) == 0
      and (.groups[0].rules[0] | .condition == "C" and ((.data | map(.refId)) == ["A", "B", "C"])
        and .data[2].model.conditions[0].evaluator == {"type": "gt", "params": [0]}
        and .labels == {"severity": "critical"} and .noDataState == "OK" and .for == "10m")
    ' <<<"$json" >/dev/null; then
    echo "RULE-S1: the rule file does not hold exactly $uid with the contract's group, folder, threshold, labels, noDataState and for" >&2
    return 1
  fi
  if ! jq -e '
      (.annotations | (.summary // "") != "" and (.description // "") != ""
       and ([.summary, .description] | all(test("[{][{]|[$]") | not)))' <<<"$rule" >/dev/null; then
    echo "RULE-S2: the annotations must be non-empty static text with no templating" >&2
    status=1
  fi
  expr="$(jq -r '.data[0].model.expr' <<<"$rule")"
  p0="" window=""
  if [[ $expr =~ ^last_over_time\((\{service_name=\"pg-origin-guard\"\}\ \|\ json\ realm,\ available,\ event\ \|\ event=\"guard_state\"\ \|\ __error__=\"\")\ \|\ unwrap\ available\ \[2h\]\)\ by\ \(realm\)\ \<\ bool\ 1$ ]]; then
    p0="${BASH_REMATCH[1]}"
    window=7200
  else
    echo "RULE-S3: the expression does not have the contract's shape: $expr" >&2
    return 1
  fi
  [ "${p0%% |*}" = "$sel" ] || status=1

  # B1: the required scenarios exist, each with its .expect (or .at).
  for name in unavailable-heartbeats recovery flapping no-data gaps; do
    if [ ! -f "$dir/$name.jsonl" ] || { [ ! -f "$dir/$name.expect" ] && [ ! -f "$dir/$name.at" ]; }; then
      echo "RULE-B1: missing fixture $name.jsonl or its .expect/.at" >&2
      status=1
    fi
  done
  tmp="$(mktemp -d)"
  for f in "$dir"/*.jsonl; do
    name="$(basename "$f" .jsonl)"
    [ -f "$dir/$name.expect" ] || [ -f "$dir/$name.at" ] || continue
    if ! select_rows "$p0" "$f" >"$tmp/rows.jsonl"; then
      echo "RULE-B2: $name: logcli cannot run the pipeline" >&2
      status=1
      continue
    fi
    if [ -f "$dir/$name.at" ]; then
      while read -r at want; do
        [ -n "$at" ] || continue
        [ "$want" = "-" ] && want=""
        want="$(printf '%s\n' $want | sort)"
        got="$(fire_at "$tmp/rows.jsonl" "$at" "$window")"
        if [ "$got" != "$want" ]; then
          echo "RULE-B2: $name at $at: realms firing [$(echo "$got" | tr '\n' ' ')] differ from the expected [$(echo "$want" | tr '\n' ' ')]" >&2
          status=1
        fi
      done <"$dir/$name.at"
    else
      want="$(sort "$dir/$name.expect")"
      at="$(jq -r '.ts' "$f" 2>/dev/null | sort | tail -n1)"
      got=""
      [ -z "$at" ] || got="$(fire_at "$tmp/rows.jsonl" "$at" "$window")"
      if [ "$got" != "$want" ]; then
        echo "RULE-B2: $name: realms firing [$(echo "$got" | tr '\n' ' ')] differ from the expected [$(echo "$want" | tr '\n' ' ')]" >&2
        status=1
      fi
    fi
  done
  rm -rf "$tmp"
  return "$status"
}

if [ "$selftest" -eq 0 ]; then
  lint "$alerts" "$tests"
  exit $?
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

if ! out="$(lint "$alerts" "$tests" 2>&1)"; then
  echo "self-test: the real inputs fail:" >&2
  echo "$out" >&2
  exit 1
fi

fail=0
# mutant <rule> <description> <yq-expression> [<fixture-name-to-remove>]
mutant() {
  local rule="$1" desc="$2" yexpr="$3" rm_name="${4:-}" dir out
  dir="$(mktemp -d "$work/m.XXXXXX")"
  mkdir "$dir/fx"
  for f in "$tests"/*; do
    cat "$f" >"$dir/fx/$(basename "$f")"
  done
  if [ -n "$rm_name" ]; then
    rm -f "$dir/fx/$rm_name.jsonl" "$dir/fx/$rm_name.expect"
  fi
  if [ -n "$yexpr" ]; then
    yq "$yexpr" "$alerts" >"$dir/alerts.yaml"
    if cmp -s "$alerts" "$dir/alerts.yaml"; then
      echo "self-test: mutant $rule ($desc) did not change the alerts file" >&2
      fail=1
      return
    fi
  else
    cat "$alerts" >"$dir/alerts.yaml"
  fi
  if out="$(lint "$dir/alerts.yaml" "$dir/fx" 2>&1)"; then
    echo "self-test: mutant $rule ($desc) passed" >&2
    fail=1
  elif ! grep -q "^$rule:" <<<"$out" || grep -v "^$rule:" <<<"$out" | grep -q '^RULE-'; then
    echo "self-test: mutant $rule ($desc) failed with other rules:" >&2
    echo "$out" >&2
    fail=1
  fi
}

r='.groups[0].rules[0]'
mutant RULE-S1 "for 5m" "$r.for = \"5m\""
mutant RULE-S1 "noDataState Alerting" "$r.noDataState = \"Alerting\""
mutant RULE-S1 "severity warning" "$r.labels.severity = \"warning\""
mutant RULE-S1 "folder renamed" '.groups[0].folder = "Other"'
mutant RULE-S2 "templated annotation" "$r.annotations.description = \"realm {{ \$labels.realm }} is down\""
mutant RULE-S3 "awake gate appended" "$r.data[0].model.expr += \" unless on() (pg_keep_awake_awake == 0)\""
mutant RULE-S3 "15m window" "$r.data[0].model.expr |= sub(\"2h\\]\", \"15m]\")"
mutant RULE-S3 "count shape restored" "$r.data[0].model.expr = \"sum by (realm)(count_over_time({service_name=\\\"pg-origin-guard\\\"} | json | available=\\\"0\\\" [15m])) > 0\""
mutant RULE-B1 "recovery fixture missing" "" recovery
dir="$(mktemp -d "$work/m.XXXXXX")"
mkdir "$dir/fx"
for f in "$tests"/*; do cat "$f" >"$dir/fx/$(basename "$f")"; done
echo zr >"$dir/fx/recovery.expect"
if out="$(lint "$alerts" "$dir/fx" 2>&1)"; then
  echo "self-test: mutant RULE-B2 (wrong expectation) passed" >&2
  fail=1
elif ! grep -q '^RULE-B2:' <<<"$out"; then
  echo "self-test: mutant RULE-B2 (wrong expectation) failed with other rules:" >&2
  echo "$out" >&2
  fail=1
fi
exit "$fail"
