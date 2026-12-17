#!/usr/bin/env bats
# bats file_tags=type:integration
# Pins the agent contract for alert-derived beads (AV-1 to AV-6): an agent records a checkable
# `alert_close_verdict` before it closes an alert-derived bead, and never treats "the alert is
# inactive now" as a verdict. The prose is the only thing telling an agent how to satisfy the
# bd wrapper's close guard, so each literal the contract depends on is required here, and a
# mutated copy of the tree with one pinned line removed or reordered MUST fail the same check.
#
# Environment (set by the flake check, or by hand for a local run):
#   AVP_MARKETPLACE  path to a claude-marketplace tree holding pb/ and beads-lifecycle/

REF=beads-lifecycle/skills/beads-lifecycle/references/alert-close-verdict.md
SKILL=beads-lifecycle/skills/beads-lifecycle/SKILL.md
PROBES=beads-lifecycle/skills/beads-lifecycle/references/premise-freshness-probes.md
MOOT=pb/skills/drain-stuck/references/close-as-moot.md
UNBLOCK=pb/commands/unblock-human-beads.md
ONE=pb/skills/drain-one/SKILL.md
STUCK=pb/skills/drain-stuck/SKILL.md

setup() {
  : "${AVP_MARKETPLACE:?}"
  work="$(mktemp -d)"
  cp -R "$AVP_MARKETPLACE" "$work/mp"
  chmod -R u+w "$work"
}

teardown() {
  rm -rf "$work"
}

# first_line FILE PATTERN [FROM TO]: number of the first line in FILE (restricted to lines
# FROM..TO when given) containing the fixed string PATTERN; empty when there is none.
first_line() {
  awk -v pat="$2" -v from="${3:-1}" -v to="${4:-1000000000}" '
    NR >= from && NR <= to && index($0, pat) { print NR; exit }
  ' "$1"
}

# verdict_before_close FILE [FROM TO]: the first `alert_close_verdict` line exists and comes
# before the first `bd close` line.
verdict_before_close() {
  local v c
  v="$(first_line "$1" 'alert_close_verdict' "${2:-1}" "${3:-1000000000}")"
  c="$(first_line "$1" 'bd close' "${2:-1}" "${3:-1000000000}")"
  [ -n "$v" ] && [ -n "$c" ] && [ "$v" -lt "$c" ]
}

# check ROOT: every pinned literal and ordering rule holds in the tree at ROOT. Prints the
# first failing rule and returns non-zero, so the mutants prove each rule bites.
check() {
  local r="$1" a v n range from to
  [ -f "$r/$REF" ] || { echo "missing $REF"; return 1; }
  for n in 1 2 3 4 5 6; do
    grep -qF "AV-$n" "$r/$REF" || { echo "$REF lacks AV-$n"; return 1; }
  done
  grep -qF 'Alert-Derived Bead Close Verdict (AV-1 to AV-6)' "$r/$SKILL" || { echo "SKILL heading"; return 1; }
  grep -qF 'references/alert-close-verdict.md' "$r/$SKILL" || { echo "SKILL reference path"; return 1; }
  for a in "$ONE" "$STUCK"; do
    grep -qF 'AV-2' "$r/$a" || { echo "$a lacks AV-2"; return 1; }
    grep -qF 'is not a freshness probe' "$r/$a" || { echo "$a lacks the freshness-probe rule"; return 1; }
  done
  grep -qE '^\| \*\*`alert-active\?`\*\* ' "$r/$PROBES" || { echo "F-3 alert-active? row"; return 1; }
  v="$r/$MOOT"
  verdict_before_close "$v" || { echo "$MOOT: verdict step not before bd close"; return 1; }
  range="$(awk -v pat='**CLOSE-AS-MOOT** —' 'index($0, pat) { f = NR } index($0, "**CLOSE-WITH-ABSORPTION-TRACE** —") { t = NR } END { if (f && t && f < t) print f, t - 1 }' "$r/$UNBLOCK")"
  [ -n "$range" ] || { echo "$UNBLOCK: CLOSE-AS-MOOT section not found"; return 1; }
  from="${range% *}"
  to="${range#* }"
  verdict_before_close "$r/$UNBLOCK" "$from" "$to" || { echo "$UNBLOCK: verdict step not before bd close"; return 1; }
}

# Literal replace of the first occurrence of $2 by $3 in file $1; fails when $2 is absent so a
# stale mutant cannot silently become a no-op.
mutate() {
  awk -v pat="$2" -v rep="$3" '
    !done && (i = index($0, pat)) {
      $0 = substr($0, 1, i - 1) rep substr($0, i + length(pat)); done = 1
    }
    { print }
    END { exit done ? 0 : 3 }
  ' "$1" >"$1.new"
  mv "$1.new" "$1"
}

@test "the committed prose satisfies every pinned rule" {
  run check "$work/mp"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "the reference carries the verdict vocabulary the guard checks" {
  for v in fixed alert-tuned superseded quiet-window remediated by-design-ruled; do
    grep -qF "\`$v\`" "$work/mp/$REF"
  done
  for k in alert_close_ref alert_quiet_since research_hold_until 'TRIAGE-RESEARCH' alert_owner_rule_uids; do
    grep -qF "$k" "$work/mp/$REF"
  done
}

@test "mutant: a missing reference file fails" {
  rm "$work/mp/$REF"
  run check "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: dropping each AV rule from the reference fails" {
  for n in 1 2 3 4 5 6; do
    cp -R "$work/mp" "$work/m$n"
    # Remove EVERY occurrence of the rule id, not just the first.
    sd "AV-$n" "AV_$n" "$work/m$n/$REF"
    run check "$work/m$n"
    [ "$status" -ne 0 ]
  done
}

@test "mutant: dropping the SKILL heading or the reference path fails" {
  cp -R "$work/mp" "$work/m1"
  mutate "$work/m1/$SKILL" 'Alert-Derived Bead Close Verdict (AV-1 to AV-6)' 'Alert Close Verdict'
  run check "$work/m1"
  [ "$status" -ne 0 ]
  cp -R "$work/mp" "$work/m2"
  sd 'references/alert-close-verdict.md' 'references/other.md' "$work/m2/$SKILL"
  run check "$work/m2"
  [ "$status" -ne 0 ]
}

@test "mutant: drain-one and drain-stuck each need AV-2 and the freshness-probe rule" {
  for f in "$ONE" "$STUCK"; do
    cp -R "$work/mp" "$work/a"
    sd 'AV-2' 'AV_2' "$work/a/$f"
    run check "$work/a"
    [ "$status" -ne 0 ]
    rm -rf "$work/a"
    cp -R "$work/mp" "$work/b"
    sd 'is not a freshness probe' 'is a freshness probe' "$work/b/$f"
    run check "$work/b"
    [ "$status" -ne 0 ]
    rm -rf "$work/b"
  done
}

@test "mutant: dropping the F-3 alert-active? row fails" {
  mutate "$work/mp/$PROBES" '**`alert-active?`**' '**`alert-gone?`**'
  run check "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: close-as-moot with the verdict removed, or after bd close, fails" {
  cp -R "$work/mp" "$work/r"
  sd 'alert_close_verdict' 'alert_verdict_x' "$work/r/$MOOT"
  run check "$work/r"
  [ "$status" -ne 0 ]
  # Reorder: a `bd close` line ahead of the first verdict line.
  { printf 'bd close <id>\n'; cat "$work/mp/$MOOT"; } >"$work/mp/$MOOT.new"
  mv "$work/mp/$MOOT.new" "$work/mp/$MOOT"
  run check "$work/mp"
  [ "$status" -ne 0 ]
}

@test "mutant: unblock-human-beads CLOSE-AS-MOOT with the verdict removed, or after bd close, fails" {
  cp -R "$work/mp" "$work/r"
  f="$work/r/$UNBLOCK"
  from="$(first_line "$f" '**CLOSE-AS-MOOT** —')"
  to="$(first_line "$f" '**CLOSE-WITH-ABSORPTION-TRACE** —')"
  # Remove the verdict only inside the section.
  awk -v from="$from" -v to="$to" '
    NR >= from && NR < to { gsub(/alert_close_verdict/, "alert_verdict_x") }
    { print }
  ' "$f" >"$f.new"
  mv "$f.new" "$f"
  run check "$work/r"
  [ "$status" -ne 0 ]
  # Reorder: insert a `bd close` line directly after the section bullet.
  cp -R "$work/mp" "$work/s"
  f="$work/s/$UNBLOCK"
  awk -v from="$from" '{ print } NR == from { print "    bd close <id>" }' "$f" >"$f.new"
  mv "$f.new" "$f"
  run check "$work/s"
  [ "$status" -ne 0 ]
}
