#!/usr/bin/env bash
# Registration and dashboard check for the pg-gwm alert rules and dashboard.
#
#   check-registration.sh <rules.yaml> <alerts-delete.yaml> <dashboard.json> <probe run.go>
#
# The rules' own fields, tests and runbooks are checked by the alert contract checks (C1 to C8) over
# alerting/rules.yaml. This script keeps what they do not cover:
#
#   1. The dashboard's Current leases table (panel 12): its Infinity datasource, the relative
#      /leases url, the status colour mapping and the layout.
#   2. Registration: the pg-gwm-* entries of registeredRuleUIDs in the router probe's run.go are
#      exactly the rule uids of rules.yaml, in order, and the Grafana delete file names exactly
#      those uids.
set -euo pipefail

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

if [ "$#" -ne 4 ]; then
  echo "usage: check-registration.sh <rules.yaml> <alerts-delete.yaml> <dashboard.json> <probe run.go>" >&2
  exit 2
fi
rules="$1"
deletes="$2"
dashboard="$3"
run_go="$4"

# --- part 1: the Current leases table ----------------------------------------------------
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

# --- part 2: registration with the router probe and the delete file --------------------

from_file="$(alert-rule-uids "$rules" | paste -sd, -)"
# Only the registeredRuleUIDs block counts: run.go names pg-gwm-reaper-stale again in other lists.
from_probe="$(sed -n '/^var registeredRuleUIDs = /,/^}/p' "$run_go" | grep -oE '"pg-gwm-[a-z-]+",' | tr -d '",' | paste -sd, -)"
[ "$from_file" = "$from_probe" ] ||
  fail "registeredRuleUIDs in run.go has [$from_probe], the rule file has [$from_file]"

from_deletes="$(alert-rule-uids --delete "$deletes" | sort | paste -sd, -)"
want_deletes="$(alert-rule-uids "$rules" | sort | paste -sd, -)"
[ "$from_deletes" = "$want_deletes" ] ||
  fail "the delete file names [$from_deletes], the rule file has [$want_deletes]"

echo "OK: dashboard table and registration pass"
