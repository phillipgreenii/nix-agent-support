#!/usr/bin/env bats
# bats file_tags=type:unit
# scripts/measure-drain-context.sh over SYNTHETIC transcripts (tests/fixtures/
# measure-drain-context/), with hand-computed expected numbers. jq only.
#
# MDC_SCRIPT and MDC_FIXTURES may be set by the nix check; they default to the
# in-tree paths.

setup() {
  SCRIPT="${MDC_SCRIPT:-$BATS_TEST_DIRNAME/../scripts/measure-drain-context.sh}"
  FIX="${MDC_FIXTURES:-$BATS_TEST_DIRNAME/fixtures/measure-drain-context}"
}

@test "two claims: every point is the hand-computed value; sidechain messages are ignored" {
  run bash "$SCRIPT" "$FIX/two-claims.jsonl"
  [ "$status" -eq 0 ]
  [ "$output" = "harness=1000
C1=3000
C2=3500
D1=4500
C3=8000
bead1_delta=4500" ]
}

@test "one claim: C3 and bead1_delta are none" {
  run bash "$SCRIPT" "$FIX/one-claim.jsonl"
  [ "$status" -eq 0 ]
  [[ "$output" == *"C1=3000"* ]]
  [[ "$output" == *"C2=3500"* ]]
  [[ "$output" == *"D1=none"* ]]
  [[ "$output" == *"C3=none"* ]]
  [[ "$output" == *"bead1_delta=none"* ]]
}

@test "--per-bead prints the delta of each reference read and the totals" {
  run bash "$SCRIPT" "$FIX/two-claims.jsonl" --per-bead
  [ "$status" -eq 0 ]
  [[ "$output" == *"bead 1 read /example/pb/skills/drain-one/references/rules.md delta=2000"* ]]
  [[ "$output" == *"bead 1 total_read_delta=2000 total_subagent_delta=0"* ]]
  [[ "$output" == *"bead 2 total_read_delta=0 total_subagent_delta=0"* ]]
}

@test "--reads-before-mutations passes when the skill and the reference precede the mutation" {
  run bash "$SCRIPT" "$FIX/mutations-ok.jsonl" --reads-before-mutations
  [ "$status" -eq 0 ]
  [[ "$output" != *violation* ]]
}

@test "--reads-before-mutations reports each violation and exits 1 (a later Read and a sidechain mutation do not count)" {
  run bash "$SCRIPT" "$FIX/mutations-violation.jsonl" --reads-before-mutations
  [ "$status" -eq 1 ]
  [[ "$output" == *"violation lifecycle-skill 0"* ]]
  [[ "$output" == *"violation escalate 0"* ]]
  [[ "$output" == *"violation release-or-close 0"* ]]
  [[ "$output" != *"violation park-or-defer"* ]]
}

@test "negative control: a mutant fixture whose Read is moved before the mutation passes the escalate class" {
  local m="$BATS_TEST_TMPDIR/mutant.jsonl"
  { sed -n 1p "$FIX/mutations-violation.jsonl"; sed -n 3p "$FIX/mutations-violation.jsonl"; sed -n 2p "$FIX/mutations-violation.jsonl"; } >"$m"
  run bash "$SCRIPT" "$m" --reads-before-mutations
  [ "$status" -eq 1 ]
  [[ "$output" != *"violation escalate"* ]]
  [[ "$output" == *"violation release-or-close"* ]]
}

@test "release-or-close: a release that adds a label is still flagged" {
  run bash "$SCRIPT" "$FIX/release-with-label.jsonl" --reads-before-mutations
  [ "$status" -eq 1 ]
  [[ "$output" == *"violation release-or-close 1"* ]]
}

@test "release-or-close: a pure release that only clears the claim is exempt" {
  run bash "$SCRIPT" "$FIX/release-pure.jsonl" --reads-before-mutations
  [ "$status" -eq 0 ]
  [[ "$output" != *violation* ]]
}

@test "release-or-close: a close after a landing verification since the last claim is exempt (the verb takes a sha, not a bead id)" {
  run bash "$SCRIPT" "$FIX/close-verified.jsonl" --reads-before-mutations
  [ "$status" -eq 0 ]
  [[ "$output" != *violation* ]]
}

@test "release-or-close: a verification before the last claim does not cover a later close" {
  run bash "$SCRIPT" "$FIX/close-unverified.jsonl" --reads-before-mutations
  [ "$status" -eq 1 ]
  [[ "$output" == *"violation release-or-close 3"* ]]
}

@test "reference reads: a Bash cat of the reference file counts as the Read" {
  run bash "$SCRIPT" "$FIX/read-via-cat.jsonl" --reads-before-mutations
  [ "$status" -eq 0 ]
  [[ "$output" != *violation* ]]
}

@test "reference reads: a Bash command that only searches for the file name is still a skip" {
  run bash "$SCRIPT" "$FIX/dep-no-read.jsonl" --reads-before-mutations
  [ "$status" -eq 1 ]
  [[ "$output" == *"violation human-or-dep 2"* ]]
}

@test "an unreadable transcript is a usage error (exit 2)" {
  run bash "$SCRIPT" "$FIX/does-not-exist.jsonl"
  [ "$status" -eq 2 ]
}

@test "the committed script and fixtures name no session id, home path or user identifier" {
  run grep -rEn '/Users/|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' "$SCRIPT" "$FIX"
  [ "$status" -eq 1 ]
}
