#!/usr/bin/env bats
# bats file_tags=type:unit
# Pinned phrases with since-phase and until-phase flags (tests/drain-context-pins.table).
# Each active row is checked on the real tree and on a named mutant (the phrase removed)
# that MUST fail. A row for a file that does not exist yet is inert until its phase.
#
# DCP_REPO (set by the nix check) is a tree holding claude-marketplace/.

setup() {
  REPO="${DCP_REPO:-$BATS_TEST_DIRNAME/..}"
  TABLE="${DCP_TABLE:-$BATS_TEST_DIRNAME/drain-context-pins.table}"
}

rows() { grep -v '^#' "$TABLE" | grep -v '^$'; }
trim() { local s="$1"; s="${s#"${s%%[![:space:]]*}"}"; printf '%s' "${s%"${s##*[![:space:]]}"}"; }

@test "the table is well formed and has rows" {
  [ "$(rows | wc -l)" -ge 20 ]
  while IFS='|' read -r since until file phrase; do
    [[ "$(trim "$since")" =~ ^P[0-9][ab]?$ ]]
    [[ "$(trim "$until")" =~ ^(-|P[0-9][ab]?)$ ]]
    [ -n "$(trim "$file")" ]
    [ -n "$(trim "$phrase")" ]
  done < <(rows)
}

@test "every active row holds on the real tree; an absent file is inert only after P1" {
  active=0
  while IFS='|' read -r since until file phrase; do
    since="$(trim "$since")"
    file="$(trim "$file")"
    phrase="$(trim "$phrase")"
    f="$REPO/claude-marketplace/$file"
    if [ ! -f "$f" ]; then
      [ "$since" != "P1" ] || { echo "P1 row for a missing file: $file" >&2; return 1; }
      echo "inert since-phase=$since $file" >&3
      continue
    fi
    grep -qF -- "$phrase" "$f" || { echo "pin lost: $file: $phrase" >&2; return 1; }
    active=$((active + 1))
  done < <(rows)
  [ "$active" -ge 20 ]
}

@test "every active row fails on its mutant (the phrase removed from a copy)" {
  while IFS='|' read -r since until file phrase; do
    file="$(trim "$file")"
    phrase="$(trim "$phrase")"
    f="$REPO/claude-marketplace/$file"
    [ -f "$f" ] || continue
    m="$BATS_TEST_TMPDIR/mutant.md"
    # remove every occurrence of the phrase from a copy
    awk -v p="$phrase" '{ while ((i = index($0, p)) > 0) $0 = substr($0, 1, i - 1) substr($0, i + length(p)); print }' "$f" >"$m"
    if grep -qF -- "$phrase" "$m"; then
      echo "mutant still holds the phrase: $file: $phrase" >&2
      return 1
    fi
  done < <(rows)
}

@test "the NEEDS: SCOPE: row targets hazards.md since P5 and no row still targets rules-more.md for it" {
  run grep -E '^P1 \| P5 \| pb/skills/drain-one/references/rules-more.md \| NEEDS: SCOPE:' "$TABLE"
  [ "$status" -eq 1 ]
  run grep -E '^P5 \| - \| pb/skills/drain-one/references/hazards.md \| NEEDS: SCOPE:' "$TABLE"
  [ "$status" -eq 0 ]
}
