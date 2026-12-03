#!/usr/bin/env bash
# check-drain-context-budget.sh: byte budget of the files a drain session loads.
#
# Reads scripts/drain-context-budget.table (path | ceiling | min | target | reason |
# purpose, one row per line, `#` comments) and fails when
#   - the table has fewer than 7 rows,
#   - a listed file is missing or smaller than its min bytes (a mis-scoped scan or a
#     truncated file),
#   - a file is larger than its ceiling (the message names the row and the edit to make),
#   - a row whose ceiling exceeds its target has an empty reason,
#   - a row is malformed.
# It prints the sum of the loaded set for information only: there is no summed row.
#
# Arguments (the hook's changed paths) are accepted and ignored: the whole table is
# checked, which costs a few stat calls. Overrides: DCB_ROOT (default: repository root of
# this script) and DCB_TABLE (default: the committed table).
set -euo pipefail

root="${DCB_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
table="${DCB_TABLE:-$(dirname "${BASH_SOURCE[0]}")/drain-context-budget.table}"
[ -r "$table" ] || {
  echo "check-drain-context-budget: cannot read the table $table" >&2
  exit 2
}

trim() {
  local s="$1"
  s="${s#"${s%%[![:space:]]*}"}"
  printf '%s' "${s%"${s##*[![:space:]]}"}"
}

rows=0
sum=0
fail=0
while IFS= read -r raw || [ -n "$raw" ]; do
  case "$raw" in '' | '#'*) continue ;; esac
  IFS='|' read -r path ceiling min target reason purpose <<<"$raw"
  path="$(trim "$path")"
  ceiling="$(trim "$ceiling")"
  min="$(trim "$min")"
  target="$(trim "$target")"
  reason="$(trim "${reason:-}")"
  purpose="$(trim "${purpose:-}")"
  rows=$((rows + 1))
  if ! [[ $ceiling =~ ^[0-9]+$ && $min =~ ^[0-9]+$ && $target =~ ^[0-9]+$ ]] || [ -z "$path" ] || [ -z "$purpose" ]; then
    echo "FAIL: malformed row (path | ceiling | min | target | reason | purpose): $raw" >&2
    fail=1
    continue
  fi
  if [ "$ceiling" -gt "$target" ] && [ -z "$reason" ]; then
    echo "FAIL: $path: the ceiling $ceiling exceeds the target $target with an empty reason; write '<old> to <new>: <why>' in the row" >&2
    fail=1
  fi
  f="$root/$path"
  if [ ! -f "$f" ]; then
    echo "FAIL: $path: listed in the budget table but missing" >&2
    fail=1
    continue
  fi
  size="$(wc -c <"$f" | tr -d '[:space:]')"
  sum=$((sum + size))
  if [ "$size" -lt "$min" ]; then
    echo "FAIL: $path: $size bytes is under its minimum $min (truncated, or the wrong file)" >&2
    fail=1
  fi
  if [ "$size" -gt "$ceiling" ]; then
    echo "FAIL: $path: $size bytes exceeds its ceiling $ceiling by $((size - ceiling)). Shrink it, or raise the ceiling in its row of scripts/drain-context-budget.table to at least $size with a non-empty reason ('$ceiling to $size: <why>')." >&2
    fail=1
  fi
done <"$table"

if [ "$rows" -lt 7 ]; then
  echo "FAIL: the budget table has $rows rows; at least 7 are required" >&2
  fail=1
fi
[ "$fail" = 0 ] || exit 1
echo "ok: $rows files within budget; loaded set $sum bytes (information only)"
