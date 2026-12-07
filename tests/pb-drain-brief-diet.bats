#!/usr/bin/env bats
# bats file_tags=type:unit
# Conformance for ADR 0132: the drain subagents carry their standing constraints and report block in
# their agent definitions, the drain-one briefs are pointers with one fixed version sentence, and the
# moved text has left delegate.md's UNCURATED PATH. Assertions are on rule WORDING; each runs once on
# the real tree and once on a named mutated copy that must fail.
#
# Environment:
#   PBD_PB_DIR  path to the pb plugin root (holds agents/ and skills/); set by the flake check, and
#               defaults to the plugin in this checkout when unset (the commit-time bats hook)
#   PBD_BRIEF_VERSION_GO  path to the Go file holding the BriefVersion constant of `pb drain brief`
#               (the fifth source of the version token); same defaulting

setup() {
  PBD_PB_DIR="${PBD_PB_DIR:-$BATS_TEST_DIRNAME/../claude-marketplace/pb}"
  [ -d "$PBD_PB_DIR" ] || {
    echo "PBD_PB_DIR does not exist: $PBD_PB_DIR" >&2
    return 1
  }
  PBD_BRIEF_VERSION_GO="${PBD_BRIEF_VERSION_GO:-$BATS_TEST_DIRNAME/../packages/pb/internal/drain/brief.go}"
  [ -f "$PBD_BRIEF_VERSION_GO" ] || {
    echo "PBD_BRIEF_VERSION_GO does not exist: $PBD_BRIEF_VERSION_GO" >&2
    return 1
  }
  work="$BATS_TEST_TMPDIR/pb"
  cp -R "$PBD_PB_DIR" "$work"
  chmod -R u+w "$work"
  # A private copy of the Go constant file, so a mutant never touches the source tree.
  brief_go="$BATS_TEST_TMPDIR/brief.go"
  cp "$PBD_BRIEF_VERSION_GO" "$brief_go"
  chmod u+w "$brief_go"
}

IMPL=agents/drain-implementer.md
LANDER=agents/drain-lander.md
DELEGATE=skills/drain-one/references/delegate.md
LAND=skills/drain-one/references/land.md
FIXED='Standing constraints version drain-sc-v'

# section FILE HEADING: the lines under `## HEADING`, up to the next `## ` heading.
section() {
  awk -v h="## $2" '/^## /{ins = ($0 == h); next} ins' "$1"
}

# has_all TEXT ANCHOR...: every ANCHOR occurs in TEXT (fixed strings); names the first missing one.
has_all() {
  local text="$1" a
  shift
  for a in "$@"; do
    printf '%s\n' "$text" | grep -qF -- "$a" || {
      echo "missing: $a"
      return 1
    }
  done
}

# strip FILE PAT: remove every occurrence of fixed string PAT; fails when PAT is absent.
strip() {
  awk -v pat="$2" '
    { while ((i = index($0, pat)) > 0) { $0 = substr($0, 1, i - 1) substr($0, i + length(pat)); n++ } print }
    END { exit n ? 0 : 3 }' "$1" >"$1.new" && mv "$1.new" "$1"
}

# drop_lines FILE PAT: delete every line containing fixed string PAT; fails when none matched.
drop_lines() {
  awk -v pat="$2" 'index($0, pat) { n++; next } { print } END { exit n ? 0 : 3 }' "$1" >"$1.new" &&
    mv "$1.new" "$1"
}

# replace FILE PAT REP: replace the first occurrence of fixed string PAT by REP; fails when absent.
replace() {
  awk -v pat="$2" -v rep="$3" '
    !done && (i = index($0, pat)) { $0 = substr($0, 1, i - 1) rep substr($0, i + length(pat)); done = 1 }
    { print }
    END { exit done ? 0 : 3 }' "$1" >"$1.new" && mv "$1.new" "$1"
}

# insert_after FILE PAT TEXT: insert TEXT as a new line after the first line containing PAT.
insert_after() {
  awk -v pat="$2" -v txt="$3" '{ print } !done && index($0, pat) { print txt; done = 1 } END { exit done ? 0 : 3 }' \
    "$1" >"$1.new" && mv "$1.new" "$1"
}

check_impl_constraints() {
  has_all "$(section "$1/$IMPL" 'Standing constraints')" \
    'bgwait NAME --timeout 540' 'timeout: 600000' 'CLAUDE_CODE_TMPDIR' 'GOFLAGS=-modcacherw' \
    'a Go cache under `$CLAUDE_CODE_TMPDIR`' 'agent rule L-5' \
    'pg-go-mutate' 'bd claim' 'bd close' 'bd create' 'bd dep' 'pb gate create' '--all-files' \
    'until grep -q' 'no exceptions' 'persistent' 'NOT release the bead' 'NOT clean up its own' \
    'heredoc inside a `bgrun` payload' 'do NOT also run'
}

check_impl_report() {
  has_all "$(section "$1/$IMPL" 'Report block')" \
    'STATUS:' 'COMMIT:' 'GATES:' 'PENDING:' 'POST-DEPLOY CHECKS:' 'STUCK:' 'NEEDS:'
}

check_lander() {
  has_all "$(section "$1/$LANDER" 'Standing constraints')" \
    'rev-parse --abbrev-ref HEAD' 'stopped:wrong-branch' 'integrate-branch:integrate-branch' \
    'land-workforest' 'stopped:precommit-branch-diff-failed' 'stopped:eval-failed' '--ff-only' \
    'bgwait NAME --timeout 540' 'until grep -q' \
    'a Go cache under `$CLAUDE_CODE_TMPDIR`' 'agent rule L-5' || return 1
  has_all "$(section "$1/$LANDER" 'Report block')" \
    'OUTCOME:' 'SHA:' 'FAILURE:' 'ANOMALY:' 'STOPPED-OP:'
}

check_version() {
  local root="$1" toks tok f
  toks="$( (
    cd "$root" && grep -ohE 'drain-sc-v[0-9]+' "$IMPL" "$LANDER"
    grep -ohE 'BriefVersion = "drain-sc-v[0-9]+"' "${BRIEF_GO:-$brief_go}" | grep -oE 'drain-sc-v[0-9]+'
  ) | sort -u)"
  [ -n "$(grep -E 'BriefVersion = "drain-sc-v[0-9]+"' "${BRIEF_GO:-$brief_go}")" ] || {
    echo "no BriefVersion constant in the Go source"
    return 1
  }
  [ "$(printf '%s\n' "$toks" | grep -c .)" -eq 1 ] || {
    echo "version tokens disagree: $toks"
    return 1
  }
  tok="$toks"
  for f in "$IMPL" "$LANDER"; do
    grep -qx "Standing constraints version: $tok" "$root/$f" || {
      echo "$f lacks the version line"
      return 1
    }
  done
  # The fixed agent-pointer sentence is printed by `pb drain brief` (the Go source is the one copy),
  # so the two references name the verb instead of carrying the sentence.
  has_all "$(cat "$root/$DELEGATE")" 'pb drain brief --role implementer' || return 1
  has_all "$(cat "$root/$LAND")" 'pb drain brief --role lander' || return 1
  for f in "$DELEGATE" "$LAND"; do
    if grep -qF -- "$FIXED" "$root/$f"; then
      echo "$f: carries a copy of the fixed sentence"
      return 1
    fi
  done
  has_all "$(cat "${BRIEF_GO:-$brief_go}")" 'lacks the line "Standing constraints version: %[1]s"' \
    'first and follow its Standing constraints and Report block' \
    'if that Read fails, report stuck and change nothing.' || {
    echo "the Go sentence is incomplete"
    return 1
  }
}

# The UNCURATED span of delegate.md, with the fixed-sentence line removed.
uncurated_span() {
  awk -v fixed="$FIXED" '
    index($0, "**UNCURATED PATH.**") { ins = 1 }
    ins && !index($0, fixed) { print }
    ins && index($0, "Re-dispatch with guidance") { exit }' "$1/$DELEGATE"
}

# The shared statuses section and pg-gwm note: from their heading up to the UNCURATED PATH.
shared_section() {
  awk '
    index($0, "**Report statuses (both paths).**") { ins = 1 }
    index($0, "**UNCURATED PATH.**") { exit }
    ins' "$1/$DELEGATE"
}

check_moved() {
  local span shared a
  span="$(uncurated_span "$1")"
  [ -n "$span" ] || {
    echo "no UNCURATED span"
    return 1
  }
  for a in 'GOFLAGS=-modcacherw' 'until grep -q' 'bgwait NAME --timeout 540'; do
    if printf '%s\n' "$span" | grep -qF -- "$a"; then
      echo "UNCURATED span still carries: $a"
      return 1
    fi
  done
  shared="$(shared_section "$1")"
  has_all "$shared" '**Report statuses (both paths).**' 'If it cannot name them, it is NOT this status' \
    '**pg-gwm worktree (both paths' || return 1
  for a in 'Which agent receives a drain dispatch' 'Re-dispatch with guidance'; do
    if printf '%s\n' "$shared" | grep -qF -- "$a"; then
      echo "shared section carries: $a"
      return 1
    fi
  done
}

@test "implementer standing constraints carry the moved rules" {
  run check_impl_constraints "$work"
  [ "$status" -eq 0 ] || echo "$output" >&2
  [ "$status" -eq 0 ]
  drop_lines "$work/$IMPL" 'bgwait NAME --timeout 540'
  run check_impl_constraints "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: bgwait NAME --timeout 540" ]
}

@test "implementer verb list still bans releasing the bead and cleaning up" {
  sed -i.bak 's/NOT release the bead/NOT touch the bead/' "$work/$IMPL"
  run check_impl_constraints "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: NOT release the bead" ]
}

@test "implementer report block names its fields" {
  run check_impl_report "$work"
  [ "$status" -eq 0 ] || echo "$output" >&2
  [ "$status" -eq 0 ]
  strip "$work/$IMPL" 'STUCK:'
  run check_impl_report "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: STUCK:" ]
}

@test "lander standing constraints and report block" {
  run check_lander "$work"
  [ "$status" -eq 0 ] || echo "$output" >&2
  [ "$status" -eq 0 ]
  strip "$work/$LANDER" 'stopped:wrong-branch'
  run check_lander "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: stopped:wrong-branch" ]
}

@test "version token agrees across both agents and both briefs" {
  run check_version "$work"
  [ "$status" -eq 0 ] || echo "$output" >&2
  [ "$status" -eq 0 ]
}

@test "version mutant: bumping the version only in the lander definition is caught" {
  replace "$work/$LANDER" 'Standing constraints version: drain-sc-v2' 'Standing constraints version: drain-sc-v3'
  run check_version "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"disagree"* ]]
}

@test "version mutant: changing only the Go BriefVersion constant is caught" {
  replace "$brief_go" 'BriefVersion = "drain-sc-v2"' 'BriefVersion = "drain-sc-v9"'
  run check_version "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"disagree"* ]]
}

@test "version mutant: removing the Go BriefVersion constant is caught" {
  replace "$brief_go" 'BriefVersion = ' 'BriefVer = '
  run check_version "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"no BriefVersion constant"* ]]
}

@test "version mutant: deleting the Read clause from the Go sentence is caught" {
  strip "$brief_go" 'if that Read fails, report stuck and change nothing.'
  run check_version "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"missing: if that Read fails"* ]]
}

@test "version mutant: dropping the brief verb from delegate.md is caught" {
  strip "$work/$DELEGATE" 'pb drain brief --role implementer'
  run check_version "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: pb drain brief --role implementer" ]
}

@test "version mutant: a pasted copy of the fixed sentence in land.md is caught" {
  insert_after "$work/$LAND" '# drain-one reference: LAND' 'Standing constraints version drain-sc-v2: stale copy'
  run check_version "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"carries a copy of the fixed sentence"* ]]
}

@test "moved rules left the UNCURATED span; the shared statuses section stands outside it" {
  run check_moved "$work"
  [ "$status" -eq 0 ] || echo "$output" >&2
  [ "$status" -eq 0 ]
}

@test "moved mutant: the Monitor block pasted back into the span is caught" {
  insert_after "$work/$DELEGATE" '**UNCURATED PATH.**' \
    "     Monitor({ command: \"until grep -q '^DONE' /tmp/hooks.log; do sleep 2; done\" })"
  run check_moved "$work"
  [ "$status" -ne 0 ]
  [[ "$output" == *"until grep -q"* ]]
}

@test "moved mutant: deleting the cannot-name-them clause from the shared section is caught" {
  strip "$work/$DELEGATE" 'If it cannot name them, it is NOT this status'
  run check_moved "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: If it cannot name them, it is NOT this status" ]
}

@test "moved mutant: the dispatch-rule heading inside the shared section is caught" {
  insert_after "$work/$DELEGATE" '**Report statuses (both paths).**' '   per "Which agent receives a drain dispatch"'
  run check_moved "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "shared section carries: Which agent receives a drain dispatch" ]
}

@test "agent files carry no bead id" {
  run grep -Ew '(tc|pg2)-[a-z0-9]{3,}' "$work/$IMPL" "$work/$LANDER"
  [ "$status" -eq 1 ]
  fake="tc""-abcd1" # a bead-id-shaped token, built so this file carries no literal one
  printf 'see %s for history\n' "$fake" >>"$work/$LANDER"
  run grep -Ew '(tc|pg2)-[a-z0-9]{3,}' "$work/$IMPL" "$work/$LANDER"
  [ "$status" -eq 0 ]
  [[ "$output" == *"$fake"* ]]
}

# check_split ROOT: the once-per-session core files stay small, and each moved section is reachable by
# an explicit Read instruction from the core file that owns its trigger.
check_split() {
  local d="$1/skills/drain-one/references" size
  size=$(($(wc -c <"$d/rules.md") + $(wc -c <"$d/delegate.md")))
  [ "$size" -le 8000 ] || {
    echo "core rules.md + delegate.md too large: $size"
    return 1
  }
  has_all "$(cat "$d/delegate.md")" 'references/delegate-curated.md' 'Stall-phrase check' \
    '**Report statuses (both paths).**' || return 1
  has_all "$(cat "$d/rules.md")" 'references/hazards.md' 'references/finish.md' 'Which agent receives a drain dispatch' || return 1
  has_all "$(cat "$d/land.md")" 'references/land-pinned.md' 'OBSERVED' || return 1
  has_all "$(cat "$d/delegate-curated.md")" '**CURATED PATH.**' '**STAMP REFUSAL' 'pb drain reclaim' || return 1
  has_all "$(cat "$d/land-pinned.md")" 'Self-pinned recovery' 'PINNED' || return 1
  has_all "$(cat "$d/hazards.md")" 'is ADVISORY for drain and pool claims' 'OVERSIZE' 'MUST NOT halt the land' || return 1
  has_all "$(cat "$d/finish.md")" '--force-unlanded-branch-removal' 'Landing locally leaves commits unpushed' || return 1
  has_all "$(cat "$d/rules-more.md")" 'references/hazards.md' 'references/finish.md' || return 1
}

@test "core files stay small and each moved section is reachable by a Read instruction" {
  run check_split "$work"
  [ "$status" -eq 0 ] || echo "$output" >&2
  [ "$status" -eq 0 ]
}

@test "split mutant: dropping the curated-file Read pointer from delegate.md is caught" {
  strip "$work/$DELEGATE" 'references/delegate-curated.md'
  run check_split "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: references/delegate-curated.md" ]
}

@test "split mutant: dropping the pinned-file Read pointer from land.md is caught" {
  strip "$work/$LAND" 'references/land-pinned.md'
  run check_split "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: references/land-pinned.md" ]
}

@test "split mutant: dropping the hazards Read pointer from rules.md is caught" {
  strip "$work/skills/drain-one/references/rules.md" 'references/hazards.md'
  run check_split "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: references/hazards.md" ]
}

@test "split mutant: dropping the lease-advisory phrase from hazards.md is caught" {
  strip "$work/skills/drain-one/references/hazards.md" 'is ADVISORY for drain and pool claims'
  run check_split "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: is ADVISORY for drain and pool claims" ]
}

@test "split mutant: dropping the unpushed-commits rule from finish.md is caught" {
  strip "$work/skills/drain-one/references/finish.md" 'Landing locally leaves commits unpushed'
  run check_split "$work"
  [ "$status" -ne 0 ]
  [ "$output" = "missing: Landing locally leaves commits unpushed" ]
}

@test "the topic-map stub carries none of the moved rules' pinned phrases" {
  stub="$work/skills/drain-one/references/rules-more.md"
  run grep -F -e 'is ADVISORY for drain and pool claims' -e 'NEEDS: SCOPE:' -e 'MAY enable `bd reclaim`' "$stub"
  [ "$status" -eq 1 ]
}
