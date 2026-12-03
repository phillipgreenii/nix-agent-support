#!/usr/bin/env bats
# bats file_tags=type:unit
# A skill-less agent cannot invoke beads-lifecycle, so a definition whose `tools:` has
# Bash and no Skill and whose text contains --claim, --assignee or in_progress MUST state
# B-1, B-2 and --actor in its own text. Checked over agents/*.md of every plugin, with
# a violating and a conforming fixture.
#
# SLA_REPO (set by the nix check) is a tree holding claude-marketplace/.

setup() {
  MP="${SLA_REPO:-$BATS_TEST_DIRNAME/..}/claude-marketplace"
}

# violations <dir>: agent definitions that break the rule, one path per line.
violations() {
  local f tools
  for f in "$1"/*/agents/*.md; do
    [ -f "$f" ] || continue
    tools="$(grep -m1 -E '^tools:' "$f" || true)"
    [[ $tools == *Bash* ]] || continue
    [[ $tools != *Skill* ]] || continue
    grep -qE -- '--claim|--assignee|in_progress' "$f" || continue
    if ! grep -qF 'B-1' "$f" || ! grep -qF 'B-2' "$f" || ! grep -qF -- '--actor' "$f"; then
      printf '%s\n' "$f"
    fi
  done
}

@test "the real agent definitions conform, and the scan saw agents" {
  n="$(ls "$MP"/*/agents/*.md | wc -l)"
  [ "$n" -ge 5 ]
  run violations "$MP"
  [ -z "$output" ]
}

@test "negative control: a Bash-only agent that claims without B-1, B-2 and --actor is reported" {
  mkdir -p "$BATS_TEST_TMPDIR/p/agents"
  printf -- '---\nname: x\ntools: Bash, Read\n---\nRun bd update --claim to take it.\n' >"$BATS_TEST_TMPDIR/p/agents/x.md"
  run violations "$BATS_TEST_TMPDIR"
  [[ "$output" == *"p/agents/x.md" ]]
}

@test "positive control: the same agent stating B-1, B-2 and --actor conforms" {
  mkdir -p "$BATS_TEST_TMPDIR/p/agents"
  printf -- '---\nname: x\ntools: Bash, Read\n---\nRun bd update --claim --actor ID. B-1 B-2 apply.\n' >"$BATS_TEST_TMPDIR/p/agents/x.md"
  run violations "$BATS_TEST_TMPDIR"
  [ -z "$output" ]
}

@test "positive control: an agent with the Skill tool, or without Bash, is out of scope" {
  mkdir -p "$BATS_TEST_TMPDIR/p/agents"
  printf -- '---\ntools: Bash, Skill\n---\nbd update --claim\n' >"$BATS_TEST_TMPDIR/p/agents/a.md"
  printf -- '---\ntools: Read\n---\nbd update --claim\n' >"$BATS_TEST_TMPDIR/p/agents/b.md"
  run violations "$BATS_TEST_TMPDIR"
  [ -z "$output" ]
}
