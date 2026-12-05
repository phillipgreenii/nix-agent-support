#!/usr/bin/env bash
# The built cron scripts against fixture command outputs.
#
#   cron_scripts_test.sh <dir holding the built scripts, named <job>.sh>
#
# The token export is checked here (the watch script has its own bats suite, cron_watch.bats). Its command is replaced by a fake, so nothing live
# is read: it runs the export, never wakes the model (the last line is exactly
# {"wakeAgent": false}) and fails when the export fails.
set -uo pipefail
scripts="${1:?dir of built scripts}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

FIX="$work/fix"
mkdir -p "$FIX/bin" "$FIX/state"

run() { # <job>: run a built script with the fixture environment; stdout in $work/out, status in $rc
  env FIX="$FIX" HERMES_HOME="$FIX/home" \
    HERMES_CHECK_STATE_DIR="$FIX/state" \
    HERMES_CHECK_USAGE_EXPORT="$FIX/bin/usage-export-fake" \
    bash "$scripts/$1.sh" >"$work/out" 2>"$work/err"
  rc=$?
}
last() { grep -v '^[[:space:]]*$' "$work/out" | tail -n 1; }

# --- usage export: runs the export, never wakes, fails when the export fails
printf '#!/bin/sh\necho ran >>"%s"\n' "$FIX/export.log" >"$FIX/bin/usage-export-fake"
chmod +x "$FIX/bin/usage-export-fake"
run usage-export
[ "$rc" = 0 ] || {
  cat "$work/err" >&2
  fail "usage export: exit $rc"
}
[ "$(last)" = '{"wakeAgent": false}' ] || {
  cat "$work/out" >&2
  fail "usage export: not quiet"
}
[ "$(wc -l <"$work/out")" = 1 ] || {
  cat "$work/out" >&2
  fail "usage export: printed more than the gate"
}
[ "$(cat "$FIX/export.log")" = ran ] || fail "the export command was not run"
printf '#!/bin/sh\nexit 4\n' >"$FIX/bin/usage-export-fake"
run usage-export
[ "$rc" = 4 ] || fail "a failing export exited $rc, not 4"
grep -q wakeAgent "$work/out" && fail "a failed export still printed a gate"

echo "cron scripts ok"
