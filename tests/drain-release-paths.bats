#!/usr/bin/env bats
# bats file_tags=type:unit
# scripts/check-drain-release-paths.sh: every `--assignee ""` release line in the
# drain artifacts carries a release-site marker. Runs on the real tree and on
# named mutant copies that must fail.
#
# DRP_REPO (set by the nix check) is a tree holding claude-marketplace/pb; it
# defaults to the repository containing this file.

setup() {
  REPO="${DRP_REPO:-$BATS_TEST_DIRNAME/..}"
  SCRIPT="${DRP_SCRIPT:-$BATS_TEST_DIRNAME/../scripts/check-drain-release-paths.sh}"
  MUT="$BATS_TEST_TMPDIR/tree"
  mkdir -p "$MUT/claude-marketplace/pb/commands" "$MUT/claude-marketplace/pb/skills"
  cp -R "$REPO/claude-marketplace/pb/skills/drain-one" "$REPO/claude-marketplace/pb/skills/drain-stuck" "$MUT/claude-marketplace/pb/skills/"
  cp "$REPO/claude-marketplace/pb/commands/drain-beads.md" "$MUT/claude-marketplace/pb/commands/"
  chmod -R u+w "$MUT"
}

@test "the real tree: all twelve release sites carry a valid marker" {
  DRP_ROOT="$REPO" run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  [[ "$output" == "ok: 12 release sites"* ]]
}

@test "the markers number exactly twelve and exist only in the three drain paths" {
  run grep -rc 'release-site:' "$REPO/claude-marketplace" --include='*.md'
  total=0
  while IFS=: read -r f c; do
    [ "$c" -gt 0 ] || continue
    case "$f" in
      */pb/commands/drain-beads.md | */pb/skills/drain-one/* | */pb/skills/drain-stuck/*) total=$((total + c)) ;;
      *) echo "unexpected marker in $f" >&2; return 1 ;;
    esac
  done <<<"$output"
  [ "$total" -eq 12 ]
}

@test "mutant: a marker removed from a stuck-exit site fails naming the file" {
  f="$MUT/claude-marketplace/pb/skills/drain-stuck/references/defer-on-event.md"
  grep -v 'release-site:' "$f" >"$f.new"
  mv "$f.new" "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"defer-on-event.md"*"without a release-site marker"* ]]
}

@test "mutant: a marker inside a fence fails" {
  f="$MUT/claude-marketplace/pb/skills/drain-stuck/references/defer-on-event.md"
  sed -i.bak 's|^   ```bash$|   ```bash\n   <!-- release-site: stuck-exit -->|' "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"inside a fenced block"* ]]
}

@test "mutant: a pre-isolation marker outside the drain-beads command fails" {
  f="$MUT/claude-marketplace/pb/skills/drain-stuck/references/defer-on-event.md"
  sed -i.bak 's|release-site: stuck-exit|release-site: pre-isolation|' "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"pre-isolation"*"only in the drain-beads command"* ]]
}

@test "mutant: a summary marker outside an Outcomes section fails" {
  f="$MUT/claude-marketplace/pb/skills/drain-stuck/references/defer-on-event.md"
  sed -i.bak 's|release-site: stuck-exit|release-site: summary|' "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"summary"*"Outcomes"* ]]
}

@test "mutant: a commented marker whose section has no comment fails" {
  f="$MUT/claude-marketplace/pb/skills/drain-stuck/references/defer-on-event.md"
  sed -i.bak -e 's|comment|note|g' -e 's|pb drain reclaim|pb drain reclam|g' -e 's|release-site: stuck-exit|release-site: commented|' "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"commented"* ]]
}

@test "mutant: 'leave it parked' near a release in another file fails; the dated allow row covers only drain-beads" {
  f="$MUT/claude-marketplace/pb/skills/drain-stuck/references/defer-on-event.md"
  sed -i.bak 's|--actor "ID"$|--actor "ID" # leave it parked|' "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"leave it parked"* ]]
}

@test "an empty root is a liveness failure (exit 2), never a silent pass" {
  mkdir -p "$BATS_TEST_TMPDIR/empty"
  DRP_ROOT="$BATS_TEST_TMPDIR/empty" run bash "$SCRIPT"
  [ "$status" -eq 2 ]
}

@test "mutant: a support-request release line without its marker fails" {
  f="$MUT/claude-marketplace/pb/skills/drain-one/references/respond.md"
  grep -v 'release-site:' "$f" >"$f.new"
  mv "$f.new" "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"respond.md"*"without a release-site marker"* ]]
}

@test "a support-request release line with the request-release marker passes" {
  f="$MUT/claude-marketplace/pb/skills/drain-one/references/respond.md"
  grep -q 'release-site: request-release' "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 0 ]
}

@test "mutant: an unknown kind on a support-request release line still fails" {
  f="$MUT/claude-marketplace/pb/skills/drain-one/references/respond.md"
  sed -i.bak 's|release-site: request-release|release-site: bogus-kind|' "$f"
  DRP_ROOT="$MUT" run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"unknown release-site kind 'bogus-kind'"* ]]
}
