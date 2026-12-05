#!/usr/bin/env bash
# The cron reconcile step against the REAL `hermes cron` CLI and a throwaway HERMES_HOME.
#
#   cron_reconcile_test.sh <hermes> <reconcile script> <spec A> <spec B> <spec C> <spec full> <names A...>
#
# spec A declares jobs `alpha` (with a script, enabled) and `beta` (disabled); spec B changes
# alpha's schedule and prompt; spec C drops beta. `own-job` is created through the CLI the way
# Hermes's own cronjob tool does and must survive everything. spec full is the module's default
# declaration (the built-in jobs), reconciled twice.
set -euo pipefail
hermes="$1" reconcile="$2" specA="$3" specB="$4" specC="$5" specFull="$6"
fail() {
  echo "FAIL: $*" >&2
  exit 1
}

export HERMES_HOME="$PWD/hermes-home"
export HERMES_BIN="$hermes"
export HERMES_CRON_STATE="$PWD/state/cron-managed"
mkdir -p "$HERMES_HOME"
jobs="$HERMES_HOME/cron/jobs.json"
names() { jq -r '[.jobs[].name] | sort | join(",")' "$jobs"; }
field() { jq -r --arg n "$1" --arg f "$2" '.jobs[] | select(.name == $n) | .[$f]' "$jobs"; }
run() {
  HERMES_CRON_SPEC="$1" bash "$reconcile" 2>"$PWD/stderr.log" || fail "reconcile exited non-zero"
  [ ! -s "$PWD/stderr.log" ] || {
    cat "$PWD/stderr.log" >&2
    fail "reconcile reported a problem"
  }
}

echo "--- first activation creates the declared jobs"
run "$specA"
[ "$(names)" = alpha,beta ] || fail "jobs after the first run: $(names)"
[ "$(field alpha enabled)" = true ] || fail "alpha is not enabled"
[ "$(field beta enabled)" = false ] || fail "beta (enabled = false) is not paused"
[ "$(field alpha schedule_display)" = "every 15m" ] || fail "alpha schedule: $(field alpha schedule_display)"
[ "$(field alpha script)" = alpha.sh ] || fail "alpha script: $(field alpha script)"
[ "$(field alpha deliver)" = local ] || fail "alpha deliver: $(field alpha deliver)"
[ "$(field alpha no_agent)" = false ] || fail "alpha is a --no-agent job"
[ -f "$HERMES_HOME/scripts/alpha.sh" ] && [ ! -L "$HERMES_HOME/scripts/alpha.sh" ] || fail "alpha.sh is not a regular copy"
grep -q 'wakeAgent' "$HERMES_HOME/scripts/alpha.sh" || fail "the copied script is not the declared one"

echo "--- a job Hermes creates itself"
"$hermes" cron create --name own-job 'every 2h' 'a task of my own' >/dev/null 2>&1
[ "$(field own-job prompt)" = "a task of my own" ] || fail "own-job was not created"

echo "--- a second activation changes nothing (byte-identical jobs.json)"
cp "$jobs" before.json
run "$specA"
cmp -s before.json "$jobs" || {
  diff before.json "$jobs" >&2 || true
  fail "a second activation changed jobs.json"
}

echo "--- a changed declaration edits that job only"
id_before="$(field alpha id)"
run "$specB"
[ "$(field alpha id)" = "$id_before" ] || fail "alpha was recreated instead of edited"
[ "$(field alpha schedule_display)" = "every 30m" ] || fail "alpha schedule not edited: $(field alpha schedule_display)"
[ "$(field alpha prompt)" = "second prompt" ] || fail "alpha prompt not edited"
[ "$(field own-job schedule_display)" = "every 120m" ] || fail "own-job was edited"
[ "$(field own-job prompt)" = "a task of my own" ] || fail "own-job prompt was edited"
cp "$jobs" before.json
run "$specB"
cmp -s before.json "$jobs" || fail "re-running the edited declaration changed jobs.json"

echo "--- an operator's manual pause survives an unchanged declaration"
"$hermes" cron pause "$(field alpha id)" >/dev/null 2>&1
run "$specB"
[ "$(field alpha enabled)" = false ] || fail "the reconcile step resumed a job it had no reason to touch"
"$hermes" cron resume "$(field alpha id)" >/dev/null 2>&1

echo "--- dropping a declaration removes only that job"
run "$specC"
[ "$(names)" = alpha,own-job ] || fail "jobs after dropping beta: $(names)"
[ "$(field own-job enabled)" = true ] || fail "own-job changed"

echo "--- the built-in declaration (every schedule and name the module renders is accepted)"
run "$specFull"
want="$(jq -r '[.[].name] + ["own-job"] | sort | join(",")' "$specFull")"
# alpha belonged to the previous spec: it is dropped now, own-job stays
[ "$(names)" = "$want" ] || fail "jobs after the full spec: $(names), want $want"
cp "$jobs" before.json
run "$specFull"
cmp -s before.json "$jobs" || fail "the full declaration is not idempotent"
for n in $(jq -r '.[] | select(.scriptName != null) | .scriptName' "$specFull"); do
  [ -f "$HERMES_HOME/scripts/$n" ] && [ ! -L "$HERMES_HOME/scripts/$n" ] || fail "script $n is not a regular copy"
done
[ "$(jq -r '[.jobs[] | select(.no_agent == true)] | length' "$jobs")" = 0 ] || fail "a job is --no-agent"
if [ -n "${CONTAINMENT_PY:-}" ]; then
  echo "--- the scheduler's own containment check accepts the copies and refuses a link into the store"
  # shellcheck disable=SC2046
  "$CONTAINMENT_PY" -I "$CONTAINMENT_TEST" $(jq -r '.[] | select(.scriptName != null) | .scriptName' "$specFull")
fi

echo "--- a missing job record is recreated; a vanished script copy is restored"
id="$(field usage-export id)"
"$hermes" cron remove "$id" >/dev/null 2>&1
rm "$HERMES_HOME/scripts/usage-export.sh"
run "$specFull"
[ -n "$(field usage-export id)" ] || fail "usage-export was not recreated"
[ -f "$HERMES_HOME/scripts/usage-export.sh" ] || fail "usage-export.sh was not restored"

echo "--- the script copies are only the declared ones (the fixture's own file survives)"
printf 'echo mine\n' >"$HERMES_HOME/scripts/own-script.sh"
echo '[]' >empty.json
run empty.json
[ -f "$HERMES_HOME/scripts/own-script.sh" ] || fail "an undeclared script was removed"
[ "$(names)" = own-job ] || fail "after an empty declaration the jobs are: $(names)"
[ ! -e "$HERMES_HOME/scripts/usage-export.sh" ] || fail "a dropped job's script copy stayed"
echo "reconcile ok"
