#!/usr/bin/env bash
# Static rules for the Hermes cron scripts and the reconcile step. Prints one line per violation
# and exits 1 when there is any; run by test-hermes-cron-scripts over the built scripts and, as a
# negative control, over fixtures that each break one rule.
#
#   cron_static_check.sh FILE...
#
# Rules (comment lines are ignored):
#   - no `bd ready` (it changes state: it un-defers beads)
#   - every pg-desk call carries --json (without it pg-desk opens a browser)
#   - no --no-agent and no `hermes -z` (a --no-agent job can never wake the model; -z is yolo)
#   - host-activity is never called by a bare name (it is not on PATH): only by the absolute path
#     option, so the literal word does not appear on a command line
#   - nothing writes jobs.json (the reconcile step reads it; the hermes cron CLI writes it)
set -uo pipefail
bad=0
violation() {
  echo "$1:$2: $3" >&2
  bad=1
}
for f in "$@"; do
  n=0
  while IFS= read -r line || [ -n "$line" ]; do
    n=$((n + 1))
    trimmed="${line#"${line%%[![:space:]]*}"}"
    case "$trimmed" in
    '' | '#'*) continue ;;
    esac
    if grep -qE '(^|[^[:alnum:]_-])bd([[:space:]]+(-C[[:space:]]+[^[:space:]]+|--[a-z-]+))*[[:space:]]+ready([^[:alnum:]_-]|$)' <<<"$line"; then
      violation "$f" "$n" "bd ready changes state"
    fi
    if grep -q 'pg-desk' <<<"$line" && ! grep -q -- '--json' <<<"$line"; then
      violation "$f" "$n" "pg-desk without --json opens a browser"
    fi
    if grep -qE -- '--no-agent' <<<"$line"; then violation "$f" "$n" "--no-agent job"; fi
    if grep -qE 'hermes[[:space:]]+(-[a-z]+[[:space:]]+)*-z([[:space:]]|$)' <<<"$line"; then violation "$f" "$n" "hermes -z"; fi
    if grep -qE '(^|[^[:alnum:]_/.$"-])host-activity([^[:alnum:]_-]|$)' <<<"$line"; then
      violation "$f" "$n" "host-activity called by a bare name"
    fi
    if grep -qE '(>|>>|\btee\b|\bmv\b|\bcp\b|sed -i|\bsd\b)[^|&]*jobs(_|\.)json' <<<"$line"; then
      violation "$f" "$n" "writes jobs.json"
    fi
  done <"$f"
done
exit "$bad"
