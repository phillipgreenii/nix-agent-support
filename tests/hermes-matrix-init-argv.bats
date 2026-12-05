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
  resp='{"chunk":[{"type":"m.room.member","state_key":"@bot:test","content":{"membership":"join"}}]}'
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
