#!/usr/bin/env bats
# bats file_tags=type:unit
# scripts/check-drain-context-budget.sh over the committed table and over fixtures
# (padded copy, 1-byte ceiling, missing file, short table, empty reason).
#
# DCB_REPO (set by the nix check) is a tree holding the budgeted files; it defaults to
# the repository containing this file.

setup() {
  REPO="${DCB_REPO:-$BATS_TEST_DIRNAME/..}"
  SCRIPT="${DCB_SCRIPT:-$BATS_TEST_DIRNAME/../scripts/check-drain-context-budget.sh}"
  TABLE="${DCB_TABLE_FILE:-$REPO/scripts/drain-context-budget.table}"
  FIX="$BATS_TEST_TMPDIR/fix"
  mkdir -p "$FIX"
}

# make_fixture N: N files of 100 bytes each (a.md ... ) and a table of N rows.
make_fixture() {
  local n="$1" i
  : >"$FIX/table"
  for i in $(seq 1 "$n"); do
    head -c 100 /dev/zero | tr '\0' x >"$FIX/f$i.md"
    printf 'f%s.md | 150 | 50 | 100 | ratchet | purpose %s\n' "$i" "$i" >>"$FIX/table"
  done
}

run_fixture() {
  DCB_ROOT="$FIX" DCB_TABLE="$FIX/table" run bash "$SCRIPT"
}

@test "the committed table passes on the real tree and lists at least 7 rows" {
  DCB_ROOT="$REPO" DCB_TABLE="$TABLE" run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  [[ "$output" == "ok: "* ]]
  n="$(grep -vc '^#' "$TABLE")"
  [ "$n" -ge 7 ]
}

@test "every committed row has a non-empty reason and purpose" {
  while IFS='|' read -r _ _ _ _ r u; do
    r="$(echo "$r" | tr -d ' ')"
    u="$(echo "$u" | tr -d ' ')"
    [ -n "$r" ]
    [ -n "$u" ]
  done < <(grep -v '^#' "$TABLE" | grep -v '^$')
}

@test "a fixture within budget passes" {
  make_fixture 7
  run_fixture
  [ "$status" -eq 0 ]
}

@test "negative control: a padded copy fails and names the file" {
  make_fixture 7
  head -c 200 /dev/zero | tr '\0' x >"$FIX/f3.md"
  run_fixture
  [ "$status" -eq 1 ]
  [[ "$output" == *"f3.md"*"exceeds its ceiling 150"* ]]
}

@test "negative control: a 1-byte ceiling fails" {
  make_fixture 7
  sed -i.bak 's/^f2.md | 150/f2.md | 1/' "$FIX/table"
  run_fixture
  [ "$status" -eq 1 ]
  [[ "$output" == *"f2.md"* ]]
}

@test "negative control: a missing file fails loudly" {
  make_fixture 7
  rm "$FIX/f5.md"
  run_fixture
  [ "$status" -eq 1 ]
  [[ "$output" == *"f5.md"*"missing"* ]]
}

@test "negative control: a file under its min fails" {
  make_fixture 7
  head -c 10 /dev/zero | tr '\0' x >"$FIX/f1.md"
  run_fixture
  [ "$status" -eq 1 ]
  [[ "$output" == *"under its minimum"* ]]
}

@test "negative control: a table with 6 rows fails" {
  make_fixture 6
  run_fixture
  [ "$status" -eq 1 ]
  [[ "$output" == *"at least 7"* ]]
}

@test "negative control: a ceiling above the target with an empty reason fails" {
  make_fixture 7
  sed -i.bak 's/^f4.md | 150 | 50 | 100 | ratchet/f4.md | 150 | 50 | 100 |/' "$FIX/table"
  run_fixture
  [ "$status" -eq 1 ]
  [[ "$output" == *"f4.md"*"empty reason"* ]]
}

@test "the real table fails when a real file is padded past its ceiling (copy of the tree)" {
  make_fixture 0
  mkdir -p "$FIX/tree"
  while IFS='|' read -r p _; do
    p="$(echo "$p" | tr -d ' ')"
    mkdir -p "$FIX/tree/$(dirname "$p")"
    cp "$REPO/$p" "$FIX/tree/$p"
  done < <(grep -v '^#' "$TABLE" | grep -v '^$')
  chmod -R u+w "$FIX/tree"
  head -c 1000 /dev/zero | tr '\0' x >>"$FIX/tree/claude-marketplace/pb/skills/drain-one/SKILL.md"
  DCB_ROOT="$FIX/tree" DCB_TABLE="$TABLE" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"drain-one/SKILL.md"*"exceeds its ceiling"* ]]
}
