#!/usr/bin/env bats
# hermes-matrix-init puts no secret in argv. A recording `curl` stands in for the homeserver: it
# logs every argument vector, the request bodies given on stdin and the curl config files it is
# pointed at, and answers the Matrix calls the script makes. Every secret the script handled (a
# password in a body, a bearer token in a config) must be absent from every recorded argv. The
# behaviour itself is checked against the real Conduit in
# integration-checks.matrix-conduit-bootstrap.
#
# HMI_SCRIPT names the script under test (set by the flake check).

setup() {
  HMI_SCRIPT="${HMI_SCRIPT:-$BATS_TEST_DIRNAME/../home/programs/hermes/hermes-matrix-init.sh}"
  W="$BATS_TEST_TMPDIR"
  mkdir -p "$W/bin" "$W/state" "$W/conduit" "$W/hm-config" "$W/hm-state"
  export HERMES_MATRIX_LOCK_DIR="$W/lock"
  unset HERMES_MATRIX_LOCK_HELD
  export STUB_STATE="$W/state" STUB_ARGV="$W/argv.log" STUB_BODIES="$W/bodies.log" STUB_CFG="$W/cfg.log"
  : >"$STUB_ARGV"
  : >"$STUB_BODIES"
  : >"$STUB_CFG"
  printf 'bot-password-0123456789\n' >"$W/conduit/bot.password"
  printf 'third-password-9876543210\n' >"$W/conduit/third.password"
  # a stand-in matrix-conduit-init that only records its argument vector
  cat >"$W/bin/fake-conduit-init" <<'INIT'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_ARGV"
printf 'held=%s\n' "${HERMES_MATRIX_LOCK_HELD:-}" >>"$STUB_STATE/conduit-env"
case " $* " in
*" --check "*)
  [ -z "${STUB_CHECK_OUT:-}" ] || printf '%s\n' "$STUB_CHECK_OUT"
  exit "${STUB_CHECK_RC:-0}"
  ;;
esac
INIT
  chmod +x "$W/bin/fake-conduit-init"
  cat >"$W/bin/curl" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_ARGV"
method=GET out="" wcode="" data=0 cfg="" url=""
while [ $# -gt 0 ]; do
  case "$1" in
  -X) method="$2"; shift 2 ;;
  -o) out="$2"; shift 2 ;;
  -w) wcode=1; shift 2 ;;
  -K) cfg="$2"; shift 2 ;;
  --data-binary) data=1; shift 2 ;;
  --max-time | -H) shift 2 ;;
  -*) shift ;;
  *) url="$1"; shift ;;
  esac
done
body=""
if [ "$data" = 1 ]; then
  body="$(cat)"
  printf '%s\n' "$body" >>"$STUB_BODIES"
fi
if [ -n "$cfg" ]; then cat "$cfg" >>"$STUB_CFG"; fi
path="/${url#http://*/}"
code=200
resp='{}'
case "$method $path" in
"GET /_matrix/client/versions") resp='{"versions":["v1.1"]}' ;;
"GET /_matrix/client/v3/account/whoami")
  if [ -e "$STUB_STATE/whoami-ok" ]; then resp='{"user_id":"@bot:test","device_id":"STUBDEV"}'; else code=401; resp='{"errcode":"M_UNKNOWN_TOKEN"}'; fi
  ;;
"POST /_matrix/client/v3/login") resp='{"access_token":"stub-access-token-0123456789","device_id":"STUBDEV"}' ;;
"GET /_matrix/client/v3/devices") resp='{"devices":[{"device_id":"STUBDEV"},{"device_id":"OLDDEV"}]}' ;;
"POST /_matrix/client/v3/delete_devices")
  if jq -e '.auth' <<<"$body" >/dev/null 2>&1; then :; else code=401; resp='{"session":"s1","flows":[]}'; fi
  ;;
"GET /_matrix/client/v3/directory/room/"*)
  if [ -e "$STUB_STATE/room" ]; then resp='{"room_id":"!hermes:test"}'; else code=404; resp='{"errcode":"M_NOT_FOUND"}'; fi
  ;;
"POST /_matrix/client/v3/createRoom") touch "$STUB_STATE/room"; resp='{"room_id":"!hermes:test"}' ;;
"GET /_matrix/client/v3/rooms/"*"/members")
  resp='{"chunk":[{"type":"m.room.member","state_key":"@bot:test","content":{"membership":"join"}},{"type":"m.room.member","state_key":"@alice:test","content":{"membership":"invite"}},{"type":"m.room.member","state_key":"@third:test","content":{"membership":"invite"}}]}'
  if [ -e "$STUB_STATE/members" ]; then resp="$(cat "$STUB_STATE/members")"; fi
  ;;
esac
if [ -n "$out" ] && [ "$out" != /dev/null ]; then printf '%s' "$resp" >"$out"; fi
if [ -n "$wcode" ]; then printf '%s' "$code"; fi
if [ -z "$wcode" ] && [ "$code" != 200 ]; then exit 22; fi
exit 0
STUB
  chmod +x "$W/bin/curl"
  export PATH="$W/bin:$PATH"
}

run_init() {
  run bash "$HMI_SCRIPT" --homeserver http://127.0.0.1:1 --server-name test \
    --bot-user bot --operator-user alice --third-user third \
    --bot-password-file "$W/conduit/bot.password" --third-password-file "$W/conduit/third.password" \
    --access-token-file "$W/hm-config/access-token" --device-id-file "$W/hm-config/device-id" \
    --home-room-file "$W/hm-state/home-room" --hermes-home "$W/hermes-home" \
    --conduit-init "$W/bin/fake-conduit-init" --conduit-restart-command true \
    --gateway-restart-command "touch $W/gateway-restarted" --ready-timeout 5 "$@"
}

secrets() {
  {
    jq -r '.password? // empty' "$STUB_BODIES"
    sed -nE 's/.*Bearer (.+)"$/\1/p' "$STUB_CFG"
  } | sort -u
}

assert_no_secret_in_argv() {
  local n=0 s
  while IFS= read -r s; do
    [ -n "$s" ] || continue
    n=$((n + 1))
    if grep -qF -- "$s" "$STUB_ARGV"; then
      echo "a secret appears in an argument vector: ${s:0:3}..."
      return 1
    fi
  done < <(secrets)
  [ "$n" -ge 2 ]
  [ -s "$STUB_ARGV" ]
}

@test "logging in, deleting devices, creating the room and the third join put no secret in argv" {
  run_init
  [ "$status" -eq 0 ]
  assert_no_secret_in_argv
  grep -q 'bot-password-0123456789' "$STUB_BODIES"
  grep -q 'third-password-9876543210' "$STUB_BODIES"
  grep -q 'Bearer stub-access-token-0123456789' "$STUB_CFG"
  [ "$(cat "$W/hm-config/access-token")" = "stub-access-token-0123456789" ]
  [ "$(cat "$W/hm-state/home-room")" = '!hermes:test' ]
  [ -e "$W/gateway-restarted" ]
}

@test "a still-valid token is kept: no login, no restart" {
  touch "$STUB_STATE/whoami-ok" "$STUB_STATE/room"
  printf 'kept-token\n' >"$W/hm-config/access-token"
  printf 'STUBDEV\n' >"$W/hm-config/device-id"
  printf '!hermes:test\n' >"$W/hm-state/home-room"
  run_init
  [ "$status" -eq 0 ]
  [ -z "$(jq -r 'select(.identifier.user? == "bot") | 1' "$STUB_BODIES")" ]
  [ "$(cat "$W/hm-config/access-token")" = "kept-token" ]
  [ ! -e "$W/gateway-restarted" ]
}

@test "a leftover registration token or emergency password is deleted at start" {
  printf 'x\n' >"$W/conduit/registration-token"
  printf 'x\n' >"$W/conduit/emergency-password"
  run_init
  [ "$status" -eq 0 ]
  [ ! -e "$W/conduit/registration-token" ]
  [ ! -e "$W/conduit/emergency-password" ]
}

@test "--status writes nothing and prints no values" {
  printf 'status-token-value\n' >"$W/hm-config/access-token"
  printf 'MATRIX_ACCESS_TOKEN=env-secret-value\n' >"$W/hermes-home.env"
  mkdir -p "$W/hermes-home" && mv "$W/hermes-home.env" "$W/hermes-home/.env"
  before="$(find "$W/conduit" "$W/hm-config" "$W/hm-state" "$W/hermes-home" -type f -exec cksum {} + | sort)"
  run_init --status
  [ "$status" -eq 0 ]
  after="$(find "$W/conduit" "$W/hm-config" "$W/hm-state" "$W/hermes-home" -type f -exec cksum {} + | sort)"
  [ "$before" = "$after" ]
  [[ "$output" == *"MATRIX_ACCESS_TOKEN"* ]]
  [[ "$output" != *"env-secret-value"* ]]
  [[ "$output" != *"status-token-value"* ]]
  [[ "$output" != *"bot-password-0123456789"* ]]
}

# ---- --check, --unattended, the lock, account lines ---------------------------------------

members_json() { # "user:membership" ...
  local out="" e
  for e in "$@"; do
    out+="${out:+,}{\"type\":\"m.room.member\",\"state_key\":\"@${e%%:*}:test\",\"content\":{\"membership\":\"${e#*:}\"}}"
  done
  printf '{"chunk":[%s]}' "$out" >"$STUB_STATE/members"
}

healthy_setup() {
  touch "$STUB_STATE/whoami-ok" "$STUB_STATE/room"
  printf 'kept-token\n' >"$W/hm-config/access-token"
  printf 'STUBDEV\n' >"$W/hm-config/device-id"
  printf '!hermes:test\n' >"$W/hm-state/home-room"
}

tree_sum() { find "$W/conduit" "$W/hm-config" "$W/hm-state" "$W/state" -type f ! -name conduit-env -exec cksum {} + | sort; }

@test "--check on a healthy setup exits 0, prints nothing, changes no file and joins no room" {
  healthy_setup
  members_json bot:join alice:join third:join
  before="$(tree_sum)"
  run_init --check
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ "$(tree_sum)" = "$before" ]
  [ ! -e "$W/gateway-restarted" ]
  [ ! -d "$W/lock" ]
  [ "$(grep -c '/join/' "$STUB_ARGV" || true)" = 0 ]
  [ "$(grep -c 'login' "$STUB_ARGV" || true)" = 0 ]
  grep -q -- '--check' "$STUB_ARGV"
}

@test "--check reads membership with the bot token only and never joins even when the bot is not a member" {
  healthy_setup
  run_init --check
  [ "$status" -eq 0 ]
  [ "$(grep -c '/join/' "$STUB_ARGV" || true)" = 0 ]
  [ "$(grep -c '/invite' "$STUB_ARGV" || true)" = 0 ]
}

@test "--check reports the missing derived files, the room and a leftover registration file" {
  printf 'x\n' >"$W/conduit/registration-token"
  run_init --check
  [ "$status" -eq 3 ]
  [[ "$output" == *"derived-file-missing:access-token"* ]]
  [[ "$output" == *"derived-file-missing:device-id"* ]]
  [[ "$output" == *"derived-file-missing:home-room"* ]]
  [[ "$output" == *"room-missing"* ]]
  [[ "$output" == *"leftover-registration-file"* ]]
  [ -e "$W/conduit/registration-token" ]
}

@test "--check reports a rejected token" {
  healthy_setup
  rm -f "$STUB_STATE/whoami-ok"
  run_init --check
  [ "$status" -eq 3 ]
  [[ "$output" == *"token-invalid"* ]]
}

@test "--check passes the conduit init's account defects through" {
  healthy_setup
  members_json bot:join alice:join third:join
  STUB_CHECK_RC=3 STUB_CHECK_OUT=$'account-missing:alice\npassword-file-missing:third' run_init --check
  [ "$status" -eq 3 ]
  [[ "$output" == *"account-missing:alice"* ]]
  [[ "$output" == *"password-file-missing:third"* ]]
}

@test "--check fails when the conduit init check cannot run" {
  healthy_setup
  STUB_CHECK_RC=1 run_init --check
  [ "$status" -eq 1 ]
}

@test "--check exits 4 when the homeserver does not answer" {
  printf '#!/usr/bin/env bash\nexit 7\n' >"$W/bin/curl"
  run_init --check
  [ "$status" -eq 4 ]
}

@test "a member who left is healthy under --check" {
  healthy_setup
  members_json bot:join alice:leave third:leave
  run_init --check
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "a member who was never invited reports member-missing" {
  healthy_setup
  members_json bot:join alice:join
  run_init --check
  [ "$status" -eq 3 ]
  [ "$output" = "member-missing:third" ]
}

@test "a normal run does not re-invite or rejoin a member who left" {
  healthy_setup
  members_json bot:join alice:leave third:leave
  run_init
  [ "$status" -eq 0 ]
  [ "$(grep -c '/invite' "$STUB_ARGV" || true)" = 0 ]
  [ "$(grep -c 'third-password' "$STUB_BODIES" || true)" = 0 ]
}

@test "a normal run invites a member who was never invited" {
  healthy_setup
  members_json bot:join alice:join
  run_init
  [ "$status" -eq 0 ]
  grep -q '/invite' "$STUB_ARGV"
}

@test "--unattended is passed through to the conduit init, and only then" {
  run_init --unattended
  [ "$status" -eq 0 ]
  grep -q -- '--unattended' "$STUB_ARGV"
  : >"$STUB_ARGV"
  run_init
  [ "$status" -eq 0 ]
  [ "$(grep -c -- '--unattended' "$STUB_ARGV" || true)" = 0 ]
}

@test "--status prints the account lines from the conduit init check" {
  healthy_setup
  STUB_CHECK_RC=3 STUB_CHECK_OUT='account-missing:third' run_init --status
  [ "$status" -eq 0 ]
  [[ "$output" == *"accounts:"* ]]
  [[ "$output" == *"  bot: exists"* ]]
  [[ "$output" == *"  alice: exists"* ]]
  [[ "$output" == *"  third: missing"* ]]
}

@test "a bare run takes the lock, tells the conduit init it is held and releases it" {
  run_init
  [ "$status" -eq 0 ]
  grep -qx 'held=1' "$STUB_STATE/conduit-env"
  [ ! -d "$W/lock" ]
}

@test "a bare run refuses while another run holds a fresh lock" {
  mkdir "$W/lock"
  run_init
  [ "$status" -ne 0 ]
  [[ "$output" == *"holds the lock"* ]]
  [ -d "$W/lock" ]
}

@test "a nested call under HERMES_MATRIX_LOCK_HELD=1 does not refuse and leaves the caller's lock" {
  mkdir "$W/lock"
  HERMES_MATRIX_LOCK_HELD=1 run_init
  [ "$status" -eq 0 ]
  [ -d "$W/lock" ]
  grep -qx 'held=1' "$STUB_STATE/conduit-env"
}
