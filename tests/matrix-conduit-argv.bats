#!/usr/bin/env bats
# matrix-conduit-init puts no secret in argv. A recording `curl` stands in for the homeserver: it
# logs every argument vector, the request bodies it is given on stdin and the curl config files it
# is pointed at, and answers the few Matrix calls the script makes. Every secret the script
# handled (a password or registration token in a body, a bearer token in a config) must be absent
# from every recorded argv. The behaviour itself is checked against the real Conduit in
# integration-checks.matrix-conduit-bootstrap.
#
# MC_INIT_SCRIPT names the script under test (set by the flake check).

setup() {
  MC_INIT_SCRIPT="${MC_INIT_SCRIPT:-$BATS_TEST_DIRNAME/../home/programs/matrix-conduit/matrix-conduit-init.sh}"
  W="$BATS_TEST_TMPDIR"
  mkdir -p "$W/bin" "$W/state" "$W/config"
  export STUB_STATE="$W/state" STUB_ARGV="$W/argv.log" STUB_BODIES="$W/bodies.log" STUB_CFG="$W/cfg.log"
  : >"$STUB_ARGV"
  : >"$STUB_BODIES"
  : >"$STUB_CFG"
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
"GET /_matrix/client/v3/register/available?username="*)
  u="${path#*username=}"
  if [ -e "$STUB_STATE/user.$u" ]; then code=400; resp='{"errcode":"M_USER_IN_USE"}'; else resp='{"available":true}'; fi
  ;;
"POST /_matrix/client/v3/register")
  if jq -e '.auth' <<<"$body" >/dev/null 2>&1; then
    touch "$STUB_STATE/user.$(jq -r .username <<<"$body")"
    resp='{"user_id":"@x:test"}'
  else
    code=401
    resp='{"session":"s1","flows":[{"stages":["m.login.registration_token"]}]}'
  fi
  ;;
"POST /_matrix/client/v3/login") resp='{"access_token":"stub-access-token-0123456789"}' ;;
"GET /_matrix/client/v3/directory/room/"*) resp='{"room_id":"!admin:test"}' ;;
"PUT /_matrix/client/v3/rooms/"*"/send/"*) resp='{"event_id":"$cmd1"}' ;;
"GET /_matrix/client/v3/rooms/"*"/messages"*)
  ru="${STUB_RESET_USER:-bot}"
  resp='{"chunk":[{"event_id":"$reply1","sender":"@conduit:test","origin_server_ts":101,"content":{"body":"Successfully reset the password for user @'"$ru"':test: stubbed-new-pw-9876543210"}},{"event_id":"$cmd1","sender":"@conduit:test","origin_server_ts":100,"content":{"body":"@conduit:test: reset-password '"$ru"'"}}]}'
  ;;
esac
if [ -n "$out" ] && [ "$out" != /dev/null ]; then printf '%s' "$resp" >"$out"; fi
if [ -n "$wcode" ]; then printf '%s' "$code"; fi
if [ -z "$wcode" ] && [ "$code" != 200 ]; then exit 22; fi
exit 0
STUB
  # a nix build sandbox has no /usr/bin/env, so point the stub at the running bash
  sed -i "1s|.*|#!$BASH|" "$W/bin/curl"
  chmod +x "$W/bin/curl"
  export HERMES_MATRIX_LOCK_DIR="$W/lock"
  unset HERMES_MATRIX_LOCK_HELD
  export PATH="$W/bin:$PATH"
}

run_init() {
  run bash "$MC_INIT_SCRIPT" --homeserver http://127.0.0.1:1 --server-name test \
    --user alice --user bot --user third --config-dir "$W/config" \
    --restart-command "${RESTART_CMD:-true}" --ready-timeout 5 "$@"
}

# every secret the run sent in a body or a curl config, one per line
secrets() {
  {
    jq -r '.password? // empty, .auth.token? // empty' "$STUB_BODIES"
    sed -nE 's/.*Bearer (.+)"$/\1/p' "$STUB_CFG"
  } | sort -u
}

assert_no_secret_in_argv() {
  local n=0 s
  while IFS= read -r s; do
    [ -n "$s" ] || continue
    n=$((n + 1))
    if grep -qF -- "$s" "$STUB_ARGV"; then
      echo "a secret appears in a curl argument vector: ${s:0:3}..."
      return 1
    fi
  done < <(secrets)
  # not vacuous: there were secrets, and curl was called
  [ "$n" -ge 2 ]
  [ -s "$STUB_ARGV" ]
}

# every path under the work dir plus the checksum of every file, minus the stub's own logs and
# bin, to prove a run changed nothing
snapshot() {
  (cd "$W" && find . -path ./bin -prune -o -path ./argv.log -prune -o -path ./bodies.log -prune \
    -o -path ./cfg.log -prune -o -path ./output -prune -o -print | sort &&
    find . -type f ! -path './bin/*' ! -name argv.log ! -name bodies.log ! -name cfg.log -exec cksum {} + | sort)
}

@test "registering the accounts puts no password or token in argv" {
  run_init
  [ "$status" -eq 0 ]
  assert_no_secret_in_argv
  # the bodies really carried passwords and a registration token
  grep -q '"password"' "$STUB_BODIES"
  grep -q 'm.login.registration_token' "$STUB_BODIES"
}

@test "--reset puts no password, token or bearer token in argv" {
  touch "$STUB_STATE/user.alice" "$STUB_STATE/user.bot" "$STUB_STATE/user.third"
  printf 'existing-bot-pw\n' >"$W/config/bot.password"
  printf 'existing-third-pw\n' >"$W/config/third.password"
  run_init --reset bot
  [ "$status" -eq 0 ]
  assert_no_secret_in_argv
  # the bearer token travelled in the curl config, not in argv
  grep -q 'Bearer stub-access-token-0123456789' "$STUB_CFG"
  # the new password reached its file, which is 0600
  [ "$(cat "$W/config/bot.password")" = "stubbed-new-pw-9876543210" ]
  mode="$(stat -c '%a' "$W/config/bot.password" 2>/dev/null || stat -f '%Lp' "$W/config/bot.password")"
  [ "$mode" = 600 ]
  [ ! -e "$W/config/emergency-password" ]
}

@test "the first account's password is printed once and never written to a file" {
  run_init
  [ "$status" -eq 0 ]
  [ "$(grep -c '^alice password (shown once' <<<"$output")" -eq 1 ]
  [ ! -e "$W/config/alice.password" ]
  pw="$(sed -nE 's/^alice password \(shown once, not stored anywhere\): (.+)$/\1/p' <<<"$output")"
  [ -n "$pw" ]
  if grep -rqF -- "$pw" "$W/config"; then return 1; fi
}

@test "a missing password file for an existing account stops and names --reset" {
  touch "$STUB_STATE/user.alice" "$STUB_STATE/user.bot" "$STUB_STATE/user.third"
  run_init
  [ "$status" -ne 0 ]
  [[ "$output" == *"--reset bot"* ]]
}

@test "--check changes no file and restarts nothing" {
  RESTART_CMD="touch $W/restarted"
  touch "$STUB_STATE/user.alice" "$STUB_STATE/user.bot" "$STUB_STATE/user.third"
  printf 'third-pw\n' >"$W/config/third.password"
  before="$(snapshot)"
  run_init --check
  [ "$status" -eq 3 ]
  [[ "$output" == *"password-file-missing:bot"* ]]
  [[ "$output" != *"account-missing"* ]]
  [ ! -e "$W/restarted" ]
  [ ! -e "$W/lock" ]
  [ "$(snapshot)" = "$before" ]
}

@test "--check with a missing config dir creates nothing and reports every defect" {
  rm -rf "$W/config"
  RESTART_CMD="touch $W/restarted"
  run_init --check
  [ "$status" -eq 3 ]
  [[ "$output" == *"account-missing:alice"* ]]
  [[ "$output" == *"account-missing:bot"* ]]
  [[ "$output" == *"account-missing:third"* ]]
  [ ! -e "$W/config" ]
  [ ! -e "$W/restarted" ]
  # a registration or a reset would have sent a POST: --check only reads
  [ ! -s "$STUB_BODIES" ]
}

@test "--check exits 0 when every account and password file exists (the admin has none)" {
  touch "$STUB_STATE/user.alice" "$STUB_STATE/user.bot" "$STUB_STATE/user.third"
  printf 'x\n' >"$W/config/bot.password"
  printf 'y\n' >"$W/config/third.password"
  run_init --check
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "--unattended registers the admin and its password reaches no argv, stdout or file" {
  RESTART_CMD="touch $W/restarted"
  run_init --unattended
  [ "$status" -eq 0 ]
  [ -e "$STUB_STATE/user.alice" ]
  [[ "$output" != *"shown once"* ]]
  assert_no_secret_in_argv
  # the admin password is the one sent in a body for alice; it is nowhere in stdout or on disk
  pw="$(jq -r 'select(.username == "alice") | .password' "$STUB_BODIES" | sort -u)"
  [ -n "$pw" ]
  [ "$(wc -l <<<"$pw")" -eq 1 ]
  [[ "$output" != *"$pw"* ]]
  if grep -rqF -- "$pw" "$W/config" "$W/state" "$W/restarted" "$W/lock" 2>/dev/null; then
    echo "the admin password reached a file"
    return 1
  fi
  [ ! -e "$W/config/alice.password" ]
  [ ! -e "$W/lock" ]
}

@test "an admin --reset without a TTY refuses unless --allow-non-tty" {
  touch "$STUB_STATE/user.alice" "$STUB_STATE/user.bot" "$STUB_STATE/user.third"
  export STUB_RESET_USER=alice
  run_init --reset alice </dev/null
  [ "$status" -ne 0 ]
  [[ "$output" == *"--allow-non-tty"* ]]
  [ ! -s "$STUB_BODIES" ]
  [ ! -e "$W/operator-login-issued" ]
  run_init --reset alice --allow-non-tty </dev/null
  [ "$status" -eq 0 ]
  [ "$(grep -c '^alice password (shown once' <<<"$output")" -eq 1 ]
}

@test "a non-admin --reset needs no TTY and leaves no marker" {
  touch "$STUB_STATE/user.alice" "$STUB_STATE/user.bot" "$STUB_STATE/user.third"
  printf 'x\n' >"$W/config/bot.password"
  printf 'y\n' >"$W/config/third.password"
  run_init --reset bot </dev/null
  [ "$status" -eq 0 ]
  [ ! -e "$W/operator-login-issued" ]
}

@test "the operator-login marker is made by a completed admin --reset and removed by an unattended admin registration" {
  touch "$STUB_STATE/user.alice" "$STUB_STATE/user.bot" "$STUB_STATE/user.third"
  printf 'x\n' >"$W/config/bot.password"
  printf 'y\n' >"$W/config/third.password"
  export STUB_RESET_USER=alice
  run_init --reset alice --allow-non-tty </dev/null
  [ "$status" -eq 0 ]
  [ -e "$W/operator-login-issued" ]
  [ ! -s "$W/operator-login-issued" ]
  # the admin is gone (a rebuilt database): registering it unattended clears the marker
  rm -f "$STUB_STATE/user.alice"
  run_init --unattended
  [ "$status" -eq 0 ]
  [ -e "$STUB_STATE/user.alice" ]
  [ ! -e "$W/operator-login-issued" ]
}

@test "a nested call under HERMES_MATRIX_LOCK_HELD=1 does not refuse and never takes the lock" {
  mkdir "$W/lock"
  HERMES_MATRIX_LOCK_HELD=1 run_init
  [ "$status" -eq 0 ]
  # the caller's lock is still its own
  [ -d "$W/lock" ]
}

@test "a bare run refuses while a fresh lock is held and releases its own lock" {
  mkdir "$W/lock"
  run_init
  [ "$status" -ne 0 ]
  [[ "$output" == *"holds the lock"* ]]
  [ ! -s "$STUB_BODIES" ]
  rmdir "$W/lock"
  run_init
  [ "$status" -eq 0 ]
  [ ! -e "$W/lock" ]
}

@test "a stale lock (older than 15 minutes) is recovered" {
  mkdir "$W/lock"
  touch -t 200001010000 "$W/lock"
  run_init
  [ "$status" -eq 0 ]
  [ ! -e "$W/lock" ]
}
