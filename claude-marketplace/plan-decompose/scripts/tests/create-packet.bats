# bats file_tags=type:unit

SCRIPT="$(cd "$(dirname "$BATS_TEST_FILENAME")/.." && pwd)/create-packet.sh"

setup() {
  ORIG_PATH="$PATH"
  TEST_DIR="$(mktemp -d)"
  MOCK_BIN="$TEST_DIR/bin"
  mkdir -p "$MOCK_BIN"
  PATH="$MOCK_BIN:$PATH"
  BODY_FILE="$TEST_DIR/body.md"
  echo "packet body content" >"$BODY_FILE"
  ACCEPT_FILE="$TEST_DIR/acceptance.md"
  echo "criteria text" >"$ACCEPT_FILE"
  CALL_LOG="$TEST_DIR/bd-calls.log"
}

teardown() {
  PATH="$ORIG_PATH"
  rm -rf "$TEST_DIR"
}

# Writes a mock `bd` into $MOCK_BIN that logs every invocation's argv (one
# line per call, space-joined) to $CALL_LOG, prints $new_id on `bd create`,
# and exits 0 on `bd defer`. Any other subcommand is a hard test failure so
# a real `bd` call would never go unnoticed.
mock_bd() {
  local new_id="$1"
  cat >"$MOCK_BIN/bd" <<MOCK
#!$BASH
echo "\$@" >> "$CALL_LOG"
case "\$1" in
create)
  echo "$new_id"
  exit 0
  ;;
defer)
  exit 0
  ;;
*)
  echo "mock bd: unexpected invocation: \$*" >&2
  exit 99
  ;;
esac
MOCK
  chmod +x "$MOCK_BIN/bd"
}

@test "default call passes --no-inherit-labels and prints the new id" {
  mock_bd "xyz-1.5"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 0 ]
  [ "$output" = "xyz-1.5" ]
  create_call="$(grep '^create ' "$CALL_LOG")"
  [[ "$create_call" == *"--no-inherit-labels"* ]]
  [[ "$create_call" == *"--parent xyz-1"* ]]
}

@test "defer runs immediately after create, on the new id" {
  mock_bd "xyz-1.6"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 0 ]
  defer_call="$(grep '^defer ' "$CALL_LOG")"
  [ "$defer_call" = "defer xyz-1.6" ]
}

@test "--allow-inherit-labels omits --no-inherit-labels" {
  mock_bd "xyz-1.7"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria" --allow-inherit-labels
  [ "$status" -eq 0 ]
  create_call="$(grep '^create ' "$CALL_LOG")"
  [[ "$create_call" != *"--no-inherit-labels"* ]]
}

@test "--metadata and --label are passed through" {
  mock_bd "xyz-1.8"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria" --metadata '{"pd_curated_rev":"1"}' --label extra-label
  [ "$status" -eq 0 ]
  create_call="$(grep '^create ' "$CALL_LOG")"
  [[ "$create_call" == *'--metadata {"pd_curated_rev":"1"}'* ]]
  [[ "$create_call" == *"--labels extra-label,has-acceptance-criteria"* ]]
}

@test "default call labels the packet has-acceptance-criteria" {
  mock_bd "xyz-1.9"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 0 ]
  create_call="$(grep '^create ' "$CALL_LOG")"
  [[ "$create_call" == *"--labels has-acceptance-criteria"* ]]
}

@test "an explicit has-acceptance-criteria label is not duplicated" {
  mock_bd "xyz-1.10"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria" --label has-acceptance-criteria
  [ "$status" -eq 0 ]
  create_call="$(grep '^create ' "$CALL_LOG")"
  [[ "$create_call" == *"--labels has-acceptance-criteria --"* || "$create_call" == *"--labels has-acceptance-criteria" ]]
  [[ "$create_call" != *"has-acceptance-criteria,has-acceptance-criteria"* ]]
}

@test "--actor reaches BOTH bd create and bd defer" {
  mock_bd "xyz-1.11"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria" --actor "sess-123-plan-decomposer"
  [ "$status" -eq 0 ]
  [ "$output" = "xyz-1.11" ]
  create_call="$(grep '^create ' "$CALL_LOG")"
  defer_call="$(grep '^defer ' "$CALL_LOG")"
  [[ "$create_call" == *"--actor sess-123-plan-decomposer"* ]]
  [ "$defer_call" = "defer xyz-1.11 --actor sess-123-plan-decomposer" ]
}

@test "without --actor, neither bd call carries an --actor flag" {
  mock_bd "xyz-1.12"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 0 ]
  [[ "$(cat "$CALL_LOG")" != *"--actor"* ]]
}

@test "--actor without a value is a usage error" {
  run "$SCRIPT" --parent xyz-1 --actor
  [ "$status" -eq 2 ]
  [[ "$output" == *"--actor requires a value"* ]]
}

@test "--acceptance-file reads acceptance text from a file" {
  mock_bd "xyz-1.9"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance-file "$ACCEPT_FILE"
  [ "$status" -eq 0 ]
  create_call="$(grep '^create ' "$CALL_LOG")"
  [[ "$create_call" == *"--acceptance criteria text"* ]]
}

@test "passing both --acceptance and --acceptance-file is a usage error" {
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "x" --acceptance-file "$ACCEPT_FILE"
  [ "$status" -eq 2 ]
  [[ "$output" == *"exactly one of --acceptance / --acceptance-file"* ]]
}

@test "passing neither --acceptance nor --acceptance-file is a usage error" {
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE"
  [ "$status" -eq 2 ]
  [[ "$output" == *"--acceptance / --acceptance-file is required"* ]]
}

@test "missing --parent is a usage error" {
  run "$SCRIPT" --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 2 ]
  [[ "$output" == *"--parent is required"* ]]
}

@test "missing --title is a usage error" {
  run "$SCRIPT" --parent xyz-1 --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 2 ]
  [[ "$output" == *"--title is required"* ]]
}

@test "a nonexistent --body-file is a usage error" {
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$TEST_DIR/missing.md" --acceptance "criteria"
  [ "$status" -eq 2 ]
  [[ "$output" == *"--body-file not found"* ]]
}

@test "a nonexistent --acceptance-file is a usage error" {
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance-file "$TEST_DIR/missing.md"
  [ "$status" -eq 2 ]
  [[ "$output" == *"--acceptance-file not found"* ]]
}

@test "an unknown option is a usage error" {
  run "$SCRIPT" --bogus
  [ "$status" -eq 2 ]
  [[ "$output" == *"unknown option"* ]]
}

@test "--help exits 0 and prints usage" {
  run "$SCRIPT" --help
  [ "$status" -eq 0 ]
  [[ "$output" == *"Usage:"* ]]
  [[ "$output" == *"create-packet.sh"* ]]
}

@test "bd not on PATH is a clear error" {
  # A PATH holding only what the script needs, never bd (the host /usr/bin
  # may not exist or hold bash, e.g. on NixOS).
  mkdir "$TEST_DIR/tools"
  for t in bash env dirname cat awk; do ln -s "$(command -v $t)" "$TEST_DIR/tools/$t"; done
  # shellcheck disable=SC2123
  PATH="$TEST_DIR/tools"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 1 ]
  [[ "$output" == *"bd not found on PATH"* ]]
}

@test "a failing bd create call is a clear error" {
  printf '#!%s\n' "$BASH" >"$MOCK_BIN/bd"
  cat >>"$MOCK_BIN/bd" <<'MOCK'
echo "mock bd: simulated create failure" >&2
exit 1
MOCK
  chmod +x "$MOCK_BIN/bd"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 1 ]
  [[ "$output" == *"bd create failed"* ]]
}

@test "a failing bd defer call is reported with the already-created id" {
  printf '#!%s\n' "$BASH" >"$MOCK_BIN/bd"
  cat >>"$MOCK_BIN/bd" <<'MOCK'
case "$1" in
create)
  echo "xyz-1.10"
  exit 0
  ;;
defer)
  echo "mock bd: simulated defer failure" >&2
  exit 1
  ;;
esac
MOCK
  chmod +x "$MOCK_BIN/bd"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  [ "$status" -eq 1 ]
  [[ "$output" == *"bd defer xyz-1.10 failed"* ]]
  [[ "$output" == *"xyz-1.10 was created but is NOT held"* ]]
}

# --- acceptance guard (lib/acceptance-guard.bash; speedup plan P5) -----------

@test "guard: a body repeating 2+ whole acceptance lines is refused with exit 3 and no bd call" {
  mock_bd "xyz-1.20"
  printf 'Objective: do the thing\n\n- [ ] first criterion\n- [ ] second criterion\n' >"$BODY_FILE"
  printf -- '- [ ] first criterion\n- [ ] second criterion\n' >"$ACCEPT_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance-file "$ACCEPT_FILE"
  [ "$status" -eq 3 ]
  [[ "$output" == *"first criterion"* ]]
  [[ "$output" == *"second criterion"* ]]
  [ ! -e "$CALL_LOG" ]
}

@test "guard: a duplicated block is refused when acceptance is passed inline" {
  mock_bd "xyz-1.21"
  printf 'intro\n  first criterion  \nsecond criterion\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "$(printf '[ ] first criterion\n[ ] second criterion')"
  [ "$status" -eq 3 ]
  [ ! -e "$CALL_LOG" ]
}

@test "guard: ONE matching acceptance line passes" {
  mock_bd "xyz-1.22"
  printf 'Binding decision:\nuse the flag\nmore text\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "$(printf -- '- [ ] use the flag\n- [ ] something else entirely')"
  [ "$status" -eq 0 ]
  [ "$output" = "xyz-1.22" ]
}

@test "guard: the same acceptance line repeated twice in the body is still ONE match" {
  mock_bd "xyz-1.23"
  printf 'use the flag\nuse the flag\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "$(printf -- '- [ ] use the flag\n- [ ] other')"
  [ "$status" -eq 0 ]
}

@test "guard: an Acceptance criteria heading followed by a checklist is refused with exit 3" {
  mock_bd "xyz-1.24"
  printf '## Objective\n\nx\n\n## Acceptance criteria\n\n- [ ] something verifiable\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "unrelated text"
  [ "$status" -eq 3 ]
  [[ "$output" == *"Acceptance criteria"* ]]
  [[ "$output" == *"something verifiable"* ]]
  [ ! -e "$CALL_LOG" ]
}

@test "guard: a numbered bold heading followed by a checklist is refused" {
  mock_bd "xyz-1.25"
  printf '7. **Acceptance criteria:**\n   - [x] done thing\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "unrelated text"
  [ "$status" -eq 3 ]
}

@test "guard: an Acceptance criteria heading with no checklist before the next heading passes" {
  mock_bd "xyz-1.26"
  printf '## Acceptance criteria\n\nsee the acceptance field\n\n## Validation\n\n- [ ] run the thing\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "unrelated text"
  [ "$status" -eq 0 ]
}

@test "guard: the guard runs before the bd-on-PATH check" {
  # A PATH with awk (the guard needs it) but without bd.
  mkdir "$TEST_DIR/tools"
  for t in bash env dirname cat awk; do ln -s "$(command -v $t)" "$TEST_DIR/tools/$t"; done
  # shellcheck disable=SC2123
  PATH="$TEST_DIR/tools"
  printf -- '- [ ] a\n- [ ] b\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "$(printf -- '- [ ] a\n- [ ] b')"
  [ "$status" -eq 3 ]
}

@test "guard: an awk failure never passes the guard: hard error, no bd call" {
  mock_bd "xyz-1.30"
  printf '#!%s\nexit 2\n' "$BASH" >"$MOCK_BIN/awk"
  chmod +x "$MOCK_BIN/awk"
  printf -- '- [ ] a\n- [ ] b\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "$(printf -- '- [ ] a\n- [ ] b')"
  [ "$status" -eq 1 ]
  [[ "$output" == *"acceptance guard"* ]]
  [ ! -e "$CALL_LOG" ]
}

@test "guard: awk missing from PATH never passes the guard" {
  mock_bd "xyz-1.31"
  # Only bash-adjacent basics and the mock bd: a tools dir WITHOUT awk.
  mkdir "$TEST_DIR/tools"
  for t in dirname cat; do ln -s "$(command -v $t)" "$TEST_DIR/tools/$t"; done
  ln -s "$(command -v bash)" "$TEST_DIR/tools/bash"
  saved_path="$PATH"
  PATH="$MOCK_BIN:$TEST_DIR/tools"
  run "$BASH" "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "criteria"
  PATH="$saved_path"
  [ "$status" -eq 1 ]
  [[ "$output" == *"acceptance guard"* ]]
  [ ! -e "$CALL_LOG" ]
}

@test "guard: generic acceptance lines (fences, rules) shared with the body do not refuse" {
  mock_bd "xyz-1.32"
  printf 'obj\n```\n---\nreal criterion\n```\n---\n' >"$BODY_FILE"
  run "$SCRIPT" --parent xyz-1 --title "a packet" --body-file "$BODY_FILE" --acceptance "$(printf -- '```\n---\n- [ ] real criterion\n- [ ] another real criterion\n```\n---')"
  [ "$status" -eq 0 ]
  [ "$output" = "xyz-1.32" ]
}
