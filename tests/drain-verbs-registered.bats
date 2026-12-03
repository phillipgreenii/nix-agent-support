#!/usr/bin/env bats
# bats file_tags=type:unit
# Every `pb drain <word>` the plugin markdown cites MUST be registered in BOTH approver
# layers: the command registry (packages/claude-extended-tool-approver/internal/cmddesc/
# registry_pb.go, the drain group) and the live hook rule (internal/rules/pb/pb.go, a
# `"drain <word>"` key of the leaves table). A negative control per layer proves the
# check bites. It checks verbs, not flags: a new flag cited in prose is caught only by
# plugin-conformance (fenced commands) and the live evaluation of the approver.
#
# DVR_REPO (set by the nix check) is a tree holding claude-marketplace/ and the approver
# sources.

setup() {
  REPO="${DVR_REPO:-$BATS_TEST_DIRNAME/..}"
  REG="$REPO/packages/claude-extended-tool-approver/internal/cmddesc/registry_pb.go"
  RULE="$REPO/packages/claude-extended-tool-approver/internal/rules/pb/pb.go"
}

# cited_words <marketplace-dir>: the distinct <word> of every `pb drain <word>` token.
cited_words() {
  grep -rhoE 'pb drain [a-z][a-z-]*' "$1" --include='*.md' | sed 's/^pb drain //' | sort -u
}

# registry_words <file>: the leaf names of the drain group of the command registry.
registry_words() {
  sed -n -E '/"drain": pbGroup\("drain"/,/^[[:space:]]{2}\}\),$/p' "$1" | grep -oE '^[[:space:]]{3}"[a-z][a-z-]*":' | sed -E -e 's/^[[:space:]]+"//' -e 's/":$//'
}

# rule_words <file>: the `"drain <word>"` keys of the live rule's leaves table.
rule_words() {
  grep -oE '^[[:space:]]"drain [a-z][a-z-]*":' "$1" | sed -e 's/^[[:space:]]"drain //' -e 's/":$//'
}

# missing <layer-words-file> <cited-words-file>: cited words not in the layer.
missing() { comm -13 <(sort -u "$1") <(sort -u "$2"); }

@test "the cited verbs are non-empty and both layers expose verbs" {
  cited_words "$REPO/claude-marketplace" >"$BATS_TEST_TMPDIR/cited"
  registry_words "$REG" >"$BATS_TEST_TMPDIR/reg"
  rule_words "$RULE" >"$BATS_TEST_TMPDIR/rule"
  [ "$(wc -l <"$BATS_TEST_TMPDIR/cited")" -ge 3 ]
  [ "$(wc -l <"$BATS_TEST_TMPDIR/reg")" -ge 4 ]
  [ "$(wc -l <"$BATS_TEST_TMPDIR/rule")" -ge 4 ]
}

@test "every cited pb drain verb is registered in the command registry" {
  cited_words "$REPO/claude-marketplace" >"$BATS_TEST_TMPDIR/cited"
  registry_words "$REG" >"$BATS_TEST_TMPDIR/reg"
  run missing "$BATS_TEST_TMPDIR/reg" "$BATS_TEST_TMPDIR/cited"
  [ -z "$output" ]
}

@test "every cited pb drain verb is a live-hook rule leaf" {
  cited_words "$REPO/claude-marketplace" >"$BATS_TEST_TMPDIR/cited"
  rule_words "$RULE" >"$BATS_TEST_TMPDIR/rule"
  run missing "$BATS_TEST_TMPDIR/rule" "$BATS_TEST_TMPDIR/cited"
  [ -z "$output" ]
}

@test "negative control, registry layer: a cited verb dropped from the registry is reported" {
  cited_words "$REPO/claude-marketplace" >"$BATS_TEST_TMPDIR/cited"
  grep -v '"release": pbLeaf' "$REG" >"$BATS_TEST_TMPDIR/reg.go"
  registry_words "$BATS_TEST_TMPDIR/reg.go" >"$BATS_TEST_TMPDIR/reg"
  run missing "$BATS_TEST_TMPDIR/reg" "$BATS_TEST_TMPDIR/cited"
  [[ "$output" == *release* ]]
}

@test "negative control, rule layer: a cited verb dropped from the leaves table is reported" {
  cited_words "$REPO/claude-marketplace" >"$BATS_TEST_TMPDIR/cited"
  grep -v '^[[:space:]]"drain release":' "$RULE" >"$BATS_TEST_TMPDIR/pb.go"
  rule_words "$BATS_TEST_TMPDIR/pb.go" >"$BATS_TEST_TMPDIR/rule"
  run missing "$BATS_TEST_TMPDIR/rule" "$BATS_TEST_TMPDIR/cited"
  [[ "$output" == *release* ]]
}

@test "negative control, prose layer: a new unregistered verb in markdown is reported" {
  mkdir -p "$BATS_TEST_TMPDIR/mp"
  printf 'Run `pb drain frobnicate --bead x`.\n' >"$BATS_TEST_TMPDIR/mp/a.md"
  cited_words "$BATS_TEST_TMPDIR/mp" >"$BATS_TEST_TMPDIR/cited"
  registry_words "$REG" >"$BATS_TEST_TMPDIR/reg"
  run missing "$BATS_TEST_TMPDIR/reg" "$BATS_TEST_TMPDIR/cited"
  [ "$output" = "frobnicate" ]
}
