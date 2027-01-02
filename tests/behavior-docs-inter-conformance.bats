#!/usr/bin/env bats
# bats file_tags=type:integration
# INTER-evaluator mechanical coverage (bead pg2-hvlyj.15, plan item 5.3).
# Drives resolve-imports.sh (on PATH as `resolve-imports`) over a shared owner
# set and per-seam-check-type implementer fixtures, asserting the classification
# (ok / stale-name WARN / divergence FAIL / external) and exit code. Fixtures
# are inline so the test is self-contained; corpus/inter/ carries the same fixtures
# as the durable, agent-facing artifact.

setup() {
  OWNER="$BATS_TEST_TMPDIR/owner"
  IMPL="$BATS_TEST_TMPDIR/impl"
  mkdir -p "$OWNER" "$IMPL"
  cat > "$OWNER/interfaces.md" <<'MD'
# Interfaces — owner
- **`INTF-SOURCE`** — typed events. <!-- uuid: 11111111-1111-4111-8111-111111111111 -->
- **`INTF-HANDLER`** — events out. <!-- uuid: 22222222-2222-4222-8222-222222222222 -->
MD
}

impl_table() {
  # $1=name $2=uuidcell
  cat > "$IMPL/interfaces.md" <<MD
# Interfaces — implementer

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| $1 | \`owner/docs/behavior\` | $2 |
MD
}

@test "obligation-alignment: matching name + resolving UUID -> ok" {
  impl_table '`INTF-SOURCE`' '11111111-1111-4111-8111-111111111111'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
}

@test "stale-name: old name but resolving UUID -> WARN (not a failure)" {
  impl_table '`INTF-SRC`' '11111111-1111-4111-8111-111111111111'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  WARN .*stale name'
}

@test "genuine-divergence: unresolved owner UUID -> FAIL (non-zero exit)" {
  impl_table '`INTF-GHOST`' '99999999-9999-4999-8999-999999999999'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -ne 0 ]
  echo "$output" | grep -qE '^  FAIL .*divergence'
}

@test "external-contract declared: no owner UUID, marked external -> external" {
  impl_table '`git`' '(external)'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  external .*git'
}

@test "external-contract undeclared: empty imports table -> no external references" {
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer
The core commits to a git branch and pushes it (used but undeclared).

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "declares no external references"
}

# --- Targeted hardening (bead pg2-vybrv) — each FAILs before its fix -----------

@test "external-misclass (#1): no-UUID row with a HYPHENATED owner path -> FAIL, not external" {
  # Real repo paths contain hyphens (e.g. phillipgreenii-nix-agent-support). The
  # old external test ran `grep 'external|n/a|—|-'` on "$opath $uuidcell" and a
  # bare '-' matched ANY hyphenated path, misclassifying every no-UUID row as an
  # external contract and making the failure branch unreachable. The UUID cell here
  # is empty and the row is NOT marked external, so it MUST FAIL.
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| `INTF-ORPHAN` | `phillipgreenii-nix-agent-support · behavior-docs/docs/behavior` |  |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -ne 0 ]
  echo "$output" | grep -qE '^  FAIL .*no owner UUID and is not marked external'
  if echo "$output" | grep -qE '^  external .*INTF-ORPHAN'; then return 1; fi
}

@test "insec-reset (#2): External-references section state does not leak across concatenated md files" {
  # awk concatenates the implementer's *.md files; if `insec` is not reset at each
  # file boundary a file that ENDS inside the section leaks its state into the next
  # file, whose top rows get parsed as bogus seam rows. Here a.md ends inside the
  # section; b.md's lone row (a ghost UUID) must NOT be parsed.
  cat > "$IMPL/a-interfaces.md" <<'MD'
# A

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| `INTF-SOURCE` | `owner/docs/behavior` | 11111111-1111-4111-8111-111111111111 |
MD
  cat > "$IMPL/b-leak.md" <<'MD'
| `INTF-GHOST` | `owner/docs/behavior` | 99999999-9999-4999-8999-999999999999 |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
  if echo "$output" | grep -qE 'INTF-GHOST'; then return 1; fi
}

@test "separator-row (#3): an alignment-colon separator (:---:) is skipped, not parsed as a data row" {
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer

## External references

| Name | Owner set-path | Owner UUID |
| :--- | :------------: | ---------: |
| `INTF-SOURCE` | `owner/docs/behavior` | 11111111-1111-4111-8111-111111111111 |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
  # Exactly ONE classified row (the real seam); the colon-separator must not add one.
  n=$(echo "$output" | grep -cE '^  (ok|WARN|FAIL|external) ')
  [ "$n" -eq 1 ]
}

@test "no-imports-table (#4): implementer with NO External-references section emits a NOTICE (gate not silently vacuous)" {
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer
This set implements the owner but declares no imports table at all.
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qi "no imports table"
}

@test "case-insensitive header (#4): lowercase '## external references' is still parsed" {
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer

## external references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| `INTF-SOURCE` | `owner/docs/behavior` | 11111111-1111-4111-8111-111111111111 |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
}

# --- Multi-owner imports table (bead pg2-wr6lm.2, WS-0 item 4a) ----------------
# An imports table MAY declare owners in MORE THAN ONE set — a deployment set that
# implements one set's contracts AND follows the behavior-docs method declares rows
# into both. This script resolves ONE seam per invocation, so a row naming a
# DIFFERENT owner set MUST be skipped, not FAILed against the owner passed in.
# Before the `row_setpath` seam filter such a table could not pass in EITHER
# direction. WS-6's D5 column shift MUST preserve the filter — these tests are the
# guard.

multi_owner_table() {
  # Two rows: one into the owner set passed to the script (set-path suffix-matches
  # $OWNER), one into an unrelated set that this invocation is NOT resolving.
  cat > "$IMPL/interfaces.md" <<MD
# Interfaces — implementer

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| \`INTF-SOURCE\` | \`some-repo · $(basename "$OWNER")\` | 11111111-1111-4111-8111-111111111111 |
| \`INV-OTHER-1\` | \`other-repo · other/docs/behavior\` | 77777777-7777-4777-8777-777777777777 |
MD
}

@test "multi-owner (#6): a row naming ANOTHER owner set is skipped, not FAILed" {
  multi_owner_table
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
  # The other seam's row MUST NOT be classified at all on this invocation.
  if echo "$output" | grep -qE 'INV-OTHER-1'; then return 1; fi
}

@test "multi-owner (#6): the seam filter does NOT swallow a no-UUID row's failure" {
  # Placement guard for the filter: a malformed row (no owner UUID, not marked
  # external) is owner-INDEPENDENT, so it MUST FAIL even though its declared
  # set-path names a set this invocation is not resolving.
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| `INV-ELSEWHERE-1` | `other-repo · other/docs/behavior` |  |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -ne 0 ]
  echo "$output" | grep -qE '^  FAIL .*no owner UUID and is not marked external'
}

# --- D5's imports-table shape (bead pg2-0pjvu) ---------------------------------
# D5 inserts a `What it is` column as the SECOND visible column and turns the owner
# UUID cell into `[<uuid>](remote-url)`. The parser MUST read BOTH shapes, detected
# PER ROW, so the tables and the parser can land in either order and a table caught
# mid-migration still resolves. Before the fix every D5 row missed the fixed-index
# UUID cell, warned, and the script EXITED 0 — a gate reporting success over a table
# it resolved nothing in. The script PARSES the link and MUST NOT dereference it:
# these fixtures use `example.invalid` URLs and nothing may fetch them.

impl_table_d5() {
  # $1=name $2=what-it-is $3=uuid-cell (D5's 4-visible-column shape)
  cat > "$IMPL/interfaces.md" <<MD
# Interfaces — implementer

## External references

| Name | What it is | Owner set-path | Owner UUID |
| ---- | ---------- | -------------- | ---------- |
| $1 | $2 | \`owner/docs/behavior\` | $3 |
MD
}

@test "D5 shape: link-form UUID + matching name -> ok (not a silent no-UUID pass)" {
  impl_table_d5 '`INTF-SOURCE`' 'the owner event source' \
    '[11111111-1111-4111-8111-111111111111](https://example.invalid/owner/interfaces.md)'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
}

@test "D5 shape: link-form UUID + stale name -> WARN (stale name, identity intact)" {
  impl_table_d5 '`INTF-SRC`' 'renamed upstream' \
    '[11111111-1111-4111-8111-111111111111](https://example.invalid/owner/interfaces.md)'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  WARN .*stale name'
}

@test "D5 shape: link-form UUID that resolves to nothing -> FAIL (non-zero exit)" {
  impl_table_d5 '`INTF-GHOST`' 'fabricated obligation' \
    '[99999999-9999-4999-8999-999999999999](https://example.invalid/owner/interfaces.md)'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -ne 0 ]
  echo "$output" | grep -qE '^  FAIL .*divergence'
}

@test "D5 shape: identity is the LINK TEXT, never a UUID embedded in the remote-url" {
  # The url carries the OTHER owner element's UUID. Taking "the first UUID anywhere
  # in the cell" would still resolve, so this test only passes if the link TEXT is
  # what is read: INTF-SOURCE aligns, and INTF-HANDLER is never reported.
  impl_table_d5 '`INTF-SOURCE`' 'url carries another uuid' \
    '[11111111-1111-4111-8111-111111111111](https://example.invalid/x#22222222-2222-4222-8222-222222222222)'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
  if echo "$output" | grep -q 'INTF-HANDLER'; then return 1; fi
}

@test "D5 shape: a link whose text is NOT a UUID -> FAIL, and the url's UUID is not harvested" {
  impl_table_d5 '`INTF-SOURCE`' 'malformed link' \
    '[see upstream](https://example.invalid/x/11111111-1111-4111-8111-111111111111)'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -ne 0 ]
  echo "$output" | grep -qE '^  FAIL .*link whose text is not a UUID'
  if echo "$output" | grep -qE '^  ok '; then return 1; fi
}

@test "D5 shape: a table MID-MIGRATION with an old-shape and a D5 row resolves BOTH" {
  # The shapes are detected per ROW, so neither the tables nor the parser has to land
  # first — which is why this row-level mixing must work, not merely a uniform table.
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| `INTF-SOURCE` | `owner/docs/behavior` | 11111111-1111-4111-8111-111111111111 |
| `INTF-HANDLER` | migrated to D5 | `owner/docs/behavior` | [22222222-2222-4222-8222-222222222222](https://example.invalid/x) |
| `git` | `(external)` | `(external)` |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
  echo "$output" | grep -qE '^  ok .*INTF-HANDLER'
  echo "$output" | grep -qE '^  external .*git'
}

@test "D5 shape: the multi-owner seam filter still selects on the SHIFTED set-path cell" {
  # The owner-seam filter reads the set-path cell, which D5 shifts one column right.
  # If the filter read a fixed index it would test `What it is` and stop filtering,
  # so the other seam's row would FAIL against the wrong owner.
  cat > "$IMPL/interfaces.md" <<MD
# Interfaces — implementer

## External references

| Name | What it is | Owner set-path | Owner UUID |
| ---- | ---------- | -------------- | ---------- |
| \`INTF-SOURCE\` | this seam | \`some-repo · $(basename "$OWNER")\` | [11111111-1111-4111-8111-111111111111](https://example.invalid/x) |
| \`INV-OTHER-1\` | another owner set | \`other-repo · other/docs/behavior\` | [77777777-7777-4777-8777-777777777777](https://example.invalid/y) |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*INTF-SOURCE'
  if echo "$output" | grep -qE 'INV-OTHER-1'; then return 1; fi
}

# --- Citable id families (bead pg2-rlu3m) --------------------------------------
# `IDRE` enumerates the families an imports row may cite, and `owner_name_for_uuid`
# extracts the owner's current name with that same regex. A family missing from it did
# NOT degrade gracefully: the extracting `grep -oE` matched nothing, exited 1, and
# `pipefail` + `set -e` killed the script MID-LOOP — exit 1 with NO row output at all,
# so nothing was reported about ANY row, not even the ones already resolved. `DEC-` and
# `IMPL-` (the decision-doc entry families, citable per `GOAL-5`) were the live case.
#
# The fix MUST NOT be a bare `|| true` on that grep: the function would return empty,
# which is indistinguishable from "this UUID resolves to no owner definition", so the
# caller would report a FALSE `divergence` FAIL on a row whose identity resolved. The
# third test below is the guard against that regression, and it asserts BOTH that the
# message names the offending id and that the surrounding rows are still reported.

# owner_decisions writes an owner set of decision-doc entries plus one id of a family
# no area defines, so the admitted and unadmitted cases share one owner.
owner_decisions() {
  cat > "$OWNER/decisions.md" <<'MD'
# Decisions — owner
### `DEC-SEAM-1` — the imports link points toward the more public side <!-- uuid: 33333333-3333-4333-8333-333333333333 -->
### `IMPL-1` — governance authority, captured but not settled <!-- uuid: 44444444-4444-4444-8444-444444444444 -->
### `POLICY-3` — a typed id whose family no area defines <!-- uuid: 55555555-5555-4555-8555-555555555555 -->
MD
}

@test "id-family: a DEC- decision entry cited in an imports row resolves (was a mid-loop crash)" {
  owner_decisions
  impl_table '`DEC-SEAM-1`' '33333333-3333-4333-8333-333333333333'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*DEC-SEAM-1'
}

@test "id-family: an IMPL- captured entry cited in an imports row resolves" {
  owner_decisions
  impl_table '`IMPL-1`' '44444444-4444-4444-8444-444444444444'
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok .*IMPL-1'
}

@test "id-family: an UNRECOGNIZED family is a per-row FAIL naming the id — never a crash, never a false divergence" {
  owner_decisions
  # The unrecognized row sits BETWEEN two resolvable ones on purpose: a mid-loop abort
  # loses the row after it (and, buffered, the one before), so asserting all three are
  # reported is what distinguishes a per-row finding from the crash.
  cat > "$IMPL/interfaces.md" <<'MD'
# Interfaces — implementer

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| `DEC-SEAM-1` | `owner/docs/decisions` | 33333333-3333-4333-8333-333333333333 |
| `POLICY-3` | `owner/docs/decisions` | 55555555-5555-4555-8555-555555555555 |
| `IMPL-1` | `owner/docs/decisions` | 44444444-4444-4444-8444-444444444444 |
MD
  run resolve-imports "$OWNER" "$IMPL"
  [ "$status" -ne 0 ]
  # A per-row FAIL that NAMES the offending id and says what is wrong with it.
  echo "$output" | grep -qE '^  FAIL .*UNRECOGNIZED.*POLICY-3'
  # NOT a mid-loop abort: every other row is still classified.
  echo "$output" | grep -qE '^  ok .*DEC-SEAM-1'
  echo "$output" | grep -qE '^  ok .*IMPL-1'
  # NOT a false divergence: the UUID resolved, so NO row may be reported as resolving
  # to no owner definition — that is the `|| true` regression this guards against.
  # One TRAILING negation, per the suite's convention: SC2314 is an ERROR for any
  # earlier one, and `run !` cannot wrap a pipeline.
  if echo "$output" | grep -q 'divergence'; then return 1; fi
}

# --- Shipped corpus is genuinely exercised (#5) --------------------------------
# The durable corpus/inter fixtures ARE the agent-facing artifact; drive the real
# evaluator over each so the corpus cannot silently rot while the gate stays
# green. Each fixture MUST classify as its directory name documents.

# The fallback branch is only taken on a direct `bats tests/…` run — under
# `nix flake check` CORPUS_INTER_DIR is always exported. A stale path there is
# therefore SILENT (every corpus test `skip`s while the gate stays green), so the
# resolution is asserted below rather than skipped over.
corpus_inter_dir() {
  if [ -n "${CORPUS_INTER_DIR:-}" ]; then
    printf '%s' "$CORPUS_INTER_DIR"
  else
    printf '%s' "$BATS_TEST_DIRNAME/../claude-marketplace/behavior-docs-conformance/skills/behavior-docs-inter-conformance/corpus/inter"
  fi
}

@test "corpus (#5): the corpus directory RESOLVES (a stale path must FAIL, never skip)" {
  C=$(corpus_inter_dir)
  [ -d "$C" ] || {
    echo "corpus directory does not resolve: $C"
    echo "if the inter skill or its corpus dir was renamed, update corpus_inter_dir() and CORPUS_INTER_DIR in flake.nix"
    false
  }
  [ -d "$C/owner" ]
  [ -d "$C/divergence" ]
}

@test "corpus inter (#5): aligned fixture classifies as ok" {
  C=$(corpus_inter_dir); [ -d "$C/owner" ] || skip "corpus not found at $C"
  run resolve-imports "$C/owner" "$C/aligned"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  ok '
}

@test "corpus inter (#5): stale-name fixture classifies as WARN (stale name)" {
  C=$(corpus_inter_dir); [ -d "$C/owner" ] || skip "corpus not found at $C"
  run resolve-imports "$C/owner" "$C/stale-name"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  WARN .*stale name'
}

@test "corpus inter (#5): divergence fixture classifies as FAIL (non-zero exit)" {
  C=$(corpus_inter_dir); [ -d "$C/owner" ] || skip "corpus not found at $C"
  run resolve-imports "$C/owner" "$C/divergence"
  [ "$status" -ne 0 ]
  echo "$output" | grep -qE '^  FAIL .*divergence'
}

@test "corpus inter (#5): external-contract/declared classifies as external" {
  C=$(corpus_inter_dir); [ -d "$C/owner" ] || skip "corpus not found at $C"
  run resolve-imports "$C/owner" "$C/external-contract/declared"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qE '^  external '
}

@test "corpus inter (#5): external-contract/undeclared reports no external references" {
  C=$(corpus_inter_dir); [ -d "$C/owner" ] || skip "corpus not found at $C"
  run resolve-imports "$C/owner" "$C/external-contract/undeclared"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "declares no external references"
}

# --- BIDIRECTIONAL imports reconciler (bead pg2-wr6lm.4) -----------------------
# resolve-imports.sh walks the rows that WERE declared, so it is structurally
# blind to a citation with no row (and to a row with no citation). Every fixture
# is generated in BATS_TEST_TMPDIR.

rec_owner() {
  RO="$BATS_TEST_TMPDIR/rowner"
  mkdir -p "$RO"
  cat >"$RO/interfaces.md" <<'MD'
# Interfaces — owner
- **`INTF-SOURCE`** — typed events in. <!-- uuid: 11111111-1111-4111-8111-111111111111 -->
- **`INTF-HANDLER`** — events out. <!-- uuid: 22222222-2222-4222-8222-222222222222 -->
MD
}

@test "reconcile: an owner element cited with no imports row is cited-but-undeclared (FAIL)" {
  rec_owner
  RI="$BATS_TEST_TMPDIR/rimpl"
  mkdir -p "$RI"
  cat >"$RI/interfaces.md" <<'MD'
# Interfaces — implementer
- **`INTF-ZR-SOURCE`** — implements `INTF-SOURCE`.
- **`INTF-ZR-HANDLER`** — implements `INTF-HANDLER`, declared nowhere.

## External references

| Name          | Owner set-path | Owner UUID                           |
| ------------- | -------------- | ------------------------------------ |
| `INTF-SOURCE` | `rowner`       | 11111111-1111-4111-8111-111111111111 |
MD
  run reconcile-imports "$RO" "$RI"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL cited-but-undeclared: INTF-HANDLER'
  # And the one-directional check reports this same fixture as clean, which is the
  # whole reason this script exists.
  run resolve-imports "$RO" "$RI"
  [ "$status" -eq 0 ]
}

@test "reconcile: a row for an element cited nowhere is declared-but-uncited (WARN, FAIL under --strict)" {
  rec_owner
  RI="$BATS_TEST_TMPDIR/rimpl2"
  mkdir -p "$RI"
  cat >"$RI/interfaces.md" <<'MD'
# Interfaces — implementer
- **`INTF-ZR-SOURCE`** — implements `INTF-SOURCE`.

## External references

| Name           | Owner set-path | Owner UUID                           |
| -------------- | -------------- | ------------------------------------ |
| `INTF-SOURCE`  | `rowner`       | 11111111-1111-4111-8111-111111111111 |
| `INTF-HANDLER` | `rowner`       | 22222222-2222-4222-8222-222222222222 |
MD
  run reconcile-imports "$RO" "$RI"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'WARN declared-but-uncited: INTF-HANDLER'
  run reconcile-imports --strict "$RO" "$RI"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL declared-but-uncited: INTF-HANDLER'
}

@test "reconcile: the imports table itself does not count as a citation" {
  # If it did, every row would satisfy itself and the declared-but-uncited
  # direction would be unreachable — the check would always pass.
  rec_owner
  RI="$BATS_TEST_TMPDIR/rimpl3"
  mkdir -p "$RI"
  cat >"$RI/interfaces.md" <<'MD'
# Interfaces — implementer
- **`INTF-ZR-SOURCE`** — a boundary this set owns.

## External references

| Name          | Owner set-path | Owner UUID                           |
| ------------- | -------------- | ------------------------------------ |
| `INTF-SOURCE` | `rowner`       | 11111111-1111-4111-8111-111111111111 |
MD
  run reconcile-imports "$RO" "$RI"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'WARN declared-but-uncited: INTF-SOURCE'
}

@test "reconcile: a row naming a DIFFERENT owner set is skipped, not judged here" {
  rec_owner
  RI="$BATS_TEST_TMPDIR/rimpl4"
  mkdir -p "$RI"
  cat >"$RI/interfaces.md" <<'MD'
# Interfaces — implementer
- **`INTF-ZR-SOURCE`** — implements `INTF-SOURCE`.

## External references

| Name          | Owner set-path                | Owner UUID                           |
| ------------- | ----------------------------- | ------------------------------------ |
| `INTF-SOURCE` | `some-repo · rowner`          | 11111111-1111-4111-8111-111111111111 |
| `INV-OTHER-1` | `other-repo · other/behavior` | 33333333-3333-4333-8333-333333333333 |
MD
  run reconcile-imports "$RO" "$RI"
  [ "$status" -eq 0 ]
  if echo "$output" | grep -q 'INV-OTHER-1'; then return 1; fi
}

@test "reconcile: an element the implementer DEFINES itself is not cited-but-undeclared" {
  # A name the implementer owns is not a citation of the owner, even when the
  # owner happens to define the same name.
  RO2="$BATS_TEST_TMPDIR/rowner2"
  RI="$BATS_TEST_TMPDIR/rimpl5"
  mkdir -p "$RO2" "$RI"
  cat >"$RO2/interfaces.md" <<'MD'
# Interfaces — owner
- **`INTF-SOURCE`** — typed events in.
MD
  cat >"$RI/interfaces.md" <<'MD'
# Interfaces — implementer
- **`INTF-SOURCE`** — this set defines its OWN element with that name.
MD
  run reconcile-imports "$RO2" "$RI"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'clean (every cited owner element is declared)'
}

# --- Citable id families in reconcile-imports (bead pg2-fbxdw) -----------------
# `reconcile-imports.sh` carried the OLD eight-family list, so a `DEC-`/`IMPL-` owner
# element was invisible on BOTH sides of the seam: it dropped out of `defined_ids` AND of
# `imports_rows`, so an owner whose elements are all decision entries reported
# "owner defines 0 element(s)" and both reconciliation directions were vacuous. That exact
# string is asserted below, because it is the symptom the bead was filed on.

@test "id-family (reconcile-imports): a DEC- owner element is COUNTED, not 'owner defines 0 element(s)'" {
  RO="$BATS_TEST_TMPDIR/downer"
  RI="$BATS_TEST_TMPDIR/dimpl"
  mkdir -p "$RO" "$RI"
  cat >"$RO/README.md" <<'MD'
# Decisions — owner

### `DEC-SEAM-1` — the imports link points toward the more public side <!-- uuid: 33333333-3333-4333-8333-333333333333 -->
### `IMPL-1` — governance authority, captured but not settled <!-- uuid: 44444444-4444-4444-8444-444444444444 -->
MD
  cat >"$RI/interfaces.md" <<'MD'
# Interfaces — implementer

## External references

| Name          | Owner set-path | Owner UUID                           |
| ------------- | -------------- | ------------------------------------ |
| `DEC-SEAM-1`  | `downer`       | 33333333-3333-4333-8333-333333333333 |
MD
  run reconcile-imports "$RO" "$RI"
  echo "$output" | grep -q 'owner defines 2 element(s)'
  if echo "$output" | grep -q 'owner defines 0 element(s)'; then return 1; fi
}

@test "id-family (reconcile-imports): a DEC- owner element cited with no imports row is cited-but-undeclared" {
  # The detection the widening bought: the citation direction now works for the family.
  RO="$BATS_TEST_TMPDIR/downer2"
  RI="$BATS_TEST_TMPDIR/dimpl2"
  mkdir -p "$RO" "$RI"
  cat >"$RO/README.md" <<'MD'
# Decisions — owner

### `DEC-SEAM-1` — the imports link points toward the more public side <!-- uuid: 33333333-3333-4333-8333-333333333333 -->
MD
  cat >"$RI/interfaces.md" <<'MD'
# Interfaces — implementer
- **`INTF-ZR-SOURCE`** — follows `DEC-SEAM-1`, declared nowhere.

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
MD
  run reconcile-imports "$RO" "$RI"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL cited-but-undeclared: DEC-SEAM-1'
}

@test "reconcile: a usage error exits 2, distinct from a finding" {
  rec_owner
  run reconcile-imports "$RO"
  [ "$status" -eq 2 ]
  run reconcile-imports "$RO" "$BATS_TEST_TMPDIR/nope"
  [ "$status" -eq 2 ]
}

@test "corpus inter: undeclared-citation FAILs the reconciler but passes resolve-imports" {
  C=$(corpus_inter_dir)
  [ -d "$C/undeclared-citation" ] || skip "corpus not found at $C"
  run reconcile-imports "$C/owner" "$C/undeclared-citation"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL cited-but-undeclared: INTF-HANDLER'
  run resolve-imports "$C/owner" "$C/undeclared-citation"
  [ "$status" -eq 0 ]
}

@test "corpus inter: uncited-row WARNs, and the aligned fixture reconciles clean" {
  C=$(corpus_inter_dir)
  [ -d "$C/uncited-row" ] || skip "corpus not found at $C"
  run reconcile-imports "$C/owner" "$C/uncited-row"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'WARN declared-but-uncited: INTF-HANDLER'
  run reconcile-imports "$C/owner" "$C/aligned"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'INTER reconciliation: OK'
}

# --- Cross-set NAME collisions (bead pg2-wr6lm.4) ------------------------------
# Matching is by UUID precisely so a RENAME cannot break a seam, which also means
# no other check in this family ever compares names across sets.
#
# Class 1 is scoped to a REFERENCE SEAM (bead pg2-pffnw): the same name defined in
# two sets is a FAIL only when one of them DECLARES a reference to the other, which
# is what INV-3's namespacing clause is conditioned on ("a set that cites another
# set ... so a bare name it cites never collides with one of its own") and what
# INV-20 excludes ("Vocabulary consistency across unrelated sets (no reference
# edge) is not required"). The three FAIL fixtures below therefore declare the edge;
# the two after them are the regression guards for the narrowing itself.

# cites_by_uuid <citer-dir> <owner-set-path> <owner-uuid> — append the imports table
# that makes the citer DECLARE a reference to the owner, resolving BY UUID.
cites_by_uuid() {
  cat >>"$1/imports.md" <<MD

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| \`$2\` | \`some-repo · $3\` | $4 |
MD
}

@test "collisions: the same ID name DEFINED in two REFERENCING sets is a FAIL (class 1)" {
  A="$BATS_TEST_TMPDIR/ca"
  Bd="$BATS_TEST_TMPDIR/cb"
  mkdir -p "$A" "$Bd"
  printf '# A\n- **`INV-1`** <!-- uuid: aaaaaaaa-1111-4111-8111-111111111111 --> — a rule A owns.\n' >"$A/invariants.md"
  printf '# B\n- **`INV-8`** <!-- uuid: bbbbbbbb-2222-4222-8222-222222222222 --> — a rule B owns.\n- **`INV-1`** <!-- uuid: bbbbbbbb-3333-4333-8333-333333333333 --> — a DIFFERENT rule B owns.\n' >"$Bd/invariants.md"
  # A cites B's INV-8, so the two sets are at a reference seam; A also defines the
  # name INV-1 that B defines, so a bare INV-1 in A's prose is ambiguous.
  cites_by_uuid "$A" 'INV-8' 'b/docs/behavior' 'bbbbbbbb-2222-4222-8222-222222222222'
  run name-collisions "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL ambiguous ID name: INV-1'
}

@test "collisions: the same ID name in two UNRELATED sets is a note, not a FAIL (class 1, pg2-pffnw)" {
  # THE REGRESSION GUARD. Both sets namespace by topic (INV-3 satisfied on both
  # sides) and neither declares a reference to the other, so INV-20 does not
  # require the names to differ. This shape failed `nix flake check` on main:
  # pa-monitor's busy predicate and a since-retired PR tool's approval gate both chose `INV-GATE-1`.
  A="$BATS_TEST_TMPDIR/ua"
  Bd="$BATS_TEST_TMPDIR/ub"
  mkdir -p "$A" "$Bd"
  printf '# A\n- **`INV-GATE-1`** <!-- uuid: aaaaaaaa-4444-4444-8444-444444444444 --> — A gates on busy.\n' >"$A/invariants.md"
  printf '# B\n- **`INV-GATE-1`** <!-- uuid: bbbbbbbb-5555-4555-8555-555555555555 --> — B gates on approval.\n' >"$Bd/invariants.md"
  run name-collisions "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'note unrelated-set name reuse: INV-GATE-1'
  echo "$output" | grep -q 'clean (no ID name is defined in two sets that reference each other)'
  # LAST, deliberately: in bats a `!` whose status is discarded asserts nothing
  # (SC2314), so the negative assertion has to be the test's final command.
  if echo "$output" | grep -q 'FAIL ambiguous ID name'; then return 1; fi
}

@test "collisions: a reference edge declared BY NAME (INV-3 interim) still FAILs (class 1)" {
  # INV-3's interim clause: before an owner UUID is declared, a cross-set reference
  # resolves BY NAME. A seam mid-retrofit must not read as "no edge", or a genuine
  # namespacing defect there goes unreported.
  A="$BATS_TEST_TMPDIR/ia"
  Bd="$BATS_TEST_TMPDIR/ib"
  mkdir -p "$A" "$Bd"
  printf '# A\n- **`INV-1`** — a rule A owns.\n' >"$A/invariants.md"
  printf '# B\n- **`INV-8`** — a rule B owns.\n- **`INV-1`** — a DIFFERENT rule B owns.\n' >"$Bd/invariants.md"
  cat >>"$A/imports.md" <<'MD'

## External references

| Name | Owner set-path | Owner UUID |
| ---- | -------------- | ---------- |
| `INV-8` | `some-repo · b/docs/behavior` | (external) |
MD
  run name-collisions "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL ambiguous ID name: INV-1'
}

@test "collisions: namespaced names in two sets are clean (class 1)" {
  A="$BATS_TEST_TMPDIR/ca2"
  Bd="$BATS_TEST_TMPDIR/cb2"
  mkdir -p "$A" "$Bd"
  printf '# A\n- **`INV-DISP-1`** — a rule A owns.\n' >"$A/invariants.md"
  printf '# B\n- **`INV-EVT-1`** — a rule B owns.\n' >"$Bd/invariants.md"
  run name-collisions "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'clean (no ID name is defined in two sets)'
}

@test "collisions: an affordance asserted against a cited set that never uses it is a class-2 candidate" {
  # The shipped defect: the implementer asserts `owner-emit <json>` is an owner
  # subcommand; the owner calls it `source-push` and has no `owner-emit`. The
  # CITATION is valid — the UUID resolves, the name matches — so nothing that
  # matches by UUID can see this.
  A="$BATS_TEST_TMPDIR/ca3"
  Bd="$BATS_TEST_TMPDIR/cb3"
  mkdir -p "$A" "$Bd"
  cat >"$Bd/interfaces.md" <<'MD'
# Owner
- **`INTF-CLI`** — operator commands. The push affordance is `source-push <json>`.
MD
  cat >"$A/interfaces.md" <<'MD'
# Implementer
- **`INTF-ZR-CLI`** — **The push path:** `owner-emit <json>` is an `INTF-CLI` subcommand.
MD
  run name-collisions "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'CANDIDATE .* asserts `owner-emit` beside its citation of INTF-CLI'
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -ne 0 ]
}

@test "collisions: the assertion and the citation may be on DIFFERENT wrapped lines" {
  # Prose wraps. A line-scoped check sees an affordance with no citation beside it
  # and a citation with no affordance, and reports nothing; the unit is the block.
  A="$BATS_TEST_TMPDIR/ca4"
  Bd="$BATS_TEST_TMPDIR/cb4"
  mkdir -p "$A" "$Bd"
  cat >"$Bd/interfaces.md" <<'MD'
# Owner
- **`INTF-CLI`** — operator commands. The push affordance is `source-push <json>`.
MD
  cat >"$A/interfaces.md" <<'MD'
# Implementer
- **`INTF-ZR-CLI`** — the push path is `owner-emit <json>`, which submits one
  operator-supplied event through the owner's `INTF-CLI` boundary.
MD
  run name-collisions "$A" "$Bd"
  echo "$output" | grep -q 'CANDIDATE .* asserts `owner-emit`'
}

@test "collisions: an affordance name BOTH sets use is not a candidate" {
  A="$BATS_TEST_TMPDIR/ca5"
  Bd="$BATS_TEST_TMPDIR/cb5"
  mkdir -p "$A" "$Bd"
  cat >"$Bd/interfaces.md" <<'MD'
# Owner
- **`INTF-CLI`** — operator commands, including `push-inject <json>`.
MD
  cat >"$A/interfaces.md" <<'MD'
# Implementer
- **`INTF-ZR-CLI`** — binds to the owner's `push-inject` affordance (`INTF-CLI`).
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q '  none'
}

@test "collisions: the <repo> half of a qualified citation is not an affordance name" {
  # Otherwise every correctly written `<repo> · <set-path> · <ID>` citation reports
  # a candidate, which is the single loudest possible false positive.
  A="$BATS_TEST_TMPDIR/ca6"
  Bd="$BATS_TEST_TMPDIR/cb6"
  mkdir -p "$A" "$Bd"
  printf '# Owner\n- **`INV-11`** — a rule the owner owns.\n' >"$Bd/invariants.md"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-ZR-1`** — satisfies `some-long-repo-name · docs/behavior · INV-11`.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -eq 0 ]
  if echo "$output" | grep -q 'some-long-repo-name'; then return 1; fi
}

# --- Class-2 refinements: table rows, own vocabulary, bead ids (bead pg2-9lhwb) ---
# Class 2 over-reported on three shapes that are NOT an affordance asserted against
# the owner: (1) a whole markdown table was ONE block, so a row's names were charged
# against another row's citation; (2) a name the asserting set uses for ITS OWN thing
# (a decline reason, a state) was flagged merely for sitting in a block that also
# cites an owner element; (3) a bead id (`pg2-gidpd`) is kebab-shaped. pg2-ksssh
# cleared 19 such hits by splitting the docs; these tests pin the evaluator instead.
# Every "MUST pass" test below is paired with a "MUST still fail" planted violation,
# and the mutation tests prove the planted violation is what keeps the check honest.

# c2_owner <dir> — an owner set that has `INTF-CLI` and never mentions `owner-emit`.
c2_owner() {
  mkdir -p "$1"
  cat >"$1/interfaces.md" <<'MD'
# Owner
- **`INTF-CLI`** — operator commands. The push affordance is `source-push <json>`.
- **`INV-EVT-2`** — listeners are idempotent.
MD
}

@test "class 2 (table): rows are separate blocks, so a row's own vocabulary is not charged to another row's citation" {
  A="$BATS_TEST_TMPDIR/t1a"
  Bd="$BATS_TEST_TMPDIR/t1b"
  c2_owner "$Bd"
  mkdir -p "$A"
  # Row 1 cites the owner and names nothing; rows 2 and 3 name only the set's OWN
  # vocabulary (`command-busy`, `needs_input`) and cite no owner element. As one
  # block they read as `command-busy` and `needs_input` asserted beside `INTF-CLI`.
  cat >"$A/README.md" <<'MD'
# Implementer

| Element       | Intended                                  |
| ------------- | ----------------------------------------- |
| `INTF-CLI`    | this module realizes `INTF-CLI`           |
| `INV-OWN-1`   | a busy command declines as `command-busy` |
| `INV-OWN-2`   | a session left in `needs_input` is spared |
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q '  none'
}

@test "class 2 (table): a planted violation inside one table row still FAILs under --strict" {
  A="$BATS_TEST_TMPDIR/t2a"
  Bd="$BATS_TEST_TMPDIR/t2b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/README.md" <<'MD'
# Implementer

| Element       | Intended                                              |
| ------------- | ----------------------------------------------------- |
| `INV-OWN-1`   | a busy command declines as `command-busy`            |
| `INV-OWN-2`   | operators push with `owner-emit <json>` (`INTF-CLI`) |
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'CANDIDATE .* asserts `owner-emit` beside its citation of INTF-CLI'
  # the neighbouring row's own vocabulary is NOT reported
  if echo "$output" | grep -q 'command-busy'; then return 1; fi
}

@test "class 2 (table): a line after a table with no blank line is not part of its last row" {
  A="$BATS_TEST_TMPDIR/t3a"
  Bd="$BATS_TEST_TMPDIR/t3b"
  c2_owner "$Bd"
  mkdir -p "$A"
  # `owner-emit` follows the table directly, beside no citation of its own: with
  # the trailing line glued to the last row it would sit beside that row's INTF-CLI.
  cat >"$A/README.md" <<'MD'
# Implementer

| Element       | Intended                                |
| ------------- | --------------------------------------- |
| `INTF-CLI`    | this module realizes `INTF-CLI`         |
the set also ships `owner-emit <json>` for its own operators.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -eq 0 ]
}

@test "class 2 (own vocabulary): a name also used where no owner element is cited is not a candidate" {
  A="$BATS_TEST_TMPDIR/v1a"
  Bd="$BATS_TEST_TMPDIR/v1b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — a busy command is declined with reason `command-busy`, as `INTF-CLI` requires.
- **`INV-OWN-2`** — the decline reason `command-busy` is a bounded label.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q '  none'
}

@test "class 2 (own vocabulary): a name that appears ONLY beside the citation is still a candidate" {
  A="$BATS_TEST_TMPDIR/v2a"
  Bd="$BATS_TEST_TMPDIR/v2b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — the push path is `owner-emit <json>`, an `INTF-CLI` subcommand.
- **`INV-OWN-2`** — an unrelated rule that mentions no affordance.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'CANDIDATE .* asserts `owner-emit` beside its citation of INTF-CLI'
}

@test "class 2 (own vocabulary): a name repeated only beside citations is not independent and still FAILs" {
  A="$BATS_TEST_TMPDIR/v3a"
  Bd="$BATS_TEST_TMPDIR/v3b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — the push path is `owner-emit <json>`, an `INTF-CLI` subcommand.
- **`INV-OWN-2`** — `owner-emit` is also how `INV-EVT-2` events are injected.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'CANDIDATE .* asserts `owner-emit`'
}

@test "class 2 (own vocabulary): a longer name that merely CONTAINS the asserted one is not an independent use" {
  A="$BATS_TEST_TMPDIR/v4a"
  Bd="$BATS_TEST_TMPDIR/v4b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — the push path is `owner-emit <json>`, an `INTF-CLI` subcommand.
- **`INV-OWN-2`** — the batch form is `owner-emit-all <json>` and `pre-owner-emit` runs first.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'CANDIDATE .* asserts `owner-emit` beside'
}

@test "class 2 (bead id): a bead id beside a citation is not an affordance name" {
  A="$BATS_TEST_TMPDIR/b1a"
  Bd="$BATS_TEST_TMPDIR/b1b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — satisfies `INTF-CLI`; tracked by `pg2-gidpd` and `pg2-oju6w` (operator ruling).
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q '  none'
}

@test "class 2 (bead id): a real kebab affordance name is not mistaken for a bead id" {
  A="$BATS_TEST_TMPDIR/b2a"
  Bd="$BATS_TEST_TMPDIR/b2b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — satisfies `INTF-CLI` through `pg-foo <id>` and `owner-emit <json>`.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'asserts `pg-foo` beside'
  echo "$output" | grep -q 'asserts `owner-emit` beside'
}

# --- Mutation check: the refinements must not over-relax ------------------------
# Each test copies the REAL script, applies ONE over-relaxing mutation, and shows the
# planted violation is then MISSED (a --strict pass) while the real script catches it.
# A mutation that changes nothing fails the test: a vacuous mutation proves nothing.

real_name_collisions() {
  if [ -n "${NAME_COLLISIONS_SCRIPT:-}" ]; then
    printf '%s\n' "$NAME_COLLISIONS_SCRIPT"
    return
  fi
  # The PATH entry is a one-line wrapper: `exec <script> "$@"`.
  local w
  w=$(command -v name-collisions)
  # the wrapper is `exec [<bash>] <script> "$@"`; print the script (the last word)
  sed -n 's/^exec .*[ ]\([^ ]*\) "\$@"$/\1/p' "$w"
}

# mutate_script <old> <new> — write a mutated copy of name-collisions.sh whose lib
# dir is reachable, and print its path. Fails if <old> is not in the script.
mutate_script() {
  local real dir content mutated
  real=$(real_name_collisions)
  [ -f "$real" ] || {
    echo "cannot locate name-collisions.sh (got '$real')" >&2
    return 1
  }
  content=$(<"$real")
  case "$content" in *"$1"*) ;; *)
    echo "mutation target not found in the script: $1" >&2
    return 1
    ;;
  esac
  mutated="${content/"$1"/"$2"}"
  [ "$mutated" != "$content" ] || return 1
  dir="$BATS_TEST_TMPDIR/mut.$RANDOM"
  mkdir -p "$dir/skills/inter/scripts"
  ln -s "$(cd "$(dirname "$real")/../../../lib" && pwd)" "$dir/lib"
  printf '%s\n' "$mutated" >"$dir/skills/inter/scripts/name-collisions.sh"
  printf '%s\n' "$dir/skills/inter/scripts/name-collisions.sh"
}

# planted_violation <dir-a> <dir-b> — the canonical planted violation.
planted_violation() {
  c2_owner "$2"
  mkdir -p "$1"
  cat >"$1/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — the push path is `owner-emit <json>`, an `INTF-CLI` subcommand.
- **`INV-OWN-2`** — `owner-emit` is also how `INV-EVT-2` events are injected.
- **`INV-OWN-3`** — the batch form is `owner-emit-all <json>`.
MD
}

@test "mutation: the unmutated script catches the planted violation (control)" {
  planted_violation "$BATS_TEST_TMPDIR/m0a" "$BATS_TEST_TMPDIR/m0b"
  run name-collisions --strict "$BATS_TEST_TMPDIR/m0a" "$BATS_TEST_TMPDIR/m0b"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'asserts `owner-emit` beside'
}

@test "mutation: treating EVERY block as an independent use hides the planted violation" {
  planted_violation "$BATS_TEST_TMPDIR/m1a" "$BATS_TEST_TMPDIR/m1b"
  m=$(mutate_script 'if (BT_CITED[N] == "") INDEP = INDEP "\n" blk' 'INDEP = INDEP "\n" blk')
  run bash "$m" --strict "$BATS_TEST_TMPDIR/m1a" "$BATS_TEST_TMPDIR/m1b"
  # the over-relaxed evaluator PASSES the planted violation, which is exactly the
  # regression the real-script tests above (v2/v3) exist to catch.
  [ "$status" -eq 0 ]
  if echo "$output" | grep -q 'CANDIDATE'; then return 1; fi
}

@test "mutation: a substring own-vocabulary match hides the planted violation" {
  planted_violation "$BATS_TEST_TMPDIR/m2a" "$BATS_TEST_TMPDIR/m2b"
  # Only the `owner-emit-all` block is independent here, so only a substring match
  # can mistake it for use of `owner-emit`.
  printf '# Implementer\n- **`INV-OWN-1`** — the push path is `owner-emit <json>`, an `INTF-CLI` subcommand.\n- **`INV-OWN-3`** — the batch form is `owner-emit-all <json>`.\n' >"$BATS_TEST_TMPDIR/m2a/invariants.md"
  run name-collisions --strict "$BATS_TEST_TMPDIR/m2a" "$BATS_TEST_TMPDIR/m2b"
  [ "$status" -ne 0 ]
  m=$(mutate_script 'if (has_word(INDEP, tok)) continue' 'if (index(INDEP, tok) > 0) continue')
  run bash "$m" --strict "$BATS_TEST_TMPDIR/m2a" "$BATS_TEST_TMPDIR/m2b"
  [ "$status" -eq 0 ]
  if echo "$output" | grep -q 'CANDIDATE'; then return 1; fi
}

@test "mutation: a bead-id pattern that matches every token hides the planted violation" {
  planted_violation "$BATS_TEST_TMPDIR/m3a" "$BATS_TEST_TMPDIR/m3b"
  m=$(mutate_script 'if (tok ~ /^[a-z]+[0-9]+-[a-z0-9]+$/) continue' 'if (tok ~ /^[a-z]/) continue')
  run bash "$m" --strict "$BATS_TEST_TMPDIR/m3a" "$BATS_TEST_TMPDIR/m3b"
  [ "$status" -eq 0 ]
  if echo "$output" | grep -q 'CANDIDATE'; then return 1; fi
}

@test "mutation: dropping the own-vocabulary exemption makes the own-vocabulary table fail" {
  # The converse: the refinement is load-bearing for the PASSING case too, so a
  # revert of it is caught by the "table with own-vocabulary rows MUST pass" test.
  A="$BATS_TEST_TMPDIR/m4a"
  Bd="$BATS_TEST_TMPDIR/m4b"
  c2_owner "$Bd"
  mkdir -p "$A"
  cat >"$A/invariants.md" <<'MD'
# Implementer
- **`INV-OWN-1`** — a busy command is declined with reason `command-busy`, as `INTF-CLI` requires.
- **`INV-OWN-2`** — the decline reason `command-busy` is a bounded label.
MD
  run name-collisions --strict "$A" "$Bd"
  [ "$status" -eq 0 ]
  m=$(mutate_script 'if (has_word(INDEP, tok)) continue' 'if (0) continue')
  run bash "$m" --strict "$A" "$Bd"
  [ "$status" -ne 0 ]
}

# --- Citable id families in name-collisions (bead pg2-fbxdw) -------------------
# `name-collisions.sh` carried the OLD eight-family list, so a `DEC-`/`IMPL-` name never
# entered `defined_ids` and the class-1 ambiguity this script exists to catch went
# unreported for those families — two decision areas could both define `DEC-SEAM-1` and the
# corpus-wide name clash was invisible.

@test "id-family (name-collisions): the same DEC- name defined in two sets is a class-1 FAIL" {
  A="$BATS_TEST_TMPDIR/dca"
  Bd="$BATS_TEST_TMPDIR/dcb"
  mkdir -p "$A" "$Bd"
  printf '# A\n### `DEC-SEAM-1` <!-- uuid: aaaaaaaa-6666-4666-8666-666666666666 --> — a decision A owns.\n' >"$A/README.md"
  printf '# B\n### `DEC-OTHER-1` <!-- uuid: bbbbbbbb-6666-4666-8666-666666666666 --> — a decision B owns.\n### `DEC-SEAM-1` <!-- uuid: bbbbbbbb-7777-4777-8777-777777777777 --> — a DIFFERENT decision B owns.\n' >"$Bd/README.md"
  cites_by_uuid "$A" 'DEC-OTHER-1' 'b/docs/decisions' 'bbbbbbbb-6666-4666-8666-666666666666'
  run name-collisions "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL ambiguous ID name: DEC-SEAM-1'
}

@test "id-family (name-collisions): the same IMPL- name defined in two sets is a class-1 FAIL" {
  A="$BATS_TEST_TMPDIR/ica"
  Bd="$BATS_TEST_TMPDIR/icb"
  mkdir -p "$A" "$Bd"
  printf '# A\n### `IMPL-1` <!-- uuid: aaaaaaaa-8888-4888-8888-888888888888 --> — a captured entry A owns.\n' >"$A/README.md"
  printf '# B\n### `IMPL-9` <!-- uuid: bbbbbbbb-8888-4888-8888-888888888888 --> — a captured entry B owns.\n### `IMPL-1` <!-- uuid: bbbbbbbb-9999-4999-8999-999999999999 --> — a DIFFERENT captured entry B owns.\n' >"$Bd/README.md"
  cites_by_uuid "$A" 'IMPL-9' 'b/docs/decisions' 'bbbbbbbb-8888-4888-8888-888888888888'
  run name-collisions "$A" "$Bd"
  [ "$status" -ne 0 ]
  echo "$output" | grep -q 'FAIL ambiguous ID name: IMPL-1'
}

@test "collisions: fewer than two sets is a usage error (exit 2)" {
  A="$BATS_TEST_TMPDIR/ca7"
  mkdir -p "$A"
  printf '# A\n- **`INV-1`** — a rule.\n' >"$A/invariants.md"
  run name-collisions "$A"
  [ "$status" -eq 2 ]
}

@test "corpus inter: the name-collision fixture reports its candidate" {
  C=$(corpus_inter_dir)
  [ -d "$C/name-collision" ] || skip "corpus not found at $C"
  run name-collisions "$C/owner" "$C/name-collision"
  [ "$status" -eq 0 ]
  echo "$output" | grep -q 'CANDIDATE .* asserts `owner-emit` beside its citation of INTF-SOURCE'
}

# --- Findings must be CANONICAL where they are written -------------------------
# See the matching block in tests/behavior-docs-intra-conformance.bats.

@test "canonical findings: reconcile-imports sorts a multi-location finding by path then line NUMERICALLY" {
  rec_owner
  RI="$BATS_TEST_TMPDIR/rcanon"
  mkdir -p "$RI"
  printf '# Readme\nfiller\ncites `INTF-SOURCE`\n' >"$RI/README.md"
  {
    for i in 1 2 3 4 5 6 7 8; do echo "filler $i"; done
    echo "nine cites \`INTF-SOURCE\`"
    echo "ten cites \`INTF-SOURCE\`"
  } >"$RI/interfaces.md"
  run reconcile-imports "$RO" "$RI"
  [ "$status" -ne 0 ]
  echo "$output" | grep -qF 'INTF-SOURCE (README.md:3 interfaces.md:9 interfaces.md:10)' || {
    echo "location list is not canonical; got:"
    echo "$output" | grep 'INTF-SOURCE'
    false
  }
}

@test "canonical findings: name-collisions dedupes and sorts the cited-ID list" {
  # A block citing one owner ID twice used to emit it twice, in text order
  # ("INTF-CLI INTF-CLI INV-EVT-2"), so the finding string was not canonical.
  A="$BATS_TEST_TMPDIR/cdedupe-a"
  Bd="$BATS_TEST_TMPDIR/cdedupe-b"
  mkdir -p "$A" "$Bd"
  cat >"$Bd/interfaces.md" <<'MD'
# Owner
- **`INTF-CLI`** — operator commands; the push affordance is `source-push <json>`.
- **`INV-EVT-2`** — listeners are idempotent.
MD
  # INTF-CLI is cited TWICE and appears BEFORE INV-EVT-2 in the text, so an
  # appearance-order list would read "INTF-CLI INTF-CLI INV-EVT-2".
  cat >"$A/interfaces.md" <<'MD'
# Implementer
- **`INTF-ZR-CLI`** — the push path is `owner-emit <json>`, an `INTF-CLI`
  subcommand; it is deduped per `INV-EVT-2` like any other `INTF-CLI` event.
MD
  run name-collisions "$A" "$Bd"
  [ "$status" -eq 0 ]
  echo "$output" | grep -qF 'citation of INTF-CLI INV-EVT-2 ' || {
    echo "cited-ID list is not deduped/sorted; got:"
    echo "$output" | grep CANDIDATE
    false
  }
}

@test "canonical findings: inter scripts are byte-identical under any ambient locale" {
  C=$(corpus_inter_dir)
  [ -d "$C/owner" ] || skip "corpus not found at $C"
  for pair in "resolve-imports $C/owner $C/aligned" "reconcile-imports $C/owner $C/undeclared-citation" "name-collisions $C/owner $C/name-collision"; do
    # shellcheck disable=SC2086  # deliberate word splitting: the tuple is the argv
    set -- $pair
    a="$BATS_TEST_TMPDIR/$1.c"
    b="$BATS_TEST_TMPDIR/$1.utf8"
    env LC_ALL=C "$@" >"$a" 2>&1 || true
    env LC_ALL=en_US.UTF-8 LC_COLLATE=en_US.UTF-8 "$@" >"$b" 2>&1 || true
    diff "$a" "$b"
  done
}
