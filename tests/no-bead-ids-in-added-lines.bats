#!/usr/bin/env bats
# bats file_tags=type:unit
# scripts/check-no-bead-ids-in-added-lines.sh: stdin mode over synthetic diffs, and the
# --cached and --range modes over a throwaway git repository. Ids are built by
# concatenation so this file never contains one; fixtures otherwise use example-* ids.

if [[ -z ${GFH_LIB:-} ]]; then
  echo "GFH_LIB is not set: commit via the run-unit-tests hook, run under the workspace .envrc (direnv, or direnv exec <workspace-root> ...), or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
  exit 1
fi
# shellcheck disable=SC1090
source "$GFH_LIB"

teardown() {
  gfh_teardown
}

setup() {
  gfh_setup "no-bead-ids"
  SCRIPT="${NBI_SCRIPT:-$BATS_TEST_DIRNAME/../scripts/check-no-bead-ids-in-added-lines.sh}"
  ID="pg2""-abc12"
  ID2="tc""-xyz9.3"
  SCOPED="claude-marketplace/pb/skills/drain-one/SKILL.md"
}

diff_for() { # path added-text
  printf 'diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,0 +5,1 @@\n+%s\n' "$1" "$1" "$1" "$1" "$2"
}

@test "an added line with an id in a guarded markdown file fails and names file and line" {
  run bash -c "source /dev/null; printf '%s' \"\$D\" | bash '$SCRIPT' --stdin" _
  diff_for "$SCOPED" "see $ID for details" >"$BATS_TEST_TMPDIR/d"
  run bash "$SCRIPT" --stdin <"$BATS_TEST_TMPDIR/d"
  [ "$status" -eq 1 ]
  [[ "$output" == *"$SCOPED:5"*"$ID"* ]]
}

@test "a dotted child id also fails" {
  diff_for "claude-marketplace/beads-lifecycle/skills/beads-lifecycle/SKILL.md" "x $ID2 y" >"$BATS_TEST_TMPDIR/d"
  run bash "$SCRIPT" --stdin <"$BATS_TEST_TMPDIR/d"
  [ "$status" -eq 1 ]
}

@test "ordinary hyphenated words and example ids pass" {
  diff_for "$SCOPED" "drain-sc claim-next pre-land example-1 example-abc12 v2-x" >"$BATS_TEST_TMPDIR/d"
  run bash "$SCRIPT" --stdin <"$BATS_TEST_TMPDIR/d"
  [ "$status" -eq 0 ]
}

@test "an id in testdata or the golden corpus is out of scope and passes" {
  diff_for "packages/claude-extended-tool-approver/internal/goldencorpus/testdata/corpus.json" "$ID" >"$BATS_TEST_TMPDIR/d"
  run bash "$SCRIPT" --stdin <"$BATS_TEST_TMPDIR/d"
  [ "$status" -eq 0 ]
}

@test "an id in an unrelated markdown file is out of scope and passes" {
  diff_for "docs/adr/0001-something.md" "$ID" >"$BATS_TEST_TMPDIR/d"
  run bash "$SCRIPT" --stdin <"$BATS_TEST_TMPDIR/d"
  [ "$status" -eq 0 ]
}

@test "a removed line carrying an id is not judged (only added lines count)" {
  printf 'diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -5,1 +5,0 @@\n-old %s\n' "$SCOPED" "$SCOPED" "$SCOPED" "$SCOPED" "$ID" >"$BATS_TEST_TMPDIR/d"
  run bash "$SCRIPT" --stdin <"$BATS_TEST_TMPDIR/d"
  [ "$status" -eq 0 ]
}

@test "the new plan docs, scripts and bats are in scope" {
  for p in docs/guides/drain-beads-operations.md docs/drain-context-measurements.md scripts/check-drain-context-budget.sh tests/drain-pointers.bats; do
    diff_for "$p" "$ID" >"$BATS_TEST_TMPDIR/d"
    run bash "$SCRIPT" --stdin <"$BATS_TEST_TMPDIR/d"
    [ "$status" -eq 1 ]
  done
}

@test "--cached judges the staged diff of a real repository (renames disabled)" {
  r="$GFH_REPO"
  mkdir -p "$r/claude-marketplace/pb/skills/drain-one"
  printf 'clean\n' >"$r/$SCOPED"
  git -C "$r" add -A
  git -C "$r" commit -q -m base
  printf 'clean\nsee %s\n' "$ID" >"$r/$SCOPED"
  git -C "$r" add -A
  run bash -c "cd '$r' && bash '$SCRIPT' --cached"
  [ "$status" -eq 1 ]
  printf 'clean\nsee example-1\n' >"$r/$SCOPED"
  git -C "$r" add -A
  run bash -c "cd '$r' && bash '$SCRIPT' --cached"
  [ "$status" -eq 0 ]
}

@test "--range judges the branch diff against a base" {
  r="$GFH_REPO"
  base="$(git -C "$r" branch --show-current)"
  mkdir -p "$r/claude-marketplace/pb/skills/drain-one"
  printf 'clean\n' >"$r/$SCOPED"
  git -C "$r" add -A
  git -C "$r" commit -q -m base
  git -C "$r" checkout -q -b feature
  printf 'clean\nsee %s\n' "$ID" >"$r/$SCOPED"
  git -C "$r" commit -q -am change
  run bash -c "cd '$r' && bash '$SCRIPT' --range $base"
  [ "$status" -eq 1 ]
  git -C "$r" config pgii-integrate-branch.primaryBranch "$base"
  run bash -c "cd '$r' && bash '$SCRIPT' --land"
  [ "$status" -eq 1 ]
}

@test "no arguments is a usage error (exit 2)" {
  run bash "$SCRIPT"
  [ "$status" -eq 2 ]
}
